# Music Flow milestones

The current milestone is a **working manual-import milestone, not the required full first release**. It is a local prototype, not a production-ready release. The full requirements remain in [PROPOSAL.md](PROPOSAL.md). Build, run, review and recovery guidance is in [OPERATIONS.md](OPERATIONS.md).

## Delivered

- One Go service, with SQLite durable jobs and saved metadata approvals.
- Administrator sign-in; real Jobs, Review and Settings pages; local Bootstrap and htmx assets. No asset host, Node build or separate frontend server.
- A user-initiated scan of completed `.flac`, `.m4a` and `.mp3` files. Scanning never approves processing. There is no filesystem watcher or automatic import receiver.
- Manual identity evidence, core corrections, explicit approval, persistent skips, queued cancellation, worker pause, checked retry and explicit rebuild.
- A metadata lookup in public iTunes Search, run only when you request it, for tracks awaiting their first approval. iTunes is the only connected catalogue.
- Private staging, audio and tag validation, durable output ownership, interrupted-publication recovery and external-edit holds.
- A durable history for each job, kept after success, retry, rebuild, rescan and restart.
- An editable metadata source order: drag with a mouse, touch or the keyboard, or use a move form without JavaScript.
- Embedded artwork and distinct existing identifiers. Existing plain lyrics produce one `.txt` sidecar. Recognized timed lyrics produce one `.lrc` sidecar, where LRC is a time-stamped lyric format, and plain embedded text from that same selection. External lyric files are not imported in this milestone.

Missing title, track artist, album, album artist or disc/track position blocks approval. Missing artwork, lyrics, genre or date gives a warning. Missing catalogue identifiers stay missing. Filename agreement is never verified identity.

## Acceptance evidence

Go tests cover approval gates, saved corrections, source-upgrade review, compatible encoded-audio preservation, immutable originals, persistent skips, collisions, external edits/deletion, interrupted file-set replacement, obsolete-file retirement, root separation, unauthorized mutations, job history across retry, rebuild, rescan and restart, source-order validation, conversion with every output profile, and metadata lookup. Lookup tests use a local test server for iTunes responses: title and artist or title and album searches, release album artists and per-disc totals, ranking, cache and retry, rate limiting, refusals, unavailable service, unreadable data, no match, stale results, new source versions, preserved edits and candidate-backed approval through publication of real audio. They generate synthetic media in temporary directories. No browser test framework or fixture media is included.

Implementation evidence includes native tag writes on `.m4a`, `.mp3` and `.flac`: Chinese text, separate artists, numbering, artwork, lyrics and separate identifiers survived; encoded audio was unchanged. The local final container was checked with synthetic input, a read-only image and source mount, non-root execution, manual approval and restart.

Actual headless Chrome checks used the installed browser's native developer interface, not a browser test framework. Sign-in, Jobs, Review and Settings were checked at desktop and phone widths, including keyboard focus across status updates, validation errors, retained form values, a paused queue, approval, publication, technical failure/retry, collision holds, changed-source review, ordinary form submission with JavaScript disabled, job history pages, profile choice, and source-order changes by mouse drag, touch drag, keyboard pickup, move, drop and cancellation, and the no-JavaScript move form, including offline, rejected and signed-out failures. The lookup was checked end to end from the local container against the live iTunes service: storefront suggestion, title-and-artist and title-and-album searches, candidate alternatives, duration warnings for eight-second test tones, release confirmation, a kept edit without JavaScript, a keyboard retry that bypassed the cache, no match, approval without a written note, and the published tags. Sampled animation frames confirmed that rows slide during sorting and restoration, and jump without animation under reduced motion. Native htmx 4 partial requests were observed; polling stopped when work completed. This is separate from Go authorization tests and does not establish screen-reader, Safari, iPhone or Plex acceptance.

## Not delivered

- Automatic matching and the required MusicBrainz, QQ Music, NetEase, Cover Art Archive and LRCLIB integrations. Each needs current access, content-use, exact-identity and field-eligibility checks. LRCLIB is a plain and timed lyrics catalogue. iTunes lookup runs only on request, supplies the six core fields only, and does not establish identity. The saved source order has no effect yet.
- Live Lidarr notification intake, reconciliation, automatic future-import approval or source-upgrade association. Verify the running schema, release-group/release/recording/release-track distinctions and completion evidence first.
- Fingerprint lookup. `fpcalc` is packaged but unused; the AcoustID identification service needs credentials and representative matching checks.
- Verified-language Chinese conversion, classical catalogue resolution, typed-credit mapping, full-release consistency and identity replacement with explicit correction carry-forward choices.
- Metadata refresh of approved tracks, a durable provider cache, optional-field enrichment such as genre, date, artwork and lyrics, and a general external-edit repair workflow. No dummy adapters, confidence scores or inert refresh controls stand in for them.
- Plex migration, history preservation, metadata grouping, lyrics display, gapless playback or direct playback in Plexamp on iPhone. Keep production paths, mounts and services unchanged until the separate entry and migration checks in [PROPOSAL.md](PROPOSAL.md) pass.

## Publication and deployment

The source is in the private [HenryQW/music-flow](https://github.com/HenryQW/music-flow) repository. That does not authorize image publication or distribution, deployment, Plex integration or production migration. Each needs separate authorization; the licence and distribution review in [OPERATIONS.md](OPERATIONS.md#pinned-versions) also remains open.
