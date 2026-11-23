# Independent output integrity

## Blocked source ancestor addition

Discovery can assess saved owned outputs when a source ancestor denies lookup.
It also checks a searchable input root that denies directory reads.
It retains the separate source permission error and never treats that error alone as source absence.
Only a stable missing output or hash mismatch can create a hold.
The transaction rechecks the raw job, ownership, queue eligibility, output witness and observable source-directory witnesses.
Restored ordinary source access, a changed observable directory, a visible symlink, stale output or cancellation discards the observation.

The blocked directory hides all remaining source components.
The audit cannot detect hidden symlinks, hidden replacements or changes within deeper hidden directories.
It therefore makes no claim about hidden source identity or path safety and grants no import or processing authority.
Visible unsafe paths remain errors. Changes after the last filesystem check also remain possible.
These limits mean hidden-source change and hidden-symlink refusal cannot be verified under the same denied access.

Non-root Linux synthetic regressions reproduced missing output, input-root access and stale directory-witness gaps.
The corrections passed the selected discovery-output tests, `go vet ./internal/flow`, and the Go race detector.
A source-reappearance test also passed after the scoped suite started.
Independent reviewers identified the root and directory-witness gaps; subsequent task and combined reviews found no actionable issue.
The full offline suite did not pass: three edited-hold tests reported saved-digest mismatches, and the flow package exceeded its 600-second limit.
The corrected flow tests passed in `/tmp/music-flow-combined-final-check.log`. A fourth known web test now checks refusal of edited held evidence and separately checks history rendering; it passed in `/tmp/music-flow-held-profile-history.log`.
The combined candidate before the review-snapshot digest change passed six offline, nonroot flow test groups covering an inventory of 1,381 top-level tests. The full web package and `go vet -p=1 ./...` also passed. The command package compiled with no test files. A combined independent review found no actionable issue. See `/tmp/music-flow-isolation-final-shards-20261123/`, `/tmp/music-flow-isolation-final-web-20261123/web.log`, `/tmp/music-flow-isolation-final-cmd.log` and `/tmp/music-flow-isolation-final-vet.log`.

An earlier complete offline rerun reached the flow package's 1,200-second timeout without a reported test failure before the timeout. The active test had run for six seconds; this does not establish that it hung. The web package passed in 333.188 seconds, and the overall command exited 1. See `/tmp/music-flow-full-suite-recheck-20261123/full-suite.log`. The captured original output is in `/tmp/music-flow-source-audit.qmYKpb/full-suite-recovered.log`.

| Check | Command or evidence |
| --- | --- |
| Discovery-output tests and static analysis | `go test ./internal/flow -run '^TestDiscovery(AbsentSourceOutput|Output)' -count=1 && go vet ./internal/flow`; exit 0, `/tmp/music-flow-source-audit.qmYKpb/final-after-parent.log`. |
| Focused race detector | `sh /tmp/music-flow-race-probe-20261123/run.sh`; exit 0, `/tmp/music-flow-race-probe-20261123/race.log`. |
| Missing parent reappears | `go test ./internal/flow -run '^TestDiscoveryOutputSearchOnlyRootMissingParentReturns$' -count=1`; exit 0, `/tmp/music-flow-source-audit.qmYKpb/transition.log`. |

The commands ran without network access as a non-root Linux user against generated media.
The checkout and module cache were read-only in the containers.

## Earlier combined acceptance (before blocked ancestor addition)

| Check | Result and scope |
| --- | --- |
| Full offline suite | VERIFIED: `go test -p=1 -count=1 -timeout=600s ./...` passed as a non-root user. Log: `/tmp/music-flow-output-wrap-full.gh95KK`. |
| Static analysis | VERIFIED: `go vet -p=1 ./...` passed as a non-root user. Log: `/tmp/music-flow-output-wrap-vet.P6ocIL`. |
| Focused race checks | VERIFIED: Discovery flow and web tests passed. Log: `/tmp/music-flow-continuation-37cf-race.log`. |
| Independent reviews | VERIFIED: Atomic source witnessing and diagnostic continuation passed separate rechecks. |
| Synthetic browser | VERIFIED: Authenticated handlers passed focused checks at 390 and 1440 pixels. |

The first browser check found long diagnostics overflowing at 390 pixels.
The stylesheet correction wraps scan-callout paragraphs without clipping their saved text.
The repeat used generated media, genuine permission and database failures, and a private handler bridge.
It checked four formerly overflowing states at both widths, with independent database and file audits.
The first repeat had a fixture-witness failure; a fresh corrected repeat passed.
Its evidence directory is `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-wrap-a49546a1-repeat-gz825zir`.
The browser worker reached its session-size limit after writing the evidence; an independent reviewer checked the artifacts.
The check did not record browser-wide network traffic or exercise the production daemon.
Temporary evidence can expire; this section records its scope and result.

NOT CHECKED: Full-suite race checks, live or remote filesystems, real media, players, assistive technology, the exact release image and production acceptance.

## Current scan-continuation correction

VERIFIED: Real-action red tests reproduced lost job-specific evidence after a later pass stopped before another row error.
The final remaining-row query also replaced earlier evidence with its own failure.
VERIFIED: `scanAbsentOutputPass` restored its latest error from combined `Problem` text, which could contain only the interruption.
Its final query used a separate replacement path.

The smallest correction adds one optional saved field in the existing discovery record.
It changes no database schema, dependency, publication decision or source/output safety check.

| Saved field or behavior | Current rule |
| --- | --- |
| `RowProblem`, the last row-error text | Retain the latest job-specific evidence independently of pass interruptions. |
| `Problem`, the displayed diagnostic | Combine that row text with only the current `SCAN` interruption. |
| Missing `RowProblem` in an older record | Preserve opaque `Problem` text when `Errors` is positive; otherwise start with no row error. |
| Present empty `RowProblem` | Explicitly record that the cycle has no row error. |
| Healthy continuation | Remove the previous pass interruption; retain the last row evidence and error count. |
| New row error | Replace earlier row evidence with that current row; increment the existing count once. |
| New cycle | Clear both diagnostic roles and earlier counts through the existing cycle reset. |
| Diagnostic bounds | Keep each saved diagnostic within 1024 bytes; reserve 240 bytes and one separator for current `SCAN`. |
| Older long text | Truncate only its displayed row portion while interrupted; retain its saved bounded row text for healthy continuation. |
| Current native causes | Preserve current row and interruption objects through `errors.Is` and `errors.As`. |
| Earlier passes and restart | Restore row text only; never reconstruct permission, cancellation or native database error identities from text. |

VERIFIED: No diagnostic classification parses label-like text supplied by paths or native messages.
An older combined record cannot identify its separate roles reliably.
It therefore retains opaque earlier text, including any old interruption already embedded there.
Repeated new interruptions do not append to that saved text.
NOT CHECKED: Evidence already overwritten by an older implementation cannot be reconstructed by this correction.

```mermaid
flowchart LR
    A[Saved last row text] --> B[Begin pass without previous interruption]
    B --> C{Current row error?}
    C -->|Yes| D[Replace last row text and increment count]
    C -->|No| E[Keep last row text and count]
    D --> F[Add only current SCAN interruption if present]
    E --> F
    F --> G[Save bounded diagnostic and existing cursor]
```

### Synthetic regression boundaries

VERIFIED: Each pagination case first publishes generated audio and lyrics through approval and processing.
A genuine long source path denies reads under the non-root runtime.
Cases independently add unreadable output, an actual History trigger refusal, or both.
The first 100-row page saves those distinct causes before any continuation interruption.

| Boundary | Verified observation |
| --- | --- |
| Cancellation before another row | Returned error and reopened saved progress retain the earlier job and distinct causes plus current `SCAN`. |
| Repeated interruption and reopen | No diagnostic growth, no new row admission and no inflated evidence-error count. |
| Next-row query failure | A generated table rename during a real output hash fails the following query; its native error remains live. |
| Final remaining-row query failure | The same existing descriptor-aware context coordinates failure of the real remaining-row query after the 100th admitted row. |
| Query recovery | Restore the generated table before reopen; later cancellation replaces the query interruption, not earlier row evidence. |
| Later different row error | Report the later job and cause without attributing old permission, output or History failures to it. |
| Fairness | Finish the frozen 205-owner cycle, hold the later discrepant owner, then admit the 206th arrival only after wrap. |
| Cycle reset | Finish a clean next cycle with zero prior errors and no retained diagnostic. |
| Current cancellation during output read | Keep current permission and cancellation identities; preserve the row's actual cancelled output check after transient `SCAN` clears. |
| Older saved statuses | Continue partial, running and error records with zero errors, opaque row text or long multibyte row text. |
| Preservation | Compare raw jobs, History, queue views, source witnesses and generated bytes; retain existing safety regressions. |

The fixtures restore only their generated outputs before reopen to avoid the separate startup-integrity hold.
The tests account explicitly for startup acknowledgement of durable job-change marks.
Later legitimate holds add their own change marks without queueing publication.
No production fault-injection interface, alternate database driver or timing sleep was added.
The existing 100-row admission, fixed cycle boundary, cooperative deadline and source traversal remain unchanged.

### Current commands and evidence

