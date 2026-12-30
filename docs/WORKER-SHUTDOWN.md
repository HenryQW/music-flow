# Worker shutdown between file reads

VERIFIED: The worker passes its context into source copying and the pre-journal Ownership check and Source recheck hashes.
The original source-copy fix changed one worker call; the integrity extension changes two additional worker calls and their shared hash helpers.
VERIFIED: The full offline suite, static analysis, focused race checks and independent review passed.
The earlier full-suite and review results below precede this extension.
This result does not establish release completion, production acceptance or bounded shutdown for every operation.

## Flow and unchanged safety rules

The proposal requires graceful shutdown, unchanged sources, retained published copies and restart-safe approved work.

```mermaid
flowchart TD
    A[Store.Run receives shutdown context] --> B[ProcessOne reserves approved queued job]
    B --> C[Ownership check uses checkOwnedContext]
    C --> D[Source copy uses copySourceContext]
    D --> E{Copy interrupted between reads?}
    E -->|Yes| F[Retain private partial source and prior output]
    F --> G[Save Queued with original approval and retry budget]
    G --> H[Fresh ProcessOne stages, validates and publishes]
    E -->|No| I[Audio preparation]
    I --> J[Source recheck uses checkHashContext]
    J --> K[Existing output staging, journal and publication]
    C -->|Read cancelled| G
    J -->|Read cancelled| F
```

| Boundary | Verified behavior |
| --- | --- |
| Context | `Run` passes its context through `ProcessOne` and `process`; copying and the two pre-journal hashes keep it. |
| Actual reads | `contextReader` checks cancellation before underlying reads in copying, Ownership check and Source recheck. |
| Source access | The existing regular-file open remains confined beneath the root and rejects symbolic links. |
| Copy size | The existing 512 MiB source limit remains; MiB means 1,048,576 bytes. |
| Interrupted copy | A returned cancellation stops before preparation or journal creation; private evidence remains outside the library. |
| Classification | Safety holds precede transient retries; `shutdownInterrupted` only requeues a matching cancellation or qualifying killed command. |
| Queue | Reservation increments the attempt; shutdown saves the same approval, ownership and existing retry count, deadline and cause. |
| Journal | These pre-journal interruptions create no journal; publication mutation and recovery keep their existing synchronous checks. |
| Classical guard | Classical source recheck follows journal creation and also runs during recovery; its last source check remains unchanged. |
| Callers without context | `copySource`, `rootHash`, `checkHash` and `checkOwned` retain background-context wrappers for their existing callers. |

## Original source-copy regression

`internal/flow/processing_shutdown_test.go` first generates synthetic audio and publishes it through the real worker.
It then queues a replacement with its accepted metadata, identity note, source hashes, ownership and an existing two-retry budget.
No real media, provider request, fake copy, sleep, new production hook or added dependency drives the regression.

| Observation | Required signal |
| --- | --- |
| Live start | The test starts with an uncancelled context and no observed source descriptor. |
| First read boundary | The test observes the actual source descriptor at offset zero during Source copy and permits that read. |
| Cancellation | At the next boundary, the descriptor offset matches a nonempty, incomplete private destination containing the exact source prefix. |
| Stage | The test checks Source copy at both boundaries, preventing cancellation before work or during a later stage. |
| Durable result | Only reservation and shutdown History events appear; the saved job remains Queued with the exact shutdown message. |
| State preservation | Whole-job comparison protects approval, identity, source, ownership, profile and the complete existing retry budget. |
| File preservation | Exact input and prior published bytes, modes and modification times remain unchanged; only the partial private source appears. It stays over a restart. A later attempt of the same track removes it after its own verified copy holds the same bytes. |
| No publication attempt | There is no new journal, output, preparation file or additional History event. |
| Restart | Reopening preserves the complete queued job, History and partial copy. |
| Fresh attempt | A real later `ProcessOne` publishes validated output without fresh approval and retains the interrupted evidence. |
| Failure controls | Actual staging permission denial remains Failed; an actual missing source remains Held when a live attempt reaches Source copy. |

The descriptor-aware context follows the existing `outputPassContext` test pattern.
It observes `/proc/self/fd` and the actual descriptor position rather than substituting a reader.
The initial red run completed without observing either copy boundary; its context remained live and the regression failed.
The production change made that same regression interrupt the actual partial copy.

## Original source-copy checks

VERIFIED: All checks used Linux on 64-bit Arm, Go 1.27.3 and user/group 10001.
Checkout and dependency-cache mounts were read-only; image pulls and networking were disabled.
Temporary memory filesystems held ordinary build caches and synthetic files.
Race compilation used cached `golang:1.27.3-bookworm`; execution used cached `music-flow-check:dev` with its audio tools.

