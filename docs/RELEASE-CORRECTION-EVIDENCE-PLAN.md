# Release correction evidence

## Goal

Preserve written original-credit evidence for each release field when a later correction changes a different field. Keep approved values, source identity, publication safeguards and existing historical records intact.

## Verified regression

Two synthetic release members received an album correction and then an album-artist correction. After restart, both corrected values and manual origins remained, but the first credit note was absent from both saved jobs. The focused regression failed in `/tmp/music-flow-correction-evidence-red.log`.

## Status

Implemented as a separate SQLite ledger and integrated locally on `work/correction-and-recovery`. The rejected embedded-history candidate stored notes in the job body, where malformed timestamps or duplicate keys can conceal corruption and bounded handling can refuse valid legacy records. The ledger leaves job bodies and their raw-evidence guards unchanged.

## Ledger design

| Part | Behavior |
| --- | --- |
| `job_lifetimes` | Maps the job row that holds an ID to an immutable lifetime. `AUTOINCREMENT` never reuses a lifetime. Triggers remove the mapping on insert or delete, so a reused ID receives a new lifetime. They reject job renumbering, including SQLite row identifier aliases. A lifetime is assigned on first capture or correction preview. |
| `release_correction_notes` | Append-only rows keyed by lifetime, with job ID, kind, release, preview, fields, note, approval time, observed source hash and capture time. |
| `applied` row | The note approved with a correction, including album conversion approvals. |
| `prior` row | The note on the saved job before a typed save replaces or clears it, such as a note saved before the ledger or copied by a source link. It is an observation, not a new approval. |
| Capture | In the same transaction as the job save, under the writer lock. Correction approvals record applied notes with their preview; the raw-evidence save guard captures displaced notes for corrections, identity approvals, links and cancellations. A failed save rolls back every row and keeps the preview. A prior note that the ledger could not read back (over 2,000 bytes, or an unknown or repeated field) refuses the correction and leaves jobs and preview unchanged. |
| Read | The History page shows 64 rows at a time, newest first, with links to earlier pages tied to the lifetime. It also shows a current legacy note that has not entered the ledger. Each text column is size-checked in SQLite before loading. An oversized or malformed row produces a warning; newer rows already read and History events remain visible. A bounded continuation passes that row, and each later page rechecks the damaged row by identifier and keeps the warning. Database and transaction failures remain errors. For an oversized job body or source, History still shows events and readable ledger notes, and states that job details and the current correction are unavailable. A held oversized body reports the hold and says its match and the publication journal cannot be checked safely. |
| Migration | Additive `CREATE ... IF NOT EXISTS` tables, index and triggers. Existing rows are not rewritten, and no lost note is reconstructed. |

Links and cancellations capture displaced notes under each affected job lifetime. A different-identity approval clears the body correction, but the ledger keeps the earlier rows as historical evidence. Notes never grant field authority: provider refresh, approval and save guards still read only the job body.

Release correction previews record member lifetimes and compare them under the writer lock. Later work can reuse the lifetime in ordinary approval checks to detect a deleted and recreated job with the same ID.

## Evidence

The integrated ledger and approval diagnostics passed offline race tests and vet. An authenticated browser check displayed all 70 synthetic notes across two pages without horizontal overflow at 375 and 1,440 pixels. See `/tmp/music-flow-ledger-integrated.1a4I6kkl/` and `/tmp/music-flow-ledger-browser.vSk6ZlCg/`. Earlier logs cover earlier candidates.