VERIFIED: Focused tests and the relevant race run each passed 59 top-level tests, with zero failures and zero skips.
All runtime checks used user/group 10001, read-only source/dependency mounts and disabled external networking.
The cached runtime was `music-flow-check:dev`; the cached race compiler was `golang:1.27.3-bookworm`.
Only disposable caches, generated synthetic stores and task-created race binaries were writable.

| Check | Exit | Evidence under `/tmp/` |
| --- | --- | --- |
| Runtime and standard-library probes | 0 | `music-flow-continuation-37cf-probe.log`, `music-flow-continuation-37cf-interface.log` |
| Final pre-implementation pagination red | 1, expected | `music-flow-continuation-37cf-red-final.log` |
| All new regressions against read-only original-source overlay | 1, expected | `music-flow-continuation-37cf-red-complete.log` |
| First pagination green | 0 | `music-flow-continuation-37cf-green-first.log` |
| Legacy and current-cancellation boundaries | 0 | `music-flow-continuation-37cf-green-boundaries.log` |
| Focused flow/web tests, scoped static analysis and formatting | 0 | `music-flow-continuation-37cf-final-focused.log` |
| Relevant race build and execution | 0 | `music-flow-continuation-37cf-race.log` |
| Checkout preservation | 0 | `music-flow-continuation-37cf-preservation.log`, `music-flow-continuation-37cf-final-status.log` |

The earlier development logs are `music-flow-continuation-37cf-red.log` and `music-flow-continuation-37cf-red-reproduction.log`.
Those drafts exposed fixture-ordering and startup change-mark expectations, which were corrected before the final red run.
They are not acceptance evidence.
The complete temporary-file inventory is `music-flow-continuation-37cf-artifacts.log`.
Temporary evidence can expire; this section retains the commands, scope and result.

The offline wrapper is `/tmp/music-flow-continuation-37cf-offline.sh`.
Its exact body follows; the existing shared-options table defines each option and environment setting.

```sh
#!/bin/sh
set -u
exec docker run --rm --pull never --network none --read-only --user 10001:10001 \
 --cap-drop ALL --security-opt no-new-privileges \
 --mount "type=bind,source=$PWD,target=/src,readonly" \
 --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
 --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
 --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
 --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
 music-flow-check:dev "$@"
```

The original-source wrapper adds only this read-only mount after the dependency mount:

```sh
--mount type=bind,source=/tmp/music-flow-continuation-37cf-original-discovery_outputs.go,target=/src/internal/flow/discovery_outputs.go,readonly
```

The exact test and analysis invocations were:

```sh
# Final red before implementation, followed by the first green after implementation.
sh /tmp/music-flow-continuation-37cf-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputDiagnosticContinuation$' ./internal/flow
sh /tmp/music-flow-continuation-37cf-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputDiagnostic(LegacyContinuation|CurrentCancellation)$' ./internal/flow
# Red recheck uses the original implementation without replacing checkout files.
sh /tmp/music-flow-continuation-37cf-original.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputDiagnostic(Continuation|LegacyContinuation|CurrentCancellation)$' ./internal/flow
sh /tmp/music-flow-continuation-37cf-offline.sh sh -c '
 id
 go test -v -count=1 -timeout=240s -run "^Test(Discovery|Queue|Startup|SourceIntegrity|UnsafePublication|Jobs)" ./internal/flow ./internal/web
 tests=$?; echo "focused tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
 go vet ./internal/flow ./internal/web
 vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
 formatted=$(gofmt -l internal/flow/discovery_outputs.go internal/flow/discovery_output_diagnostic_test.go)
 test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
sh /tmp/music-flow-continuation-37cf-race.sh
```

The final pre-implementation red and first green used the byte-identical earlier wrapper, `/tmp/music-flow-unreadable-offline.sh`.
Formatting used the cached runtime's `gofmt` output for only the two changed Go files.
The source mount remained read-only; the host copied formatter output back only when it differed.
The scoped formatting logs are `music-flow-continuation-37cf-gofmt-discovery_outputs.go.log` and `music-flow-continuation-37cf-gofmt-discovery_output_diagnostic_test.go.log`.

The race script uses the earlier exact race-container settings, including the read-only source and dependency mounts.
It compiles both binaries with the cached compiler, then runs them in the cached runtime.
Its exact command bodies were:

```sh
go test -c -race -o /out/flow.test ./internal/flow && go test -c -race -o /out/web.test ./internal/web
id
/tests/flow.test -test.v -test.count=1 -test.timeout=240s -test.run="^Test(Discovery|Queue|Startup|SourceIntegrity|UnsafePublication|Jobs)" && /tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^Test(Discovery|Queue|Startup|SourceIntegrity|UnsafePublication|Jobs)"
```

The script removes only its two generated binaries after success.
No image was pulled, published or deployed; no provider or external model service was called.

### Current scope and preservation

VERIFIED: Only `internal/flow/discovery_outputs.go`, `internal/flow/discovery_output_diagnostic_test.go` and this document changed during this task.
All 294 baseline files outside those three paths remain byte-identical.
This includes the complete `docs/OPERATIONS.md` and its independent non-root `runuser` update.
The baseline status, index, head, branch, file digests and three original scoped files use `/tmp/music-flow-continuation-37cf-baseline-*` or `-original-*`.
The existing dirty status, staged bytes, branch and head remain unchanged.
No staging, commit, branch change, worktree, production operation or real-media access occurred.
This is direct shared-checkout work, not isolated integration.

The combined candidate passed full offline tests, independent review and the scoped synthetic browser checks above.
NOT CHECKED: Live/remote filesystems, real media, player behavior, release-image and production acceptance.
Kernel calls and lock waits still have no hard cancellable wall-clock guarantee.
External filesystem changes after the final witness remain possible.
The repeated offline setup can become `scripts/check-discovery-integrity.sh` in a separate authorized change.

## Earlier evidence boundary: PRE-CONTINUATION-FIX

Every section below records an earlier candidate, including all earlier full-suite, review and browser evidence.
Those results are **PRE-CONTINUATION-FIX**, not acceptance of the current scan-continuation correction.


## Atomic permission witness and independent diagnostic correction

VERIFIED: The reviewed permission witness had a TOCTOU gap, a time-of-check/time-of-use race.
A parent rename followed by an in-root symlink could preserve the source inode between `regularPath` and `Lstat`.
A deterministic synthetic red test established both the unsafe witness and an actual false Held save during finalization.
VERIFIED: Long genuine source paths also hid independent output and History-save failures behind whole-message truncation.
The returned scan error lost its native error chain as well.

The correction makes the smallest shared native-read change and keeps the existing audit workflow.
It adds no dependency, provider request, approval, repair, queue action or source/output write.
`docs/OPERATIONS.md`, including the separately edited non-root `runuser` command, remains byte-identical to this task's starting checkout.

### Atomic metadata boundary

VERIFIED: The installed `unix.Openat2` interface and cached Linux headers define the required native flags and resolve rules.
A non-root, network-disabled probe verified the actual runtime behavior before implementation.
The source witness now comes from `openRegularMetadata`, not a path precheck followed by `Lstat`.
Both initial observation and locked finalization use this same helper.

| Native setting | Meaning and observed result |
| --- | --- |
| `O_PATH` | Obtain a metadata-only descriptor; `f.Stat` succeeds on the generated unreadable regular source. |
| `O_CLOEXEC` | Close the descriptor on program replacement. |
| `RESOLVE_BENEATH` | Confine resolution beneath the supplied root descriptor. |
| `RESOLVE_NO_SYMLINKS` | Refuse symlinks during resolution, including parent and final-component symlinks in the runtime probe. |
| Existing regular-file validation | Refuse a generated named pipe after descriptor-based type inspection; never read or block on it. |
| Inaccessible parent | Keep the actual permission failure; do not infer source absence or authorize output evidence. |

The shared helper retains ordinary read flags and directory semantics unchanged.
Successful metadata reads supply a descriptor-based `f.Stat` witness; all paths close their opened descriptors.
The witness still compares inode, size and modification/change times during finalization.
A metadata-open failure after an earlier permission error remains an uncertain source, not a newly absent source.
Readable and absent source handling remain unchanged; cancellation discards evidence.
The 100-row durable admission, 15-second cooperative limit, raw ownership guards and independent traversal/notification behavior remain unchanged.

The red test used a real cooperative cancellation checkpoint between the old precheck and `Lstat`.
That checkpoint now runs immediately before the atomic metadata open and remains useful for cancellation.
A test context coordinates fixture operations at that checkpoint without replacing native calls or relying on sleeps.
Parent-swap fixtures independently confirm unchanged source inode and modification/change witnesses through the in-root alias.
Final-component cases also check rejection at observation and finalization.
Additional controls cover unchanged bytes, inaccessible parents, non-regular files, source readability and cancellation at final metadata acquisition.
Existing real-action regressions retain concurrent raw/state, queued/active and pending-journal checks.

### Independent bounded diagnostic components

VERIFIED: Each current component receives at most 240 bytes before joining.
The four reserved component slots and row prefix fit within the existing 1024-byte audit diagnostic.
Truncation keeps each component's leading operation and trailing cause instead of removing later independent failures.
A healthy permission-only diagnostic no longer repeats the source path.

