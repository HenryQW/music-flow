# Release correction evidence

## Goal

Preserve written original-credit evidence for each release field when a later correction changes a different field. Keep approved values, source identity, publication safeguards and existing historical records intact.

## Verified regression

Two synthetic release members received an album correction and then an album-artist correction. After restart, both corrected values and manual origins remained, but the first credit note was absent from both saved jobs. The focused regression failed in `/tmp/music-flow-correction-evidence-red.log`.

## Plan

The embedded-history candidate remains unaccepted. A separate SQLite evidence table is under design; it can record notes without enlarging job bodies. Numeric job IDs can be reused, so evidence needs a durable lifetime key and a safe migration before it can be displayed. Existing History rows use only numeric job IDs and cannot prove a lifetime after reuse. Synthetic interleavings reproduced stale recipient and membership approvals in ordinary and bulk approval. An initial snapshot fix passed those tests but retained unbounded raw group bodies and was withdrawn. The ordinary recipient and group guards now use fixed-size integrity digests and check membership and date evidence under the writer lock; final combined checks and review are running. Bulk approval and other composer interleavings remain open. Ordinary approval can read composer authority at five conditional sites. Synthetic tests confirmed that the existing save guard refuses removal or a meaningful credit change for accepted mappings. Existing hold and profile checks can still read an oversized marked body before capacity refusal; moving that check would hide safety errors. Preserve both sides of old links and mark observations separately from new approvals. Commit evidence, job changes and preview consumption together. Do not infer notes that were already lost.

### Embedded candidate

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
