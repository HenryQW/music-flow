# Published artist priority refresh

VERIFIED: This action refreshes only the ordered `ARTIST` tag of one published track.
It requires current-source processing approval and independently saved artist authority for that same source path and hash.
It does not migrate historical approvals or widen existing named provider actions.

## Scope and authority

| Boundary | Rule |
| --- | --- |
| Global priority | Save the exact displayed Settings order before metadata admission. Never rerank a stale preview. |
| iTunes authority | Use only the artist-specific `ITunesArtist` decision with its saved source path, hash, evidence, consent time and revision. |
| iTunes identity | Require one exact storefront, collection and unique track, valid positions, known duration within three seconds and no known contradiction. |
| Title independence | Do not use `ITunesRefreshSelection`, title decisions or raw selected candidates. An absent title cannot block valid artist evidence. |
| Older iTunes decisions | Missing saved source paths give no authority. A separate artist review must establish any new permission. No automatic migration occurs. |
| MusicBrainz authority | Require the complete original eligible artist outcome in the retained first-approval `ArtistResolution`. |
| Original MusicBrainz evidence | Revalidate its full track-credit observation, accepted recording identity, source binding, exact names, joins, identifiers, inventory, durations and all original consents. |
| Applicability | Require the original independent non-classical applicability evidence and consent. Identity or an absent classical mapping cannot supply them. |
| Historical evidence | Same-identity upgrades and links retain original evidence without granting artist lookup for a new source path or hash. |
| Nonwinning authority | Validate every current-source saved authority before lookup, including a lower-ranked choice. Invalid evidence refuses the operation. |
| Protected values | Refuse locked artists, manual artist corrections including equal text, classical mappings, accepted Classical edition authority and unresolved classification drafts. |
| Other permissions | Keep first-only artist selection and shared title, relationship, identity and classification gates unchanged. |

```mermaid
flowchart TD
    A[Published current-source approval] --> B[Independent same-source artist authorities]
    B --> C[Explicit lookup consent and displayed order]
    C --> D[Save bounded authorities before admission]
    D --> E[Existing paced exact lookups in saved order]
    E --> F[Stop at first eligible array, including equal arrays]
    F --> G[Escaped exact arrays and raw credit evidence]
    G --> H[New independent artist review and consents]
    H --> I[Atomic ARTIST approval, queue and History]
    I --> J[Normal native validation and replacement]
```

## Fresh requests and evidence

VERIFIED: Requests use existing bounded transports, metadata admission, dispatch, pacing and their single transient retry.
Neither client follows redirects.
The operation has the existing 25-second deadline.
There is no search, new provider, new dependency or second retry layer.

Rechecks cover revision, displayed order, actual source bytes, owned output, current approval, complete artist authority and resource limits.
They run before and after admission, dispatch, pacing, retries, provider responses and final saving.
The saved snapshot also binds relevant release or unassociated-folder peers.
Membership, peer decisions and accepted-edition constraints remain separate from catalogue priority.
A late response cannot save evidence or failure against changed authority.

| Fresh source | Retained evidence and selection |
| --- | --- |
| iTunes | Retain the exact selected identity, positions, supplied duration and artist text without requiring title or album credits. |
| iTunes absence | Keep absent track, missing field, null field and empty artist text distinct. Retain selected-track evidence when the artist is absent. |
| MusicBrainz | Parse a complete fresh exact-release inventory through the existing strict track-credit parser. Retain the selected occurrence and every supported inventory position and supplied duration. |
| Exact occurrence | Revalidate the accepted release, release track, recording, positions, totals and known durations. Repeated recordings never share a selected occurrence. |
| Raw credit | Retain every selected ordered name, exact join phrase and nested artist identifier. Never substitute release or recording credits. |
| Representation | Require exact complete names and order. Refuse padded, control-containing, repeated, ambiguous or invalid names and identifiers. |
| Final join | Refuse a nonempty final join phrase rather than silently lose text. |
| Absence | Keep MusicBrainz missing, null and empty credit separate from malformed responses, provider failures, local cancellation and unqueried sources. |
| Fallback | Retain a higher-ranked failure when an independently eligible lower-ranked source supplies artists. |
| Equal arrays | Stop lookup without changing provenance, consent, approved metadata or queue state. |
| No eligible result | Keep the exact approved array and every unrelated field. Offer no application. |

The dedicated iTunes parser runs only for this artist action.
It preserves absence and rejects malformed or repeated modeled fields and invalid Unicode before selection.
It bypasses the shared cache rather than storing artist-only results as general album evidence.
Existing title, relationship, discovery and first-approval parsers keep their permissions.

## Separate application

VERIFIED: Changed arrays need a second protected ordinary form.
The page shows exact saved and proposed ordered arrays before any new decision.
It exposes raw joins in a named, keyboard-focusable table and complete escaped evidence in a native disclosure.