| Check | Result | Host log |
| --- | --- | --- |
| Initial regression, before implementation | Exit 1, expected: `boundaries=0 partial="" cancelled=<nil>` | `/tmp/music-flow-shutdown-06e97-red.log` |
| New regression and actual failure controls | Exit 0 | `/tmp/music-flow-shutdown-06e97-green.log` |
| Focused worker, retry, queue and safety selection | Exit 0; 28 top-level tests | `/tmp/music-flow-shutdown-06e97-focused.log` |
| Relevant race selection | Compilation and execution exited 0; 9 top-level tests | `/tmp/music-flow-shutdown-06e97-race.log` |
| Scoped static analysis and formatting | Both exited 0; no unformatted paths | `/tmp/music-flow-shutdown-06e97-static.log` |

The ordinary runner was `/tmp/music-flow-shutdown-06e97-offline.sh`.
Its complete body follows.

```sh
#!/bin/sh
set -eu
exec docker --context desktop-linux run --rm --pull never --network none --read-only --user 10001:10001 \
 --cap-drop ALL --security-opt no-new-privileges \
 --mount "type=bind,source=/Users/henry/Git/HenryQW/music-flow,target=/src,readonly" \
 --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
 --tmpfs /tmp:rw,exec,nosuid,size=2g --workdir /src --env HOME=/tmp \
 --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off --env GOSUMDB=off \
 --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
 music-flow-check:dev "$@"
```

| Option or setting | Meaning |
| --- | --- |
| `set -eu` | Stop on command failure and unset shell variables. |
| `--context` | Select the local Docker daemon. |
| `--rm`, `--pull never` | Remove only the task container after exit and forbid image downloads. |
| `--network none`, `--read-only` | Disable container networking and protect its image filesystem. |
| `--user`, `--cap-drop`, `--security-opt` | Select the non-root identity, remove capabilities and forbid privilege gains. |
| `--mount` | Attach the checkout and dependency volume read-only. |
| `--tmpfs`, `--workdir`, `--env` | Select disposable writable memory, the working directory and environment values. |
| `HOME`, `GOCACHE` | Keep home and build-cache writes in disposable storage. |
| `GOMODCACHE` | Select the read-only dependency cache. |
| `GOPROXY=off`, `GOSUMDB=off`, `GOTOOLCHAIN=local` | Disable module, checksum-service and toolchain downloads. |
| `-v`, `-count=1`, `-timeout`, `-run` | Show test names, disable result reuse, bound execution and select tests. |
| `-c`, `-race`, `-o` | Compile without running, enable race detection and select the binary path. |
| `-test.*` | Pass the corresponding options directly to the compiled test binary. |
| `CGO_ENABLED=1` | Enable Go's C interoperability for race compilation. |
| `gofmt -l`, `test -z` | List unformatted files and require empty output. |

Exact red and green invocations:

```sh
sh /tmp/music-flow-shutdown-06e97-offline.sh go test -v -count=1 -timeout=180s -run '^TestProcessingSourceCopyShutdown$' ./internal/flow
sh /tmp/music-flow-shutdown-06e97-offline.sh go test -v -count=1 -timeout=180s -run '^TestProcessingSourceCopy' ./internal/flow
```

The focused runner executed this selection:

```sh
go test -v -count=1 -timeout=240s -run '^Test(Processing|PublicationRetry|Queue|SourceIntegrity|TechnicalDiagnostic|ReadsRefuseSwappedPaths|PathAndOwnershipBoundaries|PublicationRestartAtEachBoundary|InterruptedPublicationDoesNotRestoreExternalDeletion|ReplacementRetainsEditedBytes|DiscoveryOutputDiagnosticCurrentCancellation|DiscoveryOutputInterruptedAdmissionMakesProgress|DiscoveryOutputUnstableReadEvidence|DiscoveryCancellation)' ./internal/flow
```

The final two selector alternatives have no current matching tests; the recorded count includes only actual executed tests.
The race runner explicitly included the existing actual changing/cancelled-read test.
Its host script was `/tmp/music-flow-shutdown-06e97-race.sh`.
The compiled binary remained in task-owned `/tmp/music-flow-shutdown-06e97-race.v0YAkL/out/flow.test`, outside the checkout.
Compilation used the ordinary runner's read-only source and dependency boundaries.
Only compilation added a writable task-owned binary directory; execution mounted that directory read-only without source or dependency mounts.

