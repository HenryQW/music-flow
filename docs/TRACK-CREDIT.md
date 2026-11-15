# Exact release-track artist-credit observation

## Earlier observation-only prerequisite

VERIFIED: This first-approval action saves UNAPPROVED catalogue evidence only.
MusicBrainz classical track credits may name composers.
They do not establish performers or roles.
Join phrases remain exact text, not role evidence.

| Boundary | Contract |
| --- | --- |
| Eligibility | Require no saved approval, current Review, no pending work and a valid separately saved exact recording identity draft. |
| Explicit request | Use **Request UNAPPROVED exact track-credit observation only** inside the ordinary protected Review form. |
| Route | `/review/recordings/track-credit` accepts the named `recording_track_credit_observe` button, not writable provider text. |
| Storage | `RecordingObservation.TrackCreditObservation` stays separate from identity, title and recording relationship observations and choices. |
| Binding | Keep source path/hash, original start revision, attempt generation, time and the complete prospective accepted-identity reference. |
| Complete reference | Include original notes, consent times, selected result/revision and the complete successful inspection, including other positions and durations. |
| Fresh evidence | Request one fresh exact release through the existing MusicBrainz transport, without cache or recording lookup. |
| Occurrence | Save the exact selected disc, track/total, title, release-track identifier and recording identifier. Repeated recordings stay separate. |
| Ordered entries | Save every supported selected entry's exact credited name, exact join phrase and nested artist identifier in provider order. |
| No substitution | Never substitute recording, release or canonical artist names. Existing flattened inspection credit text supplies no role proof. |
| No authority | Grant no `ARTIST`, role, identifier, metadata, identity, completed-import, queue or processing authority. |

```mermaid
flowchart TD
    A[Separately saved exact recording identity draft] --> B[Explicit observation button]
    B --> C[Save core edits and incomplete attempt]
    C --> D[Existing bounded admission and pacing]
    D --> E[One fresh exact release]
    E --> F[Validate full inventory and durations]
    F --> G[Save ordered exact occurrence credits UNAPPROVED]
    G --> H[Escaped read-only evidence]
```

## Checks and limits

VERIFIED: Admission, dispatch, pacing, every retry, response acceptance and final result/failure save recheck the same current authority.
These checks include actual source bytes, owned output, first-only eligibility, revision, attempt generation and complete identity reference.
Current release-member constraints also remain mandatory.
Changes without a revision change still refuse the operation.
A late response cannot save either evidence or failure against changed authority.

The fresh response must retain the complete supported inventory.
Every saved position, release-track identifier, recording identifier and total must agree.
The selected positive duration must agree with the source within three seconds, inclusive.
Other durations compare when both saved and fresh values are positive.
Observed media alone do not establish physical edition completeness or completed import.

| Resource | Bound and refusal |
| --- | --- |
| Transport | Existing four-mebibyte response limit; one mebibyte is 1,048,576 bytes. No redirect or added retry layer. |
| Requests | Existing two-job admission, provider dispatch/pacing, one transient retry and 25-second operation deadline. |
| Inventory | Existing maximum 100 media and 1,000 total positions; complete unique positions and release-track identifiers remain required. |
| Unsupported structure | Refuse pregaps, data tracks, nonzero or absent offsets, partial lists and duplicate positions or identifiers. |
| Credit collections | At most 64 entries per modeled release, track or recording credit collection, checked before typed collection allocation. |
| Credit entry | Require a nonblank exact name, an explicit string join phrase and a valid nested artist identifier. |
| Entry text | Name and join phrase each use the existing 1,024-byte control-free text bound. Empty join phrases remain empty strings. |
| Inventory text | Existing inventory validation also bounds each concatenated credit to 1,024 bytes. This conservative limit remains unchanged. |
| Stored evidence | At most 131,072 encoded bytes for the complete selected observation and 524,288 encoded bytes for the job. |
| Capacity | Check current and projected data. Refuse complete results that do not fit; never truncate entries or inventory. |

