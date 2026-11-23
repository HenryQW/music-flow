# iTunes collection discovery

Authenticated unapproved Review can request candidates with a numeric collection identifier or a supported Apple Music album link.
The supplied link is parsed locally and never fetched. It does not establish a trusted association with an imported edition.
The existing explicit storefront, consent, source binding and separate approval checks still apply.
The public link example below does not establish provider rights, identity or full first-release acceptance.

## Album-link intake

| Input or operation | Contract |
| --- | --- |
| Album link | `https://music.apple.com/<store>/album/<title>/<collection>` or `https://music.apple.com/<store>/album/<collection>`, with optional `?i=<song>` and `uo=4` in the observed order; at most 2048 bytes. The selected storefront must match. |
| Title | Unescaped letters, numbers, marks and hyphens, or percent-encoded non-ASCII letters, numbers and marks. Other characters and encoded ASCII are rejected. |
| Song parameter | A positive canonical identifier is accepted for link parsing only. It selects and verifies no song. |
| Scope | Only the collection number reaches the existing native lookup. Links confer no identity, edition, membership, metadata or processing authority. |
| Validation | All 90 synthetic web tests passed in 16 existing batches plus the two new share-link tests. `go vet ./...` passed. Handler cases cover Western and Chinese/Japanese titles, rejected addresses, consent and stale review bindings. Independent review led to rejecting Unicode separators and fullwidth slashes. In a live synthetic browser check, storefront and consent were required. A submission without consent returned 400 without changing the job or contacting the provider. After consent, the local fake provider received one numeric lookup; the job stayed in review without approval or a selected candidate. |