```sh
go test -c -race -o /out/flow.test ./internal/flow
/checks/flow.test -test.v -test.count=1 -test.timeout=240s -test.run='^Test(Processing.*|PublicationRetryShutdownBudget|PublicationRetryBeforeJournalSafetyAndCancel|DiscoveryOutputChangingAndCancelledReadsHaveNoEvidence|DiscoveryOutputInterruptedAdmissionMakesProgress|DiscoveryOutputDiagnosticCurrentCancellation)$'
go vet ./internal/flow
test -z "$(gofmt -l internal/flow/store.go internal/flow/processing_shutdown_test.go)"
```

## Pre-journal integrity extension

VERIFIED: Only the worker's Ownership check and Source recheck receive the context-aware integrity calls.
`rootHashContext` keeps the existing confined regular-file open, size cap and digest, adding only `contextReader` around actual reads.
`checkHashContext` keeps the exact missing-file wrapper, mismatch hold and technical-error behavior.
`checkOwnedContext` keeps the same per-file check and hold message.
The original helpers call these implementations with `context.Background` because many existing callers have no context.
No request, publication exchange, preflight, journal recovery or cleanup caller receives a cancellation context.

`processing_integrity_test.go` reuses the actual synthetic publication and queued-replacement fixture from the original regression.
Its stage-aware descriptor context observes offset zero, permits the first real hash read, then cancels at the next read boundary.
Both new boundaries consumed 32,768 bytes before cancellation.
The stage and descriptor predicates exclude source-copy reads, prior cancellation and later stages.
Both subtests failed against the unchanged integrity calls with zero observed boundaries and an uncancelled context.

| Assertion | Verified result |
| --- | --- |
| Ownership interruption | No private stage, output or journal was created. |
| Source recheck interruption | Only prepared private `source.flac` and `audio.m4a` remain; no sidecar staging, journal or partial publication appears. |
| Source and prior output | Exact bytes, modes and modification times remain unchanged. |
| Job | Queued with the exact shutdown message; whole-job comparison preserves approval, identity, ownership, profile and retry count, due time and cause. |
| History | Only reservation and shutdown result appear; prior History remains exact. |
| Restart and fresh attempt | Saved job, History and private evidence persist; normal validated publication succeeds without new approval. |
| Live error controls | Actual missing and changed files remain Held; actual permission denial remains Failed at both named worker stages. |
| Cancelled error controls | Actual missing and unreadable owned-file opens remain Held and Failed respectively through real `ProcessOne`, not shutdown retries. |
| Helper contract | Missing and permission errors survive prior cancellation; a completed live mismatch remains a hold after cancellation. |
| Existing callers | Context and no-context checks return the same failure text and hold classification for actual failure fixtures. |
| Classical and recovery | Existing classical lifecycle, journal-safety, boundary-restart and retry tests passed without changing their cancellation policy. |

The live Source recheck error controls change the actual source only after copying, when audio preparation attaches its context.
Audio tools continue to use the private copy; the source recheck then observes the actual missing, changed or unreadable source.
No fake hash, sleep, provider, dependency or new production hook drives these tests.

Two earlier tests assumed prior cancellation could still reach Source copy after reading owned output.
They failed once Ownership check correctly stopped on cancellation; development logs retain those failures.
The source-copy failure controls now use live contexts to reach their named stage.
The earlier cancelled/missing-source test first verifies queued shutdown, then verifies a fresh attempt holds the missing source.
A prior cancellation never authorizes publication or clears the source hold on a fresh attempt.

| Check | Exact result | Host log |
| --- | --- | --- |
| Red, both integrity stages | Exit 1, expected; each reported `boundaries=0 offset=0 cancelled=<nil>`. | `/tmp/music-flow-integrity-d861-red.log` |
| Green, both integrity stages | Exit 0; each observed an actual 32,768-byte hash read and completed restart/resume. | `/tmp/music-flow-integrity-d861-green.log` |
| Actual failure controls and adjusted earlier tests | Exit 0. | `/tmp/music-flow-integrity-d861-controls.log` |
| Cancelled actual worker open failures | Exit 0. | `/tmp/music-flow-integrity-d861-cancelled-open.log` |
| Focused worker, queue, safety, retry and classical tests | Exit 0; 39 top-level tests. | `/tmp/music-flow-integrity-d861-focused.log` |
| Relevant race checks | Compilation and execution exited 0; 16 top-level tests. | `/tmp/music-flow-integrity-d861-race.log` |
| Scoped static analysis and formatting | Both exited 0; no unformatted files. | `/tmp/music-flow-integrity-d861-static.log` |

