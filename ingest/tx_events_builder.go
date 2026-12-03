package ingest

import "github.com/stellar/go-stellar-sdk/xdr"

// txEventsBuilder builds each transaction's events out of slabs shared by the
// whole walk, instead of allocating slices per transaction. For each
// transaction, add each operation's contract events and end the operation, add
// the transaction events, then end the transaction to get its TxEvents. When the
// walk keeps diagnostic events, add them and end them for every transaction,
// which gives an empty slice when it has none.
type txEventsBuilder struct {
	operations       slab[[]xdr.ContractEventView] // the transaction's operations, each its contract events
	contractEvents   slab[xdr.ContractEventView]   // the operation's contract events
	txEvents         slab[xdr.TransactionEventView]
	diagnosticEvents slab[xdr.DiagnosticEventView]
}

// newTxEventsBuilder returns a builder whose slabs allocate arrays of presize
// elements.
func newTxEventsBuilder(presize int) txEventsBuilder {
	chunk := max(presize, minSlabChunk)
	return txEventsBuilder{
		operations:       newSlab[[]xdr.ContractEventView](chunk),
		contractEvents:   newSlab[xdr.ContractEventView](chunk),
		txEvents:         newSlab[xdr.TransactionEventView](chunk),
		diagnosticEvents: newSlab[xdr.DiagnosticEventView](chunk),
	}
}

const minSlabChunk = 16

func (builder *txEventsBuilder) addContractEvent(event xdr.ContractEventView) {
	builder.contractEvents.append(event)
}

func (builder *txEventsBuilder) endOperation() {
	builder.operations.append(builder.contractEvents.cut())
}

func (builder *txEventsBuilder) addTransactionEvent(event xdr.TransactionEventView) {
	builder.txEvents.append(event)
}

func (builder *txEventsBuilder) endTransaction() TxEvents {
	return TxEvents{TransactionEvents: builder.txEvents.cut(), OperationEvents: builder.operations.cut()}
}

func (builder *txEventsBuilder) addDiagnosticEvent(event xdr.DiagnosticEventView) {
	builder.diagnosticEvents.append(event)
}

func (builder *txEventsBuilder) endDiagnosticEvents() []xdr.DiagnosticEventView {
	return builder.diagnosticEvents.cut()
}

// slab carves many small slices out of a shared backing array. When the array
// is full it starts a new one; slices already handed out stay in the old one.
//
//	slab.append(a)
//	slab.append(b)
//	first := slab.cut()  // [a b]
//	slab.append(c)
//	second := slab.cut() // [c], right after first in the same array
type slab[Element any] struct {
	buf   []Element // current backing array
	start int       // where the slice being built starts in buf
	chunk int       // size of each new backing array
}

func newSlab[Element any](chunk int) slab[Element] {
	return slab[Element]{buf: []Element{}, chunk: chunk} // not nil, so an empty cut is not nil either
}

func (slab *slab[Element]) append(element Element) {
	if len(slab.buf) == cap(slab.buf) {
		// The slices already cut keep the full array; the one being built moves.
		building := slab.buf[slab.start:]
		slab.buf = make([]Element, len(building), max(slab.chunk, 2*len(building)))
		copy(slab.buf, building)
		slab.start = 0
	}
	slab.buf = append(slab.buf, element)
}

// cut returns the slice built since the last cut. Its capacity equals its
// length, so appending to it cannot overwrite the next slice.
func (slab *slab[Element]) cut() []Element {
	out := slab.buf[slab.start:len(slab.buf):len(slab.buf)]
	slab.start = len(slab.buf)
	return out
}
