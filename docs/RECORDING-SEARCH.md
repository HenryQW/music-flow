# MusicBrainz recording discovery

## Bounded delivery plan

1. Reuse metadata admission, MusicBrainz transport and source-bound Review checks.
2. Add one literal recording search and a compact unapproved evidence list.
3. Test offline boundaries, lifecycle, concurrent requests and protected ordinary forms.
4. Record focused check results and remaining acceptance gaps.

## Scope

| Item | Rule |
| --- | --- |
| Entry | First approval or an explicitly different recording or edition in Review, without pending work. |
| Request | Search only on request, using the current Title and Artists fields as literal text. |
| Authority | Results supply discovery evidence only, never identity, edition, original-credit or identifier verification. |
| Changes | Save core review edits, the identity note and search evidence unapproved. Change no imported tags, approval, files or queue. |
| Retention | Keep the latest attempt separate from the last nonempty list. Show empty, failed and incomplete attempts explicitly. |
| Lifecycle | Source changes, identity decisions, Skip, approval and linking clear active search evidence. Exact permitted link cancellation restores prior evidence. |

```mermaid
flowchart LR
  A[Protected ordinary Review action] --> B[Save unapproved edits and incomplete attempt]
  B --> C[Shared metadata admission]
  C --> D[Recheck source and revision after pacing and before requests or retries]
  D --> E[Bounded fresh recording search]
  E --> F[Recheck source and revision before acceptance]
  F --> G[Unapproved compact evidence or visible failure]
```

## Request and response contract