The new boundary rejects invalid text, malformed credit objects and repeated modeled fields before typed collection allocation.
It rejects unpaired escaped surrogates in Unicode Transformation Format using 16-bit units (UTF-16) before decoding.
This prevents invalid input from silently changing credited text.
Valid surrogate pairs and literal Unicode replacement characters remain valid.
It checks nested artist identifiers and credit fields on nonselected positions too.
Existing inventory preflight checks every modeled release, medium, track and recording field.
Release and recording credits receive validation, but supply no saved track-credit values.
Unknown provider fields supply no authority.

## Absence, failures and writes

| Saved state | Meaning |
| --- | --- |
| `incomplete` attempt | Admission was saved, but no completed result exists. Restart does not resume a request automatically. |
| `observed` with `missing` credit | The selected track omitted `artist-credit`. |
| `observed` with `null` credit | The selected track explicitly supplied null. |
| `observed` with `empty` credit | The selected track supplied an empty array. |
| `observed` with `supplied` credit | The exact selected entries passed the supported boundary. They remain UNAPPROVED. |
| `failed` attempt | Provider, validation, cancellation, deadline or capacity failed. No partial result is retained. |

A request saves valid core edits against the old displayed proposal before it retires only this path's earlier observation.
It preserves independent identity, title and recording relationship evidence and choices.
The existing save invalidates any prepared initial review.
A new failed attempt never revives an earlier successful result.
If the bounded failure cannot fit, the incomplete attempt stays and the response reports refusal.
Job and History writes remain atomic.
A failed final write keeps the already saved incomplete attempt.

## Lifecycle and forms

| Event | Result |
| --- | --- |
| Reinspection start, identity discard or recording reselection | Retire the dependent track-credit observation. A later inspection failure does not revive it. |
| Successful replacement recording-search list | Retire the old selected recording path and observation. |
| Empty or failed recording search | Keep the exact earlier selection, identity and observation. |
| Scanned source change or Skip | Retire the selected recording path and observation. |
| Restart | Keep saved evidence and attempt state without provider requests. |
| Source link | Keep the exact prior review only in the existing cancellation snapshot; grant no lookup authority to the linked approval. |
| Permitted link cancellation | Restore that exact prior review without rebinding original consent times or attempt revision. |
| Late result after link/cancellation | Refuse it because the original request revision changed. |
| Independent individual or initial-library approval | Never promote these credits into accepted identity, field provenance, roles or identifiers. |

The ordinary form retains authentication, request tokens, origin checks, body-only singleton fields and the existing 328,436-byte body limit.
Other actions reject this button instead of consuming it.
They never interpret unrelated pending title, identity or relationship consent as credit approval.
Rejected and stale fields remain escaped and read-only rather than moving to newer evidence.
Valid unrelated profile, tag choices and evidence remain unsaved in the response.

Native headings, an ordinary button, labelled status, exact-entry rows and keyboard-focusable named tables expose the saved evidence.
Names and join phrases use escaped preformatted text; empty join phrases have an explicit label.
The display clearly separates absent credits from failed requests.
Opening Review sends no provider request and reads no current source bytes.

## Validation and remaining gaps

All new fixtures use synthetic source/output bytes and literal provider wire data.
The exact-occurrence regression distinguishes two positions sharing a recording from recording-level and release-level credits.
Other regressions cover malformed/repeated fields, collection and byte limits, absent states, full inventory, duration boundaries and no promotion.
They cover stale authority across waits/retries/responses, final saves, lifecycle, restart, link cancellation and job/History rollback.
Protected-form checks cover authentication, origin, request tokens, malformed/oversized bodies, mixed actions, escaping and unsaved inputs.

VERIFIED: The combined candidate passed focused flow and web regressions in the existing offline `music-flow-check:dev` container.
The selection covered track credits, recordings, relationships, published relationship identity, layout, classification, mapping, initial processing and links.
VERIFIED: `go vet ./internal/flow ./internal/web` passed.
VERIFIED: An empty-output assertion for `gofmt -l` passed on all eleven touched Go files; `-l` lists unformatted files.
The source checkout and dependency-cache volume were read-only; networking and dependency downloads were disabled.