| Label | Meaning |
| --- | --- |
| `SOURCE` | Actual source-check failure. |
| `OUTPUT` | Invalid owned evidence or an owned-output assessment failure; this does not itself prove changed bytes. |
| `SAVE` | A finalization refusal or an atomic job/History write failure. |
| `SCAN` | Interrupted audit admission or execution. |

The diagnostic wrapper retains its original cause through `Unwrap`.
The scan retains only its latest current failure object, matching its bounded latest-diagnostic policy.
Current source permission causes remain available through `errors.Is`; current SQLite failures remain available through `errors.As`.
A restart retains saved diagnostic text, not reconstructable native error objects.
No schema, diagnostic table or user-facing workflow was added.

Real-action flow tests first publish generated audio and lyrics, then relocate only the generated source to a genuine long path.
They update only that fixture's saved source path and confirm native permission refusal.
They cover permission alone, unreadable owned audio, an injected History failure and all three failures together.
Each repeats its scan and compares exact raw jobs, previous History, both queue views and surviving bytes or lyric absence.
Protected manual-scan tests verify both the response and the separately queried persisted audit diagnostic.
Those tests also verify escaped source/output text and no false Held save or History churn.
A healthy short-path control verifies one source label and one path occurrence, without invented output/save failures.

### Current review-fix validation

| Check | Result and evidence |
| --- | --- |
| Native interface and kernel-header inspection | VERIFIED: Read-only cached-image checks; `/tmp/music-flow-audit-review-native-docs.log` and `-native-headers.log`. |
| Native permission/metadata/symlink/type probe | VERIFIED: Exit 0; `/tmp/music-flow-audit-review-native-probe.log`. |
| Real-action source-witness and flow diagnostic red cases | VERIFIED: Exit 1, expected; `/tmp/music-flow-audit-review-red-flow.log`. |
| Protected manual-scan long-diagnostic red cases | VERIFIED: Exit 1, expected; `/tmp/music-flow-audit-review-red-web.log`. |
| First combined new regressions | VERIFIED: Exit 0; `/tmp/music-flow-audit-review-green-first.log`. |
| Complete discovery regressions | VERIFIED: Exit 0; `/tmp/music-flow-audit-review-green-discovery.log`. |
| All flow/web tests, scoped static analysis and formatting | VERIFIED: Exit 0; `/tmp/music-flow-audit-review-final.log`. |
| Focused race build and execution | VERIFIED: Exit 0; `/tmp/music-flow-audit-review-race.log`. |
| Full repository suite, independent review and browser | NOT CHECKED: Pending for this review fix. |

VERIFIED: All flow/web tests passed 653 top-level tests; focused race execution passed 63 top-level tests.
Both runs contain two existing intentional archive-policy skips: `lyric-policy=true/clean-tags` and `lyric-policy=true/inspect-edit`.
Those policy-only cases do not inspect staged tags; no discovery or permission regression skipped.
All runtime checks used user/group 10001, disabled external networking and read-only checkout/dependency mounts.
Only task-created synthetic fixtures and disposable caches/binaries were writable.
No live provider request, real-media access, production operation, Git staging or commit occurred.

### Exact review-fix commands

The existing offline wrapper supplies the cached runtime, non-root identity and read-only source/dependency mounts.
Its body remains at `/tmp/music-flow-unreadable-offline.sh`; the earlier command-options table defines its flags.
The native probe used the same settings plus a read-only bind of `/tmp/music-flow-audit-review-native-probe.go` at `/probe.go`.
Its command body was `go run /probe.go`.
The probe generated its own temporary unreadable file, in-root symlinks, inaccessible parent and named pipe.

```sh
sh /tmp/music-flow-unreadable-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutput(AtomicSource|LongPermission|PermissionDiagnostic)' ./internal/flow
sh /tmp/music-flow-unreadable-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputLongPermissionDiagnosticsOnManualScan$' ./internal/web
sh /tmp/music-flow-unreadable-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutput(AtomicSource|LongPermission|PermissionDiagnostic)' ./internal/flow ./internal/web
sh /tmp/music-flow-unreadable-offline.sh go test -v -count=1 -timeout=240s -run '^TestDiscovery' ./internal/flow ./internal/web
sh /tmp/music-flow-unreadable-offline.sh sh -c '
  id
  go test -p=1 -v -count=1 -timeout=600s ./internal/flow ./internal/web
  tests=$?; echo "flow/web tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
  go vet ./internal/flow ./internal/web
  vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
  formatted=$(gofmt -l internal/flow/files.go internal/flow/discovery_outputs.go internal/flow/discovery_output_atomic_test.go internal/flow/discovery_output_diagnostic_test.go internal/web/discovery_outputs_test.go)
  test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
sh /tmp/music-flow-audit-review-race.sh
```

Here `-p=1` builds/tests one package at a time; `-timeout=600s` gives each test process a 600-second limit.
The race script uses the same earlier documented non-root, cached compiler/runtime and read-only mount options.
It compiles both test binaries with the pinned compiler image, then runs these exact selections:

```sh
/tests/flow.test -test.v -test.count=1 -test.timeout=240s -test.run="^Test(Discovery|Queue|Startup|ArchiveJournal|ArchiveLyric|SourceIntegrity|UnsafePublication)"
/tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^Test(Discovery|Jobs)"
```

The script removed only its two generated binaries after success.
Formatting used the cached runtime's formatter; no dependency or tool installation occurred.
Temporary logs and scripts can expire; this section retains their scope and results.

### Remaining limits and pre-fix acceptance boundary

All sections below record **PRE-ATOMIC-WITNESS review-fix evidence**, including any earlier full-suite, review or browser acceptance.
Those earlier results are not acceptance of this correction.
NOT CHECKED: The full repository suite, independent review and browser acceptance remain pending for this candidate.
NOT CHECKED: Live/remote filesystems, real media, players and production acceptance remain pending.

VERIFIED: Atomic lookup rejects symlinks at lookup time; it does not freeze the filesystem afterward.
A descriptor pins the observed inode, not every future spelling or parent of that inode.
Source read denial, metadata lookup, output witnessing and database commit remain separate operations.
Application/database locks exclude competing application decisions, not external filesystem writers.
External renames, permission changes or byte writes after the last relevant native check remain possible.
Kernel calls and lock waits still have no hard cancellable wall-clock bound.
Unsupported source errors and inaccessible source ancestors remain fail-closed, not inferred deletions.
A separate non-root Linux probe used synthetic entries below one inaccessible directory.
Confined read and metadata opens returned `EACCES` for a regular file, a symbolic link and a missing file.
The visible symbolic link returned `ELOOP` when the directory was accessible.
The probe exited successfully using `/tmp/music-flow-ancestor-witness-probe.py`; its temporary fixture contained no real media.
A denied ancestor therefore cannot prove that hidden source components contain no symbolic links.
Keep the refusal until a design can verify that property without weakening the source-path contract.

### Review-fix checkout preservation

VERIFIED: This task used the shared checkout directly; it created no worktree or isolated integration guarantee.
The six scoped paths are `internal/flow/files.go`, `internal/flow/discovery_outputs.go`, the two new flow regression files,
`internal/web/discovery_outputs_test.go` and this document.
All 1,580 baseline files outside those scoped paths remain byte-identical.
The complete `docs/OPERATIONS.md` byte comparison includes the separately edited non-root `runuser` command.
Baseline status, file digests, index, branch and head records use `/tmp/music-flow-audit-review-baseline-*`.
Final status and preservation evidence use `/tmp/music-flow-audit-review-final-status.log` and `/tmp/music-flow-audit-review-preservation.log`.
No index, commit or branch change was authorized or performed.

## Present permission-denied source correction (PRE-ATOMIC-WITNESS review fix)

VERIFIED: Real-action red tests reproduced four missed output holds with present, genuinely unreadable synthetic sources.
The cases cover published and skipped jobs, edited audio and separately deleted lyrics, without reopening the store.
VERIFIED: Ordinary source discovery returns before output checking when its source hash read fails.
The earlier independent audit also returned at that source error.
The original product requires an independent output hold, not a source-error inference.

The smallest safe addition supports permission-denied regular source files only.
It keeps other source failures fail-closed because they do not establish this supported source state.
The permission error remains a separate `SOURCE` diagnostic, including when a proved output discrepancy creates Held.
No source error proves an output edit or source deletion.

| Source observation | Independent output audit |
| --- | --- |
| Confined open succeeds | Leave output checking to ordinary source discovery; do not hash output twice. |
| Confined open reports absence | Keep the existing source-absent behavior. Source absence alone changes nothing. |
| Read permission denied; every component passes regular-path checks; final path is a present regular file | Check the complete owned set; retain the source error independently. |
| Inaccessible parent, unsafe path, unsupported source type or other source error | Report the actual failure; do not authorize output evidence or claim source deletion. |
| Cancelled or stale source/output evidence | Discard the result; preserve job, History, queue and files. |

The finalizer repeats source classification under the store and database writer locks.
For permission denial, it also compares source inode, size and modification/change times with the original observation.
A readable, absent, replaced or unsafe source invalidates earlier permission-denied evidence.
An absent source must still be absent; its earlier semantics remain unchanged.
The finalizer retains the exact raw job, revision, complete ownership, busy/pending and selected output-witness checks.
It checks cancellation before the scalar update and again before commit.
Held, its one revision increment and one normal History event commit atomically.
Approval, skipped-source markers, raw unknown fields, ownership and all surviving bytes stay intact.
No repair, queue, approval or source/output write is added.