The public [MusicBrainz search documentation](https://musicbrainz.org/doc/MusicBrainz_API/Search) defines recording search and Lucene query escaping.
The [rate guidance](https://musicbrainz.org/doc/MusicBrainz_API/Rate_Limiting) requires shared pacing.
This implementation uses `/ws/2/recording/` with `query`, `fmt=json` and `limit=25`.
The documented limit range is 1 to 100.
The server constructs quoted `recording` and `artist` clauses after Lucene escaping.
It applies URL encoding, where URL means Uniform Resource Locator.
Each normalized input has 1 to 300 bytes.
Search accepts no provider address or user query syntax.

The existing client supplies one-second shared pacing, serialized dispatch, a ten-second transport timeout and one transient retry.
The 25-second operation deadline includes admission to the shared two-job metadata limit.
Requests send the existing contact agent and follow no redirects.
Search bypasses the release cache and never fetches provider-supplied links.
Source hashing remains synchronous and cannot prevent a later external write.

| Response boundary | Limit or behavior |
| --- | --- |
| Transport bytes | At most 4,194,304 bytes through the existing MusicBrainz reader. |
| Results | At most 25 unique valid recording identifiers. |
| Text | Readable-text validation, with nonblank titles and names; at most 1,024 bytes per field or combined artist display. |
| Credits | At most 64 entries per recording. Missing credited names produce no guessed artist display. |
| Duration | Optional numeric milliseconds from zero through 86,400,000. |
| Counts | Required integer count from zero through 2,147,483,647, it cannot be smaller than the list. An empty list requires zero count. Offset must be zero. |
| Compact list | At most 65,536 encoded bytes. |
| Repeated modeled fields | Refused before typed decoding. |
| Unused fields | Ignore scores, nested release data, nested artist names and provider links. |

Absent or null optional duration, disambiguation and artist credits are permitted.
Absent join phrases do not supply invented punctuation.
The displayed recording link uses only a validated recording identifier and the fixed MusicBrainz address.
Search order grants no confidence or automatic selection.
No release completeness is claimed.
A separate [recording selection and release inspection](RECORDING-INSPECTION.md) now supplies additional unapproved observations only.
It binds the exact retained list generation, not the latest search-attempt number.

## Validation and gaps

VERIFIED: The bounded plan above is complete.
Checks used local Docker context `desktop-linux`, image `music-flow-check:dev`, Go 1.27.3 and synthetic sources only.
The checkout, image filesystem and dependency cache were read-only.
External networking and image pulls were disabled.
Build storage and test fixtures stayed in a task-owned temporary directory.
Successful checks used two processor cores and a two-gibibyte memory limit.
One gibibyte is 1,073,741,824 bytes.

In these commands, `-run` selects tests, `-count=1` disables cached results, and `-timeout` sets the test deadline.
The `-race` flag enables data-race detection.
The `gofmt -l` flag lists files that need formatting.

| Check | Exact command or scope | Exit status |
| --- | --- | ---: |
| Recording-search flow and protected forms | `go test ./internal/flow ./internal/web -run '^TestRecordingSearch' -count=1 -timeout=90s` | 0 |
| Static analysis | `go vet ./internal/flow ./internal/web` | 0 |
| Formatting | `gofmt -l` on all nine touched Go files, followed by an empty-output assertion | 0 |
| Source-view preflight | Host/container byte hashes agreed for all eleven touched application and test files | 0 |
| Shared-flow regressions | Exact command below; this preceded the last search-only boundary refinements | 0 |
| Blank response-text regression before correction | `go test ./internal/flow -run '^TestRecordingSearchResponseBoundary$' -count=1 -timeout=60s` | 1, expected failure |
| Blank response-text regression after correction | Included in the final recording-search command above | 0 |

The shared-flow check was:

```sh
go test ./internal/flow ./internal/web -run '^(TestRecordingSearch.*|TestProviderDispatch.*|TestProviderTransportCancellation|TestMusicBrainzEvidenceNeedsExplicitApproval|TestCancelLinkExactReviewAndOwnership|TestDifferentIdentityReview|TestRelationshipDraftProtectedOrdinaryForm|TestReleaseReuseProtectedOrdinaryForm|TestDiscardITunesArtistProtectedForm|TestInitialProtectedOrdinaryForms)$' -count=1 -timeout=180s
```

Synthetic checks cover literal query injection and Unicode, malformed responses, repeated modeled fields, optional fields, zero duration and collection/byte limits.
They check empty/error retention, distinct retained queries, source/revision/identity changes during admission, dispatch, pacing, retry and response acceptance, and overlapping attempts.
They check cancellation before acceptance, persistence, source reset, Skip, separate approval, pending-work refusal, failed-save rollback and exact source-link cancellation.
They verify unchanged imported/approved tags, existing review evidence, synthetic files and publication queues.
Protected forms cover authentication, request forgery, mixed/malformed query strings, repeated fields, input limits, escaped evidence, retained unsaved choices and stale tabs.
Submitting the actual ordinary form also preserves the separate complete first-approval save.

VERIFIED: Initial one-gibibyte compilation exited 1 with `compile: signal: killed`.
Two-gibibyte compilation and focused checks then passed.
An earlier two-gibibyte development run exited 1 when the admission freshness test timed out.
The fixture correction moved blocked channels into the synthetic-time scope; corrected freshness checks passed.
Two immediate post-format checks failed with an end-of-file parser error and a missing bind-mounted test file.
Subsequent host/container hashes agreed, and the complete checks passed.
The underlying source-sharing cause is NOT CHECKED.

VERIFIED: The first race attempt failed because the check image has no C compiler and disables Go's C interface.
A later check built both race-enabled test binaries in the locally available pinned Go image.
It ran both binaries in the offline audio check image with synthetic fixtures.
`go test -race -c` built each package; both binaries ran with `-test.run '^TestRecordingSearch' -test.count=1 -test.timeout=180s`.
Both passed with exit status 0.

VERIFIED: The combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...` with exit status 0.
The check used the offline audio image, a read-only checkout and dependency cache, and a three-gibibyte limit.
An independent source review reported no findings.

VERIFIED: A private browser session checked a synthetic source and an in-process fake provider.
At 390 and 1,440 pixels, the search returned an unapproved result and kept markup in the provider title as text.
The result linked to the fixed MusicBrainz recording address.
The first phone check found page-wide overflow from the existing storefront selector.
After a layout correction, the page width matched the viewport at both sizes.
The session and task-owned local container were closed after the check.
This check did not cover a screen reader, scripts disabled or a physical device.
No live provider, real-media, player, deployment or production acceptance is claimed.
