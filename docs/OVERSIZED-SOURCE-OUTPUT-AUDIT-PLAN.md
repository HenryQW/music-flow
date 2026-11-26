# Output audit when a source exceeds the scan limit

**Goal:** Detect an independently verified change to owned output when the source is too large to hash.

`inspectSource` refuses sources over 512 MiB before it checks output. `scanAbsentOutput` checks owned output for missing or inaccessible sources, but skips readable sources. Thus an oversized, readable source can leave an edited or missing output unheld.

## Constraints

- Use synthetic sparse files. Do not write to real source or output paths.
- Preserve the source size diagnostic and all source, output and saved evidence bytes.
- Hold only on a proven missing owned output or a stable hash mismatch.
- Confined file and directory witnesses must be rechecked under the existing writer lock. Refuse changes or ambiguous ownership.
- Do not claim source identity or health from a size or path witness.
- Keep unchanged output and unrelated jobs unchanged.

## Work

- [x] Reproduce the missed hold with a published synthetic job, a source larger than 512 MiB and edited or missing owned output. Confirm unchanged output is not held.
- [x] Add the smallest stable oversized-source witness to the independent output audit. Preserve cancellation and diagnostics.
- [x] Test source and output witness changes during the check and the save. Preserve all changed bytes and report uncertainty.
- [x] Run the focused synthetic output-audit regressions in the pinned offline Linux environment. Obtain independent review.

The isolated candidate passed the synthetic output and source regressions, static analysis and focused cancellation checks. The report at `/tmp/music-flow-output-audit.Lbw7UJXb/report.md` records commands and review findings. On the integrated candidate, 49 of 50 selected flow tests and all 17 selected web tests passed with the race detector; vet passed. One test exposed a race in its synthetic context hook. The corrected hook passed both affected subtests five times with the race detector, with no other files changed from the frozen candidate. Logs: `/tmp/music-flow-combined-validation-r50aLZZp/` and `/tmp/music-flow-race-fix-2naUQsVd/`.

A failed file close invalidates its hash witness. A real operating-system close failure was not reproduced; the classification check uses a synthetic error. Audit diagnostics retain up to eight earlier errors and preserve cancellation. The existing display truncates long diagnostics and marks the truncation; it can omit the specific additional-errors marker from displayed text while retaining it in the error chain.

See [output integrity](DISCOVERY-OUTPUT-INTEGRITY.md) for the existing audit and its boundaries.
