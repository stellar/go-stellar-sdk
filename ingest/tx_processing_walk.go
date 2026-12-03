package ingest

import (
	"fmt"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// The walk reads a ledger's TxProcessing once, front to back, one function per
// XDR type it passes through:
//
//	TransactionResultMeta, TransactionResultMetaV1  readTransactionResultMeta, readTransactionResultMetaV1
//	└ TransactionMeta                               readTransactionMeta
//	  ├ TransactionMetaV3                           readTransactionMetaV3
//	  │ └ SorobanTransactionMeta                    readSorobanTransactionMeta
//	  └ TransactionMetaV4                           readTransactionMetaV4
//	    ├ OperationMetaV2                           readOperationMetaV2
//	    └ SorobanTransactionMetaV2                  readSorobanTransactionMetaV2
//
// XDR records no struct lengths, so the walk measures every field to find the
// next one, keeping each transaction's hash, result, events and SorobanMeta
// extension on the way, and its diagnostic events when asked.

// txProcessing is a ledger's TxProcessing array.
type txProcessing struct {
	arr   []byte // from the count prefix; runs past the array's end
	base  int    // offset of arr within the LedgerCloseMetaView
	count int
	lcmV2 bool // elements are TransactionResultMetaV1, not TransactionResultMeta
}

func newTxProcessing[Array interface {
	~[]byte
	Count() (int, error)
}](lcm xdr.LedgerCloseMetaView, arr Array, lcmV2 bool) (txProcessing, error) {
	count, err := arr.Count()
	if err != nil {
		return txProcessing{}, err
	}
	return txProcessing{arr: arr, base: cap(lcm) - cap(arr), count: count, lcmV2: lcmV2}, nil
}

// walkedTxs is what a walk kept.
type walkedTxs struct {
	parts []LedgerTxParts
	// diagnosticEvents[i] are parts[i]'s diagnostic events; nil when the walk
	// skips them.
	diagnosticEvents [][]xdr.DiagnosticEventView
}

// keepFunc decides, from an element's index and result pair, whether a walk
// keeps the element and whether it stops after it.
type keepFunc func(index int, result xdr.TransactionResultPairView) (kept, stop bool)

// maxPresizedTxs caps the transactions presized for, so a crafted
// TxProcessing count cannot force a large allocation before the walk fails.
const maxPresizedTxs = 1 << 15

// txReader holds what a walk keeps as it reads TxProcessing.
type txReader struct {
	keep                  keepFunc
	keepsDiagnosticEvents bool
	out                   walkedTxs
	events                txEventsBuilder
}

// walk reads each element once, in apply order, and returns the elements keep
// selects, with room for presize of them up front. keep sees each element's
// index and result pair before its meta; the walk ends after the element keep
// stops at.
func (processing txProcessing) walk(presize int, keep keepFunc) (walkedTxs, error) {
	return processing.walkTxs(presize, keep, false)
}

// walkWithDiagnosticEvents is walk that also keeps the diagnostic events of the
// elements keep selects, which only the read path returns.
func (processing txProcessing) walkWithDiagnosticEvents(presize int, keep keepFunc) (walkedTxs, error) {
	return processing.walkTxs(presize, keep, true)
}

// walkTxs is the walk behind walk and walkWithDiagnosticEvents.
func (processing txProcessing) walkTxs(presize int, keep keepFunc, keepDiagnosticEvents bool) (walkedTxs, error) {
	presize = min(presize, maxPresizedTxs)
	reader := txReader{
		keep:                  keep,
		keepsDiagnosticEvents: keepDiagnosticEvents,
		out:                   walkedTxs{parts: make([]LedgerTxParts, 0, presize)},
		events:                newTxEventsBuilder(presize),
	}
	if keepDiagnosticEvents {
		reader.out.diagnosticEvents = make([][]xdr.DiagnosticEventView, 0, presize)
	}
	index := 0
	err := xdr.TryVoid(func() {
		cursor := &xdrCursor{buf: processing.arr, pos: arrayCountSize}
		for ; index < processing.count; index++ {
			start := cursor.pos
			var tx *LedgerTxParts
			var stop bool
			if processing.lcmV2 {
				tx, stop = reader.readTransactionResultMetaV1(cursor, index)
			} else {
				tx, stop = reader.readTransactionResultMeta(cursor, index)
			}
			if tx != nil {
				tx.ElemStart, tx.ElemEnd = processing.base+start, processing.base+cursor.pos
			}
			if stop {
				return
			}
		}
	})
	if err != nil {
		return walkedTxs{}, fmt.Errorf("ingest: TxProcessing element %d: %w", index, err)
	}
	return reader.out, nil
}

// readTransactionResultMeta reads an element of an LCM V0 or V1 ledger's
// TxProcessing. It returns the element's LedgerTxParts, nil when keep skipped
// it, and whether keep stopped at it.
//
//	struct TransactionResultMeta
//	{
//	    TransactionResultPair result;
//	    LedgerEntryChanges feeProcessing;
//	    TransactionMeta txApplyProcessing;
//	};
func (reader *txReader) readTransactionResultMeta(cursor *xdrCursor, index int) (tx *LedgerTxParts, stop bool) {
	tx, stop = reader.readResult(cursor, index) // result
	skip[xdr.LedgerEntryChangesView](cursor)    // feeProcessing
	reader.readTxApplyProcessing(cursor, tx)    // txApplyProcessing
	return tx, stop
}

// readTransactionResultMetaV1 reads an element of an LCM V2 ledger's
// TxProcessing, returning as readTransactionResultMeta does.
//
//	struct TransactionResultMetaV1
//	{
//	    ExtensionPoint ext;
//	    TransactionResultPair result;
//	    LedgerEntryChanges feeProcessing;
//	    TransactionMeta txApplyProcessing;
//	    LedgerEntryChanges postTxApplyFeeProcessing;
//	};
func (reader *txReader) readTransactionResultMetaV1(cursor *xdrCursor, index int) (tx *LedgerTxParts, stop bool) {
	skip[xdr.ExtensionPointView](cursor)        // ext
	tx, stop = reader.readResult(cursor, index) // result
	skip[xdr.LedgerEntryChangesView](cursor)    // feeProcessing
	reader.readTxApplyProcessing(cursor, tx)    // txApplyProcessing
	skip[xdr.LedgerEntryChangesView](cursor)    // postTxApplyFeeProcessing
	return tx, stop
}

// readResult reads an element's TransactionResultPair and asks keep about the
// element. It returns the element's LedgerTxParts when keep keeps it, nil
// otherwise, and whether keep stopped at it.
func (reader *txReader) readResult(cursor *xdrCursor, index int) (tx *LedgerTxParts, stop bool) {
	result := read[xdr.TransactionResultPairView](cursor)
	kept, stop := reader.keep(index, result)
	if !kept {
		return nil, stop
	}
	hash, innerHash, feeBump := resultHashes(result)
	reader.out.parts = append(reader.out.parts,
		LedgerTxParts{Hash: hash, InnerHash: innerHash, FeeBump: feeBump, Result: result})
	return &reader.out.parts[len(reader.out.parts)-1], stop
}

// readTxApplyProcessing reads an element's TransactionMeta: into tx when the
// element is kept, skipped whole when tx is nil.
func (reader *txReader) readTxApplyProcessing(cursor *xdrCursor, tx *LedgerTxParts) {
	if tx == nil {
		skip[xdr.TransactionMetaView](cursor)
		return
	}
	reader.readTransactionMeta(cursor, tx)
	if reader.keepsDiagnosticEvents {
		reader.out.diagnosticEvents = append(reader.out.diagnosticEvents, reader.events.endDiagnosticEvents())
	}
}

// resultHashes returns a TransactionResultPair's transaction hash and, for a
// fee-bump result, the inner transaction's. Only the two fee-bump codes carry
// an inner result pair.
func resultHashes(result xdr.TransactionResultPairView) (hash, innerHash [32]byte, feeBump bool) {
	hash = [32]byte(result.MustTransactionHash().MustValue())
	switch txResult := result.MustResult().MustResult(); txResult.MustCode() {
	case xdr.TransactionResultCodeTxFeeBumpInnerSuccess, xdr.TransactionResultCodeTxFeeBumpInnerFailed:
		return hash, [32]byte(txResult.MustInnerResultPair().MustTransactionHash().MustValue()), true
	default:
		return hash, [32]byte{}, false
	}
}

// readTransactionMeta reads a TransactionMeta into tx's Meta, SorobanMetaExt
// and Events, and adds its diagnostic events to the builder when the walk keeps
// them.
//
//	union TransactionMeta switch (int v)
//	{
//	case 0:
//	    OperationMeta operations<>;
//	case 1:
//	    TransactionMetaV1 v1;
//	case 2:
//	    TransactionMetaV2 v2;
//	case 3:
//	    TransactionMetaV3 v3;
//	case 4:
//	    TransactionMetaV4 v4;
//	};
func (reader *txReader) readTransactionMeta(cursor *xdrCursor, tx *LedgerTxParts) {
	start := cursor.pos
	switch version := xdr.TransactionMetaView(cursor.buf[cursor.pos:]).MustV(); version {
	case 0, 1, 2: //nolint:mnd // TransactionMeta versions without contract events
		skip[xdr.TransactionMetaView](cursor)
	case 3: //nolint:mnd // TransactionMeta version
		cursor.pos += discriminantSize
		reader.readTransactionMetaV3(cursor, tx)
	case 4: //nolint:mnd // TransactionMeta version
		cursor.pos += discriminantSize
		reader.readTransactionMetaV4(cursor, tx)
	default:
		panic(&xdr.ViewError{
			Kind:   xdr.ViewErrUnknownDiscriminant,
			Detail: fmt.Sprintf("unsupported TransactionMeta V=%d", version),
		})
	}
	tx.Meta = xdr.TransactionMetaView(cursor.buf[start:cursor.pos])
	tx.Events = reader.events.endTransaction()
}

// readTransactionMetaV3 reads a TransactionMetaV3.
//
//	struct TransactionMetaV3
//	{
//	    ExtensionPoint ext;
//	    LedgerEntryChanges txChangesBefore;
//	    OperationMeta operations<>;
//	    LedgerEntryChanges txChangesAfter;
//	    SorobanTransactionMeta* sorobanMeta;
//	};
func (reader *txReader) readTransactionMetaV3(cursor *xdrCursor, tx *LedgerTxParts) {
	skip[xdr.ExtensionPointView](cursor)                                  // ext
	skip[xdr.LedgerEntryChangesView](cursor)                              // txChangesBefore
	skip[xdr.TransactionMetaV3OperationsView](cursor)                     // operations
	skip[xdr.LedgerEntryChangesView](cursor)                              // txChangesAfter
	if optionalPresent[xdr.TransactionMetaV3SorobanMetaOptView](cursor) { // sorobanMeta
		reader.readSorobanTransactionMeta(cursor, tx)
	}
}

// readSorobanTransactionMeta reads a SorobanTransactionMeta, whose events form
// the transaction's one operation group.
//
//	struct SorobanTransactionMeta
//	{
//	    SorobanTransactionMetaExt ext;
//	    ContractEvent events<>;
//	    SCVal returnValue;
//	    DiagnosticEvent diagnosticEvents<>;
//	};
func (reader *txReader) readSorobanTransactionMeta(cursor *xdrCursor, tx *LedgerTxParts) {
	tx.SorobanMetaExt = read[xdr.SorobanTransactionMetaExtView](cursor)  // ext, kept for FeesFromTxParts
	for range arrayCount[xdr.SorobanTransactionMetaEventsView](cursor) { // events
		reader.events.addContractEvent(read[xdr.ContractEventView](cursor))
	}
	reader.events.endOperation()
	skip[xdr.ScValView](cursor)                                                          // returnValue
	readDiagnosticEvents[xdr.SorobanTransactionMetaDiagnosticEventsView](cursor, reader) // diagnosticEvents
}

// readTransactionMetaV4 reads a TransactionMetaV4.
//
//	struct TransactionMetaV4
//	{
//	    ExtensionPoint ext;
//	    LedgerEntryChanges txChangesBefore;
//	    OperationMetaV2 operations<>;
//	    LedgerEntryChanges txChangesAfter;
//	    SorobanTransactionMetaV2* sorobanMeta;
//	    TransactionEvent events<>;
//	    DiagnosticEvent diagnosticEvents<>;
//	};
func (reader *txReader) readTransactionMetaV4(cursor *xdrCursor, tx *LedgerTxParts) {
	skip[xdr.ExtensionPointView](cursor)                                // ext
	skip[xdr.LedgerEntryChangesView](cursor)                            // txChangesBefore
	for range arrayCount[xdr.TransactionMetaV4OperationsView](cursor) { // operations
		reader.readOperationMetaV2(cursor)
	}
	skip[xdr.LedgerEntryChangesView](cursor)                              // txChangesAfter
	if optionalPresent[xdr.TransactionMetaV4SorobanMetaOptView](cursor) { // sorobanMeta
		reader.readSorobanTransactionMetaV2(cursor, tx)
	}
	for range arrayCount[xdr.TransactionMetaV4EventsView](cursor) { // events
		reader.events.addTransactionEvent(read[xdr.TransactionEventView](cursor))
	}
	readDiagnosticEvents[xdr.TransactionMetaV4DiagnosticEventsView](cursor, reader) // diagnosticEvents
}

// readOperationMetaV2 reads an OperationMetaV2, its events forming one
// operation group.
//
//	struct OperationMetaV2
//	{
//	    ExtensionPoint ext;
//	    LedgerEntryChanges changes;
//	    ContractEvent events<>;
//	};
func (reader *txReader) readOperationMetaV2(cursor *xdrCursor) {
	skip[xdr.ExtensionPointView](cursor)                          // ext
	skip[xdr.LedgerEntryChangesView](cursor)                      // changes
	for range arrayCount[xdr.OperationMetaV2EventsView](cursor) { // events
		reader.events.addContractEvent(read[xdr.ContractEventView](cursor))
	}
	reader.events.endOperation()
}

// readSorobanTransactionMetaV2 reads a SorobanTransactionMetaV2.
//
//	struct SorobanTransactionMetaV2
//	{
//	    SorobanTransactionMetaExt ext;
//	    SCVal* returnValue;
//	};
func (reader *txReader) readSorobanTransactionMetaV2(cursor *xdrCursor, tx *LedgerTxParts) {
	tx.SorobanMetaExt = read[xdr.SorobanTransactionMetaExtView](cursor) // ext, kept for FeesFromTxParts
	skip[xdr.SorobanTransactionMetaV2ReturnValueOptView](cursor)        // returnValue
}

// readDiagnosticEvents reads the DiagnosticEvent array that ends a
// SorobanTransactionMeta or a TransactionMetaV4, each its own view type:
// element by element when the walk keeps diagnostic events, skipped whole
// otherwise.
func readDiagnosticEvents[Array interface {
	xdrView
	MustCount() int
}](cursor *xdrCursor, reader *txReader) {
	if !reader.keepsDiagnosticEvents {
		skip[Array](cursor)
		return
	}
	for range arrayCount[Array](cursor) {
		reader.events.addDiagnosticEvent(read[xdr.DiagnosticEventView](cursor))
	}
}
