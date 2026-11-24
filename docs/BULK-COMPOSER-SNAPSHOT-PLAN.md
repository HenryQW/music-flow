# Bulk composer authority snapshot

## Goal

Prevent a bulk approval from using composer evidence that changed or disappeared after the saved preview was checked. Preserve jobs, History and the preview on refusal.

## Evidence

`/tmp/music-flow-bulk-composer-probe-20261123/probe.log` records synthetic SQLite writer tests. Unchanged accepted and unaccepted authority allowed approval. Changed or deleted accepted authority was refused. Changed or deleted unaccepted draft authority was accepted, and the job, History and preview changed.

## Constraints

- Keep the existing 1 MiB per composer record and 8 MiB selected composer aggregate limits across reads.
- Preserve existing accepted mapping and hold diagnostics. Bind the authority read to its writer-locked state, including absence.
- Preserve unrelated valid changes. Do not depend on production data.
- Identical restoration and same-identifier recreation require durable generation records to detect.

## Status

The fix is integrated in `internal/flow/initial.go`, `internal/flow/release_composer.go`, `internal/flow/artist_priority.go` and `internal/flow/store.go`. Bulk application retains the exact bounded composer bytes or absence observed for selected releases and rechecks them under the writer lock before it consumes the preview. Conditional artist checks must observe the same bytes.

- Two synthetic writers reproduced diagnostic reads above the 8,388,608-byte aggregate limit: nine records, then a release with ID 0, each transferred 9,437,184 bytes (`/tmp/music-flow-composer-capacity-red.log`, `/tmp/music-flow-composer-zero-red.log`). A writer-locked size check now admits every old and proposed release before the mapping guard reads it. The overflow transfers zero bytes; the exact limit passes (`/tmp/music-flow-composer-zero-final.log`).
- Independent review found no remaining P0 to P2 issue. Integrated focused tests and `go vet -p=1 ./...` passed `/tmp/music-flow-composer-main-20261124.log`.
- The full offline flow and web run on the integrated candidate is recorded in `docs/BULK-APPROVAL-GROUP-PLAN.md`.

## Remaining gaps

- P3: a draft replaced by malformed JSON before application is refused without change, but the user sees a bare JSON error, not "preview again".
- The composer recheck and the mapping guard can each transfer up to 8 MiB in one transaction; the limit applies to each pass.
- Identical restoration and same-identifier recreation remain undetectable.
