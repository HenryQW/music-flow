# Music Flow

Music Flow makes independent listening copies from completed music imports. This is a **working manual-import milestone, not the required full first release**. The full requirements remain in [PROPOSAL.md](PROPOSAL.md). See [DESIGN.md](DESIGN.md) for the interface and [GLOSSARY.md](GLOSSARY.md) for domain terms.

## Available now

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

## Build locally

Use a local Docker daemon, not a production daemon. These commands use Docker Desktop's `desktop-linux` context. `--context` selects the daemon context; `--tag` names the local image.

```sh
docker context inspect desktop-linux
docker --context desktop-linux build --tag music-flow:milestone .
```

The root Dockerfile pins the base images by digest and the main audio packages by exact package version. Its build context contains only application source, dependency records and the selected frontend assets. It excludes tests, media, state, credentials, local notes and the legacy source export.

### Pinned versions

| Component | Version |
| --- | --- |
| Go | 1.27.3 |
| SQLite driver | `modernc.org/sqlite v1.61.0` |
| Go TagLib | `go.senan.xyz/taglib v0.15.0` |
| Native file operations | `golang.org/x/sys v0.49.0` |
| FFmpeg and ffprobe | `7:5.1.9-0+deb12u1` |
| Chromaprint `fpcalc`, a fingerprint calculator | `1.5.1-2+b1` package; executable 1.5.1 |
| Runtime base | Debian Bookworm Slim, pinned digest in `Dockerfile` |
| Bootstrap | 5.3.8, compiled stylesheet and MIT licence |
| htmx | 4.0.0, compiled script and Zero-Clause BSD licence |

Go TagLib uses the GNU Lesser General Public License, version 2.1. The SQLite driver has a three-clause BSD licence. The Debian FFmpeg build enables GNU General Public License components. Before distributing an image, complete the dependency notice, source-availability and relinking review; this local milestone does not authorize distribution or establish that those obligations are complete.

The asset licences are beside the files in `internal/web/static/vendor/`. Assets come from the official `twbs/bootstrap` and `bigskysoftware/htmx` release tags. Bootstrap JavaScript is not needed. The dependency checksums are in `go.sum`.

The service targets Linux. On macOS, build, run and test it through Docker. The image and native file operations have been checked on Linux ARM64, the 64-bit Arm architecture, through local Docker Desktop. Other architectures and network filesystems still need checks. Exact Debian package versions must remain available in the package repositories for a fresh build.

## Run a private synthetic test

Do not point this milestone at a real library. Make completed synthetic files outside Git. The input mount must be read-only. Use separate directories or volumes for input, output and application state; none can contain another.

The following example creates a temporary password without printing it. `-d` makes a temporary directory; OpenSSL's `-hex` writes hexadecimal text. Read the password file privately when you sign in, then keep it out of logs and Git.

```sh
work="$(mktemp -d)"
mkdir "$work/input"
openssl rand -hex 24 > "$work/admin-password"
chmod 444 "$work/admin-password"
```

The temporary parent directory is private. The file mode lets the non-root container read the single mounted password file. Put your completed synthetic audio under `$work/input` before scanning.

In the command below, `--detach` runs in the background; `--name` names the container; `--read-only` protects the image filesystem; `--cap-drop` removes process capabilities; `--security-opt` forbids privilege gains; `--memory`, `--cpus` and `--pids-limit` bound resources; `--tmpfs` supplies temporary writable memory; `--publish` binds the web port only to loopback; `--mount` supplies storage; and `--env` sets a configuration value.

```sh
docker --context desktop-linux run --detach --name music-flow-test \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --memory 1g --cpus 2 --pids-limit 128 \
  --tmpfs /tmp:rw,noexec,nosuid,size=256m \
  --publish 127.0.0.1:8080:8080 \
  --mount "type=bind,source=$work/input,target=/input,readonly" \
  --mount type=volume,source=music-flow-test-data,target=/data \
  --mount type=volume,source=music-flow-test-output,target=/output \
  --mount "type=bind,source=$work/admin-password,target=/run/admin-password,readonly" \
  --env MUSIC_FLOW_PASSWORD_FILE=/run/admin-password \
  --env MUSIC_FLOW_ORIGIN=http://localhost:8080 \
  music-flow:milestone
```