| Selected source | Fresh independent review |
| --- | --- |
| iTunes | Require original/performance-credit evidence and separate unchecked artist consent for the complete changed value. No title decision is required. |
| MusicBrainz | Require original/performance-credit evidence, separate artist consent and independent exact-name representation consent. |
| MusicBrainz applicability | Require a separate applicability note and third unchecked consent establishing every displayed name as an applicable performing artist. |
| Evidence binding | Bind all new consents to the exact fresh preview, source path/hash, order, revision and generation. Never carry consent into newer evidence. |

Application changes only the complete `ARTIST` array and its current source-specific provenance.
It saves `RefreshedArtist`, fresh attempt outcomes and complete fresh evidence separately from historical `ArtistResolution`.
It queues normal replacement and records generic History in the same transaction.
It leaves title decisions, identity, roles, identifiers, lyrics, release fields, profile, ownership and filename stem unchanged.
The old files stay until normal native tag read-back and publication validation pass.
A write or History failure rolls back approval and queue changes together.

The applicability assertion grants no classification or performer-role authority.
The application cannot establish the truth of independent written evidence.
Classical or uncertain cases cannot use this action.

## Forms, limits and lifecycle

| Boundary | Behavior |
| --- | --- |
| Lookup route | `/refresh/artists/preview` requires separate unchecked lookup consent and the displayed order. |
| Application route | `/refresh/artists/apply` requires exact saved evidence and source-appropriate independent consents. |
| Protection | Keep authentication, origin checks, request tokens, body-only singleton fields and the existing 131,072-byte separate-form allowance. |
| Rejected input | Keep every parsed submitted value escaped and read-only. An unreadable track uses a standalone refusal without consent restoration or actionable controls. |
| Observation | Keep each complete authority, fresh observation and fresh iTunes `Selection` within the existing 131,072-byte evidence limit. |
| Job | Check complete current and projected jobs against the existing 524,288-byte record limit. |
| Capacity refusal | Report refusal without truncating arrays or inventory. Keep saved approvals, historical evidence and the last approved refresh decision. |
| Interrupted request | Keep its durable incomplete preview without automatic requests after restart. A new explicit preview retires it. |
| Final save failure | Keep the already saved incomplete preview. Do not revive an older actionable preview. |
| Restart and rebuild | Preserve exact decisions, evidence and consent times. Rebuild sends no provider request. |
| Same-identity changes | Preserve historical evidence and current provenance without rebinding the original source authority. |
| Source links | Move the approved refresh record with the existing approval. A new source still needs its own processing approval. |
| Exact link cancellation | Restore the prior review and earlier owner without creating new authority or consent times. |
| Different identity | Clear the earlier approved artist refresh record and artist authority through the existing independent approval path. |

Source hashing remains synchronous.
No final hash check can exclude another filesystem writer after that check.
Operators must keep sources and owned output stable throughout review and publication.

## Validation and remaining blockers

The fixtures use synthetic bytes, generated tones and literal provider wire responses through fake transports.
No live provider, real media or production state is needed.

### Initial implementation checks

VERIFIED: Focused offline container tests, scoped static analysis and formatting each passed with exit status zero.
The `-p=1` option limits build concurrency, and `-run` selects tests.
The `-count=1` option disables result reuse, and `-timeout` bounds each test process.
The `-l` formatting option lists files that need formatting.

| Check | Exact command or scope |
| --- | --- |
| Focused flow and web tests | The command below passed in both packages. |
| Static analysis | `go vet ./internal/flow ./internal/web` passed. |
| Formatting | `gofmt -l` returned no paths for all twelve touched Go files. An automated empty-output assertion passed. |
| Native publication | Generated tones retained exact ordered artist arrays through native tag read-back, replacement and rebuild. Source hashes stayed unchanged. |
| Failure boundaries | Literal-wire regressions distinguish absence, malformed responses, provider failure, cancellation, unqueried sources and eligible fallback in both orders. |
| Authority and lifecycle | Regressions cover independent authorities, invalid nonwinning choices, stale boundaries, release peers, restart, upgrades, links, cancellation and different identities. |
| Atomicity and limits | Regressions cover start, final and application write failures, History rollback, current/projected job limits and complete observation overflow. |
| Strengthened rollback check | `go test -p=1 -run '^TestPublishedArtistPriorityCancellationCapacityAndFinalWrite$' -count=1 -timeout=180s ./internal/flow` passed after stronger complete-state assertions. |
| Protected forms | Regressions cover authentication, origin, tokens, repeated/unknown/query fields, body bounds, escaping, unchecked consents and stale pending evidence. |

```sh
go test -p=1 -run '^(TestPublishedArtist|TestArtist|TestITunesArtist|TestDiscardITunesArtist|TestTrackCredit|TestPublishedTitle|TestPublishedRelationship|TestTitlePriority|TestTitleRefresh|TestRelationshipRefresh|TestLink|TestDifferent|TestClassical|TestRecordingIdentity|TestInitial)' -count=1 -timeout=300s ./internal/flow ./internal/web
```

