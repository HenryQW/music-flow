# Bulk approval group snapshot

## Goal

Keep a bulk approval from using stale folder or release membership after a concurrent writer changes a peer job. Preserve the admitted preview, jobs and History when the check fails.

## Evidence and constraints

- `/tmp/music-flow-bulk-group-repro-current.log` records six synthetic stale approvals against the integrated recipient and preview guards. Folder and release members entered, left or changed their bodies; unchanged cases passed.
- The bulk path limits requests to 1,000 jobs, 512 KiB per job and 8 MiB total job data. A group guard must retain these limits across every database read.
- The ordinary group check reads unbounded source and body columns, so it cannot be reused directly for bulk approval.
- Recipient, preview and composer guards are integrated. Manual date evidence is covered; provider date evidence is not tested.
- Equal bytes restored between reads or records recreated with identical identifiers need durable generation records to detect.

## Next

The reviewed guard and its tests are integrated in `internal/flow/initial.go`. It compares bounded source and body snapshots before and under the writer lock. Focused synthetic tests and a mutation check passed in `/tmp/music-flow-bulk-group-focused.log` and `/tmp/music-flow-bulk-group-mutation.log`. Independent review found no implementation defect. Reviewer-requested approved-peer and changed-recreation cases passed with ordinary and bulk transaction tests on the integrated candidate in `/tmp/music-flow-group-merged-20261123.log`. A separate manual date evidence test passed for unchanged, changed and removed evidence in `/tmp/music-flow-bulk-date-main-20261123.log`; provider date evidence was not tested. The integrated group, date, recipient and ordinary transaction tests passed with the Go race detector in `/tmp/music-flow-group-integrated-race-20261123.log`.

The full offline run after composer integration listed 1,413 flow tests in six groups (`/tmp/music-flow-composer-full-20261124/`). Five groups and the web package passed. `TestInitialExactSaveBoundary/total` failed because its filler rows lacked a body `Source`. Those rows share the selected track's folder, so the guard refused them as ambiguous peers; ordinary approval refuses such rows too. The fixture now saves a matching `Source`. The seven tests that use it passed in `/tmp/music-flow-fill-fixture-20261124.log`.

P3 fixed: a peer whose saved SQL and body sources already disagree, and did not change during review, gets the ordinary approval refusal `job N source "...": cannot determine job membership`. A peer that changes during review still gets "a track changed during review; preview again". Both refusals change no job, History or preview. Red: `/tmp/music-flow-p3-diagnostics-run.RY1g1o/red.log`. Green: `/tmp/music-flow-p3-diagnostics-run.RY1g1o/green.log`, `/tmp/music-flow-p3-diagnostics-run.RY1g1o/focused-commit-check.log`.