Synthetic browser checks covered the real protected form at 390 and 1,440 pixels with a fake provider.
They checked exact credits, escaped text, separate unchecked consents, keyboard focus, unchanged source/output and no publication.
The initial help-only browser command omitted the required session selector; no browser session started from that command.
All later browser commands used the named session, which was closed after the check.
NOT CHECKED: Assistive-technology, live catalogue, real media, player and production acceptance.
Two independent reviews found no actionable flow or form issues before the Unicode correction.
A synthetic Unicode regression first exposed silent replacement of unpaired surrogate escapes.
After correction, `go test -run "^(TestTrackCredit|TestLidarr)" -count=1 -timeout=180s ./internal/flow ./internal/web` and `go vet ./internal/flow ./internal/web` passed offline.
The checks also preserved valid surrogate pairs, literal replacement characters and literal backslashes.
An independent review found no actionable issue in the Unicode correction.
The focused track-credit race checks passed in both flow and web packages after that correction.
Race-enabled test binaries were built in the pinned Go image and run in the offline audio check image.
A direct race run in the audio image failed because that image disables Go's C interface.
Source hashing remains synchronous and cannot exclude another writer after its final check.
That prerequisite supplied no credit-selection action, performer inference, automatic request, new dependency or increased shared limit.
This prerequisite does not complete the required first release.

## Separately reviewed first-approval track artists

The observation above remains evidence only.
A new, separate artist decision can authorize its complete exact-name representation before the first approval.
MusicBrainz is the catalogue source, not independent performance or role proof.

| Decision | Required evidence and effect |
| --- | --- |
| Exact credit | Show every observed credited name, join phrase and nested artist identifier in order, for one exact release-track occurrence. |
| Outgoing representation | Show one separate `ARTIST` value per exact credited name, in observed order. Keep join phrases only in evidence. |
| Original credit | Require independent written exact-edition original/performance-credit evidence, with 1 to 2,000 valid bytes and no surrounding whitespace. |
| Artist consent | Require a separate unchecked confirmation of all exact original track-artist credits. |
| Representation consent | Require another unchecked confirmation of every separate ordered value without the observed joins. |
| Applicability evidence | Require a separate written basis for the non-classical track-artist rule on this recording and exact edition. Use 1 to 2,000 valid bytes without surrounding whitespace. |
| Applicability consent | Require a third unchecked confirmation that every displayed name is an applicable performing artist, not merely a composer. |
| Selection | Save the complete server-derived list or none. Never accept writable provider values or a partial list. |
| Independent iTunes choice | Keep its existing recording/performance and original-credit evidence. No MusicBrainz request or title decision is required. |
| Saved artist resolution | Apply the displayed current Settings order to independently eligible MusicBrainz and iTunes choices only. |
| Manual precedence | Keep explicit manual drafts first, including text equal to an eligible provider or imported value. |
| Fallback | Keep the exact imported ordered artist values when no reviewed source is eligible. |
| Final approval | Reconstruct every saved conditional choice, including a nonwinning choice, before either processing approval. |

```mermaid
flowchart TD
    O[Saved exact track-credit observation] --> E[Independent original/performance-credit evidence]
    E --> B[Independent non-classical applicability and performing-artist evidence]
    B --> C[Three separate artist, representation and applicability consents]
    C --> R[Resolve with displayed Settings order]
    I[Independent iTunes artist decision] --> R
    R --> P[Saved exact proposal and all source outcomes]
    P --> A[Separate individual or frozen initial processing approval]
    A --> V[Normal native validation and publication]
```

Names and joins supply no performer, guest, composer, principal, role, identity or identifier authority.
This decision supplies no shared identity, title, relationship, classification, completed-import or processing authority.
The independently reviewed recording identity retains its existing, separate approval rules.
No name is split, trimmed, translated, normalized, merged or inferred.
Absence of an accepted classical mapping does not establish that the non-classical rule applies.
Classical or uncertain cases must not use this path; any unresolved classification draft also blocks it.
The applicability assertion creates no accepted release classification or performer-role authority.
The application requires the independent written basis and explicit consent, but cannot verify the truth of that evidence.

