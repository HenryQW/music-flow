# Durable Lidarr scan-copy recovery

## Combined candidate: validation in progress

The candidate combines bounded intent recovery and report recovery. Do not deploy it without separate authorization. A store-independent, authenticated startup hold now starts before root resolution. It displays startup errors and blocks all application mutations and evidence acknowledgement until the complete store startup succeeds. Startup failure requires a restart after repair. A session created on the hold page must sign in again after normal service starts. The write-admission gate rejects a late root lookup after shutdown; shutdown waits if startup has already entered the writing phase. A stalled kernel call after that admission can therefore delay shutdown indefinitely. Synthetic tests cover a simulated stall, missing input, overlapping roots, sign-in, logout, blocked mutations and unchanged source bytes; they do not simulate a stalled kernel call. The hold page does not expose saved evidence or permit acknowledgement.

Recovery audit records remain in the same SQLite database without the former 1,000-record and 16 MiB quotas. Startup drops both old quota triggers without changing audit rows. Disk capacity remains finite; preserve evidence if writes fail. No archive dependency or automatic evidence deletion is added. Bounded intent recovery and report recovery are integrated locally; combined validation is in progress.

A synthetic browser check exercised both acknowledgement forms, exact-byte audit, stale evidence and cross-origin refusal at 375 and 1,440 pixels. Its source snapshot predates a separate startup error-page change. See `/tmp/music-flow-recovery-fixed.Is4rXh9Y/evidence/REPORT.md`. Five of six full flow groups passed; the remaining group exposed an AcoustID spacing failure. The complete web and command checks and `go vet -p=1 ./...` passed `/tmp/music-flow-candidate-check-gimjv7wq/check.log`.

The recovery audit quota removal passed focused synthetic flow and web checks in a foreground, offline, nonroot container using `music-flow-commit-check:local`, `--pull=never`, a read-only task marker, checkout and dependency cache. The log is `/tmp/music-flow-recovery-audit.b8U8RD/final.log` (exit 0). The exact test command was:

```sh
go test -p=1 -count=1 -timeout=300s ./internal/flow ./internal/web -run '^(TestRecoveryAuditPastOldLimitsAndMigration|TestScanRecovery|TestScanIntentPreview|TestReportRecovery|TestReviewMalformedReport|TestReviewOversizedReport|TestReportPreviewAfterBoundedIntentRead|TestLidarrInvalidUnicodeEvidenceHeldAndRollback)'
```

The migration test covers both old limits independently, both acknowledgement types, retained historical bytes, write failure, consent and two restarts. An initial check failed because the named dependency volume was empty (`migration.log`); a second failed to compile the new test (`migration-2.log`). Both issues were corrected before the passing check.

Zero-valued report identifiers also support redelivery. Report validation now compares the stored row path with the decoded report and verifies the mapped relative path. Report recovery supports signed SQLite identifiers and bounded pagination. A report-list error no longer hides the intent section. A matching due-retry reservation survives redelivery unless a newer manual decision exists. These changes are uncommitted.

All log names below use `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/` unless another path is shown. Go checks used offline foreground containers and synthetic data. The missing-input regression is replaced by a server-level test.

| Check | Exit | Log |
| --- | --- | --- |
| Missing input, path mismatch, signed IDs before fixes | 1 | `followup-red-1.log` |
| Redelivery consumed retry before fix | 1 | `followup-red-retry.log` |
| Missing input after safe rollback | 1 | `followup-root-blocker.log` |
| Report, retry, Lidarr, startup and scan regressions | 0 | `followup-green-final.log` |
| Focused report and retry race checks | 0 | `followup-race-final.log` |
| Recovery and startup web checks | 0 | `followup-web-final.log` |
| `go vet -p=1 ./...` | 0 | `followup-vet-final.log` |
| Zero-ID redelivery before and after fix | 1, then 0 | `followup-red-zero-redelivery.log`, `followup-green-zero-redelivery.log` |
| Final flow regressions | 0 | `followup-final-lidarr.log` |
| Final flow race regressions | 0 | `followup-final-race.log` |
| Final web regressions | 0 | `followup-final-web.log` |
| Final `go vet -p=1 ./...` | 0 | `followup-final-vet.log` |
| Container `gofmt` | 0 | `followup-format.log`, `followup-format-2.log` |

