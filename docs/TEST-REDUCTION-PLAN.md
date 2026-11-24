# Test suite reduction

## Objective

Reduce redundant and low-value tests while retaining distinct regressions for business rules, security and data loss. Preserve current uncommitted product changes.

## Method

- Record the initial test inventory and examine candidates against their remaining coverage.
- Remove redundant cases and checks of framework or presentation details; keep independent failure modes and boundary checks.
- Run focused tests for each changed case and its retained counterpart. Record exact results and any remaining acceptance gaps here.

## Baseline

Before edits, source inspection counted 1,500 top-level flow tests, 217 web tests and six command tests. Parameterized subtests add further cases.

## Status

- Removed a duplicate title-conversion parser test. The shared parser retains all three ambiguous-input cases.
- Reduced the collection approval matrix from 20 to 14 cases. Both approval paths, all outcomes and later search after failure and success remain covered.
- Removed three repeated null-count parser calls, two repeated AcoustID cancellation combinations, two artist-wrapper cases, two duration overflow cases and two duplicate storefront runs. The distinct boundaries and shared paths remain covered.
- Moved a duplicate lyric-provider escaping check into the existing protected-form test and retained its consent-control check.
- Ran shared published-artist form-shape refusals once across provider orders. Both orders retain successful refresh, stale evidence and applicable consent checks.
- Focused validation passed with no skips: 60 flow test and subtest results and 15 web results, `/tmp/music-flow-test-reduction-validation/run.m8JTVNyg/summary.txt`. The published-artist test passed with 29 results and no skips, `/tmp/music-flow-web-test.4tnqoJ/test.log`. Independent review found no actionable loss in the first set of reductions.
- The first validation worker ran against the wrong worktree and was canceled; its container exited and its results do not count.
- This is a small reduction: two top-level tests, 32 repeated subtest cases and three repeated parser calls. Kept conversion-order and approval-path combinations because their interactions affect accepted metadata.
- Further cuts require a broader coverage review; the earlier full-suite acceptance gap remains open.
