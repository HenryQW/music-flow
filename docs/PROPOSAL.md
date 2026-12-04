# Music Flow: permanent music processing

Status: The user approved implementation in the private `HenryQW/music-flow` repository. The reviewed design remains the product specification. Unverified capabilities still need their entry checks before integration or production acceptance. Definitions are in [GLOSSARY.md](GLOSSARY.md).

## Goal and constraints

Build the smallest maintainable service that turns completed Lidarr imports into permanent, tagged mobile copies for Plex. Support Mandopop, Japanese and Western catalogues, including classical music from any region. Keep originals and seeding files unchanged. Deploy one Docker container. Use a basic web interface. Do not use C# or .NET. Do not retain Python unless a required capability has no suitable non-Python implementation.

Downloading and initial importing remain the responsibility of qBittorrent, Prowlarr and Lidarr. This service starts after import; it is not another downloader or music player.

```text
qBittorrent -> Lidarr -> read-only source library
  -> identify recording and release -> resolve metadata
  -> transcode into staging -> write tags, artwork and lyrics
  -> validate -> publish permanent copies -> Plex
```

## Repository and Docker deployment

The Go service must have its own Git repository, separate from `Server-Configs`. Its repository owns the application source, tests, documentation, root `Dockerfile` and `.dockerignore`. The Dockerfile must build the service image from that repository alone. Package the application and its required runtime tools in one image; do not depend on host-installed binaries.

Exclude credentials, runtime databases, media and the legacy source export from the image. Keep persistent application state and music files in mounted storage, outside the image. Document how to build and run the container.

`Server-Configs` owns only this service's deployment configuration: Compose, `stack.env.example` and deployment notes. It must reference an explicit image version. Runtime secrets stay outside Git, in the deployment environment. Image publication and deployment require separate authorization.