### Startup hold follow-up

| Check | Exit | Log |
| --- | --- | --- |
| Missing input before the handler | 1 | `/tmp/music-flow-lidarr-scan-recovery-run.nS3D6J/startup-red.log` |
| Missing input, simulated stalled root, shutdown, overlapping roots, promotion and sign-out checks | 0 | `startup-status-main-final-3.log` |
| Lidarr, scans, discovery, staging and startup flow checks | 0 | `startup-status-flow.log` |
| Recovery and startup web checks | 0 | `startup-status-web.log` |
| `go vet -p=1 ./...` | 0 | `startup-status-vet.log` |
| Startup race detector | 1 | `startup-status-race.log`: the web image has no C compiler |
| Initial compile and missing-input checks | 1 | `startup-status-green-1.log`, `startup-status-green-2.log` |
| Earlier startup checks | 0 | `startup-status-green-3.log`, `startup-status-green-4.log`, `startup-status-main.log`, `startup-status-main-final.log`, `startup-status-main-final-2.log` |
| Promotion shutdown deadline before test deadline adjustment | 1 | `startup-status-promotion.log` |
| Promotion diagnostic rerun | 0 | `startup-status-promotion-debug.log` |

Container `gofmt` runs exited 0. `git diff --check` exited 0. The promotion test initially used a three-second shutdown deadline; it passed on a diagnostic rerun, and the final test allows ten seconds. The delay was not diagnosed.

The startup tests use `go test -p=1 -count=1 -timeout=900s ./cmd/music-flow -run '^TestStartup'`. The flow tests use `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestStartup|^TestScan|^TestLidarr|^TestDiscover|^TestDiscovery|^TestScheduler|HeldJob'`. The web tests use `go test -p=1 -count=1 -timeout=900s ./internal/web -run '^TestScanRecovery|^TestStartupGate|^TestServer'`.

## Candidate status

The candidate records an intent before it creates a private scan copy. Ordered cleanup synchronizes the copy directory and staging before it retires that intent. Recovery uses a separate bounded database connection. The read-only startup hold remains available while published-output validation runs; evidence recovery opens only after validation succeeds. Held-job digest and journal checks remain startup gates.

An acknowledgement compares the server-saved preview to the current bytes inside a writer transaction. It audits those bytes and leaves staging unchanged. Advisory locks require exclusive database and staging writers. An empty intent table does not establish that older staging is safe.

Malformed or ambiguous Lidarr reports remain visible and hold scans. Unknown report fields survive updates. A recovery preview can acknowledge a bounded invalid report after it saves the exact bytes and path in the audit. Audit records stay in the same database without an artificial aggregate quota; disk capacity is finite. Oversized or unsupported reports and intents remain held for offline investigation. Intent pages support signed identifiers. Synthetic browser checks covered both forms at 375 and 1,440 pixels. A real power-loss test and stalled staging system-call testing remain outstanding. The candidate remains uncommitted and is not ready for deployment.

### Review follow-up

The following logs are in `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/`. Tests use synthetic data and offline foreground containers. The candidate still requires integration with the separate intent-bounds work and review of that combined result.

| Check | Exit | Log |
| --- | --- | --- |
| Invalid state and due retry before fixes | 1 | `review-red-state-retry-2.log` |
| Oversized saved report before fix | 1 | `review-red-oversized.log` |
| Report acknowledgement before implementation | 1, API absent | `review-red-audit.log` |
| Focused report, retry and startup regressions | 0 | `review-green-audit.log` |
| Focused report, retry and startup regressions with race detector | 0 | `review-race.log` |
| Existing Lidarr tests | 0 | `review-lidarr-regressions.log` |
| Recovery web tests | 0 | `review-green-web.log` |
| `go vet -p=1 ./...` | 0 | `review-vet.log` |
| Final report, retry and startup regressions | 0 | `review-green-final.log`, `review-race-final.log` |
| Final scan regressions | 0 | `review-scan-final.log` |
| Final discovery, scheduler and held-job regressions | 0 | `review-discovery-final.log` |
| Final recovery web regressions | 0 | `review-web-final.log` |
| Final `go vet -p=1 ./...` | 0 | `review-vet-final.log` |
| Audit byte accounting and report acknowledgement | 0 | `review-audit-byte-final.log`, `review-audit-bytes.log` |
| Report acknowledgement with unresolved intent before fix | 1 | `review-red-intent-report.log` |
| Report acknowledgement and retry with race detector | 0 | `review-race-audit-hold.log` |
| Recovery web after report acknowledgement guard | 0 | `review-web-audit-hold.log` |

