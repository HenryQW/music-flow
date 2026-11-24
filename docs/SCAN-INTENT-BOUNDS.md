# Scan intent recovery limits

Recovery lists intent IDs without reading their bodies, in pages of at most 100 IDs. The next page starts after the last ID shown. Records added before that cursor require a return to the first page. It previews only SQLite blob values of at most 65,536 bytes. Each hexadecimal page shows at most 2,048 bytes from the same session-bound snapshot. Acknowledgement compares that snapshot with the current blob under the scan gate and SQLite writer transaction. It copies the database value into the audit before deleting the intent. It never removes staging entries.

A larger value, a non-blob SQLite storage class, a SQLite size error or an unreadable record remains held. The web page directs the administrator to offline investigation. Do not clear the intent or change staging until an exact, independently verified recovery method is available. Stop other database and staging writers before any investigation.

New scans use a random positive identifier. Under the SQLite writer lock, creation rejects identifiers already in the acknowledgement audit and refuses creation while any intent exists. It tries at most eight identifiers and reports failure without creating staging. A retired, unaudited identifier can be reused; the exact saved bytes still guard retirement. Manually inserted identifiers and acknowledgement row identifiers still use SQLite's existing schema and sequence behavior.

The driver exposes no public incremental blob interface. Guarded SQLite expressions and a per-connection SQLite length limit bound supported reads. The limit includes 8,192 bytes of row and audit overhead. The implementation does not recover oversized or non-blob records. A future design needs a supported connection-bound incremental reader, a bounded durable snapshot, storage-class preservation, and an atomic writer-locked comparison and audit. It must also handle interruption and resource exhaustion without releasing the hold.

The startup candidate also holds scans for invalid Lidarr reports and exposes their recovery on the same authenticated page. A separate saved preview protects each acknowledgement. Both audit tables retain records without an artificial aggregate quota. Disk space remains finite. Startup status and root validation continue to gate normal service routes. An unavailable report list does not prevent intent recovery.

## Integration checks

The following checks ran in foreground, network-disabled containers as user 10001. The repository and module cache were read-only mounts. The containers used synthetic test data.

| Check | Result | Temporary log |
| --- | --- | --- |
| `go test -p=1 -count=1 -timeout=120s ./internal/flow -run '^Test(ScanIntent\|ScanRecovery\|ScanCrash\|ScanUnrecorded\|Lidarr\|MalformedLidarr\|ReviewInvalidLidarr\|ReviewOversizedReport\|ReviewMalformedReport\|ReviewAuditLimit\|ReviewMissingRetry\|ReportPreviewAfterBoundedIntentRead\|StartupRecovery\|EditionCapacityHold)'` | Passed | `/private/tmp/music-flow-scan-integration-flow.log` |
| `go test -p=1 -count=1 -timeout=90s ./internal/web ./cmd/music-flow -run '^Test(ScanRecovery\|Startup\|Lidarr)'` | Passed | `/private/tmp/music-flow-scan-integration-web.log` |
| `go test -p=1 -count=1 -timeout=60s ./internal/flow -run '^Test(Followup\|DiscoveryStartupPeriodicAndImportConsent\|DiscoveryBoundedContinuationFailuresAndRestart\|ScanStaging\|ScanCleanupPreservesUnexpectedEntry)'` | Passed | `/private/tmp/music-flow-scan-integration-followup.log` |
| `go vet -p=1 ./...` | Passed | `/private/tmp/music-flow-scan-integration-vet.log` |

An earlier broader selection failed an unrelated imported-credit startup test because the container's Chinese conversion packages did not match the required versions. A later broad discovery selection timed out after two minutes. These runs do not establish full-suite success. A later synthetic browser check covered both recovery forms and responsive layout; see `/tmp/music-flow-recovery-fixed.Is4rXh9Y/evidence/REPORT.md`. Production, real-media and filesystem power-loss validation remain open.

## Startup ordering follow-up

Staging root validation now precedes queue initialization and interruption of abandoned album previews. Queue initialization still validates saved jobs before preview and job recovery writes. Synchronous startup returns a validation error. Recovery startup serves its hold while validation runs. The service gate gives unauthenticated requests a generic hold response.

