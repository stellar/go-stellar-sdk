# Changelog

All notable changes to this project will be documented in this file. This project adheres to [Semantic Versioning](http://semver.org/).

## Pending

### Breaking Changes
* The zero-copy view extractors (**experimental**) return events as element views instead of raw bytes: `TxEvents.TransactionEvents` is `[]xdr.TransactionEventView` and `TxEvents.OperationEvents` is `[][]xdr.ContractEventView`, and `LedgerTransactionView.DiagnosticEvents`, `TransactionEvents` and `ContractEvents` are `[]xdr.DiagnosticEventView`, `[]xdr.TransactionEventView` and `[][]xdr.ContractEventView`. A view is its wire bytes, so `[]byte(ev)` gives them without a copy.
* `EventsFromTxParts` is removed (**experimental**): `ExtractLedgerTxParts` fills each transaction's `LedgerTxParts.Events`. `FeesFromTxParts` reads the new `LedgerTxParts.SorobanMetaExt` instead of `Meta`, so parts built by hand must set it.

### New Features
* Add `LedgerTransactionView.InnerHash` (**experimental**): the inner transaction hash of a fee-bump, read from the result's inner result pair by the same walk that matches a lookup by the inner hash. It is the zero array when the result has no inner result pair ([#6068](https://github.com/stellar/go-stellar-sdk/pull/6068)).
* Add `LedgerTxParts.ElemStart` and `ElemEnd`: where each transaction's whole `TxProcessing` record starts and ends, as byte offsets in the `xdr.LedgerCloseMetaView` passed to `ExtractLedgerTxParts`.

### Performance Improvements
* `ExtractLedgerTxParts` sizes every byte of `TxProcessing` once and fills each transaction's events and `SorobanMeta` extension as it goes, so `FeesFromTxParts`, `LedgerTransactionViewByHash` and `LedgerTransactionViewRange` no longer walk transaction metas again. Hashes, events and fees together take 17.5 ms instead of 41.9 ms on a 9,000-transaction ledger with diagnostic events, with 23 allocations instead of 27,046, and 599 µs instead of 1,493 µs on pubnet ledger 65800036 (protocol 30) and 474 µs instead of 950 µs on pubnet ledger 58752000 (protocol 22).

## [0.9.0]

### Protocol 30 Support
* Add `ledger.CloseTimeMs`, which returns the CAP-0088 millisecond close time. Sub-second ledgers are the point of CAP-0088, so whole-second `CloseTime` and `ClosedAt` stop ordering ledgers once they arrive; both are unchanged and still read the top-level `closeTime` ([#6037](https://github.com/stellar/go-stellar-sdk/pull/6037))
* `ledger.NodeID` and `ledger.Signature` read the close-value signature from the CAP-0088 millisecond close-time arms (`STELLAR_VALUE_SIGNED_MS`, `STELLAR_VALUE_EMPTY_TX_SET_MS`), which every ledger after the Protocol 30 upgrade uses. Whole-second `CloseTime` is unchanged.

### Bug Fixes
* `LedgerChangeReader` streams the changes of a parallel Soroban phase (CAP-63, protocol 23+) in ledger apply order: the `txChangesBefore` of every transaction in the phase comes before any operation change of the phase, because stellar-core bumps all sequence numbers of the phase before it applies any operation. Previously a later transaction's sequence bump was streamed after an earlier transaction's operation on the same account, so `ChangeCompactor` reported a stale final state. As a result the changes of one parallel phase transaction are no longer contiguous in the stream. `LedgerTransaction.GetChanges` is unchanged and still returns per-transaction order.
* `ledger.NodeID` and `ledger.Signature` now also read the signature from the `STELLAR_VALUE_EMPTY_TX_SET` arm (CAP-0083). Ledgers closed with an empty transaction set previously returned an error and an empty signature.

### Breaking Changes
* Removed the `ingest/cdp` pacakge and consolidated components into `github.com/stellar/go-stellar-sdk/ingest`. This affects references to a few components:
  - `ApplyLedgerMetadata`
  - `DefaultBufferedStorageBackendConfig`
  - `PublisherConfig` 
  These are now relocated to `ingest` package. Will need to change references in existing code.
* Moved the `ingest/verify` package to be internally located at `services/horizon/internal/ingest` package in `verify.go` for overall go repo restructuring. [5670](https://github.com/stellar/go-stellar-sdk/issues/5670)  

### New Features
* Add `loadtest.MergeLedgerBytes`, which merges XDR-encoded `LedgerCloseMeta` V2 ledgers into one without decoding them. Transactions, upgrades and evicted keys are concatenated in input order, classic tx set components are regrouped by base fee, parallel Soroban execution stages are concatenated, and the tx set hash, result set hash and header hash are recomputed, so a merge of one real ledger returns its exact bytes. `LedgerChangeReader` reads a ledger's fee changes before any transaction's changes and its refunds after them, so the merge also rewrites the changes of accounts that more than one input changes, and every account replays through consistent states to its real final state; inputs that share no accounts keep their changes byte for byte. `MergeOptions` selects the input whose header is kept, overrides the ledger sequence and previous ledger hash, and remaps the ledger sequences stored in each input's ledger entries. `MergeLedgers` and `LedgerBackend` now use it, and no longer accept V0 or V1 ledgers. Merging 7 consecutive real pubnet ledgers (13.8 MiB) takes about 9 ms, or 10 ms when renumbering their entry sequences, against 1.54 s for decoding, renumbering and merging them the old way. On 150 such merges, Horizon's change compactor failed on 135 without the rewrite and on none with it, and every entry's final state matched replaying the 7 ledgers in sequence. `MergeLedgers` now merges tx set phases instead of appending them (a merged ledger keeps two phases), rejects ledgers whose phase layouts differ, and recomputes the header hashes; `LedgerBackend` chains each served ledger's `previousLedgerHash` to the ledger before it.
* Add `BufferedStorageBackendConfig.BufferBytes`, a byte cap on download prefetch, converted into a queue depth — object size varies ~700x across pubnet history, so `BufferSize` alone says nothing about memory. Zero (the default) disables it. The compressed-buffer pool is now sized by `NumWorkers` rather than `BufferSize`. Peak RSS on a pubnet tip backfill: 25.0 GB to 5.8 GB. [5988](https://github.com/stellar/go-stellar-sdk/pull/5988), [stellar-rpc#895](https://github.com/stellar/stellar-rpc/issues/895).
* Add `ledgerbackend.LedgerStream`, a streaming-first, interchangeable ingestion source interface whose single `RawLedgers` method yields the raw XDR bytes of each ledger in a range. Constructors are provided for every backend: `NewBufferedStorageStream` (datastore), `NewCaptiveCoreStream` (captive stellar-core), and `NewRPCStream` (RPC). Each stream owns its backend's full lifecycle — set up on the first pull, torn down when iteration ends — and yields each ledger as a borrowed slice valid only until the next step. Pass `WithStreamMetrics(registry, namespace)` to `RawLedgers` to record `ledger_fetch_duration_seconds` (and, for captive-core, the `captive_stellar_core_*` suite), matching the metrics `WithMetrics` emits on the `GetLedger` path. [5944](https://github.com/stellar/go-stellar-sdk/pull/5944).
* Add `ExtractLedgerTxParts` + per-product functions (**experimental** — signatures may still change), the zero-copy per-ledger extraction API: one function owns the single `TxProcessing` walk and returns per-transaction handles (`LedgerTxParts`: hash, inner hash, fee-bump flag, lazy `Result`/`Meta` views), and each product is a plain function of those handles — `EventsFromTxParts` (contract events as raw wire bytes, `TxEvents`) and `FeesFromTxParts` (classic per-op and Soroban inclusion fee buckets, `LedgerFees` — what stellar-rpc's `getFeeStats` windows consume). Consumers compose exactly the products they need from exactly one walk. The fee classification reads only `TxProcessing` (soroban ⟺ `SorobanMeta` present; op count = per-operation result count), so it needs no `TxSet` read and no network passphrase; it matches stellar-rpc v1's `FeeWindows.IngestFees` on organic current-protocol traffic (deliberate deltas: transactions whose operations never ran — `txINTERNAL_ERROR`, or invalidated by an earlier transaction in the same ledger — are skipped since their results carry no per-operation list, and a charged resource fee above `FeeCharged` is an error instead of a uint64 wrap). This supersedes the earlier `ExtractTxHashes` / `ExtractLedgerEvents` bundles from [5949](https://github.com/stellar/go-stellar-sdk/pull/5949), which are removed (unreleased). Covered by table-driven fixtures across LCM V0/V1/V2 × `TransactionMeta` V0–V4 × result shapes and by real-pubnet-ledger equivalence tests; on `ledger_58752000` (249 txs) the walk measures ~0.29ms/17 allocs and all three products together ~0.58ms/154 allocs, vs ~5.7ms/~95k allocs for the parsed path. [5966](https://github.com/stellar/go-stellar-sdk/pull/5966), design: [stellar-rpc#912](https://github.com/stellar/stellar-rpc/issues/912).
* Add the zero-copy `LedgerTransactionView` read path (**experimental** — signatures may still change), reading directly off the generated `*View` accessors without `UnmarshalBinary`: `LedgerTransactionViewByHash` / `LedgerTransactionViewRange` (the view parallel of `LedgerTransaction` / `LedgerTransactionReader`; these pair TxSet envelopes by hash and take the network passphrase). `network.TransactionViewHasher` computes transaction hashes straight from envelope view bytes. Validated wire-identical against the parsed path across LCM V0/V1/V2 and `TransactionMeta` V0–V4, plus real-ledger equivalence tests and benchmarks against the eager-decode path on `ledger_58752000`. Per-operation event **arity** matches `LedgerTransaction.GetTransactionEvents` as well: a `TransactionMeta` V3 Soroban transaction reports exactly one operation slot even when `SorobanMeta` is absent — the shape of a Soroban transaction that was charged but never executed, seen on pubnet under protocols 20–22 — where `ContractEvents` previously came back with no operation slots at all. [5949](https://github.com/stellar/go-stellar-sdk/pull/5949), [5997](https://github.com/stellar/go-stellar-sdk/pull/5997).


## v23.0.0

### Protocol 23 Support
* Added support for the new `RESTORE` ledger entry change type [5587](https://github.com/stellar/go-stellar-sdk/pull/5587).
* Added new captive core toml config parameters to `CaptiveCoreTomlParams`:
  * `EmitUnifiedEventsBeforeProtocol22` , defaults to false, when true, sets `ENABLE_BACKFILL_STELLAR_ASSET_EVENTS` will enable emission of classic events in the transaction metadata for ledgers that were created prior to Protocol 22. 
  * `EmitVerboseMeta` is convenience flag, when set to true it will enable all config flags related to emitting more verbose transaction metadata: `ENABLE_SOROBAN_DIAGNOSTIC_EVENTS`, `ENABLE_DIAGNOSTICS_FOR_TX_SUBMISSION`, `ENABLE_EMIT_SOROBAN_TRANSACTION_META_EXT_V1`, `ENABLE_EMIT_LEDGER_CLOSE_META_EXT_V1`, `ENABLE_EMIT_CLASSIC_EVENTS`, `ENABLE_EMIT_CLASSIC_EVENTS`
### Breaking Changes
In Protocol 23, Stellar Core removes in-memory mode and requires on-disk mode (using BucketListDB) for captive core ([5627](https://github.com/stellar/go-stellar-sdk/pull/5627)). As a result, the following configurations are no longer supported and have been removed:
- `CAPTIVE_CORE_USE_DB`
- `DEPRECATED_SQL_LEDGER_STATE`

### Bug Fixes
* Update the boundary check in `BufferedStorageBackend` to queue ledgers up to the end boundary, resolving skipped final batch when the `from` ledger doesn't align with file boundary [5563](https://github.com/stellar/go-stellar-sdk/pull/5563).

### New Features
* Create new package `ingest/cdp` for new components which will assist towards writing data transformation pipelines as part of [Composable Data Platform](https://stellar.org/blog/developers/composable-data-platform). 
* Add new functional producer, `cdp.ApplyLedgerMetadata`. A new function which enables a private instance of `BufferedStorageBackend` to perfrom the role of a producer operator in streaming pipeline designs.  It will emit pre-computed `LedgerCloseMeta` from a chosen `DataStore`. The stream can use `ApplyLedgerMetadata` as the origin of `LedgerCloseMeta`, providing a callback function which acts as the next operator in the stream, receiving the `LedgerCloseMeta`. [5462](https://github.com/stellar/go-stellar-sdk/pull/5462).
* Add new RPCLedgerBackend. [5571](https://github.com/stellar/go-stellar-sdk/issues/5571) - `ledgerbackend.RPCLedgerBackend` implements the stadard `ledgerbackend.LedgerBackend` interface. Provide the URL of the RPC server as configuration and this new ledger backend will proxy to the RPC to retrieve ledger metadata.

### Stellar Core Protocol 21 Configuration Update:
* BucketlistDB is now the default database for stellar-core, replacing the experimental option. As a result, the `EXPERIMENTAL_BUCKETLIST_DB` configuration parameter has been deprecated.
* A new mandatory parameter, `DEPRECATED_SQL_LEDGER_STATE`, has been added with a default value of false which equivalent to `EXPERIMENTAL_BUCKETLIST_DB` being set to true.
* The parameter `EXPERIMENTAL_BUCKETLIST_DB_INDEX_PAGE_SIZE_EXPONENT` has been renamed to `BUCKETLIST_DB_INDEX_PAGE_SIZE_EXPONENT`.
* The parameter `EXPERIMENTAL_BUCKETLIST_DB_INDEX_CUTOFF` has been renamed to `BUCKETLIST_DB_INDEX_CUTOFF`.

### New Features
* Support for Soroban and Protocol 20!
* The `LedgerTransactionReader` now has a `Seek(index int)` method to provide reading from arbitrary parts of the ledger [5274](https://github.com/stellar/go-stellar-sdk/pull/5274).
* `Change` now has a canonical stringification and a set of them is deterministically sortable.
* `NewCompactingChangeReader` will give you a wrapped `ChangeReader` that compacts the changes.
* Let filewatcher use binary hash instead of timestamp to detect core version update [4050](https://github.com/stellar/go-stellar-sdk/pull/4050).

### Performance Improvements
* The Captive Core backend now reuses bucket files whenever it finds existing ones in the corresponding `--captive-core-storage-path` (introduced in [v2.0](#v2.0.0)) rather than generating a one-time temporary sub-directory ([#3670](https://github.com/stellar/go-stellar-sdk/pull/3670)). Note that taking advantage of this feature requires [Stellar-Core v17.1.0](https://github.com/stellar/stellar-core/releases/tag/v17.1.0) or later.
* There have been miscallaneous memory and processing speed improvements.

### Bug Fixes
* The Stellar Core runner now parses logs from its underlying subprocess better [#3746](https://github.com/stellar/go-stellar-sdk/pull/3746).
* Ensures that the underlying Stellar Core is terminated before restarting.
* Backends will now connect with a user agent.
* Better handling of various error and restart scenarios.

### Breaking Changes
* **Captive Core is now the only available backend.**
* The Captive Core configuration should be provided via a TOML file.
* `Change.AccountSignersChanged` has been removed.

## v2.0.0

This release is related to the release of [Horizon v2.3.0](https://github.com/stellar/go-stellar-sdk/releases/tag/horizon-v2.3.0) and introduces some breaking changes to the `ingest` package for those building their own tools.

### Breaking Changes
- Many APIs now require a `context.Context` parameter, allowing you to interact with the backends and control calls in a more finely-controlled manner. This includes the readers (`ChangeReader` et al.) as well as the backends themselves (`CaptiveStellarCore` et al.).

- **`GetLedger()` always blocks** now, even for an `UnboundedRange`.

- The `CaptiveCoreBackend` now requires an all-inclusive `CaptiveCoreToml` object to configure Captive Core rather than an assortment of individual parameters. This object can be built from a TOML file (see `NewCaptiveCoreTomlFromFile`) or from parameters (see `NewCaptiveCoreToml`) as was done before.

- `LedgerTransaction.Meta` has been renamed to `UnsafeMeta` to highlight that users should be careful when interacting with it.

- Remote Captive Core no longer includes the `present` field in the ledger response JSON.

### New Features
- `NewLedgerChangeReaderFromLedgerCloseMeta` and `NewLedgerTransactionReaderFromLedgerCloseMeta` are new ways to construct readers from a particular single ledger.

### Other Changes
- The remote Captive Core client timeout has doubled.

- Captive Core now creates a temporary directory (`captive-core-...`) in the specified storage path (current directory by default) that it cleans it up on shutdown rather than in the OS's temp directory.