Open `http://localhost:8080`. The final image runs as user and group `10001`. New named volumes inherit the image's directory ownership. For bind-mounted state and output, prepare writable directories owned by that user before starting the service. Never mount host executables into this image.

| Path | Access and purpose |
| --- | --- |
| `/input` | Read-only completed source files. No source writes or hardlinks. |
| `/data` | Writable SQLite database and process lock. |
| `/output/.staging` | Private writable work area; never mount into a player. |
| `/output/library` | Validated listening copies; a future player mount must be read-only. |
| `/tmp` | Writable temporary space, including the tag library's compiled cache. |
| Password file | Read-only, outside Git; at least 16 characters after surrounding whitespace is removed. |

Only one process may own the state and output roots. Staging and library must share a filesystem with Linux atomic rename-exchange and no-replace support. The service checks filesystem identity and fails safely if publication operations are unsupported. Input symbolic links and symbolic links in managed output paths are rejected.

Configuration is read at startup: `MUSIC_FLOW_PASSWORD_FILE` is required; `MUSIC_FLOW_ORIGIN` is the exact browser origin without a trailing slash; `MUSIC_FLOW_LISTEN` defaults to `:8080`; `MUSIC_FLOW_INPUT`, `MUSIC_FLOW_OUTPUT` and `MUSIC_FLOW_DATA` default to the paths above. Sessions expire after eight hours and are invalid after restart or another sign-in. Use an HTTPS origin, meaning encrypted web access, behind a trusted private proxy before remote use; secure cookies are enabled for HTTPS. This milestone does not configure that proxy or Tailscale. Do not expose it publicly.

`GET /healthz` returns a process health response. It does not claim that providers or a player are available.

## Review and processing