The service repository is [HenryQW/music-flow](https://github.com/HenryQW/music-flow), which is private. Its Dockerfile belongs at the repository root. The legacy source export remains outside this repository and is not part of the new service.

## Recommended stack

| Part | Choice and reason |
| --- | --- |
| Application | Go, using its standard library for the web server, provider requests and child-process control. |
| Web interface | Go's `html/template`, Bootstrap for styled components, and htmx for partial-page updates. The user approved this stack. Serve pinned assets locally, with no separate frontend server or Node build. Follow [DESIGN.md](DESIGN.md). |
| State | SQLite, an embedded database, with one Go driver. Store settings, job state, accepted matches, provider cache and output ownership. No separate database server or large data-mapping framework. |
| Worker | A worker in the same application process. Persist jobs before processing; the database, not an in-memory queue, owns job state. No Redis, Celery or external scheduler. |
| Audio | FFmpeg for encoding and ffprobe for inspecting output. Package reviewed versions in the image instead of relying on host binaries. |
| Tags | `go.senan.xyz/taglib`, a Go library that embeds TagLib as WebAssembly, a portable executable format. It supports tag and artwork reads/writes without a native C/C++ binding toolchain for normal builds. Pin its version and verify each output format with real files before acceptance. |
| Identification | FFmpeg's Chromaprint muxer extracts audio fingerprints from a private source copy, with input limited to local files in the scanned formats; Chromaprint's `fpcalc` executable has no such input limit. AcoustID, a recording-identification service, resolves those fingerprints where coverage exists. No Python wrapper is required. |

Go is selected for a small application with standard-library networking, templates and process control. The tag library is not a metadata provider. QQ Music supports candidate search, reviewed title and artist selection, and operator-supplied licensed lyrics. See [selected candidate review](QQ-MUSIC-PLAN.md#selected-candidate-review). NetEase is deferred to a future release. Network requests and FFmpeg are likely to dominate processing time. Measure complete jobs before adding complexity.

Before accepting the Go tag library, test Chinese text, multiple artists, disc/track numbers, artwork, lyrics and existing identifiers across `.m4a`, `.mp3` and `.flac`. Confirm tag writes preserve the encoded audio. The upstream library documents these broad capabilities, but our exact file and Plex compatibility tests have not run.

## Required first-release features

| Feature | Required behavior |
| --- | --- |
| Completed-import intake | Accept Lidarr import-completion notifications and reconcile the input directory periodically. Initially scan existing imports without processing; show files and output settings for one approval. After approval, process existing and future imports automatically. Directory events alone do not establish completion. |
| Recording identification | Preserve the intended imported release and track order unless the user approves a correction. Read identifiers, tags and duration; use audio fingerprints when identity is missing or conflicting. A recording match does not establish the album edition. |
| Multiple metadata providers | Configure source priority on the settings page. After identity checks, use the highest-priority eligible descriptive value. Accepted identifiers and track order are outside provider priority. Lower sources fill gaps. Record selected sources and lookup failures separately. |
| Matching and review | Compare artist, recording, duration, album edition, disc and track order. Publish verified tracks independently while problem tracks wait for review. Show incomplete releases clearly. Review supports selecting a candidate, approving existing metadata, correcting core tags and skipping a track. Missing identifiers plus no fingerprint result require review, even when names, order and durations agree. No general-purpose bulk tag editor. Conflicting provider results must not silently change the imported release. |
| Configurable conversion | Select output format, bitrate, sample rate and channel policy from validated profiles. Start with AAC-LC, Advanced Audio Coding Low Complexity, in `.m4a`, and MP3, a widely supported lossy audio format. Add other formats only after their tagging and playback tests pass. |
| Complete output metadata | Require title, track artist, album, album artist and disc/track position. Embed verified identifiers and available metadata. Missing artwork, lyrics, genre or release date produces a warning, not a publication block. Prefer eligible timed lyrics over higher-priority plain lyrics. Rank sources within the timed candidates first; use plain candidates only when no timed candidate is eligible. Publish one matching `.lrc` file, or one `.txt` file for plain lyrics. Embed plain text from that same lyric selection. Do not invent missing information. |
| Permanent output | Write to a configurable output root. Stage files outside the Plex-visible directory, validate them, then publish with same-filesystem atomic operations. Detect path collisions and preserve unrelated files. |
| Restart-safe automation | Skip unchanged completed work. Recover interrupted jobs and retry transient failures with limits. Source upgrades trigger rebuilding. Automatic upgrades and ordinary explicit rebuilds reuse approved metadata; metadata refresh is a separate explicit choice. Manual corrections and skips persist. Retain the previous published copy until its replacement passes validation. Expose pause, retry, cancel, rebuild and metadata-refresh controls. |
| Basic web interface | Three pages: jobs, match review and settings. Show errors, missing optional metadata, provider availability and processing progress. Include authentication and accessible forms. |

### Delivered reviewed initial-library processing

A complete first-approval review is a saved, unapproved review of one exact source version. Each track must explicitly save its core values and manual provenance, identity evidence, identifier and optional-tag decisions and evidence, provider-check and fingerprint retention choices, output profile, and completed-import confirmation. Existing separately reviewed title, artist, lyric, relationship, release-value and instrumental decisions remain separate. The save validates the normal approval rules, but changes no approval, queue or output. Any later saved track decision invalidates this complete review.

A reviewed initial-library selection is an exact saved set of 1–1,000 such reviews. Both current and resulting saved jobs must fit the same limits, including unselected and earlier-approved tracks: at most 1,000 records, 8,388,608 encoded bytes in total and 524,288 bytes per record. Composer records referenced by the prepared track or selected jobs have a separate initial-only limit of 8,388,608 encoded bytes in total and 1,048,576 bytes per record. Each release counts once, including unaccepted records, before any composer record is decoded. A frozen preview must contain at most 1,000 members and fit within 25,165,824 encoded bytes. Current jobs are checked before any saved preview is decoded. One initial-library request holds admission until its response ends; concurrent requests receive a small busy response. Capacity refusals retain escaped submitted fields without loading Review or release values, and keep any saved preview durable. The guarded private probe approved three synthetic 1,000-track selections and refused two whose resulting saves would exceed these unchanged limits. This is conditional capacity, not a guarantee for general 1,000-track libraries. A smaller selection or individual approvals may be necessary. Ordinary edits, discovery and publication may later exceed the initial-only limits. It is limited to never-approved tracks without output, source links, pending work or earlier processing attempts. A compact preview summary keeps every exact member, source path, revision, source version, title and profile. An authenticated ordinary detail link, bound to the immutable preview number and fixed stored member index, shows the complete saved outgoing metadata, mapped values and evidence. Old links never open a newer selection. Unresolved, skipped and unselected tracks remain separate. The frozen count and any blocking warning appear before the lists; a changed current revision is not labelled as selected. Current and preview-time discovery status remain visible; a successful traversal never proves completed import. New arrivals do not join a saved selection.

Opening the saved preview checks current saved members, source order and release membership, but does not read source files or construct new approvals. The page states this limit. The final **Approve exact selection and queue** action covers every frozen member and its linked details. It rechecks actual sources, revisions, saved decisions, source order and all ordinary identity and approval constraints. It checks the complete proposed set for shared release credits, distinct positions, totals, verified release identifiers and the unassociated-folder guard. Only existing approved members can supply accepted release values; a prepared or previewed member has no such authority. A stale member or changed release membership refuses the whole selection. No selected member is silently omitted. Approvals, queued states, History and preview consumption commit together; any conflict or write failure changes none of them.

The existing worker then stages, validates and publishes each track independently. Pause, restart, collision and source-integrity rules stay unchanged. Source hashing remains synchronous. Summary and detail still decode and validate the complete bounded stored preview; compact rendering does not reduce that work. Preview and apply errors retain escaped request values without rendering stored evidence or restoring consent. A large member can still produce a large detail response. Browser memory, layout, review usability and production acceptance remain unverified. This delivers reviewed initial-library processing only, not automatic identity matching, automatic future imports or inferred completed import. The broader first-release intake requirement remains open. See [operation and limits](OPERATIONS.md#reviewed-initial-library-processing).

### Automatic retry scope and known gap

Approved publication jobs can retry only a single wrapped `ESTALE` operating-system error, which means a stale file handle. The saved queue allows three automatic retries, after 5, 15 and 30 seconds. Count, due time, bounded cause and History commit together. Ready jobs should continue while another job waits. The current journal guard blocks other publications when a delayed job has a pending journal. Restart keeps the wait and budget; pause prevents starts. Safety holds, mixed errors, provider failures, generic technical failures and database save failures do not qualify. Exhaustion leaves Failed with the cause and a checked manual retry action.

Each new explicit approval, checked retry, rebuild or approved refresh starts a new budget. Release corrections clear the old budget without changing which members may queue. Cancel clears the budget and keeps its source-bound skip; a pending journal cannot be cancelled. Journal retries use the existing identifier and file-set recovery checks, without another encode or deletion of evidence. This does not establish live filesystem, power-loss or first-release acceptance. See [the retry limits](OPERATIONS.md#automatic-publication-retries).

### Unrecognized identifier limits

An explicit per-track optional-tag decision can designate an otherwise unrecognized exact raw key as an identifier or uncertain. The whole tag is omitted unless its exact outgoing values are verified with written evidence; uncertain tags are always omitted. Imported and saved values never change. Review shows the outgoing saved snapshot beside the current source. Same-identity rebuilds and links keep applicable decisions, changed values cannot inherit verification, and another identity starts without them.

Qualified lyric-content keys remain content even when their description ends in `ID` or `FINGERPRINT`; they cannot use identifier/uncertain designation. New approvals record the content-aware policy. Older approvals that could have omitted this content, or that saved a contradictory designation or verification, require manual review and remain held before publication changes files. A protected read-only preview shows all saved lyric content and old decisions. With no pending journal or queued/active work, a separate confirmation can preserve all displayed saved content in future validated copies. It checks the exact preview, revision, actual current scanned source and owned output, and refuses a conflicting saved instrumental decision. It applies only to the earlier saved approval, including during changed-source or linked Review with no recorded approved source hash, or an existing different-identity review. It never approves the current source, infers identity or changes `ApprovedSourceHash`. Current review data and different-identity drafts are not merged into the earlier approval; separate identity, completed-import consent and source approval remain required. It changes only `LyricContentProtected` and removes conflicting lyric-content identifier decisions, retaining the exact raw pre-action job, scope, current and approved source hashes, previous evidence and consent in a durable record with atomic History. For a linked track, preview leaves cancellation eligibility unchanged, but confirmation is a later decision and closes any remaining link-cancellation window. The preview warns before consent and links to the existing cancellation checks without promising availability. Link ancestry and the replaced job stay unchanged. Unknown saved fields, all other decisions, metadata, job state and files stay; nothing is queued. Canonical lyrics and the sidecar are not selected from qualified content. There is no omission choice or automatic migration. Content previously omitted may appear only after a separate retry or rebuild passes validation. The existing non-lyric identifier and fingerprint safeguards remain unchanged.

A separate audited withdrawal on that preview can remove an earlier saved instrumental decision only when it conflicts with actual saved lyric content and the saved lyric policy. It requires its own unchecked consent, exact full-record preview/revision, current source and output integrity, and no pending or busy/replaced work. It may act during changed-source or linked review, with no approved source hash or owned output, but approves nothing. It removes only the instrumental decision and stale lyric refresh and advances the revision. Exact raw pre-action job and old evidence, including unknown fields, source versions, scope, consent/time and cancellation consequence commit with generic History. Policy and current review stay unchanged; no file or queue changes. Preview and failure keep cancellation eligibility; successful withdrawal closes any remaining linked-track window, with a warning before consent. Policy confirmation then requires a fresh preview and separate consent. Identity, completed-import and source approval stay separate. Verification-only evidence without saved lyric content needs no withdrawal. Ordinary published-status withdrawal directs these specific conflicts to the audited action; general verification and unrelated status changes keep their safeguards. Pending/changed-source/exchanged/uncertain journals and other instrumental inconsistencies remain outside this action. See [audited withdrawal](OPERATIONS.md#withdraw-a-conflicting-saved-instrumental-decision).

Unrecognized fields may contain identifiers. There is no exhaustive semantic detection or automatic classification of generic addresses, rights information or free text. Without an explicit decision, existing approvals keep their present behavior. Required fields, lyrics, fingerprints and known rights fields cannot use this whole-tag action. Refuse unsafe mixed-field operations rather than remove required rights information or break lyric-sidecar consistency; there is no general tag editor or mixed-field splitter.

Publication read-back and recovery apply the same decisions. Journal evidence and output bytes are never rewritten or deleted to force recovery. A separate, consented action may archive the complete pre-action job and clear only its active journal when the entire old/new file set is observed in its unused arrangement, with matching approved source bytes and either a current prohibited staged tag or a saved lyric-policy conflict. It keeps the job held and queues nothing. For a lyric-policy conflict, it leaves the approval and publication guard unchanged; later policy confirmation and retry must create a fresh stage. It never makes an old stage safe by changing policy while its journal is active. These checks establish current arrangement, not history; they require no other filesystem writers. Any observed partial exchange or uncertain case is refused. A separate checked retry may build a fresh copy through normal validation; archived stages remain private and are never cleaned automatically. Saving a decision changes no existing file, and older copies, including bytes exchanged before an interrupted job was held, may still contain identifiers. See [the decision and recovery rules](OPERATIONS.md#unrecognized-optional-tag-decisions).

### Provider scope

**Public iTunes Search and QQ Music are required first-release providers**, not optional additions. NetEase Cloud Music is deferred to a future release; it does not block first-release acceptance. Mandopop coverage must not depend on MusicBrainz alone. MusicBrainz, a recording and release catalogue, is the main structured reference for identity and classical credits. Cover Art Archive supplies release-linked artwork. Kuwo and Migu are later fallback candidates. Kugou is excluded from the replacement service.

The source export contains QQ search and lyric code in `applications/task/services/qm.py` and NetEase search and lyric code in `applications/task/services/music_resource.py`. These are implementation references, not evidence that the current endpoints work. Leave the legacy Kugou source unchanged during planning; do not port it or retain its JavaScript signing dependency.

Verify search, matching, available metadata, artwork and lyrics from the deployed network for each required provider. Check access requirements and rate limits. Do not claim multi-channel fallback until independent providers pass matching tests. Support Simplified and Traditional search variants. Convert only text known to be Chinese to Simplified Chinese after matching, while retaining original provider text for review. Preserve Japanese text, including its Chinese-origin characters, and other languages unchanged. If the text language is uncertain, preserve it rather than guess. Provider country or shared characters alone do not establish text language. Do not translate foreign names. Character conversion must not select an album edition or change identifiers.

Do not query every provider for every field on every track. First establish the recording and release; then select fields in source-priority order. Query lower-priority sources only when needed, not merely to discover competing values. Cache results, respect provider limits and show provider failures. Optional missing lyrics or artwork can be reported without blocking publication; uncertain recording identity must block it.

### Delivered published title and artist correction

A published track with approval of its current source can receive a direct manual correction of title, ordered track artists, or both. Exact saved and proposed values are shown separately. Each field needs an independent selection; written original-credit evidence, confirmation of unchanged recording and exact edition, and separate correction consent are required. Invalid, empty or unchanged selected values, stale revision, absent source approval, busy or pending work, and changed or missing source/output are refused. No provider request or metadata inference is added.

Only selected fields change in a copy of the saved approval. Their provenance becomes manual; all other metadata, identity evidence, identifiers, roles, lyrics, instrumental status, release membership, profile, ownership and filename stem remain. Latest exact correction evidence is saved per field, separate from the identity approval note. It commits with the queued replacement and generic History; actionable refresh previews are retired. Old output stays until normal validated replacement. Restart, rebuild and same-identity upgrades/links keep the evidence source version. Link cancellation restores the earlier boundaries. Different-identity approval inherits no earlier correction evidence, including for explicitly carried manual values. Historical provider identity decisions remain, but cannot authorize refresh of a manual title. This is not a general tag editor or complete provider-priority feature. See [operation and limits](OPERATIONS.md#published-title-and-artist-correction).

### Delivered published manual genre correction

A separate protected form corrects only canonical `GENRE` on one published current-source approval.
Independent descriptive rationale, explicit field selection, unchanged-identity confirmation and queued-replacement consent remain separate from original-credit evidence.
The scalar explicitly replaces the complete ordered genre set through the existing direct-correction transaction and normal validated publication.
It grants no classification, role, artist mapping or provider authority, including for `Classical`.
No bulk correction, deletion or complete genre priority is added. Separately consented first-approval manual, selected-song iTunes and recording-genre MusicBrainz reviews are available. The MusicBrainz review retains the observed association, identity and separate priority decision; it grants no processing approval. A separately consented Chinese conversion can use the winning reviewed iTunes or MusicBrainz genre, a reviewed manual genre, or one independently reviewed imported genre value. It retains the original review evidence and does not approve processing.
See [the exact boundaries, lifecycle and remaining acceptance gates](GENRE-CORRECTION.md).

### Delivered published Chinese genre conversion

A separate preview converts one selected Traditional Chinese value in the approved ordered genre set.
Written language evidence and confirmation are separate from unchanged-identity and queued-replacement consent.
The decision retains the original values, earlier correction, field source and converter identity.
Other genre values keep their order; no classification, identity or provider authority is granted.
See [the conversion boundaries and synthetic checks](GENRE-CORRECTION.md#published-chinese-genre-conversion).

### Delivered first-approval release-value reuse

Release-value reuse is an explicit, unapproved choice of current accepted album or album-artist values from another member of the same associated release. It is offered only in Review with no saved approval or pending work. At least one approved member must supply the values, and all approved members must agree exactly. The comparison shows imported values, saved manual drafts, current accepted values, supplying member revisions and saved field-source labels. Correction history has no historical values; it is not used to reconstruct them.

Each field starts unchecked. Separate consent saves only the selected values and valid review edits, with their exact source and release authority. A conflicting manual draft must be resolved explicitly in normal Review; it is never overwritten. Discard permits a new choice. Final approval rechecks membership, supplying revisions, current accepted values and actual source bytes; stale choices are refused, not replaced with newer values. All identity, completed-import, profile and identifier gates remain separate. No provider request, automatic approval, other-member change or file operation is added. See [the scoped rules and limits](OPERATIONS.md#reuse-accepted-release-values).

### Delivered first-approval edition-only reuse

VERIFIED: An already joined, never-approved Review member can separately reuse complete edition inventory from independently eligible current-source approved suppliers.
Both approval paths reconstruct this bounded decision and retain full original supplier evidence with separate source-bound recipient applicability consent.
The decision creates no recipient recording identity, provider lookup, field authority, identifier verification, membership, completed-import consent or processing approval.
Existing identity, original-credit, classification and publication gates remain separate.
Conflicting or changed eligible peers, source bytes, membership or saved evidence block approval.
See [the contract, lifecycle, limits and focused validation](EDITION-REUSE.md).

### Delivered recording discovery only

First-approval and explicitly different-identity Review can request one bounded MusicBrainz recording search using literal title and artist text.
Results remain unapproved discovery evidence, separate from identifier checks and original-credit decisions.
Discovery does not accept identity, infer an edition, verify identifiers or apply metadata.
Separate explicit recording selection and manual-release inspection now supply unapproved observations only.
They retain all supported positions and highlight every recording reference without selecting a release track.
New successful inspections also retain the bounded original release response. Older inspections remain readable without it.
A separate [unapproved identity draft](RECORDING-IDENTITY.md) requires independent recording and actual-edition inventory evidence with separate consents.
It binds one exact saved occurrence and current source, permits missing imported identifiers, and grants no metadata or processing authority.
Both processing approval paths now revalidate this exact draft and retain complete accepted identity evidence atomically with approval, queue state and History.
Invalid drafts refuse approval until review or explicit discard.
Identity evidence grants no title, artist, original-credit, relationship-field, classical mapping or outgoing identifier permission.
Same-identity upgrades and links keep the original evidence version without approving a new source.
Draft save and discard change no files or queue.
Automatic matching and future-import approval remain open.
See [search evidence](RECORDING-SEARCH.md) and [selection/inspection rules](RECORDING-INSPECTION.md).

### Conditional first-approval title from a saved recording draft

A never-approved track can separately choose the exact release-track title from its saved recording identity draft.
Independent written original-title evidence and separate unchecked consent are required.
The choice remains conditional and unapproved; it creates no identity-acceptance state or processing approval.
Both processing approval paths revalidate the complete prospective identity reference and exact saved occurrence, including nonwinning choices.
Manual corrections, including equal text, and iTunes priority remain unchanged.
Optional identifier-check failures and recording-search outcomes stay separate from successful saved inspection evidence.
Identity discard, reselection, new inspection attempts and successful replacement search lists retire the dependent title choice.
An old displayed resolution stays unchanged until explicit resolution; stale resolution blocks final approval.
Empty or failed searches retain the original title consent.
No identifier is generated, and identity alone grants no title or other field authority.
Shared relationship, classification, release-layout and classical-mapping gates remain unchanged.
Published exact-source consumers recognize this origin separately; historical evidence cannot authorize another source.
See [the bounded contract and evidence](FIRST-TITLE-CHOICE.md).

### First-approval relationship observation only

A never-approved track can explicitly request a relationship observation from its separately saved exact recording identity draft.
The complete fresh supported inventory must agree before the exact recording request.
The saved result retains all supported positions, supplied durations, the exact returned recording identifier and complete supported relationships.
This separate sibling observation grants no field or credit consent, title, metadata, identifiers, processing, queue or shared authority.
It is not enrichment and never enters relationship selections or accepted provenance.
Existing title-backed first/different-identity routes remain unchanged.
See [binding, lifecycle, ordinary forms and unchanged limits](RECORDING-RELATIONSHIPS.md).

### First-approval exact release-track artist-credit observation

VERIFIED: A never-approved track can explicitly request fresh exact release-track artist-credit evidence from its separately saved recording identity draft.
The complete fresh supported inventory and durations must agree before the observation can save.
Ordered credited names, exact join phrases and nested artist identifiers remain bounded UNAPPROVED evidence for one exact occurrence.
Missing, null and empty credit remain separate from provider failures.
MusicBrainz classical track credits may name composers; this observation grants no performer, role or `ARTIST` authority.
It grants no metadata, identifier, identity, completed-import, queue or processing authority.
Recording and release credits are never substitutes, and flattened identity-inspection credits supply no role proof.
Existing lifecycle, source/output checks, protected forms, atomic History and first-only gates remain unchanged.
NOT CHECKED: Browser, independent review, live catalogue, player and production acceptance for this slice.
See [exact scope, limits and remaining gaps](TRACK-CREDIT.md).

### Separately reviewed first-approval track artists

A saved exact track-credit observation can support one complete ordered artist choice before the first approval.
Independent written exact-edition original/performance-credit evidence, artist consent and separate representation consent remain mandatory.
A third independent unchecked consent must establish applicability of the non-classical track-artist rule to this recording and exact edition.
Separate written applicability evidence must identify every displayed name as an applicable performing artist, not merely a composer.
Absence of an accepted classical mapping establishes no applicability.
Classical or uncertain cases cannot use this path; unresolved classification drafts also block it.
The assertion grants no accepted release classification or performer-role authority.
Each outgoing `ARTIST` value contains one exact observed credited name; join phrases remain evidence only.
Padded or invalid names, repeated names or artist identifiers and nonempty final join phrases cannot supply values.
Competing classical mappings, accepted Classical edition authority and raw artist aliases also block this choice.
No name, join phrase or nested identifier establishes a performer, role, identity, identifier or completed import.

One artist-specific saved resolution compares independently eligible MusicBrainz and iTunes choices in the displayed Settings order.
Manual drafts stay first, including equal text; exact ordered imported artists supply fallback.
Attempt, credit presence, failure and eligibility remain separate, including nonwinning outcomes.
Changed settings or evidence never silently replace the displayed proposal; explicit resolution must precede either final approval.
Both approvals reconstruct every saved conditional choice, full identity and complete observation before atomic field promotion and History.
Complete original evidence and all three exact consent times survive restart and confirmed same-identity changes without granting another source approval.
Older unapproved choices without applicability evidence and consent require explicit discard and fresh review.
Earlier saved approvals remain unchanged.
Different-identity iTunes review and existing named published refresh actions retain their earlier scope.
A separate [published artist-priority refresh](PUBLISHED-ARTIST-PRIORITY.md) requires complete independent artist authority for the exact current source.
Historical evidence from earlier source versions cannot authorize its lookups.
See [bindings, lifecycle, limits and acceptance gaps](TRACK-CREDIT.md#separately-reviewed-first-approval-track-artists).

### Separately consented first-approval relationship fields

A successful recording-identity-backed observation can support independently selected Composer, Conductor and Work values before the first processing approval.
Each selected key needs independent written original-credit evidence and separate unchecked consent.
Identity, title, matching text and observation consent alone never authorize a field.
Both processing paths reconstruct the full identity, raw observation and exact field choice, including original consent times.
They promote selected values and origin-specific provenance atomically with ordinary identity approval, queue state and History.
Manual/designated fields, classical mapping and competing legacy choices remain protected, including equal text.
No provider request, automatic choice, title, artist, edition, identifier or shared identity authority is added.
See [the exact conditional scope, lifecycle, limits and remaining gates](CONDITIONAL-RELATIONSHIPS.md).

### Source priority

Use one editable global source order, as confirmed by the user. Start with iTunes, MusicBrainz, QQ Music, Cover Art Archive and LRCLIB, a plain and timed lyrics catalogue. The existing saved order also includes a deferred, unconnected NetEase entry; preserve saved settings until a safe migration is designed. Apply identity, original-credit, language, edition and timed-lyrics rules before ranking. Provide accessible drag-and-drop ordering with keyboard support and an ordinary-form fallback. Skip sources that do not supply the requested field. Add other providers only after their scope is approved.

- Establish identity before priority. Release, recording and release-track identifiers, disc/track positions and totals come only from accepted identity evidence. Provider priority cannot change them or select another performance or edition. Keep provider-specific identifiers separate.
- Separate recording-level enrichment from edition-specific data. Matching lyrics do not require the same physical edition. Dates and artwork require the exact imported edition. Keep existing verified values; otherwise warn about missing optional fields. Do not borrow these values from a related digital edition.
- Tracklists, durations, barcodes and catalogue links are evidence, not proof of an exact edition or performance. Skip ineligible provider candidates. A failed enrichment match does not itself invalidate an accepted import; contradictory identity evidence requires review.
- Select each descriptive field from the highest-ranked eligible source with a valid, non-empty value. Lower sources fill gaps. Keep verified input values when no eligible provider supplies a replacement. Compare equivalent fields only; preserve separate composer, conductor and performer roles.
- Resolve release-shared fields once and use them consistently for independently published tracks. Store accepted values and provenance as a metadata snapshot, meaning a saved selection for the accepted identity. Do not require one provider for all fields or all track titles. Do not impose a global artist-name rewrite without approval.
- Manual corrections and skips persist until the user changes them. Apply corrections again when the recording and edition remain unchanged. A changed recording or edition requires review before carrying corrections or skips forward.
- Each song has independent lock and matching settings for each metadata field. Lock preserves its value during external updates. Explicit manual corrections keep the lock. Exclude omits the field from matching. A provider that requires an excluded field cannot run that search. Identity approval still requires its usual evidence.
- With unchanged identity, automatic audio upgrades and ordinary explicit rebuilds reuse approved metadata. A separate explicit metadata refresh uses current provider settings while preserving manual corrections. Preview changed values and apply them only after user approval. Show every affected track when shared release fields change. Provider failure must not erase known valid values.
- Record selected-field provenance alongside provider-attempt outcomes, including failure, no eligible match and no query. A selected fallback value must not hide a failed higher-priority lookup. Initial publication can proceed with warnings after enrichment retries fail, but only with verified identity and all required core tags.
- Source-priority changes do not automatically alter published copies. Apply them to existing metadata only through explicit refresh. Keep shared release fields consistent when later tracks arrive.

Current implementation coverage is narrower than the complete rule above:

| Field | Eligible ranking and limits |
| --- | --- |
| Title and track artist | Independently reviewed iTunes, MusicBrainz and QQ Music candidates use the saved order. Manual edits remain first. Published refresh has separate, narrower authority. |
| Album and album artist | Reviewed iTunes and MusicBrainz edition-bound values use the order in their existing review and refresh paths. Shared-release and manual-correction guards still apply. |
| Genre | Reviewed manual, iTunes and MusicBrainz choices use the existing first-approval resolution. Complete published provider refresh remains open. |
| Date | Reviewed manual, iTunes and MusicBrainz dates use the existing first-approval resolution. Published MusicBrainz date observation and correction remain separate. |
| Lyrics | Independently reviewed QQ Music and LRCLIB candidates can coexist. Timed candidates rank before plain candidates; the saved source order ranks equal types. Local lyric choices stay explicit. Rights, identity, locks and imported-content checks still apply. Ordinary and initial-library approval use the same resolution. Published refresh requires retained LRCLIB authority, previews the ranked text, and separately approves it. |
| Artwork | The reviewed Cover Art Archive image has exact-edition and rights gates. There is no second eligible provider image to rank in this checkout. |
| Identifiers, positions and relationships | These use identity or independent role decisions, not descriptive provider ranking. Other providers and fields remain unimplemented. |

A source-order change never changes an approved lyric by itself. Refresh retains the ranked source, order, LRCLIB response digest and reviewed alternatives. A changed text queues validated replacement; an unchanged text updates evidence without replacing the audio. A changed source cannot reuse old source-bound lyric authority for a new provider request. Live provider rights, catalogue coverage and player acceptance remain open.

The delivered title priority is bounded to `TITLE`; the separate first-approval artist resolution below also uses Settings. Separate written, consented reviews make an existing iTunes candidate or MusicBrainz release-track title eligible. iTunes must identify the same recording/performance and original title credit, including the imported-edition title for instrumentals; it does not establish an exact storefront edition. Both durations must be known and within 3 seconds, and no known identity or position contradiction is allowed. MusicBrainz keeps its existing exact-edition gate. The saved global order resolves eligible titles, with manual corrections first. Review saves the exact displayed order, proposal, source decisions and separate attempt outcomes. Changed Settings cannot silently change a draft: approval refuses a stale order until explicit resolution. Restart, rebuild and confirmed same-identity source changes retain the approved snapshot; link cancellation restores the prior draft. Separately reviewed first-approval genre and date decisions also use this order. Complete provider priority remains unimplemented. See [title priority](OPERATIONS.md#first-approval-title-priority).

A separate first-approval iTunes track-artist decision now uses the selected candidate only after written evidence and confirmation of the same recording/performance and documented original track-artist credit. Candidate choice, title consent, identifier review and equal text do not grant artist eligibility or provenance. The decision binds the exact candidate and source version, checks unique track, positions, known duration within 3 seconds and known contradictions, and requires neither a valid/reviewed title nor a MusicBrainz request. Manual corrections stay first, including equal text; imported fallback and required-artist validation remain. Approved decisions survive restart, rebuild and confirmed same-identity upgrades/links; different identities start without them, and link cancellation restores the exact earlier draft. This iTunes decision supplies no role inference, composer-as-performer mapping or text conversion. Separate first-approval artist resolution now uses Settings. Historical approvals are not migrated or retagged. Their iTunes artists need a separately evidenced refresh to gain new artist consent, even with equal text; title consent never authorizes this. See [artist review](OPERATIONS.md#itunes-original-track-artist-review).

A separate first-approval MusicBrainz album-title review can use the title from an inspected exact edition. It requires a saved recording and edition identity draft, written original-title and non-mixed-release evidence, and two separate consents. A new release inspection retires the identity draft and its conditional album-title choice. Manual album corrections stay first. Mixed-language releases retain their imported album and album-artist values. Shared release consistency, import completion and processing approval remain separate checks. The approved decision retains its source-bound original evidence; it does not authorize an identifier, another metadata field or another source version.

A separate first-approval MusicBrainz album-artist review can use the complete ordered release credit from the same inspection. It requires an exact identity draft and independent written evidence for the original credit, non-mixed language and the non-classical rule. Three separate consents retain those decisions without classifying the release or authorizing processing. Manual corrections stay first, and shared-release consistency remains required. Reinspection clears the conditional choice before the request, even if the request fails. See [recording inspection](RECORDING-INSPECTION.md#observation-rules).

A separate first-approval iTunes album-artist review can use the collection wrapper's artist as one opaque value after an independent digital-edition decision. Written original-credit, non-mixed-release and non-classical applicability evidence need three separate consents. Manual corrections stay first. The saved source order resolves independently reviewed iTunes and MusicBrainz choices; changes need explicit resolution. This decision does not authorize processing or classify the release. Shared-release checks remain separate. See [recording inspection](RECORDING-INSPECTION.md).

A first-approval MusicBrainz release-date review can use an unambiguous date from the inspected exact edition, including when the source has an imported `DATE`. It retains the original precision and requires independent written evidence and consent. Processing approval stays separate. A nonempty reviewed date must agree with the resulting release or folder.

A separate first-approval manual date review can replace the imported `DATE` with one validated date. It retains the original ordered values, source version and written edition evidence. Identity and release membership changes that would clear the decision require its separate discard first. Linking also requires separate discard before the published date can carry forward. Processing approval stays separate. A separately consented release-wide correction previews approved members and preserves earlier date evidence. See [date review and validation limits](RECORDING-INSPECTION.md).

A separately consented [MusicBrainz date observation](DATE-OBSERVATION.md) retains native responses and earlier successful observations for an associated release. It binds the accepted edition, members, sources and approved outputs. A separate preview and consent can apply a retained date to eligible approved members. Changed published members are queued for validated replacement; unapproved members remain unchanged. Neither decision grants identity or import approval.

A separate [MusicBrainz album refresh](ALBUM-REFRESH.md) requests the accepted edition's title and checks the complete fresh layout. Original-title and non-mixed-language evidence, their consents, and application consent remain separate. The preview protects manual and earlier reviewed values. Application saves the decision and member updates together and queues changed published members for validated replacement.

A separate [iTunes album refresh](ALBUM-REFRESH.md#itunes-album-title) requires a current-source accepted digital edition for each approved member and iTunes ahead of MusicBrainz in the source order. It compares the complete native collection response, allowing only the album title to change. Original-title and non-mixed-language evidence, their consents, and application consent remain separate. Manual and earlier reviewed values stay protected.

A separate [iTunes album fallback](ALBUM-REFRESH.md#itunes-album-fallback) applies the accepted iTunes edition title only when the latest MusicBrainz request found no title on the complete accepted layout. The saved order must rank MusicBrainz ahead of iTunes among providers with eligible edition-bound album evidence. It replaces only imported values and keeps the same separate evidence and consents. The decision references both the MusicBrainz request and the native iTunes response.

A separate MusicBrainz album-artist review can use that retained release observation. Original-credit, non-mixed-language and non-classical evidence each need consent. Application needs separate consent and preserves protected manual or earlier reviewed credits. Each credited name becomes one ordered value; join phrases remain evidence.

A separately reviewed imported title, one value in an imported ordered track-artist credit, or one imported album title can use first-approval Simplified Chinese conversion. Each choice needs separate written original-credit and language evidence and consents. The album title also needs non-mixed-release evidence and consent. A separate review can convert one imported album-artist value. It needs independent original-credit, non-mixed and non-classical evidence and consents, plus separate language and conversion consent. Provider precedence, identity, import completion and processing remain separate. Retired decisions retain bounded, non-authoritative evidence. See [conversion scope and checks](LANGUAGE-CONVERSION.md).

A separately reviewed conditional MusicBrainz track title can use the same first-approval Simplified Chinese conversion. The exact recording identity, original-title evidence, language evidence and conversion consent remain separate. Removing the dependent identity also retires the unapproved conversion. Processing still needs separate consent. See [conversion scope and checks](LANGUAGE-CONVERSION.md).

A separately reviewed first-approval MusicBrainz album title or winning iTunes collection-wrapper title can also use Simplified Chinese conversion. The iTunes path requires its separately reviewed digital edition. The original title, its evidence and converter identity remain available, with separate language and conversion consent. A later identity change preserves prior decisions as history. See [conversion scope and checks](LANGUAGE-CONVERSION.md).

A separately reviewed first-approval iTunes or MusicBrainz album-artist credit can also use one Simplified Chinese conversion. Language evidence and conversion consent remain separate from the existing credit, non-mixed and non-classical decisions. The iTunes wrapper artist remains one opaque value. The original credit, source and converter identity remain available; an identity change preserves earlier decisions as history. See [conversion scope and checks](LANGUAGE-CONVERSION.md).

The first-approval edition boundary is explicit: an iTunes candidate alone supplies storefront evidence. After a separate digital-edition decision, independent reviews can select the original collection-wrapper album title and its artist as one opaque value. Disc/track values and totals stay imported or explicitly corrected. Missing required fields block approval. Equal text does not grant provider provenance; candidate-equal corrections stay manual. Candidate changes and failed or incomplete lookups cannot replace the imported edition. Separate title and artist gates, including position checks, remain. Existing approvals and their provenance are not migrated; rebuilds and confirmed same-identity changes keep them. Different-identity review, link cancellation and release consistency keep their existing safeguards. Edition refresh remains unimplemented.

Published title priority refresh is bounded to `TITLE` from separately reviewed, saved iTunes and MusicBrainz title identities, or a separately accepted current-source recording identity for exact MusicBrainz lookup. The accepted-identity route revalidates the full fresh supported inventory and needs separate original-title evidence and consent. It snapshots the displayed current source order, queries eligible identities in order, and stops at the first eligible returned title, including unchanged text. It never searches for a new identity. Raw selected candidates, drafts and optional checks alone give no authority. Failed requests, ineligible results and unqueried sources remain distinct, including when a lower source supplies the title. MusicBrainz retains the exact release/release-track/recording tuple, complete unique structure, positions, totals and known duration within 3 seconds. iTunes retains the reviewed storefront, collection and unique track, unchanged positions/totals, known duration within 3 seconds and known-contradiction checks; it grants no edition-specific fields. New text requires fresh written original-credit evidence and consent, including the imported-edition title for instrumentals. Equal text grants no new provenance. Manual titles, historical `TitleResolution` identity outcomes and all unrelated fields stay unchanged. Application updates only the title and its current provenance and saves the priority/attempt record separately. Current source approval, actual source and owned-output checks, revision and order checks run before and after requests, after provider pacing and at application. Publication remains a separate validated replacement. Restart, rebuild and confirmed same-identity upgrades/links keep decisions; different identities do not inherit them. The existing named iTunes, MusicBrainz title and relationship actions remain separate. Complete field priority and other provider refresh remain unimplemented. See [published title priority refresh](OPERATIONS.md#published-title-priority-refresh).

A separate MusicBrainz relationship preview uses that same approved exact tuple or a separately accepted current-source recording identity. The accepted-identity route revalidates the full fresh supported inventory and still needs separate field evidence and consent. When an iTunes or manual title wins, it can instead use one complete, separately reviewed MusicBrainz identity outcome in the approved title resolution. The eligible label alone is insufficient: written evidence, consent time, exact tuple, complete positions/totals, known duration and available contradictions are checked independently. For this published refresh, drafts, optional identifiers and raw tags cannot supply authority. A broken winning MusicBrainz title decision cannot fall back to another outcome. This does not grant the named MusicBrainz title action or approve a returned title. The separate title-priority action can use the reviewed identity, but needs its own fresh title evidence and consent. Source approval, completed-import consent and safe publication remain separate. Later title changes do not rewrite the historical identity outcome. The page shows that saved identity separately; returned roles and work still need their own choices and consent. It offers complete direct unqualified composer credits from one directly performed work, direct unqualified conductor credits on the recording, and the exact title of one direct unqualified performed work. Each full role needs an independent choice, written original-credit evidence and consent. Missing, qualified, multiple-work and conflicting evidence never yields a partial role value. Explicitly designated identifier/uncertain tags and manual corrections are excluded. Work text has its own unchecked choice, written evidence, consent and saved provenance, separate from role decisions. Missing composer evidence does not block valid work text. Missing, multiple, qualified, invalid or conflicting work evidence offers nothing; a different relationship target credit is not guessed. Choosing `WORK` neither creates nor verifies a work identifier. It changes no title, artist, role, movement or other metadata. Existing approvals stay until explicit approval; old output stays until replacement validation. Restart, rebuild and confirmed same-identity upgrades/links retain work provenance; link cancellation restores the prior review, and different-identity approval clears it. Exact text and evidence are saved; no conversion, classification, artist mapping, parent-work traversal, movement inference or complete provider priority is implied. The title and iTunes actions remain separate. See [relationship scope and interface evidence](OPERATIONS.md#musicbrainz-relationship-refresh).

A separate unapproved relationship path is available in Review for a first approval or a changed source explicitly marked as a different recording or edition, with no pending work. Its authority is the current source's separately reviewed MusicBrainz title identity, with written identity/original-title evidence and consent time, not the winning title. An earlier approval, historical title outcomes, role/work decisions and old field-source labels cannot authorize or suppress new choices. The exact tuple, complete unique structure, agreeing positions/totals, known duration within 3 seconds, actual source bytes and known contradictions are checked. A genuine iTunes or manual title can win; raw tags, optional identifiers, candidate/eligible labels, matching text and unreviewed lookups give no authority. The existing paced client, two-job limit and parser supply a fresh direct relationship preview. Core review edits are saved and old previews/selections retired before requests; failures and late results cannot revive them. Composer, Conductor and Work have independent unchecked choices and separate written original-credit evidence and consent. Selection saves only source-bound unapproved fields and evidence. It changes no imported tag, approval, file or queue. Missing or ineligible fields do not erase imported values; corrections and identifier/uncertain fields remain protected. Work verifies no identifier. Separate final approval rechecks source, identity and field eligibility, applies only exact saved choices to a metadata copy, and promotes separate role/work evidence through existing validated publication. Other tags and identity, completed-import, release and profile checks remain. Source changes, a new identity decision, replacement of the title-identity consent and Skip clear relationship previews and choices; restart keeps valid drafts. Permitted link cancellation restores the exact prior review. Same-identity approved rebuilds/upgrades/links retain evidence. Different-identity approval clears earlier role/work authority and saves only the new independent selections; unselected fields keep the new source's imported values. The earlier published files stay unchanged until a validated replacement. Release-value reuse still requires no saved approval; instrumental drafts have their own source-bound review below. This adds no provider, relationship type, classification, movement, performer, Chinese conversion or album-credit mapping. Live/catalogue, content-use, browser/player and broader classical acceptance remain open. See [unapproved relationships](OPERATIONS.md#unapproved-relationships).

### Names and storefront selection

Prefer original credited song titles, even when their written language differs from the lyrics. Do not invent translations. Instrumental track titles use the imported edition. Preserve original credited track-artist names rather than localized or romanized alternatives; convert only text known to be Chinese. Mixed-language albums keep the imported edition's shared album title and album-artist credits, except for the explicit classical artist mapping below.

Use documented credits for the accepted release and recording as the original-credit reference. Catalogue credit records linked to that identity, or release material confirmed in review, can establish this reference. An unverified input tag or a higher source rank cannot establish it alone. Provider values must agree with the documented credit; verified Chinese script variants can represent the same credit. A romanized alias can help identify the artist without becoming the selected display name. If evidence for a required original credit is missing or conflicting, use review rather than rank to resolve it.

Original credits are a selection rule, not an instruction to freeze existing tags. Eligible provider values can correct inaccurate or localized input values. The user reports no existing manually reviewed file tags that need importing as overrides.

Choose storefront searches by language rather than a fixed regional restriction. The user prefers mainland China first for Simplified Chinese where the provider supports it; other regions remain eligible. Store selection does not establish recording identity, edition identity or the language of every returned field. Keep searches bounded and cached rather than searching every country for every track. When a trusted Apple collection link is available, use its identifier for native lookup. Apply the language-guided country order and retain the linked store as a fallback. Otherwise search by country using language and release evidence available before the query. Cache empty results and respect Apple's documented limit of about 20 calls per minute. A recording-level match must not prevent a known exact-edition lookup needed for another field.

VERIFIED: Review offers three explicitly selected search hints through the existing iTunes search flow.

| Hint | Exact storefront order | Reason |
| --- | --- | --- |
| Simplified Chinese | Mainland China (CN), Hong Kong (HK), Taiwan (TW) | Keep the existing mainland-first preference. |
| Traditional Chinese | Taiwan (TW), Hong Kong (HK), mainland China (CN) | The implementation puts relevant Traditional-script storefronts first. |
| Japanese | Japan (JP), United States (US), United Kingdom (GB) | Main chose Japan first and two existing wider storefronts as transparent fallbacks. |

These orders are search preferences, not claims about provider language or coverage.
Each hint continues only after a valid empty response and stops on candidates or failure.
Review shows every storefront outcome, including later stores not attempted.
The storefront hint preserves entered text apart from existing whitespace handling.
No hint translates, romanizes, generates variants, infers language or identity, grants field authority, or supplies consent.
Individual storefront choices, defaults and source priority stay unchanged.
NOT CHECKED: Full-suite, race, browser, live coverage and provider acceptance for the Japanese hint.
The Japanese order is Main's implementation choice, not a user preference or catalogue-coverage claim.
A separate Chinese search preview supports both script directions. It requires written language evidence for each selected field and separate consent before provider dispatch. It retains the original terms and selected row without granting identity, metadata or processing approval. Other conversion fields, providers and language plans, and trusted link associations remain open. See [the separately reviewed conversion scope](LANGUAGE-CONVERSION.md).

VERIFIED: A separate authenticated collection form observes candidates through the existing native Album lookup.
It accepts a canonical numeric identifier or a narrowly parsed Apple Music album link with a matching explicit storefront, including a title-free path.
A separate consented fallback searches the same collection number in one selected three-store language order. It stops when candidates appear or a request fails. It records each outcome and leaves later stores unattempted. A supplied link is parsed, not fetched. Its storefront must match the explicit selection. If it is outside the chosen order, the plan includes it last. A numeric input adds no storefront.

A valid lookup with no collection records a separate not-listed attempt and retains earlier choices.
The link is not fetched and does not prove a trusted association. An optional song identifier does not select a song.
A separate consented MusicBrainz URL observation can show supported Apple Music links for an inspected release. It does not send those links to iTunes or establish identity; see [recording inspection](RECORDING-INSPECTION.md#release-url-observation).
It grants no identity, edition, title, artist, identifier, membership, completion or processing authority.
Separate candidate selection and all independent field and approval gates remain required.
Numeric-backed title and artist copies must fit the existing projected-job ceiling before saving, including nonwinning choices.
This also applies to numeric artist decisions in explicitly different-identity Review after prior approval.
Both approvals retain the complete latest numeric attempt separately from earlier eligible evidence and later ordinary searches.
Changed numeric candidate evidence requires separate native revalidation before the new content becomes selected, even when identifiers match.
This rule also applies to ordinary text results while the retained selection has numeric origin.
Compare exact song evidence, including its raw album, but require full wrapper comparison only for numeric lists.
An explicit text revalidation of a numeric choice bypasses older caches and renews its numeric seal through strict native confirmation.
The text list remains ordinary evidence; field decisions clear only after successful confirmation and require independent renewed consent.
No display or ordinary search automatically performs native revalidation.
Strict numeric responses reject explicit nulls for modeled numbers; supported omission/zero and legacy nonnumeric decoding remain unchanged.
Earlier typed cache entries cannot supply the new numeric-presence validation.
Ordinary text search must validate retained numeric candidates, attempts and selections before saving drafts or dispatching.
The complete saved numeric review binds waiting, dispatch, pacing, retry and final success/failure acceptance, even without a revision change.
Removing numeric records cannot authorize a late result to erase the external mutation.
Numeric-backed draft starts and final text-search success/failure saves must fit the existing projected-job ceiling, including cached responses.
Oversized starts save nothing and dispatch nothing. Oversized final results retain the valid committed start and earlier evidence without truncation.
Valid text results retain their independent ordinary origin and preserve numeric attempt and selection provenance.
Both approval paths keep the same fail-closed checks and independent field and processing consent.
See [the delivered prerequisite and offline evidence](ITUNES-COLLECTION-DISCOVERY.md).
Other Apple link shapes, trusted association, broader live-provider behavior and content-use rights remain unverified.

Public iTunes Search uses a country-specific store. Its documented response-language choices are English and Japanese, not a general language-only search. [Apple's availability list](https://support.apple.com/en-us/118205) includes Apple Music in mainland China but not iTunes Store music purchases. A public search for 周杰伦 returned no results for mainland China and matches for Hong Kong. A separate lookup for the known Hong Kong 晴天 recording also returned no mainland-China result. These checks demonstrate a need for fallback, not measured worldwide coverage. Do not add authenticated Apple Music access without approval.

Chinese conversion still requires evidence for the specific text. Release language, store country and shared characters cannot classify every name or title. A song's vocal language alone does not establish its title's written language. Without sufficient evidence, keep the text and report the uncertainty. Measure conversion coverage on representative samples; do not claim that it is either comprehensive or rarely available before testing.

### Global and classical provider scope

The user approved MusicBrainz as the main structured reference and LRCLIB as an additional lyrics source. The following scope is agreed; representative access and matching checks remain necessary:

| Source | Role and scope |
| --- | --- |
| MusicBrainz | Main structured catalogue for recordings, release editions and classical credits. Keep QQ Music for Chinese metadata enrichment; defer NetEase. |
| Cover Art Archive | Retain release-linked artwork retrieval. It is not a lyrics or general tagging source. |
| Discogs | Defer from the first release unless permanent-tag storage terms are clarified. Its edition details and credits are useful, but current interface terms add freshness and retention conditions despite identifying core metadata as public-domain data. |
| LRCLIB, a plain and timed lyrics catalogue | Add a lyrics source across languages. Its documented interface permits anonymous reads and returns plain lyrics, timed lyrics and an instrumental flag. A single public lookup returned both lyric forms; coverage and correct-version matching are not established by that probe. |
| Public iTunes Search | Approved for the first release as the initial highest-priority descriptive metadata source, with artwork support. Use public search/lookup endpoints without Apple developer credentials; authenticated Apple Music integration is not required. Catalogue coverage and localized names depend on the store and release. Widespread use does not guarantee accuracy in every language or remove content-use conditions; the user chose inclusion after that discussion. |

An existing Go reference is [Navidrome's Apple Music metadata plugin](https://github.com/navidrome/apple-music-plugin). Its source calls public iTunes Search/Lookup endpoints without developer credentials and also extracts information from Apple Music pages. It supplies artist/album metadata and artwork to Navidrome, not permanent audio-file tags. Its existence establishes an implementation precedent, not permission to reuse every returned asset. Review code and data licences separately before reuse.

Direct file-tagging precedents also exist. [One Tagger's current iTunes source](https://github.com/Marekkon5/onetagger/blob/master/crates/onetagger-platforms/src/itunes.rs) supplies title, artist, album, genre, release date, track numbering and artwork to its tagger. [beets FetchArt](https://beets.readthedocs.io/en/stable/plugins/fetchart.html) retrieves iTunes artwork and can embed it through its EmbedArt plugin; it is not a source for song tags. Both use public iTunes Search rather than authenticated Apple Music access.

A read-only Japanese-store search also succeeded without credentials and returned Japanese artist text and album/track fields. The result was a digital release variant, so this verifies access, not correct-edition matching or reuse permission.

For iTunes edition-specific fields, require a compatible accepted digital edition, a release-level relation to the collection, a matching full tracklist and no contradictory edition evidence. A release-group link, matching barcode or matching tracklist alone is insufficient. A link from a physical release does not make the digital store item that same edition. Store country is not release country. If these checks cannot establish eligibility, skip the edition-specific fields rather than guess.

**Delivered observations and eligibility review:** A MusicBrainz release inspection retains per-medium format evidence. Separate consented requests retain a selected iTunes collection's bounded native response and the inspected MusicBrainz release's URL-relationship response. A read-only page displays their retained tracklists in separate tables. An independent, consented review can save digital-edition eligibility when the source, recording identity, format, relationship, positions and supplied durations pass the checks above. The reviewer must provide independent evidence of complete correspondence and resolve contradictions. The automatic version-label check covers only some explicit English labels. This decision does not choose a field or consent to processing. See [recording inspection](RECORDING-INSPECTION.md).

MusicBrainz core data, including works and relationships, uses CC0, the Creative Commons public-domain dedication. Supplementary annotations, genre associations and ratings use Attribution-NonCommercial-ShareAlike terms. These permissions do not automatically cover artwork or lyrics from other services.

Discogs' current terms require displayed content to remain within six hours of its current information and limit storage to what is necessary for the application service. How those conditions apply to permanent personal tags is not established; do not assume that personal use removes them. Defer the integration rather than add a refresh mechanism that conflicts with permanent outputs.

QQ Music, NetEase and LRCLIB access and content-use checks remain open. The [LRCLIB software licence](https://github.com/tranxuanthang/lrclib/blob/e1d863afc430392c8b2f97bea72139292d498432/LICENSE) does not itself establish rights to retain third-party lyrics in a database, embedded tags, sidecars or rebuilds. The [published interface documentation](https://github.com/tranxuanthang/lrclib-homepage/blob/f37c07042be1af5fdcc7932d090af32141089751/src/docs/api.md) calls for sequential requests and warns that metadata lookup can contact external sources. It differs from the inspected [server implementation](https://github.com/tranxuanthang/lrclib/blob/e1d863afc430392c8b2f97bea72139292d498432/server/src/routes/get_lyrics_by_metadata.rs); neither establishes current live behavior. A provider record identifier does not identify an immutable lyric revision, and an instrumental flag is not an approved Music Flow decision. Cover Art Archive images retain their owners' copyright. A successful request establishes access, not blanket permission to reuse all returned content.

Classical support requires distinct composer, work, movement, conductor, ensemble and performer information where available. Movement order belongs to the musical work and must not be copied blindly from album track numbers. A work is not a recording: different performances of the same composition must not be merged. Preserve typed credits rather than combining every role into one artist field. MusicBrainz's classical track-artist convention uses the composer; do not copy that convention into the selected display mapping.

**Automatic classification proposal.** Before first approval, Review can look up MusicBrainz release and release-group genres and secondary types after separate exact-edition reviews. A Classical proposal requires the retained iTunes collection wrapper and every track to say Classical, a Classical MusicBrainz release or release-group genre, and no conflicting genres, secondary types or score/crossover markers. Missing or conflicting evidence stays uncertain. The proposal enters the same separate acceptance and composer-mapping gates as a manual draft. It grants no tag or processing authority. See [automatic classification](OPERATIONS.md#automatic-classification-proposal).

**Manual classification at individual approval.** Review can save a Classical, Non-classical or Uncertain draft for one track. The reviewer supplies a catalogue reference and reasoning for the exact release. The draft binds the source path and hash to its separately reviewed MusicBrainz release, release-track and recording identity. A second consent selects the saved decision for individual approval. Final approval rechecks the source, identity and mapping before recording the decision with the approved metadata. Classical requires this track's independently reviewed classical mapping. Non-classical conflicts with a classical mapping and with accepted release composer authority. Review offers acceptance consent only where these rules allow approval. Uncertain stays in Review. Initial-library processing requires explicit discard of any classification draft. The decision grants no authority over another track or its fields. See [manual classification review](OPERATIONS.md#manual-classification-draft).

**Delivered layout prerequisite only:** An explicitly associated member in first-approval or separately reviewed different-identity review can request one fresh MusicBrainz release lookup. Its independently reviewed current-source identity authorizes the request, not classification or credits. One bounded, release-owned preview retains all supported observed disc/track positions and separate release-track and recording identifiers. Repeated recordings stay separate positions. These are observed media; neither a contiguous response nor an agreeing earlier count independently proves the release's total number of media. Missing associated local positions are shown without creating jobs or inferring completed import. Incomplete lists, duplicate positions or release-track identifiers, pregaps, data tracks and nonzero offsets are refused. Exact membership, member revisions, source versions and identity bind the preview; stale forms and late results cannot replace it. Failures retain earlier evidence where possible with a visible error. This changes no job, tag, approval, output or queue; normal approval rules remain separate. This observation grants no full-release composer coverage, principal-performer decision, classification acceptance or mapping. The separate human review below is required for release composer acceptance. See [unapproved release layout](OPERATIONS.md#unapproved-release-layout).

**Position relationship observations only:** A separate unchecked consent can request fresh MusicBrainz relationships for one exact saved layout position, including a position with no associated local member. The server selects its saved recording. Repeated recordings stay separate; there is no automatic loop or shared result. The catalogue response and position remain unapproved observations. Composer, Conductor and Work reuse the supported evidence extraction, including missing, unsupported and conflicting results and exact qualifiers. Neither available evidence nor observations for every position prove complete real-world credits or full-release composer coverage. Observation time is separate from layout capture time. No classification, accepted identity, role choice, tags, job revisions, approval or queue changes; this evidence is never promoted to a later job. The unchanged 1,048,576-byte release-record limit includes all observations and attempts, so there is no guarantee that all 1,000 positions fit. Failed or incomplete layouts keep earlier observations read-only. Successful recapture clears them. See [position relationship observations](OPERATIONS.md#position-relationship-observations).

**Human-reviewed release composer record:** A release with no current approved members can retain one immutable, accepted Classical composer review. This restriction concerns current membership and saved approvals, not an unprovable claim that the release was never approved. The reviewer must use exact-edition release material to establish the complete media/position inventory and complete composers at every captured position, including unimported positions and repeated recordings. Catalogue observations alone cannot establish completeness. Stable identities, exact position names, name reconciliation and independently selected shared identity/name order remain separate. Distinct people with equal names must not be merged. Independent final classification/completeness and composer consents accept only the exact saved revision. Position changes invalidate dependent shared and completeness review. Acceptance preserves source/edition/position evidence and adds atomic History, but changes no job, classification draft, metadata, file or queue. It grants no processing authority and cannot replace an earlier accepted record. See [human release composer review](OPERATIONS.md#human-release-composer-review).

**Delivered individual first-approval mapping:** An accepted Classical release requires mapping for every new first approval, including later members without a mapping draft. Each track needs its own current-source reviewed exact release, release-track and recording tuple. The reviewer explicitly types and orders principal performers and ensembles, supplies stable identities, exact names and written original-credit evidence, and gives separate performer and mapping consents. Only exact `ALBUMARTIST`, `ARTIST` and `COMPOSER` values change in a metadata copy. Conflicting manual, provider or optional-tag decisions, unrepresentable values, tag-name collisions, duplicate outgoing names and more than 64 values per tag are refused. No name is truncated or inferred. Ordinary independent identity, completed-import, profile and processing approval remain required. Mapping evidence, approval and queue state save atomically. Accepted record version, integrity and exact position are checked without requiring old mutable member or layout revisions. Same-identity rebuilds, upgrades, source links and exact link cancellation preserve the accepted snapshot but never grant approval of a new source. Unsupported different-identity replacement and removal from the accepted release are refused. An independently reviewed mapping draft can use initial-library processing after a complete first-approval review. Accepted mappings remain excluded. The frozen selection binds composer-record presence, acceptance, revision and integrity separately from job revisions. Later acceptance or a changed record blocks display and the whole apply. No identity or consent is inferred. Title, album, work, conductor and lyric actions retain their separate rules. Broader automatic classification, accepted-credit changes, published conversion and live/player acceptance remain open. See [individual mapping](OPERATIONS.md#individual-classical-mapping).

**Ordinary rebuilds** keep the accepted classification and its evidence unchanged. **Required later:** Classify releases automatically from catalogue evidence, as selected by the user. Hold uncertain cases for review. Composer credits alone cannot classify a film score or crossover album as classical. Any future metadata refresh that proposes a classification change requires separate approval. See the [catalogue evidence and policy limits](DELIVERY-PLAN.md).

For classical music, use the composer for album artist and the principal performers or ensemble for track artist. Multi-composer albums use one consistent shared album-artist credit listing the credited composers. Resolve this shared credit from the full accepted release, not only the current import batch. Do not publish a guessed partial composer list. Keep each track's own composer and performer credits, with conductor and other roles separate. Preserve original credited names in those roles. This explicit classical mapping overrides the general imported album-artist rule; it does not change album titles or recording identity. Missing role evidence requires review where the required artist fields cannot be established.

Saving classical fields does not prove Plexamp can display or browse them. Test display behavior and gapless transitions between adjacent movements on the target player. Verified instrumental tracks should be distinguished from failed lyric lookups; absent lyrics alone do not prove that a track is instrumental.

Instrumental status is optional for a published lyric-free track. An operator can verify or withdraw that status after Music Flow checks the source and owned files. Verification records the exact recording, written evidence, source version and decision time. Missing lyrics or a failed lookup leave the status Unknown. A verified track requires withdrawal before applying lyrics. Same-identity rebuilds retain its evidence. Approval of a different identity clears it. Ordinary review allows an operator to discard an unapproved draft saved by an earlier version. See [instrumental status](OPERATIONS.md#explicit-instrumental-status).

Sources: [MusicBrainz classical track artists](https://musicbrainz.org/doc/Style/Classical/Track_Artist), [MusicBrainz classical release artists](https://musicbrainz.org/doc/Style/Classical/Release_Artist), [MusicBrainz data licences](https://musicbrainz.org/doc/MusicBrainz_Database), [Discogs terms](https://support.discogs.com/hc/en-us/articles/360009334593-API-Terms-of-Use), [Apple search terms](https://performance-partners.apple.com/search-api), [LRCLIB documentation](https://lrclib.net/docs).

## Safe file layout

- `/input`: completed Lidarr imports, mounted read-only.
- `/output/.staging`: private work area, not visible to Plex.
- `/output/library`: finished derivative library, mounted read-only into Plex.
- `/data`: persistent database and application state.

Keep staging and published output on the same filesystem. At first publication, mirror Lidarr's imported folder layout and filenames, changing audio extensions where needed. Later replacements retain the recorded published directory and filename stem, even if a source upgrade changes the source filename. Change only the output extension when the selected format requires it. Do not introduce naming templates in the first release. Tag corrections and text conversion do not rename folders or files. This layout remains subject to the early Plex migration test and approval of any necessary change. Stop on collisions rather than overwrite unrelated files.

Record the published path separately from the current source filename. Track the owned audio and sidecar files and their content integrity. Before replacing a file set, record the old and new files in the durable job. After a validated replacement is published, automatically remove only unchanged, owned files that it supersedes. This includes obsolete audio extensions and lyric sidecar types. Preserve originals, unrelated files and externally edited outputs. Recover interrupted replacement jobs on restart; do not claim that several file replacements form one atomic operation.

Keep separate release tracks even when they contain the same recording or have matching fingerprints. A recording on an original album and on a compilation remains two library entries.

Rebuild from the source file, not from an earlier lossy published copy. Do not propagate source deletion to output automatically. If published audio or a lyric sidecar is edited or deleted outside this service, stop the affected track for review. Do not overwrite the edit or recreate a missing file automatically. Let the user decide whether to retain the change or rebuild.

The delivered discovery check also examines bounded pages of owners with absent sources or permission-denied regular source files.
Source disappearance or failure alone changes no job or output.
Verified output discrepancies create a hold, not a repair; actual source permission failures remain separate diagnostics.
Other source errors, inaccessible source ancestors and live filesystem acceptance remain open.
NOT CHECKED: Full-suite, independent review and browser acceptance for the permission correction remain pending.
See [the scope and evidence](DISCOVERY-OUTPUT-INTEGRITY.md).

Default mobile profile: `.m4a` at 192 kilobits per second, stereo, with 44.1 or 48 kilohertz sampling. The bitrate is an encoding target, not a limit for existing audio. Preserve compatible lossy audio without another lossy encode, even when its bitrate is higher, its format differs or mono is selected. Preserve its original channels too. Profile changes require an explicit rebuild.

The delivered channel choice is bounded to one additional mono AAC-LC profile in `.m4a`, at 192 kilobits per second and 44.1 kilohertz. Existing profile numbers and the stereo default remain unchanged. Mono mixdown loses stereo separation. New encodes must match the saved profile's codec, channel count and sample rate before publication. Compatible lossy audio keeps its original codec, channels and sample rate without another encode. Pending journals recover their saved validated bytes without a new encode or a Settings-based channel change. No general profile editor or listening-quality acceptance is supplied; see [operations and probe limits](OPERATIONS.md#review-and-processing).

Keep originals read-only throughout processing. Do not create hardlinks to them. The final Plex library will index published copies only; source files remain stored outside its scanned folders. Preservation of playlists, ratings and play counts is a mandatory condition for switching the existing library. If preservation fails, continue testing separately and do not switch production. Do not change its mounts before acceptance and transition planning.

Automatic rebuilding after a source upgrade does not authorize changing Lidarr monitoring, upgrade or download settings.

## Operational limits

Start with one encoding worker and two metadata jobs, with separate provider rate limits. Limit child-process resources, execution time and downloaded artwork size. Invoke tools without a shell. Validate configured roots and provider data; prevent path traversal and unexpected internal-network fetches.

Keep access private through Tailscale, a private device network. Use one administrator login and a separate credential for Lidarr import notifications. Do not expose the service publicly. Do not expose secrets in pages, logs or process arguments. Support graceful shutdown, bounded logs, a health check, and database backup/restore. Run without root privileges and pin application and tool versions. No automatic deployment or host-library mounts.

## Deliberately excluded

No download engine, streaming player, user-account platform, plugin marketplace, script editor, distributed workers, separate frontend application, or copied version 2 licence logic. No automatic conversion of video releases or unsupported audio formats into guessed albums. Do not add Python just because an existing provider adapter was written in it.

## Remaining review and evidence gates

The product choices above are recorded. Main and Opus 5.5 agree on the design; the final review closed all four findings. The user subsequently authorized implementation. That permission does not establish feasibility or authorize deployment. Verify each integration before relying on it, and keep unverified capabilities visible.

- Changed recording or edition remains a user decision at review time. Show the proposed replacement and correction carry-forward choices; do not infer approval from a source-upgrade event.
- Provider access, content-use conditions, language evidence and exact-version matching still need representative checks.
- Live Lidarr identifiers, tag/audio integrity and native Plex behavior still need verification. Upstream source and successful provider requests do not replace those checks.
- If tests require a different layout, artist-name rewrite, history migration mechanism or unsupported lookup method, ask before adding it.

## Verified Lidarr constraints

The deployment repository's reviewed configuration pins Lidarr `3.1.0.4875-ls45`. These findings come from upstream tag `v3.1.0.4875`. The later read-only inspection below confirmed the running version, but captured no emitted notification.

- The import notification identifies a release group, not a specific edition. Its `album.mbId` comes from the release-group identifier. It does not include the imported release or recording identifiers.
- The `Download` event means an import batch had successful files, not that the full release was imported. Its upgrade flag is not a complete record of prior files.
- In upstream commit [`350860e524029b7fb4165ed14fbcabb11217ada2`](https://github.com/Lidarr/Lidarr/tree/350860e524029b7fb4165ed14fbcabb11217ada2), successful file transfer and record assignment precede the album event. The event has no content digest or event identifier. A later observation cannot prove that the bytes at the path are the imported version. Hardlinks, import scripts and existing-file imports also prevent a general conclusion that every writer has stopped.
- The native manual-import `replaceExistingFiles` choice supplies the album event's `NewDownload` flag; the notification handler returns when it is false. This source trace explains the absent first message in the isolated tests, but the tests did not instrument that branch. Earlier album-level deletion does not necessarily enter `OldFiles`, which the webhook uses for `isUpgrade`. Neither a false flag nor an empty deleted-file list proves there was no replacement.
- Lidarr can write release, release-track and recording tags from its selected catalogue records. A catalogue lookup can confirm that this tuple is internally consistent, but it does not independently establish that the audio is that recording or that the source is that edition. A notification and matching tags therefore cannot alone authorize automatic identity or completed-import approval. See the pinned [import sequence](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/MediaFiles/TrackImport/ImportApprovedTracks.cs#L315-L347), [notification gate](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/Notifications/NotificationService.cs#L158-L163), [payload builder](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/Notifications/Webhook/WebhookBase.cs#L48-L70) and [tag mapping](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/MediaFiles/AudioTagService.cs#L136-L165).
- Read-only album and track interfaces expose release, recording and release-track identifiers separately. Available audio tags provide another source of evidence; missing identifiers must not be invented.
- The currently selected release can change before a notification is processed. Current selection and file tags are evidence, not an immutable account of the edition at event time.
- The pinned [custom-script import hook](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/Notifications/CustomScript/CustomScript.cs) supplies `Lidarr_AlbumRelease_MBId` from the import message. It joins `Lidarr_AddedTrackPaths` with `|`, which is ambiguous if a path contains that character. This hook remains unprobed and supplies neither independent identity nor completion authority.
- Release-group, release, recording and release-track identifiers must remain distinct. A notification alone cannot establish edition identity or complete-album status.

A user-authorized read-only inspection on 30 October 2026 confirmed running Lidarr `3.1.0.4875` and image `3.1.0.4875-ls45`. Three sampled current track records had distinct, populated release-group, release, recording and release-track identifiers and file assignments. The release association was the currently monitored edition, not an immutable event-time assignment. Two sampled Free Lossless Audio Codec (FLAC) files had no MusicBrainz identifiers; one of them also had title and album text that differed from the current records. A third sampled Waveform Audio File Format (WAV) file had no conventional tag container in the inspected structure. At that time WAV was outside the supported discovery formats. Current WAV intake is limited to the codecs documented in [operations](OPERATIONS.md#input-discovery); the sampled file's codec was not established. These observations do not establish correct identity, multi-disc behavior or library-wide coverage.

The live fingerprint policy was `newFiles`, but the inspection did not establish whether fingerprinting ran for any sampled track. The installed webhook configuration schema supports import and upgrade events, but no notifications were configured and no emitted payload was observed. Current record counts showed the three sampled releases complete; they do not prove completeness at notification time. Keep these as entry-check limits, not proof that an import or fingerprint is complete. Capture accepted identity evidence with the processing decision; conflicting evidence needs review. Do not configure or trigger production notifications without separate authorization.

Sources: [notification builder](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookBase.cs), [identifier mapping](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/MediaFiles/AudioTagService.cs), [import event conditions](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/MediaFiles/TrackImport/ImportApprovedTracks.cs), [release fields](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/Lidarr.Api.V1/Albums/AlbumReleaseResource.cs), [track fields](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/Lidarr.Api.V1/Tracks/TrackResource.cs).

### Isolated native probe

A user-authorized offline probe of `ghcr.io/linuxserver/lidarr:3.1.0.4875-ls45` confirmed native version `3.1.0.4875`. Its notification schema reports `supportsOnReleaseImport: true` and `supportsOnUpgrade: true` for `Webhook`. The fresh library had no artists or albums. Native import preview read a generated three-second tone but rejected it with `Couldn't find similar album for [/tmp/synthetic-import/Synthetic Artist/Synthetic Album]`. Automatic update and fingerprint lookup attempts failed with external networking disabled.

That first probe stopped before import because it had no catalogue. A separately authorized continuation on 3 November 2026 used a clearly labelled **SYNTHETIC TEST DATABASE FIXTURE**: one invented artist, one release group, one edition and two tracks, with distinct invented identifiers. No provider response, production backup or real music was used. Native manual import copied a generated 16-bit tone to fixture track 1. Native replacement then replaced it with a generated 24-bit tone. Both sources remained unchanged; track 2 still had no file.

The receiver inside that isolated container captured a native `Test` message and one `Download` message during replacement. **The replacement payload had `isUpgrade: false`**, although native history recorded the old file's deletion with reason `Upgrade`. No notification from the first import was observed during the bounded run. No `isUpgrade: true` event was observed. Both files were classified as WAV; this was a manual file replacement, not a verified quality-profile upgrade. The observed `Download` contained the invented release-group identifier, but no edition, recording or release-track identifier. It did not establish a complete album.

These are native emitted-payload observations against invented test records, not identity, production, automatic-matching, completed-release or successful-fingerprint evidence. Fingerprint lookup was disabled for the continuation. That test did not send its payload to Music Flow. A later isolated test sent native `Test` and `Download` messages through a local relay to the current receiver, then used a separate manual scan to create one Review job from a synthetic FLAC file. It created no approval or queued work. This does not establish production delivery, direct delivery without the relay, automatic matching or completed import. See [exact payloads, timing, fixture limits and cleanup](OPERATIONS.md#isolated-native-lidarr-probe).

### Delivered review-only receiver

The bounded receiver accepts the pinned source's `Test` and `Download` wire forms with a separate mounted notification secret. Test saves only a receipt. Download saves latest per-path reports and the reported release group in one durable transaction. Duplicate delivery requests a new observation; it is not event identity or exactly-once processing. Mapping is saved per hint revision. Unsupported or unmapped paths remain visible without source reads.

The existing serialized discovery engine observes supported files into Review only. It rechecks hint/job revisions and source bytes, defers busy work, and keeps approvals, skips for unchanged sources, profiles, ownership and journals. Neither the report nor observation proves completion, edition, identity, a source-upgrade link, deletion or fingerprint execution. A notification alone cannot approve a track. Separately enabled [automatic intake](AUTOMATIC-INTAKE-PLAN.md) checks completion and identity, queues qualifying first approvals and records the evidence in song History. See [configuration, pinned wire sources and exact limits](OPERATIONS.md#review-only-lidarr-notifications). Production payload compatibility remains unverified; no production notification configuration is authorized.

## Verified Plex constraints

- Plex does not read embedded lyrics. Local lyric files must sit beside the audio file and share its filename apart from the extension: `.lrc` for timed lyrics or `.txt` for untimed lyrics. Embedded lyrics may serve other players, but do not establish Plex compatibility.
- Plexamp lists lyrics as a Plex Pass feature, where Plex Pass is the paid subscription. Henry has Plex Pass. Verify local lyric display in his signed-in iPhone app; this is a playback test, not an unresolved subscription decision.
- Local tag preference, genre source and artwork source have separate library settings. Preferring local metadata does not itself select embedded genres. Confirm all relevant settings before testing whether our published metadata is displayed.
- Enabling local metadata preference assumes accurate tags across the library and can affect online metadata enhancements. This trade-off is accepted: prefer local metadata and embedded genres; prefer local artwork with online artwork as fallback when local artwork is absent. The user reconfirmed that this fallback can display an online cover not verified against the exact edition. The strict artwork rule applies to our files, not Plex's fallback display. Apply and verify these settings during the approved library transition, not silently.

Sources: [local lyrics and artwork](https://support.plex.tv/articles/215916117-adding-local-lyrics/), [Plexamp feature table](https://www.plex.tv/plexamp/), [music library preferences](https://support.plex.tv/articles/upgrade-music-libraries-new-metadata-system/).

## Entry checks for implementation

No further language or framework decision is needed. Start with bounded checks rather than a large scaffold:

1. Confirm each required provider's supported search, details, artwork and lyric operations from the deployment network. Include iTunes storefront fallback. Establish credential requirements; do not assume unauthenticated access works.
2. Confirm the Go tag library preserves Chinese text, artwork and identifiers on representative files without altering the encoded audio. Keep real library samples outside Git.
3. Check the installed Lidarr notification schema, populated identifiers, fingerprinting setting and completion behavior before implementing its receiver. A successful import does not establish that fingerprinting ran. Duplicate notifications must not create duplicate outputs.
4. Finish the source licence and credential audit before porting code or committing the existing export. Preserve the original source files.

AcoustID fingerprint lookup needs an application key. Store credentials for services on the network-attached storage (NAS) host in 1Password with the `NAS` tag; deploy secrets outside Git. Missing provider credentials should produce a clear setup state, not silent fallback that hides a broken integration.

Use the documented output layout, mobile profile and worker limits as initial defaults, subject to the migration test below. Apply Simplified Chinese conversion only after matching and only to text known to be Chinese. Processing failures, uncertain identity and missing required tags block publication. Optional enrichment failure can produce a published copy with a warning.

The playback acceptance target is Plexamp on iPhone. Check client quality settings as well as codec support: Plex can still transcode a compatible file when the client requests a lower bitrate. Verify playback with the intended Wi-Fi and cellular settings and inspect the server session to confirm that it does not transcode the audio.

## Plex migration deliverable

Start with a read-only inventory of existing playlists, ratings, play counts and file paths. Build a source-to-output path map. Test native Plex relocation and matching in a separate, recoverable environment before proposing custom history copying. Include artist/album grouping with mixed-script credits, multi-composer album credits, changed audio extensions and metadata updates. Check temporary duplicates during file-set replacement. Do not claim that copying ratings or playlists preserves play history or offline item identity.

Run this check early because its result can affect output layout and extension handling. Do not freeze migration-dependent behavior before the result. Ask before changing the agreed layout or proposing a custom history rewrite. Isolated implementation does not authorize production migration. Production remains unchanged unless playlists, ratings and play counts are demonstrably preserved.

## Delivery and acceptance

1. Audit the existing source for reusable behavior, provider access, licence notices and embedded credentials. Do not commit the source export before this review.
2. Build one complete path: completed import, trusted match, conversion, tag write, validation and permanent publication. Include the three basic pages, the service repository's Dockerfile and its build/run instructions. Verify that a fresh checkout builds a working container without host binaries or the legacy source export.
3. Complete the QQ Music integration and the approved global providers before first-release acceptance. NetEase is deferred. Test Chinese, Japanese, Western and classical samples; include live/studio conflicts, alternate editions, multi-disc albums, different performances of the same work, and missing metadata.
4. Test interruption recovery, duplicate notifications, changed inputs, output collisions, failed conversion and provider limits. Include persistent corrections/skips, refresh approval, external edits/deletion, and obsolete audio/lyric-file cleanup. Verify that source bytes never change.
5. Confirm Plex reads tags, artwork and lyric files, and Plexamp on iPhone plays the mobile output without audio transcoding. Verify the server session with the intended Wi-Fi and cellular settings.
6. Import a sample library before switching production. Retain originals and the old service until acceptance passes.

The new repository starts independently from the legacy export. Do not copy or commit legacy application code without a source licence and credential audit. Prefer documented interfaces and fresh, small integrations; provider-specific code reuse is not yet approved.

## Evidence for stack selection

- [Go TagLib: tag and artwork reads/writes, packaging and formats](https://github.com/sentriz/go-taglib)
