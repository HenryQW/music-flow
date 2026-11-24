# MusicBrainz recording genre observation

This action requests community genre tags for one separately reviewed current-source recording. It is metadata-only and unapproved. The request itself selects no genre or priority, and grants no identity, edition, classification, field or processing authority. A separate review can choose one observed genre and review source priority before processing approval; see [genre review](GENRE-CORRECTION.md#first-approval-review). The observation requires a separately saved recording identity draft. An earlier approval alone is not enough.

The action displays MusicBrainz attribution and its [data licence](https://musicbrainz.org/doc/About/Data_License). Genre associations are supplementary data under Creative Commons Attribution-NonCommercial-ShareAlike 3.0. Provider order is not a priority decision.

## Request and evidence

| Boundary | Behavior |
| --- | --- |
| Consent | A separate unchecked consent is required for each request. The request sends the reviewed recording identifier and the user's network address to MusicBrainz. |
| Identity | The saved first-approval or separately reviewed different-source identity must remain valid for the current source and review. The complete saved identity reference binds the attempt. |
| Provider | The action requests `/ws/2/recording/{id}?inc=genres&fmt=json` through existing admission, pacing and retry controls. It sends no release or other provider request. |
| Bounds | The shared transport has a 4 MiB response limit. A retained response has a 32 KiB limit and at most 128 genre entries. Existing selected-observation and job limits also apply. A refusal never truncates an earlier observation. |
| Saved wire | The response recording identifier must match. The application retains exact bounded response bytes and verifies the displayed summary against them. Unsupported or ambiguous saved evidence is held instead of being rewritten. |
| Concurrent changes | The source, identity, owned output, related release state, revision and exact saved job are rechecked before sends and before saving a result. A stale result is discarded. |

| Latest attempt | Display and retention |
| --- | --- |
| Incomplete | Show that the request did not finish. Keep the previous nonempty observation, if any. |
| Failed | Show the failure separately. Keep the previous nonempty observation, if any. |
| Empty | Show the exact empty response. Keep the previous nonempty observation separately. An empty array does not prove the recording has no genre. |
| Observed | Show the newest nonempty response, names and identifiers. A later nonempty result replaces the earlier one. |

A later attempt replaces the previous empty or failure status. This is not an indefinite history. Reselection, a successful nonempty recording search, identity discard, a new release inspection, source change, Skip or approval retires the unapproved observation. A link retains the old review only in its existing cancellation snapshot. The observation does not authorize the linked source. Permitted exact link cancellation restores the prior review.

## Validation and limits

Synthetic checks ran in Linux as user 10001 with no network. The checkout and dependency cache were mounted read-only. Temporary storage held test files and the build cache. The provider responses were in-process fixtures.

| Check | Result |
| --- | --- |
| `go test -p 1 -run '^(TestRecordingGenre\|TestRecordingIdentity\|TestRecordingInspection\|TestRecordingReleaseLinks)' -count=1 -timeout=180s ./internal/flow ./internal/web` | Passed before the final neutral missing-recording message and final capacity tests. |
| `go test -p 1 -run '^TestRecordingGenre' -count=1 -timeout=180s ./internal/flow ./internal/web` | Passed on the final code. |
| `go vet -p 1 ./internal/flow ./internal/web` | Passed on the final code. |
| `gofmt -l` on all changed Go files, with an empty-output assertion | Passed on the final code. |

Here, `-p 1` limits parallel package builds, `-run` selects tests, `-count=1` disables saved test results and `-timeout=180s` bounds each package test. The tests cover consent, identity, prior-result retention, empty and failed outcomes, malformed wire, capacity, stale evidence, holds, journal checks, link cancellation, approval and protected forms.

A first regression attempt used an image without `ffmpeg`; relevant existing audio-fixture tests failed because that executable was absent. The same regression selection passed in an offline image that contains `ffmpeg`.

A first static review found no concrete defect. A later synthetic handler check found that missing or unreadable jobs returned HTTP 400 and exposed database errors. The handler now uses the existing missing-job and read-failure responses. The combined checkout passed `/tmp/music-flow-recording-genres-combined-focused.log` and the changed web checks and scoped static analysis passed `/tmp/music-flow-recording-genre-read-green.log`. The reviewer did not inspect this later error-handling fix.

A named browser rendered the actual saved synthetic handler response. It showed the unchecked separate consent, attribution and licence link, retirement warning, and provider text as text. This check did not submit a live form. The handler overlay passed in `/tmp/music-flow-recording-genre-browser-handler.log`.

Live MusicBrainz responses, licence interpretation, screen reader behavior, real media, full-suite behavior and production use remain unverified. This slice is not production acceptance.
