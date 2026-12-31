# Capacity hold resolution

## Goal

Let the administrator release an eligible capacity hold from Songs. Keep the exact saved job, its source and publication journal, and all media files.

The worker or startup can create a hold when a save exceeds 524,288 bytes or cannot safely preserve evidence. The hold binds the diagnostic to the exact saved job bytes. It can also retain a saved journal after a failed publication update. Before this action, the operations guide described offline inspection and evidence preservation. It provided no supported way to clear a matching hold.

## Design

1. Open **Review capacity hold** on Songs. The signed-in administrator sees the saved diagnostic and job digest.
2. Enter a rationale and consent. The form binds the decision to the saved hold, source and latest History event. The session token protects the request against cross-site request forgery.
3. The service takes the database writer lock. It rechecks the form and refuses a changed hold or live attempt.
4. The service checks the saved job and its publication inputs, where applicable. For an interrupted active job, it tries the startup requeue save and then the worker reservation save. The reservation can increase the record size when the attempt count gains a digit. The service discards all trial changes, including History and revisions.
5. The service removes the hold and records the original reason, digest and rationale in History in one transaction. The queue can see released queued work. Restart the service to recover an interrupted active job.

The service rejects job numbers outside the supported range. If it refuses release, it shows a reason without private paths and logs the full error. The review still shows the saved hold diagnostic.

## Safety limits

- The diagnostic can describe a proposed update which the service never saved. The service cannot replay that update. Consent records the administrator's judgment after the checks that can run today.
- An invalid or changed digest, an oversized saved record, or protected evidence that fails existing save guards keeps the hold in place. A journal must still match the supported unused arrangement, the approved source and the owned file set. Exchanged and uncertain arrangements require offline inspection.
- Pause external file writers before release. Keep them paused until any publication or recovery for this job finishes, including after a restart. The database writer lock cannot stop external writes. If an external writer replaces the source after the recovery hash check, recovery can publish the older staged output.
- Before recovery changes publication files, the worker checks the live source against the approved hash under the publication writer lock. A changed or missing source keeps the job held and preserves its journal and files. This also applies to interrupted jobs without a capacity hold.
- A changed or unreadable job record or a changed hold record does not stop startup. The job stays held. When the saved bytes themselves make a release impossible, the page offers no release. It says how to continue: restore a data and output backup, or start with a new database. Preserve the database, its journal files, private staging and output. See [publication recovery](OPERATIONS.md#publication-holds-and-recovery).

## Checks

The table records the checks on this branch. All tests used the offline Linux runner `mf-test.sh` and synthetic fixtures. For each test row, pass the listed command as the runner's third argument.

| Check | Exit | Log |
| --- | --- | --- |
| `go test -count=1 -timeout=300s -run "^Test(CapacityHold\|.*CapacityHold\|EditionInterruptedActiveWithoutHoldRecoversJournal\|EditionStartupHoldsAfterEarlierRecoverySave\|StartupRecoveryKeepsOrderAndSaveBoundaries\|StartupSkipMigrationSurvivesHoldSaveFailure\|QueueReservationRollback\|QueueDoesNotReserveActiveJobTwice\|.*JournalRecovery)" ./internal/flow` | 0 | `capacity-hold-flow.log` |
| `go test -count=1 -timeout=300s -run "^Test(CapacityHold\|JobsCompact)" ./internal/web` | 0 | `capacity-hold-web-focus.log` |
| `GOOS=linux go vet ./...` | 0 | `capacity-hold-vet.log` |
| `gofmt -l internal/flow/{capacity_hold_resolution,capacity_hold_resolution_test,edition_capacity_hold}.go internal/web/{capacity_hold,capacity_hold_test,jobs,jobs_test,server}.go && git diff --check` | 0 | `capacity-hold-format.log` |
| `go test -count=1 -timeout=300s ./internal/web` | 1 | `capacity-hold-final.log` (partial) |
| `go test -v -count=1 -timeout=35s ./internal/web` | 1 | `capacity-hold-web-verbose.log` |

The full web check remains incomplete. The runner lacks `/usr/bin/opencc`. The eight failing conversion tests in the verbose run also failed on the base commit `474a1a7`. `TestInitialCapacityOrdinaryForm` also exceeded the shorter test limit on that commit. See `capacity-hold-web-baseline.log`. An additional web test, `TestPublishedChineseGenrePageReview`, needed the same tool and failed on the base commit. See `capacity-hold-web-genre-baseline.log`. The browser check was skipped as requested.

### Review fixes

| Check | Exit | Log |
| --- | --- | --- |
| Changed source after restart on `origin/main` at `fb67ad3`, before the fix | 1 | `capacity-review-baseline.log` |
| Stale source, reservation size, path disclosure and job number regressions, before the fixes | 1 | `capacity-review-red.log` |
| Exchanged journal and competing write with their guards removed in a disposable copy | 1 | `capacity-review-guard-red.log` |
| Focused flow and web tests after the fixes | 0 | `capacity-review-focused.log` |
| Expanded recovery tests after the fixes, including trial rollback and writer exclusion | 0 | `capacity-review-recovery.log` |
| `GOOS=linux go vet ./...` | 0 | `capacity-review-vet.log` |
| Changed Go file formatting and `git diff --check` | 0 | `capacity-review-format.log` |
| `go test -count=1 -timeout=480s ./...` | 1 | `capacity-review-suite.log` |
| OpenCC (Chinese text conversion tool) and older decode error baseline probes | 1 | `capacity-review-known-base.log` |
| `TestDiscoveryOutputDeniedAncestorInterleavings` alone | 0 | `capacity-review-discovery.log` |

The baseline worker published the saved stage after the input changed. It did so without a capacity hold. The fix retains the journal and keeps the publication writer lock across file changes.

The full run reported missing OpenCC and `TestReviewOversizedJobDoesNotMaskOlderDecodeError`. Both reproduced on the baseline. Pull request [#14](https://github.com/HenryQW/music-flow/pull/14) corrected the web test. Later Linux checks used an image with OpenCC installed. The flow package also reached its eight-minute limit during the discovery test. That test passed alone. That run did not complete the full suite. See the [current validation record](DELIVERY-PLAN.md#linux-verification).

The logs are in `/tmp/claude-1001/-tmp-magpie-claude-work-1001/ae0ae1da-b725-4512-8384-cb0df4a682d8/scratchpad/`.