1. Select the output profile in Settings. The default is Advanced Audio Coding Low Complexity (AAC-LC), in `.m4a`, at 192 kilobits per second, stereo and 44,100 hertz. AAC is also available at 128 or 256 kilobits per second and 44,100 hertz, and at 256 kilobits per second and 48,000 hertz. MPEG Layer III (MP3), in `.mp3`, is available at 192, 256 or 320 kilobits per second and 44,100 hertz. All profiles are stereo. Settings and approvals store a profile number; new profiles are added at the end, so a saved number keeps its meaning.
2. In Jobs, confirm that the input files have completed importing, then scan. Import completion is your assertion for this milestone, not a conclusion from directory events. A scan stops after 500 audio files or two minutes; earlier successful entries remain in Review. Use a small synthetic input directory.
3. Open each track in Review. When fields are missing, select **Find metadata** to search iTunes with the title and artist, or the title and album, then choose the matching release from the listed candidates. See [Metadata lookup](#metadata-lookup). Otherwise, confirm the recording, exact edition, original credits, track position and existing optional metadata against your own evidence and enter that evidence in the manual identity field. Missing identifiers can be accepted through this explicit manual action; none are created.
4. Correct core fields as needed. Put separate artist credits on separate lines. The current source tags and proposed values are shown together, and each proposal is labelled iTunes, imported or your edit. Approve the metadata and displayed profile to queue the track.
5. The worker copies the source into staging, checks its integrity, prepares the output, writes approved tags and artwork, reads them back, checks duration and profile, and decodes the complete result before publication. Source decoder errors stop conversion; a valid previous copy remains unchanged.

Compatible AAC-LC and MP3 audio at 44,100 or 48,000 hertz with at most two channels retains its encoded audio, **even above the selected bitrate or in the other supported format**. Other supported sources are encoded from the source file, not from a published lossy copy. Free Lossless Audio Codec (FLAC) and Apple Lossless Audio Codec (ALAC) sources are supported. Video, playlists disguised as audio, multiple audio streams, unknown codecs, files above 512 mebibytes, tracks over four hours and artwork above two mebibytes are refused. Tool processes have a ten-minute execution limit and bounded diagnostic output.

At first publication, output mirrors the imported directories and filename stem. Only the audio extension can change. Rebuilds retain the recorded published stem and reuse saved approvals, artwork, lyric selection and corrections. Profile changes do not alter existing approvals or copies; select Rebuild explicitly. Source changes at the same path return to review and require confirmation of the same recording and edition before corrections carry forward. A changed source filename is a new scan entry: automatic upgrade association is not implemented.

Album and album-artist values must agree with already approved tracks in the same source folder. This is a conservative folder-level check, not release identification. It does not resolve a multi-disc release across separate folders, propagate album edits, infer classical credits or merge recordings. Every track needs its own approval. A changed recording or edition and release-wide corrections need the later release-review integration.

Pause prevents new worker starts; an active job finishes safely. Cancel applies only to queued work before publication. Skips persist on unchanged scans. A changed skipped source needs review rather than automatic processing. Retry always rechecks saved ownership and source integrity. Approval is tied to the exact source bytes, not the last scan or the presence of saved metadata. After output restoration, retry returns an unapproved source to Review instead of processing it. Records without an approved source version need explicit reapproval; pending publication journals without that evidence stay held for manual recovery. No approval is inferred for older records. The interface does not show actions for unsupported transitions.

### Metadata lookup

Lookup is available for a track in Review that has no saved approval. It runs only when you select **Find metadata** or **Retry lookup**; scanning never queries a provider. The service then sends HTTPS requests to the fixed public endpoints `https://itunes.apple.com/search` and `https://itunes.apple.com/lookup`. No credential is used, and no other address is fetched.

1. The request saves the fields, the identity note and the search controls as currently entered. A value that differs from the proposal is kept as your edit and is used for the search. An edit stays yours while you submit it unchanged, even if a chosen candidate proposes the same value; change it to the proposed value to remove it. The storefront and search field show your latest attempt, even after it failed; the status line of the kept candidates names the search that returned them. The search term is the title with the artist, or the title with the album, in the selected storefront. The storefront is suggested from the script of the title and artist; it is a search hint only. Hong Kong, Taiwan, Japan, the United States and the United Kingdom are offered. Mainland China is not, because its iTunes music search returned no results in checks.
2. Up to 25 songs are listed. Matching title, artist, album and a source duration within 10 seconds rank a candidate higher; nothing is removed or chosen automatically. A duration difference above 10 seconds is shown as a warning. Search rank, storefront and title never establish recording or edition identity.
3. **Use this** is offered for every candidate except the chosen one, matched by storefront, release and track. It looks up the candidate's release in the same storefront and confirms that it lists the track. The album and album artist come from the release, not from the track; disc and track totals come from the track, so the track total counts its own disc. The chosen candidate proposes all six core fields. Your edits stay in place, beside the iTunes value.
4. Approval with a chosen candidate records it as identity evidence, so the written note becomes optional. The approved job records whether each core field came from iTunes, the imported tags or your edit, with the iTunes track, release and storefront.

Results stay cached in memory for one hour; **Retry lookup** asks iTunes again. A release that is refused when chosen is removed from the cache, so a later choice asks iTunes again. All requests share one limit of 20 per rolling minute, following Apple's documented guidance. A failed or unreachable service is retried once; a refusal (HTTP 403 or 429) is not. Timeouts, refusals, unavailable service and unreadable data are shown on the review page and in the job history; earlier candidates, a chosen candidate and your edits are kept. A result that arrives after the review or its source changed is discarded. A new source version clears earlier lookup results, the chosen candidate, unapproved edits, the unapproved note and the latest search controls; approval clears them too, except the chosen candidate kept as evidence. The reservation for each request is never earlier than the time it is made, so an idle period does not allow a burst. History messages name the storefront and the iTunes identifiers, never the search text or tag values.

iTunes returns no recording codes, barcodes or MusicBrainz identifiers, and none are created. A storefront's digital layout does not prove a physical edition. Previews and artwork from iTunes are not fetched. Provider text is shown and written as returned: no script conversion, romanization or title changes. Lookup does not change approved metadata, and rebuilds reuse saved approvals. Apple's terms for promotional content do not explicitly cover reusing text metadata; this milestone writes it only into private local copies, and the distribution and licence review remains open.

### Job history

Each saved job state adds one event to the `history` table of the SQLite database, in the same transaction as the state change. If the event cannot be written, the state change fails like any other database error, so recovery and ownership checks still apply. An event records the time in Coordinated Universal Time (UTC), the worker attempt, the state, the job message, the output profile, the source version and the owned output paths. A processing failure names its stage, such as `Source copy` or `Publication check`; a validated output records whether the audio was encoded or kept. Messages are limited to 4 kibibytes. Approval notes, tag values and credentials are not recorded. A save that repeats the previous event, such as a rescan of an unchanged hold, adds no event.

Select History on a job row, or on a review page, to see the events. History is never deleted automatically. Jobs created before history recording show that their earlier history is unavailable; no events are invented for them, and their attempts are counted from the upgrade. Do not run an older image against data written by this version. Older images cannot use the new profile indexes and can remove the job attempt counts and history markers. A rollback requires a matching pre-upgrade backup of both the database and the complete output tree, including staging. Restoring that backup discards later changes and requires explicit approval.

### Source priority

Settings saves the complete source order in one protected request. The order must name every configured source once; otherwise the saved order is kept and shown with the error. Drag a source by the handle at the right of its row with a mouse, pen or touch. With a keyboard, focus the handle, press Space to pick the source up, the arrow keys to move it, then Space to drop it or Escape to cancel; Escape also cancels a pointer drag. Rows slide to their new places unless the system asks for reduced motion. Without JavaScript, a form below the list moves one source to a chosen position. If the server cannot be reached or the session has ended, the page restores the saved order and reports that it was not saved. Settings marks iTunes as available for lookups you request and the other sources as not connected. With one connected provider the order has no effect, and changing it never retags published copies.

## Publication, holds and recovery

Before touching published files, the service saves a journal of the old owned file set and the validated new set. First publication uses a no-replace rename. Replacement exchanges the validated file with the owned file, retaining the previous bytes in private staging. The new set is checked before obsolete owned extensions or lyric sidecars are retired. Retirement also records recoverable bytes in staging. Several file operations are **not** one atomic transaction.

A restart resumes a saved journal by checking both staged and published integrity. It does not erase unknown files, accept an unrelated collision, overwrite an external edit or recreate an externally deleted owned file. Interrupted preparation can start again from the approved source. Source deletion never deletes listening copies.

External changes cause a hold at startup, scanning, rebuild or publication checks. There is no continuous output watcher. Stop other writers before using the managed library. Do not change parent directories or staging while the service runs. If a file changes during an atomic exchange, the changed bytes remain in staging and the job stops for review.

The current safe action is to restore the recorded files from your own backup and select Check and retry, or retain your external files outside this managed workflow. Ownership transfer and an in-app external-edit repair decision are **not implemented**. Do not delete the database or journal to bypass a hold. A collision after approval must be resolved outside the application without overwriting the unrelated file.

Successful jobs remove only known, unchanged private staging files after the completed state is durable. Failed stages and stages orphaned before a journal was saved remain private for inspection. There is no automatic age-based cleanup. Stop the service and inspect the database and file ownership before removing such files; never delete staging that a pending journal needs.

### Backup and restore

Stop the local service cleanly with `docker --context desktop-linux stop music-flow-test`. Copy the whole state volume and output volume together, including staging and all SQLite companion files. Keep the source files and password separately. Restore the complete pair while the service is stopped, preserve ownership for user `10001`, then start one instance with the same roots. Do not restore the database alone over newer output. There is no online backup endpoint or production recovery procedure in this milestone.

## Checks

Go tests cover approval gates, saved corrections, source-upgrade review, compatible encoded-audio preservation, immutable originals, persistent skips, collisions, external edits/deletion, interrupted file-set replacement, obsolete-file retirement, root separation, unauthorized mutations, job history across retry, rebuild, rescan and restart, source-order validation, conversion with every output profile, and metadata lookup. Lookup tests use a local test server for iTunes responses: title and artist or title and album searches, release album artists and per-disc totals, ranking, cache and retry, rate limiting, refusals, unavailable service, unreadable data, no match, stale results, new source versions, preserved edits and candidate-backed approval through publication of real audio. They generate synthetic media in temporary directories. No browser test framework or fixture media is included.

For a machine without Go or audio tools, run the tests inside the pinned Go image. `--rm` removes the temporary container; `--workdir` selects the project directory; `sh -ec` stops on an error and executes the supplied command. Capture the noisy package installation outside the repository.

```sh
log="$(mktemp)"
docker --context desktop-linux run --rm \
  --mount "type=bind,source=$PWD,target=/src" --workdir /src \
  golang:1.27.3-bookworm@sha256:972b4110ba0f47539a975c31e52c64765e1ff19f2d74469ae4a595c6676e80a5 \
  sh -ec 'apt-get update -qq && apt-get install -y --no-install-recommends ffmpeg=7:5.1.9-0+deb12u1 && go test ./... && go vet ./...' \
  >"$log" 2>&1
result=$?
if [ "$result" -eq 0 ]; then tail -n 20 "$log"; else tail -n 80 "$log"; fi
printf 'Check exit status: %s\n' "$result"
```

Here `-qq` reduces package-manager output; `-y` confirms the package installation; `--no-install-recommends` excludes optional packages; and `tail -n` limits displayed lines.

Implementation evidence includes native tag writes on `.m4a`, `.mp3` and `.flac`: Chinese text, separate artists, numbering, artwork, lyrics and separate identifiers survived; encoded audio was unchanged. The local final container was checked with synthetic input, a read-only image and source mount, non-root execution, manual approval and restart.

Actual headless Chrome checks used the installed browser's native developer interface, not a browser test framework. Sign-in, Jobs, Review and Settings were checked at desktop and phone widths, including keyboard focus across status updates, validation errors, retained form values, a paused queue, approval, publication, technical failure/retry, collision holds, changed-source review, ordinary form submission with JavaScript disabled, job history pages, profile choice, and source-order changes by mouse drag, touch drag, keyboard pickup, move, drop and cancellation, and the no-JavaScript move form, including offline, rejected and signed-out failures. The lookup was checked end to end from the local container against the live iTunes service: storefront suggestion, title-and-artist and title-and-album searches, candidate alternatives, duration warnings for eight-second test tones, release confirmation, a kept edit without JavaScript, a keyboard retry that bypassed the cache, no match, approval without a written note, and the published tags. Sampled animation frames confirmed that rows slide during sorting and restoration, and jump without animation under reduced motion. Native htmx 4 partial requests were observed; polling stopped when work completed. This is separate from Go authorization tests and does not establish screen-reader, Safari, iPhone or Plex acceptance.

## Not delivered by this milestone

- Automatic matching and the required MusicBrainz, QQ Music, NetEase, Cover Art Archive and LRCLIB integrations. Each needs current access, content-use, exact-identity and field-eligibility checks. LRCLIB is a plain and timed lyrics catalogue. iTunes lookup runs only on request, supplies the six core fields only, and does not establish identity. The saved source order has no effect yet.
- Live Lidarr notification intake, reconciliation, automatic future-import approval or source-upgrade association. Verify the running schema, release-group/release/recording/release-track distinctions and completion evidence first.
- Fingerprint lookup. `fpcalc` is packaged but unused; the AcoustID identification service needs credentials and representative matching checks.
- Verified-language Chinese conversion, classical catalogue resolution, typed-credit mapping, full-release consistency and identity replacement with explicit correction carry-forward choices.
- Metadata refresh of approved tracks, a durable provider cache, optional-field enrichment such as genre, date, artwork and lyrics, and a general external-edit repair workflow. No dummy adapters, confidence scores or inert refresh controls stand in for them.
- Plex migration, history preservation, metadata grouping, lyrics display, gapless playback or direct playback in Plexamp on iPhone. Keep production paths, mounts and services unchanged until the separate entry and migration checks in PROPOSAL.md pass.

No deployment, image publication or repository publication is part of this milestone.