| Refusal | Preservation rule |
| --- | --- |
| Padded, empty, control-containing or invalid names | Keep the complete unselectable observation. |
| Repeated artist identifiers or exact names | Refuse the complete selection rather than merge entries. |
| Nonempty final join phrase | Refuse the complete representation without changing joins. |
| Wrong occurrence, changed complete identity, inventory or duration binding | Require review or explicit discard; never rebind consent. |
| Raw artist aliases or competing classical mapping | Preserve both decisions and require separate resolution. |
| Accepted Classical edition authority | Require the existing independent principal mapping, not this catalogue-name path. |
| Invalid saved nonwinning choice | Block explicit resolution and both final approvals. |
| Older unapproved choice without applicability evidence or consent | Keep evidence read-only. Require explicit discard and fresh review with all three consents. |
| Changed settings or evidence | Keep the previously resolved proposal visible; require explicit artist resolution before final approval. |
| Capacity or database/History failure | Refuse atomically without truncating evidence or increasing any limit. |

### Binding, lifecycle and ordinary forms

`TrackArtistChoice` binds the complete prospective identity reference and full saved track-credit observation reference.
Its seal includes both written notes, all three original consent timestamps, exact source path/hash and every ordered outgoing name.
Selection, explicit resolution, nonwinning choices and both approval paths revalidate this applicability evidence and marker.
Consent times never change during approval, restart or permitted exact restoration.
Existing approved snapshots do not acquire new consents or require retroactive review.
The references include original independent notes and consent times, selected result/revision and complete successful inspection.
They also bind observation generation, revision, time, every ordered entry, joins, identifiers, fresh inventory and supplied durations.
The saved resolution retains the complete observation and both independent source choices, including a nonwinning choice.
It keeps attempts, credit presence, failure and eligibility separate.
Missing, null and empty credit never become a provider failure or a successful artist review.

Save, discard and resolution compare core edits with the old proposal before changing any artist decision.
Unchanged text never becomes manual merely because a provider, order or observation changed.
Page display and ordinary form submission never rerank a saved resolution.
The source-choice buttons explicitly resolve with the displayed current order; the standalone resolution button sends no provider request.
Actual source bytes, owned output, revision, release constraints and independent evidence are checked under the existing store lock.
Final individual and frozen initial approval repeat those checks and atomically retain the exact decision with complete evidence and History.
The existing native exact-value read-back remains mandatory before publication.

| Event | Artist result |
| --- | --- |
| Source change | Retire this unapproved recording path and artist resolution. |
| Skip | Retire the active recording path and choice. Keep the old proposal; return to Review requires explicit resolution before approval. |
| Reselection, inspection start or identity discard | Retire the dependent artist choice; keep the old displayed resolution until explicit resolution. |
| Replacement credit observation | Retire the dependent choice before the request, including failed replacements. |
| Successful replacement recording-search list | Retire the old selected recording path and choice. |
| Empty or failed recording search | Keep the exact earlier observation and choice. |
| Explicit artist discard | Remove only that active choice. Keep observation and old proposal until explicit resolution. |
| Restart | Keep exact evidence and original consent times without provider requests. |
| Source link | Keep the prior unapproved review only in the existing exact cancellation snapshot. |
| Permitted exact link cancellation | Restore the complete original choice and proposal without rebinding any consent or generation. |
| Confirmed same-identity approval or rebuild | Keep historical artist resolution, original evidence and provenance. |
| Different-identity approval | Remove earlier artist resolution authority; do not introduce this MusicBrainz artist path. |
| Published artist refresh | Keep the named iTunes action separate. The new artist-priority action requires complete independently saved authority for the exact current source. Historical evidence from another source grants no lookup authority. |

The separate [published artist-priority refresh](PUBLISHED-ARTIST-PRIORITY.md) retains these evidence boundaries without widening first-only selection or shared identity gates.

