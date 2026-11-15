# Published manual genre correction

VERIFIED: This slice uses the ordinary direct track-correction transaction and normal staged publication.
The separate Genre form avoids changes to existing title and artist evidence or consent.
`GENRE` is not a required core field.

## Contract

| Boundary | Behavior |
| --- | --- |
| Scope | One already published track with current-source approval, written identity evidence, owned output and no pending work. |
| Input | One exact nonempty canonical `GENRE` scalar and an independent explicit field selection. |
| Meaning | Administrator descriptive judgement or independently usable evidence, not an asserted original music credit. |
| Evidence | Independent written genre rationale, 1 to 2000 bytes after surrounding whitespace removal. |
| Consent | Fresh unchanged-recording/exact-edition confirmation and separate explicit consent to queue the complete replacement. |
| Replacement | Replace the complete ordered canonical set with that scalar. Never merge, split punctuation, translate or infer taxonomy. |
| Refusals | Empty, unchanged exact sets, padded, multiline, control, invalid Unicode or values above 65536 bytes. |
| Aliases | Refuse noncanonical normalized genre keys in approved or current-source tags, and noncanonical field provenance. |
| Decisions | Refuse existing genre identifier/uncertain designations and verified-identifier decisions, including aliases or decisions without a tag. |
| Projection | Require the corrected scalar to survive the existing `Metadata.Published` projection exactly. |
| Integrity | Check revision, actual source hash and every owned output before saving. Refuse changed or missing bytes. |
| Transaction | Save exact ordered before/after values, manual provenance, rationale, original source/version and consent time with queue and generic History. |
| Limits | Apply existing evidence and 524288-byte job limits before and after correction. Never truncate evidence to fit. |
| Edition evidence | Retain supported edition-reuse evidence. Existing typed-save guards refuse unknown structured fields rather than erase them. |
| Previews | Retire only metadata, lyric and relationship previews, as the existing direct correction does. |
| Files | Preserve old output until normal native read-back, encoded-audio validation and journalled replacement succeed. |
| Other data | Keep all other tags, artwork, lyrics, identifiers, identity, source evidence, classical mapping, profile, ownership and filename stem. |
| Authority | `Classical` is only a genre string. It creates no classification, composer/artist mapping, work/role evidence or provider authority. |
| Lifecycle | Restart, rebuild, same-identity upgrade and source link keep original evidence versions. Permitted cancellation restores prior boundaries. |
| Different identity | New approval does not inherit earlier genre values, manual provenance or correction evidence. |
| Cancellation | Cancelling queued work keeps the saved correction and earlier published bytes; it is not an approval rollback. |

## Ordinary form

Open **Correct genre** from the published Jobs row.
The form displays every exact saved canonical value in order, including empty values and absence.
The labelled new-value input contains the exact proposed scalar before submission.
Its field selection, identity confirmation and queued-replacement consent start unchecked.
Rejected fields remain escaped and read-only, separate from fresh controls.
Neither stale inputs nor submitted consent populate another approval's controls.
Authentication, origin protection, request token, body-only singleton fields and known-field checks apply.
Title and artist forms retain their existing actions, fields and original-credit requirements.
Review shows genre evidence separately from title/artist and identity evidence.
The form describes saved approval values, not a fresh inspection of published tags.

```mermaid
flowchart LR
    A[Published current-source approval] --> B[Separate genre rationale and fresh consent]
    B --> C[Direct correction transaction]
    C --> D[Queued replacement with exact field evidence and History]
    D --> E[Native write and exact read-back in private staging]
    E --> F[Normal validated publication]
```

## Initial slice validation and remaining gates

These results describe the original slice before the protected-form corrections below.

VERIFIED: The scoped offline checks below exited 0 in `music-flow-check:dev`, using Docker context `desktop-linux`.
The existing image identifier was `sha256:abf763c2dce1f1be323c74a69e5e5ae69210953ed0c3dd137e9cb84606e58abd`.
Checkout and dependency-cache mounts were read-only. External networking and image pulls were disabled.
Only temporary build storage and synthetic fixtures were writable.

| Check | Exact command | Result |
| --- | --- | --- |
| Scoped regressions | `go test -run '^Test(GenreCorrection|TrackCorrection|EditionReuse|ClassicalMapping|CancelLink)' -count=1 -timeout=240s ./internal/flow ./internal/web` | Exit 0; flow 15.793 seconds, web 3.510 seconds. |
| Final strengthened native regression | `go test -run '^TestGenreCorrectionNativePublicationAndIdentityBoundaries$' -count=1 -timeout=240s ./internal/flow` | Exit 0; 2.170 seconds, including nonempty artwork and a verified identifier. |
| Static analysis | `go vet ./internal/flow ./internal/web` | Exit 0 on the final candidate. |
| Formatting | `test -z "$(gofmt -l internal/flow/track_correction.go internal/flow/genre_correction_test.go internal/flow/store.go internal/web/server.go internal/web/genre_correction.go internal/web/genre_correction_test.go)"` | Exit 0 on the final candidate. |

`-run` selects tests; `-count=1` disables test-result reuse; `-timeout=240s` limits each test process to four minutes.
`-l` lists unformatted files; `test -z` requires an empty list.
The environment used `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local CGO_ENABLED=0`.
These settings select read-only dependencies, temporary build storage, disabled downloads/checksum requests, the local toolchain and no native C linking.
Tests cover request, approval, worker and publication paths, refusal/rollback, exact retained evidence, cancellation and identity boundaries.
They use generated audio and local synthetic catalogue fixtures, not live providers or real media.
Two earlier setup attempts reported parse errors or an absent mounted test file.
Read-only probes then confirmed complete files, and the subsequent checks passed. No application test failure remained.