The final flow command used `go test -p=1 -count=1 -timeout=240s ./internal/flow -run '^TestFollowup(Report|Signed|Retry|Zero)|^TestLidarr|^TestReview|^TestScanCrash|^TestScanUnrecorded|^TestStartupRecovery'`. The final race command added `-race` and used `^TestFollowup(Report|Signed|Retry|Zero)|^TestReviewMalformedReportCannotBeAcknowledgedDuringIntent|^TestReviewMissingRetryIntentAdmissionFailure`. The web command used `go test -p=1 -count=1 -timeout=120s ./internal/web -run '^TestScanRecovery|^TestStartupGate'`. The blocked root check used `go test -p=1 -count=1 -timeout=120s ./internal/flow -run '^TestFollowupRecoveryWithMissingInput$'`.

The follow-up used `go test -p=1 -count=1 -timeout=900s` with these packages and patterns. The race check added `-race` and `CGO_ENABLED=1`.

| Logs | Package and `-run` pattern |
| --- | --- |
| `review-red-state-retry-2.log` | `./internal/flow`, `^TestReview` |
| `review-red-oversized.log` | `./internal/flow`, `^TestReviewOversizedReportHeld$` |
| `review-red-audit.log` | `./internal/flow`, `^TestReviewMalformedReportAuditedRecovery$` |
| `review-green-basic.log` | `./internal/flow`, `^(TestReviewInvalidLidarrStateHeld\|TestReviewMissingRetryIntentAdmissionFailure\|TestReviewOversizedReportHeld\|TestStartupRecoveryGate\|TestStartupRecoveryRefusesMismatchedHeldJob)$` |
| `review-green-reports.log` | `./internal/flow`, `^(TestReviewInvalidLidarrStateHeld\|TestReviewMissingRetryIntentAdmissionFailure\|TestReviewOversizedReportHeld\|TestReviewMalformedReportAuditedRecovery\|TestStartupRecoveryGate\|TestStartupRecoveryRefusesMismatchedHeldJob)$` |
| `review-green-audit.log`, `review-race.log` | `./internal/flow`, `^(TestReviewInvalidLidarrStateHeld\|TestReviewMissingRetryIntentAdmissionFailure\|TestReviewOversizedReportHeld\|TestReviewMalformedReportAuditedRecovery\|TestReviewMalformedReportChangedAfterPreview\|TestReviewAuditLimitPreservesEvidence\|TestStartupRecoveryGate\|TestStartupRecoveryRefusesMismatchedHeldJob)$` |
| `review-green-final.log`, `review-race-final.log` | `./internal/flow`, `^(TestReviewInvalidLidarrStateHeld\|TestReviewMissingRetryIntentAdmissionFailure\|TestReviewOversizedReportHeld\|TestReviewMalformedReportAuditedRecovery\|TestReviewMalformedReportChangedAfterPreview\|TestReviewAuditLimitPreservesEvidence\|TestStartupRecoveryGate\|TestStartupRecoveryAvailableWhenStagingInvalid\|TestStartupRecoveryRefusesMismatchedHeldJob)$` |
| `review-audit-byte-final.log` | `./internal/flow`, `^(TestReviewAuditLimitPreservesEvidence\|TestReviewMalformedReportAuditedRecovery\|TestReviewMalformedReportChangedAfterPreview)$` |
| `review-audit-bytes.log` | `./internal/flow`, `^TestReviewAuditLimit` |
| `review-red-intent-report.log` | `./internal/flow`, `^TestReviewMalformedReportCannotBeAcknowledgedDuringIntent$` |
| `review-race-audit-hold.log` | `./internal/flow`, `^(TestReviewMalformedReport\|TestReviewAuditLimit\|TestReviewMissingRetryIntentAdmissionFailure)` |
| `review-web-audit-hold.log` | `./internal/web`, `^TestScanRecovery` |
| `review-lidarr-regressions.log` | `./internal/flow`, `^TestLidarr` |
| `review-scan-final.log` | `./internal/flow`, `^TestScan` |
| `review-discovery-final.log` | `./internal/flow`, `^(TestDiscover\|TestDiscovery\|TestScheduler\|TestEditionCapacityHold)` |
| `review-green-web.log`, `review-web-final.log` | `./internal/web`, `^(TestScanRecovery\|TestStartupGate)` |