The existing `music-flow-check:dev` image supplied the compiler and native tools.
The broad focused check used read-only checkout and dependency-cache mounts, disabled networking, disabled image pulls and disabled module downloads.
A later narrow check strengthened complete-state rollback assertions without changing application code.
That check formatted only the touched test file through a writable checkout mount, then passed the narrow regression, static analysis and formatting again.
Its dependency cache stayed read-only, and networking, image pulls and module downloads stayed disabled.
The container used two processor cores and one gibibyte of memory; one gibibyte is 1,073,741,824 bytes.

One development run timed out because its synthetic admission channel existed outside the synthetic clock scope.
Creating that test channel inside the scope corrected the test deadlock.
Two web fixture runs refused incomplete fixture identity bindings before reaching the new lookup.
Correcting the fixture's original selection revision and refreshing its saved identity reference resolved those refusals.
The final focused command above passed after these corrections.

### Independently reviewed corrections

Main supplied two independently reviewed findings and confirmed both regressions.
VERIFIED: Each local regression failed before its correction and passed afterward.

| Finding | Correction | Local evidence |
| --- | --- | --- |
| Oversized fresh iTunes selection | Include `Selection` in the existing per-evidence size check, alongside `Authority` and `Observation`. Never truncate returned text. | The literal response supplies a valid artist, exact reviewed identity and agreeing positions and duration. Its title and collection text exceed the evidence limit while the job still fits. The corrected refusal preserves the complete saved incomplete preview, approved values and History. |
| Missing submitted fields for an unreadable track | Capture every parsed field before rendering the load failure. Return a standalone escaped definition list without forms or consent controls. | Both artist routes reject missing, malformed and nonexistent track identifiers. All submitted non-token fields remain escaped and read-only. Jobs, History and provider-call counts stay unchanged. |

The standalone response omits only the request-token field, `csrf`.
It never transfers submitted consent or notes to another job.

| Regression command | Before correction | After correction |
| --- | --- | --- |
| `go test -p=1 -run '^TestPublishedArtistPriorityOversizedITunesSelection$' -count=1 -timeout=180s ./internal/flow` | Exit 1: the oversized selection received no size refusal. | Exit 0. |
| `go test -p=1 -run '^TestPublishedArtistPriorityUnreadableTrackPreservesSubmittedFields$' -count=1 -timeout=180s ./internal/web` | Exit 1: all six route and identifier cases lost submitted fields. | Exit 0. |

VERIFIED: The combined scoped command below passed both packages with exit status zero after both corrections.
An automated `gofmt -l` empty-output assertion passed for the four touched Go files.
These checks used the existing offline image, read-only checkout and dependency cache, two processor cores and one gibibyte of memory.
Networking, image pulls and module downloads stayed disabled.
A separate formatting command wrote only the four touched Go files.
No source media, dependencies, production state, staged content or commits changed.

```sh
go test -p=1 -run '^TestPublishedArtistPriority(OversizedITunesSelection|UnreadableTrackPreservesSubmittedFields|BothOrdersAndAtomicApplication|CancellationCapacityAndFinalWrite|AbsenceMalformedFailureAndFallback|UnchangedAndNoSuccessKeepApproval|ProtectedFormsAndExactEvidence|WebBodyBoundAndStaleOrder)$' -count=1 -timeout=180s ./internal/flow ./internal/web
```

### Full-check status and remaining blockers

The combined checkout passed `go test -p=1 -count=1 -timeout=600s ./...` and `go vet -p=1 ./...`.
Both commands exited zero in offline containers with read-only checkout and dependency-cache mounts and a two-gibibyte limit.
An earlier full-suite run failed when compiler and analysis processes received a killed signal under a one-gibibyte limit.
The web package passed in that earlier run.
Independent source reviews found two defects in the initial candidate.
Their corrections passed focused regressions and independent rechecks.

### Synthetic browser check

A private copied checkout and fake provider transports passed 76 browser assertions at 390 and 1,440 pixels.
The check used generated text fixtures, not audio, and did not start a publication worker.
It checked exact artist arrays and join phrases, escaped evidence, fallback, keyboard and pointer access, and independent consent refusals.
A successful synthetic approval queued the new artist array and retained the earlier identity and artist evidence.
Source and output manifests remained unchanged. The isolated browser session and private runtime closed after each attempt.
Earlier harness attempts failed on setup and assertion details; no application protection changed.
The commands, screenshots, audit and those failures are in `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-published-artist-1b5e9db5-run4-61mei0ey/report.txt`.
This temporary evidence can expire; the durable result and scope are recorded here.

NOT CHECKED: Assistive-technology, live providers, real media, player and production acceptance for these corrections.
This slice adds no identity propagation, automatic application, role inference, classification, Chinese conversion or release-wide refresh.
Other metadata providers and complete provider priority remain open.
