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
| Identification | Chromaprint's `fpcalc` executable extracts audio fingerprints. AcoustID, a recording-identification service, resolves those fingerprints where coverage exists. No Python wrapper is required. |

Go is selected for a small application with standard-library networking, templates and process control. The tag library is not a metadata provider: QQ Music and NetEase still need their own integrations. Network requests and FFmpeg are likely to dominate processing time. Measure complete jobs before adding complexity.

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

### Provider scope

**Public iTunes Search, QQ Music and NetEase Cloud Music are required first-release providers**, not optional additions. Mandopop coverage must not depend on MusicBrainz alone. MusicBrainz, a recording and release catalogue, is the main structured reference for identity and classical credits. Cover Art Archive supplies release-linked artwork. Kuwo and Migu are later fallback candidates. Kugou is excluded from the replacement service.

The source export contains QQ search and lyric code in `applications/task/services/qm.py` and NetEase search and lyric code in `applications/task/services/music_resource.py`. These are implementation references, not evidence that the current endpoints work. Leave the legacy Kugou source unchanged during planning; do not port it or retain its JavaScript signing dependency.

Verify search, matching, available metadata, artwork and lyrics from the deployed network for each required provider. Check access requirements and rate limits. Do not claim multi-channel fallback until independent providers pass matching tests. Support Simplified and Traditional search variants. Convert only text known to be Chinese to Simplified Chinese after matching, while retaining original provider text for review. Preserve Japanese text, including its Chinese-origin characters, and other languages unchanged. If the text language is uncertain, preserve it rather than guess. Provider country or shared characters alone do not establish text language. Do not translate foreign names. Character conversion must not select an album edition or change identifiers.

Do not query every provider for every field on every track. First establish the recording and release; then select fields in source-priority order. Query lower-priority sources only when needed, not merely to discover competing values. Cache results, respect provider limits and show provider failures. Optional missing lyrics or artwork can be reported without blocking publication; uncertain recording identity must block it.

### Source priority

Use one editable global source order, as confirmed by the user. Start with iTunes, MusicBrainz, QQ Music, NetEase, Cover Art Archive and LRCLIB, a plain and timed lyrics catalogue. Apply identity, original-credit, language, edition and timed-lyrics rules before ranking. Provide accessible drag-and-drop ordering with keyboard support and an ordinary-form fallback. Skip sources that do not supply the requested field. Add other providers only after their scope is approved.

- Establish identity before priority. Release, recording and release-track identifiers, disc/track positions and totals come only from accepted identity evidence. Provider priority cannot change them or select another performance or edition. Keep provider-specific identifiers separate.
- Separate recording-level enrichment from edition-specific data. Matching lyrics do not require the same physical edition. Dates and artwork require the exact imported edition. Keep existing verified values; otherwise warn about missing optional fields. Do not borrow these values from a related digital edition.
- Tracklists, durations, barcodes and catalogue links are evidence, not proof of an exact edition or performance. Skip ineligible provider candidates. A failed enrichment match does not itself invalidate an accepted import; contradictory identity evidence requires review.
- Select each descriptive field from the highest-ranked eligible source with a valid, non-empty value. Lower sources fill gaps. Keep verified input values when no eligible provider supplies a replacement. Compare equivalent fields only; preserve separate composer, conductor and performer roles.
- Resolve release-shared fields once and use them consistently for independently published tracks. Store accepted values and provenance as a metadata snapshot, meaning a saved selection for the accepted identity. Do not require one provider for all fields or all track titles. Do not impose a global artist-name rewrite without approval.
- Manual corrections and skips persist until the user changes them. Apply corrections again when the recording and edition remain unchanged. A changed recording or edition requires review before carrying corrections or skips forward.
- With unchanged identity, automatic audio upgrades and ordinary explicit rebuilds reuse approved metadata. A separate explicit metadata refresh uses current provider settings while preserving manual corrections. Preview changed values and apply them only after user approval. Show every affected track when shared release fields change. Provider failure must not erase known valid values.
- Record selected-field provenance alongside provider-attempt outcomes, including failure, no eligible match and no query. A selected fallback value must not hide a failed higher-priority lookup. Initial publication can proceed with warnings after enrichment retries fail, but only with verified identity and all required core tags.
- Source-priority changes do not automatically alter published copies. Apply them to existing metadata only through explicit refresh. Keep shared release fields consistent when later tracks arrive.

### Names and storefront selection

Prefer original credited song titles, even when their written language differs from the lyrics. Do not invent translations. Instrumental track titles use the imported edition. Preserve original credited track-artist names rather than localized or romanized alternatives; convert only text known to be Chinese. Mixed-language albums keep the imported edition's shared album title and album-artist credits, except for the explicit classical artist mapping below.