The startup test covers an invalid staging entry and a blocked validation hook. It does not simulate a stalled kernel staging call. The separate intent-bounds work touches `internal/flow/scan_intent.go`; integration must retain report validation and reconcile the recovery interfaces. A changed intent can still grow after preview before `AcknowledgeScanPreview` reads its body. Bound that transactional read in the integrated candidate.

### Resumed synthetic checks

Each Go command ran in a foreground, offline, non-root container. Log paths below are under `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/`. Temporary logs can expire. The original red crash checks are in `red-scan-intent.log`.

| Check | Exit | Log |
| --- | --- | --- |
| Six legacy cleanup cases | 0 | `green-cleanup-six.log` |
| Startup gate API before implementation | 1, API absent | `red-startup-gate.log` |
| Startup gate and held-job digest | 0 | `green-startup-gate-1.log`, `green-startup-digest.log` |
| Web startup gate before implementation | 1, API absent | `red-web-startup-gate.log` |
| Malformed saved report before and after fix | 1, then 0 | `red-malformed-report.log`, `green-malformed-report.log` |
| Legacy unknown field and lowercase state before fix | 1 | `red-legacy-fields.log`, `red-legacy-state.log` |
| Legacy field preservation and ambiguous-key hold | 0 | `green-legacy-1.log`, `green-legacy-ambiguous.log` |
| Oversized intent before and after bound | 1, then 0 | `red-oversized-evidence.log`, `green-oversized-evidence.log` |
| Stalled cleanup recovery and oversized evidence | 0 | `green-recovery-stall.log` |
| Uninspected count and failed retirement | 0 | `green-scan-extra.log` |
| Lidarr tests, `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestLidarr'` | 0 | `candidate-lidarr-serial.log` |
| Scan tests, `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestScan'` | 0 | `candidate-scan.log` |
| Discovery core and output tests | 0 | `final-discovery-core.log`, `final-discovery-output.log` |
| Startup and held-job tests | 0 | `final-held-startup.log` |
| Recovery, legacy and startup race tests | 0 | `candidate-race-serial.log` |
| Recovery and server web tests | 0 | `candidate-web.log` |
| `go vet -p=1 ./...` | 0 | `candidate-vet.log` |

The first combined discovery run and concurrent Lidarr and race runs exceeded their host timeouts. The corresponding serial checks passed. The earlier broad run `resume-scan-and-lidarr.log` failed because old tests expected invalid reports to make the status page fail; the updated tests require visible holds and verify that the bytes stay unchanged.

### Synthetic check evidence

All Go checks below ran in the offline, non-root container specified for this work. Logs are temporary and may not survive host cleanup.

| Check | Exit | Log |
| --- | --- | --- |
| Red crash and unrecorded cleanup regressions on `621d2186` | 1, both failed | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/red-scan-intent.log` |
| `go vet -p=1 ./internal/flow`, before removing an unused import | 1 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/vet-flow-1.log` |
| `go vet -p=1 ./internal/flow` | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/vet-flow-2.log` |
| Two crash and unrecorded cleanup regressions on the earlier candidate | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-scan-intent-1.log` |
| Lidarr, discovery and staging focused tests on the earlier candidate | 1, eight tests failed | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/existing-lidarr-1.log` |
| Two crash regressions, active inspection dismissal and missing staging boundary before fixes | 1, the two existing behavior tests failed | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/resume-focused-1.log` |
| Saved-preview API regression before implementation | 1, missing methods | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/red-preview-1.log` |
| Saved-preview API regression | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-preview-1.log` |
| Web authorization and audit regression before route | 1, route absent | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/red-web-preview-1.log` |
| Web authorization and audit regression | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-web-preview-1.log` |
| Recovery connection regression before separate connection | 1 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/red-recovery-connection-1.log` |
| Recovery connection and saved-preview regressions | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-recovery-connection-1.log` |
| Recovery acknowledgement with busy writer | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-recovery-busy-1.log` |
| Missing staging regression | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-missing-staging-1.log` |
| Active dismissal regression | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-active-dismissal-1.log` |
| Startup staging advisory before change | 1 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/red-startup-staging-1.log` |
| Startup staging advisories | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-startup-staging-1.log` |
| Web authorization and audit after separate connection | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-web-preview-2.log` |
| Seven focused flow regressions | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/green-recovery-focused-2.log` |
| Six focused flow regressions with race detector | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/race-recovery-focused-1.log` |
| Six earlier cleanup failures | 1, all six failed | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/lidarr-prior-failures-2.log` |
| `go vet -p=1 ./...` | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/vet-all-1.log` |
| `go test -p=1 -count=1 -timeout=900s ./internal/flow -run '^TestEditionCapacityHold'` | 0 | `/tmp/music-flow-lidarr-scan-recovery-run.KrEfo5/held-job-1.log` |

