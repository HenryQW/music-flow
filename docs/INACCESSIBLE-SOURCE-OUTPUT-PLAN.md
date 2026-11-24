# Inaccessible source parent output review implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development. Track the task below.

**Goal:** Detect proven changes to owned outputs when an inaccessible source parent prevents ordinary discovery.

**Architecture:** Extend independent output discovery for a permission-denied ancestor. Retain source errors. Hold only a proven output discrepancy after the existing locked rechecks. A source access error never proves deletion or identity.

**Tech Stack:** Go, SQLite, Linux confined filesystem operations, generated audio fixtures.

**Spec:** `docs/PROPOSAL.md`, permanent output and external-change review.

## Global Constraints

- Preserve source files, owned output bytes, unknown job fields and manual decisions.
- Do not grant import, identity, metadata or processing authority.
- Keep symlinks, unsafe paths, ambiguous ownership, cancellation and stale observations fail-closed.
- No production, deployment, live media, credentials or new dependencies.
- Preserve the separately reported source permission error.

## Review Focus

- Inaccessible ancestor with a missing or changed owned file: hold only the proven discrepancy.
- Unchanged outputs: report the source error without changing the job.
- Source becomes readable or changes during checking: discard the stale observation.
- Output, saved job, queue or ownership changes during checking: discard the stale observation.
- Unsafe paths, cancellation and malformed ownership: preserve records and report the error.

### Task 1: Audit owned output when source ancestor access is denied

**Files:** Modify `internal/flow/discovery_outputs.go`, relevant `internal/flow/discovery_output_unreadable_test.go` and related atomic tests; update `docs/DISCOVERY-OUTPUT-INTEGRITY.md` and `docs/MILESTONES.md` with verified scope and limits.

**Interfaces:** Preserve `func (s *Store) outputSourceCheck(ctx context.Context, rel string) (outputSource, error)` and `func (s *Store) scanAbsentOutput(ctx context.Context, j Job, raw string) error`. Extend source state only as needed to distinguish the inaccessible-ancestor case.

- [x] Add non-root synthetic regressions for missing and changed output, intact output, stale source or output, malformed ownership and cancellation. Confirm the new missing-output case fails on the baseline.
- [x] Implement the smallest safe extension. Recheck the source state and all existing ownership, saved-job and filesystem witnesses inside the existing transaction. Treat inaccessible or unsafe source state as unknown, never as absence.
- [x] Run focused discovery-output tests and scoped static analysis in a non-root Linux container with no network. Preserve all source and output bytes.
- [x] Resolve the full offline suite failures and timeout. Before the review-snapshot digest change, six non-root flow groups passed for 1,381 listed top-level tests, the full web package passed, and the command package compiled with no test files. Static analysis and an independent combined review also passed. Record later checks and limits in `docs/DISCOVERY-OUTPUT-INTEGRITY.md` and `docs/MILESTONES.md`.