The synthetic invalid-staging regression first failed because startup changed the raw preview and removed queue markers. After the fix, it passed for synchronous and asynchronous startup. It also checked normal preview and queue recovery after the staging root was repaired. Startup test fixtures now cancel the server, release blocked test openers, close idle client connections and capture goroutine stacks on a shutdown deadline.

| Check | Result | Temporary log |
| --- | --- | --- |
| `go test -p=1 -count=1 -timeout=100s ./internal/flow -run '^Test(StartupInvalidStagingPreservesPreviewAndQueue\|StartupRecovery\|JobReadErrorsPrecedeRecoveryAndQueue\|JobIDMismatchPrecedesRecoveryAndQueue\|StartupSkipMigrationSurvivesHoldSaveFailure\|Queue\|ChineseAlbumInterruptedReservationOnRestart\|ScanRecovery\|ScanIntent\|ScanCrash\|ScanUnrecorded\|MalformedLidarrReport\|ReviewAuditLimit)'` | Passed | `/private/tmp/music-flow-startup-order-flow.log` |
| `go test -p=1 -count=1 -timeout=90s ./internal/web ./cmd/music-flow -run '^Test(Startup\|ScanRecovery)'` | Passed | `/private/tmp/music-flow-startup-order-web.log` |
| `go test -p=1 -count=1 -timeout=30s ./internal/flow -run '^TestStartupInvalidStagingPreservesPreviewAndQueue$'` | Passed with the final marker comparison | `/private/tmp/music-flow-startup-order-final.log` |
| `go vet -p=1 ./...` | Passed | `/private/tmp/music-flow-startup-order-vet-final.log` |

Each check used a foreground, network-disabled container as user 10001. No cause is established for the earlier promotion shutdown timeout.

## Report evidence boundaries

Each report recovery operation checks out a connection and sets its SQLite length limit. The limit allows a 65,536-byte body, an 8,192-byte path and 8,192 bytes of record and audit metadata. The limit applies to complete SQLite rows, including an audit row.

A report preview stores the exact path and body bytes and their SQLite storage classes. The page shows the bytes as quoted strings and names both classes. Acknowledgement checks all four values in the writer transaction. The audit copies the original database values without casting them. Text and blob values are supported. Other storage classes, oversized values and rows that exceed the connection limit remain held for offline diagnosis.

Report pagination reads IDs before inspecting individual rows. An oversized row remains visible and does not hide a later report. A normal insert or update rejects a body that would exceed 65,536 bytes, including after unknown fields are merged.

| Check | Result | Temporary log |
| --- | --- | --- |
| Five report boundary regressions | Failed before the fix; passed after it | `/private/tmp/music-flow-report-bounds-red.log`, `/private/tmp/music-flow-report-bounds-green.log` |
| `go test -p=1 -count=1 -timeout=90s ./internal/flow -run '^Test(Report\|Review\|MalformedLidarr\|Lidarr\|Followup\|ScanRecovery\|ScanIntent\|StartupRecovery)'` | Passed | `/private/tmp/music-flow-report-bounds-flow.log` |
| `go test -p=1 -count=1 -timeout=60s ./internal/web ./cmd/music-flow -run '^Test(ScanRecovery\|Startup\|Lidarr)'` | Passed | `/private/tmp/music-flow-report-bounds-web.log` |
| `go test -race -p=1 -count=1 -timeout=90s ./internal/flow -run '^Test(ReportRecoveryStorageClassesAndExactBytes\|ReportRecoveryLimitsEveryConnection\|ReportRecoveryMaximumRowAudits\|ReportRecoveryLargeRowDoesNotHideLater\|ReportUpdateRejectsOversizedMerge\|ReviewMalformedReportChangedAfterPreview\|ReviewMalformedReportCannotBeAcknowledgedDuringIntent)$'` | Passed | `/private/tmp/music-flow-report-bounds-race.log` |
| `go vet -p=1 ./...` | Passed | `/private/tmp/music-flow-report-bounds-vet.log` |

The checks used a foreground, network-disabled container as user 10001. Inputs were synthetic.