The new ordinary runner is `/tmp/music-flow-integrity-d861-offline.sh`, byte-identical to the original runner above.
All current checks used non-root user/group 10001, read-only checkout and dependency-cache mounts, disabled networking and no image pulls.
The race runner is `/tmp/music-flow-integrity-d861-race.sh`.
It compiled with cached `golang:1.27.3-bookworm` and ran with cached `music-flow-check:dev` and its audio tools.
Its binary directory is `/tmp/music-flow-integrity-d861-race.x4OzQW/out`, outside the checkout.
Only the compiler mounted that task-owned directory writable; the runtime mounted it read-only without source or dependency mounts.

The exact red invocation ran before implementation; the same invocation produced the first green result afterward:

```sh
sh /tmp/music-flow-integrity-d861-offline.sh go test -v -count=1 -timeout=180s -run '^TestProcessingIntegrityShutdown$' ./internal/flow
```

The runner executed these additional commands:

```sh
go test -v -count=1 -timeout=180s -run '^Test(ProcessingIntegrityFailures|IntegrityCheckCancelledFailures|ProcessingSourceCopyNonCancellationFailures|SourceIntegrityHoldsPreviousOutput)$' ./internal/flow
go test -v -count=1 -timeout=180s -run '^TestProcessingIntegrityCancelledOpenFailures$' ./internal/flow
go test -v -count=1 -timeout=300s -run '^Test(Processing|IntegrityCheck|PublicationRetry|Queue|SourceIntegrity|TechnicalDiagnostic|UnsafePublication|ReadsRefuseSwappedPaths|PathAndOwnershipBoundaries|PublicationRestartAtEachBoundary|InterruptedPublicationDoesNotRestoreExternalDeletion|ReplacementRetainsEditedBytes|ClassicalMapping)' ./internal/flow
go test -c -race -o /out/flow.test ./internal/flow
/checks/flow.test -test.v -test.count=1 -test.timeout=300s -test.run='^Test(Processing|IntegrityCheck|PublicationRetryShutdownBudget|PublicationRetryRechecksJournalSafety|SourceIntegrity|TechnicalDiagnostic|ClassicalMappingAuthorityIntegrityAndJournal|ClassicalMappingPublicationAndSameIdentityLifecycle|PublicationRestartAtEachBoundary|ReadsRefuseSwappedPaths)'
go vet ./internal/flow
test -z "$(gofmt -l internal/flow/files.go internal/flow/store.go internal/flow/processing_integrity_test.go internal/flow/processing_shutdown_test.go internal/flow/hold_test.go)"
```

Development-only failures are recorded in `/tmp/music-flow-integrity-d861-existing-development.log` and `/tmp/music-flow-integrity-d861-copy-controls-development.log`.
VERIFIED: The final offline suite passed as a non-root user: `go test -p=1 -count=1 -timeout=600s ./...`.
Its log is `/tmp/music-flow-integrity-shutdown-full.XYNMXB`.
VERIFIED: Full static analysis passed: `go vet -p=1 ./...`.
Its log is `/tmp/music-flow-integrity-shutdown-vet.TQDTYz`.
The independent reviewer reported no remaining findings.

## Remaining limits and handoff

VERIFIED: Cancellation checks occur between reads; they cannot interrupt a single blocked kernel read.
Other synchronous integrity passes, including publication preflight, Classical source recheck, publication exchange and recovery, remain separate work.
The classical guard runs after a durable journal exists, including recovery of possibly exchanged files.
The authorized pre-journal-only boundary excludes changing that guard; moving it earlier would remove its final pre-publication source check.
Callers that use `copySource` without a context remain separate work.
This change adds no shutdown deadline, timeout policy, forced filesystem cancellation or generic request/publication cancellation layer.
VERIFIED, HISTORICAL: Before the integrity extension, the source-copy candidate passed the full offline suite as a non-root user:
`go test -p=1 -count=1 -timeout=600s ./...`.
Its log is `/tmp/music-flow-shutdown-final-full.KLresn`.
VERIFIED, HISTORICAL: That earlier candidate passed full static analysis: `go vet -p=1 ./...`.
Its log is `/tmp/music-flow-shutdown-final-vet.PF1uhL`.
The independent reviewer reported no remaining findings for that earlier candidate.
Those full-suite and review results do not validate the integrity extension.
NOT CHECKED: Current full-suite validation, independent combined-candidate review, exact release-image acceptance and production behavior remain open.
No file was staged or committed for this task; unrelated shared-checkout work remains in place.

Automation candidate: keep repeated deterministic offline worker checks in a scoped script if Main requests that follow-up.
No permanent validation wrapper was added here.