The protected ordinary form uses body-only singleton controls, existing authentication, origin and request-token checks.
Artist, representation and applicability consents remain separate and unchecked after every response.
Pending applicability notes and singleton checkbox fields can travel with other ordinary actions without authorizing this decision.
Initial preparation rejects the entire malformed or repeated field shape before restoring any submitted editable control.
It retains all rejected values only as escaped read-only submitted evidence; valid recoverable errors retain edits without consent.
Its ordinary allowlist includes the hidden iTunes artist source and optional discard checkbox without consuming discard consent.
Both artist action routes use the existing 328,436-byte ordinary-form allowance, not a larger global limit.
Percent-encoded multi-valued artist forms can exceed 131,072 bytes and remain within this existing allowance.
Mixed buttons, unknown fields, partial-value inputs, repeats and stale bindings are refused.
Unrelated pending profile, optional-tag decisions and evidence remain escaped and unsaved.
Stale or repeated inputs remain read-only rather than moving to newer controls.
Named, keyboard-focusable tables separate exact observed credits from exact outgoing values.

The unchanged limits remain 131,072 encoded observation bytes and 524,288 encoded job bytes.
Current and projected saves must both fit, including retained duplicate evidence in the resolution.
The existing initial-library job, total, preview and composer-record limits still apply.
A complete valid credit can exceed capacity; no entry or inventory is truncated to fit.

### Earlier artist-slice validation

VERIFIED: Before the corrections below, the artist candidate passed these focused offline checks with exit status zero.

| Check | Exact command or bounded scope |
| --- | --- |
| Flow and protected forms | `go test -p=1 -run "^(TestArtist|TestITunesArtist|TestDiscardITunesArtist|TestTrackCredit|TestTitlePriority|TestInitial|TestClassical|TestRecording|TestConditional|TestLink|TestReviewForm|TestDifferent|TestPublishedRelationship|TestRelationshipRefresh)" -count=1 -timeout=300s ./internal/flow ./internal/web` |
| Static analysis | `go vet ./internal/flow ./internal/web` |
| Formatting | `gofmt -l` returned no paths for the 25 scoped Go files. A script refused any nonempty result. |
| Native synthetic publication | Initial publication and rebuild retained exact ordered `ARTIST` values through normal TagLib read-back. The generated source hash stayed unchanged. |
| Approval atomicity | Individual and frozen initial approval refused a synthetic History write failure without changing saved jobs or the preview. |
| Lifecycle | Restart, retirement, failed/empty search, exact cancellation, same-identity link approval and different-identity reset retained the intended evidence boundaries. |
| Capacity | Current-record shrink attempts and projected observation/job overflow refused atomically without truncation. |

Here `-p=1` limits build concurrency, `-run` selects tests, `-count=1` disables result reuse and `-timeout=300s` bounds each test process.
The `-l` formatting option lists files that need formatting.
The check used existing `music-flow-check:dev`, pinned Go 1.27.3, two processor cores and one gibibyte of memory.
One gibibyte is 1,073,741,824 bytes.
The checkout and dependency-cache volume were read-only; networking and dependency downloads were disabled.
The environment used `GOPATH=/cache`, `GOCACHE=/tmp/go-build`, `GOPROXY=off` and `GOMAXPROCS=2`.
These select the existing module cache, temporary compilation storage, disabled module downloads and two Go execution threads.
All new fixtures use synthetic bytes, generated tones and literal provider wire responses through fake transports.
At that earlier point, full-suite, live-provider, real-media, browser, independent review, player and production acceptance were not checked.
Source hashing remains synchronous and cannot exclude another writer after its final check.
This is not automatic matching, role inference, shared-credit selection, language conversion or complete provider priority.

### Applicability and ordinary-form corrections

VERIFIED: Synthetic regressions failed before correction for each boundary below.
The focused offline checks passed after correction.

