# MusicBrainz recording discovery

An eligible imported MusicBrainz recording tag can supply one recording identifier for an explicit search.
The form shows the identifier before sending it and sends no title or artist.
The action binds consent to that identifier and the source hash.
The review check rejects the action if the saved identifier differs from the displayed identifier.
The initial and result saves compare the exact saved job bytes under the SQLite writer lock.
The latest attempt and any retained result each show their own imported identifier.
The tag remains untrusted; the returned list is unapproved discovery evidence.
The search does not approve identity, metadata, completed import or processing.
The form labels imported-identifier results separately from fingerprint results.
If identifier tags change during the request, submitted verification choices remain read-only.
Offline flow and web tests passed in `/tmp/music-flow-imported-integrated.log`; scoped vet passed in `/tmp/music-flow-imported-vet.log`.
A synthetic browser check showed the identifier, sent no request before the send action, returned an unapproved candidate, and refused a stale identifier. See `/tmp/music-flow-imported-recording-check.W799TQ/evidence.md`.
The action uses a send button, with no separate consent checkbox. Live provider and production acceptance remain open.

## Bounded delivery plan

1. Reuse metadata admission, MusicBrainz transport and source-bound Review checks.
2. Add one literal recording search and a compact unapproved evidence list.
3. Test offline boundaries, lifecycle, concurrent requests and protected ordinary forms.
4. Record focused check results and remaining acceptance gaps.

## Scope

| Item | Rule |
| --- | --- |
| Entry | First approval or an explicitly different recording or edition in Review, without pending work. |
| Request | Search on request using literal Title and Artists, eligible saved fingerprint identifiers, or one eligible imported recording identifier. |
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

## Partial imported identifiers

Review can request a fresh, complete MusicBrainz release layout when the imported tags contain a release identifier and a release-track or recording identifier. The form shows the identifiers and requires separate consent. Duplicate aliases, non-ASCII or ambiguous identifier aliases, invalid identifiers and incomplete layouts stop the request or result. The page lists each matching position, including repeated recordings. It compares imported position and saved duration without granting authority. It keeps no observation or selection and changes no field, identity or processing approval. The result is bound to the source hash and review revision during the request. Return to recording search to continue the separate review. Candidates cannot be selected directly from this temporary page.

Offline synthetic validation used `go test ./internal/flow ./internal/web -run '^Test(PartialIdentifier|RecordingSearch|RecordingInspection)' -count=1 -timeout=40s` and `go vet ./internal/flow ./internal/web`. Both passed in a network-isolated container. A later focused web test also passed after adding authentication and Review-link assertions. A synthetic browser check at 390 and 1440 pixels confirmed visible identifiers, unchecked consent, and two repeated recording positions from a fake provider response. A later synthetic browser check confirmed different track and duration comparisons for the two positions; see `/tmp/music-flow-identifier-browser.OJRPAn/mobile-dom.txt`. The job stayed unchanged and unapproved. A Unicode case-fold alias was accepted before its regression fix; the focused flow and web checks passed in `/tmp/music-flow-unicode-alias-green.log`. A release-track-only browser case, full-suite and live-provider checks were not run.

## Request and response contract

The public [MusicBrainz search documentation](https://musicbrainz.org/doc/MusicBrainz_API/Search) defines recording search and Lucene query escaping.
The [rate guidance](https://musicbrainz.org/doc/MusicBrainz_API/Rate_Limiting) requires shared pacing.
This implementation uses `/ws/2/recording/` with `query`, `fmt=json` and `limit=25`.
The documented limit range is 1 to 100.
The server constructs quoted `recording` and `artist` clauses after Lucene escaping.
It applies URL encoding, where URL means Uniform Resource Locator.
Each normalized input has 1 to 300 bytes.
Search accepts no provider address or user query syntax.
A separate explicit action searches 1 to 25 validated recording identifiers from saved fingerprint evidence for the scanned source version.
It sends quoted `rid` clauses joined by `OR`, then rejects any returned identifier outside that set.
The server rechecks source bytes before the request and before accepting results.
The fingerprint suggests candidates; it does not establish recording identity.
A first public provider probe returned HTTP 503. A later direct request with two public recording identifiers returned HTTP 200 and exactly those two identifiers. A subsequent application test used saved fingerprint search to request those same public identifiers; both returned and the job stayed unapproved in Review. This tests one request from the local Linux container, not the deployed network or provider coverage. The temporary probe and log are `/tmp/music-flow-live-fingerprint-probe_test.go` and `/tmp/music-flow-live-fingerprint-probe.log`.

```text
rid:"b1a9c0e9-d987-4042-ae91-78d6a3267d69" OR rid:"421760e5-dfb9-47cb-84b4-149490828560"
```

The identifiers came from public MusicBrainz pages for [Bohemian Rhapsody](https://musicbrainz.org/release/552a92e0-7f80-43b1-936c-185d09acc4bb) and [I'm in Love With My Car](https://musicbrainz.org/work/f48c69a0-cf14-3546-8829-f3bc31b0ac39).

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

VERIFIED: The fingerprint-discovery candidate passed all 674 inventoried top-level tests and `go vet -p=1 ./...` in offline, non-root Linux containers with a read-only checkout. Two nested archive-policy cases skipped because that policy does not inspect staged tags. Package concurrency was limited to one.

VERIFIED: A synthetic browser check used a generated source and local fake providers for the fingerprint search.
The action appeared after fingerprint evidence was saved, disappeared when its source hash was stale, and returned after the evidence was restored.
An explicit click sent two saved recording identifiers to the fake MusicBrainz provider and displayed an unapproved candidate.
The saved job retained no approval, selected result, accepted recording identity or pending processing.
The source and output inventories matched around a second search; service startup had initialized the synthetic output root.
This browser check used fake providers. A separate application test requested two public recording identifiers from MusicBrainz and kept the job unapproved in Review.

VERIFIED: A private browser session checked a synthetic source and an in-process fake provider.
At 390 and 1,440 pixels, the search returned an unapproved result and kept markup in the provider title as text.
The result linked to the fixed MusicBrainz recording address.
The first phone check found page-wide overflow from the existing storefront selector.
After a layout correction, the page width matched the viewport at both sizes.
The session and task-owned local container were closed after the check.
This check did not cover a screen reader, scripts disabled or a physical device.
No live provider, real-media, player, deployment or production acceptance is claimed.