All earlier raw path, digest, ambiguity, Unicode and complete-set guards remain unchanged.
The 100-row durable admission, frozen cycle boundary and 15-second cooperative output deadline remain unchanged.
Source traversal and notifications retain their independent budgets and existing behavior.
Kernel calls, lock waits and complete-row decoding still have no hard cancellable wall-clock bound.
External changes after the final filesystem witness remain possible.

```mermaid
flowchart TD
    A[Admit eligible saved owner and checkpoint] --> B{Confined source read}
    B -->|Readable| C[Ordinary source discovery checks output]
    B -->|Absent| D[Validate complete raw ownership and assess output]
    B -->|Permission denied with regular-path witness| D
    B -->|Unsupported error| E[Report SOURCE diagnostic only]
    D -->|Permission denied| F[Retain SOURCE diagnostic independently]
    D -->|Proved output discrepancy| G[Lock and recheck raw job, source state and output witness]
    G -->|Stale or cancelled| H[Discard evidence without mutation]
    G -->|Current| I[Atomic Held and History only]
```

### Current correction evidence

| Check | Result and log |
| --- | --- |
| Pre-new-change discovery baseline | Exit 0; `/tmp/music-flow-unreadable-baseline.log`. |
| Real-action red permission cases | Exit 1, expected; `/tmp/music-flow-unreadable-red.log`. |
| First real-action green | Exit 0; `/tmp/music-flow-unreadable-green-first.log`. |
| Added real-action safety boundaries | Exit 0; `/tmp/music-flow-unreadable-green-boundaries.log`. |
| All discovery regressions and manual handler | Exit 0; `/tmp/music-flow-unreadable-green-discovery.log`. |
| Final focused flow/web, scoped analysis and formatting | VERIFIED: Exit 0; `/tmp/music-flow-unreadable-final.log`. |
| Relevant race checks | VERIFIED: Build and execution exit 0; `/tmp/music-flow-unreadable-race.log`. |
| Full suite, independent review and browser | NOT CHECKED: Pending for this correction. |

VERIFIED: The final focused run passed 70 top-level tests; the relevant race run passed 55 top-level tests.
Each includes two intentional existing skips: `TestArchiveJournalRefusals/lyric-policy=true/clean-tags` and `inspect-edit`.
Those policy-only cases do not inspect staged tags; `recovery_test.go` explicitly excludes them.
No discovery or permission regression skipped.
Every runtime used user/group 10001, disabled external networking and read-only checkout/dependency mounts.
Every writable source file was generated by this task inside a temporary fixture store.
Native and confined read probes both verify actual permission refusal; mode bits alone do not establish unreadability.
The main six cases independently compare generated source/output bytes and SHA-256 digests, the 256-bit Secure Hash Algorithm digests.
They retain exact raw job, History, durable queue marks and derived queue snapshots.
Unchanged-output controls and repeated Held scans prove no extra revision or History churn.

The bounded interleavings run during an actual later lyric read, after earlier audio evidence exists.
They cover source readability, disappearance, replacement, unsafe paths, changed or reappearing output, cancellation and competing decisions.
Competing decisions include revision, queued/active work, pending journals, ownership and unversioned opaque raw data.
Save failures cover job, History and progress writes, with later successful reassessment.
Read failures remain separate diagnostics; another independently missing or changed file can still justify Held.
Complete-set permission cases retain malformed digest/path/Unicode and duplicate-field refusals in both owned positions.
An inaccessible source parent remains a documented gap, not permission-denied regular-file evidence.
A readable-source control makes output genuinely unreadable and proves the independent pass does not read it.
The authenticated manual handler retains escaped source diagnostics alongside independent Held recovery guidance.

### Pre-new-change acceptance boundary

All later sections record earlier candidates, including the full-suite, review and browser results for the Unicode correction.
Those results are **PRE-UNREADABLE-SOURCE change evidence**, not acceptance of this addition.
Full-suite, independent review, browser, live/remote filesystem and production acceptance remain pending.
Startup recovery and ordinary readable-source classification remain unchanged.
This correction does not support arbitrary source input/output errors, unreadable ancestors or every unreadable-source condition.

### Scoped work plan and progress

| Step | Status |
| --- | --- |
| Read instructions, product/domain rules, discovery history, publication, queue and recovery | VERIFIED: Complete. |
| Capture checkout and file-preservation baseline; run existing regressions | VERIFIED: Complete. |
| Reproduce permission gap with real publication before implementation | VERIFIED: Red captured. |
| Add narrow source-state handling and real-action safety tests | VERIFIED: Focused development checks pass. |
| Run final scoped tests, race, static analysis and formatting | VERIFIED: Complete; logs above. |
| Record exact commands, limitations and checkout preservation | VERIFIED: Commands and limitations below; preservation records accompany the closing report. |

### Exact correction commands

The `offline` wrapper in the earlier command section defines the unchanged common container options.
This task saved the same wrapper at `/tmp/music-flow-unreadable-offline.sh`.
It uses the cached `music-flow-check:dev` image and read-only `music-flow-go-cache` volume.
The baseline additionally ran `id` to record the non-root runtime.

```sh
sh /tmp/music-flow-unreadable-offline.sh sh -c 'id; go test -count=1 -timeout=180s -run "^TestDiscovery" ./internal/flow ./internal/web'
sh /tmp/music-flow-unreadable-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputUnreadableSourceIntegrity$' ./internal/flow
sh /tmp/music-flow-unreadable-offline.sh go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutput(UnreadableSource|ReadableSource)' ./internal/flow
sh /tmp/music-flow-unreadable-offline.sh sh -c '
  id
  go test -v -count=1 -timeout=240s -run "^Test(Discovery|Queue|Startup|JobRead|JobID|SourceIntegrity|TechnicalDiagnostic|UnsafePublication|PublicationRetry|Jobs|History|ManualApproval|ArchiveJournal|ArchiveLyric)" ./internal/flow ./internal/web
  tests=$?; echo "focused tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
  go vet ./internal/flow ./internal/web
  vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
  formatted=$(gofmt -l internal/flow/discovery.go internal/flow/discovery_outputs.go internal/flow/discovery_outputs_test.go internal/flow/discovery_output_unreadable_test.go internal/web/discovery_outputs_test.go)
  test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
```

The integrity command ran once red and once green; its later combined runs used the full focused selection.
The intermediate discovery command also ran `gofmt -d` into its disposable container, without changing source files.
The host had no `gofmt`; formatting therefore used the cached runtime image's `gofmt` output for the exact scoped Go files.
No dependency, formatter or native tool was installed.

The race command was `sh /tmp/music-flow-unreadable-race.sh`.
It used the earlier documented race-build/runtime container options, with these exact command bodies:

```sh
go test -c -race -o /out/flow.test ./internal/flow && go test -c -race -o /out/web.test ./internal/web
id
/tests/flow.test -test.v -test.count=1 -test.timeout=240s -test.run="^Test(Discovery|Queue|Startup|ArchiveJournal|ArchiveLyric)" && /tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^Test(Discovery|Jobs)"
```

The race compiler used cached `golang:1.27.3-bookworm` with `CGO_ENABLED=1`.
Both phases used non-root runtimes, read-only source/dependency mounts and disabled external networking.
Only the compiler could write its task-created binary directory; runtime mounted it read-only.
The script removed only its two generated binaries after success.
Exact wrapper/script bodies remain under `/tmp/music-flow-unreadable-*`; temporary evidence can expire.
The existing command-options table defines the flags; `-timeout=240s` selects a 240-second test-process limit.

### Shared-checkout preservation

VERIFIED: This task used the existing checkout directly; it created no worktree or isolated integration boundary.
The branch remains `main`, with head `bfd0415235a1b2bcaa7267da548cde15bcfcb442` and the original empty index.
All 281 starting dirty-status entries remain; only `internal/flow/discovery_output_unreadable_test.go` adds a status entry.
All 1,573 baseline files outside the 11 scoped paths remain byte-identical.
The preservation script compared all 1,583 baseline files and checked newly created paths.
Evidence is `/tmp/music-flow-unreadable-preservation.log` and `/tmp/music-flow-unreadable-final-status.log`.
The baseline file digests, index, head, branch and status records use `/tmp/music-flow-unreadable-baseline-*`.
No Git staging, commit, branch change, provider request, deployment or production/real-media write occurred.

## Raw-Unicode correction (PRE-UNREADABLE-SOURCE change)

VERIFIED: D182.1, the reviewed pre-current-fix candidate, could turn malformed saved Path text into a different missing-file spelling.
Go's JSON, JavaScript Object Notation, decoder replaces malformed text with U+FFFD, the Unicode replacement character.
UTF-8 is the 8-bit Unicode Transformation Format.
VERIFIED: Real-action red tests reproduced false Held and History writes for both unpaired surrogate kinds and invalid UTF-8.
VERIFIED: The correction reuses the existing `validJSONUnicode` helper on only the raw relevant Path value.
It rejects malformed text before a repaired spelling can supply file evidence.
The helper, ordinary job decoder, source handling and other integrity flows remain unchanged.