| Boundary | Correction and regression evidence |
| --- | --- |
| Artist action request bodies | Both artist routes accept valid percent-encoded forms above 131,072 bytes within the existing 328,436-byte ordinary allowance. An unrelated route retains its smaller limit. |
| Ordinary initial review | Rendered iTunes source/discard controls are accepted as singletons without consuming discard consent, including a nonwinning saved iTunes choice. |
| Malformed initial forms | Repeated artist, identifier or revision fields cannot transfer first values into editable controls. All submitted values remain escaped and read-only. |
| Recoverable initial errors | Valid complete field shapes retain edits after normal validation errors, but never restore consent. Bounded job admission still precedes field-shape rejection. |
| Classical final provenance | Individual and initial approvals stamp the artist resolution after final classical provenance overrides, preserving exact ordered approved values. |
| Composer-only catalogue credits | A truthful classical composer/orchestra note and the earlier two consents cannot select the composer as a performing artist. |
| Independent applicability | All three consents and separate written applicability evidence remain required. The sealed original timestamp survives restart and approval without rebinding. |
| Legacy and nonwinning decisions | Missing applicability markers block resolution, individual approval, initial preparation, preview and apply, including nonwinning choices. Explicit discard permits fresh review. |
| Unrelated authority | Initial preparation consumes no pending artist consent. Unresolved classification drafts block selection; applicability creates no classification or role authority. |
| Integrity and resources | Existing synthetic source/output, History rollback, current/projected size limits and prior-approval rebuild checks still pass. |

| Check | Exact command and result |
| --- | --- |
| Focused flow and web tests | The exact command below passed, exit 0. |
| Static analysis | `go vet ./internal/flow ./internal/web` passed, exit 0. |
| Formatting | `gofmt -l internal/flow/artist_priority.go internal/flow/artist_priority_test.go internal/flow/artist_regression_test.go internal/flow/store.go internal/web/artist_priority.go internal/web/artist_priority_test.go internal/web/artist_regression_test.go internal/web/initial.go internal/web/recording_inspection.go internal/web/recording_title.go internal/web/server.go` returned no paths; an automated empty-output assertion passed, exit 0. |

```sh
go test -p=1 -run '^(TestArtist|TestITunesArtist|TestDiscardITunesArtist|TestTrackCredit|TestTitlePriority|TestInitial|TestClassical|TestRecording|TestConditional|TestLink|TestReviewForm|TestDifferent|TestPublishedRelationship|TestRelationshipRefresh)' -count=1 -timeout=300s ./internal/flow ./internal/web
```

Here `-p=1` limits build concurrency, `-run` selects tests, `-count=1` disables result reuse and `-timeout=300s` bounds each test process.
The `-l` formatting option lists files that need formatting.
The existing offline `music-flow-check:dev` image supplied Go 1.27.3 and native audio tools.
Checkout and dependency-cache mounts were read-only; networking, image pulls and module downloads were disabled.
Tests used synthetic files and fake provider transports, not provider requests or production media.
One initial focused run exposed capacity-refusal precedence after route admission; correction retained bounded admission before field-shape rejection.
The corrected artist candidate passed the full offline Go suite and `go vet ./...` before the later stylesheet fix.
Three independent re-reviews found no actionable issues in the corrected applicability, lifecycle and forms.

Synthetic browser checks used fake provider data at 390 and 1,440 pixels.
They covered the three independent consents, exact artist values, manual precedence and an unapproved initial-library review.
The first browser run found both initial-library lists squeezed into a 16-pixel column.
A one-rule stylesheet fix made their content span the available width without page-wide overflow.
A separate browser recheck confirmed layout, keyboard focus and pointer links at both widths.
Earlier recheck harness assertions failed before correction; the final scoped recheck passed.
Source/output manifests stayed unchanged, no processing work was queued, and the named browser session was closed.

The combined checkout passed the full offline Go suite and `go vet ./...` after the stylesheet fix.
Focused race checks passed in flow and web with the pinned compiler image and the offline audio image.
The first web race run exceeded five minutes in the 1,000-track capacity case; that case passed with a longer deadline.
The separate web run checked 17 artist, credit and initial-form tests without repeating the passed flow checks.

NOT CHECKED: Live-provider, real-media, screen-reader, player and production acceptance for these corrections.
The application cannot establish evidence truth or exclude another source writer after the final synchronous hash check.
