# Approval composer snapshot

## Goal

Prevent ordinary approval from saving a decision based on composer authority that changed during the request. Preserve the existing hold, validation and save error checks.

## Evidence and design

Ordinary approval has four conditional calls that can read composer authority for artist checks. Classical mapping can make a fifth read. The reads can observe different records, and the final transaction does not bind every observation. A synthetic writer interleaving tested an accepted mapping: the existing save guard refused a removed authority and a changed composer credit, while an unchanged authority queued successfully. The refused cases preserved the job and History. See `/tmp/music-flow-approval-composer/.approval-composer-test.log`. Other conditional paths and interleavings remain unverified.

A candidate guard can retain the presence and bytes of the first record, then compare each later read with it. Under the writer lock, it can check the observed record again before commit. The composer reader already limits a stored record to 1 MiB. A mismatch must roll back the job and History.

Prove this design with synthetic insertion, deletion, changed bytes and change-and-restore interleavings. Test an unchanged record, an unrelated record, an active hold and rollback. Confirm that existing safety errors still take precedence. Independently review before integration.

## Scope

This concerns ordinary approval only. Group membership, bulk approval and historical correction notes have separate work. Changes that occur and reverse between every observation cannot be detected by a snapshot check.

## Status

The guard is implemented in an isolated checkout and is not yet independently reviewed or integrated.

- `Approve` records the presence, byte length and SHA-256 digest of the first composer read for each release. The four artist checks and the classical mapping read (`applyClassical`) all use this record. A later read that differs refuses the approval.
- Under the writer lock, `composerObservations.changedFrom` reads each observed record again. It transfers a body only when `octet_length(body)` equals the observed length, so the 1 MiB per-record bound stays.
- On a change, the existing save guards run first, so hold, journal and validation errors keep their precedence. Otherwise the approval returns `release composer record changed; preview again` and rolls back the job and History. A decode, invalid or oversized record is wrapped in the same error.
- The save guards moved from `saveJobs` into `guardJobSaves` without a change of order.

Evidence: `internal/flow/approval_composer_snapshot_test.go` uses a separate SQLite connection at the writer transaction. Before the fix, changed bytes, removal, insertion and a change between two reads were accepted, and an enlarged record failed without the stale-review error. After the fix, these cases are refused with the job and History unchanged. An unchanged record, a change to an unrelated release and a concurrent hold keep their earlier results. The focused approval, composer, classical, mapping, initial and bulk tests and `go vet ./...` passed in an offline container.

Limits:

- A change that is restored before every later read is not detected.
- The error says "preview again" although ordinary approval has a review, not a preview.
- The bulk writer-locked recheck still uses its earlier query. A classical mapping read that bulk approval did not cache is now also recorded in its observations.
- `TestInitialClassicalSharedAuthorityCost` failed one time and passed three times on the same code. Its allocation measure varies by more than its threshold.