| Raw evidence | Behavior |
| --- | --- |
| Unpaired high or low surrogate in Path | Refuse the complete owned set and report malformed Path Unicode. |
| Invalid UTF-8 in Path | Refuse the set; synthetic storage probes preserve those bytes exactly. |
| Valid literal or escaped U+FFFD | Preserve the valid spelling and normal output checks. |
| Valid surrogate pair | Preserve the actual Unicode path and its saved escape representation. |
| Escaped backslash followed by `ud800` text | Treat it as a literal filename, not a malformed surrogate escape. |
| Ordinary Unicode and spaces | Preserve valid app-generated names, including spaces at component boundaries. |
| Duplicate or ambiguous ownership fields | Keep existing fail-closed field and complete-set checks. |
| Malformed Unicode in Hash | Existing canonical digest validation already refuses it; no new Hash policy was added. |
| Malformed Unicode in lookalike ownership keys | Replacement text does not become the known ownership field names; no global key policy was added. |
| Malformed text in unrelated unknown data | Preserve exact raw fields instead of rejecting the entire job or ownership object. |

The guard reads the original Path JSON token as `json.RawMessage`, not the already repaired Go string.
It does not run Unicode validation over the whole job, owned object or unrelated unknown values.
Every owned item's relevant raw Path passes validation before any file can justify Held.
The existing finalizer still rejects stale raw records, revisions, ownership changes, busy/pending state and cancellation.

### Raw-Unicode evidence

| Check | Exit | Log |
| --- | --- | --- |
| Existing discovery baseline | 0 | `/tmp/music-flow-unicode-fix-baseline.log` |
| Real-action red regressions and controls | 1, expected | `/tmp/music-flow-unicode-fix-red.log` |
| Raw-Unicode green regressions and controls | 0 | `/tmp/music-flow-unicode-fix-green.log` |
| Focused flow/web, static analysis and formatting | 0 | `/tmp/music-flow-unicode-fix-final.log` |
| Relevant discovery race build and execution | 0 | `/tmp/music-flow-unicode-fix-race.log` |

VERIFIED: The final focused run passed 56 top-level tests; the discovery race run passed 30 top-level tests.
Both runs had zero skips and used non-root runtimes with read-only checkout/cache mounts and disabled external networking.

The red run failed all 12 malformed-Path cases; Hash, unknown-key and valid-path controls already passed.
Each case first published generated audio and lyrics through ordinary approval and processing, without reopening.
Malformed Path tests cover both owned positions, with the other file unchanged or independently missing.
Direct text writes and exact read-back verify that SQLite retains unpaired escapes and invalid UTF-8 bytes in the synthetic store.
Refusal preserves exact raw jobs, unknown fields, History, both queue views, source absence and original surviving bytes.
Repeated refusal creates no job revision or History churn.

The five valid path controls use real app-generated filenames.
They cover literal replacement text, escaped replacement text, a valid surrogate pair, an escaped backslash and Unicode/space components.
Each proves exact no-change scans and a later independently missing lyric hold with audio bytes intact.
Unknown fields include malformed surrogate escapes, invalid UTF-8, nested Path/Hash values and malformed lookalike keys.
Those fields remain raw and intact through no-change checks and a legitimate narrow Held save.

The Hash probes confirm that repaired non-hexadecimal text cannot pass existing whole-set digest validation.
The key probe checks complete decoded jobs and shows that malformed unknown keys do not overwrite relevant known fields.
No independent false-Held gap was verified for Hash or key decoding, so neither received a new global rejection rule.
Existing ambiguity, full-set path validity, stale interleaving, cancellation, pagination, permission and atomicity tests remain in the focused runs.

### Pre-current-fix acceptance boundary

This browser report remains **PRE-CURRENT-FIX candidate evidence**, not acceptance of this Unicode correction:

`/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-corrected-ad10cd76-final-op_savd3/REPORT.md`

All earlier path, digest, diagnostic, full-check and full-suite reports below also remain **PRE-CURRENT-FIX candidate evidence**.
Their recorded results retain their historical scope; none was rerun or relabelled as current acceptance.
The corrected candidate passed independent safety and progress rechecks.
The existing kernel-call, lock-wait and complete-row decoding limits remain; this adds no hard wall-clock guarantee.

### Raw-Unicode combined acceptance (PRE-UNREADABLE-SOURCE change)

| Check | Result and evidence |
| --- | --- |
| Full offline suite | `go test -p=1 -count=1 -timeout=600s ./...` exited 0. Log: `/tmp/music-flow-output-unicode-full.fgrYHc`. |
| Static analysis | `go vet -p=1 ./...` exited 0. Log: `/tmp/music-flow-output-unicode-vet.FPTuG9`. |
| Focused discovery race checks | Flow and web race-enabled tests passed. Log: `/tmp/music-flow-unicode-fix-race.log`. |
| Independent rechecks | The progress and final ownership-safety reviewers reported no remaining findings. |
| Synthetic browser | Current-candidate checks passed at 390 and 1440 pixels, including malformed and valid Unicode ownership paths. |

The browser used authenticated handlers, generated media and a private test bridge.
It did not contact providers or run workers after fixture setup.
The report is `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-path-ff0b8ae1-5xrh0cko/REPORT.md`.
It records a corrected directory-metadata helper failure and an independent file/database audit.
Temporary evidence can expire; this section records its scope and result.

NOT CHECKED: Full-suite race checks, live or remote filesystems, real media, players, assistive technology and production acceptance.

The task changes only `internal/flow/discovery_outputs.go`, `internal/flow/discovery_output_review_test.go` and this document.
Current logs and baseline records use `/tmp/music-flow-unicode-fix-*`.
Final checkout and preservation records are `/tmp/music-flow-unicode-fix-final-status.log` and `/tmp/music-flow-unicode-fix-preservation.log`.
VERIFIED: All 291 baseline files outside the three scoped paths remain byte-identical.
The complete dirty status, staged bytes, `main` branch and existing head remain unchanged.
No Git staging, commit, branch change, provider request, production operation or real-media write was authorized or performed.
Only task-generated synthetic temporary media stores were writable during checks.

## Earlier saved-path correction (PRE-CURRENT-FIX candidate)

VERIFIED: D179.1, the reviewed pre-path-fix candidate, accepted incomplete or unsafe saved ownership paths.
VERIFIED: Real-action red tests reproduced false Held saves with an invalid path before or after another discrepancy.
VERIFIED: The local path preflight now refuses the complete set before any owned-file evidence is read.
The ordinary decoder, publication, recovery and other integrity flows remain unchanged.

| Boundary | Corrected behavior |
| --- | --- |
| Omitted, null or empty Path | Report invalid saved ownership evidence; leave exact raw job, History and both queue views unchanged. |
| Absolute or parent-traversing path | Refuse the set rather than interpret an unconfined or normalized spelling. |
| Root directory or noncanonical component spelling | Refuse the set; never invent a normalization alias. |
| Zero byte in a path | Report the escaped saved path before any native file read. |
| Valid Unicode and spaces | Preserve exact app-generated paths, including leading/trailing spaces in valid components. |
| Duplicate path | Compare exact validated paths; do not normalize or change ownership. |
| Permission or symbolic-link witness error | Keep the existing separate filesystem diagnostic; the witness error does not prove an edit. |
| Valid complete set with a missing file | Preserve surviving bytes and permit only the existing independently verified Held transition. |

The preflight follows the existing confined, canonical convention used by native reads and journal checks.
Each path must pass `filepath.IsLocal`, equal `filepath.Clean(path)`, name a descendant rather than `.` and contain no zero byte.
The audit does not trim spaces, require a new output-directory prefix, adopt an alias or rewrite saved ownership.
All paths and digests must validate before any file in that job can provide changed or missing output evidence.
Filesystem accessibility and symbolic-link refusals remain witness checks, not saved-path normalization rules.

### Earlier saved-path evidence (PRE-CURRENT-FIX)

| Check | Exit | Log |
| --- | --- | --- |
| Existing discovery baseline | 0 | `/tmp/music-flow-path-fix-baseline.log` |
| Real-action path red cases and valid control | 1, expected | `/tmp/music-flow-path-fix-red.log` |
| Path green cases and later-read interleavings | 0 | `/tmp/music-flow-path-fix-green.log` |
| Focused flow/web tests, scoped static analysis and formatting | 0 | `/tmp/music-flow-path-fix-final.log` |
| Relevant discovery race build and execution | 0 | `/tmp/music-flow-path-fix-race.log` |

VERIFIED: The final focused run passed 52 top-level tests; the relevant race run passed 26 top-level tests.
Both runs had zero skips and used a non-root runtime with read-only checkout/cache mounts and disabled external networking.

The red run failed all 36 invalid-path cases, with a valid generated Unicode/space control passing.
Each invalid case first published real synthetic audio and a lyric sidecar through ordinary approval and processing.
It then corrupted one saved path and independently removed or changed the other output, without reopening the store.
Both owned-item orders failed before the fix and passed afterward.
Two unchanged error passes now preserve the exact raw record, unknown fields, History, queue views, source absence and surviving output bytes.
The valid control separately proves no-change behavior and a real missing-lyric hold with audio bytes intact.
A deterministic later-read interleaving now changes Path to null without advancing the revision; finalization discards the stale result.
Existing cancellation, permission, symbolic-link, pagination, restart, busy/pending and save-atomicity regressions also remain in the focused runs.