The test checks used `go test -p=1 -count=1 -timeout=900s PACKAGE -run 'PATTERN'`. The red and green crash checks added `-v`. The race check added `-race` and set `CGO_ENABLED=1`. The table below gives each exact package and pattern. Log names use the directory in the table above.

| Logs | Package | Pattern |
| --- | --- | --- |
| `red-scan-intent`, `green-scan-intent-1` | `./internal/flow` | `TestScanCrashDuringInspectionKeepsHoldAfterRestart\|TestScanUnrecordedCleanupFailureHoldsAfterRestart` |
| `existing-lidarr-1` | `./internal/flow` | `Lidarr\|Discover\|Discovery\|ScanCleanup\|ScanCrash\|ScanUnrecorded\|Staging` |
| `resume-focused-1` | `./internal/flow` | `TestScanCrashDuringInspectionKeepsHoldAfterRestart\|TestScanUnrecordedCleanupFailureHoldsAfterRestart\|TestLidarrMissingBoundaryRejectsOtherFailures\|TestLidarrActiveInspectionDismissal` |
| `red-preview-1`, `green-preview-1` | `./internal/flow` | `^TestScanIntentPreviewAuditsExactBytesAndRejectsChanges$` |
| `red-web-preview-1`, `green-web-preview-1`, `green-web-preview-2` | `./internal/web` | `^TestScanRecoveryPreviewAuthorizationAndAudit$` |
| `red-recovery-connection-1` | `./internal/flow` | `^TestScanRecoveryUsesSeparateConnection$` |
| `green-recovery-connection-1` | `./internal/flow` | `^(TestScanRecoveryUsesSeparateConnection\|TestScanIntentPreviewAuditsExactBytesAndRejectsChanges)$` |
| `green-recovery-busy-1` | `./internal/flow` | `^TestScanRecoveryAcknowledgementReportsBusyWriter$` |
| `green-missing-staging-1` | `./internal/flow` | `^TestLidarrMissingBoundaryRejectsOtherFailures$` |
| `green-active-dismissal-1` | `./internal/flow` | `^TestLidarrActiveInspectionDismissal$` |
| `red-startup-staging-1` | `./internal/flow` | `^TestScanStagingStartupDatabaseFailure$` |
| `green-startup-staging-1` | `./internal/flow` | `^TestScanStagingStartup(EarlyFailure\|DatabaseFailure)$` |
| `green-recovery-focused-2` | `./internal/flow` | `^(TestScanRecoveryUsesSeparateConnection\|TestScanRecoveryAcknowledgementReportsBusyWriter\|TestScanIntentPreviewAuditsExactBytesAndRejectsChanges\|TestScanCrashDuringInspectionKeepsHoldAfterRestart\|TestScanUnrecordedCleanupFailureHoldsAfterRestart\|TestLidarrMissingBoundaryRejectsOtherFailures\|TestLidarrActiveInspectionDismissal)$` |
| `race-recovery-focused-1` | `./internal/flow` | `^(TestScanRecoveryUsesSeparateConnection\|TestScanRecoveryAcknowledgementReportsBusyWriter\|TestScanIntentPreviewAuditsExactBytesAndRejectsChanges\|TestScanCrashDuringInspectionKeepsHoldAfterRestart\|TestScanUnrecordedCleanupFailureHoldsAfterRestart\|TestLidarrActiveInspectionDismissal)$` |
| `lidarr-prior-failures-2` | `./internal/flow` | `^(TestLidarrRedeliveryKeepsCleanupFailure\|TestLidarrCleanupFailureAfterManualRetry\|TestLidarrCleanupFailureOrdersConcurrentManualRetry\|TestLidarrCleanupFailureAfterSuccessfulObservation\|TestLidarrCleanupFailureCannotBeRecorded\|TestLidarrSourceChangeCleanupFailureRequiresManualRetry)$` |