| Check | Exit | Log |
| --- | --- | --- |
| Partial History hiding raw correction issues, before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.xBmPfg/red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^Test(CorrectionHistory\|LegacyCorrectionEvidence\|LegacyChineseHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.xBmPfg/flow.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^Test(CorrectionHistory\|ReleaseCorrectionHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.xBmPfg/web.log` |
| `go vet -p=1 ./...` | 0 | `/tmp/music-flow-evidence-ledger-run.xBmPfg/vet.log` |
| `gofmt -l` for changed flow files | 2 on first read; 0 on retry, no output | `/tmp/music-flow-evidence-ledger-run.xBmPfg/format.log`, `/tmp/music-flow-evidence-ledger-run.xBmPfg/format-retry.log` |
| Malformed current correction hiding a duplicate note, before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.S7U4Bz/red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^Test(CorrectionHistory\|LegacyCorrectionEvidence\|LegacyChineseHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.S7U4Bz/flow.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^Test(CorrectionHistory\|ReleaseCorrectionHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.S7U4Bz/web.log` |
| `go vet -p=1 ./...` | 0 | `/tmp/music-flow-evidence-ledger-run.S7U4Bz/vet.log` |
| `gofmt -l` for changed flow files | 0, no output | `/tmp/music-flow-evidence-ledger-run.S7U4Bz/format.log` |
| Unknown fields masking invalid corrections before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.H8TRID/red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^Test(CorrectionHistory\|LegacyCorrectionEvidence\|LegacyChineseHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.H8TRID/flow-final4.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^Test(CorrectionHistory\|ReleaseCorrectionHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.H8TRID/web-final4.log` |
| `go vet -p=1 ./...` | 0 | `/tmp/music-flow-evidence-ledger-run.H8TRID/vet-final4.log` |
| `gofmt -l` on the latest changed Go files | 0, no output | `/tmp/music-flow-evidence-ledger-run.H8TRID/gofmt-final4.log` |
| Unknown current and prior correction fields before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.RlpsyW/unknown-red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestCorrectionHistory'` | 0 | `/tmp/music-flow-evidence-ledger-run.RlpsyW/history-final.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^Test(CorrectionHistory\|ReleaseCorrectionHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.RlpsyW/web-final.log` |
| Legacy correction wire and repeated correction tests | 0 | `/tmp/music-flow-evidence-ledger-run.RlpsyW/wire.log` |
| `go vet -p=1 ./...` | 0 | `/tmp/music-flow-evidence-ledger-run.RlpsyW/vet-final.log` |
| `gofmt -l` on the latest changed Go files | 0, no output | `/tmp/music-flow-evidence-ledger-run.RlpsyW/gofmt-final.log` |
| Broader flow test run | Interrupted after 60 seconds; no result | `/tmp/music-flow-evidence-ledger-run.RlpsyW/flow-green.log` |
| Invalid prior correction hidden by a malformed current correction, before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-wire-flow-red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestCorrectionHistory(MalformedCurrentKeepsPriorCorrectionWireChecks\|MalformedCorrectionDoesNotHideAmbiguousEvidence\|MalformedCorrectionDoesNotHideOtherErrors\|DatabaseFailuresAreNotPartial)$'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-wire-flow-green.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^Test(CorrectionHistory\|ReleaseCorrectionHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-wire-web-green.log` |
| `go vet -p=1 ./...` after the correction wire fix | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-wire-vet.log` |
| `gofmt -l` for the correction wire fix | 0, no output | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-wire-gofmt.log` |
| Ambiguous raw fields and damaged-row pagination before the fix | 1 each (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-flow-red.log` and `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-web-red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestCorrectionHistory(MalformedCorrectionDoesNotHideAmbiguousEvidence\|MalformedCorrectionDoesNotHideOtherErrors\|DatabaseFailuresAreNotPartial)$'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-flow-indexed-focused.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^Test(CorrectionHistory\|ReleaseCorrectionHistory)'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-web-indexed.log` |
| `go vet -p=1 ./...` after the indexed continuation change | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-vet-indexed.log` |
| `gofmt -l` for the review Go files | 0, no output | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-gofmt-final.log` |
| Broader focused flow run after the indexed change | Command timed out; no result | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-flow-indexed.log` |
| Focused flow and web before the indexed query change | 0 each | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-flow-final.log` and `/tmp/music-flow-evidence-ledger-run.MwFTct/review-two-web-final.log` |
| Malformed correction masking and extreme offset before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-flow-red.log` |
| Malformed ledger History before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-web-red.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run 'Test(CorrectionHistory\|ReleaseCorrection\|CorrectionLedger\|.*History)'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-flow-final.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/web -run 'Test.*(History\|Correction)'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-web-final.log` |
| `go vet -p=1 ./...` for the latest review fixes | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-vet-final.log` |
| Malformed correction diagnostic preserves original bytes | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-raw-final.log` |
| `gofmt -l` for review Go files | 0, no output | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-three-gofmt-final.log` |
| Four review findings before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-four-red.log` |
| Focused flow regressions after the first fix | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-four-green.log` |
| Focused web regressions after the first fix | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-web-green.log` |
| Broader flow tests before fixing a missing identifier in a synthetic fixture | 1 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-flow-suite.log` |
| Initial vet after the first fix | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-vet.log` |
| Flow and web tests before the malformed-timestamp fix | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-flow-final.log` and `/tmp/music-flow-evidence-ledger-run.MwFTct/review-web-final.log` |
| Vet before the malformed-timestamp fix | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-vet-final.log` |
| Malformed current correction timestamp before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-timestamp-red.log` |
| Release correction and History flow tests | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-flow-final2.log` |
| History web tests for pagination, limits, warnings and database errors | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-web-final2.log` |
| `go vet -p=1 ./...` after review fixes | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-vet-final2.log` |
| `gofmt -l` for changed Go files | 0, no output | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-gofmt-final.log` |
| Flow ledger, oversized History, hold and journal checks | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/history-flow-ledger-final.log` |
| Web History checks, including events, ledger notes and authentication | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/history-web-final.log` |
| `go vet -p=1 ./...` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/history-vet-final.log` |
| `gofmt -l` for changed Go files | 0, no output | `/tmp/music-flow-evidence-ledger-run.MwFTct/history-gofmt-final.log` |
| Oversized History body, source, hold and journal regressions before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/oversized-flow-red.log` and `/tmp/music-flow-evidence-ledger-run.MwFTct/oversized-web-red.log` |
| Row identifier, replacement and legacy-note regressions before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/review-red.log` |
| Pagination regression before the fix | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/pagination-red.log` |
| Identity approval regression on c69ce782, before the follow-up | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/identity-red2.log` |
| Legacy identity, link cancellation, rollback and ledger tests | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/identity-green.log` |
| Legacy link replacement and cancellation | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/link-replacement.log` |
| Regression on 621d2186, before the ledger | 1 (expected) | `/tmp/music-flow-evidence-ledger-run.MwFTct/red.log` |
| Five ledger tests | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/green.log` |
| Ledger and release correction tests with `-race` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/race.log` |
| `./internal/flow -run 'Correction\|Release'` | 1, only five tests that need the Chinese conversion packages missing from the race-probe image | `/tmp/music-flow-evidence-ledger-run.MwFTct/flow-correction.log` |
| Those five tests and `ChineseAlbum` in the commit-check image | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/flow-chinese.log` |
| `./internal/flow -run 'Link\|Cancel\|Approv\|History'` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/flow-link-approval.log` |
| `./internal/web` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/web.log` |
| `gofmt -l` and `go vet -p=1 ./...` | 0 | `/tmp/music-flow-evidence-ledger-run.MwFTct/vet.log` |

## Remaining gaps

- Ordinary approval checks do not yet use the lifetime to detect a deleted and recreated job with the same ID.
- A note lost before this change cannot be recovered. Unsupported or oversized legacy notes block a typed change that would erase them.
- Notes of a deleted job stay stored but have no display page. A malformed ledger row stays stored but cannot be displayed as a valid note.
- The History panel has no browser check yet. The race detector passed on an earlier candidate, before the final History fixes.
- The unsharded `./internal/flow` package was not run; it times out.

## Earlier plan notes

Synthetic interleavings reproduced stale recipient and membership approvals in ordinary and bulk approval. An initial snapshot fix passed those tests but retained unbounded raw group bodies and was withdrawn. The ordinary recipient and group guards now use fixed-size integrity digests and check membership and date evidence under the writer lock. Bulk approval and other composer interleavings remain open. Ordinary approval can read composer authority at five conditional sites. Synthetic tests confirmed that the existing save guard refuses removal or a meaningful credit change for accepted mappings. Existing hold and profile checks can still read an oversized marked body before capacity refusal; moving that check would hide safety errors.

### Rejected embedded candidate

- Trace all readers of release correction evidence, conversion history, source links, cancellation and identity changes. Check saved-record bounds and unsupported records.
- Consider retaining the existing latest correction and appending the previous exact record to ordered history before replacement. Existing records remain readable without a bulk rewrite. Check whether the existing saved-job size limit is sufficient before adding a new history quota.
- Preserve field association, link and cancellation snapshots, different-identity boundaries and conversion evidence. Retained historical notes must not become current field authority.
- Under the database writer lock, compare the exact preview, membership and saved member bodies before applying and deleting the preview. Check link and cancellation writes too. The existing `saveIfBody` shows the repository's writer-lock pattern.
- Guard current, historical, conversion and linked correction evidence against unknown, duplicate and malformed fields before typed saves. Apply the existing 512 KiB actual-body limit to these records. Capacity failure must leave the preview and all jobs unchanged.
- On linking, retain both histories without implying a global order and snapshot the incoming history for cancellation. A different identity must not inherit prior authority. Keep existing conversion `PriorCorrection` evidence unchanged.
- Show retained notes as historical evidence, with field, release and time. Do not imply that an old note proves a later value.
- Implement in an isolated checkout. Keep the regression and add focused cases for the affected lifecycle boundaries.
- Review the combined change independently. Run offline synthetic tests and relevant checks before integration.

## Review findings

- The first candidate can refuse startup when a saved correction history has an unsupported type. Isolate only safely identified rows, preserve their exact bytes and protect their publication journals.
- Its transaction check compares every job body. Narrow it only if the affected rows and every relevant release membership can still be checked under the writer lock.
- The follow-up isolates unsupported correction types and scopes writer-locked checks to affected jobs and their release or source folder. It still needs to inspect unrelated rows to establish membership. An unrelated row with invalid Unicode or ambiguous membership therefore blocks the review rather than being silently ignored.
- The first queue timestamp fix refused every oversized correction record. Synthetic restart passed before that fix and failed after it: `/tmp/music-flow-correction-oversized-restart-baseline.log` and `/tmp/music-flow-correction-oversized-restart-red.log`. A later isolated check bounded SQLite's normalized correction objects and passed focused tests, but review found additional safety and availability gaps.
- Synthetic restart checks confirmed that matching holds can hide invalid numeric, null or array timestamps, including hidden corrupt fields. An isolated follow-up covers those cases and duplicate correction timestamps, but large held rows still hide identity, source and revision errors. The queue candidate is not integrated.
- In the isolated queue candidate, a valid correction object over 512 KiB blocks startup, and repeated SQLite tree scans hold the writer lock for quadratic time. A scanner investigation found no small implementation with proven Go decoder equivalence and bounded memory. The main checkout's source-column guards and DATE transaction guard passed focused synthetic tests. A later date-evidence snapshot fix passed three change-and-restore regressions, the Go race detector and independent review. Four pair-read interleaving tests passed and failed when the corresponding guards were disabled.
- The simplest proposed remedy for both queue limits is a single bounded scan of the original job bytes. It must match Go's JSON key folding, duplicate, integer, Unicode and timestamp behavior, including long fractional seconds. Its equivalence is unproven; do not replace the current guard until focused differential and restart checks pass.
- Existing correction-bearing records over 512 KiB, or with unknown fields, can now refuse typed saves. This protects their bytes but restricts legacy operations. Link cancellation must show the refusal before confirmation. A safe general editor for oversized records is not part of this slice.
- The combined pre-fix flow run failed five top-level tests on these legacy cases. A separate worker corrected the cancellation preview and synthetic fixtures. A later combined candidate passed all six flow groups and the full web package before subsequent snapshot changes; see `docs/DISCOVERY-OUTPUT-INTEGRITY.md`.
- A synthetic browser check of the removed embedded-history prototype displayed both notes as text without executing markup. The current interface does not show that removed history panel.

## Boundaries

Do not alter source files, real media or live services. Do not change or discard historical evidence to satisfy a new format. Existing lost notes cannot be reconstructed from a later correction.