### Pre-path-fix acceptance boundary

The following browser report is **PRE-PATH-FIX candidate evidence** only:

`/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-corrected-ad10cd76-final-op_savd3/REPORT.md`

VERIFIED: Its recorded implementation digest matches this task's captured pre-path-fix baseline.
This task read the report for identity and scope; it did not repeat its browser checks.
All earlier full-check and full-suite reports below also remain **PRE-PATH-FIX candidate evidence**.
NOT CHECKED: Full-suite, independent review and browser acceptance remain pending for this path-corrected candidate.
No earlier acceptance result is relabelled as post-path-fix validation.

The task changes only `internal/flow/discovery_outputs.go`, `internal/flow/discovery_output_review_test.go` and this document.
Baseline records use `/tmp/music-flow-path-fix-baseline-*`; final status and preservation records use `/tmp/music-flow-path-fix-final-status.log` and `/tmp/music-flow-path-fix-preservation.log`.
VERIFIED: All 291 baseline files outside the three scoped paths remain byte-identical.
The complete dirty status, staged bytes, `main` branch and existing head remain unchanged.
No Git staging, commit, branch change, provider request, production operation or real-media write was authorized or performed.
Kernel calls, lock waits and complete-row decoding still have no hard cancellable wall-clock guarantee.

## Earlier review corrections (PRE-PATH-FIX candidate)

VERIFIED: Real synthetic red tests reproduced the saved-ownership and skipped-later-read findings before implementation changes.
VERIFIED: The earlier sequential budgets consumed the complete server response-write budget.
VERIFIED: The corrected candidate passed focused offline tests, relevant race checks, scoped static analysis and formatting.
The authorized boundary remains source-absent discovery only; the ordinary job decoder and other integrity flows remain unchanged.

| Review finding | Correction |
| --- | --- |
| Invalid saved digest treated as edit evidence | Validate every saved ownership digest before any owned-file conclusion. |
| Ambiguous ownership silently decoded | Reject repeated effective ownership fields and repeated normalized paths within this audit only. |
| First discrepancy hides later read failures | Retain the first proved discrepancy and continue context-aware checks for later diagnostics. |
| No nominal response margin | Shorten only the new output-audit deadline from 30 seconds to 15 seconds. |

A canonical SHA-256 digest, the 256-bit Secure Hash Algorithm digest, contains exactly 64 lowercase hexadecimal characters.
An omitted, null, empty, malformed, uppercase or padded saved digest cannot establish a changed or missing owned file.
The complete set must validate even when a different owned file really is missing.
Repeated `Owned`, `Hash` or `Path` fields are ambiguous, including case-folded aliases.
The check also detects a repeated ownership field whose final value hides the earlier set with an empty array.
Unknown fields, including nested fields named `Hash`, keep their existing meaning and exact saved values.
An invalid evidence check preserves the raw job, historical revisions, History and both queue views.
Only discovery diagnostics and durable admission progress change.

Later read errors remain diagnostics, not claims about edited bytes.
The first independently proved discrepancy remains the candidate for finalization even if another file also differs.
Cancellation or deadline expiry before finalization discards the candidate.
The finalizer still rechecks the exact saved body, state, ownership, source absence and selected file witness.
A changed earlier witness or a concurrent queue, journal or ownership decision discards stale evidence.

### Deadline decision

| Cooperative phase | PRE-FIX budget | Corrected budget |
| --- | --- | --- |
| Newly added output audit | 30 seconds | 15 seconds |
| Existing source traversal | 120 seconds | 120 seconds |
| Existing notification drain | 30 seconds | 30 seconds |
| Sequential total | 180 seconds | 165 seconds |
| Nominal margin below the existing 180-second server write timeout | 0 seconds | 15 seconds |

VERIFIED: This changes only the new audit deadline and preserves the original source and notification deadlines.
The shorter audit keeps its 100-row limit and durable fairness behavior.
The parent context can still cancel it sooner.
The nominal margin is not a response-time guarantee.
Request parsing, rendering, kernel calls, lock waits and complete-row decoding can consume the margin or overrun it.
The server write timeout does not itself guarantee immediate cancellation of filesystem work.

No test asserts the static duration sum or waits three minutes.
A real later-read test uses a 100-millisecond caller deadline and the existing descriptor-aware context.
It proves cooperative cancellation before finalization after earlier discrepancy evidence exists.
It does not measure the transport margin or establish a hard wall-clock bound.

### Earlier corrected-candidate evidence (PRE-PATH-FIX)

The starting checkout had 280 dirty status entries and an empty index.
The starting branch was `main`; its head was `bfd0415235a1b2bcaa7267da548cde15bcfcb442`.
Baseline status, index and file-integrity records remain under `/tmp/music-flow-review-fixes-baseline-*`.
VERIFIED: All 287 baseline files outside the seven scoped paths remain byte-identical.
The only new status entry is `internal/flow/discovery_output_review_test.go`; all earlier dirty status entries remain.
The index, head and branch are unchanged; no commit or isolated checkout exists for this correction.
The final status and preservation records are `/tmp/music-flow-review-fixes-final-status.log` and `/tmp/music-flow-review-fixes-preservation.log`.

| Check | Exit | Log |
| --- | --- | --- |
| Earlier candidate's existing discovery tests | 0 | `/tmp/music-flow-review-fixes-baseline.log` |
| New real-action ownership and later-read red tests | 1, expected | `/tmp/music-flow-review-fixes-red.log` |
| Additional ambiguity red tests | 1, expected | `/tmp/music-flow-review-fixes-red-ambiguity.log` |
| Focused tests, scoped static analysis and formatting | 0 | `/tmp/music-flow-review-fixes-final.log` |
| Relevant discovery race build and execution | 0 | `/tmp/music-flow-review-fixes-race.log` |

VERIFIED: The focused run passed 50 top-level tests; the race run passed 24 top-level tests.
Both runs had zero skipped tests.

The red cases publish synthetic audio and a lyric sidecar through ordinary approval and processing, without reopening.
They cover invalid evidence before and after a genuinely missing different file.
They preserve exact unknown raw fields, History and durable/derived queue views on refusal.
Valid controls retain no-change behavior and permit an ordinary verified discrepancy hold.
Non-root permission tests cover changed or missing first audio followed by an unreadable lyric, plus the opposite ordering.
Deterministic later-read coordination covers cancellation, short deadline expiry, restored first output, queued work, pending journals and unversioned ownership changes.
Earlier discovery tests recheck pagination, restart, root confinement, unchanged holds, source disappearance, historical events and atomic save failures.
The existing manual-page fixture now supplies a canonical ownership digest instead of the invalid placeholder `saved`.

A development run exposed an obsolete test trigger that wrote on the first context check, before hashing now starts.
The test now uses the existing descriptor-aware context to coordinate an actual write after the file opens.
That preserves the original regression instead of weakening its assertion.
The intermediate evidence is `/tmp/music-flow-review-fixes-green-development.log` and `/tmp/music-flow-review-fixes-read-timing.log`.

### Older synthetic browser reports (PRE-PATH-FIX)

Older synthetic browser reports remain historical evidence for their recorded candidates only.
The specifically named report above was read for identity and pre-path-fix scope, not rerun.
Full-suite, independent review and browser checks remain pending for the path-corrected candidate.
Do not relabel earlier results as post-path-fix acceptance.

### Shared offline check options

| Option or setting | Meaning |
| --- | --- |
| `--rm` | Remove the completed task container. |
| `--pull never` | Use only the cached image. |
| `--network none` | Disable external networking. |
| `--read-only` | Protect the container root filesystem. |
| `--user 10001:10001` | Run with non-root user and group identifiers. |
| `--cap-drop ALL` | Remove additional process capabilities. |
| `--security-opt no-new-privileges` | Prevent privilege gains. |
| `--mount` | Supply explicit source, dependency or task-owned binary storage. |
| `--tmpfs` | Supply disposable writable memory storage. |
| `--workdir` | Select the working directory. |
| `--env` | Set one container environment value. |
| `GOMODCACHE` | Select the read-only module cache. |
| `GOPROXY=off` and `GOSUMDB=off` | Disable module downloads and the checksum service. |
| `GOTOOLCHAIN=local` | Forbid toolchain downloads. |
| `GOCACHE` and `HOME` | Select disposable build-cache and home locations. |
| `CGO_ENABLED=1` | Enable Go's C interoperability for race instrumentation. |
| `-v` | Print individual test results. |
| `-count=1` | Disable test-result reuse. |
| `-timeout=180s` | Set the test-process timeout. |
| `-run` | Select test names. |
| `-race` | Enable the data-race detector. |
| `-c` and `-o` | Compile a test binary without running it and select its output path. |
| `-test.*` | Pass the equivalent test options directly to a compiled test binary. |
| `gofmt -l` | List files that differ from Go formatting. |


### Raw-Unicode exact check commands

