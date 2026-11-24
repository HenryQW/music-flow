# Published manual genre correction

VERIFIED: This slice uses the ordinary direct track-correction transaction and normal staged publication.
The separate Genre form avoids changes to existing title and artist evidence or consent.
`GENRE` is not a required core field.

## Published Chinese genre conversion

A published current-source track can convert one selected Traditional Chinese genre value to Simplified Chinese.
The preview requires written evidence and separate confirmation of the language of that value.
It binds the complete ordered genre set, source version, selected position and converter identity.
A new preview request retires the earlier preview, even if the new request fails.

Applying the preview requires separate confirmation of unchanged recording and edition, and consent to queue replacement.
It keeps the other genre values in order and retains the earlier correction and field source in conversion history.
A permitted source link carries that history; cancellation restores the incoming track's earlier history.
A link refuses an incoming genre correction rather than erase it. The history limit is 64 decisions per job.
The conversion grants no classification, identity or provider authority. The old output stays until validation succeeds.

| Synthetic check | Evidence |
| --- | --- |
| Generated-audio publication and link | `/tmp/music-flow-published-unknown-link-publication.uUap70py/test.log` |
| Queue, journal and protected evidence | `/tmp/music-flow-published-unknown-link-safety.H4xU2a7o/test.log` and `/tmp/music-flow-published-unknown-link-restart.KJQUPL5W/test.log` |
| Raw evidence and allocation | `/tmp/music-flow-published-unknown-link-raw.tj3149cg/test.log` |
| Authenticated form and scoped static analysis | `/tmp/music-flow-published-unknown-link-web.C95YAXgj/test.log` and `/tmp/music-flow-published-unknown-link-vet.QrVBCxAJ/vet.log` |

A local image built from the root Dockerfile exercised this flow through actual HTTP forms.
The service ran without network access, with a read-only root and source, as user 10001.
Separate language, identity and replacement consent refusals preserved the prior output.
Generated audio retained the other ordered genres and identical decoded audio after replacement.
The source, output and conversion evidence survived a graceful restart; see `/tmp/music-flow-genre.CpO6gsL6/REPORT.md`.
The build-input manifests matched, and the checkout matched the snapshot when checked later.
The snapshot was not atomic, and the successful build used network access.

A separate browser session signed in and submitted the preview and replacement forms for generated audio.
It converted only the selected genre, preserved the other tags and decoded audio, and retained the evidence after a graceful restart.
Browser validation blocked each missing language, identity or replacement consent before submission; the earlier HTTP check covered server-side refusals.
The 208 selected runtime inputs matched the image snapshot in sequential comparisons; the snapshot was not atomic.
One help command omitted the required session flag; it did not start or attach to a browser. The named session was closed.
See `/tmp/music-flow-browser-acceptance.p8gmxmEm/REPORT.md`.
Independent reviews identified and rechecked saved-evidence defects; they did not run tests.
The final narrow unknown-linked-evidence guard followed the last review.
Mixed unsupported evidence can still block startup or unrelated publication; preserve the original records and journals.
Real media, live providers, players and production acceptance remain unverified.

## First-approval review

A separately consented Simplified Chinese conversion can use the winning, separately reviewed iTunes or MusicBrainz genre. It can also use a reviewed manual genre or an independently reviewed imported genre. The original decision and values, source, priority generation, language evidence and converter identity remain bound. Manual genre has priority. Link cancellation restores the original evidence as stale, not as approval authority. See [conversion boundaries and checks](LANGUAGE-CONVERSION.md).

The combined manual and imported conversion candidate passed 205 selected offline tests and scoped static analysis. A generated-audio test exercised imported genre conversion with independently reviewed iTunes DATE and album-artist conversion through both approval paths. A grouped static review found no concrete issue. See `/Users/henry/.local/state/music-flow-validation/genre-itunes-reconcile.TFs5QfYc/REPORT.md` and `/tmp/music-flow-integrated-genre-date-cross.log`. No live provider, real media, player or production check was run.

Focused offline checks passed for link cancellation and protected evidence in `/tmp/music-flow-genre-merged-evidence-final.log`. Generated-audio publication passed for both provider genres in `/tmp/music-flow-genre-merged-publication-final.log`. Authenticated form checks and scoped static analysis passed in `/tmp/music-flow-genre-merged-web-tests.log` and `/tmp/music-flow-genre-merged-vet.log`. A grouped source review found no concrete issue; it ran no tests.

A local image built from a file-by-file, non-atomic checkout copy exercised the ordinary approval path through actual HTTP forms. It used generated audio and a fake MusicBrainz provider. Separate genre, priority, language, conversion, import-completion and processing consents were required. The output contained `流行音乐`; the saved evidence retained `流行音樂` and survived a graceful restart. The source and output hashes stayed unchanged. Five sequential build-input manifests matched, and the checkout build inputs matched the copy when checked later. A source-rescan regression test was added afterward. See `/tmp/music-flow-chinese-genre.VWoNxkRv/evidence/REPORT.md`. Build-time network isolation, real media, live providers, players and production remain unverified.

A generated-source rescan check covered both providers after explicit discard of the separate iTunes edition decision. The scan retained the stale conversion evidence without approving it. Separate consent could discard that stale conversion. For MusicBrainz, a further separate discard removed the stale genre choice and its priority review without approval. See `/tmp/music-flow-genre-recovery.lbAp2L/test.log`.

A separately consented MusicBrainz review can select one genre association from the exact saved recording observation. It retains the reviewed recording identity, source, original genre values and independent written rationale. A separate source-priority review binds the current manual and iTunes choices. Manual genre has priority. The choice grants no identity, import-completion, classification or processing authority.

