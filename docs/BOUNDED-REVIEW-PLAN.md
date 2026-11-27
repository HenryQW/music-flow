# Bounded Review Reads Implementation Plan

> **For agentic workers:** Use subagent-driven development for each task. Preserve existing uncommitted work and do not commit without resolving unrelated changes.

**Goal:** Bound database transfers on the shared Review response while preserving saved evidence and useful review behavior.

**Architecture:** Trace Review rendering and its callers. Reuse existing bounded SQLite reads where their contracts fit. Refuse an unsafe comparison explicitly when a complete result cannot be read safely; never silently omit a potentially relevant job.

**Tech Stack:** Go, SQLite, Go templates, existing Linux test image.

**Spec:** `docs/PROPOSAL.md` and `docs/QQ-MUSIC-PLAN.md`.

## Global Constraints

- Never alter source media, production state, or unrecognized user changes.
- Preserve approval, hold, journal, identity, source and review semantics.
- Do not infer absence, identity or authority from inaccessible or oversized records.
- Do not introduce a global limit that silently drops valid saved records.
- Keep existing user input, raw records and History intact on refusal.
- Use offline synthetic tests and the existing pinned image.

## Current compatibility limit

The Review list keeps a derived SQLite index of membership and display fields. Opening the store atomically installs the index and marks all current jobs for validation. Inserts and body updates from any SQLite connection invalidate the affected entries in the same transaction. The next list request decodes those jobs newest first, including jobs outside the requested page. It reads bodies without the SQLite writer lock, in batches of at most 64 jobs. A batch ends after the job that brings its bodies to 4 MiB, so one large job can make a batch larger than 4 MiB together with earlier jobs. A short write transaction installs each batch. It installs a projection only while the job still has the decoded body, so a concurrent change stays pending. When another SQLite connection holds the lock (`SQLITE_BUSY`), the refresh stops and the remaining jobs stay pending; other install errors fail the list. One read-only page snapshot decodes any pending jobs itself, so a decode failure still fails the list with the `List` error. Review membership follows the saved job state, including jobs with a separate capacity hold.

The total, 100 displayed tracks and first omitted row key come from one snapshot. A page with current entries reads at most 100 cached summaries of 65,536 bytes each. When a summary exceeds that size, the page reads that displayed job in full. The cache limit never restricts access to a legacy job. Counting still visits matching keys. The first list request after open and later batches of changed jobs can require unbounded validation work.

Selected-job reads and detail-page link targets still transfer complete bodies. Optional release comparisons report an incomplete result when a relevant row cannot be checked safely.

### Review list verification

The focused Linux run passed seven flow tests and six web tests. A separate writer with no busy timeout commits while a cold list refresh is between its body reads and its install; the page shows the committed title. In a second test, the writer commits a change and then holds the lock while the refresh, with no busy timeout, tries to install; the page shows the committed rows and the cache stays empty. The instrumented SQLite driver observed a transfer above 524,288 bytes for a newly changed job. After an insert from another connection, the next list returned both jobs without another transfer above that size.

| Package | Test selection |
| --- | --- |
| `internal/flow` | `^TestReview(JobsPreservesListBehavior\|ReadConcurrentOversizedJob\|ListLegacyHoldAndReplacement\|ListRefreshAllowsSeparateWriter\|ListInstallYieldsToHeldWriterLock)$` |
| `internal/flow` | `^Test(QueueStartupBeforeTriggerInstallation\|EditionCapacityHoldRestartAndEditedRow)$` |
| `internal/web` | `^TestReview(PagesKeepOlderTracksReachable\|Oversized.*)$` |

## Review Focus

- Oversized target row: refuse before transferring unbounded values in optional comparisons; preserve ordinary Review access.
- Oversized unrelated or ambiguous member: report incomplete comparison, never infer membership.
- Oversized relevant member: do not offer stale release values or destroy evidence.
- Concurrent replacement after an initial read: reject or show a safe incomplete view.
- Supported normal and legacy data: preserve existing review and error ordering.

### Task 1: Bound the Review response

**Files:** `internal/flow/release_reuse.go`, `internal/flow/relationship_draft.go`, `internal/web/server.go`, `internal/web/relationship_draft.go`, and focused flow/web tests as needed.

**Interfaces:** Keep existing public review contracts unless a bounded, read-only variant is necessary. Use the existing QQ Music bounded reader only where its admission contract applies.

- [x] Trace each caller and reproduce excessive transfers with a separate SQLite writer and an instrumented driver.
- [x] Read unchanged Review list pages from validated display summaries. Preserve large displays and exact pagination.
- [ ] Bound selected-job and link-target reads while preserving valid legacy access.
- [x] Bind the displayed comparison to the displayed job observation, including same-revision changes from another SQLite writer.
- [x] Check QQ Music save and album-history byte admissions without materializing oversized values.
- [x] Run synthetic regressions and existing review, release-value, relationship and QQ Music tests.
- [x] Independently review the implementation, fix verified findings and rerun affected checks.

The combined race run passed 49 flow and 17 web tests and failed one synthetic context hook. The corrected hook passed both affected cases five times under the race detector. Vet passed. The frozen checkout and current checkout differed only in that test among the files checked at that point. Logs: `/tmp/music-flow-combined-validation-r50aLZZp/` and `/tmp/music-flow-race-fix-2naUQsVd/`. A later Review list change passed `TestReviewJobsPreservesListBehavior` and `TestReviewReadConcurrentOversizedJob` under the race detector; `/tmp/music-flow-reviewjobs-verify.XXXXXXXX.log` records the command and results.

### Task 2: Validate and continue

**Files:** `docs/QQ-MUSIC-PLAN.md`, `docs/MILESTONES.md`, `docs/DELIVERY-PLAN.md`, `progress.md` as applicable.

- [ ] Run the full flow suite on the integrated candidate and record exact results and skips.
- [ ] Review the combined change and update durable evidence and limits.
- [ ] Choose the next independently actionable proposal gap; record blockers and continue without production or provider access.