The existing `offline` wrapper below supplies the exact shared non-root, read-only source/cache and network-disabled runtime options.
The cached images and environment settings remain unchanged.
The current check bodies were:

```sh
offline go test -count=1 -timeout=180s -run '^TestDiscovery' ./internal/flow ./internal/web
offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputUnicode' ./internal/flow
offline sh -c '
  go test -v -count=1 -timeout=180s -run "^Test(Discovery|Queue|Startup|JobRead|JobID|SourceIntegrity|TechnicalDiagnostic|UnsafePublication|PublicationRetry|Jobs|History|ManualApproval)" ./internal/flow ./internal/web
  tests=$?; echo "focused tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
  go vet ./internal/flow ./internal/web
  vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
  formatted=$(gofmt -l internal/flow/discovery_outputs.go internal/flow/discovery_output_review_test.go)
  test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
```

The Unicode regression command was run once before and once after the implementation change.
The relevant discovery race build and execution used:

```sh
work="$(mktemp -d /tmp/music-flow-unicode-fix-race.XXXXXX)"
mkdir "$work/out"
chmod 777 "$work/out"
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/out" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -c \
  'go test -c -race -o /out/flow.test ./internal/flow && go test -c -race -o /out/web.test ./internal/web'
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/tests,readonly" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  music-flow-check:dev sh -c \
  '/tests/flow.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery" && /tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery"'
rm -f "$work/out/flow.test" "$work/out/web.test"
```

### Earlier saved-path exact check commands (PRE-CURRENT-FIX)

The existing `offline` wrapper below supplies the exact non-root, read-only source/cache and network-disabled runtime options.
The cached images and environment settings remain unchanged.
The path-correction commands were:

```sh
offline go test -count=1 -timeout=180s -run '^TestDiscovery' ./internal/flow ./internal/web
offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputPath' ./internal/flow
offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputPath|^TestDiscoveryOutputReviewLaterReadRevalidation' ./internal/flow
offline sh -c '
  go test -v -count=1 -timeout=180s -run "^Test(Discovery|Queue|Startup|JobRead|JobID|SourceIntegrity|TechnicalDiagnostic|UnsafePublication|PublicationRetry|Jobs|History|ManualApproval)" ./internal/flow ./internal/web
  tests=$?; echo "focused tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
  go vet ./internal/flow ./internal/web
  vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
  formatted=$(gofmt -l internal/flow/discovery_outputs.go internal/flow/discovery_output_review_test.go)
  test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
```

The relevant race build and execution used:

```sh
work="$(mktemp -d /tmp/music-flow-path-fix-race.XXXXXX)"
mkdir "$work/out"
chmod 777 "$work/out"
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/out" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -c \
  'go test -c -race -o /out/flow.test ./internal/flow && go test -c -race -o /out/web.test ./internal/web'
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/tests,readonly" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  music-flow-check:dev sh -c \
  '/tests/flow.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery" && /tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery"'
rm -f "$work/out/flow.test" "$work/out/web.test"
```

### Earlier digest/diagnostic check commands (PRE-PATH-FIX)

The `offline` wrapper in the earlier command section below has the same container options used for this correction.
All current runtime checks used the non-root user, read-only checkout/cache mounts and disabled external networking.
No source media outside task-created synthetic temporary stores was written.

```sh
offline go test -count=1 -timeout=180s -run '^TestDiscovery' ./internal/flow ./internal/web
offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputReview' ./internal/flow
offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputReviewRejectsInvalidOwnership/(unicode-alias|duplicate-owned-empty|duplicate-path-field)' ./internal/flow
offline sh -c '
  go test -v -count=1 -timeout=180s -run "^Test(Discovery|Queue|Startup|JobRead|JobID|SourceIntegrity|TechnicalDiagnostic|UnsafePublication|PublicationRetry|Jobs|History|ManualApproval)" ./internal/flow ./internal/web
  tests=$?; echo "focused tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
  go vet ./internal/flow ./internal/web
  vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
  formatted=$(gofmt -l internal/flow/discovery.go internal/flow/discovery_outputs.go internal/flow/discovery_outputs_test.go internal/flow/discovery_output_review_test.go internal/web/discovery_outputs_test.go)
  test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
```

The corrected race build and execution used these commands:

```sh
work="$(mktemp -d /tmp/music-flow-review-fixes-race.XXXXXX)"
mkdir "$work/out"
chmod 777 "$work/out"
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/out" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -c \
  'go test -c -race -o /out/flow.test ./internal/flow && go test -c -race -o /out/web.test ./internal/web'
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/tests,readonly" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  music-flow-check:dev sh -c \
  '/tests/flow.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery" && /tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery"'
rm -f "$work/out/flow.test" "$work/out/web.test"
```

## Result and exact scope

VERIFIED: Scheduled and manual `Scan` now check saved owned output when a published or skipped job's source is absent.
VERIFIED: The real-action regression failed before implementation, without reopening its synthetic store.
VERIFIED: Focused offline tests, race checks, static analysis and formatting passed on the final code candidate.
No commit, index update, deployment, provider request, real-media access or external network access was authorized or performed.

| Boundary | Behavior |
| --- | --- |
| Source disappearance alone | Keep the entire job, approval, ownership, queue, History and surviving files unchanged. |
| Independently observed output discrepancy | Set existing Held state and recovery guidance; advance revision once and append normal History atomically. |
| Files | Never recreate a sidecar, restore audio, change source bytes, remove output or infer identity or import completion. |
| Eligible saved job | Published or skipped, with owned files, without queued, active or pending-journal work. |
| Existing Held job | Leave it unchanged; this pass does not automatically recover or resave it. |
| Present readable source | Leave output assessment to ordinary discovery; do not hash its output twice. |
| Unreadable or unsafe source | Report an evidence error; do not treat it as proof of source deletion. |
| Unreadable or unstable output | Report an evidence error, not an external-edit claim. Continue to a later independently assessable owned file. |
| Unreadable audio plus missing lyric | Hold for the independently missing lyric and retain the separate audio-read diagnostic. |
| Changed or missing audio plus unreadable lyric | Retain the first discrepancy, continue the check and report the later read failure separately. |
| Invalid or ambiguous saved ownership | Report an evidence error and preserve the exact job, History and queue even if another file is missing. |
| Recovery | Keep existing Check outputs guidance and recovery gates. Missing-source restrictions remain separate. |

## Bounded scheduling and diagnostics

VERIFIED: `Discovery.Outputs` saves independent progress in the existing discovery row.
The source traversal keeps its byte-preserving cursor, counts, two-minute deadline and last-complete meaning.
A source traversal can therefore be complete while its separate output check remains partial or reports evidence errors.
Jobs displays both statuses, separate counts, continuation and bounded evidence diagnostics.
The returned `Scan` count still counts only new or changed source records.
An ordinary output-page boundary reports partial status, not a new source-traversal failure.
Evidence errors remain visible and also make `Scan` return an error.

| Control | Rule |
| --- | --- |
| Ordering | Read ascending application-generated job row keys, retaining one complete raw record at a time. |
| Cycle boundary | Freeze the maximum row key in `Through`; later arrivals wait for the next cycle. |
| Per-pass admission | Admit at most 100 saved rows, including ineligible records, under a 15-second context. |
| Durable continuation | Save `Cursor` before filesystem work; interruption cannot repeatedly starve every later owner. |
| Failed or cancelled attempt | Retain its admitted position and diagnostics; retry it after the cycle wraps. |
| Restart | Convert running output status to partial, retain its cursor and retain any earlier evidence error. |
| Source traversal errors | Run output admission first, so source-walk limits or errors cannot prevent all output checks. |
| Progress-save failure | Stop output admission, retain the last durable cursor and expose the write error. |
| Deletion during a cycle | Finish when no remaining row exists below the frozen upper boundary. |

One interrupted admission can wait until the next cycle for reassessment.
This is a fairness tradeoff, not a completion claim.
The source walk still runs after output checking and keeps its existing independent deadline.
The existing notification drain retains its separate admission and recovery behavior.

```mermaid
flowchart TD
    A[Scheduled or manual Scan gate] --> B[Admit saved row and checkpoint]
    B --> C{Eligible owner and confined source absence?}
    C -->|Present or ineligible| G[Continue bounded saved-row pass]
    C -->|Evidence error| H[Expose diagnostic without edit claim]
    C -->|Absent| V[Validate complete saved ownership evidence]
    V -->|Invalid or ambiguous| H
    V -->|Valid| D[Check all owned files outside job lock; retain first proof and read diagnostics]
    D -->|No discrepancy| G
    D -->|Independent stable mismatch or missing file| E[Lock and recheck saved body, state, source and output witness]
    E -->|Stale, busy, cancelled or uncertain| H
    E -->|Current evidence| F[Atomic Held state, revision and History only]
    F --> G
    H --> G
    G --> I[Ordinary source traversal, then existing notification drain]
```

## Concurrency and failure boundaries

VERIFIED: Snapshots read the complete saved body under the job lock; content hashing runs outside that lock.
The finalizer takes the job lock and database writer lock before comparing the exact saved body again.
It checks revision, eligibility, ownership, source absence and the discrepancy witness before writing.
A source that reappears discards this result for ordinary discovery.
A changed file witness or a missing file that reappears also discards the result.
Present-file witnesses compare inode, size and modification/change times from the stable hash read.
Missing witnesses require another confined missing-file result.