The combined candidate passed focused offline flow and web checks, including both approval paths, source changes, link cancellation and protected evidence. The integrated recording-observation lifecycle checks passed separately in `/tmp/music-flow-recording-genre-observation-integrated.log`. Scoped static analysis passed. A generated-audio probe published `ambient`, preserved the source and retained the evidence after a graceful restart; see `/tmp/music-flow-recording-genre-publication.log`. A browser rendered a saved synthetic response with separate unchecked consents; it did not submit a form. A grouped static review found no concrete issue. A broader test command timed out; the relevant tests passed when split.

A local image built from a frozen checkout processed generated audio through actual HTTP forms and a fake MusicBrainz provider. It refused missing observation, genre, priority, import-completion and processing consents. A separately approved file contained `Synthetic Ambient`; source and output hashes and approved evidence survived a graceful restart. The harness incorrectly expected History to show the genre text and failed that assertion; the output and stopped database supplied the evidence instead. Seven checkout files changed after the snapshot, so this image does not validate the current checkout. See `/tmp/music-flow-genre-e2e.l0SjLmFy/evidence/REPORT.md`. Real media, provider coverage, players and production remain unverified.

A separate iTunes genre decision can use the selected song's exact retained `primaryGenreName`. It requires separately reviewed digital-edition eligibility, written descriptive rationale, the displayed provider order and independent consent. It retains the original ordered genre values and source version. A manual genre takes priority. The decision grants no identity, classification, import-completion or processing authority.

Synthetic offline checks cover ordinary and initial approval, manual priority, malformed evidence, source changes, link cancellation and restart. A generated-audio probe published `Rock` and kept the source unchanged; `/tmp/music-flow-genre-publication-probe.log`. The grouped static review identified reinspection and read-error defects; focused fixes passed `/tmp/music-flow-genre-discovery-fixes.log` and `/tmp/music-flow-genre-source-error-green.log`. The last source-error display fix followed that review. The combined flow suite timed out; the worker's earlier flow suite passed `/tmp/music-flow-itunes-genre-final-revision.GVfhRuNS.log`. Scoped static analysis passed `/tmp/music-flow-genre-final-vet.log`. These checks do not establish live provider coverage, real-media, player or production acceptance.

A separate review can save one manual genre before the first processing approval.
It retains the exact imported values and their order, source version, written rationale and separate consent.
The saved decision stays unapproved until ordinary or initial-library processing approval.
It refuses ambiguous aliases, identifier decisions, existing genre provenance and changed source bytes.
A link cancellation restores the unapproved decision; source reinspection retires it.
Processing, identity, import completion and classical classification remain separate decisions.
New manual genre rationales reject a null character because the review page cannot display it exactly.
This check does not alter historical decisions or prevent their separate discard.
An authenticated synthetic form test refused such a rationale without changing the job, then saved valid evidence; see `/tmp/music-flow-genre-null.bdcqlj0y/green.log`.

The focused synthetic checks passed `go test -p 1 -count=1 -timeout=55s ./internal/flow ./internal/web -run '^(TestFirstGenre.*|TestTrackCorrection.*|TestGenreCorrection.*|TestFirstChineseArtistBothApprovals|TestChineseArtistConversionPreservesValuesAndHistory|TestChineseTitlePreviewAndCorrection)$'`.
The offline Linux check ran as user 10001 with read-only source and no network.
A generated audio sample retained its source hash and original genre evidence through publication.
An authenticated form rendered in a browser; that check used saved synthetic output, not a live submission.

An independent review found malformed promoted and nested correction evidence could be rewritten.
Focused regressions now hold those records without rewriting them, including across restart.
The final independent recheck failed to return a result, so its review is not claimed.
The checks do not establish real-media, provider, player or production acceptance.

## MusicBrainz observation boundary

The [MusicBrainz API](https://musicbrainz.org/doc/MusicBrainz_API) documents `inc=genres` for recording lookups. These genres are community tags, not an original-credit or edition decision. A public [recording lookup](https://musicbrainz.org/ws/2/recording/d94561ce-bc80-4caf-b716-4e37259429ae?inc=genres&fmt=json) returned an empty genre list. A separate [release-group lookup](https://musicbrainz.org/ws/2/release-group/3bd76d40-7f0e-36b7-9348-91a33afee20e?inc=genres&fmt=json) returned multiple genres. These two responses do not establish recording coverage or authorize a genre for an imported track.

MusicBrainz lists genre names as core data, but [genre associations as supplementary data](https://musicbrainz.org/doc/MusicBrainz_Database). Its [data licence](https://musicbrainz.org/doc/About/Data_License) applies Creative Commons Attribution-NonCommercial-ShareAlike 3.0 to supplementary data. A recording's association with a genre is not covered by the core-data licence. Review attribution and applicable use terms before distributing or using these observations beyond the local review.

A separate, consented [recording genre observation](RECORDING-GENRE-OBSERVATION.md) retains bounded provider evidence without choosing a genre or granting processing authority. Empty and failed retries preserve the previous nonempty observation for the same recording.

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
At that stage, no provider, automatic matching, classification, genre priority, deletion, bulk correction or first-approval genre editor was supplied.
Required provider access/content-use checks, automatic intake/approval and broader first-release acceptance remain open.

## Protected-form boundary corrections

VERIFIED: Two request-boundary regressions now have authenticated rendered-form regressions with observed red and green results.

| Boundary | Smallest correction | Retained protection |
| --- | --- | --- |
| Encoded body | `/correct-genre` and `/review/genre` allow `3*(65536+2000)+4096`, or 206704 encoded bytes. | The decoded genre and rationale limits remain 65536 and 2000 bytes. Larger bodies still fail before the handler. |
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
