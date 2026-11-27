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

The existing Review contract permits ordinary saved jobs larger than the initial-library limits. The Review list decodes every row in its original order to detect corrupt records, including those outside the displayed page. Each page retains display fields for up to 100 tracks awaiting review. The older-reviews link starts with the next matching database row key. A single saved record or display field can still be large. Selected-job reads retain legacy unbounded reads. Detail pages stream link targets in descending decode order and retain compact projections, but each job body is still transferred and decoded without a size limit. Large rows and large target projections can consume memory proportional to their saved data. The SQLite driver copies each complete text value into Go, and existing validation decodes complete JSON records. Pagination alone cannot bound an individual field. A fully compatible bound needs a tested streaming storage, validation and rendering design; a fixed cap or read-only hold would restrict currently valid jobs. The earlier 512 KiB limit is specific to initial-library admission and does not justify such a restriction here. Optional release comparisons remain bounded and report incomplete results when they cannot inspect every relevant row.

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
- [ ] Bound the Review list, selected job and link targets while preserving valid legacy access. Optional release comparisons now report incomplete results without inferring missing targets.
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