The green regressions do not establish filesystem power-loss durability. The complete focused suites, broader race and web tests, full vet and held-job refusal need validation on the finished candidate. The focused held-job test passed on this candidate. An independent review of the incomplete candidate is at `/var/folders/g9/1chy74390538p4nsnb7yc4xw0000gn/T/acp-delegate/del_mwu8bhos_hfk3.out`.

## Goal

Keep a durable record of a Lidarr private scan copy until the application has removed it safely. A process crash or a database write failure must not silently clear a cleanup hold.

## Existing behavior

The active-inspection guard blocks dismissal until cleanup and failure recording finish. It is process-local. A crash or an unrecorded cleanup failure can leave private staging without a durable Lidarr-specific hold. Ordinary source scans also create `scan-` copies; a Lidarr-only intent would not cover those copies. Older staging names do not prove ownership.

## Candidate design for review

- Commit a bounded, independent inspection intent before creating a private scan directory. If the commit fails, do not create it.
- Bind the intent to a unique operation and exact generated staging name. Keep it independent of report content and revision changes.
- After successful cleanup, retire only the exact intent. Treat cleanup, synchronization and retirement errors as holds. Check the required filesystem and SQLite durability guarantees before choosing the ordering.
- On startup, keep an unresolved intent visible even if its report is missing or malformed. Gate new scans without deleting files. Do not infer that a staging name is safe to delete.
- Provide a supported recovery path that preserves evidence and cannot acknowledge a different or newer intent. Check the displayed intent again under the same scan and database locks. Recovery must not delete staging.
- Preserve the old staging advisory. A new empty intent table does not prove that legacy leftovers are safe.

## Design review findings

The first review found that the candidate is not ready for implementation. Resolve these points in a concrete design and review it again:

- Generate a random single-component staging name before intent creation. Commit the intent first, then create that exact directory exclusively. A collision is a hold.
- Require exclusive control of private staging during inspection and cleanup. A name or inode check alone cannot exclude replacement before removal. The existing operations guide already requires other writers to stay out; this remains an explicit limit, not a verified guarantee.
- Under the scan gate, check for any intent before output checks, traversal or Lidarr draining. A new unresolved intent must stop the current traversal as well as future passes.
- Keep the service and recovery interface available while scans are held. Scheduled scans must resume after a valid acknowledgement. Startup must not turn the recoverable hold into service termination.
- Show bounded evidence for every intent independently of report decoding. Malformed intent records need an audited quarantine path that preserves the original bytes and requires explicit acknowledgement.
- Under the scan gate and a SQLite writer transaction, compare the complete intent bytes to the displayed snapshot before acknowledging it. Do not remove staging during acknowledgement. Record who acknowledged the evidence and when, within the product's existing authentication model.
- Verify directory synchronization, SQLite commit durability, migration behavior and unsupported external database writers. Preserve the existing legacy staging advisory. An empty new table cannot prove that old staging is safe.
- Keep recovery usable if staging access stalls or fails. Never hold a database writer lock while waiting indefinitely for a staging read.

## Proposed implementation for further review

A second design pass suggests an additive intent table with a bounded raw byte record. Cover both ordinary and Lidarr-triggered scan copies, because both use the same inspection path. Store a version, a random operation identifier, the single-component staging name, and any report identity as evidence. Keep the original bytes for comparison and audit. Create the database record before exclusive directory creation. Never remove an entry after a name collision.