NOT CHECKED: Browser, assistive-technology, independent review, full-suite, player, real-media and production acceptance.
Native tests cover MPEG-4 audio container (M4A) and MPEG Layer III (MP3) listening copies only.
An arbitrary value or unrelated tag can still fail native read-back; that failure must stop replacement.
No provider, automatic matching, classification, genre priority, deletion, bulk correction or first-approval genre editor is supplied.
Required provider access/content-use checks, automatic intake/approval and broader first-release acceptance remain open.

## Protected-form boundary corrections

VERIFIED: Two request-boundary regressions now have authenticated rendered-form regressions with observed red and green results.

| Boundary | Smallest correction | Retained protection |
| --- | --- | --- |
| Encoded body | Only `/correct-genre` allows `3*(65536+2000)+4096`, or 206704 encoded bytes. | The decoded genre and rationale limits remain 65536 and 2000 bytes. Larger bodies still fail before the handler. |
| Unloadable target | Capture parsed non-token fields before target lookup. Return a standalone read-only refusal for missing, malformed or nonexistent targets. | Escape every retained key/value, including repeats. Omit request tokens, forms, editable controls and consent controls. |

VERIFIED: The body test submits 16000 instances of `流`, or 48000 decoded genre bytes, through the rendered authenticated form.
Its genre alone needs 144000 encoded bytes. Its independent rationale contains exactly 2000 decoded bytes.
The handler queues both exact strings without changing source or published bytes.
Separate requests exceed the encoded-body, decoded-genre and decoded-rationale bounds and leave jobs, queue state, History and files unchanged.
VERIFIED: The target tests cover all three target failures for both supported listening-copy formats.
They retain Hypertext Markup Language (HTML)-like genre, rationale, unknown keys and repeated values as escaped read-only text.
They also check absent controls/tokens, unchanged source/output/History/job state, no worker reservation and unchanged ordinary GET refusal behavior.
Origin, authentication, request-token validation, unrelated routes and initial-library body allowances remain unchanged.
Bodies that cannot be parsed safely still receive the existing plain refusal, not a partial submitted-fields page.

### Exact red and green checks

`-run` selects tests; `-count=1` disables result reuse; `-timeout=180s` limits each test process to three minutes.
`-l` lists unformatted files; `test -z` requires an empty list.

| Exact command | Red result before its correction | Green result after its correction |
| --- | --- | --- |
| `go test -run '^TestGenreCorrectionEncodedBody$' -count=1 -timeout=180s ./internal/web` | Exit 1, 0.423 seconds. Valid input returned status 400 and `Form is too large or invalid.` | Exit 0, 0.391 seconds. Exact genre and rationale queued; all oversized cases refused. |
| `go test -run '^TestGenreCorrectionProtectedOrdinaryPublication$' -count=1 -timeout=180s ./internal/web` | Exit 1, 0.671 seconds. All six target subtests lost the submitted-fields display. Both former missing-identifier exceptions also failed. | Exit 0, 1.101 seconds. Target refusals and existing protected publication behavior passed. |

VERIFIED: Final combined validation used the exact candidate, not a separate worktree.

```sh
go test -run '^Test(GenreCorrection|TrackCorrection)' -count=1 -timeout=180s ./internal/web
go vet ./internal/web
test -z "$(gofmt -l internal/web/server.go internal/web/genre_correction.go internal/web/genre_correction_test.go)"
```

| Check | Result |
| --- | --- |
| Combined forms | Exit 0, 2.795 seconds. |
| Static analysis | Exit 0. |
| Formatting | Exit 0. |

Every run used the existing check image and read-only checkout/dependency-cache mounts with networking and image pulls disabled.
The environment remained `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local CGO_ENABLED=0`.
Only private temporary build storage and synthetic fixtures were writable.
No branch, staging, commit, production, real-media or external-network operation occurred.

## Combined review and final checks

Independent reviews found the request-size and rejected-input defects described above.
Their corrections passed focused regressions and an independent form recheck.
A later review found that the saved missing-genre warning stayed stale after correction.
The native publication regression failed before the warning fix and passed afterward for both output formats.
A separate exact-state test now expects the recalculated warning. Its full-job comparison remains in place.
An independent recheck passed.

The corrected checkout passed `go test -p=1 -count=1 -timeout=600s ./...` and `go vet -p=1 ./...`.
Both exited zero in offline containers with read-only checkout and cache mounts and a two-gibibyte limit.
`git diff --check` and containerized `gofmt -l cmd internal` also passed.
An initial host formatter attempt failed because `gofmt` was unavailable.
An unrestricted container attempt also listed ignored private probe files in `.context`; application formatting passed with the correct scope.
Race-enabled Genre and TrackCorrection tests passed in both flow and web packages.
The race binaries were compiled with `go test -race -p=1 -c` in `golang:1.27.3-bookworm`.
They ran in `music-flow-check:dev` against synthetic audio, with no network or image pulls.
The `-race` flag enables Go's data race detector; `-c` compiles a test binary.

A fresh synthetic browser check passed at 390 and 1,440 pixels on the corrected application.
It checked separate controls, escaped refusals, warning updates and exact queued values.
Synthetic source, output and lyric-sidecar hashes stayed unchanged during browser actions.
The browser test did not run the replacement worker after the correction.
Two evidence-audit attempts failed before the final audit passed; their causes are recorded in the report.
The report and screenshots are at `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-genre-47f1230-xsq92z0n/REPORT.md`.
Temporary evidence can expire; this document records its scope and result.

NOT CHECKED: Full-suite race checks, assistive technology, player, real-media and production acceptance.
The large genre regression establishes protected-form admission and exact queue persistence, not native publication of every maximum-length value.
Normal native read-back and publication validation must still succeed before any existing output changes.