Use documented credits for the accepted release and recording as the original-credit reference. Catalogue credit records linked to that identity, or release material confirmed in review, can establish this reference. An unverified input tag or a higher source rank cannot establish it alone. Provider values must agree with the documented credit; verified Chinese script variants can represent the same credit. A romanized alias can help identify the artist without becoming the selected display name. If evidence for a required original credit is missing or conflicting, use review rather than rank to resolve it.

Original credits are a selection rule, not an instruction to freeze existing tags. Eligible provider values can correct inaccurate or localized input values. The user reports no existing manually reviewed file tags that need importing as overrides.

Choose storefront searches by language rather than a fixed regional restriction. The user prefers mainland China first for Simplified Chinese where the provider supports it; other regions remain eligible. Store selection does not establish recording identity, edition identity or the language of every returned field. Keep searches bounded and cached rather than searching every country for every track. When a trusted Apple collection link is available, use its identifier for native lookup. Apply the language-guided country order and retain the linked store as a fallback. Otherwise search by country using language and release evidence available before the query. Cache empty results and respect Apple's documented limit of about 20 calls per minute. A recording-level match must not prevent a known exact-edition lookup needed for another field.

Public iTunes Search uses a country-specific store. Its documented response-language choices are English and Japanese, not a general language-only search. [Apple's availability list](https://support.apple.com/en-us/118205) includes Apple Music in mainland China but not iTunes Store music purchases. A public search for 周杰伦 returned no results for mainland China and matches for Hong Kong. A separate lookup for the known Hong Kong 晴天 recording also returned no mainland-China result. These checks demonstrate a need for fallback, not measured worldwide coverage. Do not add authenticated Apple Music access without approval.

Chinese conversion still requires evidence for the specific text. Release language, store country and shared characters cannot classify every name or title. A song's vocal language alone does not establish its title's written language. Without sufficient evidence, keep the text and report the uncertainty. Measure conversion coverage on representative samples; do not claim that it is either comprehensive or rarely available before testing.

### Global and classical provider scope

The user approved MusicBrainz as the main structured reference and LRCLIB as an additional lyrics source. The following scope is agreed; representative access and matching checks remain necessary:

| Source | Role and scope |
| --- | --- |
| MusicBrainz | Main structured catalogue for recordings, release editions and classical credits. Keep QQ Music and NetEase for Chinese metadata enrichment. |
| Cover Art Archive | Retain release-linked artwork retrieval. It is not a lyrics or general tagging source. |
| Discogs | Defer from the first release unless permanent-tag storage terms are clarified. Its edition details and credits are useful, but current interface terms add freshness and retention conditions despite identifying core metadata as public-domain data. |
| LRCLIB, a plain and timed lyrics catalogue | Add a lyrics source across languages. Its documented interface permits anonymous reads and returns plain lyrics, timed lyrics and an instrumental flag. A single public lookup returned both lyric forms; coverage and correct-version matching are not established by that probe. |
| Public iTunes Search | Approved for the first release as the initial highest-priority descriptive metadata source, with artwork support. Use public search/lookup endpoints without Apple developer credentials; authenticated Apple Music integration is not required. Catalogue coverage and localized names depend on the store and release. Widespread use does not guarantee accuracy in every language or remove content-use conditions; the user chose inclusion after that discussion. |

An existing Go reference is [Navidrome's Apple Music metadata plugin](https://github.com/navidrome/apple-music-plugin). Its source calls public iTunes Search/Lookup endpoints without developer credentials and also extracts information from Apple Music pages. It supplies artist/album metadata and artwork to Navidrome, not permanent audio-file tags. Its existence establishes an implementation precedent, not permission to reuse every returned asset. Review code and data licences separately before reuse.

Direct file-tagging precedents also exist. [One Tagger's current iTunes source](https://github.com/Marekkon5/onetagger/blob/master/crates/onetagger-platforms/src/itunes.rs) supplies title, artist, album, genre, release date, track numbering and artwork to its tagger. [beets FetchArt](https://beets.readthedocs.io/en/stable/plugins/fetchart.html) retrieves iTunes artwork and can embed it through its EmbedArt plugin; it is not a source for song tags. Both use public iTunes Search rather than authenticated Apple Music access.

A read-only Japanese-store search also succeeded without credentials and returned Japanese artist text and album/track fields. The result was a digital release variant, so this verifies access, not correct-edition matching or reuse permission.

For iTunes edition-specific fields, require a compatible accepted digital edition, a release-level relation to the collection, a matching full tracklist and no contradictory edition evidence. A release-group link, matching barcode or matching tracklist alone is insufficient. A link from a physical release does not make the digital store item that same edition. Store country is not release country. If these checks cannot establish eligibility, skip the edition-specific fields rather than guess.

MusicBrainz core data, including works and relationships, uses CC0, the Creative Commons public-domain dedication. Supplementary annotations, genre associations and ratings use Attribution-NonCommercial-ShareAlike terms. These permissions do not automatically cover artwork or lyrics from other services.

Discogs' current terms require displayed content to remain within six hours of its current information and limit storage to what is necessary for the application service. How those conditions apply to permanent personal tags is not established; do not assume that personal use removes them. Defer the integration rather than add a refresh mechanism that conflicts with permanent outputs.

QQ Music, NetEase and LRCLIB access and content-use checks remain open. Cover Art Archive images retain their owners' copyright. A successful request establishes access, not blanket permission to reuse all returned content.

Classical support requires distinct composer, work, movement, conductor, ensemble and performer information where available. Movement order belongs to the musical work and must not be copied blindly from album track numbers. A work is not a recording: different performances of the same composition must not be merged. Preserve typed credits rather than combining every role into one artist field. MusicBrainz's classical track-artist convention uses the composer; do not copy that convention into the selected display mapping.

Classify releases automatically from catalogue evidence, as selected by the user. Record the classification and its evidence with the accepted metadata. Hold uncertain cases for review before applying the classical artist mapping. Do not classify a film score or crossover album as classical merely because composer credits are present. Rebuilds reuse the accepted classification; changes proposed by metadata refresh require approval.

For classical music, use the composer for album artist and the principal performers or ensemble for track artist. Multi-composer albums use one consistent shared album-artist credit listing the credited composers. Resolve this shared credit from the full accepted release, not only the current import batch. Do not publish a guessed partial composer list. Keep each track's own composer and performer credits, with conductor and other roles separate. Preserve original credited names in those roles. This explicit classical mapping overrides the general imported album-artist rule; it does not change album titles or recording identity. Missing role evidence requires review where the required artist fields cannot be established.

Saving classical fields does not prove Plexamp can display or browse them. Test display behavior and gapless transitions between adjacent movements on the target player. Verified instrumental tracks should be distinguished from failed lyric lookups; absent lyrics alone do not prove that a track is instrumental.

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

Default mobile profile: `.m4a` at 192 kilobits per second, stereo, with 44.1 or 48 kilohertz sampling. The bitrate is an encoding target, not a limit for existing audio. Preserve compatible lossy audio without another lossy encode, even when its bitrate is higher or its format differs. Profile changes require an explicit rebuild.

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

The deployment repository's reviewed configuration pins Lidarr `3.1.0.4875-ls45`. These findings come from upstream tag `v3.1.0.4875`; the running version has not been checked in this review.

- The import notification identifies a release group, not a specific edition. Its `album.mbId` comes from the release-group identifier. It does not include the imported release or recording identifiers.
- The `Download` event means an import batch had successful files, not that the full release was imported. Its upgrade flag is not a complete record of prior files.
- Read-only album and track interfaces expose release, recording and release-track identifiers separately. Available audio tags provide another source of evidence; missing identifiers must not be invented.
- The currently selected release can change before a notification is processed. Current selection and file tags are evidence, not an immutable account of the edition at event time.
- Release-group, release, recording and release-track identifiers must remain distinct. A notification alone cannot establish edition identity or complete-album status.

Before implementing live Lidarr intake, inspect representative current records and files without changing them. Confirm the running version, populated identifiers and agreement between file tags and database assignments. Capture accepted identity evidence with the processing decision; conflicting evidence needs review.

Sources: [notification builder](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookBase.cs), [identifier mapping](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/MediaFiles/AudioTagService.cs), [import event conditions](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/MediaFiles/TrackImport/ImportApprovedTracks.cs), [release fields](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/Lidarr.Api.V1/Albums/AlbumReleaseResource.cs), [track fields](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/Lidarr.Api.V1/Tracks/TrackResource.cs).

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
3. Complete QQ Music and NetEase integrations and the approved global providers before first-release acceptance. Test Chinese, Japanese, Western and classical samples; include live/studio conflicts, alternate editions, multi-disc albums, different performances of the same work, and missing metadata.
4. Test interruption recovery, duplicate notifications, changed inputs, output collisions, failed conversion and provider limits. Include persistent corrections/skips, refresh approval, external edits/deletion, and obsolete audio/lyric-file cleanup. Verify that source bytes never change.
5. Confirm Plex reads tags, artwork and lyric files, and Plexamp on iPhone plays the mobile output without audio transcoding. Verify the server session with the intended Wi-Fi and cellular settings.
6. Import a sample library before switching production. Retain originals and the old service until acceptance passes.

The new repository starts independently from the legacy export. Do not copy or commit legacy application code without a source licence and credential audit. Prefer documented interfaces and fresh, small integrations; provider-specific code reuse is not yet approved.

## Evidence for stack selection

- [Go TagLib: tag and artwork reads/writes, packaging and formats](https://github.com/sentriz/go-taglib)