Root-confined `openRegular` and context-aware `scanHash` provide the reads.
Cancellation, permission failures, unsafe paths, oversized files and changing-file errors do not establish edited bytes.
A read refusal uses diagnostics even when the existing helper classifies it as a safety hold elsewhere.
Only an actual stable hash mismatch or independently missing owned file can supply new Held evidence here.

Native SQLite scalar updates use JSON, JavaScript Object Notation, to change only State, Message and Revision.
They preserve approval, ownership markers, release data and unknown fields instead of rewriting the complete typed job.
The finalizer verifies the resulting decoded job before saving.
Normal History recording and the existing job-change trigger commit in the same transaction.
Job, History and progress-write failures have separate regression coverage.

## Earlier candidate evidence (PRE-FIX)

VERIFIED: The starting head was `bfd0415235a1b2bcaa7267da548cde15bcfcb442`; the starting index was empty.
The checkout already contained extensive unrelated modified and untracked work, including discovery.
The task changed no branch or commit and preserved that existing work.

| Check | Exit | Log |
| --- | --- | --- |
| Baseline existing discovery tests | 0 | `/tmp/music-flow-integrity-baseline.log` |
| Initial real-action red regression | 1, expected | `/tmp/music-flow-integrity-red.log` |
| First real-action green regression | 0 | `/tmp/music-flow-integrity-green-first.log` |
| Additional unreadable-audio/missing-lyric red regression | 1, expected | `/tmp/music-flow-integrity-red-unreadable.log` |
| PRE-FIX focused synthetic tests, scoped vet and formatting | 0 | `/tmp/music-flow-integrity-final-v2.log` |
| PRE-FIX focused race build and execution | 0 | `/tmp/music-flow-integrity-race-v2.log` |
| PRE-FIX template wording and manual diagnostic checks | 0 | `/tmp/music-flow-integrity-final-template.log` |

The initial red result covered all four combinations of published/skipped and edited audio/deleted lyric.
Each case first published real generated audio and its lyric sidecar, then removed only its synthetic source.
Missing-source-only controls passed before each discrepancy failed to produce Held.
The additional red case proved that an earlier unreadable audio file could hide a later missing lyric.

| Regression group | Evidence |
| --- | --- |
| Real publication | Exact surviving bytes, approval, ownership, skipped-source marker and prior History remain; one Held event appears. |
| Inert controls | Missing source alone, unchanged output and repeated holds cause no job revision or History churn. |
| Scheduling | 205 owners, early evidence error, fixed upper boundary, later arrivals, restart and wrap retain fair progress. |
| Interrupted hash | A descriptor-aware test context cancels during a real hash after durable admission; restart reaches the later owner. |
| Concurrency | Deterministic evidence/finalizer coordination covers revision, queue, active state, pending journal, ownership and unversioned edits. |
| Real pass interleaving | A descriptor-aware context acquires the job lock during hashing and saves a competing queue decision. |
| Filesystem changes | Source reappearance, changed output witness, missing-output reappearance and an actual write during hashing discard stale evidence. |
| Evidence errors | Non-root permission refusals, source symlinks, invalid parents, output symlinks, oversized files and cancellation produce diagnostics. |
| Atomicity | Injected job, History and progress-save failures preserve job data, previous History and surviving bytes. |
| Opaque data | Raw approval fields, external ownership and unknown release fields survive a successful hold. |
| Manual page | An authenticated synthetic scan exposes escaped audit errors and later shows the normal missing-output hold. |

### Earlier exact check commands (PRE-FIX)

All containers used local cached images, read-only checkout and dependency mounts, and disabled external networking.
The runtime image was `music-flow-check:dev`, identifier `abf763c2dce1`.
The race compiler image was the locally cached `golang:1.27.3-bookworm`, identifier `972b4110ba0f`.
The container directory `/tmp` held disposable caches and synthetic stores.
The race build used a task-created temporary output directory; the task removed both compiled test binaries afterward.

The common options and settings are defined in the corrected command section above.

The following wrapper expresses the exact common container options used for baseline and initial red:

```sh
root_offline() {
  docker run --rm --pull never --network none --read-only \
    --cap-drop ALL --security-opt no-new-privileges \
    --mount "type=bind,source=$PWD,target=/src,readonly" \
    --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
    --tmpfs /tmp:rw,exec,size=2g --workdir /src \
    --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
    --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
    music-flow-check:dev "$@"
}
root_offline go test -count=1 -timeout=180s -run '^TestDiscovery' ./internal/flow
root_offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryAbsentSourceOutputIntegrity$' ./internal/flow
```

The final non-root wrapper adds the user/group and temporary home settings:

```sh
offline() {
  docker run --rm --pull never --network none --read-only --user 10001:10001 \
    --cap-drop ALL --security-opt no-new-privileges \
    --mount "type=bind,source=$PWD,target=/src,readonly" \
    --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
    --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
    --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
    --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
    music-flow-check:dev "$@"
}
offline go test -v -count=1 -timeout=180s -run '^TestDiscoveryOutputMissingLyricAfterUnreadableAudio$' ./internal/flow
offline go test -v -count=1 -timeout=180s -run '^Test(DiscoveryOutput|Jobs)' ./internal/web
offline sh -c '
  go test -v -count=1 -timeout=180s -run "^Test(Discovery|Queue|Startup|JobRead|JobID|SourceIntegrity|TechnicalDiagnostic|UnsafePublication|PublicationRetry|Jobs|History|ManualApproval)" ./internal/flow ./internal/web
  tests=$?; echo "synthetic tests exit=$tests"; test "$tests" -eq 0 || exit "$tests"
  go vet ./internal/flow ./internal/web
  vet=$?; echo "scoped vet exit=$vet"; test "$vet" -eq 0 || exit "$vet"
  formatted=$(gofmt -l internal/flow/discovery.go internal/flow/discovery_outputs.go internal/flow/discovery_outputs_test.go internal/web/discovery_outputs_test.go)
  test -z "$formatted"; fmt=$?; printf "%s\n" "$formatted"; echo "scoped gofmt exit=$fmt"; exit "$fmt"
'
```

The first direct race command failed because the runtime-check image lacks a C compiler.
It exited 2 with `go: -race requires cgo; enable cgo by setting CGO_ENABLED=1`.
The final check compiled with the cached Go image instead, without installing dependencies:

```sh
work="$(mktemp -d /tmp/music-flow-integrity-race-v2.XXXXXX)"
mkdir "$work/out"
chmod 777 "$work/out"
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/out" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -c \
  'go test -c -race -o /out/flow.test ./internal/flow && go test -c -race -o /out/web.test ./internal/web'
docker run --rm --pull never --network none --read-only --user 10001:10001 \
  --cap-drop ALL --security-opt no-new-privileges \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --mount "type=bind,source=$work/out,target=/tests,readonly" \
  --tmpfs /tmp:rw,exec,size=2g --workdir /src --env HOME=/tmp \
  music-flow-check:dev sh -c \
  '/tests/flow.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscovery(AbsentSource|Output)" && /tests/web.test -test.v -test.count=1 -test.timeout=180s -test.run="^TestDiscoveryOutput"'
rm -f "$work/out/flow.test" "$work/out/web.test"
```

Here `mktemp -d` creates a private parent directory; `chmod 777` permits the non-root container to write only its binary subdirectory.
`rm -f` removes only the two test binaries created by this task.

Intermediate development checks exposed two corrected integration issues.
An ordinary output-page boundary initially changed the source scan's success return.
Restart initially replaced an earlier output-evidence diagnostic with a generic interruption notice.
Logs remain in `/tmp/music-flow-integrity-development.log`, `/tmp/music-flow-integrity-green.log` and `/tmp/music-flow-integrity-final.log`.
Those logs describe earlier candidates, not the final result.
Temporary logs can expire; this document retains the exact scope and commands.

## Earlier limits and acceptance gates (PRE-UNREADABLE-SOURCE change)

| Status | Limit or gate |
| --- | --- |
| VERIFIED | This closes absent-source published/skipped detection only, not every possible output-audit gap. |
| VERIFIED | Unreadable-present sources remain outside this addition; ordinary discovery can fail before reaching their owned output. |
| VERIFIED | Startup recovery and ordinary present-source error classification retain their earlier behavior. |
| VERIFIED | A single filesystem call, store-lock wait or complete-row decode has no hard cancellable wall-clock guarantee. |
| VERIFIED | Reads observe current filesystem evidence; they cannot exclude an external write after the final witness check. |
| VERIFIED | One complete saved job remains the decoding unit; this adds no global library load or new record-size ceiling. |
| NOT CHECKED | Pending for the corrected candidate: full repository test suite, browser behavior and independent review. |
| NOT CHECKED | Exact release-image build, real-media behavior, remote-filesystem failure modes, player behavior and production acceptance. |

The PRE-FIX template check followed a wording clarification of the separate source and output pass limits.
The earlier race check covers only that earlier implementation; corrected-candidate race evidence appears above.

The repeated offline container setup can become a deterministic script at `scripts/check-discovery-integrity.sh` in a separate authorized change.