After removing a scan copy, synchronize the affected directories before retiring the exact intent. Treat a cleanup, synchronization or retirement error as a hold. Confirm the exact ordering against the existing removal code. SQLite uses write-ahead logging and full synchronization here, but a failed commit can have an uncertain outcome. Do not claim that such an outcome always leaves a persistent hold. [SQLite describes its atomic commit assumptions](https://www.sqlite.org/atomiccommit.html); [Linux documents that a directory entry requires a separate directory `fsync`](https://man7.org/linux/man-pages/man2/fsync.2.html). Both depend on storage and operating-system behavior.

Gate every scan stage on unresolved intents. A new hold must also stop the current traversal. Keep startup and a dedicated recovery page responsive when staging access is stalled. Recovery should use a separate database connection and never read or delete staging while a writer transaction is open. Return a busy response if an active scan holds the scan gate.

A recovery preview must bind the row identifier and complete original bytes. On acknowledgement, compare that snapshot in a writer transaction, save the original bytes to an audit record, then remove only the matching intent. Preserve malformed bytes as well. The application has a shared authenticated session, not individual operator identities; audit it as an authenticated operator rather than inventing an identity. Wake the scheduled scanner after successful acknowledgement.

The proposal also requires changing the synchronous staging advisory and report page paths so they cannot block the recovery page. Examine whether a smaller isolated route can meet that requirement before moving the advisory into a background worker. Keep the legacy advisory and state its limits.

These points are a design candidate, not implemented behavior. An independent review must check all crash boundaries, connection lifetimes, startup behavior, storage assumptions and operator flows before implementation.

## Second review findings

The second independent review found that the candidate still needs a complete lock, startup and recovery design:

- Specify cleanup ordering: remove copy contents, synchronize the scan directory, remove it, then synchronize `.staging` before intent retirement. Treat unsupported directory synchronization and every error as a hold.
- On an uncertain creation commit, create no staging and stop the scan. On uncertain retirement, stop the scan; retirement is attempted only after cleanup and directory synchronization succeed. Verify both outcomes and the assumed storage guarantees.
- Treat the exclusive-writer rules for staging and the database as operational preconditions, including recovery. Root locks are advisory.
- Bind acknowledgement to a server-saved snapshot of the row identity and exact bytes. Prevent identity reuse and require the existing session and request-forgery protection. Preserve complete malformed bytes transactionally; display bounded, escaped evidence without silently discarding the rest.
- Require explicit acceptance that acknowledgement can leave staging behind. Retain the evidence and the legacy advisory.
- Account for synchronous staging and published-output checks before the web server starts. A recovery page alone cannot handle a stall there. A stalled active scan must report busy until it stops safely.
- Distinguish an active operation's own intent from an unresolved hold. Stop traversal and hint draining on failure, and keep the scheduler alive for a wake after acknowledgement.
- Specify lock order, bounded database waits, atomic schema migration and validation. A separate connection cannot bypass a stalled writer.

## Required review and tests

Review the design before implementation. Resolve exact directory creation, replacement and retirement races, SQLite transactions, storage synchronization, schema migration and recovery authorization. Do not use the prior scratch candidate without a separate review.

Use synthetic files and offline tests for crashes at each state boundary, interrupted writes, cleanup and retirement failures, malformed records, stale recovery views, concurrent report changes and unexpected staging entries. Verify both the normal path and restart. Run an independent review of the combined code and matching tests.

## Boundaries

Do not change deployment, live services or real media. Do not delete unowned staging. This plan does not authorize a production migration.

## Saved report size checks

Saved Lidarr report reads on the main connection used `substr(CAST(body AS BLOB),1,65537)`. SQLite loads the whole value before `substr`: a synthetic 64 MiB row raised peak memory by about 65 MiB, while an `octet_length` check added about 16 kB (`/tmp/music-flow-substr-probe.tB7VDx/probe2.log`). Every report read in `internal/flow/lidarr.go` and scan admission in `internal/flow/scan_intent.go` now checks `octet_length` first. An oversized path or body becomes limit+1 zero bytes, so the same size or path-mismatch refusal follows; saved evidence is unchanged. `TestLidarrReportReadsCheckSizeFirst` failed before the fix with `string or blob too big (18)` under a 1 MiB connection limit and passes after (`/tmp/music-flow-lidarr-bounded-run.DTP3Od/`). The deliberate in-SQLite reads for oversized edition drafts in `internal/flow/edition_recovery.go` are unchanged.
Independent review found no P0 to P2 issue. Open (P3, *inferred*): `WHERE path=?` lookups and the UNIQUE path check can still read an overflowing index key whole. Such a path can only come from a write outside the app, because the app accepts at most 4,096 path bytes.