Apple publishes an [example album path with a song parameter](https://developer.apple.com/documentation/applemusicapi/get-v1-me-recent-played-tracks.md).
Apple also serves [Traditional Chinese](https://music.apple.com/tw/album/%E5%A4%AA%E9%99%BD%E4%B9%8B%E5%AD%90/1887246588) and [Japanese](https://music.apple.com/jp/album/%E6%96%B0%E3%81%97%E3%81%8D%E6%97%A5%E6%9C%AC%E8%AA%9E%E3%83%AD%E3%83%83%E3%82%AF%E3%81%AE%E9%81%93%E3%81%A8%E5%85%89/1537380516) examples.
These examples do not define every valid link shape.
A [MusicBrainz release response](https://musicbrainz.org/ws/2/release/5e288ebe-259c-42fe-9717-8e4eeab07419?inc=url-rels&fmt=json) returned an Apple Music link without a title segment. Separate public iTunes lookups for that number returned one collection and one track in the [GB storefront](https://itunes.apple.com/lookup?country=gb&entity=song&id=1636365498&limit=200) and the [US storefront](https://itunes.apple.com/lookup?country=us&entity=song&id=1636365498&limit=200). Both returned track identifier `1636365500`; this single observation does not establish cross-store coverage or identity. The collection links used `?uo=4`; the song links used `?i=<song>&uo=4`. The parser ignores the observed `uo=4` value and never fetches the link. MusicBrainz called the release `I'm Fantastic`; iTunes called it `I'm Fantastic - Single`. These observations do not prove edition identity. The separate [release URL observation](RECORDING-INSPECTION.md#release-url-observation) can show supported links for an inspected MusicBrainz release; it does not send them to iTunes. Focused synthetic handler tests passed `/tmp/music-flow-album-link-native-query.log`.
The checks used the offline Linux container, non-root execution and read-only source and dependency mounts.
The 16 existing web batches and new tests used `go test -vet=off -count=1 -timeout=15m -v ./internal/web -run <batch>`.
Static analysis used `go vet ./...`.

## Earlier numeric boundary

The following records the earlier numeric-only implementation. The album-link input above extends its form.
VERIFIED: The D167 size-bound correction passed focused flow/web tests, scoped static analysis, formatting and focused flow race checks.
D167 identifies the independent review finding for oversized numeric-backed text-search start and result saves.
NOT CHECKED: Independent D167 re-review, full-suite and browser validation for this candidate.
Earlier validation below predates D167 unless its section explicitly identifies the D167 correction.

## Delivered boundary

| Input or operation | Contract |
| --- | --- |
| Eligibility | Existing `CanLookup`: Review, no pending work, first approval or an explicitly different recording or edition. |
| Storefront | One exact existing `Stores` code: `CN`, `HK`, `TW`, `JP`, `US` or `GB`. No inferred storefront or multi-store plan. |
| Collection identifier | Positive canonical decimal from `1` through `9223372036854775807`, inclusive. No signs, spaces, leading zeros, fractions, exponents or addresses. |
| Provider operation | Existing fixed native `Album` lookup only: `GET /lookup?country=<store>&entity=song&id=<number>&limit=200`. |
| Candidate order | Returned order, not title-search rank. The page labels text as not compared. |
| Candidate origin | Retained lists show numeric collection and exact storefront, or their earlier title-search origin. Selections retain their numeric origin independently. |
| Selection | Separate `Use this` revalidates through native `Album`. Changed numeric evidence keeps that action visible, even with unchanged identifiers. |
| Field authority | Existing independent title and artist notes, consents, eligibility, priority and manual precedence stay required. |
| Other authority | No identity, edition, identifier, membership, completed-import, classification, processing or future-import permission. |
| State and files | No approved metadata, output, ownership, profile or queue changes. Existing unapproved core edits and separate decisions stay unchanged. |

Counts describe the observed storefront listing only.
Equal observed and reported counts never prove a complete edition or physical inventory.
A nonempty supported listing can supply candidates when its observed count differs; the page explicitly labels it incomplete.
Imported edition fields remain imported or manually corrected.

```mermaid
flowchart TD
    A[Authenticated separate numeric form] --> B[Exact singleton fields and separate lookup consent]
    B --> C[Revision, full saved-review binding and actual source bytes]
    C --> D[Durable incomplete attempt; keep earlier evidence]
    D --> E[Existing shared slot, pacing and native Album lookup]
    E --> F[Repeat source and binding checks before every dispatch and retry]
    F --> G[Validate bounded response and exact collection identity]
    G --> H[Recheck source and complete saved review before atomic save]
    H --> I[Candidates only; keep earlier selection and independent decisions]
    E --> J[Failure keeps earlier candidates and selection]
    G --> J
    I --> K[Separate native candidate selection]
    K --> L[Separate field reviews and ordinary final approval]
```

## Forms and presentation

Open **Discover candidates by explicit numeric collection identifier** from Review.
The separate page is `/review/collection`; it does not submit the main Review form.
Save unsaved main-form edits separately before leaving Review.
This separation keeps existing query storage, whole-review allowlists and main-form size ceilings unchanged.

| Form | Exact fields and limits |
| --- | --- |
| Page request | One canonical `id` query field only. Opening the page makes no provider request and reads no source bytes. |
| Submission | Body-only `csrf`, `id`, `revision`, `binding`, `store`, `collection`, `action`, `consent`, each exactly once. |
| Action | Exactly `find` or `retry`. `retry` bypasses cache. |
| Consent | Exactly `yes`, through its own initially unchecked control. It authorizes only this lookup. |
| Body size | At most 4,096 encoded bytes. Existing main-form and initial-library ceilings do not change. |
| Refusal | Unknown, repeated, missing, padded, overflowing, malformed or mixed query/body fields fail before provider dispatch. |
| Rejected values | Parsed values remain escaped and read-only. No rejected consent becomes an editable checked control. |
| Transport-level parsing refusal | Oversized bodies and invalid form encoding receive the existing plain-text refusal, without reflecting unparsed bytes. |
| Session protection | Existing authentication, same-origin checks and cross-site request-forgery protection apply. `csrf` names that request token. |

The separate page and Review show the latest numeric attempt beside retained evidence.
Processing approval retains that complete attempt separately in `TitleResolution.Collection`, protected by `CollectionIntegrity`.
This provenance includes source/version, status, cause, storefront, numeric identifier, attempt number, time, cache choice and observed/reported counts.
Both approval paths and restart retain it, including a failed first request and a failed retry after earlier success.
Later ordinary searches cannot replace this separate numeric outcome.
Title and artist attempt summaries use the latest applicable request time, independently from eligibility of older reviewed candidates.
A changed attempt summary can require explicit title/artist resolution again; it does not replace either independent field decision.
The main approval form gets no collection-input fields.
Candidate selection, title consent, artist consent and final processing consent remain independent.
Frozen initial-member details include the saved discovery and latest numeric attempt separately from outgoing values.
History records generic attempt events, not submitted collection text, evidence notes or provider text.

## Transport, cache and validation

The existing client retains its shared rate limit, ten-second transport timeout, redirect refusal and one transient retry.
The existing 25-second operation deadline includes the shared two-operation metadata slot.
Requests retain the existing four-mebibyte response limit and 200-song Album limit.
Source hashing is synchronous; it cannot exclude another writer after the final check.
Stop other source writers during review.

Numeric discovery and its separate candidate revalidation opt into a strict collection-response boundary.
It uses existing bounded-array, repeated-field and Unicode validators before typed decoding.
It refuses repeated modeled fields, case aliases, duplicate track identifiers, duplicate collection wrappers, foreign collection identities and unsupported entries.
It refuses invalid numeric types, explicit numeric nulls, negative positions/counts/durations, invalid required text, excess entries and inconsistent supplied counts.
Numeric presence is checked before typed integer decoding, including supported case aliases.

| Numeric location | Null rule | Existing omission and zero behavior |
| --- | --- | --- |
| Envelope `resultCount` | Explicit null is refused. | Omission is supported. Zero requires an empty observed results array. |
| Wrapper `trackId` | Explicit null is refused. | Omission and zero remain supported. |
| Song `trackId`; wrapper/song `collectionId` | Explicit null is refused. | Required positive identities remain required; omission and zero are refused. |
| Wrapper/song `discNumber`, `discCount`, `trackNumber`, `trackCount`, `trackTimeMillis` | Explicit null is refused. | Omission and numeric zero remain supported as before. |

Omission or zero supplies no position, duration or edition-completeness authority.
Separate selection and field-eligibility checks remain unchanged.
Missing or invalid title text remains unavailable under the existing candidate rules; it grants no title eligibility.
No response text becomes an arbitrary request address.

The null-aware guarded path uses `numeric-collection-v2:`, the presence-validated namespace in the existing durable `itunes_cache` table.
Earlier native and `numeric-collection:` entries cannot prove whether a number was omitted or explicitly null, so this path does not reuse them.
Legacy nonnumeric Album and search retain their existing decoding and cache keys.
Successful guarded responses use the existing one-hour cache, pruning and restart behavior.
Provider failures and malformed responses do not become reusable successes.
A refused Album is forgotten through the existing cache invalidation path.

## Retention and acceptance

| Event | Result |
| --- | --- |
| Start | Save an incomplete latest attempt with exact storefront, numeric identifier, time, request number and cache choice before waiting. |
| Supported nonempty response | Replace the candidate list with explicitly labelled numeric observations. Do not change the selected candidate or separate field decisions. |
| Supported empty collection | Retain earlier successful candidates and selection. Save the empty latest attempt separately. |
| Valid response with no collection | Save a separate not-listed attempt and retain earlier evidence. Cache the response; selection still requires a returned collection. A [public lookup for 9223372036854775807](https://itunes.apple.com/lookup?country=gb&entity=song&id=9223372036854775807&limit=200) returned `resultCount: 0` and an empty results array. |
| Refusal, malformed response or provider failure | Retain earlier successful evidence and save a bounded failed attempt when the source and saved review remain current. |
| Local cancellation | Accept no candidates. Save failure when the same review/source remains current; otherwise leave the durable incomplete warning. |
| Changed source, revision or saved evidence | Refuse dispatch or acceptance. Never overwrite the changed review with a late success or failure. |
| Interrupted process or failed result transaction | Keep the durable incomplete attempt and earlier evidence across restart. Do not claim that a new failure was saved. |
| Oversized projected record | Keep earlier evidence and record capacity failure when its bounded audit fits. Never truncate evidence or raise existing limits. |
| Failed start transaction | Roll back job and History together; dispatch nothing. |
| Later title search | Keep its existing query behavior and own origin. Retain the latest numeric attempt separately. |
| Scanned source change or existing review reset | Follow existing Lookup/Selection lifecycle. Numeric state lives inside those records, including exact link-cancellation snapshots. |

The full saved-review integrity binding supplements revision and source-version checks.
Admission, shared-slot waits, provider pacing, every retry and final acceptance recheck the applicable source and binding.
Persisted candidate-list, selected-evidence and attempt digests detect changed numeric evidence after restart.
Attempt integrity remains outside its record, so deleting the attempt cannot silently turn it into an unqueried request.
Approval freezes private attempt and resolution copies before clearing Lookup; frozen initial snapshots remain unchanged.
Digests establish integrity only, never catalogue trust or identity.
Separate title and artist review also validate this evidence.
Both individual approval and reviewed initial-library preparation/application retain their existing source and exact-snapshot checks.
They refuse changed numeric evidence, including an invalid nonwinning choice, without consuming the initial selection.
A corrupted saved record is refused, not silently repaired or promoted.

The existing 524,288-byte projected-job ceiling covers the attempt, candidates, selected evidence and numeric-backed title/artist decision copies.
iTunes title/artist review, MusicBrainz title review and explicit title resolution check the projected record before saving numeric-backed changes.
Numeric artist review applies this check after constructing the complete result, in first-approval and explicitly different-identity Review.
It also counts the final message and retained earlier approval.
The conditional recording-title path retains its existing projected-size check.
The check applies even when the numeric title does not win.
A refusal preserves the exact earlier job and History without truncating provider links or changing source/output bytes.
Legacy ordinary title and artist paths retain their existing behavior.
This is not a general admission change for nonnumeric reviews.
Existing observation, authority and initial-library ceilings remain unchanged.
Every job/History write uses the existing transaction boundary.
Earlier approved metadata and output remain unchanged during an explicitly different-identity Review.

## Numeric candidate revalidation

Rows compare exact saved song evidence whenever the selection or current list has numeric origin, not identifiers alone.
Comparison includes title, artist, raw song album, duration, positions, totals, links, release date, identifiers and storefront.
Rank-only text-match hints do not affect this comparison.
The saved native selection also retains the song's raw collection name before Album confirmation applies the collection wrapper title.
Only numeric lists compare collection wrapper title, album artist and observed/reported listing counts.
Ordinary text results supply no wrapper authority, including after a numeric selection.
Native confirmation retains the raw song album for ordinary selections too, so a later numeric list can compare actual evidence.
Changed evidence exposes **Use this**, while unchanged numeric evidence remains **Chosen**, including after an identical retry.
Candidate action names include storefront, collection and track identifiers to distinguish visually identical results.

Discovery never changes the earlier selection or either field decision.
Only successful separate native revalidation replaces selection and clears its dependent title/artist decisions.
Refused and stale revalidation preserve the earlier evidence.
Older numeric selections without the raw-album comparison evidence require explicit revalidation instead of an inferred Chosen label.
Older unsealed numeric attempts are refused, not silently promoted or migrated.
Missing historical attempts in approvals created before this correction cannot be reconstructed.
No stored digest establishes provider trust, real-world identity or content-use rights.

## Offline evidence

VERIFIED: Final focused synthetic checks passed in local `music-flow-check:dev`, using Go 1.27.3.
The checkout and dependency-cache mounts were read-only.
Container networking and image pulls were disabled.
Only fake local provider servers and synthetic temporary source/output files were used.

| Check | Exact command or evidence | Result |
| --- | --- | --- |
| Focused regressions | Exact invocation below. | Exit 0; both packages passed. |
| Scoped static analysis | `go vet ./internal/flow ./internal/web` | Exit 0. |
| Scoped formatting | Exact invocation below. | Exit 0; no unformatted paths. |
| Combined final log | `/tmp/collection-focused-accepted.log` | Exit 0 for the fail-fast combined command. |

The test option `-count=1` disables test-result reuse; `-timeout=240s` bounds each package; `-run` selects test names.
The regular expression uses `|` for alternatives.
The formatting option `-l` lists unformatted files; `test -z` requires empty output.

The container used `--context desktop-linux`, which selects the local daemon, and `--rm`, which removes its temporary instance.
The options `--network none` and `--pull never` disable networking and image downloads.
The option `--read-only` protects the image filesystem; `--mount` supplies the read-only checkout and dependency cache.
The option `--tmpfs` supplies temporary executable storage; `--workdir` selects the source directory; `--env` sets environment values.
The shell options `-e` and `-c` stop on failure and execute the command string.
The environment disables dependency downloads and toolchain switching, and places build output in temporary memory.

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -count=1 -timeout=240s -run "^Test(CollectionDiscovery|Lookup|ITunes|TitlePriority|ArtistPriority|Initial|ReviewForm|UnauthorizedMutations|RecordingIdentity|Link)" ./internal/flow ./internal/web
    go vet ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/collection_discovery.go internal/flow/collection_discovery_test.go internal/flow/initial.go internal/flow/itunes.go internal/flow/lookup.go internal/flow/store.go internal/flow/title_priority.go internal/web/collection_discovery.go internal/web/collection_discovery_test.go internal/web/server.go)"
  '
```

Changed Go paths:

```text
internal/flow/collection_discovery.go
internal/flow/collection_discovery_test.go
internal/flow/initial.go
internal/flow/itunes.go
internal/flow/lookup.go
internal/flow/store.go
internal/flow/title_priority.go
internal/web/collection_discovery.go
internal/web/collection_discovery_test.go
internal/web/server.go
```

Regressions cover exact native parameters, numeric extremes, invalid zero-call inputs, guarded cache reuse and legacy-cache isolation.
They cover provider refusals/retries, empty/incomplete listings, duplicate identities, repeated fields, Unicode, numeric types and capacity refusal.
They cover source, revision, cancellation and unversioned evidence changes at admission, slot, dispatch, pacing, retry and response boundaries.
They cover restart, late results after both approval paths, transaction rollback, unchanged synthetic bytes and historical approved output.
They cover authentication, origin, request tokens, body parsing, exact allowlists, escaping, separate consents and independent manual/title/artist decisions.

An initial test launch failed because temporary executable storage lacked execution permission.
A later compile attempt failed; the formatted candidate then compiled and passed.
An expanded assertion incorrectly expected a nonwinning title in the winning-title slot.
The corrected regression checks the existing retained title-resolution outcome instead.
Earlier development logs remain under `/tmp/collection-*.log`; temporary logs can expire.

At this checkpoint, full-suite, race and browser validation had not run. See the later combined validation below.
Raw Apple links, trusted collection association, complete provider coverage and provider content-use rights remain open.

## Reviewed corrections and red/green evidence

VERIFIED: The three reviewed defects now have failing regressions followed by passing corrections.
The tests use the requested public action boundaries and fake provider responses.
They preserve independent title/artist decisions, exact frozen approvals and synthetic source/output bytes.

| Defect | Red evidence | Green evidence |
| --- | --- | --- |
| Numeric-backed title copies exceeded the projected-job ceiling. | `/tmp/collection-fix1-red.log`, exit 1. Both actions saved oversized records, including nonwinning numeric choices. | `/tmp/collection-fix1-green.log`, exit 0. The 140,000-byte provider link refuses title copies; the nearby 120,000-byte case succeeds intact. |
| Approval lost the complete latest numeric attempt. | `/tmp/collection-fix2-red.log`, exit 1. Both approval paths lost outcomes; changed attempt fields also escaped validation. | `/tmp/collection-fix2-green.log`, exit 0. Complete outcomes survive ordinary search, both approvals and restart. |
| Removing the whole attempt could erase evidence that a request occurred. | `/tmp/collection-fix2-removal-red.log`, exit 1. Removal allowed another provider dispatch. | `/tmp/collection-fix2-removal-green.log`, exit 0. External integrity protects presence as well as content. |
| Equal identifiers hid revalidation for changed numeric evidence. | `/tmp/collection-fix3-red.log`, exit 1. Changed rows remained Chosen; distinct candidates lacked distinct accessible identities. | `/tmp/collection-fix3-green.log`, exit 0. Native revalidation stays separate and refusal preserves earlier evidence. |

Exact development commands inside the same offline container boundary were:

```sh
go test -count=1 -timeout=120s -run "^TestCollectionTitleProjectedBound$" ./internal/flow
go test -count=1 -timeout=120s -run "^TestCollectionAttempt" ./internal/flow
go test -count=1 -timeout=120s -run "^TestCollectionAttemptCorruptionRefusesCallsAndApprovals/removed$" ./internal/flow
go test -count=1 -timeout=120s -run "^TestCollectionCandidateRevalidation$" ./internal/web
```

The removal green check ran the complete attempt selector, including the removal case.
The final combined candidate also passed interruption retention, frozen corruption, approved-record removal and legacy ordinary-title behavior regressions.
Candidate regressions compare actual fresh native fields, not merely changed timestamps.
They cover unchanged retries, raw album differences, collection-wrapper changes, exact artist text, links, duration, positions and identifiers.
Stale and refused selection retain earlier field consent; only successful native selection clears it.

VERIFIED: The final combined command below exited 0.
Its exact log is `/tmp/collection-fixes-accepted.log`.
Both package tests, scoped static analysis and the empty-formatting assertion passed.
The source and dependency-cache mounts were read-only; external networking and image pulls stayed disabled.

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -count=1 -timeout=240s -run "^Test(Collection|Lookup|ITunes|Title|Artist|Initial|ReviewForm|UnauthorizedMutations|RecordingIdentity|RecordingTitle|Link|DifferentIdentity)" ./internal/flow ./internal/web
    go vet ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/collection_discovery.go internal/flow/collection_review_regression_test.go internal/flow/title_priority.go internal/flow/title.go internal/flow/artist_priority.go internal/flow/store.go internal/flow/lookup.go internal/web/collection_reselect_regression_test.go)"
  '
```

At this checkpoint, the independent recheck, full-suite, race and browser validation had not run. See the later combined validation below.
Real media, live providers, player behavior, provider rights and production acceptance remain open.
No source link grammar, trusted association, new authority or automatic migration was added.

## Different-identity artist capacity correction

VERIFIED: Reviewer D146's artist-capacity finding now has a real-flow failing regression and a bounded correction.
A prior real approval is cancelled before source replacement, scanning and explicit different-identity review.
The test then performs numeric discovery, native candidate selection and separate artist review with an exact 180,000-byte supported Apple track link.
No worker runs and no publication stage is prepared by these new regression flows.
Only synthetic temporary source/output and fake local provider responses are used.

The red check saved a 546,467-byte job and demonstrated refusal of initial-library admission for another track.
The correction uses the existing projected-record validator before saving the numeric artist decision, outside the first-approval-only branch.
The shared guard is now named `checkNumericReviewSize`; its title and approval callers keep their existing checks.
It also recognizes a retained numeric artist choice.
Independent consent, eligibility, source checks, raw evidence and the 524,288-byte ceiling do not change.

| Regression | Required result |
| --- | --- |
| Different identity, 180,000-byte link | Refuse the artist action without changing exact saved job bytes, prior approval, History, queue or field decisions. |
| Different identity, 165,000-byte link | Save the complete below-bound decision without truncation. Keep manual artist precedence and the earlier approval. |
| First approval, 180,000-byte link | Keep the existing capacity refusal. |
| First approval, 120,000-byte link | Keep the existing below-bound success and source-order review. |
| Unrelated first-approval track | Complete review preparation remains available after the bounded action or refusal. |
| Synthetic files | Source and unrelated output bytes remain unchanged. |
| Ordinary nonnumeric different-identity review | Keep its previous artist-review behavior; add no general legacy limit. |

### Copy and provenance audit

VERIFIED: The bounded audit traced current numeric selection, independent field copies, resolution and processing construction.

| Path | Existing or corrected protection |
| --- | --- |
| Numeric discovery and candidate selection | Existing start/result projected-size checks apply independently of prior approval. |
| iTunes and MusicBrainz title review; explicit title resolution | Existing numeric projected-size guard remains before save, including nonwinning choices. |
| Numeric artist review | Corrected post-construction guard applies before save in either approval state. |
| Recording-track artist review and artist resolution | These actions already require first approval and check projected size; changed-identity Review cannot enter them. |
| Ordinary approval construction | Existing final numeric guard checks the complete proposed approval after provenance copies and Lookup retirement. |
| Reviewed initial-library construction | Existing shared construction and aggregate/per-record admission remain; different-identity replacements do not become eligible for initial selection. |

A separate real-flow audit regression imports five valid optional values of 54,000 bytes each in the new synthetic source.
Discovery, selection and artist review fit, but approval would copy the optional metadata into an oversized result.
The existing final approval guard refuses that result and preserves the prior job, History and files.
Five 40,000-byte values instead produce a valid queued approval with complete artist evidence and numeric attempt provenance.
No additional approval-construction bypass was observed in these supported changed-identity copy paths.
No speculative checks were added to unrelated operations.

### Red, green and final commands

The exact focused red and green command inside the documented offline container boundary was:

```sh
go test -count=1 -timeout=120s -run "^TestCollectionArtistProjectedBoundBothIdentityStates$" ./internal/flow
```

| Check | Exact log | Result |
| --- | --- | --- |
| Before correction | `/tmp/collection-d146-red.log` | Exit 1; changed-identity artist review saved 546,467 bytes and blocked initial admission. |
| After correction | `/tmp/collection-d146-green.log` | Exit 0; all four artist-review cases passed. |
| Formatting preparation | `/tmp/collection-d146-format.log` | Exit 0. |
| First combined launch | `/tmp/collection-d146-final.log` | Exit 1; compiler reported an incomplete test file. |
| Read-only source probe | `/tmp/collection-d146-source-probe.log` | Exit 0; the complete 247-line formatted file was visible. |
| Final combined candidate | `/tmp/collection-d146-accepted.log` | Exit 0; focused flow/web tests, scoped static analysis and formatting assertion passed. |

The final command was:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -count=1 -timeout=240s -run "^Test(Collection|DiscardITunesArtist|ITunesArtist|TitlePriority|ArtistPriority|Initial|ReviewForm|UnauthorizedMutations|RecordingIdentity|RecordingTitle|DifferentIdentity|Link)" ./internal/flow ./internal/web
    go vet ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/artist.go internal/flow/collection_discovery.go internal/flow/collection_artist_boundary_test.go internal/flow/title.go internal/flow/title_priority.go internal/flow/store.go)"
  '
```

VERIFIED: Checkout and dependency-cache mounts remained read-only; external networking and image pulls were disabled.
At this checkpoint, independent re-review, full-suite, race and browser validation had not run. See the later combined validation below.


## Focused mobile source-version wrapping correction

VERIFIED: A fresh synthetic reproduction located the earlier mobile overflow in the saved artist source-version hash, not the artist-outcome table.
The hash escaped `#itunes-artist-review`; its existing table scroller and grid ancestors already had bounded widths.
The template now uses Bootstrap's existing `text-break` utility on that hash. It preserves the exact text and desktop styling.
No state, authentication, decision, output-path or naming code changed.

| Viewport | Pre-fix document width | Corrected document width | Table client/content width |
| --- | --- | --- | --- |
| 390 pixels | 560 pixels | 375 pixels | 341 / 564 pixels |
| 1440 pixels | 1425 pixels | 1425 pixels | 1070 / 1070 pixels |

Native visible scrollbars consume 15 pixels of viewport width in this probe.
VERIFIED: Native pointer scrolling and keyboard arrows reached the mobile table's complete Failure column at horizontal offset 223 pixels.
The existing named region, sequential keyboard focus, visible focus ring and native horizontal scrollbar remain intact.
Desktop table and column geometry stayed exact. Prior selection, independent title/artist evidence and unchecked consents stayed intact.
The private bridge preserved source/output hashes, jobs, queue and History during browser reads; no worker or publication ran.

Evidence: `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-overflow-eeaab73-green-checked-qfmoajq4/REPORT.md`.
That report records fresh candidate hashes, red/green commands, measurements, screenshots, failed harness attempts and teardown.
At this checkpoint, the complete collection browser acceptance had not run. See the later combined validation below.

## Earlier candidate validation after the mobile correction

This section records the earlier candidate only, before the D153 strict-null code change.
It does not establish full-suite, race or browser acceptance for the current candidate.
The original independent flow reviewer rechecked the four corrected findings and reported no remaining findings.
A second reviewer rechecked attempt evidence and the form boundary and reported no remaining findings.
That earlier candidate passed `go test -p=1 -count=1 -timeout=600s ./...` and `go vet -p=1 ./...`.
Both ran in offline containers with read-only checkout and dependency-cache mounts.
The full test log is `/tmp/music-flow-collection-browser-final-full.lixQgx`.
The static-analysis log is `/tmp/music-flow-collection-browser-final-vet.FKNAvb`.

Race-enabled `TestCollection` checks passed for both flow and web packages before the presentation-only correction.
They used separately compiled race binaries, offline containers and synthetic fixtures.
The log is `/tmp/music-flow-collection-artist-race.OnWP8y/check.log`.
The `-race` option enables Go's data race detector; `-p=1` limits concurrent package builds.

For that earlier candidate, synthetic browser acceptance passed at 390 and 1440 pixels after the mobile correction.
It covered protected input, fake-provider outcomes, changed-candidate revalidation and separate approval controls.
The application handlers ran through a private test bridge; the freshly built command binary was not served directly.
Only two explicitly approved fixtures entered the queue. No worker or publication ran.
All synthetic source and output hashes stayed unchanged. No live provider was contacted.
The evidence and previous failed attempts are at `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-collection-feea7bf5-bpjiwl_n/REPORT.md`.
Temporary evidence can expire; this section records its scope and result.

NOT CHECKED: Full-suite race checks, assistive technology, live providers, real media, players, the exact release image and production acceptance.

## D153 strict numeric-presence correction

VERIFIED: Strict numeric collection responses now reject explicit null for every modeled numeric field before its typed integer decoding.
Omitted fields and legitimate numeric zero retain their existing behavior.
The correction does not change legacy nonnumeric Album/search decoding, response limits, pacing, timeout, retry or independent field consent.

The cache trace also verified an information-loss boundary.
Earlier typed numeric-cache results cannot distinguish an omitted count from an explicit null already decoded as zero.
The null-aware namespace therefore excludes those earlier entries instead of inferring valid wire evidence from them.
The normal cache lifetime, capacity, durable table and native request parameters remain unchanged.
No saved review or approved metadata is automatically rewritten.

| Regression | Verified result |
| --- | --- |
| Collection `trackCount:null` and envelope `resultCount:null` through actual `DiscoverCollection` | Reject; keep earlier candidates, selected native evidence, independent title/artist decisions and resolutions unchanged. |
| Latest attempt | Save exact failed status, bounded cause, storefront, numeric identifier, source/version, attempt number, time and cache choice. Never report empty, incomplete or success. |
| Strict cache and retries | Cache no malformed success and make no transient retry. A same-identifier request without cache bypass makes a new fake call and succeeds. |
| All modeled numeric fields | Refuse explicit null in wrapper/song contexts, including supported case aliases. Keep each field's existing omission/zero rules. |
| Existing refusal rules | Keep duplicate/alias, invalid integer-form, negative-value and response-count rejection. |
| Earlier normalized numeric cache | Make a fresh validated request instead of trusting the earlier namespace's lost presence information. |
| Failed failure-audit transaction | Keep the exact durable incomplete-start job and History; keep earlier selection/decisions and cache no null-derived success. |
| Files and processing | Preserve opaque synthetic source/output bytes, ownership and unapproved queue state. |
| Legacy nonnumeric calls | Continue their previous optional-null behavior with unchanged ordinary cache keys. |

The new fixtures are opaque text bytes, not audio.
No media tool, worker, publication stage, live provider or external network is used by the targeted checks.

| Check | Exact log | Result |
| --- | --- | --- |
| Red before correction | `/tmp/collection-d153-red.log` | Exit 1; explicit null replaced successful evidence, became a cached success and prevented a new call. Presence and rollback cases also failed. |
| Green after correction | `/tmp/collection-d153-green.log` | Exit 0 for all new null-boundary regressions. |
| Formatting preparation | `/tmp/collection-d153-format.log` | Exit 0. |
| D153 targeted flow/web, static analysis and formatting | `/tmp/collection-d153-final.log` | Exit 0 for that parser and cache candidate, before the transition correction. |

Exact red and green command inside the same offline boundary:

```sh
go test -count=1 -timeout=120s -run "^TestCollectionNull" ./internal/flow
```

Exact final command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -count=1 -timeout=180s -run "^Test(CollectionNull|CollectionCandidate|CollectionAttemptApprovedDisplay|CollectionDiscoveryProtectedSeparateForm)" ./internal/flow ./internal/web
    go vet ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/collection_discovery.go internal/flow/itunes.go internal/flow/collection_null_boundary_test.go)"
  '
```

VERIFIED: Checkout and dependency-cache mounts were read-only; networking and image pulls stayed disabled.
The original reviewer independently rechecked the null boundary and reported no remaining findings.

## Earlier candidate validation before the transition correction

These checks predate the numeric-to-text transition correction and do not establish acceptance of the current candidate.

| Check | Result and scope |
| --- | --- |
| Full offline suite | `go test -p=1 -count=1 -timeout=600s ./...` exited 0. Log: `/tmp/music-flow-collection-null-full.Pl0XI9`. |
| Static analysis | `go vet -p=1 ./...` exited 0. Log: `/tmp/music-flow-collection-null-vet.qRR2Zf`. |
| Focused race checks | Race-enabled `TestCollection` binaries passed in flow and web packages. Log: `/tmp/music-flow-collection-null-race.FoIAH0/check.log`. |
| Targeted browser check | Two synthetic fixtures passed at 390 and 1440 pixels through a private test bridge and fake provider. |

The browser check exercised both null fields, preserved earlier decisions, and retried without a cache bypass.
Each retry made one fresh fake request. Only two explicitly approved fixtures entered the queue.
No worker or publication ran. Synthetic source and output hashes stayed unchanged.
The report records four corrected harness assumptions, screenshots, commands and cleanup.
It is at `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-collection-cb239574-j7mpaf6g/REPORT.md`.
The broader browser matrix above applies to the earlier candidate, not this parser/cache change.
Temporary evidence can expire; this section records its scope and result.

NOT CHECKED: Full-suite race checks, broader current-candidate browser acceptance, assistive technology, live providers, real media, players, provider rights, raw-link trust and production acceptance.

## Earlier numeric-to-text transition integrity correction

The validation in this section predates D163 and does not establish acceptance of the current chosen-row correction.

VERIFIED: Ordinary `Store.Lookup` previously skipped numeric validation at admission and used only revision/source checks for result acceptance.
A changed sealed candidate list could therefore dispatch a text search and lose its corrupted evidence to a later result.
A missing selected record also lacked an independent presence check before any separate title or artist decision existed.

The correction uses the existing numeric seals, complete-job token, revision checks and actual-source checks.
It adds no provider, trusted association, processing authority or automatic repair.
Legacy nonnumeric searches keep their previous terms, hints, pacing, retry, cache and approval behavior.

| Boundary | Current contract |
| --- | --- |
| Admission before draft save | Validate numeric candidates, attempts, selections and copied title/artist evidence before committing submitted search edits or dispatching. |
| Required attempt | Numeric candidates and a current numeric selection require their retained attempt record. Removing the record and its seal cannot make them ordinary evidence. |
| Selected record presence | `Lookup.CollectionSelectionIntegrity` retains the selection's existing digest outside its removable record. It grants no additional authority. |
| Supported selection lifecycle | Numeric selection saves that digest. Discovery and ordinary search retain it. Strict revalidation of that selection renews its numeric seal. |
| Missing selection binding | Active numeric reviews without the required matching binding fail closed. No compatibility path recreates missing evidence or consent. |
| Metadata slot | Recheck the saved numeric review after acquiring the slot, before duration work and provider dispatch. |
| Storefront, dispatch, pacing and retry | Existing request callbacks compare the complete saved numeric review, not only its revision. They run before each search and after pacing before each send/retry. |
| Result acceptance | Recheck the full numeric review before accepting either success or failure. The initial snapshot remains binding even if all numeric records disappear. |
| Provider failure with unchanged evidence | Keep the good numeric attempt, candidate origin, selection and independent decisions. Record the ordinary failure without fallback or authority changes. |
| Successful Traditional search | Keep Taiwan, Hong Kong, mainland China order. Only an empty response permits fallback. Label returned candidates as ordinary text-search evidence. |
| Approval | Both ordinary and initial construction validate retained numeric evidence. Frozen initial apply also refuses changed or missing saved evidence. |
| Files and queue | Rejection changes no source/output bytes, approved metadata, ownership or queue. No worker or publication runs in the new regressions. |

After a valid lookup start commits, an external unversioned mutation remains untouched.
A late response cannot erase that mutation, append result History or dispatch an unauthorized retry.
Self-consistent evidence does not bypass this check: the complete saved review token also binds other unversioned review edits.
The existing 524,288-byte job ceiling and provider limits remain unchanged.

### Transition regression evidence

The original reviewer regression remains unchanged at `internal/flow/collection_transition_regression_test.go`.
The added `internal/flow/collection_text_transition_test.go` uses opaque synthetic bytes and local fake responses.
Its positive controls exercise valid search, independent field reviews, ordinary approval and complete initial preparation.

| Check | Exact log | Result |
| --- | --- | --- |
| Reviewer reproduction | `/tmp/music-flow-collection-transition-red.piCVh3` | Exit 1; ordinary search dispatched and replaced changed sealed candidates. |
| Local original regression before correction | `/tmp/collection-transition-red.log` | Exit 1 with the same observable defect. |
| Original regression after admission/token correction | `/tmp/collection-transition-green.log` | Exit 0. |
| Missing selected record and lookup | `/tmp/collection-transition-admission-red.log` | Exit 1; valid controls passed while missing records dispatched or were overwritten. |
| Selection presence correction | `/tmp/collection-transition-admission-green.log` | Exit 0. |
| Missing attempt plus seal and changed resolution copies | `/tmp/collection-transition-retained-red.log` | Exit 1; the previous checker allowed these records to be reused or replaced. |
| Waiting and late-result sensitivity | `/tmp/collection-transition-late-red.log` | Exit 1 with only the original revision/source acceptance gate restored temporarily. All eight transition cases failed. |
| Expanded transition regressions | `/tmp/collection-transition-expanded-green.log` | Exit 0 after restoring the complete numeric review gate. |
| Final focused flow/web, static analysis and formatting | `/tmp/collection-transition-final.log` | Exit 0. |
| Focused data race checks | `/tmp/collection-transition-race.log` | Exit 0. |
| Formatting preparation | `/tmp/collection-transition-format.log` | Exit 0. |

The waiting tests hold actual metadata slots, provider dispatch or provider pacing.
The response tests wait for an actual fake request before mutating saved state without changing its revision or source hash.
They cover success, refusal, retryable failure, removal of all numeric records and an otherwise valid external note edit.
They assert exact job bytes, queue state, History, initial preview and source/output preservation.
Before-action checks cover changed/removed candidates, attempts and selections across search, field review, ordinary approval and initial preparation.
A separate case removes a numeric selection before any field consent exists.
Frozen initial apply refuses missing records without consuming its preview.

Positive Traditional-search cases cover empty Taiwan followed by Hong Kong candidates and truthful Taiwan refusal without fallback.
Both ordinary approval and frozen initial approval retain the exact numeric attempt and independently chosen numeric evidence afterward.
Only those explicit approval controls queue the synthetic job; no processing runs.

Exact final focused command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -p=1 -count=1 -timeout=180s -run "^Test(Collection|Lookup|Select)" ./internal/flow ./internal/web
    go vet -p=1 ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/lookup.go internal/flow/collection_discovery.go internal/flow/store.go internal/flow/collection_text_transition_test.go)"
  '
```

The normal check image lacks a C compiler required by the race detector.
A read-only probe verified the already cached `golang:1.27.3-bookworm` image has the matching Go version and compiler.
`CGO_ENABLED=1` enables Go's C integration for this race check.
No tool installation or image pull was needed.

Exact focused race command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -ec '
    go test -race -p=1 -count=1 -timeout=180s -run "^TestCollectionTextTransition" ./internal/flow
  '
```

VERIFIED: Source and dependency-cache mounts stayed read-only; external networking and image pulls stayed disabled.
NOT CHECKED: Independent re-review, full-suite, broader race, browser or assistive-technology acceptance after this transition correction.
Live providers, real media, players, provider rights, raw-link trust and production acceptance remain open.
Earlier full-suite/browser evidence applies only to the earlier candidates identified above.

## D163 chosen-row and native revalidation correction

This section records the earlier candidate, before the D167 start/result size-bound correction.
Its validation does not establish acceptance of the current D167 candidate.

VERIFIED: `CandidateChosen` previously returned true from identifier equality whenever the current list was ordinary text search.
It ignored the retained numeric selection's origin and older song values.
Actual numeric discovery, selection and Traditional search reproduced changed title/artist rows labeled Chosen with no Use this action.

The smallest correction compares exact modeled song fields when either side has numeric origin.
It keeps legacy ordinary-to-ordinary identifier behavior unchanged.
The existing renderer uses this corrected predicate; no new action, form fields or automatic requests are added.

| Evidence or operation | D163 contract |
| --- | --- |
| Comparable song | Compare exact title, artist, raw observed song album, track/album links, duration, positions, totals, release date, identifiers and storefront. |
| Rank | Ignore only `TitleMatch`, `ArtistMatch` and `AlbumMatch`, the search-rank hints. |
| Numeric list | Also compare wrapper title, album artist and observed/reported listing counts. |
| Ordinary list after numeric choice | Compare song evidence only. Do not infer current wrapper values from a text search that supplies no wrapper evidence. |
| Raw song album | `confirm` retains `CollectionAlbum` before replacing the outgoing selection album with the wrapper title, for all new native selections. |
| Older missing raw evidence | Require explicit native revalidation where numeric comparison needs this evidence. Never substitute the wrapper album as presumed raw song text. |
| Ordinary-to-ordinary | Keep the earlier identifier-only Chosen behavior; ordinary native caching remains unchanged. |
| Rendering | Show Use this for changed comparable evidence. Identical evidence stays Chosen, including when only rank hints differ. |
| Explicit text action on a numeric choice | Bypass both older cache namespaces and use the existing strict native response boundary. The action may send a request; display and search never revalidate automatically. |
| Selection provenance | Renew the numeric origin and seal after strict native revalidation. The text candidate list retains its independent ordinary search origin. |
| Native response differs again | Retain the actual confirmed native values, but do not mark different displayed search text Chosen from identifiers alone. |
| Failure or stale action | Keep the exact prior selected snapshot, independent field decisions and resolutions. A stale action dispatches nothing and writes nothing. |
| Success | Replace selection and clear prior title/artist decisions only after successful separate native confirmation. Fresh field consent and processing approval remain separate. |
| Approval | Both ordinary and initial approval retain numeric attempt provenance and the newly revalidated selection with independent new field decisions. |

The cache probe populated both regular and strict caches with older valid native evidence.
Before correction, explicit selection reused that older cache and cleared decisions despite a fake provider refusal.
The corrected action makes one fresh native request and retains earlier decisions on refusal or invalid numeric nulls.
The existing provider limit, retry rules, response cap and 524,288-byte saved-job ceiling remain unchanged.

The selection keeps numeric provenance after strict revalidation for a reason.
A second red regression returned a newer native title than the displayed search title.
Dropping numeric origin restored the same identifier-only false Chosen label after a successful action.
Renewing the existing numeric seal keeps later comparisons exact without inventing text-search wrapper authority.

### D163 checks

All new fixtures use opaque synthetic source bytes, known synthetic duration and local fake provider responses.
No worker, real media, live provider, image pull or external network is used by these new tests.
The final focused run also includes existing synthetic discovery, lookup, selection and transition regressions.

| Check | Exact log | Result |
| --- | --- | --- |
| Initial flow/web red | `/tmp/collection-d163-red.log` | Exit 1; changed valid song fields stayed Chosen in flow and rendered pages. |
| Song comparison green | `/tmp/collection-d163-green.log` | Exit 0 for corrected song comparison, origin directions and rendered actions. |
| Older-cache action red | `/tmp/collection-d163-native-red.log` | Exit 1; both approval-path fixtures reused older native cache and lost earlier decisions on refusal. |
| Native drift red | `/tmp/collection-d163-native-drift-red.log` | Exit 1; different freshly confirmed text reverted to identifier-only Chosen. |
| Expanded native green | `/tmp/collection-d163-native-green.log` | Exit 0 for explicit action, strict refusal, stale/late response and both approvals. |
| Final focused flow/web, static analysis and formatting | `/tmp/collection-d163-final.log` | Exit 0. |
| Focused flow/web race checks | `/tmp/collection-d163-race.log` | Exit 0. |
| Formatting preparation | `/tmp/collection-d163-format.log` | Exit 0. |

Exact final focused command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -p=1 -count=1 -timeout=180s -run "^Test(Collection|Lookup|Select)" ./internal/flow ./internal/web
    go vet -p=1 ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/collection_discovery.go internal/flow/lookup.go internal/flow/collection_text_revalidation_test.go internal/web/collection_text_revalidation_test.go)"
  '
```

Exact final focused race command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -ec '
    go test -race -p=1 -count=1 -timeout=180s -run "^TestCollectionTextRevalidation" ./internal/flow ./internal/web
  '
```

VERIFIED: Source and dependency-cache mounts were read-only; image pulls and external networking stayed disabled.
NOT CHECKED: Independent D163 re-review, full-suite, broader race, browser and assistive-technology acceptance for this candidate.
Earlier full-suite/browser reports and the previous integrity-transition checks apply only to their earlier candidates.
Live-provider behavior, real media, players, provider rights, raw-link trust and production acceptance remain open.

## D167 numeric-backed text-search save bounds

VERIFIED: Ordinary text search could keep valid numeric evidence while saving a job larger than the existing 524,288-byte ceiling.
A valid 540,000-byte Apple link fit the provider response cap but produced a 547,879-byte saved job in the red regression.
Submitted core edits could also exceed the ceiling in the initial draft save, before any provider result.
A provider failure could grow the retained record beyond the ceiling through its failure message, timestamp and attempt statuses.
These records blocked unrelated initial-library preparation because admission checks every saved job.

The correction adds the existing `checkNumericReviewSize` guard at two save boundaries.
It changes no numeric seal, provider limit, cache lifetime, input limit or consent rule.
It adds no truncation, fallback result or generic compatibility mechanism.

| Save boundary | Guard and refusal behavior |
| --- | --- |
| Shared `beginReview` | Validate the projected numeric-backed job after valid edits and action checks, before saving. Refusal sends no request and preserves exact pre-action job and History. |
| Final `Lookup` | Validate after constructing candidate results or provider failure, including storefront attempt statuses, before saving. |
| Oversized final success or failure | Keep the already committed valid draft/search controls, earlier successful lookup, selected snapshot, independent decisions and History exactly. Return the local size error. |
| Projection | Reuse `jobForSave`: count the next revision and retire a stale `InitialReview` exactly as the real save does. |
| Cached wire result | Reapply saved-job admission even when the provider cache supplies the response. Cache data supplies no permission to exceed the job ceiling. |
| Below-bound result | Save the complete supported Apple link without truncation and keep the ordinary text-list origin independent of numeric provenance. |
| Legacy nonnumeric review | The guard remains inactive. Existing search and draft behavior remains unchanged. |

The initial guard belongs in shared `beginReview` because that method owns submitted draft saves, including saves before lookup requests.
Both guards reuse the same existing numeric-only projected-job validator; no second size calculation enters production code.
A final refusal does not invent a new successful, empty or failed lookup record.
The retained lookup still carries its actual earlier origin, attempt, evidence and timestamp.
Valid submitted draft/search controls remain saved, as required by the existing lookup flow.
If a provider failure audit cannot fit, the local size error is returned without appending an oversized failure record or History event.

### D167 real-action regression evidence

The new tests use opaque synthetic sources, valid bounded metadata and local fake provider responses.
They exercise actual numeric discovery, native selection, separate title/artist review and Traditional text lookup.
No media tool or worker is needed by the new fixtures.

| Regression | Verified result |
| --- | --- |
| 540,000-byte supported Apple link | Refuse the final save; preserve exact state captured after the valid initial commit. |
| Same oversized result from ordinary cache | Refuse again without another provider call; preserve earlier numeric evidence and truthful History. |
| Nearby 500,000-byte link | Save the complete untruncated link under the existing ceiling. |
| Numeric-backed job with valid 3,000-byte submitted album edit | Refuse before dispatch and preserve exact pre-action state. |
| Nearby 256-byte submitted album edit | Save and complete the normal search. |
| Near-bound provider refusal | Refuse its oversized failure audit and preserve the exact valid committed start. The original gate saved 524,653 bytes. |
| Unrelated initial preparation | Remains available after numeric capacity refusal and accepted below-bound results. |
| Legacy nonnumeric controls | Preserve acceptance of the same larger result and submitted edit. |
| Saved initial review retired by lookup | Permit valid edits when the projected job fits after retirement, even if counting the old review would exceed the ceiling. |

| Check | Exact log | Result |
| --- | --- | --- |
| Red before correction | `/tmp/collection-d167-red.log` | Exit 1; result, start and failed-provider saves exceeded the ceiling, and oversized saved jobs blocked unrelated preparation. |
| Green after correction | `/tmp/collection-d167-green.log` | Exit 0 for all new size regressions and controls. |
| Final focused flow/web, static analysis and formatting | `/tmp/collection-d167-final.log` | Exit 0. |
| Focused flow race checks | `/tmp/collection-d167-race.log` | Exit 0. |
| Formatting preparation | `/tmp/collection-d167-format.log` | Exit 0. |

Exact red and green test command inside the offline check container:

```sh
go test -p=1 -count=1 -timeout=120s -run "^TestCollectionTextSize" ./internal/flow
```

Exact final focused command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build \
  music-flow-check:dev sh -ec '
    go test -p=1 -count=1 -timeout=180s -run "^Test(Collection|Lookup|Select)" ./internal/flow ./internal/web
    go vet -p=1 ./internal/flow ./internal/web
    test -z "$(gofmt -l internal/flow/lookup.go internal/flow/collection_text_size_test.go)"
  '
```

Exact focused race command:

```sh
docker --context desktop-linux run --rm --network none --pull never --read-only \
  --mount "type=bind,source=$PWD,target=/src,readonly" \
  --mount type=volume,source=music-flow-go-cache,target=/deps,readonly \
  --tmpfs /tmp:rw,exec,nosuid,size=3g --workdir /src \
  --env GOMODCACHE=/deps/pkg/mod --env GOPROXY=off \
  --env GOTOOLCHAIN=local --env GOCACHE=/tmp/go-build --env CGO_ENABLED=1 \
  golang:1.27.3-bookworm sh -ec '
    go test -race -p=1 -count=1 -timeout=180s -run "^TestCollectionTextSize" ./internal/flow
  '
```

VERIFIED: Source/cache mounts stayed read-only; external networking and image pulls stayed disabled.
The independent reviewer rechecked this correction and reported no remaining findings.
Earlier D163 and other validation applies only to the pre-D167 candidates identified above.

## Final combined transition checks

| Check | Result and scope |
| --- | --- |
| Full offline suite | `go test -p=1 -count=1 -timeout=600s ./...` exited 0. Log: `/tmp/music-flow-transition-final-full.2B6TX7`. |
| Static analysis | `go vet -p=1 ./...` exited 0. Log: `/tmp/music-flow-transition-final-vet.76aqgT`. |
| Full race checks | All flow and web tests passed in race-enabled binaries. Log: `/tmp/music-flow-combined-full-race.TKdPFp/check.log`. |
| Browser | A targeted synthetic transition check passed at 390 and 1440 pixels with fake providers. |

The browser checked changed and unchanged candidate evidence, explicit revalidation and the saved-job boundary.
It used real authenticated handlers through a private test bridge. The fresh command binary was not served directly.
Synthetic source/output hashes stayed unchanged. No worker, publication or live-provider request ran.
The report is `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-transition-77666adf-08ogu6hc/REPORT.md`.
Temporary evidence can expire; this section records its scope and result.

NOT CHECKED: Broader current-candidate browser acceptance, assistive technology, live providers, real media, players, provider rights, raw-link trust and production acceptance.
