# Music Flow operations

This guide covers the local build, a private synthetic run, configuration, review, processing, recovery and checks. Delivered scope and gaps are in [MILESTONES.md](MILESTONES.md). Run every command from the repository root, not from `docs/`. The build context is the repository root.

## Continuous integration

Pull requests and pushes to `main` run the full Linux suite. A new pull request commit cancels older runs for that pull request.
Four runners share the flow tests. One runner runs the web tests. Each group takes equally spaced names from Go’s sorted list and runs each selected test with all its subtests.
One package test process uses about one core. Each group builds the test binary once, then runs one process for each core. Each process gets an equal share of the group’s test names. Set `TEST_SLICES` to change the process count.
One runner checks formatting, runs `go vet`, tests the other packages, and builds the production image. The `linux` check requires every group to pass.
The workflow can use 6 runners at once. Groups wait when fewer runners are available.

The [serial GitHub run](https://github.com/HenryQW/music-flow/actions/runs/46290123442) took 55 minutes and 18 seconds. An earlier layout with 19 runners used about 91 runner-minutes in [one run](https://github.com/HenryQW/music-flow/actions/runs/47043322926). Each of those runners used one of its four cores, and each repeated the container build and the compile.
Local Linux validation at commit `c3ba13dd` covered all five test groups with four cores each, including 1,734 top-level flow tests and 285 web tests.
The longest local test group took 510 seconds, with module download and compile time. GitHub also spends time waiting for runners and building containers.

To reproduce one group inside the Linux test environment, run `bash .github/ci/test-group.sh flow 1 4` or `bash .github/ci/test-group.sh web 1 1` from the repository root.
Use `bash .github/ci/test-group.sh other 1 1` for the formatting, static analysis, and other package tests. The workflow builds the production image separately.
The browser test (`TestBrowser...` in `internal/web`) needs Chrome or Chromium on Linux. Set `MUSIC_FLOW_TEST_BROWSER` to the path of the program and run `go test ./internal/web -run TestBrowser`. Without the variable the test is skipped. The workflow runs it with the Chrome of the runner, so that browser version is not pinned.

## Numeric iTunes collection discovery

Open the separate numeric collection page from unapproved Review.
Choose one listed storefront and enter only a positive canonical decimal collection identifier.
Give separate lookup consent; use the retry button only to bypass cache.
Save unsaved main-form edits separately before leaving Review. The page asks before a link, a reload or another form loses them.
Read the latest attempt separately from retained candidates and the earlier selection.
Both approval paths retain the protected numeric outcome, including failures, in separate approved provenance.
Use separate native revalidation when candidate metadata changes, even if its identifiers are unchanged.
A refused revalidation keeps earlier selection and field decisions.
After numeric selection and Traditional search, matching identifiers alone do not mark changed song evidence Chosen.
Use the existing Use this action for changed comparable song evidence.
That explicit action uses fresh strict native evidence, keeps numeric provenance and clears prior field decisions only on success.
An ordinary search supplies no new collection-wrapper authority; unchanged comparable songs remain Chosen.
Select a candidate through the existing native revalidation action; review title, artist and processing permission separately.
A numeric-backed title or artist capacity refusal preserves the earlier review and all evidence without truncation.
Numeric artist review uses the same ceiling after an explicit different-identity decision, while keeping the prior approval intact.
A restricted Apple Music album link may also supply the collection identifier. The service does not fetch the supplied link; trusted association and edition-completeness authority remain separate.
An explicit null in a modeled numeric provider field now fails; supported omission and numeric zero keep their existing meaning.
The failed attempt keeps earlier candidates and independent decisions; retry can request the same identifier without reusing malformed data.
VERIFIED: Current targeted offline synthetic tests, scoped static analysis and formatting passed.
Ordinary text search cannot reset corrupted or missing numeric evidence.
Stop when the numeric integrity check refuses the saved state.
Do not treat a new search as evidence repair or renewed field consent.
A late result preserves external unversioned changes, including removed numeric records.
Valid text search retains numeric attempt/selection provenance and marks new candidates as ordinary search evidence.
A numeric-backed text-search start must fit the existing projected-job ceiling before submitted edits save or any request starts.
The same guard checks final success and failure records, including cached responses.
A final capacity refusal keeps the valid committed draft/search controls and the exact earlier lookup and decisions.
It saves no fabricated result or oversized failure audit. Unrelated initial-library preparation remains available.
VERIFIED: Current D167 focused tests, scoped static analysis, formatting and focused flow race checks passed.
Earlier D163, full-suite and browser evidence predates D167; full-suite and browser validation remain open for this candidate.
See [exact forms, lifecycle, limits, checks and open verification](ITUNES-COLLECTION-DISCOVERY.md).

## Published artist-priority refresh

VERIFIED: The separate Refresh artist action uses only complete independently saved artist authority for the exact approved source path and hash.
Confirm its displayed order and unchecked lookup consent first.
Review the exact saved and proposed arrays and raw credit evidence before separate application.
MusicBrainz needs new original-credit, representation and non-classical applicability decisions.
Manual artists and classical mappings remain protected, including equal text.
Older evidence from an upgrade or source link cannot authorize another source.
The action queues normal validated replacement and keeps the previous files until validation.
See [complete authority, forms, limits, lifecycle, checks and remaining blockers](PUBLISHED-ARTIST-PRIORITY.md).

## Latest local container checks

The root Dockerfile built local image `sha256:df114c40b15de8e69cca7cdcb59f57f4f40071916dcf1c5777de911f13d0865f` from a non-atomic snapshot. Five sequential source and snapshot manifests matched. A synthetic service test required separate consents and published generated FLAC audio. A rebuild forced MP3 audio into a staged `.m4a` file under an AAC profile. The service refused the codec mismatch before creating a journal. The source and previous output hashes stayed unchanged. The test stopped the service before inspecting the database. The build was local; build-time network isolation was not established. See `/tmp/music-flow-codec.kCKrWVba/REPORT.md`. This is one synthetic case, not real-media, player or production acceptance.

The root Dockerfile built local image `sha256:bd2ae7600fbe9b20299a5911a8f67596752cdcf69e284069652fd48e2f60698c` from a non-atomic snapshot. Snapshot and checkout manifests matched at five observations. With networking disabled and source and root read-only, the service required separate consents and published generated 48,000-hertz AAC under a 44,100-hertz profile. The source bytes and encoded audio packets stayed unchanged. The test stopped the service before inspecting its database. This image predates the codec-validation correction. It did not test transcoding, interrupted recovery, players, real media or production. See `/tmp/music-flow-rate.tAXddlTW/REPORT.md`.

An earlier root Dockerfile built locally as image `sha256:1650b9abf3302adf8d6a792f74a9181bf4d4306b7d7b4c8163ef1eac51755ba1`. A separate synthetic test on the earlier image `sha256:85268b6e4ab569977a338ec7eb5943bc967945e1ba1c4adddffb3fc7882da27a` stopped the encoder during preparation and killed the service before its publication journal existed. On restart, the service retried the saved approval and published a validated copy. The source hash stayed unchanged, and the output's AAC packet hash matched an independent encode. Two earlier harness attempts failed before the successful run. This check did not interrupt journal creation, output replacement or recovery from those stages. See `/tmp/music-flow-interruption.s8sMWEH2/evidence/summary.txt`.

A separate synthetic test used the earlier image `sha256:c7e3056611e978aa522665936e0645918464006ad2e30987ee4e484d15abcb26` and stopped the service after it saved a publication journal. The stopped database named a staged file whose hash matched the journal. After restart, the job published a validated copy and the source hash stayed unchanged. The output packets matched a reference made with the same encoder. This single run did not interrupt replacement of an existing output or test power loss. See `/tmp/music-flow-journal-host-stop.bocqg6pu/evidence/summary.txt`.

A separate synthetic replacement test used the earlier image `sha256:9eaa88a34d999690a1bf3fb86b42a4d1652c631be56c74988aad1cc32c68d054`. The stopped database held a journal for the new staged file, while the previous owned output was still in place. After restart, the corrected output was published with its new ownership record. The source and an unrelated file stayed unchanged. This test stopped before the file exchange. It did not test interruption after the exchange or power loss. See `/tmp/music-flow-replacement-stop.F8vdllGh/REPORT.md`.

A later synthetic replacement used local image `sha256:03fe58c087dacf9578232244f1ebfaa352a1fef980935397c9414df182a9f8fc` and generated audio. The unmodified service ran as a child of a task-specific shell, not as process ID 1. The test stopped the child after the file exchange. The stopped journal matched the new destination and the old staging file. Restart queued the saved approval, prepared a replacement and published it. The source and an unrelated file stayed unchanged. The 208 included runtime build inputs matched the checkout at the recorded comparisons. This does not test power loss, default process-ID-1 signals, real media, players or production. See `/tmp/music-flow-postexchange-child.aLerKfu9/REPORT.md`.

A network-isolated container used that image, built before the ordinary candidate comparison change, with generated audio, read-only input and root, user 10001 and no extra capabilities. The service refused each missing consent and published after separate processing and import-complete consent. The Advanced Audio Coding (AAC) output matched an independently encoded reference after decoding; the source and output hashes stayed unchanged across a graceful idle restart. The output also contained an encoder tag. This check did not exercise album or artist conversion, cleanup failure, interrupted publication, real media, providers or player playback. The commands and evidence are in `/tmp/music-flow-publication-check.IFHXK8ia/evidence/summary.txt`; temporary files can expire. The test helper retries only the specific startup-scan-busy response for up to 10 seconds.

The exact root Dockerfile build initially failed with networking disabled.
The `go mod download` layer needed an uncached module.
The Debian package-install layer was cancelled, so its offline availability was not established.
A later network-enabled local build succeeded with `docker --context orbstack build --progress=plain -t music-flow-task-check:local .`.
The local image ID is `sha256:c843599eff906073649ee97c2e1a0089bdf64bebd32e2172ae573a4c364db1ab`.
This build did not publish the image.
A network-isolated container from that image started with empty input, a read-only root filesystem and temporary state and output.
`GET /healthz` returned HTTP 200 and the process ran as user and group 10001.
A second network-isolated run used the real HTTP service and a generated three-second Free Lossless Audio Codec (FLAC) source.
The service refused approval without the completed-import confirmation, then published an M4A after both confirmations.
FFprobe reported the expected synthetic title, artist, album, album artist, disc and track tags and a stereo AAC stream at 44,100 Hz.
Decoded output matched a separately encoded reference; the source and output checksums stayed unchanged across a graceful idle restart.
An independent decode produced 532,480 bytes of audio and confirmed the output tags and both file hashes.
The runtime used read-only input and image filesystems, temporary state and output, no published port and user 10001.
The full commands and hashes are in `/tmp/music-flow-exact-kHHecYiU/REPORT.md`; that temporary file can expire.
This check did not test a player, real media, external providers or interrupted publication.

A separate offline runtime check used the pinned Go toolchain, cached dependencies and a fresh application binary.
Its alternate base was `music-flow-check:dev`, not the release image.
The alternate base included development tools and matched the pinned audio and certificate package versions.
That earlier alternate check used a different image.

| Check | Result |
| --- | --- |
| Isolation | The application ran as user and group 10001, with a read-only root and no network. |
| Authentication and consent | A generated account signed in. Missing completion or processing consent was refused without state changes. |
| Synthetic publication | One generated FLAC source was approved and published as M4A through the normal worker. |
| Tags and audio | Native read-back matched core fields. Encoded and decoded output matched a separately encoded reference. |
| Restart | The job, approval, History, empty queue and output stayed unchanged after a graceful restart. |
| Source | The complete synthetic source checksum stayed unchanged through publication and restart. |

An earlier alternate runtime attempt failed before startup because its logging settings conflicted.
The corrected retry preserved isolation. A case-sensitive test-helper assertion also needed correction.
Both failures and the final evidence are in `/tmp/music-flow-alternate-76139d7c.NaiSGy/evidence/REPORT.md`.
Temporary evidence can expire; this section records its scope and limits.
Real media, player compatibility, interrupted publication and production acceptance remain unverified.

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
| Chromaprint `fpcalc`, a fingerprint calculator | `1.5.1-2+b1` package; executable 1.5.1; packaged but not used (see [AcoustID fingerprint check](#acoustid-fingerprint-check)) |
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

The AcoustID application key is optional. Without it, the fingerprint check shows that it is not set up and sends nothing. To set it up, write the key that AcoustID issued for a registered application to a file such as `$work/acoustid-key` with mode `444`, without printing it. Then add `--mount "type=bind,source=$work/acoustid-key,target=/run/acoustid-key,readonly"` and `--env MUSIC_FLOW_ACOUSTID_KEY_FILE=/run/acoustid-key` to the command below. Do not use the temporary demonstration key from the AcoustID documentation, and never put a key in Git, logs or a shared draft.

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

Automatic matching is on by default and sends track titles and artist names to MusicBrainz and iTunes at the first scan. For a run without provider calls, add `--dns 127.0.0.1` to the command, which stops name resolution in the container, then select **Stop automatic matching** in Settings.

A kernel can lack a resource limit. Linux 4.4, for example, has kernels without the CPU quota: Docker then refuses `--cpus` and does not start the container. Without the process limit, Docker prints a warning, ignores `--pids-limit` and starts the container. Remove `--cpus` there, keep `--memory`, and limit the load in another way, for example with one test at a time.

Give each test track its own folder when the albums differ. Tracks in one folder are compared as one release, so different albums in one folder need extra review.

Open `http://localhost:8080`. The final image runs as user and group `10001`. New named volumes inherit the image's directory ownership. For bind-mounted state and output, prepare writable directories owned by that user before starting the service. Never mount host executables into this image.

| Path | Access and purpose |
| --- | --- |
| `/input` | Read-only completed source files. No source writes or hardlinks. |
| `/data` | Writable SQLite database and process lock. |
| `/output/.staging` | Private writable work area; never mount into a player. |
| `/output/library` | Validated listening copies; a future player mount must be read-only. |
| `/tmp` | Writable temporary space, including the tag library's compiled cache. |
| Password file | Read-only, outside Git; at least 16 characters after surrounding whitespace is removed. |
| AcoustID key file | Optional, read-only, outside Git; one key of 1 to 128 visible ASCII characters after surrounding whitespace is removed. |

Only one process may own the state and output roots. Staging and library must share a filesystem that supports Linux no-replace renames. Music Flow tries atomic exchange first for a same-name replacement. When the filesystem lacks exchange, a new journal can move the previous copy into private staging, then install the corrected copy. The library path is absent between these moves. Recovery checks both copies by hash and preserves an intervening file. Older pending journals still require exchange. The service checks filesystem identity and fails safely if publication operations are unsupported. Input symbolic links and symbolic links in managed output paths are rejected.

Source, lyric-file and owned-output reads use Linux `openat2` with `RESOLVE_BENEATH` and `RESOLVE_NO_SYMLINKS`: the open refuses a symbolic link in any path component, even if the path changes after an earlier check. On Linux 5.6 or later the seccomp profile (the kernel system-call filter of the container runtime) must permit `openat2`; older kernels use the walk described below. Docker 29.8.2 with its built-in profile on kernel 7.0.14 does. At startup the service opens the input root this way, read-only, and decides once which method it uses:

| Startup result | Method |
| --- | --- |
| `openat2` works (Linux 5.6 or later) | One `openat2` call for each open. |
| `openat2` returns `ENOSYS` (kernel or seccomp profile lacks it, for example Linux 4.4 on the NAS) | A walk, logged once at startup: each parent opens with `O_PATH` and `O_NOFOLLOW` and must be a directory, the last name opens with `O_NOFOLLOW`, and a symbolic link at any position fails with ELOOP. |
| Any other error, such as `EPERM` from a seccomp denial | The service does not start. |

The walk refuses absolute paths, `..` and empty paths below a root. It makes several lookups instead of one, so a directory renamed out of the root after the walk opened it can still be read from; `openat2` has the same exposure only within one call. Each parent costs three system calls (open, status check, close). Tests run the walk against real `openat2` results, and `MUSIC_FLOW_TEST_OPEN_FALLBACK=1` runs the whole `internal/flow` package with the walk.

A read opens without blocking and without taking a controlling terminal, then refuses any file that is not regular. A FIFO therefore cannot block the service. The open of a device file still reaches its driver before the refusal. Docker's default device control refuses most devices before the driver (a probe refused memory and virtual-terminal nodes), but it permits the console, terminal, null and random devices. A device node that a host administrator puts in the input or output storage can therefore have driver open and close effects, for example on a serial console. The service cannot create device nodes, because it runs without capabilities. Do not put device nodes in these storage areas.

Configuration is read at startup: `MUSIC_FLOW_PASSWORD_FILE` is required unless `MUSIC_FLOW_DISABLE_WEB_SIGN_IN=true`; `MUSIC_FLOW_ACOUSTID_KEY_FILE` is optional and, when set, must name a readable key file or the service does not start; `MUSIC_FLOW_LIDARR_URL` (Lidarr base address, http or https, no user information, query or fragment) and `MUSIC_FLOW_LIDARR_API_KEY_FILE` (a read-only mounted file with the Lidarr API key) are optional but must be set together; when set, the key file must be readable or the service does not start. The app only sends `GET /api/v1/queue` with the key in the `X-Api-Key` header, ignores proxy variables and follows no redirects. The key has full Lidarr access, a risk the administrator accepted. Without them, every automatic-intake queue check fails visibly; `MUSIC_FLOW_ORIGIN` is the exact browser origin without a trailing slash; `MUSIC_FLOW_LISTEN` defaults to `:8080`; `MUSIC_FLOW_INPUT`, `MUSIC_FLOW_OUTPUT` and `MUSIC_FLOW_DATA` default to the paths above. Sessions expire after eight hours and are invalid after restart or another sign-in. Use an HTTPS origin, meaning encrypted web access, behind a trusted private proxy before remote use; secure cookies are enabled for HTTPS. This milestone does not configure that proxy or Tailscale. Do not expose it publicly.

Set `MUSIC_FLOW_DISABLE_WEB_SIGN_IN=true` only when a trusted private access layer protects every browser request. Anyone who can reach the service can read data and change settings in this mode. The default, an unset value or `false`, requires administrator sign-in. Other values prevent startup. When enabled, the administrator password file is not read; restart without the option to restore sign-in. Same-origin checks and request tokens still protect browser writes, including during startup. Lidarr notifications retain their separate machine credential and configuration.

Sign-in allows ten failed attempts per directly connected IPv4 address or IPv6 `/64` subnet in a one-minute window. A service-wide limit of 100 failures bounds distributed attempts and memory use. Successful sign-ins and requests from a peer already at its limit consume no further allowance. Clients behind one reverse proxy share its allowance. The service uses the connection address and ignores forwarding headers.

### Health and a failed start

`GET /healthz` needs no sign-in and gives no private detail:

| Answer | Meaning |
| --- | --- |
| 200 `ok` | Startup succeeded, and the database worked in the latest scan. |
| 200 `starting` | Startup checks run. A large library can need minutes. Do not restart. |
| 503 `startup failed` | Startup failed. The service does no work until a person acts. |
| 503 `the database failed in the latest scan` | The service runs, but a database read or write failed in the latest scan. The next scan without such a failure returns the answer to `ok`. |

`ok` does not test the storage at the time of the request. Each scan reads and writes the database, normally at least every five minutes; the answer repeats that result. While scans are held for Scan recovery, each pass only reads its scan records. The answer does not cover a part of the database that the scan does not use. It says nothing about providers, the worker pause or held jobs, and nothing about the source and output storage: Songs shows these.

After a failed start, each page shows the reason and what to do after sign-in. The log has the same text on the line `startup failed:`. The process stays alive, so the page stays available. It does not try again: repair the problem, then restart the service.

A restart does not repair a failed start. Do not connect a red health answer to an automatic restart:

- The image has no `HEALTHCHECK`. Let a monitor read `/healthz` and send a message.
- Docker restart policies such as `--restart unless-stopped` act only when the process ends. They do not act on health, so they are safe here.
- Do not use a tool that restarts unhealthy containers, and do not use `/healthz` as a liveness probe of an orchestrator. Both restart the container again and again. A readiness probe is correct.

### Start with a new database

Music Flow is in beta. The database has a format number, and a change to a table or a saved record can raise it. There is no conversion: the service refuses a database with another number, does not write to it, and says so on the page and in the log. Then:

1. Stop the service.
2. Keep the whole data folder and the whole output folder together as a backup. The old database is the only record of approvals, corrections and pending publications.
3. Start the service with a new, empty data folder and a new, empty output folder.

A new database does not own files that an earlier database published. When you use the old output folder again, each track whose file already exists stops with a collision, and private copies of the earlier database stay in `.staging`. To go back, stop the service and start the earlier image with the backup pair.

## Worker shutdown between file reads

VERIFIED: Source copying and the pre-journal Ownership check and Source recheck hashes receive the worker context.
They stop between reads and save Queued with the existing approval, ownership, profile and complete retry budget.
Ownership interruption creates no stage; Source recheck interruption retains prepared private files without creating a journal or changing published files.
A later fresh attempt uses normal validation and publication without a new approval.
Actual missing or changed hashes remain safety holds; actual permission failures remain technical failures, not shutdown retries.
A prior cancellation can stop ownership hashing before a later source problem is reached; a fresh attempt must still check that source.
Classical source recheck follows journal creation and also runs during recovery; its final source guard remains synchronous and unchanged.
A single blocked kernel read, syscall or lock wait still cannot be cancelled by these between-read checks.
Other synchronous integrity passes, later copies and no-context callers remain separate work.
VERIFIED: Focused offline tests, relevant race checks, scoped static analysis and formatting passed.
NOT CHECKED: Current full-suite validation and independent review remain pending until Main accepts this extension.
Earlier full-suite evidence covers only the preceding source-copy candidate.
See [exact regressions, offline checks and remaining limits](WORKER-SHUTDOWN.md).

## Input discovery

Discovery starts with the service. After each scheduled pass, it waits five minutes before the next pass. **Scan now** in Overview uses the same engine. Only one scan can run at a time; a second request reports that a scan is running. Pausing the publication worker does not pause discovery.

```mermaid
flowchart LR
    A[Startup, timer or manual scan] --> B[Bounded discovery pass]
    B --> C[Save discovered track]
    C -->|Automatic matching enabled| M[Check recording evidence and try search variants]
    M -->|Recording established| D[Confirm import and approve processing]
    M -->|Ambiguous or exhausted| R[Manual matching]
    C -->|Automatic matching disabled| R
    R --> D
    D --> E[Normal queue, validation and publication]
    B --> F[Save continuation and bounded status]
    F --> B
```

- Each pass attempts at most 500 supported audio paths or 2,000 new directory entries, with a two-minute context deadline. Each file has a 30-second context deadline. It reads `.flac`, `.m4a`, `.mp3` and `.wav` files, ignores hidden directories, skips symbolic links, and refuses non-regular source files. WAV intake accepts only `pcm_s16le` and `pcm_s24le`; other WAV codecs report an inspection error without creating a job. See [WAV intake validation](WAV-INTAKE-VALIDATION.md) for the synthetic checks and their limits. Input paths and bytes never change.
- The `discovery` database row saves the traversal position, counts, last error and last successful full traversal. `CursorBytes` preserves the exact filesystem bytes instead of storing the position as text. This keeps the traversal order across restart even for names that are not valid UTF-8, the Unicode text encoding. Audio with invalid text in any path component is reported with escaped bytes and skipped; it never becomes a job with a changed source path. Older text-only checkpoints restart the traversal instead of trusting a position whose original bytes cannot be established. Later passes continue in directory traversal order, including after restart. Invalid files advance the position so later files can be found. When shutdown or the two-minute pass deadline stops a pass during a file, the position stays before that file, and the next pass reads it again. This is the normal course for a large library: the pass shows as **partial** without an error, and the next pass, five minutes later or with **Scan now**, continues. A pass that ends where it started shows **partial** with the problem that it reached no new file or folder. If that message stays, the storage is too slow or one folder has too many entries, and the files after that position are not seen. The latest file error stays beside this message, until a scan reads that file or a traversal ends without an error. A second stop in a row at the same file records an error and moves the position past it, so one file that always stops the pass cannot stall discovery. New files behind the saved position wait for the next full traversal. A source deletion never deletes a job or a listening copy. A separate bounded pass checks published/skipped owned output when sources are absent or unreadable, including selected inaccessible-ancestor cases. A permission error remains a separate `SOURCE` diagnostic, even after a proved output discrepancy creates Held. Unobservable source details remain unknown; unsafe or stale evidence cannot authorize a hold. See [exact output-integrity scope, fairness, evidence and open gates](DISCOVERY-OUTPUT-INTEGRITY.md).
- Overview and Songs show **running**, **partial**, **error** or **complete**, with counts and the latest error, limited to about one kibibyte. In Songs, **Files that the scan refused or could not check** lists each such path with its own reason, in path order, up to 500 paths and with the total count. The reasons name no private folder and no memory address of a tool; messages of failed publications follow the same rule. A path leaves the list when a scan can read it, or when a complete traversal no longer finds it. The scan does not follow a symbolic link, to a folder or to a file. A link is no error: the traversal can be complete, the status shows how many links it skipped, and **Links that the scan skipped** lists each one with its reason, up to 500 paths. Music that is only behind a link is not seen; put the real folder or file into the source folder. For the reason, the service reads only the type of the target (folder or file) and never its content. In a container, the target of a link often is not mounted; the reason then says that the service cannot reach it. The list leaves out hidden links, except hidden links with an audio extension that are not to a folder, and links to a file without an audio extension, such as a cover image. The service remembers a file that it refused for its content, and makes no new private copy of it until its size, time or content changes. To force a new check of an unchanged file, change its modification time (`touch`) or restart the service. A stopped check, a missing tool or a system error, such as too little memory, is not remembered. A failed or partial traversal does not update the last-complete time. A traversal whose only errors are refused files is complete, shows how many files it refused, and updates that time. Complete means only that the traversal reached its end and could check each file, not that importing finished or identity was verified. A restart changes an interrupted running status to partial, with a message that the scan was interrupted and the latest error; the message goes when the next pass moves on or ends the traversal. Manual Scan can continue a partial traversal immediately. When **Scan now** reaches the end but refused files, Songs says that the scan finished and how many files it refused. The answer also gives the number of skipped links and names the first one. Only a file that the service could check counts as refused in this message: its content, size or name is the cause. An answer that the action did not complete means that the scan stopped, that a file or folder could not be read or checked, for example because the permission is missing, the staging disk is full or a media tool failed, that a database write failed, or that the output check or a Lidarr report check failed.
- A cover in a source file goes unchanged, byte for byte, into the listening copy. It can have at most 16 MiB, the largest picture that a FLAC file can hold, and 50 million pixels, for example 7,000 x 7,000. The scan refuses a file above a limit, and a file whose cover it cannot read. It reads covers in JPEG, PNG, GIF, BMP, TIFF, JPEG 2000 and still WebP format. It refuses animated WebP, ICO, TGA, PPM, SVG and HEIC covers, arithmetic-coded JPEG covers, JPEG covers with extra bytes before the start of the picture, and damaged pictures whose size cannot be read. The reason says so; embed a normal JPEG or PNG cover in the source file. Music Flow never scales a cover: the listening copy grows by the size of the cover, and the approval stays bound to its SHA-256. The size of a JPEG or PNG cover comes from its header. For each other format, FFmpeg gives the size and gets the same pixel limit. FFmpeg also decodes covers when it opens a file, so each FFmpeg call has this limit; a decoded cover at the limit needs about 150 to 400 MB of memory, by its color depth. Damaged EXIF data in a cover is no reason to refuse a file. A WebP or TIFF cover also goes unchanged into an M4A copy, but FFmpeg finds no cover in that copy, so players may not show it; embed a JPEG or PNG cover instead. Covers from the Cover Art Archive keep their own limit of 2 MiB.
- Review shows the cover of the source file beside the title, with its size, or the words **No cover in the file**. The page reads the picture from the source at that moment and shows it only when it has the size and the SHA-256 that the scan saved. After a change of the source, or for a format that a browser cannot show (TIFF, JPEG 2000), a text replaces the picture. When you selected a Cover Art Archive image, the approval panel shows both pictures side by side.
- Lyrics in a source are timed when each line with text has a time stamp. Header lines above the first time stamp, such as `[ti:Title]`, `[ver:v1.0]` or `[x-tool:Name 2]`, and a byte-order mark do not change that. The header is a name of up to 32 letters, digits, `_`, `-` or `#`, then a colon and any text. An untimed line after the first time stamp makes the text plain, as before. A track that an earlier version scanned keeps its saved lyrics until the scan reads a changed source.
- A listening copy has no chapters. The chapters of a source, for example from the cue points of a WAV file, are the marks of a whole-disc file, and the approval does not review them.
- Hashing, copying, media inspection and output checks run outside the job-state lock. New or changed media is inspected only in a private staging copy. Before saving, discovery checks the actual source hash again, then checks its file identity, size and modification/change times under the lock, along with the job revision and state. A concurrent decision discards the result. Approval independently checks its revision and actual source hash.
- Unchanged jobs are not saved again. Approved metadata, manual corrections, skips for the same source version, links and their cancellation window, membership, ownership, previous output and external-edit holds stay. Queued or active work and every pending publication journal are left untouched. A changed source needs a new review; it cannot establish a same-edition upgrade or inherit a skip. An output change holds the track even when its source also changed.
- After a complete error-free discovery pass, an untouched new review can automatically link to one published track when its missing approved source has identical bytes. A later scan can also link changed bytes when the incoming saved recording identity draft and the owner's accepted identity independently establish the same recording, release and release-track position. The pass validates both evidence records and refuses multiple eligible owners or reviews, hardlinks, a present old source and changed source or output. It uses the normal link transaction; the old output and corrections remain, and the new source still needs explicit approval. The additional check handles at most 1,000 jobs, 2,000 directory entries and 500 audio paths. Larger libraries and ambiguous matches stay in ordinary review.
- Use **Approve** or **Approve and open next** after importing finishes and the downloader stops writing the source. History records the approval and its time. Saving a prepared initial review has its own explicitly labelled button. Each action requires its own completion value. Rebuild and refresh keep their existing current-source approval checks.
- Normal completion, errors and cancellation attempt to remove each private scan copy. Publication checks also create private `check-` copies. Duration lookups and fingerprint checks create private `lookup-` and `fingerprint-` copies. A hard process stop or cleanup failure can leave an entry; [startup removes what is provably its own](#private-copies-after-a-hard-stop). Failed removal of any of these private copies logs the generated directory name and available system error, even if cancellation or a later report hides the path error. Logs can be unavailable or expire and are not a recovery record. Songs checks up to 1,000 immediate staging names independently of discovery and Lidarr. It separately reports matching `scan-`, `check-`, `lookup-` and `fingerprint-` names, publication `job-` names, and incomplete checks. It reports these names even when a database error prevents Songs from loading. The check reads no entry contents and establishes neither ownership nor whether an entry is active. A publication entry may be active, held, archived or left over. Do not remove publication staging: it can contain a journal or retained evidence. No matching names do not prove staging is clear: renamed or unidentified leftovers may exist. The result can change during the check. Startup first logs that staging has not yet been checked. After it opens the separated output root, it logs the same bounded inventory before opening the database. Missing, unreadable or linked staging is reported as incomplete; this inventory creates and removes nothing. Storage calls can stall, so the name limit is not a time limit. Authenticated startup status stays available while startup waits. After storage writes are admitted, shutdown waits for startup to finish. Stop the service before you inspect private staging. The advisory makes no deletion decision. Shutdown cancels scan and request contexts and waits for discovery, handlers and publication before closing state or filesystem roots.

Duration lookup and fingerprint snapshot copying and hashing check the request context between reads. Cancellation during a copy stops it before the media tool starts. The synthetic `TestMetadataSnapshotStopsOnCancellation` cancels after a partial copy and checks cleanup and source integrity. A negative control that checks only before copying fails that test. A single filesystem read can still wait for storage.

The current cleanup removes only its created snapshots and removes each `scan-`, `check-`, `lookup-` or `fingerprint-` directory when empty. It preserves existing destinations and unexpected sibling entries. The service keeps each created copy open. Before removal it moves the name to a random private name in the same directory and compares the file with the open copy. When another process replaced the file, the service returns the name, keeps the file and logs the generated directory name; a kept scan copy also holds scans in Scan recovery. A stop between the move and the removal can leave a private copy with a `.remove-` suffix, which startup also recognizes. Keep other writers out of private staging: a process that writes into the open copy itself, or that finds the random name, is not detected.

Limits: discovery and the review-only Lidarr receiver below provide no completion inference, provider request, approval or queueing. A bounded source rename can use identical bytes or independently reviewed identity evidence as described above. The interval is fixed at five minutes in this increment. No source or output watcher is added. Kernel filesystem calls and the pinned tag library have no cancellable interface; the deadlines are checked around these calls and do not impose a hard wall-clock limit on stalled storage or a tag-library call. Directory traversal uses the standard library's sorted directory reads, which read one directory's names together. Stop other filesystem writers before approval or output changes: byte checks observe current files and cannot exclude all external writes. No live import or complete first-release acceptance is claimed.

### Private copies after a hard stop

Before the service creates a private folder in `.staging`, it saves a record with the random folder name, the file name and the path of the source: in `private_copies` for `check-`, `lookup-` and `fingerprint-` folders, in `scan_intents` for `scan-` folders. At startup, before scans and publications begin, it removes a folder only when all of these are true:

- a record names the folder;
- the folder holds nothing, or only the recorded file, which is a regular file;
- each byte of that file is equal to the source at the same position. An unfinished copy is shorter than the source and passes too.

So the removal never deletes the only copy of any byte. Each other folder stays with its record: a changed or foreign file, a second entry, a symbolic link, a changed or missing source, or a folder without a record. The log names each removed and each kept folder. The next start checks a kept folder again. A kept `scan-` copy also holds scans until you review it in Scan recovery; after a removal, scans continue without a review.

To remove a kept folder yourself, stop the service, make sure that the folder is not a `job-` folder, and check its content first. Automatic matching makes its fingerprint copy in `/tmp`. Mount `/tmp` as `--tmpfs`, as the example does, so that a stop clears it.

### File witness

The `file_witness` table lets a hash check skip the full read of an unchanged file. Each row holds a root, a relative path, the device number, the inode number, the size, the modification time and the change time (ctime) in nanoseconds, and the SHA-256 hash that a full read of those bytes produced. The startup output check of published and skipped tracks uses the table. Discovery uses it for the source hash, the owned-output hashes and the source recheck. An approval uses it for its first check of the source and of the published copies, before it queues the track. Publication and rebuild always read the full file: the worker copies the source and compares the copy with the approved hash before anything is published.

A check skips the read only when the file system type is in the list below, a row exists, and all 5 stat values agree with the open file. The check then compares the saved hash with the hash it expects, as after a full read. A full hash runs when the type is not in the list, when no row exists, when the stat or the table read fails, or when one value differs. A row is written only after a full read that succeeds, on a listed type. A file that changes during the read fails the check and gets no row. A file with a ctime less than 10 minutes before the read, or in the future, gets no row, so each check reads it in full until it is older. A file that any process holds open for writing, or maps for writing, gets no row either. A failed row write has no other effect.

| File system | Witness | Reason |
| --- | --- | --- |
| ext4 (also ext2 and ext3, same type number) | Used | ctime is kept apart from mtime and a user cannot set it; inode numbers are stable; a write fault on a written-back mapped page updates ctime |
| xfs | Used | The same properties |
| btrfs | Used | The same properties |
| vfat, exfat | Full hash each time | ctime follows mtime, so a tool that restores mtime also restores ctime |
| tmpfs | Full hash each time | A mapped page is never written back, so writes through a mapping can change bytes with no new ctime for an unlimited time |
| Any other type (overlay, NFS, SMB, FUSE and so on) | Full hash each time | Not checked |

The 10-minute settle covers two writes that change bytes without a new ctime. The kernel sets ctime when a `write()` call starts, so a slow call can still change bytes after ctime. A write to a mapped page that is still dirty changes bytes with no time update; the kernel updates the times again only after it writes the page back and protects it. The default dirty page expiry is 30 seconds, so 10 minutes leaves a wide margin.

The read lease of Linux closes the case of a write that takes longer. Before the full read, the service asks for a lease and returns it at once. The kernel refuses it while a process has the file open or mapped for writing. The kernel grants a lease only to the owner of the file or with the `CAP_LEASE` capability. Outputs normally belong to the service user, so they have this check. A source file of another user has only the 10-minute rule.

The witness assumes that a listed file system changes ctime on each content or metadata write, that a user cannot set ctime, and that the inode and device numbers stay the same while the file exists. An edit that keeps the size and restores the modification time therefore still causes a full hash. The witness does not detect these changes:

- Bit rot: stored bytes that change with unchanged stat values.
- For a file that the service user does not own: a `write()` call that runs longer than 10 minutes, or a dirty mapped page that the kernel does not write back within 10 minutes (for example with a changed `vm.dirty_expire_centisecs`). Discovery then reports the change late. Publication always reads the source in full.
- A row in the database that someone edits by hand.

Back up the database before you deploy this version. Its first start creates the table, reads each owned output in full one time, and writes the rows for files older than 10 minutes in one transaction at the end of the startup check. Discovery writes one row for each such file that it reads in full. An earlier build ignores the `file_witness` table. In a synthetic Docker run, the build before this version opened an upgraded database, finished its startup check, completed a discovery pass and published a new track with no error. To roll back, stop the service, back up the database, then start the earlier build. The table can stay. To remove it, run `DROP TABLE file_witness;` with a SQLite tool outside the runtime image, which has none, on the stopped database. This version creates the table again and hashes each file one time at its next start.

## Automatic catalogue matching

Automatic catalogue matching is on by default for eligible tracks awaiting their first approval. It can send provider requests as described below. In Settings, select **Stop automatic matching** to return waiting tracks to ordinary manual review. An explicit stop persists across restarts. Existing installations that never changed the original default switch to on; an earlier explicit stop stays off. This setting is independent of automatic-intake dry runs.

MusicBrainz can check embedded identifiers against the release layout and duration. When configured, AcoustID receives the source fingerprint and duration. Its answer has these effects on embedded identifiers that agree with the release layout and duration:

| AcoustID answer | Result |
| --- | --- |
| No recording with a score of 0.90 or more, also an empty answer | No contradiction, because the AcoustID coverage is partial. The embedded recording matches. The attempt list names up to five weaker recordings with their scores. |
| One recording, the embedded one | The embedded recording matches. |
| More than one recording, and the embedded one is one of them | The embedded recording matches. |
| One or more recordings, and the embedded one is not one of them | Manual matching is necessary. The attempt list names the recordings and the contradiction. |
| A failed lookup or an invalid answer | Manual matching or a new attempt is necessary. |

When the embedded release, release track and recording are not complete, or MusicBrainz could not check them, more than one recording identifies nothing, also when the embedded one is among them. Without an embedded recording identifier, only one single confident recording matches. This matching approves nothing. The audio rule of automatic intake is stricter: it needs a confident score for the embedded recording and no other confident recording.

MusicBrainz and iTunes can search track text. Search variants preserve imported tags and previously approved metadata. A shared title and artist can identify candidates for manual review. Establishing recording identity requires stronger evidence. Import completion, edition choice and permission to publish remain separate decisions.

The matcher tries each distinct artist credit, up to 16. It tries the original and bracket-stripped title and artist. Chinese language tags or source-bound language evidence enable Simplified and Traditional variants. Japanese or Korean language markers or script prevent conversion. Duplicate queries run once per provider. A failure at one catalogue leaves the other available.

The comparison of the answers needs no language tag. It ignores bracketed text such as `(LIVE)` and treats Simplified and Traditional characters as equal, except with a Japanese or Korean marker or script. A song that agrees only in this way is a candidate for a person, never an automatic match: another performance or a live version can have the same name. A song with another artist, for example a cover version, is not a candidate.

Review lists each candidate with its title, artist, length, the difference to the length of the file, the album and the remark of the catalogue, such as "live" or "music video". A remark also says when only the candidate or only the file is, for example, instrumental or live, or has one more singer. The nearest length comes first and an unknown length comes last. When the title or album tag of the file says that it is live, live versions come before the others. The first eight show; **Show N more** opens the rest. The order is only a help to compare: the matcher does not use it and nothing is chosen for you. The line above the list repeats the title, length and album of the file. MusicBrainz names the albums of a recording. When one of them is the album of the file, the list shows that one. Otherwise it shows the first one, at most three are kept, and "and N more" counts the others. A list that was saved before this version has no albums or video remark until the next search.

**Use this** is on each candidate that the saved search can still give, also when another list was opened later. It saves the six values and the identity note, opens the list of that candidate and clears the choices that belong to another list, as a new search does. It makes no new search, but an iTunes choice asks iTunes for the release, as a choice in the lookup panel does. It approves nothing. A candidate without the button needs a new search: the saved answers are too large to keep, iTunes gave the same track two times, or another saved choice of the track must be discarded first. **Search** at the top of a song opens these candidates, or the search fields when there are none.

An iTunes and a MusicBrainz candidate can be chosen at the same time, because some reviews, such as the one of a digital edition, need both. A new choice replaces only the earlier choice from the same catalogue. The approval publishes the values in the fields and takes none from a candidate by itself. It saves the iTunes candidate as evidence and for a later iTunes refresh. It saves the MusicBrainz candidate only with its reviewed identity, and drops it otherwise. The approval panel names each chosen candidate and says which of these applies.

With automatic matching off, the saved result of the last search stays in Review, with its candidates and **Found but not offered**, and one line says that matching is off. No search runs. A list of candidates shows only for the same content of the file, the same matching tags and the same excluded fields.

Candidates stay saved until a new search finishes. A search that fails replaces none of them: Review shows the candidates of the earlier search below the failure and says so. When the file gets other content, its candidates are hidden, because they belong to the earlier content. When a scan finds the earlier content again, they are back without a search, also while matching is off. The app keeps the last result, candidates or a match, of three contents of a file this way, also when a search of the other content finished. A list that a failed search gave also stays, until another search gives at least as many candidates.

Before the first approval, a scan keeps the primary draft, its note and ordinary iTunes and MusicBrainz choices for up to three earlier versions of the file. They return only for the same track, path and file bytes. A new scan does not restore a release inspection, identity decision, secondary field decision, complete review or consent. Numeric collection choices and choices from a guided search still need a new review. A notice about a cleared choice cannot displace a saved draft or choice. If the scan previously saved a review for this content and the review is no longer available, the track page explains the limit. Review and Songs list the items that returned. The job message keeps instructions to choose an iTunes candidate again or inspect a release again. Saving primary fields or skipping the track and returning it to Review keeps these instructions. Each instruction stays until its own action succeeds.

The scan saves the earlier review, the active job and History in one transaction. The first approval of this source removes its inactive reviews in the same transaction as the approval. If a saved review fails validation, the scan keeps the damaged record in `damaged_manual_reviews`. The app keeps the three most recent damaged records for each track. It applies this limit at startup and when it saves a damaged record. The scan continues without that review. Check Review and the service log. Review the current file again.

The tables `saved_manual_reviews` and `damaged_manual_reviews` need no data conversion. Version `8407feb` leaves both tables in place. It cannot restore a review from these tables. It still clears the active review if it scans different bytes. Stop the service before you change versions. Keep the database and output together.

If **Use this** fails for MusicBrainz or iTunes, Review shows the reason beside the candidate. If another tab changed the review, use **Copy the submitted fields** beside the candidate before you reload. If the candidate is gone, Review shows the reason at the top of the page. A failed iTunes release check keeps the earlier choice and the primary edits. When two tabs start the same interrupted search, only the first request saves edits. The second tab shows the refusal once, even between attempts. If a tab cannot start a search, save primary fields or choose a candidate, copy the submitted text before you open the saved review. Reloading the saved review does not repeat the refusal.

A saved match and its warnings stay until a new search succeeds. A search succeeds when it finds a match, or when it finishes without one. Review then shows the earlier match with one of these lines:

| Line | Cause |
| --- | --- |
| The state of the file changed | The time, inode or device is new, for example after a copy or a restore. Matching reads the content again. The same bytes make the saved match current again, without a search. |
| The evidence, the tags or the matching rules of this track changed | You checked MusicBrainz or the fingerprint again, the release has another title for the song now, a scan read other tags, or an app version has other matching rules. |
| This version of the app compares a match in another way | The track gets its new comparison after the update. |
| The last search failed | The line gives the failure, and the song is under **Search stopped**. Matching makes three attempts. When the state of the file is new after that, open the track: matching starts again. |
| A new search was started | You chose **Search again**, started matching again in Settings, or the file has a new state. Review says that a search waits or runs. Load the page again to see the result. |
| The file has other content than this match knew | The bytes are different. The match is no proof for the present file, also when the names agree. The approval panel says so too. When a scan finds the earlier bytes again, the match is current again. |

A match goes away at once only when you change the fields that matching must ignore. An earlier match approves nothing, as any match.

The list that **Use this** opens has the same comparison and the same order as the first list. Simplified and Traditional titles are equal in both. Songs of the same answer with another title or another singer are in a closed part below the list. When no song of the list fits the fields, all are shown, because the search can have used other terms. A list from one collection number keeps the order of iTunes.

**Found but not offered** names each returned song that has the title of the file with another artist, or the artist and length of the file with another title, and gives the reason. It names at most 20 songs and counts the others. iTunes and MusicBrainz each have 10 of these places, and those that the other one does not use. **Match history** gives the reason beside each song of the saved lists.

A match shows the title, artist, album and duration of the MusicBrainz recording beside the tags of the file. The result of each line is **Same**, **Similar**, **Different** or **Not compared**. A song can have another title on a release than the recording has, for example in another language or without a second language. When the embedded identifiers agree with their release, the title on that release counts too: the line shows the title that fits the file better, and names the other one below it. A title that fits neither of the two gives a warning. The title on the release does not count when it names another number or part than the recording, such as `No. 1` and `No. 2`, `Song` and `Song II`, or （上） and （下）: that is another song, so the warning stays. The words of a version do not count, so `Song II` also differs from `Song (Album Version)`. In two languages, both titles must name a number, because a translation can leave it out: `合成曲（二）` agrees with `Song II`, and `七年` with `7 Years`, but `七年` does not agree with `8 Years`, and `故事 二` does not agree with `Story 3` or `Story Three`. When only one of these two names an opus, their numbers are not compared. A kind of recording in either title counts, so `Song` on the release of `Song (Live)` still gets its remark. Titles that agree outside their brackets are **Similar**, but **Different** when the brackets name different things, such as `(No. 1)` and `(No. 2)`, or when only one title names a part, such as `Song (Part 2)`, `Song (II)` or `合成曲（下）` and the plain title. The same part in another spelling is **Similar**: `Song, Part II` and `Song (Part 2)`, `Song 2` and `Song Two`, `Vol. 1` and `Volume 1`, or `合成曲一九九二` and `合成曲1992`. `Part 2` and `Vol. 2` differ. A bracket with a version, a singer, a year or only the number of a work, such as `(Op. 66)`, is no part. The test `TestMatchTitleParts` holds a table of such pairs; add a line there before you change the rule. The comparison takes the same text in another typography as equal: quotation marks, dots, dashes, wide signs and accents. Singers in one text, with a sign such as `_`, `|`, a space or 和 between them, are the same list as separate singers, and a guest in the title counts as a singer. MusicBrainz lists at most 25 releases with a recording. When it lists 25 and none has the album of the file, the album is **Not compared**. Simplified and Traditional spellings and the aliases of an artist in MusicBrainz count as the same. A kind of recording that only one side names (instrumental or karaoke, cover, live, remix, acoustic, demo, reprise, sped up, slowed, a DJ or piano version, or a version in another language such as Cantonese) has its own remark, and so has a singer that only one side lists. The kind comes from brackets, from the text after a dash and from the remark of MusicBrainz; the title without brackets and the album of the other side can confirm it, such as `Song Live` or `Live in ...`, but they give no remark by themselves, because a song or an album can have such a word in its own name. When the title, the artist, the kind or the list of singers differs, the page heading, the approval panel and the row in the Review list say so. This comparison is for the page only: the matcher and automatic approval keep their own strict rules and do not read it. A difference is not always a wrong match: it can also be another spelling or a wrong tag, so compare the values. The match changes no field. When MusicBrainz does not answer for the recording itself, the names can come from the checked release in the tags of the file. The page then shows the failure and says that other spellings of the artist and other albums were not compared. Without names from either source, the track is no match yet and the search counts as interrupted. Matches that an earlier version saved have no names or an earlier comparison, so those tracks are checked again one time after the update. A match with an earlier comparison stays in Review until then, and with matching off until you start matching again. New tracks come before these checks, but after ten new tracks the queue takes one track with an earlier comparison, so a steady flow of new tracks does not stop them.

The comparison of titles does not know the meaning of a name. These rare cases are known and stay as they are:

- A number in English words can differ from a Chinese number without a warning. For example, the recording can say `Two Lamps` when the file and the release both say `三盏灯`.
- A release title equal to the file title can hide a different name after a dash. For example, the file and the release say `Silver Path - Dawn`. The recording says `Silver Path - Finale`. The page shows no title warning.
- A name after a dash beside the plain title is **Similar**, so there is no warning: `Song 2 (Live)` and `Song 2 - Finale - Live`, or `Song (Part 2)` and `Song - Part 2 - Finale - Live`. `Song 2 - Live` and `Song 2 - Finale - Live` do give a warning.
- A number in the same bracket as a version is no part: `Song (Live, Pt. 2)` and `Song (Live)`, or `Song (Part 2 Remix)` and `Song`, give no warning about the part.
- A name after a dash on the recording and a number on the release are two songs, because the app cannot know that they are one: `Song - Finale` and `Song II` give a warning.
- `Song Two` and `Song II` give a warning, because `Only One` and `Only I` look the same.
- One Roman letter in brackets is a part: `Song (V)` and `Song` give a warning, also when the letter is a name.
- In two languages, a Chinese name that ends in a number beside another number can give a false warning, such as `张三` and `Someone 5`. The app cannot tell it from `故事二`, where the number is a part. The number of a weekday is no part beside another language: `星期三` and `Wednesday 5AM` give no warning about the part. In one language it counts: `星期三` and `星期五` differ.

Approve publishes the values in the fields. They come from the file and from your edits, never from the match. A warning has two answers beside the match. A third choice, **Go to the next song**, decides nothing: it opens the next older song of the same group, and after the oldest one the next group.

Overview, Songs and Review use the same groups:

- **Ready to approve**: the match agrees with the file, and no point is open beside Approve.
- **Needs a value**: as above, but one of the six values is empty. The top of the page names it, with a button to its field. The button has the focus, so Enter opens the field.
- **Needs a match or a check by hand**: there is no match, you chose a candidate or must choose one, or another point is open.

**Approve and open next** opens the next older song of the same group, then the newest one of the group. When the group is empty, it opens the newest waiting song, and the notice names the next group. A damaged record blocks each approval. It does not change the groups, because Review names it above the list.

Approved songs of one folder that are in no release must have the same album and album artists. When the values in the fields differ from them, a point beside Approve names the value and the approved song. Correct the value, or put the songs in a release in Albums. The song stays in its group. In a folder with more than 200 songs the page does not look, and only the approval refuses.

A refused approval saves nothing. The text that you typed stays in the form with the refusal, also after a reload or Back in the same tab. It goes away when you open the song again from a list. Check the format and the other choices again after a reload.

- **Add ... to the artist field** adds the singers of the match that the file does not name, each as its own value. It saves the draft and approves nothing. Listen first: the match is no proof that the singer is on this recording. The button is not there for a locked artist field or for a match of other file content.
- **Refuse this match** says that the match is another recording. The warning goes away in Review and in the list. No field, identifier or file changes, and **Take the refusal back** undoes it. The song is then under **Needs a match or a check by hand**, and automatic intake does not approve it. The refusal belongs to this content of the file. Each refusal stays until you take that one back, also when the matcher finds another recording later; the page lists the other refused recordings below the match, also when no match is saved. The match never writes an identifier. The recording, release and release track identifiers that the track has were in the tags of the file before the match, and they can be the reason why the matcher found this recording. So a refusal keeps them in the saved record, and the page names them. The listening copy gets one only when you choose **Verify and embed** for it under **Identifiers**; **Omit** is the preselected choice. See [Identifier verification](#identifier-verification).

A field that you change to the value of the match also answers its warning, after you save the draft. For the title, each of the two titles counts. For the artist, enter each singer of the match on its own line. When only the remark of MusicBrainz names the kind of recording, the same plain title keeps that warning: name the kind in the title too, such as `Song (Live)`, or refuse the match. The page and the Review list then no longer count it. **Match differs** above the Review list shows only the tracks that still have a match warning, with their number, on all pages of the list.

Review also warns when the year of the release date is in the future. The approval would publish that date. For a first approval the warning links to **Save these values and review date**, and the part **Lyrics, date, genre and credits** is open when it holds this control. When the date is that of a chosen iTunes collection, the warning links to that choice, because it counts until you discard it or resolve the date sources again. A saved choice of a date from MusicBrainz, iTunes or your own review counts instead of the date in the file. Automatic approval refuses such a track in the Core metadata rule. This is rules version 6: a dry run or active mode from an earlier version stops until you confirm it again in Settings.

When an app version changes the matching rules, waiting tracks are checked again, also those with a finished result. They leave Review until then, and Review shows how many are left. A change of only the comparison, see above, keeps them in Review. The provider request limits apply: 150 tracks need about 8 to 30 minutes. A list that was saved under earlier rules stays readable in **Match history**, but cannot be opened in Review; use the new list.

A restored backup or a copy gives the source files another time and inode. The app then reads each file with a saved search again, and asks no provider for this. The same bytes keep the match or the candidates, also while matching is off. Other bytes start a new search, or, while matching is off, mark the match as one of other content and hide the candidates. When the earlier bytes come back, a scan makes both current again. Each scan, and each visit of a page of Review or Songs with such a track, starts this check for all tracks. Until it reaches a track, the list shows its match as **Earlier match**. A file that is missing or cannot be read keeps its candidates. While matching is off, its match also stays, as **Earlier match**. When the app can read the file again, the next check makes the same bytes current.

Text comparison never converts saved values.

Open a track from Songs to see the matching result, candidates and attempted searches. **Match history** in Review shows each saved search, its source revision, provider, storefront, criteria and ordered supported results. Failed attempts retain any completed lists. Older records show when lists were not retained. Provider validation may omit unsupported or invalid rows; a full response limit can still hide further catalogue results.

Select **Open this list in Review** to reuse a saved nonempty list without another search. The current source bytes, matching inputs and Review revision must still agree. Existing provider lists or selections are not replaced. MusicBrainz recording selection needs no provider request; iTunes selection still checks the collection. Manual edits stay saved. These lists grant no identity or processing approval. Each saved attempt is limited to 8,388,608 encoded bytes, and each provider list to 131,072 encoded bytes. Oversized attempts retain complete candidate records within those limits and report omitted results or searches. History pages read at most 8,388,608 body bytes; an older entry above that limit is shown as unavailable.

After three interruptions, a search stops. Check the source or provider first. When the file has new content, scan the source folder in Overview: the search then starts by itself. Otherwise choose **Search again** in Review for one track, which also saves the draft. To start all interrupted searches again, stop and start automatic matching in Settings. This includes the tracks that still show an earlier match, and preserves completed matches. A provider interruption appears separately from an empty search. Manual matching remains available for ambiguous candidates and unresolved identities.

## Review-only Lidarr notifications

The receiver is based on upstream Lidarr `v3.1.0.4875`. The isolated fixture test below captured native messages, but no production notification has been observed. The read-only inspection recorded in [Proposal](PROPOSAL.md#verified-lidarr-constraints) confirmed the running version but captured no emitted payload. Current monitored editions are not event-time evidence. Sampled source tags lacked identifiers or conflicted with current records; fingerprint execution was not established. Waveform Audio File Format (WAV) intake is limited to the two verified PCM codecs described above. Do not configure or trigger production notifications without separate authorization.

### Isolated native Lidarr probe

The authorized local probe pulled only `ghcr.io/linuxserver/lidarr:3.1.0.4875-ls45`. Docker recorded digest `sha256:d8549ff9ea29b4015c32257360652c1000c31ea471a2b3f0835ae77292faf35b` for Linux on 64-bit Arm. Native status reported version `3.1.0.4875`, Alpine `3.24.2` and runtime `8.0.12`.

The native executable `/app/lidarr/bin/Lidarr` ran directly, without the image's `/init` wrapper. Docker inspection confirmed network mode `none`, no published ports, no host or volume mounts, and a read-only image filesystem. Private temporary memory filesystems held `/config` and `/tmp`. The process used `TMPDIR=/tmp` and `HOME=/config`. Requests ran inside the container against `127.0.0.1:8686`, with its generated authentication key held in a private curl configuration file, not a command argument or evidence output.

Observed native checks:

- `GET /api/v1/system/status`, `GET /api/v1/notification/schema`, `GET /api/v1/artist`, `GET /api/v1/album` and `GET /api/v1/notification` returned status 200. Artist, album and configured notification counts were zero. The `Webhook` schema reported `supportsOnReleaseImport: true`, `supportsOnUpgrade: true` and fields `url`, `method`, `username`, `password`, `headers`.
- `GET /api/v1/manualimport?folder=/tmp/synthetic-import&filterExistingFiles=false` returned status 200 for a generated three-second, 440-hertz mono WAV tone, with 16-bit samples at 44,100 samples per second. Native preview recognized its duration and audio format, but returned `albumReleaseId: 0`, `tracks: []` and a permanent rejection: `Couldn't find similar album for [/tmp/synthetic-import/Synthetic Artist/Synthetic Album]`. The synthetic source bytes were unchanged. This response is an import preview, not a webhook payload. Lidarr reading WAV does not add WAV support to Music Flow.
- Logs showed failed automatic update and AcoustID fingerprint-provider requests while external networking was disabled. No provider result was obtained. No provider response or catalogue record was fabricated.

That first probe stopped at the missing catalogue prerequisite. It configured no notification destination and executed no import or upgrade. The separately authorized continuation below used invented catalogue records; it did not obtain provider evidence.

Native `--help`, the attempted help option, started the application rather than displaying help; the first temporary instance was removed. The final probe corrected its temporary-directory setting. The attempted schema locations `/api/v1/openapi.json` and `/swagger/v1/swagger.json` returned 404 after authentication; the native notification schema above was available. All owned containers and temporary files were removed, and the pulled image was retained. No production service, configuration, credential or media was accessed.

#### Synthetic fixture continuation — 3 November 2026

**Observed result:** native replacement emitted `Download` with `isUpgrade: false`. Native history separately recorded deletion of the earlier file with reason `Upgrade`. No true upgrade flag was observed. Do not use a false flag to conclude that no earlier file was replaced.

The same pinned image ran in one task-owned container, `music-flow-lidarr-synthetic-989b7995`, with identifier `8acd68796fc74ba01980a503e0d92a23a163c1a05bd6fc062dc614c736878ae5`. Inspection before and after the test confirmed network mode `none`, a read-only image filesystem, no host or volume mounts, no published ports and no privileged mode. Private memory filesystems held `/config` (128 MiB, where MiB means 1,048,576 bytes) and `/tmp` (256 MiB). All capabilities were removed. The native application and receiver ran inside this container; all application requests used its loopback interface. No production service or deployment repository was accessed.

```mermaid
flowchart LR
    S[Generated tones in private temporary storage] --> M[Native manual import and replacement]
    F[Invented database fixture] --> M
    M --> L[Temporary library]
    M --> R[Receiver in the same network-none container]
    R --> E[Observed payload only; no identity authority]
```

**Fixture and interface checks:**

- The image had `curl`, `jq`, `nc`, the native application and SQLite libraries, but no Python interpreter or SQLite command-line tool. A private host temporary directory held standard-library Python test scripts and the stopped, newly initialized test database. Files crossed the container boundary through standard input/output, never through a mount. No existing backup was read. All temporary scripts, database copies and receiver records were removed after evidence was recorded here.
- The initialized schema had empty `ArtistMetadata`, `Artists`, `Albums`, `AlbumReleases`, `Tracks` and `TrackFiles` tables. The fixture inserted one artist, one release group, one edition and two tracks. Its overview and a separate marker file said `SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence`. The seven foreign identifiers were invented: prefix `989b7995-989b-4999-8999-` with suffixes `000000000001` through `000000000007`, for artist, release group, edition, release track 1, recording 1, release track 2 and recording 2, respectively. Local row identifiers were 1, except track 2.
- The pinned image's frontend source maps supplied the manual-import request fields, copy mode, replacement option, root-folder fields and fingerprint option. Native interfaces verified the fixture's artist, album, edition, medium and two tracks. An initial fixture medium used the resource field names and read back as medium 0; it was corrected while the application was stopped to stored fields `number`, `name`, `format`, then read back as medium 1 before either import. Database integrity checks passed before and after import.
- Native `PUT /api/v1/config/mediamanagement` set `allowFingerprinting` to `never` and `copyUsingHardlinks` to `false`. Read-back confirmed the fingerprint setting after restart. Native `POST /api/v1/rootfolder` created `/tmp/library` with quality and metadata profile 1. Generated sources were mono, three-second, 440-hertz WAV tones at 44,100 samples per second: 16-bit first, 24-bit replacement. No real music or source tags supplied identity.
- Native preview did not automatically identify the tone. `POST /api/v1/manualimport` explicitly assigned artist 1, album 1, edition 1 and track 1, as the pinned manual-import screen permits. Preview still reported a low album-match score and a missing track. The test used manual selection, not automatic acceptance or a changed matching threshold. Both imports used the native preview's WAV quality identifier 13 and revision 1. No event, notification builder, history record or upgrade flag was edited.
- A bounded `nc` receiver listened only on `127.0.0.1:8765`, saved exact bodies up to 65,536 bytes and returned status 200. Native `POST /api/v1/notification` used the returned `Webhook` schema, destination `http://127.0.0.1:8765/events`, `onReleaseImport: true` and `onUpgrade: true`. Its first save failed with a connection reset during receiver setup and saved no notification. After the receiver was ready, the same save succeeded and emitted the native `Test` body below. A separate empty-body receiver health request was not counted as an event. The generated application authentication key stayed in a private curl configuration file, not arguments or evidence; the native log was checked and did not contain it.

**Native import commands:** both requests went to `POST /api/v1/command`. This is the exact first request; property order has no meaning:

```json
{"name":"ManualImport","files":[{"path":"/tmp/import-first/01 - SYNTHETIC TEST Tone 1.wav","albumReleaseId":1,"quality":{"quality":{"id":13,"name":"WAV"},"revision":{"version":1,"real":0,"isRepack":false}},"indexerFlags":0,"disableReleaseSwitching":false,"artistId":1,"albumId":1,"trackIds":[1]}],"importMode":"copy","replaceExistingFiles":false}
```

The replacement request changed only the path to `/tmp/import-replacement/01 - SYNTHETIC TEST Tone 1.wav` and `replaceExistingFiles` to `true`. No downloader identifier was supplied. Each command returned `completed` with `Manually imported 1 files`. The first assigned file 1 to track 1; replacement removed file 1 and assigned file 2 at the same library path. Track 2 retained `trackFileId: 0`. Native history recorded first import, deletion with reason `Upgrade`, then second import. Final database integrity was `ok`, with one file of 396,944 bytes.

**Observed timing:** all wall-clock times below are Coordinated Universal Time (UTC), on 3 November 2026. Receiver timestamps mark completed request headers, before body capture, at one-second resolution. Uptime samples have 0.01-second resolution; they are not precise delivery-latency measurements.

| Operation | Observation |
| --- | --- |
| Notification save | Native `Test` headers at `09:48:01`; exact body 312 bytes. |
| First manual import, command 6 | Native start/end `09:49:12`, duration `00:00:00.0720923`; no corresponding notification was observed. |
| Replacement, command 9 | Native start `09:49:58`, end `09:49:59`, duration `00:00:00.0689358`. |
| Replacement notification | Native `Download` headers at `09:49:59`; exact body 1,162 bytes. Container uptime was `375426.48`, versus `375426.38` before the command request and `375426.78` after the completed status was read. |
| Observation close | `09:50:44.837174`, container uptime `375472.30`; still only one `Test` and one `Download`. The application was then stopped. |

The captured native `Test` body uses Lidarr's built-in example values, not fixture identity:

```json
{
  "artist": {
    "id": 1,
    "name": "Test Name",
    "path": "C:\\testpath",
    "mbId": "aaaaa-aaa-aaaa-aaaaaa",
    "tags": [
      "test-tag"
    ]
  },
  "albums": [
    {
      "id": 123,
      "title": "Test title"
    }
  ],
  "eventType": "Test",
  "instanceName": "Lidarr",
  "applicationUrl": ""
}
```

The exact captured `Download` body follows. Every identity value comes from the invented fixture, not a provider:

```json
{
  "artist": {
    "id": 1,
    "name": "SYNTHETIC TEST Artist",
    "path": "/tmp/library/SYNTHETIC TEST Artist",
    "mbId": "989b7995-989b-4999-8999-000000000001",
    "overview": "SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence",
    "genres": [],
    "images": [],
    "tags": []
  },
  "album": {
    "id": 1,
    "mbId": "989b7995-989b-4999-8999-000000000002",
    "title": "SYNTHETIC TEST Album",
    "overview": "SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence",
    "albumType": "Album",
    "secondaryAlbumTypes": [],
    "releaseDate": "2020-01-01T00:00:00Z",
    "genres": [],
    "images": []
  },
  "tracks": [
    {
      "id": 1,
      "title": "SYNTHETIC TEST Tone 1",
      "trackNumber": "1",
      "qualityVersion": 0
    }
  ],
  "trackFiles": [
    {
      "id": 2,
      "path": "/tmp/library/SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.wav",
      "quality": "WAV",
      "qualityVersion": 1,
      "size": 396944,
      "dateAdded": "2026-11-03T09:49:59.0046102Z"
    }
  ],
  "isUpgrade": false,
  "eventType": "Download",
  "instanceName": "Lidarr",
  "applicationUrl": ""
}
```

**Integrity and limits:** both source checksums were unchanged after both commands. The 16-bit source's SHA-256, a 256-bit integrity checksum, was `529043797e09d1461298fa1c419fea2e46c450f078b9b7feac2648b52cf4e035`; the 24-bit source's was `4c418e3b9b9875a7f6e10047ca4ae13d33df10a8b51594420b4e73fca7d5ecd5`. The final library copy had the second checksum and a distinct inode from either source. The bounded native log was 37,377 bytes; external health and server-notification requests failed with networking disabled. No provider result was obtained.

This test establishes only the native messages and file changes described above. It does not establish why the first import had no message, a true upgrade flag, downloader-driven behavior, production delivery, automatic matching, identity, an event-time edition, complete-release import, successful fingerprinting or end-to-end Music Flow intake. Both tones had the same native WAV quality classification; this was not a quality-profile upgrade test. At the time of this probe Music Flow did not support WAV discovery. Do not infer one-to-one track/file array alignment or broader notification guarantees from this one-file example. The exact owned container and its memory filesystems, host temporary directory, fixture database, scripts and receiver captures were removed. The pinned image was retained. No application code, production configuration, image publication, deployment or commit was made.

#### Native-to-receiver attempt — 3 November 2026

**Initial attempt blocked before application startup:** the inspected local Music Flow binary could not be verified as the current receiver. The offline build then failed because its required Go modules were absent from that container. This attempt adds no native-delivery or discovery evidence. The separately authorized continuation below resolved the build prerequisite with the existing read-only dependency cache.

The local Docker Desktop context `desktop-linux` used its Unix socket and reported server version `29.8.2`. Local command help was inspected before container setup. The pinned Lidarr image above was present with the same digest, and `/app/lidarr/bin/Lidarr` was executable. No image was pulled. Three task-owned containers used network mode `none`, read-only image filesystems, no host or volume mounts, no published ports, no privileged mode, all capabilities removed and privilege gains disabled. Inspection confirmed these settings before checks and again before removal. Only private temporary memory storage was writable; Docker log retention was disabled.

**Binary and build checks:**

- The local `music-flow:milestone` image had identifier `sha256:3f035eba7d8cbb0d26741ab2dce63a5d34eaa188cb9b705389718926ca3f27b6`. Its `/usr/local/bin/music-flow` binary was copied through standard output/input into the temporary tools container. `go version -m` reported Go `1.27.3`, Linux on 64-bit Arm and the application module path; `-m` displays embedded module information. Neither `/notifications/lidarr` nor `MUSIC_FLOW_LIDARR_PASSWORD_FILE` was present in the binary. This image was not used as receiver evidence. No request was sent to it.
- The local `music-flow-check:dev` image had identifier `sha256:abf763c2dce1f1be323c74a69e5e5ae69210953ed0c3dd137e9cb84606e58abd`. It supplied Go `1.27.3` and FFmpeg, but no module cache at the reported `/root/go/pkg/mod` path. The Lidarr image did not supply `ffmpeg` or `ffprobe` on its command search path. A combined runnable namespace with all required tools was therefore not established.
- Current `go.mod`, `go.sum`, `cmd/` and `internal/` files crossed into private temporary storage through standard input, with no checkout mount or source edit. The first archive extraction reported ownership errors because capabilities were removed; an initial build also refused the read-only default cache path. A corrected transfer omitted host extended attributes and did not restore ownership; it exited 0. The corrected build used `GOPROXY=off` to disable module downloads, `GOSUMDB=off` to disable the checksum service, `GOTOOLCHAIN=local` to forbid toolchain downloads, `GOMODCACHE=/tmp/module-cache` for private module storage, `GOCACHE=/tmp/go-build` for private build storage and `CGO_ENABLED=0` to disable native C linking.
- The corrected command was `go build -trimpath -o /tmp/current-music-flow ./cmd/music-flow`: `-trimpath` removes local build paths and `-o` sets the output file. It exited 1 with `module lookup disabled by GOPROXY=off` for `go.senan.xyz/taglib v0.15.0`, `golang.org/x/sys v0.49.0` and `modernc.org/sqlite v1.61.0`. No dependency request could leave the network-disabled container. The failed build produced no current receiver binary. Setup stopped at this prerequisite; no external dependency retrieval or shared cache access followed.

**Coverage limit:** neither application was started. No secret, invented catalogue database, generated Free Lossless Audio Codec (FLAC) source, notification destination or import was created. Thus there is no new native request, receiver status, stored hint, discovery result or source-integrity comparison. Automatic identity, approval, queueing and publication were not exercised. The earlier explicitly labelled invented catalogue fixture remains fixture evidence only; it was not replaced with provider data. Completion, exact edition and upgrade behavior remain unverified. A later attempt needs a verified current Linux receiver binary or an approved offline dependency copy, plus verified audio tools in the same isolated namespace; it must retain all original isolation and synthetic-data limits.

**Cleanup and handoff:** at `2026-11-03T10:07:56Z`, with `Z` denoting Coordinated Universal Time, final inspection passed. Removal targeted only the three exact container identifiers returned at creation, using `docker --context desktop-linux rm --force`; `--context` selects the local daemon and `--force` removes the running owned containers. Their names and identifiers were:

| Owned container | Identifier |
| --- | --- |
| `music-flow-receiver-tools-4522bcda` | `2dad3588b495ef47f7a234dcc5eada98cd2898c7c1d74c6b4707154f9f9164f0` |
| `music-flow-lidarr-receiver-4522bcda` | `83e2f19e30595404be130808c1a9e6bfe4f35d758520218a56ba9601fe008b7b` |
| `music-flow-receiver-runtime-4522bcda` | `62c128b20793c48f26693a919bf132a1021100655d8da081c53ade753157e29c` |

Removal succeeded for all three, and a subsequent container listing filtered to their names was empty. Removal also deleted their temporary source copies, binary copy and build logs. No host temporary fixture directory was created. A final image inspection confirmed that the pinned Lidarr digest remained. No production Lidarr, credential, provider, production media, external service or deployment repository was accessed. No application code, stage, commit, image publication or deployment was made. The shared checkout was already dirty and remained dirty; this attempt changed only this documentation section.

#### Current receiver with native FLAC delivery — 3 November 2026

**Observed result:** pinned native Lidarr delivered `Test` and `Download` to the current Music Flow receiver through a local capture relay. Both returned status 204. Download saved one pending path hint and no job. A separate protected manual scan observed the supported file and created one Review job. No identity, approval, queued work, worker attempt or published file followed. Both original synthetic sources stayed unchanged.

Native replacement again reported `isUpgrade: false`, although native history recorded deletion with reason `Upgrade`. This time the native quality labels differed: `FLAC` and `FLAC 24bit`. Manual replacement is not proof of an automatic quality-profile upgrade. Track 2 remained absent; no completed release, exact edition or recording identity is established.

```mermaid
flowchart LR
    F[Invented catalogue fixture] --> L[Pinned native Lidarr]
    S[Generated FLAC sources] --> L
    L --> V[Disposable synthetic library]
    L --> C[Loopback capture relay: unchanged body]
    C --> R[Current Music Flow receiver]
    R --> H[Durable pending hint only]
    H --> D[Separate protected manual scan]
    V -->|Read-only mount| D
    D --> O[Observed hint and Review job; no approval or publication]
```

**Build and isolation:**

- The continuation explicitly permitted the existing `music-flow-go-cache` volume, read-only source during build, and one new disposable volume for synthetic library files. The builder used `music-flow-check:dev`, with the image identifier recorded in the initial attempt above, network mode `none`, no image pull, a read-only checkout at `/src`, the cache read-only at `/cache`, and private temporary build storage. Neither build mount was present in the actual test containers.
- The exact build command, from `/src`, was `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local CGO_ENABLED=0 go build -trimpath -o /tmp/build/music-flow ./cmd/music-flow`. `GOPATH` selects the dependency location; `GOCACHE` selects build storage; `GOPROXY=off` disables module downloads; `GOSUMDB=off` disables the checksum service; `GOTOOLCHAIN=local` forbids toolchain downloads; `CGO_ENABLED=0` disables native C linking; `-trimpath` removes local build paths; and `-o` selects the output file. It exited 0. Go reported version `1.27.3`. The resulting binary's SHA-256, a 256-bit integrity checksum, was `62e9bceffe41732c9a0929438eeb83347c4a73631373805a6b7ce9bba5b62b96`, equal in the private host copy and runtime container.
- The native Lidarr container used network mode `none`. The receiver container used `--network container:music-flow-native-lidarr-8ab61797`, where `--network` selects the network namespace. Both reported `net:[4026532829]` and empty network route tables before events and before removal. All application requests used loopback. The runtime containers had no host mount, dependency-cache mount or published port. Both had read-only image filesystems, all capabilities removed, no privileged mode and privilege gains disabled. Their only shared storage was the newly created `music-flow-synthetic-8ab61797` volume at `/synthetic`, writable for Lidarr and read-only for Music Flow. Its only application content was the synthetic library. Temporary memory filesystems held native configuration, receiver state/output, binaries, credentials, raw generated sources and captures. Memory and process counts were bounded. Docker log retention was disabled.
- The successful runtime setup used `--pull never` to forbid downloads, `--read-only` to protect image files, `--cap-drop ALL` to remove capabilities, `--security-opt no-new-privileges` to prevent privilege gains, and `--tmpfs` for temporary memory storage. The native container had `/config:rw,nosuid,size=256m` and `/tmp:rw,exec,nosuid,size=512m`; the receiver had `/tmp:rw,exec,nosuid,size=1g`. The temporary executable storage was needed for the copied programs. An initial runtime pair was removed before fixture setup; its temporary storage had not explicitly enabled execution. Docker copy also could not locate build files in temporary memory; standard input/output transfer succeeded. No capability or network restriction was relaxed to resolve these setup issues.
- The image's native service script confirmed `/app/lidarr/bin/Lidarr -nobrowser -data=/config`: `-nobrowser` suppresses browser launch and `-data` selects private state. Native initialization ran with `TMPDIR=/tmp` and `HOME=/config`, then stopped before fixture insertion. Native status later reported `3.1.0.4875`, Alpine `3.24.2` and runtime `8.0.12`. The pinned Lidarr digest stayed unchanged.
- Source inspection verified the exact receiver dispatch and configuration. The real current binary started with `/synthetic/library` as both its input and reported-path prefix, `/tmp/data` as state, `/tmp/output` as output, and `127.0.0.1:8080` as listener. A local `GET /healthz` returned 200 and `ok`; an unauthenticated `POST /notifications/lidarr` returned 401 and `Notification credentials are required.` Native authenticated delivery below then verified the enabled route. Binary strings alone were not used as acceptance evidence.

**Fixture, tools and native interfaces:**

- The same explicitly labelled invented catalogue fixture was rebuilt in the stopped, newly initialized native database: one artist, one release group, one edition and two tracks, with the seven `989b7995-989b-4999-8999-` identifiers and names from the earlier continuation. Its overview and marker file again said `SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence`. The artist type was the invented value `Person`. The artist path was `/synthetic/library/SYNTHETIC TEST Artist`; the edition medium used the verified stored fields `number`, `name`, `format`. Native artist, album and track reads confirmed the fixture, medium 1 and two initially unimported tracks. The initialized tables were empty before insertion and database integrity was `ok`. No provider result, event, notification payload, history record or upgrade flag was inserted or edited.
- The local image supplied `/usr/bin/ffmpeg` and `/usr/bin/ffprobe`, version `5.1.9-0+deb12u1`. Local help verified the FLAC encoder and inspection command. FLAC means Free Lossless Audio Codec. The generation command was `ffmpeg -nostdin -hide_banner -loglevel error -f lavfi -i sine=frequency=440:sample_rate=44100:duration=3 -c:a flac -sample_fmt s16 /tmp/generated/first.flac`. Here `-nostdin` disables input prompts, `-hide_banner` suppresses build details, `-loglevel` selects diagnostic severity, `-f` selects the input format, `lavfi` selects the synthetic filter source, `-i` selects the input, `-c:a` selects the audio encoder, and `-sample_fmt` selects the sample format. The replacement changed only `s16` to `s32` and the output name to `replacement.flac`. Native inspection confirmed mono, three seconds, 44,100 samples per second, with 16-bit and 24-bit encoded samples respectively. Full decoding of both files succeeded. No music or identity tag was supplied; Music Flow later read only the encoder tag.
- The generated bytes were copied through standard input/output into native `/tmp/import-first/01 - SYNTHETIC TEST Tone 1.flac` and `/tmp/import-replacement/01 - SYNTHETIC TEST Tone 1.flac`. The original generated files were also retained privately for comparison. None was a real source or seeding file.
- Native notification schema again exposed `Webhook`, import/upgrade support and separate username/password fields. Native media-management update returned 202 and confirmed `allowFingerprinting: never` and `copyUsingHardlinks: false`; final read-back agreed. Creating the synthetic library root returned 201 with quality and metadata profile 1. Pinned frontend source maps confirmed root-folder fields, manual selection, copy import mode and replacement fields before use.
- Preview did not identify the first tone: it returned edition 0, no tracks and `Couldn't find similar album for [/tmp/import-first]`. The native manual-selection request assigned fixture artist 1, album 1, edition 1 and track 1. Both selection responses returned 202 but retained the low album-match score and missing-track rejection. No matching threshold was changed. Native preview supplied quality 6, `FLAC`, for the first tone and quality 21, `FLAC 24bit`, for replacement; both used revision 1.

The first `POST /api/v1/command` body was:

```json
{"name":"ManualImport","files":[{"path":"/tmp/import-first/01 - SYNTHETIC TEST Tone 1.flac","albumReleaseId":1,"quality":{"quality":{"id":6,"name":"FLAC"},"revision":{"version":1,"real":0,"isRepack":false}},"indexerFlags":0,"disableReleaseSwitching":false,"artistId":1,"albumId":1,"trackIds":[1]}],"importMode":"copy","replaceExistingFiles":false}
```

Replacement changed the path to `/tmp/import-replacement/01 - SYNTHETIC TEST Tone 1.flac`, used the native returned quality 21 named `FLAC 24bit`, and set `replaceExistingFiles: true`. No downloader identifier was supplied. Both command requests returned 201 and later `completed`, with `Manually imported 1 files`. The first assigned native file 1 to track 1; replacement assigned file 2 at the same library path. Track 2 kept file 0. History recorded import, deletion with reason `Upgrade`, and import. No message from the first import was observed within this bounded run.

**Native wire capture and receiver state:** a temporary Go helper used standard-library web networking to listen on `127.0.0.1:8765` and forward only the notification route to `127.0.0.1:8080`. It copied the native method, path, headers and body to the real receiver without editing JSON, where JSON is the JavaScript Object Notation format. It saved exact body bytes, method, route, content type, response status/body and response-time timestamp; it did not save authentication headers. Capture was limited to eight requests and 65,536 body bytes per request. This was a capture relay, not a substitute receiver or an event generator. A separate read-only helper read state in database transactions. It did not invoke internal application actions or edit receiver state.

Native notification creation returned 201 for destination `http://127.0.0.1:8765/notifications/lidarr`, with import and upgrade enabled. Separate generated receiver credentials were supplied through a private request file, and the native authentication key stayed in a private curl configuration file. No secret was a process argument or evidence value. Music Flow administrator sign-in and the manual scan used the ordinary cookie and form-token checks; no approval request was made.

All times below are Coordinated Universal Time (UTC). Capture timestamps were taken after the receiver response, not at initial arrival; they do not measure delivery latency.

| Operation | Verified observation |
| --- | --- |
| Native notification save | `Test`, 312 bytes, response 204 at `10:17:03.450631419`. Its body equalled the native built-in example above. Receipt `Test`, files 0; no hint or job. |
| First native import, command 6 | Start/end `10:17:39`, duration `00:00:00.0542976`; no corresponding notification observed. |
| Native replacement, command 9 | Start/end `10:17:57`, duration `00:00:00.0359414`. |
| Native replacement message | `Download`, 1,203 bytes, `POST /notifications/lidarr`, `application/json`; response 204 with empty body at `10:17:57.386823263`. |
| State before scan | Receipt `Download`, files 1; one pending hint, revision 1, no observed hash; zero jobs or history. |
| Protected manual scan | `POST /scan` returned 303, reporting one new or changed file. Directory traversal completed at `10:18:16.509013175`, visited 1, changed 1, errors 0. |
| State after scan | One observed hint, revision 2, observation time `10:18:16.509280008`; one Review job, revision 1, zero attempts. |
| Final observation window | At `10:19:14`, still only the two captured messages and one Review job. No queued/active/published job, approval, identity selection, release membership, source link or output ownership. |

The exact native Download body was:

```json
{
  "artist": {
    "id": 1,
    "name": "SYNTHETIC TEST Artist",
    "path": "/synthetic/library/SYNTHETIC TEST Artist",
    "mbId": "989b7995-989b-4999-8999-000000000001",
    "type": "Person",
    "overview": "SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence",
    "genres": [],
    "images": [],
    "tags": []
  },
  "album": {
    "id": 1,
    "mbId": "989b7995-989b-4999-8999-000000000002",
    "title": "SYNTHETIC TEST Album",
    "overview": "SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence",
    "albumType": "Album",
    "secondaryAlbumTypes": [],
    "releaseDate": "2020-01-01T00:00:00Z",
    "genres": [],
    "images": []
  },
  "tracks": [
    {
      "id": 1,
      "title": "SYNTHETIC TEST Tone 1",
      "trackNumber": "1",
      "qualityVersion": 0
    }
  ],
  "trackFiles": [
    {
      "id": 2,
      "path": "/synthetic/library/SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.flac",
      "quality": "FLAC 24bit",
      "qualityVersion": 1,
      "size": 44366,
      "dateAdded": "2026-11-03T10:17:57.3721957Z"
    }
  ],
  "isUpgrade": false,
  "eventType": "Download",
  "instanceName": "Lidarr",
  "applicationUrl": ""
}
```

The saved hint retained reported album/file numbers 1 and 2, album title `SYNTHETIC TEST Album`, release-group hint `989b7995-989b-4999-8999-000000000002`, `Upgrade: false`, prefix `/synthetic/library` and relative path `SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.flac`. These stayed unverified reports. Before scan, source hash and observation time were absent. After scan, the observed hash equalled the Review job's source hash and the actual replacement bytes. The sole History row was Review and stated: `Import completion is not established. Confirm completed import, recording, edition, original credits and track position before approval.` The job had no approval, approval note/hash, pending publication journal, selected candidate, provider evidence, release membership or source link. Its only imported tag was `ENCODER: Lavf59.27.100`. Provider caches, release rows and initial-review previews stayed empty. The worker was not paused; no processing request was made.

**Integrity and checks:**

| Synthetic file | Bytes | SHA-256 before and after native imports and discovery |
| --- | ---: | --- |
| Original 16-bit source | 44,337 | `27c4864e1f7d1e81637457d48f1147724431b513cb31433b361913e7ea43fbf3` |
| Original 24-bit source | 44,366 | `84419f9b6ae529aa1deb4b6639bc9e69906fd49a555305ac76ca90ec64c167c1` |
| Final synthetic library copy | 44,366 | Equal to the 24-bit source; unchanged by Music Flow scan and worker observation. |

Both private generated originals and native import-source copies passed checksum comparison. The library file had a different device/inode pair from each original, consistent with copy mode and disabled hardlinks. Both generated sources passed full decoding. `sha256sum -c` checked saved file-integrity records, where `-c` selects checksum comparison. The final state assertions found exactly one Review job and one Review History row, no approval or processing attempt, an observed hint with the same actual hash, and no provider cache, release or initial-preview rows. The listening library and private staging directory contained no files; only the normal output-root lock file existed. Both applications stopped cleanly before final database copies. Read-only `PRAGMA integrity_check` returned `ok` for both final databases. Native final state held only file 2 at 44,366 bytes. Secret checks of the native log, receiver log, relay log and both capture records passed without printing the secrets. Those logs were 11,717, 103 and 0 bytes respectively.

**Cleanup and limits:** final configuration and integrity checks ran at `10:20:25`. Removal targeted only these exact owned container identifiers, using `docker --context desktop-linux rm --force`; `--context` selects the local daemon and `--force` removes the owned containers:

| Container | Identifier |
| --- | --- |
| Builder `music-flow-native-build-8ab61797` | `219f341e42453eb48406651755c97d30ced6593b2a600041088123152ed7aec6` |
| Receiver `music-flow-native-receiver-8ab61797` | `f71795acce69b640730b07c8e37bc40149e1602e775ed50cb533545a2264d811` |
| Native `music-flow-native-lidarr-8ab61797` | `61830a38659db8bcef3680a1ae23e451f569a15caf7c11ac0cb71c0efb927159` |

The initial unused receiver/native pair had already been removed by exact identifiers `993f634a4ad1e5ed61b59c5f8e0bdcf2a6e6f469c8d7c2e530ba0e8876f18e06` and `0dc70b0ff2f79359bba330e69c9fdc776fd8b3ceb329538adfbc6ee861236ede`. The command `docker --context desktop-linux volume rm music-flow-synthetic-8ab61797` removed the disposable synthetic library. Subsequent filtered container and volume listings were empty. The exact private host directory `/tmp/music-flow-native-8ab61797.Jzt1xT`, including scripts, binaries, database copies and captures, was removed after documentation checks. The pinned Lidarr image and the read-only shared dependency cache were retained.

This establishes only the described synthetic native-to-current-receiver path, through a local capture relay, and a separate manual discovery pass. It does not establish direct relay-free delivery, timed discovery, downloader-driven imports, production compatibility, provider identity, exact edition, completion, a true upgrade flag, retry behavior, multi-file array relationships, browser accessibility or player acceptance. No production Lidarr, provider, production media, production credential or deployment repository was accessed. No external networking, image pull/publication, deployment, application-code change, staging or commit occurred. The shared dirty checkout was preserved; this continuation changed only this operations evidence.

### Offline regression for the captured bodies

`TestLidarrReceiverAuthorizationReportsAndActions` uses the exact bodies from the earlier synthetic WAV probe: 312 bytes for `Test` and 1,162 bytes for `Download`. A direct text comparison confirmed both copies. The offline receiver accepts `Test` as a receipt only. `Download` saves the reported release-group and path hints, local numbers and album title, with `isUpgrade: false`; these are not accepted identity. In the earlier regression, a separate generated WAV tone at the mapped path remained unsupported. The current test instead checks that this tone reaches Review through discovery. The receiver does not approve or queue it, and the tone's bytes stay unchanged.

Focused checks passed in Docker context `desktop-linux`, using the existing `music-flow-check:dev` image, no network or image pull, and read-only checkout and dependency-cache mounts. `GOPATH=/cache` selects the dependency cache; `GOCACHE=/tmp/go-build` selects temporary build storage; `GOPROXY=off` disables module downloads. Formatting passed. The test command was `go test -run '^TestLidarr' -count=1 -timeout=180s ./internal/flow ./internal/web`: `-run` selects the Lidarr tests, `-count=1` disables test-result reuse, and `-timeout=180s` limits each test process to three minutes. This adds offline receiver evidence only, not end-to-end native delivery, production compatibility, completed-import or edition evidence. Independent review and final validation remain separate.

### Configuration and private use

Use the existing build and synthetic run instructions above. Add both startup values to enable this receiver:

| Variable | Required value when enabled |
| --- | --- |
| `MUSIC_FLOW_LIDARR_PASSWORD_FILE` | A separate read-only mounted password file outside Git. At most 1,024 bytes in the file; after surrounding whitespace is removed, 16–256 visible ASCII characters, where ASCII is the basic Latin character encoding. No internal spaces. It must differ from the administrator password. |
| `MUSIC_FLOW_LIDARR_INPUT_PREFIX` | The clean, absolute, non-root POSIX path used by Lidarr for the mounted input library; POSIX names the Unix-style path convention here. For example, `/synthetic/music` maps to this service's input root. No trailing slash, hidden component, traversal, Windows syntax or control character. |

With both values absent, the receiver is disabled. One absent value, an invalid prefix or an unreadable/invalid secret stops startup. There is no secret in Settings, a request address or a log. Settings shows configured/disabled, separate secret presence and the mapping. Existing hints keep their saved mapping, including after restart or disabling the receiver.

For a private synthetic container, mount a separately generated password at `/run/lidarr-password`, read-only, and add these arguments to the run command. `--mount` adds the mounted file; `--env` sets startup configuration. The host file must be readable by container user `10001`. Do not put its value in a command argument.

```sh
--mount "type=bind,source=$work/lidarr-password,target=/run/lidarr-password,readonly" \
--env MUSIC_FLOW_LIDARR_PASSWORD_FILE=/run/lidarr-password \
--env MUSIC_FLOW_LIDARR_INPUT_PREFIX=/synthetic/music
```

The exact route is `POST /notifications/lidarr`. It requires Basic authentication with fixed username `lidarr` and the separate notification password. Both credentials use fixed-length constant-time comparisons. An administrator session does not authorize it, and notification credentials do not authorize browser actions. Use encrypted private transport for any future remote use; Basic authentication does not encrypt credentials.

Only this exact route bypasses browser form parsing and the browser request token. It rejects every supplied browser Origin or fetch-site header, query parameters, unsupported methods, compressed bodies and content types other than `application/json` with an optional `charset=utf-8`. Browser routes retain their session, origin and cross-site request forgery protections. Authentication occurs before body parsing.

### Wire evidence and validation

The pinned [builder](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookBase.cs), [settings](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookSettings.cs), [proxy](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookProxy.cs), [event enum](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookEventType.cs) and [Newtonsoft serializer](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Common/Serializer/Newtonsoft.Json/Json.cs) establish these rules:

- The proxy defaults to POST, sets `application/json`, and supports Basic credentials. Its `ToJson` extension uses camel-case property names and omits null properties. The event enum overrides default camel casing: the wire values are exactly `Test` and `Download`.
- `Test` has sample Windows paths and a deliberately nonstandard sample artist identifier. The receiver validates the bounded JSON structure, where JSON is the JavaScript Object Notation data format, but does not interpret sample paths or identifiers. It commits only the latest receipt type, time and zero file count. It creates no hint or job.
- `Download` supplies independent `tracks` and `trackFiles` arrays. One file can cover multiple tracks. The receiver never joins their positions. It interprets only `eventType`, `album.id`, `album.mbId`, optional `album.title`, `isUpgrade`, and each `trackFiles` entry's `id` and `path`.
- `album.mbId` is unverified release-group evidence, not an edition. The pinned [album payload model](https://github.com/Lidarr/Lidarr/blob/v3.1.0.4875/src/NzbDrone.Core/Notifications/Webhook/WebhookAlbum.cs) declares it as a string and copies `ForeignAlbumId` without an identifier check. The serializer omits null properties. Absent, null, empty and all-zero values are therefore treated as no reported identifier; Review says **release group not reported**. Other nonempty values must be a hyphenated UUID, a universally unique identifier; malformed text and non-string values, including numeric zero, are rejected. This model evidence does not establish whether a real successful import emits missing identifiers. Local album/file numbers must be positive 32-bit integers; file numbers and paths must be unique within a delivery. `isUpgrade` must be a boolean. No release, recording, release-track, completion or prior-file relationship is inferred.
- Unused fields, including tracks, artist details, downloader data, addresses, deleted files and quality, are bounded and discarded. No payload address is fetched. This is not a validator for all unused Lidarr fields and does not claim compatibility with other event types or versions.

Exact request limits: 1 mebibyte of body; one top-level object and no trailing value; 12 nesting levels below the root; 50,000 JSON values; 64 keys per object; 64 bytes per key; 8,192 bytes per string; 512 entries per general array; 1–256 `trackFiles`; 512 bytes for the album title. Duplicate keys, including Unicode case-fold aliases and escaped spellings, are rejected even in discarded data. For example, `s` and `ſ` (U+017F, the Unicode long s character) are equivalent keys. Comparisons stay within the 64-key object limit. Invalid Unicode bytes and unpaired escaped surrogates are rejected, not replaced.

Reported file paths and configured prefixes have a 4,096-byte limit and a 255-byte limit per component. Paths must already be clean and absolute. The receiver refuses explicit dot/traversal components, repeated or trailing separators, hidden components, backslashes, colons, leading/trailing component whitespace, control/format characters and the Unicode replacement character. It does not clean, decode or normalize names before mapping. `/synthetic/music-other/file.flac` is not inside `/synthetic/music`. A valid path outside the prefix remains **unmapped**; mapped formats other than `.flac`, `.m4a`, `.mp3` and `.wav` remain **unsupported**. Unsupported formats are visible and are never read or queued. Unsupported WAV codecs report an inspection error after safe copying and are not queued.

A successful Test or Download returns status 204 only after durable commit. Download updates all listed paths and the latest receipt in one transaction. A failure returns no success: 401 for credentials, 403 for browser/query requests, 404 when disabled, 405 for methods, 413 for a body that cannot be read within the limit, 415 for content type/encoding, 400 for payload validation, or 503 for a failed save/capacity refusal. The sender must retry failed deliveries; no raw payload is retained for replay.

### Durable hints and observation

```mermaid
flowchart LR
    A[Authenticate and validate] --> B[Atomic receipt and latest per-path hints]
    B --> C[Next scheduled or manual scan]
    C --> D[Bounded directory discovery first]
    D --> E[At most 16 hints in 30 seconds]
    E --> F[Recheck hint revision, job revision and source]
    F --> G[Atomic observation and Review or existing hold]
    G --> H[Separate per-track completion and identity approval]
```

- A hint is the latest report for one reported absolute path, not an event identifier or an exactly-once record. Every delivery advances that hint's revision and clears its previous observation, even if the bytes and identifiers in the report are identical. Each revision saves its reported prefix and mapped relative path. Retry cannot remap it; only a later delivery can replace the mapping.
- Storage is limited to 1,000 paths and one latest receipt. A delivery that would exceed the limit is refused in full, without updating existing paths or the receipt. There is no automatic eviction or unbounded event history. Songs lists 50 reports per page, state counts, latest receipt, escaped paths and errors. Revision-bound Dismiss removes only a report; it does not skip discovery or change any job/file. Another delivery can report it again.
- Pending and deferred reports survive restart and run at the next five-minute or manual scan, not in the request handler. Each scan completes its bounded directory pass first, then tries at most 16 hints with a shared 30-second deadline. Oldest attempts go first. Before the first slow inspection, one transaction saves scheduling progress for the whole selected batch of at most 16 hints under the store lock. Admission changes only the attempt time, not the report revision, evidence, state or receipt. This time records scheduling progress, not successful source inspection; some admitted revisions can become stale or remain uninspected when a pass stops. Duplicate delivery and ordinary manual retry preserve the last-attempt time while advancing the revision and clearing the old observation. A retry of an older unsupported WAV report preserves its prior observation evidence until a new observation replaces it. Repeated delivery cannot reset that scheduling history and keep later pending paths from being tried, including when all 16 selected revisions change during the first slow inspection. Stale results still cannot change newer reports or administrator decisions. A failed admission rolls back the whole batch and starts no inspection. Busy queued/active jobs and all pending publication journals stay **deferred**, without a successful observation claim. A persistent busy path cannot occupy the first slot forever. Worker pause does not stop observation.
- The same serialized discovery gate, safe source opens, hashes and private inspection copies serve both paths. Symbolic links in any component and non-regular sources are refused. A source observation is saved only after the final hint revision, job revision, busy-state and source checks. Changed job state or a new delivery discards stale results. Observation and any job/history change commit together; a failed save cannot claim successful inspection.
- A scan intent is saved before a private scan copy is created. An unresolved intent holds scans across restart and prevents dismissal of its report. An unidentified intent prevents all report dismissal. A failed cleanup wakes scheduled discovery, which stays running and logs the hold.
- Open **Scan recovery** to review an intent. Acknowledgement audits the exact stored bytes and leaves every staging entry in place. Keep other writers out of both the database and staging; the service locks are advisory. Stop the service before inspecting staging. Do not remove publication staging, journals or retained evidence.
- During root and startup validation, sign in to see the read-only startup hold. All service actions and evidence acknowledgement stay unavailable until validation succeeds. If startup fails, repair the reported problem and restart. After startup succeeds, sign in again and open **Scan recovery**. The recovery page does not read staging during stalled scan cleanup. Held-job digest and journal validation still refuse unsafe startup.
- Malformed reports stay visible and hold scans. Open **Scan recovery**, review the complete quoted report, and acknowledge it to retain its original bytes in the audit. Resolve all scan intents before acknowledging a malformed report. The database retains report and intent acknowledgements without an aggregate record or byte quota. Disk capacity is finite; preserve audit records and investigate write failures.
- Oversized or unsupported report and intent evidence stays held. Preserve the database and staging for offline investigation; see [the recovery plan](LIDARR-DURABLE-SCAN-PLAN.md).
- States are **pending**, **deferred**, **observed**, **error**, **unsupported** and **unmapped**. An observation error retains a message of at most 1,024 bytes plus a truncation marker and requires the protected Retry observation action. Cancellation or deadline expiry that kills an inspection child process keeps the hint deferred, including when the tool returns a wrapped process-exit error rather than a context error. The existing typed interruption check keeps genuine non-cancellation failures as errors. Revision checks still prevent an interrupted attempt from overwriting a newer report or decision. Pending/deferred work is tried automatically at later scans. An older mapped WAV report saved as unsupported can be retried explicitly at its current revision. The saved mapping and earlier unsupported message remain; cleanup evidence or exhausted retry holds prevent this action. Unmapped paths and other unsupported extensions still cannot be retried. Retry of an observed report requests a new observation only. A new delivery can also replace an error. Neither retry nor dismiss changes jobs or files directly.
- New supported files become Review only. Changed files use the existing source-change/hold rules. Unchanged approvals, profiles, corrections, source-bound skips, ownership and journal behavior stay. An upgrade flag creates no source link; deleted-file data triggers no deletion. No provider request, approval, automatic initial processing, conversion or publication follows from a report. Every approval still requires separate completed-import consent.
- Review shows unverified reported album/release-group evidence separately from the observed source hash/time and the current saved Review source version. These are observations, not proof of identity or a live file read. A later source change can invalidate an observation; approval independently rechecks the source. Ordinary directory discovery can find files even without a report or after a report is dismissed.

The custom-script hook also exposes a release identifier, but it cannot independently establish the imported edition. In the inspected [Lidarr import source](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/MediaFiles/TrackImport/ImportApprovedTracks.cs#L329-L347), the album event takes the release from the first import decision, while requiring only one successful decision in that album group. The [script source](https://github.com/Lidarr/Lidarr/blob/350860e524029b7fb4165ed14fbcabb11217ada2/src/NzbDrone.Core/Notifications/CustomScript/CustomScript.cs#L88-L126) passes that value as `Lidarr_AlbumRelease_MBId`. The first decision can fail; the value is an event-level candidate, not proof for a successfully imported file. This source reading does not establish the behavior of a deployed Lidarr instance.

The existing filesystem and tag-library deadline limits still apply: a blocked kernel read or native tag call has no hard cancellation guarantee. No browser/screen-reader, live payload, real-media, production-storage or player acceptance is implied by the offline synthetic tests.

## Reviewed initial-library processing

This path reduces final processing consent, not individual review. It does not match identities, infer completed imports, approve future arrivals or make the milestone production-ready.

1. Open each eligible track in Review. Complete every normal approval input, including identity evidence, identifier and optional-tag choices, evidence retention, profile and completed-import confirmation. Save any separate title, artist, lyric, relationship, accepted-release-value, instrumental or classical-mapping decision through its own action first. Their unsaved controls cannot authorize those decisions.
2. Open **Other ways to finish** and select **Save for batch**. This saves the prepared review for a later processing decision. This checks the normal approval rules and saves the complete review at its exact source version and new revision. It changes neither the job profile nor approval, queue or files. Rejected and unsubmitted fields remain escaped on the page; stale values do not move to a newer review.
3. Open **Reviewed initial library** from Review. Choose 1–1,000 saved reviews within the admission limits below and select **Preview exact selection**. Only never-approved tracks with no output, source link, pending work or earlier processing attempt qualify. The preview freezes those exact members, revisions, decisions, source order and release membership. Its compact summary includes every frozen member, with the exact path, revision, source version, title and profile. Each ordinary detail link shows the existing full member article: effective outgoing fields, profile, identifier omissions, lyrics, artwork size and complete decision evidence. Other tracks remain visibly separate. Read the current and saved discovery status: unsupported files, partial scans and errors can leave files undiscovered, and no traversal establishes import completion.
4. Inspect the exact saved selection and its linked member details. Each authenticated detail link binds the immutable preview number and fixed stored member index, starting at zero. Absent, replaced or consumed selections and invalid indexes are refused; an old link never opens a newer selection. Opening either page checks the complete saved preview, saved member records, source order, release membership and exact composer-record presence, acceptance, revision and integrity. It does not read sources or reconstruct approvals, and it does not establish current source integrity or release-value authority. One independent unchecked consent names the whole selection and every linked detail, not only the details opened. A detail visit grants no consent. That consent authorizes **Approve exact selection and queue**. Every selected source is read again. Changed revisions, decisions, order, membership, source bytes or approved release-value authority refuse the whole set. The combined proposed approvals must satisfy release credits, positions, known totals, identifiers and the unassociated-folder guard. Proposed approvals cannot supply accepted release values to each other. New arrivals are never added; stale selected members are never omitted.
5. All selected approvals, queue states, History events and preview consumption commit in one transaction. A write failure rolls them all back. The existing worker processes each approved track independently, with normal staging, validation, ownership and collision checks. A later publication failure affects that track, not other approved tracks. Pause prevents starts; saved reviews, preview and queue survive restart.

The transaction checks the latest preview identifier and a hash of its admitted bytes before consuming it. An edit restored to the same bytes before that check is not detected. Deletion and recreation with the same identifier and bytes is also not detected. Detecting those changes requires a durable generation record.

```mermaid
flowchart LR
    A[Review each exact source] --> B[Save complete review unapproved]
    B --> C[Select exact saved reviews]
    C --> D[Compact summary of every frozen member]
    D --> H1[Exact member links: full values and evidence]
    H1 --> D
    D --> E[Whole-selection consent and all checks]
    E --> F[One transaction for approvals and queues]
    F --> G[Independent validated publication]
    A --> H[Unresolved or skipped: no approval]
```

A later saved track decision invalidates its complete review, including Skip, a draft action, a source change or a source link. Save it again and create a new preview. A new preview replaces the old one; old consent cannot apply the new selection. A Settings profile change does not replace saved choices. A source-order change requires new complete reviews, and any stale title resolution still needs its ordinary explicit resolution first.

The preview is database state, not a filesystem snapshot or publication guarantee. External writers must remain stopped after completed-import confirmation; the worker still refuses changed source bytes. No live provider, real-media, browser, assistive-technology, player or deployment acceptance is established by synthetic tests. Automatic future-import approval and the remaining first-release integration gates stay open.

### Initial-library capacity and offline evidence

**Enabled scope: 1–1,000 individually reviewed initial tracks, only when both current and resulting saved data fit all limits and every normal validation passes.** This is not general support for 1,000-track libraries. Metadata copies in approved records can make a selection too large even when its prepared records fit. One gibibyte (GiB) is 1,073,741,824 bytes. The guarded private probe below used a one-GiB runtime; earlier unguarded measurements are historical, not evidence for this limit change.

Current job count and byte checks run in the database before any job or saved-preview decode:

- At most 1,000 saved job records in total, including unselected and earlier-approved jobs.
- At most 8,388,608 encoded job bytes in total and 524,288 bytes in any one record, including artwork and evidence.
- Relevant composer records have a separate initial-only aggregate limit of 8,388,608 encoded bytes and the existing 1,048,576-byte per-record limit. Only the prepared track or frozen/explicitly selected jobs supply release and mapping-draft references. Each distinct release counts once, including unaccepted records. Unrelated unselected composer records cannot block this selection. All-job count and byte limits still include unselected jobs. Composer size checks precede any composer decode. Integrity encoding and full-edition validation run once per distinct authority in each locked initial request, and once again per save transaction. Every track still checks its own source, exact tuple, principals, consents and outgoing tags; no cache survives a request or transaction.
- After current job admission, a saved preview must fit within 25,165,824 bytes and contain 1–1,000 members before it can be decoded into application records. The size check precedes the database member-count check. Its selected job identifiers then determine composer admission, before any composer record is decoded.

These bounds are not permission to omit artwork, evidence or members. Both current and resulting saved records must fit the same total and per-record byte limits. A smaller selection or individual approvals may be necessary. A smaller selection cannot bypass an over-capacity current library. Do not remove evidence to meet the bound. Initial preparation and approval check the exact bytes that their saves will store. The total is the current raw stored size, minus replaced raw records, plus exact replacement sizes. The shared save transformation includes the new revision and complete-review invalidation; approval projection also includes the final message and actual preview number. Projection does not change retained snapshots. Selected records with unknown structured fields are refused rather than saved with evidence removed. Unselected raw records remain unchanged.

Preparation, preview creation, saved-preview display and final application repeat the check under the store lock. Preview insertion uses its actual database-assigned number inside the transaction; failure rolls back and retains the earlier preview. Display needs no source reads and returns a small capacity refusal without processing consent if the proposed saved jobs no longer fit. Failed saves retain jobs, History and the earlier preview. This guarantee applies only to initial processing: ordinary edits, discovery and publication may later exceed the bounds and block initial requests. An older over-capacity preview needs a new, smaller selection; its old consent cannot apply it.

Preparation, preview creation and final consent can hash the selected sources before taking the shared store lock. Final consent uses the identifiers in the numbered preview. Each request closes the database rows before reading files and keeps its digests only for that request. Under the lock, approval reopens the source for reading and compares the file identity, size, modification time and change time. A changed or missing observation takes the ordinary hash path. A source mismatch refuses the selection. Additional supplier checks and preparation response checks can still hash under the lock. External writers must remain stopped after import confirmation.

Six focused offline synthetic tests passed for this change. They covered selected-source hashing while another caller held the lock, a same-size rewrite, library capacity, preview member admission, stale membership, writer-transaction conflicts and rollback. The check used synthetic media on local storage. Slow-storage latency remains unmeasured.

Preview creation checks input admission before construction. It encodes one bounded member at a time into a fixed-capacity 25,165,824-byte buffer. It checks remaining space before retaining each encoded part; it never encodes the whole selection into an extra temporary buffer before checking its size. A refused preview transaction retains the previous stored preview. The existing single preview record and artwork copies remain; no per-member storage or background workflow was added. Exact decision comparison is per member, and each release's membership is recorded once.

One nonblocking request gate covers preparation, selection preview, summary, member detail and final consent until response writes finish. Other initial requests receive a small 503 busy response, rather than waiting with more loaded snapshots. A capacity refusal returns 409 with escaped submitted choices, within the request-body bound: 131,072 bytes for selection/apply and 328,436 bytes for the complete Review form. Initial mutations refuse query-string fields; exact body fields and existing authentication and request protection remain required. It does not load Review or accepted release values. Each preparation input and response snapshot checks capacity under the same store lock as its job, release-view and source reads. The renderer uses the returned job and release comparison without loading them again. Growth after route admission therefore cannot bypass these limits. Ordinary approval reads keep their existing behavior. The frozen count and stale blocking warning appear before long lists; a current row is selected only at the frozen identifier and revision.

```mermaid
flowchart LR
    A[Authenticated initial request] --> B{Response gate free?}
    B -->|No| C[Small busy response]
    B -->|Yes| D{Current jobs within bounds?}
    D -->|No| E[Escaped capacity refusal; preview stays saved]
    D -->|Yes| H{Exact resulting saved records fit?}
    H -->|No| E
    H -->|Yes| F[Normal validation, operation and complete response]
    E --> G[Release gate]
    F --> G
```

Preview and apply failures use a request-only error page, not the saved preview. It retains every parsed submitted value except the request token, including repeated and unknown fields, with escaped text and no consent controls. A single valid submitted preview number can link only to that exact selection; the target refuses an absent, replaced or consumed number. Missing or invalid numbers give no selection link. Preparation keeps valid Review inputs; failures after its save do not claim that nothing was saved. Pre-authentication, body-limit, capacity and busy refusals keep their existing protection.

Compact rendering reduces repeated response content, not stored-preview decoding. Both summary and detail still use the bounded full `Store.Initial` read and validate the complete preview. No evidence is truncated and no member is omitted. A large member can still produce a large detail response. The prior private 1,000-member mapped probe observed about 17.55 million response bytes on both saved-preview and common apply-error pages. That is prior response-size evidence, not a browser-memory or usability measurement. This rendering change has not repeated that private probe; exact-candidate measurement and independent validation remain separate.

Final consent still reads every selected source and rechecks identity, explicit completed import, profile, exact decisions and current approved release authority. It then checks the combined release and folder set. Proposed members supply no accepted release authority. Approval, queue states, History and preview consumption still commit in one transaction. Normal publication remains independent.

**Guarded 1,000-track evidence.** The private report `.context/initial-guarded-9575efa5/report.md` records the exact saved-size guard with only the selected-member limit and its two displayed strings raised. It is prior evidence, not a new measurement of this checkout. Five synthetic runtime cases passed: three approved all 1,000 members, while two refused growth that would exceed the unchanged final limits. The protected preparation, preview, display and consent routes were used. Every case had 1,000 distinct synthetic source files; their hashes were unchanged. The worker stayed paused, and no output was published.

| Prior fixture | Prepared job bytes | Saved preview bytes | Resulting job bytes | Largest resulting job | Full preview response bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Small records | 2,012,540 | 5,094,453 | 3,010,679 | 3,014 | 8,040,738 |
| Varied artwork and lyrics | 4,756,216 | 13,207,775 | 8,380,325 | 8,795 | 10,489,634 |
| Varied content with one large record | 4,755,798 | 13,206,539 | 8,379,507 | 523,264 | 10,254,132 |
| Growth distributed across records | 8,380,294 | 120,211 retained prior preview | Full selection refused | Not saved | Not displayed |
| Growth with one large record | 8,380,303 | 118,666 retained prior preview | Full selection refused | Not saved | Not displayed |

All 3,000 successful projected record lengths and content hashes matched the actual saves. Each success used one consent, queued 1,000 History rows, consumed the preview and refused replay. The probe also checked exact current aggregate admission and one-byte overflow, a current oversized record, missing consent, last-History-write rollback, stored-row identity, and later unselected growth that raised the exact resulting total to 8,388,609 bytes. Failed requests retained jobs, History and the prior preview. Three blocked response writers each caused 32 concurrent initial requests to return small busy responses. Approval validation and the response-lifetime gate were unchanged.

The runtime containers had no external network, a read-only checkout and dependency cache, a one-GiB memory limit, zero swap and two processor cores. The largest runtime container peak was 220,192,768 bytes, including the test client and charged file cache; it is not the production server's memory use. Runtime memory-event counters and swap use were zero. The separate compiler reached 1,073,745,920 bytes, 4,096 above its configured limit, with 820 memory-limit events, no out-of-memory event and no killed process. Do not describe compilation as strictly below one GiB. These were single runs with synthetic non-audio sources, not latency, real-media or production guarantees.

The successful response bodies were 8,040,738–10,489,634 bytes. This remains a client-memory and review-usability concern; no browser layout, browser memory or human review-quality measurement was made. Current regression fixtures use small records for the protected 1,000-member flow and retain bounded 100-member heavy-record stress. Exact final-boundary tests retain both byte limits, preview-number growth, rollback, later unselected growth, malformed previews, stored identity and unknown structured evidence.

**Current limit-change checks.** The full Go suite, `go vet`, focused race checks and independent source review passed offline under the one-GiB limit. The 1,000-member web test starts with 999 saved reviews and saves the last review through the protected form. It refuses duplicate and 1,001-member selections, checks concurrent requests and stale display, rolls back a last-member History failure, then approves all members with one consent. It checks saved values, source hashes, queued History, preview consumption, replay refusal, resulting capacity and pause. The bounded heavy-record cases retain current and projected growth refusals.

A separate synthetic probe used the exact current implementation with normal garbage collection. Three 1,000-member selections passed, with final saved job totals of 3,010,679, 8,380,325 and 8,379,507 bytes; all 3,000 projected records matched the committed records. Two larger results were refused with the prior preview retained. A 25,164,798-byte preview with duplicate member fields was refused before typed member decoding. Across six runtime cases, container peaks ranged from 149,811,200 to 392,773,632 bytes, with no memory-limit or swap events. The worker was paused; no output was published. These measurements do not establish browser usability, real-media performance or whole-service capacity.

**Historical measurements, before exact post-save admission.** The measurements below describe earlier fixtures and limits, not current acceptance. The retained heavy-record tests now use 192-by-192 synthetic artwork and smaller optional text so the final saved jobs also fit.

**Measurement method.** Focused tests used `desktop-linux` and `music-flow-check:dev`, image identifier `sha256:abf763c2dce1f1be323c74a69e5e5ae69210953ed0c3dd137e9cb84606e58abd`. Both builds and runtime probes had two processor cores, a 1 GiB memory limit and no extra swap allowance. Network access and image pulls were disabled. Checkout and dependency-cache mounts were read-only. The environment was `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off`. Build caches, binaries and synthetic stores were temporary; test binaries ran in fresh containers, separate from compilation. No production data, live services or providers were used.

The earlier flow regressions used a valid deterministic 256-by-256 Joint Photographic Experts Group (JPEG) image of 39,934 bytes per track, a 1,740-byte saved identity note, a 4,400-byte optional value, explicit optional-tag decisions, profiles and completed-import confirmation. Every member passed the real complete-review save. The 100-member case was one explicitly associated release. Sources were synthetic byte fixtures; the smaller publication regressions use generated audio.

| Flow probe | Saved job bytes | Preview bytes | Preparation | Preview | Display data | Final consent |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 51 tracks | 3,230,760 | 9,432,312 | 0.352 s | 0.169 s | 0.026 s | 0.187 s |
| 100 tracks | 6,345,076 | 18,524,385 | 0.965 s | 0.365 s | 0.056 s | 0.298 s |

Exact aggregate admission at 8,388,608 bytes passed in 0.406 seconds; one byte over refused. The focused flow container peaked at 223,502,336 bytes, with no memory-limit events or out-of-memory kills. Record-count admission passed at 1,000 and refused at 1,001. Oversized records and prior previews refused before decode. Those tests also covered encoding-buffer exhaustion, 101 selected members against the former 100-member limit, a missing or changed last source, and a last-member History failure with full rollback. The current one-over selection test uses 1,001 members.

**Full handler and slow-response probe.** The ordinary authenticated request test used 100 explicitly reviewed members of one release, with 39,934 artwork bytes, a 1,860-byte identity note, a 17,600-byte optional evidence value and 1,120,000 synthetic source bytes per member. The saved input records totalled 7,863,684 bytes; the largest was 78,639 bytes. The frozen preview was 23,360,709 bytes. Preview creation took 0.591 seconds. The complete escaped page was 5,529,298 bytes and rendered in 0.097 seconds. The maximum-width selection form was 4,969 bytes. Final consent took 0.737 seconds and queued all 100 members atomically.

The test blocked a response writer after the store snapshot was loaded. It then sent 32 concurrent requests across all four initial routes. Every concurrent request returned 503 with at most 256 response bytes, without waiting for the blocked writer. At that point, the container high-water mark was 365,998,080 bytes. The gate became available after response completion. A stale-revision request showed the frozen count and blocking warning before the lists, did not label the changed revision as selected, and offered no final consent.

The same test retained a prior preview enlarged to 48,526,533 bytes, then grew the current library beyond admission. Real handler requests for prepare, preview, apply and display all refused before loading that preview or Review/release data. The four refusals allocated 219,632 bytes in total, retained escaped submitted choices, and left the saved preview unchanged. The library and original preview were restored in the synthetic fixture, and one final consent succeeded.

The recorded capacity probe peaked at 276,373,504 process-resident bytes and 500,699,136 container bytes, including file cache and the deliberately large prior-preview fixture. This left **573,042,688 bytes of measured headroom, or 53.4% of the 1 GiB limit**. There were no memory-limit events or out-of-memory kills. These are measured results for this request envelope, not a guarantee against arbitrary input distributions or all concurrent service activity.

Focused filters were `^TestInitial` in `internal/flow` and `^(TestInitial|TestUnauthorizedMutationsAndSession)` in `internal/web`. Existing tests passed for exact decisions, changed authority/membership, combined release/folder conflicts, source preservation, restart, pause, independent publication, protected forms and request forgery. Formatting and documentation whitespace checks passed. Main owns independent review and full validation.

**Slow-storage and acceptance limits.** The blocked writer tests response lifetime without network access; it is not a browser or transport-throughput test. Source checks remain synchronous. Slow disks or large real sources can keep the gate busy and can exceed the server's three-minute response-write timeout; no throughput or deadline guarantee is made for them. While blocked, further initial requests receive the small busy response. There is no asynchronous approval engine, automatic retry of consent, pagination or automatic future-import authority. Native publication running concurrently with these requests, other-page request floods, browser/assistive-technology usability, real-media, player and deployment acceptance remain unverified. The discovery limit stays 500 supported paths or 2,000 new directory entries per two-minute pass, with durable continuation; no traversal proves completed import.

## Review and processing

1. Select the output profile in **Settings → Format of new copies**. The default is Advanced Audio Coding Low Complexity (AAC-LC), in `.m4a`, at 192 kilobits per second, stereo and 44,100 hertz. AAC is also available at 128 or 256 kilobits per second and 44,100 hertz, and at 256 kilobits per second and 48,000 hertz. MPEG Layer III (MP3), in `.mp3`, is available at 192, 256 or 320 kilobits per second and 44,100 hertz. One additional AAC-LC profile offers mono at 192 kilobits per second and 44,100 hertz. The other profiles and the default remain stereo. Settings and approvals store a profile number; new profiles are added at the end, so a saved number keeps its meaning.
2. In Overview, wait for startup discovery or select **Scan now**. Before the first song, the button is **Scan the source folder**. Inspect the scan status and the new or changed files in Review. Discovery establishes neither import completion nor identity; nothing is queued.
3. Open each track in Review. Select **Search iTunes** to search with the title and artist, or the title and album, then choose a recording candidate. This does not establish the imported edition or fill missing edition fields. See [Metadata lookup](#metadata-lookup). When the imported tags hold MusicBrainz identifiers, you can also compare them with MusicBrainz; see [MusicBrainz identifier check](#musicbrainz-identifier-check). In every case, confirm the recording, exact edition, original credits, track position and existing optional metadata against your own evidence and enter that evidence in the manual identity field. Missing identifiers can be accepted through this explicit manual action; none are created.
4. Correct core fields as needed. Put separate artist credits on separate lines. The current source tags and proposed values are shown together, and each value says where it comes from: **From the file**, **By hand**, iTunes or MusicBrainz. Decide each imported identifier; see [Identifier verification](#identifier-verification). Choose **Format of the copy**. Confirm that this source has completed importing and no downloader is still writing it, then approve the metadata and chosen profile to queue the track.
5. The worker copies the source into staging, checks its integrity, prepares the output, writes approved tags and artwork, reads them back, checks duration and profile, and decodes the complete result before publication. Source decoder errors stop conversion; a valid previous copy remains unchanged.

The profile selector on a first-approval page initially shows the current Settings default, even when discovery ran before Settings changed. A track with saved approval initially shows its saved job profile. Loading the page, changing Settings and scanning unchanged files do not change the job or its revision. Approval requires one explicitly submitted supported profile, with the existing revision, source, identity and consent checks. It saves that selection even if Settings changed after the page loaded; it never substitutes the latest default. A missing, repeated, invalid or unsupported form choice is refused without saving. A changed source also keeps its saved profile until explicit approval. Check and retry keeps the approved profile; explicit Rebuild still uses the current Settings default. A profile choice is part of this approval, not an ordinary metadata draft. The separate complete first-approval review below explicitly saves it while still unapproved; that saved review then supplies the displayed profile instead of the Settings default.

Mono mixdown combines channels and loses stereo separation. A new encode must match the saved profile's codec, channel count and sample rate. The worker checks all three in staged output before it creates a publication journal. A mismatch stops publication and keeps the source, failed stage and previous output. Compatible audio instead must keep its original codec, channel count and sample rate.

A synthetic test forced a real encoder to use 48,000 hertz with a 44,100-hertz profile. The earlier worker published that output. Another synthetic test forced MP3 bytes into an `.m4a` filename under an AAC profile; the earlier worker also published that output. The corrected worker refused both rebuilds and preserved the source and previous output. A separate generated 48,000-hertz AAC source retained its original encoded audio and rate with the 44,100-hertz profile. See `/tmp/music-flow-profile-rate.RaNyaB/red.log`, `/tmp/music-flow-codec-probe.Ez8iXx/probe.log` and `/tmp/music-flow-codec-validation.UsqtZy/test.log`.

Another synthetic probe forced MP3 audio into an MP4 container named `.mp3`. Tag writing changed its encoded audio hash, so the worker held that job. This one probe does not prove that every mismatched container is refused. See `/tmp/music-flow-container-probe.hxUugQ/probe.log`. A later rebuild check reached the same hold before its proposed container assertion; `/private/tmp/music-flow-wrong-container.KnhPmm28/test.log`.

A separate host-tool probe encoded generated audio as MP3 in both an MP3 container and an MP4 container. `ffprobe` reported `mp3` and `mov,mp4,m4a,3gp,3g2,mj2` as their respective `format_name` values. The service does not currently check that field; this probe did not test the container image or publication.

The focused Go checks ran offline as user 10001. Each command exited 0:

```sh
go test -p 1 -count=1 -timeout=50s ./internal/flow -run '^Test(WrongCodecEncodeKeepsPublishedCopy|WrongSampleRateEncodeKeepsPublishedCopy|WrongChannelEncodeKeepsPublishedCopy|MonoProfileKeepsCompatibleStereoAudio|CompatibleLossyKeepsOriginalSampleRate|EveryProfileEncodesLosslessSource)$'
go vet -p 1 ./internal/flow
```

A local image also published generated 48,000-hertz AAC through the actual forms with a 44,100-hertz profile. Both separate consents were required. The source bytes and encoded audio packet hash stayed unchanged. The stopped database retained the selected profile and had no pending journal. The non-atomic build snapshot matched the checkout at five observations, before the codec-validation correction. See `/tmp/music-flow-rate.tAXddlTW/REPORT.md`. This image case did not test transcoding, interrupted recovery, players, real media or production.

```mermaid
flowchart LR
    A[Private source copy] --> B{Compatible lossy audio?}
    B -->|Yes| C[Copy encoded stream with original properties]
    B -->|No| D[Encode with saved profile]
    C --> E[Validate audio, tags, expected codec, channels and sample rate]
    D --> E
    E --> F[Save journal, then publish]
```

Pending publication recovery uses the saved journal and its validated bytes, not current Settings. It does not mix channels or encode again. Check and retry without a journal uses the saved approval profile; explicit Rebuild uses the current Settings profile. Neither path bypasses source, ownership, identifier or file-set checks.

A saved profile that is null, repeated, noncanonical, non-integer or outside the supported range cannot authorize processing. When the saved identity and journal can be checked, the worker preserves the exact record behind a hash-bound hold. It fails closed when it cannot check them safely. A missing profile remains the legacy profile zero. An independent observation or journal recovery can proceed only after the saved state, identity and pending journals pass their safety checks. A conflicting pending journal still blocks publication. There is no in-app hold resolution.

Synthetic profile, queue, recovery and observation checks passed on an isolated combined candidate with 80 selected tests and scoped Go vet. The integrated checkout passed focused cross-feature checks and scoped Go vet in `/tmp/music-flow-profile-integrated.LFGXddzc/check.log`. These checks used synthetic data. They do not establish live-media, player, power-loss or production acceptance.

An offline native probe used FFmpeg 5.1.9 in `music-flow-check:dev`, Docker context `desktop-linux`, no network, read-only checkout and dependency-cache mounts, and `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off`. These Go settings select the dependency cache, temporary build cache and disabled module proxy. The generated one-second stereo source used separate 440- and 660-hertz tones. Encoding with `-c:a aac -b:a 192k -ar 44100 -ac 1` produced AAC-LC, 44,100 hertz and one mono channel; a full decode succeeded. Here `-c:a` selects the audio encoder, `-b:a` sets the audio bitrate target, `-ar` sets the sample rate and `-ac` sets the channel count. The measured stream bitrate was 122,921 bits per second on this short signal: 192 kilobits per second is a target, not a guaranteed measured rate. This probe and the synthetic tests do not establish listening quality, real-media, browser, player or deployment acceptance.

Compatible AAC-LC and MP3 audio at 44,100 or 48,000 hertz with at most two channels retains its encoded audio and original channels, **even with mono selected, above the selected bitrate or in the other supported format**. Other supported sources are encoded from the source file, not from a published lossy copy. Free Lossless Audio Codec (FLAC) and Apple Lossless Audio Codec (ALAC) sources are supported. See [FLAC sources and damaged audio](#flac-sources-and-damaged-audio). Video, playlists disguised as audio, multiple audio streams, unknown codecs, files above 512 mebibytes, tracks over four hours and artwork above two mebibytes are refused. Tool processes have a ten-minute execution limit and bounded diagnostic output.

### FLAC sources and damaged audio

A FLAC header can hold an MD5 and the length of the complete audio. Conversion compares them with the same decoded audio that goes into the copy:

| Source file | Result |
| --- | --- |
| The MD5 agrees | The copy is made. Extra bytes after the last audio frame do not matter. |
| The MD5 differs: the audio is damaged, or a part is missing | The job fails, and no copy is published. Replace the source file. |
| The header holds no MD5, but the length | The checksum of each frame must be right, and the number of samples must agree with the header. Then the copy is made, also with extra bytes at the end. FFmpeg can replace a frame that has a damaged frame header with a repeat of the frame before it; the length then still agrees, and only an MD5 can find this. |
| The header holds no length, for example because the encoder wrote to a pipe | The file is refused with "expected one audio stream, at most four hours and eight channels". Encode it again to a file. |
| The FLAC audio is in an MP4 file | FFmpeg must decode the file without an error, and the checksum of each frame must be right. Whole missing frames cannot be found. |

For a file with extra bytes, conversion first writes a temporary lossless file without them in private staging, checks it against the same header, and removes it afterwards.

The check applies to the audio only. An odd embedded picture, for example WebP, an unknown type or a cut picture block, does not stop the conversion. A very short file (measured with 0.03 seconds) with some megabytes of extra bytes is refused as damaged, although its audio is good. Remove the extra bytes or replace the file.

The same comparison decides whether AcoustID gets a fingerprint of a file with extra bytes. Conversion never changes the source file. Sources in other formats must decode without an error.

At first publication, output mirrors the imported directories and filename stem. Only the audio extension can change. Rebuilds retain the recorded published stem and reuse saved approvals, artwork, lyric selection and corrections. Profile changes do not alter existing approvals or copies; select Rebuild explicitly. Rebuild never asks a provider; to ask iTunes for newer values, see [Metadata refresh](#metadata-refresh). Source changes at the same path return to review. Confirm the same recording and edition to carry the saved metadata forward, or record a different identity; see [Changed recording or edition](#changed-recording-or-edition). A changed source filename is a new scan entry. You can link it to the published track by hand; see [Link a new source to a published track](#link-a-new-source-to-a-published-track). Automatic upgrade association is not implemented.

Album and album-artist values must agree with already approved tracks in the same source folder. This is a conservative folder-level check, not release identification. It compares only tracks in no release, whose release identity is not established. A track in a release is checked against the approved members of its release instead, so two releases in one folder are not held to each other's album. A member approved as a different identity leaves its release and, at that approval, is held neither to its old release nor to its folder. Once in no release, it counts for later approvals of tracks in no release in its folder. An approval that confirms the same recording and edition keeps unchanged saved album and album-artist values, even where they differ from its folder; a changed value must agree. It does not propagate album edits, infer classical credits or merge recordings. To check a release across folders or discs, associate its tracks explicitly; see [Release membership](#release-membership). Every track needs its own approval. A release-wide correction of the album and album artists is available only for associated members; see [Release-wide correction](#release-wide-correction). A track in no release under review as a different identity still counts, even while skipped, because its published copy keeps the saved approval until its own replacement is validated. A new album or album-artist value for a folder of tracks in no release therefore needs those tracks associated as one release first.

Pause prevents new worker starts; an active job finishes safely. Cancel applies only to queued work before publication. Skip and Cancel save a decision for the exact scanned source version. The decision survives output holds and restart: retaining output changes or a successful Check and retry returns that source to Skipped without queuing work, even without approval. Both actions refuse to restore a skip if the source bytes changed. Return to review or a successful scan of a different source version clears the skip. Older records still in Skipped retain that decision; an older Held record alone cannot establish a lost skip. All five job-action forms submit the displayed revision; a missing, invalid or stale revision changes no state or history. Retry always rechecks saved ownership and source integrity. Approval is tied to the exact source bytes, not the last scan or the presence of saved metadata. After output restoration, retry returns an unapproved source without a saved skip to Review instead of processing it. Records without an approved source version need explicit reapproval; pending publication journals without that evidence stay held for manual recovery. No approval is inferred for older records. The interface does not show actions for unsupported transitions.

### Explicit instrumental status

Open **Instrumental status** from a published row in Songs, or from Review. **Unknown** means no saved instrumental decision. It does not mean that lyrics exist or that a lookup failed. Missing lyrics, file absence, imported tags and provider results never verify a track automatically. Existing missing-field warnings remain separate from this status.

Earlier versions allowed an operator to record evidence that an unpublished track had no vocals. Review shows an existing draft so the operator can discard it. New tracks can use **Instrumental status** after publication.

For a lyric-free published track, enter evidence for the exact recording. Evidence must contain 1–2000 bytes after surrounding whitespace removal; this is a byte limit, not a character limit. **Verify instrumental status** saves the evidence, source path, exact source version and consent time. Review and this page show the escaped evidence. Songs, notices and History do not include the evidence text.

Published verification checks the approved track for lyric content. It checks all values, including a nonempty later value after an empty first value. Content keys are `LYRICS`, `SYNCEDLYRICS`, `UNSYNCEDLYRICS`, `SYNCHRONIZEDLYRICS`, `UNSYNCHRONIZEDLYRICS`, `USLT` (the native untimed-lyrics frame) and `SYLT` (the native synchronized-lyrics frame), with case and punctuation normalized and colon-qualified descriptions allowed. `LYRICIST` and `ORIGINALLYRICIST` are credits, not lyric content; they do not block an instrumental decision and remain saved. This narrower content rule does not relax the broader identifier/uncertain whole-tag guard. No lyric value is removed to permit verification.

An offline probe of the pinned `go.senan.xyz/taglib v0.15.0` confirmed that its property interface keeps the listed plain content keys and lyricist credits in synthetic `.flac`, `.mp3` and `.m4a` files. `LYRICS:eng` survived in `.flac` and `.mp3`, but not `.m4a`. The wrapper uses TagLib's property map, not direct native-frame reads. This establishes only those property forms; it is not exhaustive native-tag or player support.

Both verification and **Withdraw instrumental verification** require the displayed revision, approval of the current source, no queued or active work or pending publication journal, and at least one owned output to check. Submission checks actual source bytes and every owned file again. Verification refuses approved outgoing lyrics and owned lyric files. It does not delete lyrics to resolve a conflict. Selecting **Withdraw instrumental verification** returns the status to Unknown. Stop other file writers before submitting: these checks observe current bytes, not exclusive access against external writers.

```mermaid
flowchart LR
  U[Unknown] -->|Evidence, consent and source/output checks| V[Verified instrumental]
  V -->|Withdrawal consent and source/output checks| U
  V -->|Lyric choice or application| B[Refuse: withdraw first]
```

If saved instrumental evidence conflicts with both actual saved lyric content and its lyric policy, ordinary withdrawal is refused. Follow the link to the [separate audited withdrawal](#withdraw-a-conflicting-saved-instrumental-decision). That action retains the exact old evidence before withdrawal. Ordinary verification and unrelated published-status withdrawal keep their existing requirements.

Each status change clears the saved lyric refresh preview explicitly. A new revision alone does not invalidate that preview; withdrawal must not revive it. After withdrawal, inspect and preview a lyric file again before separate approval. Failed checks, stale forms and failed job or History writes leave all state unchanged. Status and its generic History event commit together. Neither action changes audio, tags, lyrics, files, the queue, ownership, profile or the job's existing message.

Restart and rebuild retain the decision. Explicitly confirmed same-recording, same-edition source upgrades and links keep its original evidence version; they do not rewrite that version as if new evidence had been supplied. A different-identity review keeps the prior approved decision until approval of the new identity clears it. Earlier published output stays until its replacement passes validation. A same-identity link carries the earlier approved decision. Cancelling a source link restores the prior review.

Limits: this is status only. Instrumental status applies to a published recording. Release-value reuse still requires no saved approval. This supplies no provider lyric lookup, automatic classification, tag export or player support. Focused checks use synthetic files only; browser, screen-reader, real-media and deployment acceptance remain separate.

### Imported credits, work and movements

Review shows **Credits, work and movements — unverified** when either the current source or the saved approval has one of these TagLib keys: `COMPOSER`, `CONDUCTOR`, `PERFORMER`, `WORK`, `MOVEMENTNAME`, `MOVEMENTNUMBER` or `MOVEMENTCOUNT`. Keys that start with `PERFORMER:` are also shown with their exact suffix, without interpreting it. Values remain separate and in their original order. Other raw tags stay in the imported-tags disclosure; identifier decisions are unchanged.

The two columns distinguish **Saved approval** from **Current source**. Neither column verifies the roles. A first approval starts with these tags from the current source proposal; only independently saved relationship selections can replace Composer, Conductor or Work. Approval of a different identity takes these tags from its current source proposal, without relationship enrichment. A same-identity approval and rebuild keep the saved tags, even when new source tags differ. Title and iTunes refresh leave these tags unchanged. A separate [relationship refresh](#musicbrainz-relationship-refresh) can replace complete composer and conductor tags and exact direct work text after explicit review. Saved work and role decisions appear separately from each other and from unverified imported values. There is no role editor, classification, movement inference or mapping into `ARTIST` or `ALBUMARTIST`. A work name does not verify `MUSICBRAINZ_WORKID`; an unverified work identifier stays saved but is omitted from output.

```mermaid
flowchart LR
  Source[Current source proposal] --> Approval[Explicit approval]
  Approval --> Saved[Saved tags]
  Saved --> Check[Write and read back in staging]
  Check -->|Matching values and valid audio|Publish[Publish copy]
  Check -->|Changed or missing value|Stop[Fail and keep previous copy]
```

#### Offline tag evidence and limits

The probe used `go.senan.xyz/taglib v0.15.0`, whose bundled TagLib is 2.1.1, with Go 1.27.3 and FFmpeg 5.1.9 in the local Linux ARM64 check image. ARM64 is the 64-bit Arm architecture. The container had no network. Inputs were one-second, stereo 440-hertz tones in Free Lossless Audio Codec (FLAC), MPEG Layer III (MP3) and the MPEG-4 audio container (M4A). `WriteTags` with `taglib.Clear`, which removes tags absent from the supplied map, was followed by `ReadTags` and an encoded-audio hash comparison. No tested write changed the encoded audio. These are TagLib property keys, not a claim about native player fields.

| Tested values | FLAC and MP3 read-back | M4A read-back |
| --- | --- | --- |
| Two distinct values with Chinese or Japanese text in each of `COMPOSER`, `CONDUCTOR`, `PERFORMER`, `WORK`, `MOVEMENTNAME` | Exact values and order | Exact values and order |
| `MOVEMENTNUMBER=2`, `MOVEMENTCOUNT=4` | Exact | Exact |
| Two values in `PERFORMER:VIOLIN` | Exact | Key absent, although the write reports success |
| `TRACKNUMBER=03`, `DISCNUMBER=01/02` | Exact | `3`, `1/2` |
| `MOVEMENTNUMBER`: `02`, `2/4`, `Allegro` | Exact | `2`, `2`, `0`, respectively |
| `MOVEMENTCOUNT`: `04`, `4/8`, `Allegro`, `65536`, `-1` | Exact | `4`, `4`, `0`, `0`, `-1`, respectively |
| `MOVEMENTNUMBER=[2,3]`, `MOVEMENTCOUNT=[4,5]` | Both values kept | Only the first value kept |
| One synthetic `MUSICBRAINZ_WORKID` | Exact in the library probe | Exact in the library probe; application output still requires explicit identifier verification |

On M4A output only, the read-back compares `TRACKNUMBER`, `DISCNUMBER` and `MOVEMENTNUMBER` by integer value: each value needs the same number of `/` parts, and each part the same integer. So `03` passes as `3` and `01/02` as `1/2`, but `2/4` read back as `2` and `Allegro` read back as `0` still fail. The approval keeps its zeros; only the M4A file holds the integers. Every other key, and every key in MP3 output, needs an exact read-back. The service does not collapse values or rename unsupported keys to make a write pass. A failed check stops with `tag validation failed for KEY` before publication; for `BPM` in M4A output it adds `M4A stores BPM as a whole number`, so a fractional BPM fails and is not rounded. Tests cover a FLAC source published as MP3, then a failed M4A rebuild for `PERFORMER:VIOLIN`, `MOVEMENTNUMBER=2/4` and multiple `MOVEMENTCOUNT` values; the published files remain unchanged. An MP3 profile can preserve these tested FLAC tags, but a compatible M4A source stays M4A regardless of the selected profile.

Tests also cover approval, restart, validated output and rebuild from all three source formats, unchanged artist fields and other raw tags, omitted unverified work identifiers, a different-identity composer replacement, and role preservation through metadata refresh using a local fake provider. No live provider is called. Preservation covers only tags exposed by `ReadTags`; other native fields, aliases, qualified performer suffixes and numeric boundaries are not comprehensively tested. The new review panel has Go test evidence, not browser acceptance. Real media, broader role evidence, full classical mapping, Plex/Plexamp display and gapless playback remain separate gates.

### Identifier verification

Recognized imported identifier tags are not trusted. The **Identifiers** panel of the review form lists each one with its family, values and evidence, and asks for one choice per tag: **Verify and embed** or **Omit from the listening copy**. Omit is preselected; a tag with conflicting evidence has no preselected choice. Verifying needs written identifier evidence, which is saved with each tag verified in that request. An approval note, a chosen iTunes candidate, an agreeing MusicBrainz check or an AcoustID result never verifies a tag.

- Families stay separate: MusicBrainz release, release group, release track, recording, original release, track artist, release artist, original artist, work, disc and TRM; MusicIP PUID; AcoustID track; ISRC recording code; barcode; catalogue number; Amazon ASIN.
- Tag names are compared in upper case without spaces, underscores or punctuation, so TagLib's spellings for FLAC, MP3 and M4A match: for example `MUSICBRAINZ_ALBUMID`, `MusicBrainz Album Id` and `MUSICBRAINZ ALBUM ID`. Recognized variants also include `TSRC` for ISRC, `UPC` and `EAN` for barcode, and `CATALOGUENUMBER`, `CATALOG`, `Catalog #`, `CATALOGNO` and `LABELNO` for catalogue number. Any other non-lyric-content tag whose normalized name ends in `ID`, such as `DISCOGS_RELEASE_ID`, is an "Other identifier"; spellings with the same normalized name, such as `DISCOGS_RELEASE_ID` and `Discogs Release Id`, are one family, and the original key is kept for display and decisions.
- Values compare without case or surrounding space only where the format is case-insensitive: MusicBrainz, AcoustID, MusicIP and TRM UUIDs, and ISRC codes. MusicBrainz disc identifiers, barcodes, catalogue numbers, ASINs and other identifiers compare exactly, so a case-only change is a conflict.
- Audio fingerprint tags, any non-lyric-content tag whose normalized name ends in `FINGERPRINT` (such as `ACOUSTID_FINGERPRINT`, `Acoustid Fingerprint` and MusicIP's `MusicMagic Fingerprint`), are never written to a listening copy, whatever the identifier decisions. They stay in the source and the saved approval; the review warning names them, and read-back fails if one is present. They cannot be verified.
- Work and public-identity codes: `ISWC`, the International Standard Musical Work Code, and `ISNI`, the International Standard Name Identifier. Each is a separate family, not a recording identifier. Their values compare exactly; no punctuation, space or checksum conversion is applied.
- Catalogue addresses: `SPOTIFY_URI`, `SPOTIFY_TRACK_URI`, `SPOTIFY_ALBUM_URI`, `SPOTIFY_ARTIST_URI`, `SPOTIFY_TRACK_URL`, `SPOTIFY_ALBUM_URL`, `SPOTIFY_ARTIST_URL`, `DISCOGS_RELEASE_URL`, `DISCOGS_MASTER_URL`, `DISCOGS_ARTIST_URL` and `DISCOGS_LABEL_URL`. URI means Uniform Resource Identifier; URL means Uniform Resource Locator. Each listed normalized key has a separate family. Values compare exactly, including case. A bare identifier, an address and another address form are not equated. There is no provider lookup or inferred match.
- These added keys and the spaced spellings `IS WC`, `IS NI`, `Spotify Track Uri` and `Discogs Release Url` passed an offline TagLib 0.15.0 write/read probe on synthetic FLAC, MP3 and M4A files with FFmpeg 5.1.9. TagLib uppercased the keys and kept their spaces and exact values. Publication tests check each expected omitted key directly, then both verification choices for each key, across restart and rebuild. They keep the source bytes and approved tags unchanged.
- Generic `URL`, `LICENSE`, `COPYRIGHTURL`, artist homepage tags such as `ARTISTWEBPAGE`, and free text are not automatically classified as identifiers or as descriptive text. They can contain identifiers. Without an explicit decision, unknown keys outside the recognized families and suffix rules keep their present behavior and can pass through. Values in arbitrary free text are not searched. Detection is not exhaustive. See the outgoing snapshot and the decisions below.
- Conflicting evidence: two tags of one family with different values; several different values in a single-identifier family (release, release group, release track, recording, original release, barcode, ASIN); a MusicBrainz check of this source version that returns another release or recording, or does not list the release track; AcoustID recordings that exclude the imported recording; or, for a changed or linked source, a different value in the new source. Verifying such a tag needs written evidence of the resolution, which is saved with it.
- A verification covers only the exact values. A confirmed same identity (a changed source approved as unchanged, or a linked source) carries it without new evidence unless evidence now contradicts it. A different identity starts without verifications.
- Omitted identifiers stay in the saved approval. Approvals saved before identifier verification have no verifications, so their next copy omits every recognized identifier. This also applies to newly recognized keys in earlier approvals; existing published files do not change automatically. A job row lists identifiers that new copies omit. On a published, held or failed approved track, **Identifiers** opens the same choices; saving changes no file and queues nothing. Select Rebuild to apply them.
- Output is checked by reading the tags back: an identifier without a verification of its exact values fails validation. TagLib maps some MP3 `TXXX` names, such as `MUSICBRAINZ ALBUM ID`, to another key, so verifying such a spelling makes an MP3 copy fail validation instead of writing a different key.

Lyric-content keys take precedence over identifier and fingerprint suffix rules. The [content-key rule](#explicit-instrumental-status) also protects colon-qualified descriptions: `USLT:eng` and `SYLT:eng` cannot be designated as identifier/uncertain, and `LYRICS:ID`, `LYRICS:FINGERPRINT` and `USLT:FINGERPRINT` remain content. Their descriptions do not identify a catalogue identifier or audio fingerprint. The broader whole-tag guards for credits, mixed text, rights and required fields remain unchanged; other identifier and fingerprint keys keep their existing rules.

New first-identity and different-identity approvals record `LyricContentProtected`, which marks the content-aware output policy. Older approvals are not migrated. An older snapshot with a lyric description that the previous identifier/fingerprint suffix rules could omit requires manual review before publication. Any saved designation or verification of a lyric-content key also blocks publication and identifier changes, including stale verifications and pending journals. Rebuild, same-identity approval and an unrelated identifier save cannot erase those decisions or silently restore previously omitted content. The worker holds the job before file changes; saved metadata, owned files and journal evidence remain intact. Publication recovery also refuses these conflicts. A separate confirmation is available only after any active journal has been safely archived, as described below. There is no automatic repair.

Synthetic publication and rebuild checks preserve qualified descriptions in MPEG Layer III (MP3) output. Not all native formats preserve these properties: the pinned MPEG-4 writer did not retain `USLT:ENG`. Exact read-back must reject such output instead of silently omitting content. Source files and saved tag values remain unchanged.

### Confirm saved lyric content policy

Open **Review lyric content policy** from Songs or **Preview all saved lyric content and decisions** from Identifiers. This protected preview is read-only. It lists every exact saved lyric-content key and all values in order, including empty values. It shows saved designations, full or stale identifier verifications, verification-only decisions with no saved tag, written evidence, saved checks and each policy conflict. Canonical embedded lyrics, saved lyric text and the selected sidecar are shown separately. Every owned path has its recorded and current integrity hash and retained-external marker. No qualified value is selected as canonical lyrics or as a sidecar; a decision without a saved tag cannot invent content.

Stop other source and output writers before preview and confirmation. Checks observe current bytes, not exclusive access or past changes. The separate unchecked consent confirms **all** displayed saved content for future validated copies. There is no omit choice. Content that the old policy omitted may appear after a later fresh build.

Confirmation applies **only to the earlier saved `Approved` snapshot**, not to the current source or its review data. It requires the exact displayed revision and full-record preview, a saved approval with a lyric-policy conflict, a current scanned source version, no queued or active work for this track, and **no active publication journal**. Changed-source Review, linked Review with an empty `ApprovedSourceHash`, and an existing different-identity review can use it. It checks actual current source bytes against `SourceHash` and owned output again before the transaction. It never changes `ApprovedSourceHash`, decides identity, approves the current import or grants permission to process. An absent approved source hash is not permission to process. Changed or missing files, a conflicting saved instrumental decision and a replaced track are refused without changing the job. The instrumental conflict uses the existing all-value lyric check; a decision-only record with no saved lyric content does not withdraw or contradict an instrumental decision. A pending journal always blocks confirmation: changing policy under that journal could publish an old stage without the now-required content.

The preview separates the earlier approval and its recorded source hash from the current scanned source, hash and imported title. A changed or linked source remains unapproved for its review. Same-identity confirmation or a separately evidenced different-identity decision, completed-import consent and explicit source approval stay separate and unchanged. An existing different-identity decision, proposals, drafts, selected lyrics and other review evidence remain exact; none are merged into the earlier approval.

For a linked track, preview does not change cancellation eligibility. **Confirmation is a later decision and closes any remaining source-link cancellation window.** The warning appears before the unchecked consent and links to **Check source-link cancellation before confirming**. That page applies its existing checks; the link does not promise cancellation is available. `LinkPrior`, link ancestry and the old replaced job remain unchanged. If the confirmation transaction fails, it does not close the cancellation window.

One transaction sets only the earlier approval's `LyricContentProtected`, removes its conflicting lyric-content identifier decisions and adds a generic History event without evidence text. The record in `lyric_policy_confirmations` keeps the exact raw pre-action job as a string, the approval-only scope, current `SourceHash` and saved `ApprovedSourceHash` (including absence), the link-cancellation consequence, displayed values, previous policy, raw previous designation/verification evidence (including unknown fields), preview identity, consent and time. Unknown fields in the active job and remaining decisions stay. Tags, lyrics, artwork, field sources, corrections, identity, release, source approval, profile, owned/external markers, skip, job state, message and files stay. Nothing is queued. Database failure rolls back all three writes. The evidence record survives restart and later ordinary job saves; there is no deletion action or separate evidence-history page.

```mermaid
flowchart TD
    A[Saved lyric policy conflict] --> B{Active journal?}
    B -->|Yes| C[Existing archive preview: complete unused arrangement only]
    C -->|Separate consent and all checks| D[Archive raw evidence; keep Held, approval and files]
    B -->|No| E[Read-only lyric policy preview]
    D --> E
    E --> I{Saved instrumental decision conflicts with saved lyric content?}
    I -->|Yes; separate withdrawal consent and all checks| W[Retain exact old evidence; withdraw instrumental decision; clear lyric refresh]
    W --> E
    I -->|No; separate policy consent and all checks| F[Protect all saved content; retain old decisions; queue nothing]
    F --> R{Current source already approved?}
    R -->|No| S[Keep Review and drafts; separate identity and completed-import approval]
    R -->|Yes| G[Separate retry or rebuild]
    S --> H[Normal fresh stage and validation only after explicit approval]
    G --> H
```

The archive alone cannot bypass the lyric guard. Its current-source approval requirement is unchanged: changed-source journals cannot use this policy confirmation or the archive extension. Exchanged, partly exchanged and uncertain journals remain blocked; there is no recovery action for them here. Never rewrite hashes, adopt files or remove staging to force recovery. If the output format cannot retain a required qualified tag, exact read-back must fail and keep the earlier output, not silently omit that content. Synthetic tests cover supported and unsupported formats; live media, player, browser and assistive-technology acceptance remain open.

### Withdraw a conflicting saved instrumental decision

On **Lyric content policy**, **Withdraw conflicting instrumental decision only** is a separate action. It is available only when an earlier `Approved` snapshot has a lyric-policy conflict, a saved `Instrumental` decision and actual saved lyric content under the existing all-value lyric check. Verification-only evidence with no saved lyric content needs no withdrawal; policy confirmation keeps that instrumental decision.

Inspect the escaped old evidence, its exact source path/version and consent time beside the saved lyric content. The current scanned source and saved approved source version remain separately labelled. Stop other file writers. Select the separate unchecked withdrawal consent, not the policy consent. A linked-track warning appears before consent: preview leaves cancellation eligibility unchanged, but successful withdrawal closes any remaining window through its new revision. The cancellation link applies its own checks and does not promise availability. A refused action or failed transaction leaves eligibility unchanged.

Withdrawal checks the exact full-record preview and revision, a nonempty current `SourceHash`, actual current source bytes and every owned output. Changed ownership or external markers invalidate the preview. No owned output is required. Changed or absent `ApprovedSourceHash` is allowed because this action approves no source. Pending journals, queued/active/replaced work and changed or missing files remain blocked. These checks run again before the transaction; they cannot exclude concurrent external writers.

One transaction writes `instrumental_withdrawals`, removes only `Instrumental` and `LyricRefresh`, advances `Revision` and adds a generic History event without evidence text. The record keeps the exact raw pre-action job and old instrumental object as byte-exact strings, including unknown fields, both saved source versions, preview identity, scope, consent/time and the link-cancellation consequence. The active job keeps all other unknown fields, the still-blocking `Approved` policy, `ApprovedSourceHash`, current different-identity review and `ChosenLyrics`, prior link/draft, skips, profile, state, message and ownership. Files and queue stay unchanged. The record survives restart and later ordinary saves; there is no evidence-deletion action or separate evidence-history page.

Withdrawal does not confirm policy, select lyrics, approve identity or approve a completed import. The stale lyric refresh is explicitly cleared and cannot become actionable. Reload the policy preview and give separate policy consent; an old preview is refused. Current-source identity, completed-import consent and approval remain separate. Publication still requires its normal fresh validation. No ownership adoption, tag deletion, weaker instrumental verification or general recovery is supplied. Pending, changed-source, exchanged and uncertain journals remain outside this withdrawal. Other instrumental inconsistencies without this saved lyric-policy conflict remain outside scope. Live/provider, real-media, browser, screen-reader, player and deployment acceptance remain open.

### Unrecognized optional-tag decisions

An **optional-tag decision** is the administrator's designation of one exact raw key as an identifier or uncertain. It applies only to this track and accepted identity. It changes no imported or saved tag values.

The **Unrecognized fields: outgoing snapshot** panel appears in Review and on **Identifiers**, including tracks with no recognized identifiers. It shows separate values under each raw key and the current-source values beside the outgoing values. With the same identity, the outgoing optional values come from the saved approval, even when a new or linked source has different values. A field present only in that new source is not offered for the saved snapshot.

- **No designation: keep present behavior** leaves an unrecognized field alone. It does not verify it. Existing approvals keep this behavior until an explicit decision.
- **Identifier: omit the entire optional tag** designates the key as an identifier and omits all its values from later copies.
- **Uncertain: omit the entire optional tag** records uncertainty and omits all its values. It cannot be verified while uncertain.
- **Identifier: verify exact values and embed** needs the existing written identifier evidence. It covers every displayed outgoing value, not fresh source values or a guessed provider meaning. An applicable saved verification can carry forward; a conflict needs written resolution.

Use these choices only when the entire field is optional. Required core fields, selected lyrics and audio fingerprints cannot use this action. Known rights fields, including licence and copyright keys, are shown without a decision control and refused if submitted. This model cannot separate an identifier from required rights information or synchronize a partial lyric edit with its sidecar. Do not designate mixed text when whole-tag omission is unsafe; resolve it outside this action. Key checks do not establish the meaning or legal requirements of arbitrary text.

```mermaid
flowchart TD
    A[Outgoing raw optional tag] --> B{Explicit decision}
    B -->|None| C[Keep present behavior; not verified]
    B -->|Identifier or uncertain| D[Omit the entire tag from later copies]
    B -->|Identifier with exact-value evidence| E[Verify and embed]
    A -->|Required field, lyrics, fingerprint or known rights field| F[Refuse this whole-tag action]
```

A same-identity rebuild or source link keeps applicable designations and verifications. Designations cover exact raw keys, not normalized aliases. Changed values cannot inherit verification. A different identity starts without either decision. Saving on **Identifiers** queues nothing and changes no file; Rebuild applies the decisions through normal validation. The forms require authentication, a request-forgery token and the displayed revision. Forged keys, repeated choices and verification without required evidence are refused.

Read-back and journal recovery enforce designations as well as recognized identifier families. A designated but unverified tag in a pending journal keeps it held before or after exchange. Verifying the exact staged values through the saved snapshot can permit recovery; omission never rewrites or deletes journal or output bytes. If the journal's values differ from the saved snapshot, verification of the saved values cannot release it. Keep the hold and use the paired backup procedure; do not edit bytes or hashes to force recovery.

**Limits:** no exhaustive semantic detection, automatic address classification, general tag editor, mixed-field splitting or rights determination is provided. Older copies can still contain identifiers, including files already exchanged before an interrupted job was held. This decision does not clean, roll back or delete them. No live-provider or player behavior is established by these decisions.

### Changed recording or edition

When the file at an approved source path changes, the track returns to Review with its saved approval. A linked track whose source changed before its own approval gets the same decision; its inherited approval never authorizes processing. The published copy, its files and their ownership do not change. Approval is never inferred from the changed file.

1. Under **Compare the saved approval with the new file**, compare the two: the six core fields, the MusicBrainz release, release-track and recording identifiers, artwork and lyrics. Differences are marked.
2. If the recording and edition are unchanged, select **Approve** on the review form. The saved metadata, artwork, lyrics and corrections carry forward as before. Each unchanged field keeps its saved source (iTunes, imported or your edit), even when the new tags hold the same value; a field that you change becomes your edit. The same applies to a linked source. A field from an older record without a saved source stays without one.
3. If the source is a different recording or edition, choose the saved manual corrections to carry. None is selected by default. Record your identity evidence and select **Review as a different identity**. Nothing is approved, processed or published on this step.
4. The review now starts from the new source. Its tags, identifiers, artwork and lyrics supply the proposal. Only the selected corrections replace new source values, and you can still edit them. The saved identifiers, artwork, lyrics, other saved metadata and unselected corrections are not used. Lookup and the MusicBrainz check are available, as for a first approval.
5. Approve it separately. The review keeps the evidence you entered for the identity change. **Return to the saved approval** discards this review instead, records that in History and returns you to the identity decision.

Normal validated publication then replaces the files at the recorded filename stem and retires an obsolete audio extension or lyric sidecar. Until then, the earlier copy stays. Collisions and external output changes hold the track as usual, and an interrupted run resumes after restart.

The decision and the approval are refused when the page is stale or the source changed after its scan. A decision applies only to the scanned source version: a further source change clears it and its carried corrections. A skip keeps the decision until the source changes or you change the decision; returning to review does not approve it. History records each step without notes or tag values. Plex history attached to the published path is not transferred or checked; a different recording at that path can inherit it in Plex.

### Link a new source to a published track

A source upgrade with a new filename, such as an MP3 replaced by a FLAC file, is scanned as a new track. Linking moves the published copy of the earlier track to it. Paths, filenames, tags, durations and fingerprints do not prove identity, so the service never links tracks itself.

1. Open the new track in Review. It must wait for its first approval. Open **Other ways to finish** and select **Find the published song**. The page lists the published songs and has a search. **Same saved bytes** means that the two saved source digests matched when last checked. Either file may have changed since then. The match does not establish recording or edition identity. Select **Compare** at a song. Nothing changes on this step.
2. The link page shows both source paths and versions, both durations, the new source's tags beside the published track's approved values, and each published file with the filename stem. Each file is marked Unchanged, or Changed or missing.
3. Record how you confirmed both sources are the same recording on the same edition. Select **Link and return to review**.

A link saves both tracks in one database transaction. It changes no file:

- The new track receives the approved metadata, manual corrections and artwork, the owned output files and the published filename stem. Its unapproved edits, lookups, checks, chosen lyric text, note and review messages are saved only for cancellation of this unchanged link. Your link evidence becomes its draft approval note.
- The earlier track becomes **Replaced**. It owns no files and does not run while the link remains. Its source file, approval record and history stay. Scans skip an unchanged file at its path. A different file found there later creates no job or copy; the replaced track's message reports it instead. To import such a file as a new track, move it to a new path outside this service and scan again.
- The new track stays in Review. Select **Approve** to confirm the unchanged recording and edition. Normal validated publication then replaces the listed files at the same stem and retires an obsolete audio extension or lyric sidecar. Until you approve, the existing copy stays as it is.

The link is refused, and nothing is saved, without a written evidence note, when either track changed after the page loaded, when the new source changed since its scan, when the new track has an approval of its own or is not in Review, and when the earlier track is not Published (for example queued, processing, held or already replaced). If a published file was edited or deleted outside the service, the earlier track is held instead; restore or retain the files first, see [Publication, holds and recovery](#publication-holds-and-recovery). Skips stay in place: a skipped new track must return to review before it can be linked.

Synthetic browser checks covered the list of published songs and its search. Submitting the link in the browser remains open.

#### Cancel a mistaken source link before approval

For links made with this version, **Cancel source link…** in the new track's Review opens a confirmation page. It names both tracks, the files and filename stem that return to the earlier owner, and any original release membership. Read the consequences, then select **Cancel source link and restore review**. Sign-in and the form's request token are required.

```mermaid
flowchart LR
    A[Future manual link] --> B[Saved prior review and pair revisions]
    B --> C{Pair, sources, files and release still valid?}
    C -->|No| D[Refuse; keep all state and files]
    C -->|Yes, with consent| E[Restore both tracks in one transaction]
```

The link saves only the new track's overwritten unapproved review fields and the pair's link-time revisions, in the same transaction as the ownership transfer. It does not copy media or add a general undo log. Cancellation restores the earlier track's ownership, filename stem and original membership, including its evidence and date. Its saved approval, manual corrections, identifiers and earlier source-link ancestry stay. The new track returns to its exact prior unapproved review, including lookup failures, chosen candidate, checks, draft values, note and chosen lyric text. The link's draft identity note is removed. Both tracks get history events and new revisions.

Cancellation checks both source files against their saved versions, both owned-file sets, the linked pair and both exact link-time revisions. Neither track can have a worker or publication journal. The restored release must still have consistent approved fields, positions, totals and verified identifiers. An unchanged scan or restart does not close the window. A later skip, return to review, identity decision, saved edit, membership removal, retention, source rescan, approval or publication closes it permanently, even if the page submits current revisions or the visible state later returns to Review. A changed or missing source or owned output blocks cancellation. A changed replaced source that a scan observed remains blocked even if its bytes are later restored.

No file is moved, rewritten, deleted or queued. Retained external files keep their bytes and external status. Files removed from ownership before the link are not recreated. Unrelated tracks and skips stay unchanged. A failed transaction restores neither track and writes neither history event. Cancellation does not cancel work on other tracks.

Limits: older links without the saved prior review explicitly refuse cancellation; the service does not reconstruct it from imported tags. This is not a general unlink, output rollback, recovery tool or way to discard later decisions. Byte checks cannot detect an external change that was reverted before any check. They observe current bytes but do not lock out external writers; later scans and publication checks still guard the files. There is no automatic association, no fingerprint or catalogue check of the link, no link between two unpublished tracks and no change of recording or edition. The new confirmation has Go form-test evidence, not browser or screen-reader acceptance.

### Output ownership and approved source links

Open **Check outputs** from a held track, or select a published output path in Songs. Each action needs its own confirmation. The page shows the observed paths and hashes.

| Action | Result | Checks |
| --- | --- | --- |
| Adopt the existing file | Records a matching collision as external output owned by this track. It does not queue work. A later retry keeps replaced external bytes in private staging. | The file bytes must match the locally generated validated output captured during this collision. The held revision, approval, source, path and other ownership records must still match. Older holds need **Check and retry** to generate fresh evidence. |
| Release ownership | Stops tracking all listed files and leaves the track held. The files stay in place. A later retry can encounter a collision. | The observed files and track revision must still match. The saved record keeps the prior state and observed hashes. |
| Unlink the earlier source | The current track keeps its approval, membership and output. The earlier track keeps its approval and becomes skipped until returned to Review. | The current source, track revisions and owned files must still match. The earlier source must match, or be absent with saved automatic rename evidence and a readable parent. See [source rename linking](SOURCE-UPGRADES.md). |

Active processing and pending publication journals block these actions. A failed check changes no file or ownership. External writers are not locked out. Later scans and publication checks detect changes while the files remain owned. Released files are no longer checked. These actions do not confirm identity or approve metadata. Release history is limited to 64 decisions and the safe saved-record size.

### Release membership

A release association records your decision that one or more tracks, in any folders or on any discs, belong to one exact release. One local member can represent a single-track edition or one imported track from a larger edition. Membership does not establish a complete tracklist, total count or completed import. A later track needs its own explicit association evidence and consent; it does not inherit membership or identity approval. The service never infers it from a folder, filename, fingerprint, release group or iTunes release. An association changes no approved metadata, state, skip, job message or file, and queues nothing. It adds one History event to each joining track, which names the release but not your evidence note, and it adds checks to later decisions.

1. Select **Albums** in the navigation. Each page shows up to 100 tracks. Releases appear in release-number order, followed by tracks in no release. Each group uses source-path order. A split release shows the visible member range and completeness for the entire release. Replaced tracks outside a release are omitted.
2. Choose one or more tracks to associate. Use **Next page** or **Previous page** to keep your choices across pages. To remove an earlier choice, clear its checkbox under **Chosen on other pages**. To add tracks to an existing release, include one member. Select **Compare chosen tracks**. **Back to releases** restores the choices.
3. The comparison lists each track as Member or Joining, with its state, album, album artists, disc and track position, and its verified MusicBrainz release and release-track identifiers. Approved values are shown; a track without approval shows its imported tags.
4. Confirm the exact edition, recording and position of each joining track. Record your evidence and select **Associate tracks as one exact release**.

The association is refused, and nothing is saved, without evidence or consent; when the submitted comparison differs from the current one in any track or version, for example because a track changed or a member joined or left after the page loaded; when the chosen tracks belong to two releases (a merge is ambiguous); when no chosen track is new to the release; and when a joining track is queued, processing, has a pending publication journal, is replaced, has a changed source without its own approval, or, without approval, changed since its scan. It is also refused when the approved members would conflict.

Approved members must agree on all of these:

- the same album and album artists;
- a distinct disc and track position for each member;
- the same disc total, and the same track total for each disc, where a member gives a total; no position above a known total;
- no contradiction between explicitly verified MusicBrainz release identifiers, and no verified release-track identifier on two members.

Unknown totals and unverified identifiers are not conflicts. The same recording at two positions stays two members. A track without approval is checked at its first approval. Later approvals and identifier decisions of members are checked against the other approved members, including a member in a different-identity review or skipped with an approval, because their published copies keep their approval. The folder check does not apply to members; see [Review and processing](#review-and-processing).

A new release takes a number that is never used again, even after all its members leave, so History never mixes two releases. The numbers are kept in the `releases` table of the SQLite database, saved in the same transaction as the association.

To end a membership, select **Remove from release** beside a member on the Albums page. The page shows the release and the consequences; then select **Remove from release**. Only the membership ends: the approval, metadata, identifier decisions, state, skip, job message and published files stay, and nothing is queued. History records the removal. Removal is refused when the page is stale, and while the track is queued, processing or has a pending publication journal. It is available for published, held, failed, skipped and unapproved members. The other members stay in the release. Associate the track again to return it.

- **Skip:** a skip does not remove a membership, and an association keeps a skip.
- **Link:** a link moves the membership of the published track to the new source in the same transaction. A track that joined a release cannot take over another track.
- **Changed source:** a changed source of an approved member keeps the membership through review. A **different identity** decision keeps it until approval. Approval of the different recording or edition then removes it, because the new recording is not assumed to be on the same edition; the message and History explain this. Associate the track again if it is on the release. A source change of a member without approval removes its membership at the next scan.

The completeness line counts the positions with an approved member. It names missing positions only when the disc total and the track total of every disc are known; otherwise completeness is unknown.

Limits: two releases cannot be merged; remove members and associate them again instead. Separate reviews can correct the album, album artists and date for an associated release. Provider refresh is limited to the separately reviewed actions described in [provider album refresh](ALBUM-REFRESH.md) and [date observation](DATE-OBSERVATION.md). Classical album-artist resolution remains open.

### Reuse accepted release values

Release-value reuse means selecting current accepted album or album-artist values from another member of the same explicitly associated release for a first approval. It asks no provider and changes no other member.

```mermaid
flowchart LR
  A[Explicit release membership] --> B[Compare current accepted values]
  B --> C[Choose fields and consent]
  C --> D[Save unapproved choice and review edits]
  D --> E[Separate final approval and authority checks]
  E --> F[Normal validated publication]
  E --> G[Refuse stale authority or conflicting edits]
```

1. Open Review for a member with no saved approval and no pending publication. All approved members must agree on exact album and album-artist values. Their current source versions must have approval, and their actual source bytes must match the scan. Missing or changed sources block the offer.
2. Compare each imported value and saved Review value with the accepted values. Order, case and separate values matter. The supplying members, revisions and saved field-source labels are shown. Missing provenance is labelled unknown. Existing release-correction records have no historical values; no old correction is claimed as the source of these exact current values.
3. Choose Album, Album artists or both. All choices and consent start unchecked. Confirm the separate consent and save. If a selected field has a different manual draft, change that field explicitly to the accepted value or back to the imported value in the normal metadata controls, then select again. Unselected fields are not changed.
4. The decision stays **UNAPPROVED**. Core edits and the identity note save with it. Optional-tag designations, verification choices, their evidence, other typed evidence and the output profile return as unsaved form inputs. A missing or invalid profile stays unselected, including after a refused action; Settings does not supply a replacement. The choices to keep MusicBrainz and AcoustID checks also return, only for the exact current review and unchanged source bytes. The release action does not accept those checks. Only final approval saves tag decisions and accepts the chosen checks. Leaving or reloading can lose those unsaved inputs. Malformed or stale inputs are shown separately when they cannot safely return to current controls. If consent is given with no release field selected, the error summary links to the selection group and its error.
5. Final approval uses only the saved selected values. It rechecks the complete membership, supplying revisions and current accepted values, plus target and supplier source bytes. It rejects stale authority and competing edits; it never substitutes new values. Discard with separate consent before selecting again or using another manual value. A different manual value must still pass the normal release consistency checks.

Selection and discard save one transaction with History. They change no imported tags, approved member, skip, identifiers, edition, recording, identity decision, output, queue or source. Field provenance at final approval is `release member`, unless an equal explicit manual draft supplies the value. The exact supplying values and provenance remain in first-approval evidence. That evidence is not a claim about later corrected tags. Source changes and removal of the target's membership clear its draft. Other membership or supplying changes invalidate it. Restart retains the decision. Same-identity upgrades and links retain approved evidence; cancellation restores the prior records; approval of another identity removes it. Tracks with any saved approval, including different-identity Review, cannot use this first-approval action.

All final identity, completed-import, profile, identifier and publication-safety checks still apply. Existing Review text controls must represent the selected values exactly; final approval refuses a changed value list. This is not shared-field discovery, a provider refresh, classical credit resolution, automatic processing or a general editor. Synthetic offline tests cover consent, independent choices, manual conflicts, stale authority and source bytes, persistence, rollback, identity/link behavior, protected forms, retained optional decisions, publication and source integrity. Live media, browser, assistive-technology, player and deployment acceptance remain open.

## Identity note

The identity note on the approval form is optional: one person approves many tracks, and the approval itself is the identity decision. History records the approval and its time. An approval without a note permits the same later work as an approval with a note: correction of title, artists or genre, correction of a wrong recording or edition, and each metadata refresh. These actions ask for their own evidence.

A note stays necessary in these cases:

- The source is a different recording or edition than the approved one.
- A new source is linked to a published track.
- The track reuses the edition evidence of another track.
- A batch review approves the track.

## Published title and artist correction

Open a published output path in **Songs** to see its linked source and available correction or refresh actions. Choose **Correct title and artists** to edit a track credit. Music Flow rebuilds from the original using the saved approval and output profile. This ordinary protected form needs approval of the current source and owned published output. It does not ask a provider or infer metadata.

1. Compare the exact saved values with your proposed values. Select Title, Artists, or both independently. Enter one title and one nonempty artist per line, in credit order. Do not put whitespace before or after the title, before the first artist or after the last artist: ordinary Review would remove it on later approval. Internal whitespace and artist order stay exact. Unselected edits are not saved. No text conversion or translation occurs.
2. Write original-credit evidence for every selected field: 1–2000 bytes after surrounding whitespace removal. For an instrumental title, establish the imported-edition title.
3. Confirm that the recording and exact edition remain unchanged. Give separate consent to save the selected corrections and queue replacement with the saved output profile.

The action refuses empty, invalid or unchanged selected values, unsupported fields, repeated form fields, stale revision, absent evidence or consent, unapproved current sources, busy work, pending publication, changed or missing source bytes, and changed or missing owned output. A refused action changes no job, evidence, preview, History or file. Submitted values stay escaped and visible; stale or repeated fields stay in a read-only submitted-fields panel. Consent is never selected automatically.

```mermaid
flowchart LR
    A[Saved approval and independent field choices] --> B[Evidence and separate consent]
    B --> C[Revision, source and output checks]
    C --> D[Atomic approval, field evidence, queue and History]
    D --> E[Normal staging and validation]
    E --> F[Replace owned output with the saved stem]
```

Only selected `TITLE` and `ARTIST` values change in a copy of approved metadata. Their field sources become manual. Identity approval text, other tags, verified identifiers, roles, work, lyrics, instrumental evidence, release membership, album values, positions, profile, output ownership and filename stem stay unchanged. Metadata, lyric and unapproved relationship previews are retired. The new job starts a fresh retry budget. Existing output keeps its old values until normal replacement validation succeeds; a failed replacement leaves it intact.

Each field keeps its latest direct-correction evidence separately: exact earlier and corrected ordered values, original evidence source path and hash, note and consent time. Correcting Artists later does not replace Title evidence. Restart, rebuild and confirmed same-identity upgrades or links keep the original evidence version. Link cancellation removes inherited evidence from the new review and restores the earlier track unchanged. Approval of a different identity removes all earlier direct-correction evidence, even if the administrator explicitly carries a manual value forward. An ordinary same-identity approval that changes a corrected field removes that field's now-inapplicable direct-correction record.

Historical provider title and artist decisions remain separate. Manual title provenance blocks both named MusicBrainz title refresh and title-priority refresh; iTunes refresh cannot offer a manual field. A complete, separately reviewed MusicBrainz identity in historical title resolution can still authorize relationship preview, not title replacement. Generic History records the correction action and selected field names, not private evidence text.

Limits: only published current-source approvals can use this form. It is not a general tag editor, identity change, release correction, provider refresh, filename change or field-priority editor. Earlier same-field correction notes are not a separate audit archive; the latest evidence per field is retained. Browser, assistive-technology, real-media, player and live-storage acceptance remain open. Stop other source and output writers during correction and publication.

## Release-wide correction

A release-wide correction changes the album and album artists of every approved member of one explicitly associated release, by your decision with written original-credit evidence. It asks no provider and changes no position, total, identifier, date, artwork, lyrics, identity decision or other value. Base it on documented original credits of this exact edition, not on a related release or a storefront.

1. On the Albums page, select **Correct album and album artists** beside a release. Enter the proposed album and album artists (one credit per line) and select **Preview correction**. The preview is saved with the revision of every current member. It changes no track, approval or file.
2. The preview lists every member: its state, whether it is approved, the current album and album artists with their source (iTunes, imported, manual or unknown, or the imported tags of a track without approval), which fields change, any manual correction that the change replaces, and the effect on that track or why it blocks the correction.
3. Record the original-credit evidence and select **Approve correction and queue**.

Approval applies exactly the previewed values. It is refused, and nothing changes, when the form names another preview or other values than the preview, when a newer preview replaced it, when the preview was already approved, and when any member joined, left or changed after the preview. Each preview has a number that is never used again; approval removes it. It is also refused when an approved member is queued or processing, is held, has a pending publication journal, awaits review of its source (including a different-identity review), or has a source that changed or is missing since its scan, and when an owned output was edited or deleted outside the service. A published member with changed or missing output is held, as at a rebuild; the files are not overwritten, and a skipped or failed member keeps its state.

In one database transaction, every approved member receives the changed values, which become manual corrections; the evidence is saved with each of them, and each gets a History event that names the release and the changed fields, never the values or the evidence. Every other value, field source, identifier decision, owned file and skip stays. Published members are queued; the single worker then replaces their copies one by one through normal validated publication, and each previous copy stays until its own replacement is validated. A restart resumes the queued work. A skipped member stays skipped, and a failed member stays failed: their saved approval changes, but any existing copy keeps the old values until you return the track to review and approve it, or select Check and retry. A member without approval does not change and is not approved; its first approval must agree with the corrected release.

A same-identity link moves the corrected values and their evidence to the new source, and a same-identity approval of a changed source keeps them. Approval of a different recording or edition removes the evidence and the membership.

Limits: only the album and album artists; no correction of a release whose members are not associated; no undo other than another correction; no provider refresh or edition check. The correction pages were checked in headless Chrome only for horizontal overflow at 390 and 1280 pixels.

### Metadata lookup

Lookup is available for a track in Review before its first approval or after an explicit different-identity decision. The manual lookup runs when you select the iTunes search button or **Retry lookup**. The optional automatic matcher can also search iTunes after discovery. The service then sends HTTPS requests to the fixed public endpoints `https://itunes.apple.com/search` and `https://itunes.apple.com/lookup`. No credential is used, and lookup fetches no other address.

1. The request saves the fields, the identity note and the search controls as currently entered. A value that differs from the proposal is kept as your edit and is used for the search. An edit stays yours while you submit it unchanged, even if a chosen candidate proposes the same value; change it to the proposed value to remove it. The storefront and search field show your latest attempt, even after it failed; the status line of the kept candidates names the search that returned them. The search term is the title with the artist, or the title with the album, in the selected storefront. The storefront is suggested from the script of the title and artist; it is a search hint only. Mainland China, Hong Kong, Taiwan, Japan, the United States and the United Kingdom are offered. Earlier mainland China music searches returned no results; availability is not established. The separate Simplified Chinese choice keeps its mainland China, Hong Kong, then Taiwan order. The explicit Traditional Chinese search hint uses Taiwan, Hong Kong, then mainland China. The explicit Japanese search hint uses Japan, the United States, then the United Kingdom. All guided hints continue only after a valid empty response and stop on candidates or failure. The displayed outcomes name each attempt, including later stores not attempted. These choices do not alter search text or establish language or identity.
2. Up to 25 songs are listed. Matching title, artist, album and a source duration within 10 seconds rank a candidate higher; nothing is removed or chosen automatically. A duration difference above 10 seconds is shown as a warning. Search rank, storefront and title never establish recording or edition identity.
3. **Use this** is offered for every candidate except the chosen one, matched by storefront, release and track. A repeated track identifier is refused as ambiguous. It looks up the candidate's release in the same storefront and confirms that it lists the track. The album and album artist come from the release, not from the track; disc and track totals come from the track, so the track total counts its own disc. These values stay storefront evidence, with incomplete-listing warnings. A separate digital-edition decision and separate field reviews can make the wrapper album title or its artist eligible for first approval. Disc/track positions and totals stay imported or explicitly corrected. Title and track artist need their separate original-credit reviews. Selection requires that the release list this track exactly once in its storefront and collection. Your edits stay in place, beside the iTunes evidence. When the candidate has other values than the fields, **Copy the iTunes values into the fields** writes them there. They count as your own edits: they confirm no identity, approve nothing, replace what these fields hold, and leave locked fields and a Classical mapping unchanged.
4. Approval keeps the chosen candidate as supporting evidence. Your approval is the identity decision: a candidate or lookup alone is not identity verification. The [identity note](#identity-note) is optional. The approved job records each core field's source, with the iTunes track, release and storefront kept separately from any reviewed MusicBrainz title.

```mermaid
flowchart LR
  I[Imported edition fields] --> C[Explicit corrections if needed]
  C --> A[Identity and required-field checks]
  A --> S[Saved approval and provenance]
  P[iTunes storefront candidate] --> E[Comparison evidence only]
  E --> R[Separate edition and field reviews]
  R --> A
```

Missing album, album artists or disc/track positions block approval until independently reviewed or explicitly corrected. Equal candidate and imported text remains imported without the separate field decision; an explicit correction stays manual even when it equals candidate text. Choosing another candidate, an incomplete list or a failed lookup cannot replace those values. Imported and reviewed position conflicts still block title and artist review. Release consistency checks use the outgoing values.

This boundary does not migrate saved approvals or their field sources. Rebuilds, confirmed same-identity upgrades and links retain them. A different identity starts edition fields from the new source, except for explicitly carried manual corrections and separately reviewed eligible fields. Link cancellation restores the prior review. The per-track iTunes refresh still compares edition fields but never offers them for replacement. A separately reviewed [release album refresh](ALBUM-REFRESH.md#itunes-album-title) can update an eligible album title.

To review the iTunes album artist, first save the separate digital-edition decision. Open **Review separate iTunes album artist** from Review. The wrapper artist is one opaque value; the service does not split it. Enter independent original-credit, non-mixed-release and non-classical applicability evidence. Confirm each statement separately, then select **Save unapproved album artist**. Manual edits stay first. If source order changes, select **Resolve album artists with this order** before approval. This decision does not approve identity, completed import or processing. See [recording inspection](RECORDING-INSPECTION.md).

Search and release results, including empty results, stay cached for one hour in the `itunes_cache` table of the SQLite database, so they survive a restart. Each entry holds the request path and query, including the search text, with the returned fields. When a result is saved, expired entries are removed and at most the 256 newest are kept. Failures are not cached. **Retry lookup** asks iTunes again and replaces the cached search. A release that is refused when chosen is removed from the cache, so a later choice asks iTunes again. All requests share one limit of 20 per rolling minute, following Apple's documented guidance. The client retries a failed or unreachable service once. For a rate-limit response (HTTP 429), it pauses later requests for the duration in `Retry-After`. A refusal with HTTP 403 and a positive `Retry-After` also pauses later requests. Both pauses apply to searches and release lookups. For HTTP 429, the default pause is one minute when the header gives no positive wait. Restarting the service clears the pause. The client returns refusals without retrying. Timeouts, refusals, unavailable service and unreadable data are shown on the review page and in the job history; earlier candidates, a chosen candidate and your edits are kept. A result that arrives after the review or its source changed is discarded. A new source version starts with no active lookup, choice, edit, note or search controls of the earlier version. Before the first approval, the primary draft and ordinary candidate choices can return with the earlier bytes. Approval clears the review and keeps the chosen iTunes candidate as evidence. The reservation for each request is never earlier than the time it is made, so an idle period does not allow a burst. History messages name the storefront and the iTunes identifiers, never the search text or tag values.

iTunes returns no recording codes, barcodes or MusicBrainz identifiers, and none are created. A storefront's digital layout does not prove a physical edition. Previews and artwork from iTunes are not fetched. Provider text is shown and written as returned: no script conversion, romanization or title changes. Lookup does not change approved metadata, and rebuilds reuse saved approvals. Apple's terms for promotional content do not explicitly cover reusing text metadata; this milestone writes it only into private local copies, and the distribution and licence review remains open.

### Explicit English search hint

Select **English search hint** to search the United States (US), then the United Kingdom (GB). The service continues after a valid empty response and stops on candidates or failure. The hint does not change the search text or establish language, recording or edition identity.

For numeric collection discovery, select the English order and confirm both request consents. If an Apple link names another supported storefront, that storefront comes last. Collection evidence remains unapproved and does not authorize processing.

Synthetic offline flow and web tests passed in `/tmp/music-flow-english-integrated.log`; scoped `go vet ./internal/flow ./internal/web` passed in `/tmp/music-flow-english-vet.log`. A browser check used fake responses and a local handler bridge; its results are in `/tmp/music-flow-english-browser.XrHpTfMm/actions.log`. It checked both consent gates and confirmed no selection or approval. It did not test the production daemon, live storefront coverage or production use.

### Explicit Japanese search hint

VERIFIED: Review offers **Japanese search hint** as a separate, explicitly selected storefront option.

| Position | Existing storefront | Code |
| --- | --- | --- |
| 1 | Japan | JP |
| 2 | United States | US |
| 3 | United Kingdom | GB |

Main chose Japan first and two existing wider storefronts as transparent fallbacks.
The order is an implementation choice, not a user preference or a claim about music language or catalogue coverage.
Any supported individual storefront remains available; defaults, Chinese hints and source priority stay unchanged.
Only a valid empty response permits fallback; candidates, refusal or malformed data stop the plan.
Review shows each attempted country and labels later countries not attempted.
No candidate is selected automatically.

Input keeps existing whitespace handling only; the hint does not translate, romanize, generate variants or classify language.
It establishes no recording or edition identity and changes no field decision or processing permission.
Existing rate, cache, pacing, retry, deadline, cancellation and source-integrity checks remain shared.
Saved query controls survive restart, separately from retained candidate and numeric provenance.
Numeric-to-text integrity, strict native revalidation and projected-job capacity checks remain unchanged, including cached-result admission.
Ordinary and initial-library approvals still require independent evidence and processing consent.
NOT CHECKED: Full-suite, race, browser, live-provider coverage, real-media, player or production acceptance for this slice.
Variant generation, trusted Apple-link intake and full language-guided search acceptance remain open.
See [focused offline commands and results](MILESTONES.md#japanese-storefront-search-hint).

### Explicit Traditional Chinese search hint

VERIFIED: Select **Traditional Chinese search hint** in the ordinary Review storefront control.
The hint uses only the existing native iTunes search endpoint and concrete storefronts.

| Position | Storefront | Code |
| --- | --- | --- |
| 1 | Taiwan | TW |
| 2 | Hong Kong | HK |
| 3 | Mainland China | CN |

The implementation puts Taiwan and Hong Kong first as relevant Traditional-script storefronts.
This is a search preference, not a provider-language or coverage claim.
No default, individual storefront, Simplified Chinese order or source-priority setting changes.
Entered text keeps existing whitespace handling only; no translation or script variants are generated.
The hint establishes no text, recording or edition language or identity, field eligibility or consent.
Both individual approval and reviewed initial-library processing retain their separate evidence and consent gates.

The shared request limit, persistent per-country cache, retry policy and 25-second operation deadline remain unchanged.
Retry bypasses each attempted storefront cache; refusal and malformed data stop fallback rather than count as empty.
Latest attempts remain separate from retained candidate storefront, collection and track identity after failure.
Saved search controls survive restart; cancellation and stale source/review checks discard late results.
The existing source-integrity callback still checks each dispatch and retry after provider pacing.

NOT CHECKED: This slice has no browser, assistive-technology, real-provider, real-media, player or production acceptance.
Variant generation, trusted Apple-link intake, full Chinese conversion and live storefront coverage remain open.
Focused offline validation commands and results are recorded in [MILESTONES.md](MILESTONES.md#traditional-chinese-storefront-search-hint).

### MusicBrainz identifier check

The check compares the MusicBrainz identifiers in the imported tags with MusicBrainz. It is review evidence only: it never proposes or changes a field, an edit, an iTunes candidate or an approval, and it never selects anything automatically.

1. It is available for a track in Review that has no saved approval. The imported tags must hold exactly one valid identifier each for the release (`MUSICBRAINZ_ALBUMID`), the release track (`MUSICBRAINZ_RELEASETRACKID`) and the recording (`MUSICBRAINZ_TRACKID`). These are the keys that Picard and Lidarr write. A check with synthetic files confirmed that TagLib reads them from FLAC comments, from MP4 `MusicBrainz Album Id`, `MusicBrainz Release Track Id` and `MusicBrainz Track Id` atoms, and from MP3 text frames with the same names plus a unique-file-identifier frame for the recording. Identifiers in your edits are not used. If an identifier is missing, repeated or invalid, the panel says that MusicBrainz was not asked and why, and no request is sent. Release-group identifiers are not used.
2. **Check MusicBrainz** or **Check again** sends one HTTPS request to `https://musicbrainz.org/ws/2/release/<release>?fmt=json&inc=recordings+artist-credits` with the User-Agent `music-flow/0.1 (https://henry.wang)`. No credential is used, redirects are not followed, the response is limited to 4 mebibytes, and each request times out after 10 seconds. The request saves the fields and note as entered, like a lookup.
3. The panel shows the release, release-track and recording titles with their credited names, then one result per check: Agrees, Conflicts or Unknown. It compares the imported release identifier with the returned release (a merged identifier returns another release), whether the release lists the imported release track, the imported recording with the track's recording, the proposed disc and track positions and totals with the medium position and count and the track position and count, and the source duration with the track length, within 3 seconds. A missing value, including a track without a length, is Unknown. Positions are compared with the values proposed now; approval compares them with the approved values.
4. This check shows MusicBrainz names but copies none. MusicBrainz can credit a classical track to its composer; that credit must not become the track artist. The separate title action below changes no artist or typed credit.
5. Approval offers an optional box: **Save the MusicBrainz check with this approval as evidence**. Without it, approval discards the check. The check never replaces your identity decision, also when an iTunes candidate is chosen. The approval message and history name the three identifiers and the number of conflicts. Field provenance does not change.

All checks share one schedule with at least one second between requests, the documented limit for one address. MusicBrainz refuses requests that arrive too fast with HTTP 503. A 503 or 429 answer is retried once after the pause in its `Retry-After` header, at least 1 second and otherwise as long as it asks. The header can give seconds or an HTTP date, which is measured from the response `Date` header when present; a value too large to represent is held as the longest possible pause, and an invalid value asks for 1 second. The pause also delays checks that are already waiting and later checks, which still start at least one second apart. It is kept in memory, so a restart clears it. An unreachable or failing service is retried once. A missing release (HTTP 404), another refusal and unreadable data are not retried. The client refuses releases with invalid track identifiers, unreadable text or negative lengths. It also refuses a response for a different release identifier and skips any cached result for a different release. If the next free slot is after the 25-second deadline of a check, it fails at once and says how long to wait. Successful release answers stay cached for one hour in the `musicbrainz_cache` table, keyed by the request path with the release identifier; at most the 256 newest are kept, failures are not cached, and **Check again** asks MusicBrainz again. Failures are shown on the review page and in the history; the earlier check, iTunes candidates and your edits are kept. Until a check succeeds, the failure says that no evidence was received, and the button stays **Check MusicBrainz**. A result that arrives after the review or its source changed is discarded. A new source version clears the check.

Limits: this identifier check supplies evidence only and does not enrich fields. Separate actions can review a release-track title below and preview supported [work and relationship values](#musicbrainz-relationship-refresh). The separate recording discovery below supplies no edition or original-credit authority. This identifier check adds no release-group lookup, classical classification, general typed-credit mapping or artwork. A release track that the returned release does not list is shown as a conflict. MusicBrainz core data uses the CC0 public-domain dedication. One manual request from the development network to this release lookup succeeded; it establishes access only. Access from the deployment network, matching accuracy and catalogue coverage remain unverified entry gates. The User-Agent contact is fixed in the code.

### MusicBrainz recording discovery

In first-approval or explicitly different-identity Review, select **Search MusicBrainz recordings** inside the ordinary review form.
The request uses the literal Title and Artists entered in Metadata, with 1 to 300 normalized bytes per field.
It saves core edits and the identity note unapproved before requesting fresh results.
Other form choices remain unsaved in the response.

| Result | Meaning |
| --- | --- |
| Results | At most 25 recordings, with validated identifiers, titles, supplied artist credits and optional duration or disambiguation. |
| Empty | This attempt returned no recordings. An earlier nonempty list stays separately labelled. |
| Failed | The attempt failed. Earlier results stay visible with their original query and time. |
| Incomplete | No result was accepted. The request can have stopped or become stale; request a new search. |

Search never selects or approves a recording.
A separate selection button copies one exact retained result for unapproved observation only.
A fixed MusicBrainz recording link opens the catalogue; the service fetches no provider-supplied address.
Search order, names and nested release data establish no recording identity, edition, original credit or outgoing identifier verification.
No tags, approval, files or queue change.
Normal identity, original-credit, completed-import and processing decisions remain separate.

Search shares existing metadata admission, dispatch, pacing, transport bounds, timeout and transient retry.
Source and revision checks run before requests and retries, after waits and before acceptance.
Changed sources and identity decisions clear active evidence; permitted exact link cancellation restores prior evidence.
Search cannot run for an approved same-identity review or pending publication.
See [contract, bounds, lifecycle and focused evidence](RECORDING-SEARCH.md).
Live-provider, browser, assistive-technology and production acceptance remain open.

### Recording selection and release inspection

In Review, use **Select recording for observation** beside one saved recording result.
Selection sends no provider request and saves no identity or original-credit decision.
Failed and empty searches keep their earlier list selectable, with its existing older-result label.
A newly received nonempty list clears this separate selection and its inspection.

Enter one bare MusicBrainz release identifier, then select **Inspect release for selected recording**.
This separate fresh request uses the existing supported-layout reader, shared admission, pacing and request safeguards.
The complete saved supported layout shows every release-track position, exact title and separate release-track and recording identifiers.
Every reference to the selected recording is highlighted; repeated recordings stay separate.
No release track is selected.
Zero references is a valid observation, not proof of identity or an edition decision.

| Boundary | Effect |
| --- | --- |
| Authority | No source/recording identity, exact edition, title/artist decision, identifier verification, membership, completed import or processing permission. |
| Retention | Latest incomplete/failed attempt stays separate from the last successful observation and its own release, attempt and time. |
| Bounds | At most 131,072 encoded observation bytes and 524,288 projected job bytes on this path. Larger layouts are refused, not truncated. |
| Lifecycle | Existing search reset and exact link-cancellation rules cover the nested selection and observation. |
| Initial reviews | Normal revision invalidation and unchanged initial-library admission and preview limits remain. Snapshots retain observation evidence without promoting it. |

Observed media do not independently prove a complete edition inventory.
Source bytes, revision, selection and attempt are checked before requests or retries and before acceptance.
Other Review inputs remain unapproved and unsaved where their separate actions have not run.
See [precise rules, failure behavior and focused evidence](RECORDING-INSPECTION.md).
Independently evidenced identity consent and approval integration remain a separate later slice.
Main owns combined validation, browser checks and independent review for this extension.

### First-approval MusicBrainz title

The identifier check above remains evidence-only. **Review release-track title** is a separate action for a first approval, including a changed source explicitly reviewed as a different identity. It sends no request.

```mermaid
flowchart LR
  A[Existing release lookup] --> B{Identifiers, structure, positions and duration agree?}
  B -->|No or unknown| C[No title offered]
  B -->|Yes| D[Exact release-track title and explicit evidence review]
  D --> E[Unapproved title decision; manual title stays first]
  E --> F[Separate approval and validated publication]
  F --> G[Saved title and provenance reused by rebuild]
```

- The imported release, release-track and recording identifiers must each be one valid value and agree with the lookup. The complete release layout must have unique disc positions, unique track positions on each disc, unique release-track identifiers and matching totals. The same recording may occur at different positions. Incomplete layouts are not eligible.
- Imported and reviewed disc/track positions, including any known totals, must agree. Source and release-track durations must be known and differ by no more than 3 seconds. A failed check, missing title or any conflict prevents the offer. A title with surrounding whitespace is refused because review forms would change its exact text; it is never silently trimmed into a manual correction. The title comes only from the exact release track, never its recording, a work or a release group.
- Enter written evidence for the recording, exact edition, disc/track position and original title. Then select **Use reviewed release-track title**. A lookup or iTunes candidate alone does not verify identity. This decision verifies no outgoing identifier tag; those controls remain separate.
- The action saves the form's unapproved edits and selects only the title. Manual titles stay first, including an earlier correction equal to the provider text. Artist, album, position, typed credits, identifiers and classical mapping do not come from this action. Review the proposal and approve separately. A stale review or changed source is refused. Approval checks the saved title evidence and the current check again; changed positions or conflicting later checks require review.
- The approved title has its own saved source, exact lookup evidence and written decision, separate from iTunes. Approval can discard the optional identifier-check panel without discarding title provenance. Same-identity rebuilds and links keep the approved title and decision. Cancelling an unchanged link restores the earlier unapproved title decision. Changed unapproved sources and different-identity decisions clear draft title choices. The old approval stays intact during changed-source review; a different-identity approval replaces its title provenance.

MusicBrainz retains this exact-edition title gate. A separate iTunes original-title decision can now compete with it at first approval, as described below. An unverified higher-priority iTunes title remains ineligible. Existing approved titles and their sources are not rewritten. Separate reviewed choices also use source order for artists, genres, album fields and dates; full automatic priority remains open. A separately approved [MusicBrainz title refresh](#musicbrainz-title-refresh) is available for published tracks with saved title provenance. Approval and rebuild never ask a provider. Deployment-network access, matching, coverage, browser/screen-reader checks for this action, and player acceptance remain open. Tests use local synthetic responses and media only.

### AcoustID fingerprint check

The check sends an audio fingerprint of the source to AcoustID, a fingerprint identification service, and shows the MusicBrainz recording identifiers that it returns. It is review evidence only: similar audio does not establish the recording, edition, release track or position. It never proposes or changes a field, an edit, an iTunes candidate, another check or an approval, and it never selects anything automatically.

1. It is available for a track in Review that has no saved approval, or that is reviewed as a different identity, and only when an application key is set up. Without a key, the panel and Settings say that it is not set up, and a request is refused before anything is computed or sent.
2. Before the button, the panel warns that AcoustID receives the fingerprint, the duration, this server's IP address, the application key and the client name, and that the free service is for non-commercial use. **Send fingerprint to AcoustID** or **Send again** first saves the fields and note as entered, like a lookup.
3. The service copies the reviewed source version into a private staging directory and compares its SHA-256 hash with the reviewed version; a changed source is refused before any request. FFmpeg's Chromaprint muxer then computes the fingerprint of the first 120 seconds, the `fpcalc` default, from that copy. The muxer takes at most two channels, so FFmpeg first mixes the audio to mono, which Chromaprint uses, with its default matrix. Its input is limited to the `file` protocol and the `mov`, `mp3` and `flac` demuxers, so a crafted file cannot make FFmpeg open a playlist, another file or the network. The fingerprint is written to a private file, never to process arguments or logs, and the copy is removed afterwards. Audio too short to give fingerprint items, such as one second, is refused and nothing is sent. The wait for a place, the snapshot, the fingerprint and the request share a one-minute limit. The check is a metadata job, see [Metadata job limit](#metadata-job-limit).
4. One HTTPS POST form goes to `https://api.acoustid.org/v2/lookup` with `client` (the key), `duration` (whole seconds of the whole file), `fingerprint`, `meta=recordingids` and `format=json`, and the same User-Agent as MusicBrainz. The key and fingerprint are in the request body, never in an address. Redirects are not followed, the response is limited to 1 mebibyte, and each request times out after 10 seconds.
5. The panel shows each returned AcoustID track identifier with its score and linked recording identifiers, and marks the recording identifier from the imported tags when it is among them. A summary says when there is no match (not evidence against the imported identity, because coverage is incomplete), when matches have no linked recording, and when several different recordings make the result ambiguous.
6. Approval offers an optional box: **Save the AcoustID check with this approval as evidence**. Without it, approval discards the check. It saves identifiers and scores, not the fingerprint. The check never replaces your identity decision, also when an iTunes candidate is chosen. The approval message and history give only the number of matches and recordings.

All checks share one schedule at least 334 milliseconds apart, so no more than three requests are sent in any second, the documented limit. A 503 or 429 answer is retried once after its `Retry-After` pause, handled as for MusicBrainz; an unreachable or failing service is retried once. A refusal is not retried: it shows the HTTP status and AcoustID's numeric error code, never the provider's message text. Unreadable data, a response over the limit, a redirect, a result without its list, and any invalid track or recording identifier or a missing score or one outside 0 to 1 are refused as a whole. Results are never cached. Failures are shown on the review page and in the history; the earlier check, other evidence and your edits are kept. A result that arrives after the review or its source changed is discarded. A new source version clears the check.

After provider pacing, the check verifies the saved review and current source before each request or retry. It checks them again before saving the response. Synthetic tests changed the source during a successful response and before a retry; both refused stale evidence (`/tmp/music-flow-acoustid-source-green.log`). These checks observe current bytes and do not prevent a later external write.

Limits: `fpcalc` is packaged in the image but not used: its help lists no input protocol or format limit, so its input isolation could not be established. In a synthetic probe in the image, FFmpeg and `fpcalc` gave identical fingerprints for audio up to 120 seconds; for 150 seconds of noise, 1 of 948 raw values differed by one bit at the cut. For 30 seconds of noise with 1, 2, 3, 4, 6 and 8 channels, the mono mix gave identical raw values for 2, 3, 4 and 8 channels; for 1 and 6 channels, one bit of 221 values differed. There is no fingerprint submission, release or release-group data, search by AcoustID track identifier, field value or automatic choice. Registration of the application, acceptance of the non-commercial terms, access from any network, the response format of the live service, and matching accuracy and coverage are unverified; no request to AcoustID has been made. The AcoustID database is licensed CC BY-SA 3.0 and its MusicBrainz mapping CC0.

### Lyric files beside the source

A lyric file in the input folder can replace the lyrics imported with the source. Nothing is imported automatically: you inspect the files, check the text against the recording and choose one. A matching filename is not evidence that the text belongs to the recording.

1. It is available for a track in Review that has no saved approval, or that is reviewed as a different identity. In the **Lyrics** panel, select **Inspect lyric files beside the source**. This first saves the edited fields and note of the review, unapproved, as a lookup does; a stale or invalid review is shown again with your entries and nothing is saved.
2. The page reads the source directory inside the read-only input root. The filename stem must match exactly, including case; only the `.lrc` (timed lyrics) and `.txt` (plain lyrics) extensions ignore case. Thus `Song.LrC` is offered for `Song.flac`, but `song.lrc` and `Song.extra.lrc` are not. The page keeps the exact stored path and the lowercase logical type. It reads stored names, not guessed aliases, so a case-insensitive filesystem does not create duplicate candidates. Two stored names of one type block both choices, even with equal contents or the same file identity. Plain text cannot bypass a timed-file conflict. The page shows bounded conflict details. It also shows why a file cannot be chosen: a symbolic link or other non-regular file, a file over 65,536 bytes, text that is not UTF-8 (the Unicode text encoding), control characters other than line breaks (such as tabs), no lyric text, a timed file with an untimed lyric line, or a plain file in which every lyric line has a time stamp. Such files are reported, never relabelled.
3. Check the text of a file against the recording, then select **Choose** with its name. The page asks for this check, but it has no box for it and History records no confirmation. If the source has imported lyrics, or you choose the `.txt` file while a valid `.lrc` file exists, a line above the button names the lyrics that the file replaces. Timed lyrics are preferred; plain text replaces them only when you choose it. History lines of earlier versions say "after you confirmed that it matches the recording". They stay as they are, but the page did not ask for that confirmation in each of these versions.
4. The choice is refused if the review, the source or either observed lyric-file state changed after the page loaded. Each of the two states includes its lowercase logical type, exact stored path, content integrity hash and problem. A case-only rename, new conflict or missing-to-unreadable change requires reinspection. This context is stored directly, not hashed; the existing SHA-256 hash, a 256-bit content integrity hash, still describes only the file bytes. Old hash-only forms and refresh previews require reinspection. The choice saves the exact file text, its content hash, its path and the lyrics it replaces in the review. Nothing is approved, and no input file changes. **Discard the chosen file** returns to the imported lyrics.
5. Approval saves the chosen text as the approved lyrics, even if the file changed or disappeared after the choice. A leading byte-order mark and final line breaks are removed, and CRLF line breaks become LF. A `.lrc` choice publishes a `.lrc` sidecar with that text and embeds the text without time stamps and information tags; a `.txt` choice publishes a `.txt` sidecar and embeds the same text. The approval message and history name the file and its hash, not the text.

Directory and file opens use the same confined, no-symbolic-link Linux read path. Directory reads use batches of 128 entries, with limits of 10,000 total entries and 16 matching names. Any directory error or limit refusal blocks both choices; a partial listing is never complete. Problem details have at most 1,024 bytes plus a truncation marker. These limits do not establish exclusive access: stop other file writers during inspection and submission.

```mermaid
flowchart LR
  A[Read stored names safely] --> B{Complete and no conflict?}
  B -->|No| R[Refuse both choices]
  B -->|Yes| C[Read exact paths and validate text]
  C --> D[Bind both observed states]
  D --> E[Explicit choice or refresh preview]
  E --> F[Recheck both states at refresh approval]
```

Approved snapshots are not migrated. Output sidecars still use lowercase `.lrc` or `.txt`. Rebuilds and same-identity approvals reuse the approved lyrics and never read the input files again. To use a changed lyric file for a published track, see [Lyric refresh of a published track](#lyric-refresh-of-a-published-track). Do not mark the recording as different only to change its lyrics. A metadata refresh does not read lyric files. Normal validated publication replaces the sidecar and retires an obsolete `.lrc` or `.txt` sidecar, with the usual collision, ownership, external-change and interruption protections. A new source version clears an unapproved choice. Permission to use lyric text is not checked: you are responsible for the right to use the text you choose.

### Lyrics that an earlier version read as plain

An `.lrc` text can start with header lines such as `[tool:...]` or `[歌名:...]`. An earlier version did not know each of them and then read the whole text as plain lyrics, with the time codes in it. The next scan reads the saved text of such a track again, one time, when the track is in Review, was never approved, has no saved complete review, has no lock on its lyrics and is not held at the size limit. Its approval then publishes a `.lrc` file. This one save clears open previews of the track; typed values and notes stay.

An approved or published track keeps its approval and its copy. Songs names such a published track: its row says **Timed lyrics are possible** and links to **Refresh lyrics**, and the filter **Timed lyrics possible** lists all of them. The page of the link shows the approved text with its time codes and the file name to use. To correct the track, choose **Download the .lrc file**, put this file beside the source file, load the page again, and preview and approve the file as described below. If such a `.lrc` file is already there, preview it directly. The new approval replaces the plain text and publishes the `.lrc` file.

### Lyric refresh of a published track

A lyric file refresh replaces only the approved lyrics of a published track with a lyric file beside its source. It asks no provider and does not change the identity, the other metadata, field sources, evidence or your corrections.

For an approved LRCLIB lyric with retained record-specific rights and identity evidence, the same page can fetch that exact record again. The request shares the provider cooldown and checks the current source and owned output. The preview shows the approved text, fresh timed and plain text, and provider warnings. A separate confirmation chooses one text and queues normal replacement. A lyric lock, pending file preview, publication work, changed approved identity, changed source or changed owned output blocks the action. A provider recording or edition change, duration difference over two seconds, or instrumental flag blocks apply. The saved rights basis remains limited to the same record; operators remain responsible for its continued validity. Synthetic transport tests do not establish live provider, player or production acceptance.

1. Select **Refresh lyrics** on a published row with no pending publication. The page discovers the same two logical file types as above, with the same name, conflict and read limits, and shows the approved lyrics.
2. Check the text against the recording, then select **Preview** with the name of the file. If you preview the `.txt` file while the approved lyrics are timed or a valid `.lrc` file exists, a line above the button names those timed lyrics, and the preview names them again. The service refuses a stale page, a changed lyric file, a changed source or the text that is already approved; a changed or missing owned output holds the track. The preview saves the exact file text and the state of both files. Nothing else changes.
3. The preview shows the approved and proposed sidecar and embedded text side by side, after the same normalization as at approval. Select **Approve lyrics and queue**. Approval is refused if the track, the source, the owned output or either lyric file changed after the preview; preview again.
4. Approval saves the previewed text as the approved lyrics and queues normal validated publication. The published copy stays until the replacement is validated, with the usual collision, external-change, interruption and obsolete-sidecar protections, so a `.lrc` refresh retires an owned `.txt` sidecar and the reverse. Later changes to the input file do not affect rebuilds. History records the file and its hash, not the text. A new source version clears an unapproved preview.

**Mixed-case input checks:** focused synthetic flow and web tests passed offline in the local `music-flow-check:dev` image. They cover mixed-case extensions, exact stems, equal-content and same-file name conflicts, stale paths and unreadable states, incomplete directory reads, text limits, symbolic links, pipes, unchanged source bytes, lowercase publication and saved rebuilds. Formatting and `go vet ./internal/flow ./internal/web` passed. The test selection was `go test -v -run '^(TestLyric|TestInstrumental|TestPathAndOwnershipBoundaries|TestReadsRefuseSwappedPaths)' -count=1 -timeout=180s ./internal/flow ./internal/web`: `-v` shows test results, `-run` selects tests, `-count=1` disables result reuse and `-timeout=180s` bounds each test process.

The remaining tests were selected with `-skip`, which excludes the already-passed focused selection. The remaining web tests passed in 91.067 seconds. The flow process first reached its 180-second limit with no reported assertion failure; only that failed process was rerun with `-timeout=360s`, which sets a six-minute limit, and passed in 231.458 seconds. Together the two selections cover the full test suite without repeating successful tests. The application command package also compiled.

After a test portability fix, the affected flow and web tests passed on case-sensitive temporary storage and on a disposable case-insensitive shared directory. They also check that old saved previews without current file states cannot be approved. A focused race-detector run passed for lyric and instrumental tests and safe-path checks under a 2-gibibyte memory limit. The first race attempt did not run because C Go integration was disabled; the successful run compiled with it enabled.

The runs had no network, image pull or production mounts. The ordinary test containers used a non-root process, a read-only checkout and dependency cache, temporary storage, 3 gibibytes of memory, two processors and a 256-process limit. Test containers and the disposable host fixture were removed. `MUSIC_FLOW_CASE_INSENSITIVE_TEST_DIR` selected a disposable host directory shared into Docker. The filesystem resolved a case alias, returned one stored name per type and detected an actual case-only name change. A direct rename to an alias was a no-op on that shared mount; the tests used an intermediate name to change the stored name. Conflicts were tested on case-sensitive storage. This is bounded fixture evidence, not acceptance of every filesystem, concurrent external writers, browser behavior or player display. No instrumental status or content-use rights are inferred.

### iTunes original track-artist review

```mermaid
flowchart LR
  A[Exact selected candidate: evidence only] --> B[Check source, unique track, positions, duration and known contradictions]
  B --> C[Separate written original track-artist evidence and confirmation]
  C --> D[Manual correction first, then reviewed artist, then imported fallback]
  D --> E[Separate identity and completed-import approval]
  E --> F[Normal validated publication]
```

In Review, inspect the exact artist, storefront, collection, track, positions and duration. Record evidence of the same recording/performance and documented original track-artist credit. Confirm the separate artist box, then select **Use reviewed iTunes artist**. This ordinary form sends no provider request, changes no title or other field, and does not approve publication. No valid title, title decision or MusicBrainz lookup is required. Search and collection lookup keep otherwise valid tracks when the title is missing or invalid. Such titles are stored as unavailable in candidates and previews, not repaired into usable text. They cannot supply a title or be offered by title refresh, including for historic approvals without a title decision. Other required provider fields and identity checks remain mandatory. Both durations must be known and within 3 seconds. Known identity or position contradictions block the decision. Missing or invalid exact artist text is not offered.

The saved decision includes the source hash, exact selection, decision revision, evidence and time. Approval rechecks the exact selection and eligibility. Candidate selection, identifier review, title consent and equal text alone never grant artist provenance. Existing manual corrections stay first, even with equal text. Without an artist decision, imported artist tags remain the fallback; missing required artists still block approval. New selections and changed unapproved sources clear their artist decisions. Restart and rebuild keep saved approvals. Confirmed same-identity source upgrades and links retain accepted decisions; another identity cannot use them. Link cancellation restores the exact previous draft under the existing cancellation checks.

**Discard unapproved iTunes artist** appears only when Review has an unapproved artist decision. It requires its own unchecked consent, the exact job revision and current source version, and a check of actual source bytes. It is available for first approval or an explicitly different recording or edition, with no pending work. The action saves submitted core edits and the identity note against the old displayed proposal **before** it removes only `DraftITunesArtist`. Thus unchanged provider text does not become a manual correction. An existing manual correction stays manual, including equal text; an explicit edit to the imported artist also stays manual. For first approval, the saved proposal remains unchanged until explicit artist resolution. Different-identity review keeps its earlier fallback behavior.

```mermaid
flowchart LR
    A[Separate discard consent and exact review/source checks] --> B[Save edits against old proposal]
    B --> C[Remove unapproved artist decision]
    C --> D[Review resulting proposal; approve separately]
```

Candidate selection, title decisions, earlier approvals and their evidence stay unchanged. Discard grants no new identity or classical mapping authority. It removes the provider-artist conflict, but a competing manual, release or relationship decision still needs separate resolution. There is no provider request, file change or queued work. Job and generic History save together; refusal or failed writes change neither. A successful save invalidates a prepared initial-library review and blocks its old frozen selection; prepare and select again. Source links retain their existing exact-cancellation rules: linked approved artist evidence cannot be discarded here, and a refused action does not close cancellation. Permitted cancellation restores the prior unapproved artist decision. The ordinary form keeps unrelated pending tag choices, evidence and profile unsaved; stale or repeated inputs remain escaped and read-only. Browser and assistive-technology acceptance remain open.

No historical approval is changed or retagged. In an existing iTunes refresh preview, **Review and apply iTunes artist** is a separate form with its own written evidence and unchecked confirmation. It offers only saved iTunes artist fields, never manual, imported or unknown-source values. Equal historic text can be offered when no separate artist decision exists. New artist provenance or changed artist text requires this decision; title consent cannot apply it. It checks the exact saved storefront/collection/track, accepted positions/totals, current source, known duration within 3 seconds and known contradictions. It updates only the artist and its own evidence, not the saved title decision or title refresh note, then queues normal validated publication. The previous output stays until replacement validation passes.

The separate first-approval artist resolution now applies Settings to independently eligible artist decisions. Neither path supplies role inference, composer-as-performer mapping or language conversion. Content-use terms, representative live matching, browser and assistive-technology checks, player behavior and first-release acceptance remain open. Only synthetic offline checks cover this slice.

### First-approval artist priority

Review the complete exact MusicBrainz track-credit observation before the separate artist panel.
Compare every observed name, join phrase and nested identifier with each separate outgoing artist value.
Use independent exact-edition original/performance-credit evidence, not catalogue names or joins as role proof.
Give artist consent and representation consent separately.
Select **Save all reviewed MusicBrainz artists and resolve with displayed order** to save only an unapproved complete choice.

| Action or state | Required behavior |
| --- | --- |
| iTunes artist review | Review its own exact candidate independently; no title or MusicBrainz choice is required. |
| Saved artist proposal | Keep its exact values, order, full evidence and independent source outcomes visible. |
| Settings or evidence change | Use **Resolve artists with displayed current order** before either final approval. |
| Manual draft | Keep it first, including equal text. Unchanged submitted provider text never becomes manual automatically. |
| Discard | Save valid core edits against the old proposal first. Keep the observation and old proposal until explicit resolution. |
| Skip and return | Retire the active MusicBrainz choice. Keep the old proposal until explicit resolution after return to Review. |
| Source change | Clear the unapproved artist resolution. Keep any earlier approved historical evidence separate. |
| Final processing | Require ordinary identity, completed-import, profile and processing decisions independently. |

Both final approval paths reconstruct every saved conditional choice, even a nonwinning choice.
They retain complete source evidence and exact original consent times with atomic History.
No new provider request, role inference or shared/title/relationship/classification identity authority is supplied.
The new MusicBrainz choice stays first-only; different-identity iTunes review and published artist refresh retain their earlier scope.
See [exact bindings, safety refusals, unchanged limits and focused checks](TRACK-CREDIT.md#separately-reviewed-first-approval-track-artists).

### Metadata refresh

The Refresh page has a [title-priority action](#published-title-priority-refresh) and separate named actions for iTunes values, MusicBrainz titles and MusicBrainz relationships. Each named action uses only its saved accepted identity, not global source priority. Starting a request retires the earlier actionable preview before waiting for a metadata job. Switching providers, failure, interruption or a late result cannot revive the old preview. Approval must name the provider that made the current preview. After admission to a metadata job, each action rechecks the revision, provider eligibility and actual source/output before sending its request.

The iTunes action asks iTunes again for new values for a published track. It is separate from Rebuild, which never asks a provider. It is available only for a published track with no pending publication whose approval of the current source chose an iTunes candidate. A confirmed same-identity source upgrade or link can retain reviewed title or artist identity and use it after approval of the current source. Without a saved candidate or applicable reviewed identity, the action is unavailable.

1. Select **Refresh metadata** on the published row, then **Preview iTunes values**. The service checks the track version, the owned output files and the source. A changed or missing output holds the track, and a changed source must be scanned and reviewed first. It then sends one release lookup for the saved storefront, release and track, which bypasses the cache and uses the shared iTunes limit. It never searches and never chooses another track, release or storefront.
2. If iTunes fails, does not list the saved track in that release, lists it at another disc or track position or total, or gives a length more than 10 seconds from the saved one, the preview shows that conflict and offers nothing. A length that is unknown on either side is not compared. Saved metadata and the published copy do not change. A result that arrives after the track changed is discarded. Actual source and owned-output checks run again after the request, even when no scan changed the track revision.
3. The preview shows the six core fields: the saved approval beside iTunes now. Only changed titles or track artists whose saved value came from iTunes are offered. An unchanged historic iTunes artist is also offered when it lacks a separate original track-artist decision. Your manual corrections, imported values and values without a recorded source are kept. This action does not refresh album, album artists, dates, artwork or lyrics. Separate MusicBrainz release actions can refresh eligible album, album-artist and date values. A separate iTunes release action can refresh an eligible album title; see [provider album refresh](ALBUM-REFRESH.md#itunes-album-title). Identifiers, disc and track positions and totals stay in the saved approval; the storefront layout cannot replace them. This refresh uses only the saved iTunes candidate or reviewed title/artist identity, so source order has no effect here. Applying a title updates its separate iTunes title evidence; applying only the artist does not. For reviewed titles, source and new title duration must remain known and within 3 seconds. A reviewed MusicBrainz title is kept; only its separate action below can refresh it.
4. For titles, check the original-credit evidence below the preview, select the value, record the documented credits and select **Apply chosen values and queue**. Artists use only the separate **Apply reviewed artist and queue** form described above, with independent same-recording/performance and documented original track-artist evidence and confirmation. The request is refused, and nothing is saved, if the track or preview changed after the page loaded, if the source changed, if a value is not offered or if the note or consent is missing. A changed output holds the track instead.
5. Approval saves the chosen values in the approved metadata, keeps the field sources, the output profile and all other values, and queues the track. Normal validated publication then replaces the published copy through the publication journal; until then, the previous copy stays. A failed publication or a hold keeps the approved values for Check and retry, and a restart resumes the queued work. A retained external file is replaced like at a rebuild.

History records each preview, failure, conflict and approval with the iTunes identifiers and the field keys, never the values or the evidence note. The latest title refresh note and the separate artist decision are saved with the track. An artist-only refresh does not overwrite title evidence. A same-identity approval of a changed source keeps it; approval of a different recording or edition removes it.

### Published title priority refresh

On a published track, select **Preview title with displayed priority**. This action uses complete saved title decisions or a separately accepted current-source recording identity for an exact MusicBrainz lookup. The accepted-identity path revalidates the complete fresh supported inventory. Raw candidates, drafts, optional checks and matching text alone give no authority. Current-source approval and written identity evidence are required. Manual titles cannot use this action.

```mermaid
flowchart TD
  A[Displayed source order and separately reviewed or accepted identity] --> B[Check revision, current source and owned output]
  B --> C[Ask next eligible title source through paced client]
  C --> D{Returned identity and title eligible?}
  D -->|No: save failure or ineligible outcome| E{Another eligible source?}
  E -->|Yes| C
  E -->|No| F[Keep saved title]
  D -->|Yes: stop, even for equal text| G[Save exact title preview and separate source outcomes]
  G --> H[Fresh written original-credit evidence and unchecked consent]
  H --> I[Recheck order, revision, identity, source and output]
  I --> J[Save only changed title and current provenance; queue validated replacement]
```

- The displayed Settings order is checked and saved with the preview. Only independently reviewed iTunes title identity, independently reviewed MusicBrainz title identity, or accepted current-source recording identity can authorize a query. Other sources remain unqueried and ineligible. The first eligible returned title wins; unchanged text stops lookup too, but offers no change and grants no provenance. A failed higher source stays visible beside a successful fallback. When no source supplies an eligible title, the approved title stays.
- MusicBrainz uses the exact saved release, release-track and recording tuple. Complete unique release structure, unchanged positions and totals, and known duration within 3 seconds remain mandatory. Distinct release tracks that share a recording stay distinct. iTunes uses the reviewed storefront, collection and unique track, with unchanged accepted positions/totals, both durations known within 3 seconds and known-contradiction checks. Neither provider can change edition fields, identifiers or track order.
- Requests bypass the cache and use the existing two-job limit, per-provider pacing, bounded transport and one transient retry. Source, owned output, revision and priority are checked before and after requests, including after pacing and before each retry. A changed decision discards the result. Each new preview retires the old one before waiting; interruption cannot revive it. There is no new provider endpoint, search, external address fetch or retry layer.
- Select the changed Title only. Supply new written original-credit evidence and separate unchecked consent. For iTunes, confirm the same recording/performance and the imported-edition title for an instrumental. Earlier identity/title notes do not authorize new text. Application repeats the saved-preview, source, output, revision, priority and identity checks. A changed order needs a new preview, not an automatic re-resolution.
- Application changes only the approved title, its current source and its new title decision. It saves the last approved refresh order and outcomes in `RefreshedTitleResolution`; historical `TitleResolution` remains unchanged. The last priority-refresh record is not necessarily the current title after a later named refresh or correction. Relationship authority still comes from independently reviewed identity, never from a new title string. Other fields, corrections, profile, identifier decisions and owned output stay. The old output remains until normal publication validates its replacement.
- Restart, ordinary rebuild and confirmed same-identity upgrades/links retain these records. A different-identity approval clears the earlier refresh record. Cancelling an unchanged link restores the exact prior review. Errors retain escaped submitted evidence; current choices stay selected only for their exact preview. Evidence and consent errors link to controls that are present.

Limits: two title providers and one track per action only. No artist or release-field priority, automatic identity matching, script conversion, new provider, automatic retagging or production acceptance. Byte checks cannot exclude other writers; stop external writers. Synthetic local provider responses and media are the test inputs. Live catalogue/content-use, real-media, physical-device, assistive-technology, player and deployment acceptance remain open.

### MusicBrainz title refresh

This action is available only for a published track without a pending journal, with approval of its current source and consistent saved MusicBrainz title provenance. It does not use new input identifiers, an iTunes candidate or a search.

```mermaid
flowchart LR
  A[Approved current source and saved title tuple] --> B[Check revision, source and owned output]
  B --> C[Retire earlier preview; fresh paced release lookup]
  C --> D[Check tuple, structure, title, positions and duration]
  D --> E[Recheck revision and actual source/output]
  E --> F[Preview only; approval and files stay]
  F --> G[Select changed Title; written evidence and separate consent]
  G --> H[Recheck preview, source and output; save title provenance]
  H --> I[Normal validated publication]
```

1. Select **Refresh metadata**, then **Preview MusicBrainz title**. The exact accepted release, release-track and recording identifiers are shown. The request bypasses the cache through the existing paced MusicBrainz client and shared two-job limit, with the same 25-second deadline. No new provider interface or search is used.
2. The returned release must still list that exact release track and recording. Its complete structure must have unique disc positions, track positions on each disc and release-track identifiers. The same recording at distinct release-track positions remains distinct. Accepted positions and totals must stay, including totals held only in the saved evidence. Source and track duration must be known and within 3 seconds. The exact title must be valid, non-empty and without surrounding whitespace. Failure, unknown evidence or conflict offers nothing and leaves the approval unchanged.
3. The service checks the revision and actual source and owned output again after the request. A source change or a stale result is refused; an output change holds the track and preserves the bytes. The prior actionable preview was already retired, so failure cannot leave it available.
4. The preview shows only the saved and current release-track title, with the saved original-title decision. Nothing is selected by default. Select the changed **Title**, write the original-credit evidence and submit **Apply chosen values and queue**. An unchanged title, another field, missing evidence or consent, a stale preview/revision, a different provider, a changed source or changed owned output is refused. Evidence and consent errors link to their labelled controls.
5. Approval changes only the title and its title/refresh evidence, then queues normal publication. Artists, album fields, positions, totals, identifiers, typed credits, manual corrections, artwork, lyrics, output profile and earlier identity approval stay. The published copy stays until the replacement is validated. Rebuild makes no provider request.

A same-identity upgrade or source link can retain older accepted title evidence. The new source must itself be approved and published before refresh; its new imported identifiers cannot replace the saved tuple. A different-identity approval removes the earlier title provenance. A changed source clears its pending preview.

Limits: this title action does not supply roles. The separate relationship action below and the iTunes title/artist action have their own bounded scope. There is no full global priority, other-provider or release-wide refresh. Byte checks observe current files but cannot exclude other writers; stop external writers. Focused tests use local synthetic responses and media. Live matching, deployment-network access, browser and screen-reader acceptance of these forms, and player acceptance remain open.

### Unapproved relationships

This separate path is available in Review for a first approval or a source explicitly marked as a different recording or edition. It requires no pending work. A changed source without that decision, or a same-identity review, cannot use this path. Published refresh stays separate. Release-value reuse still requires no saved approval. Instrumental drafts have their own source-bound review.

For a different identity, start with the new source. An earlier approval, historical title outcomes, role/work evidence and old field-source labels give no new authority. The page shows earlier relationship decisions separately with the approved source version. They remain attached to the earlier approval until final approval replaces it.

1. Complete the separate MusicBrainz title review. Its written identity and original-title evidence and consent time must describe this exact source, release, release track and recording. The structure must be complete and unique; imported and reviewed positions and known totals must agree; known duration must be within 3 seconds. Current identifier, catalogue and fingerprint contradictions block the action. An iTunes or manual title can still win. A candidate, eligibility label, matching text, raw tag, optional identifier or unreviewed lookup gives no authority.
2. Select **Preview MusicBrainz relationships**. The action first saves core edits and the identity note, and retires earlier relationship previews and selections. It checks actual source bytes, revision and reviewed identity after provider pacing, before each request or transient retry, and before accepting the result. Cancellation after a response also stops acceptance. The existing two-job limit covers all requests, checks and the final save or discard. The paced client supplies a fresh release lookup and the documented direct recording/work relationship request. A wait, provider failure, conflict or late response cannot restore earlier actionable values.
3. Compare imported and proposed Composer, Conductor and Work. Each choice starts unchecked. The existing parser offers only complete supported direct evidence. Missing, unsupported and conflicting fields keep imported values; missing composer evidence does not block valid work text. Written original-credit evidence and separate consent are required to save chosen fields **UNAPPROVED**. No imported tag, approved state, output, profile, file or queue changes. Submitted optional tag text is never accepted as a value. Applicable manual corrections and current tags designated as identifiers or uncertain cannot be selected. An old manual field-source label cannot block a new identity's choices. Work approves text only and verifies no identifier.
4. Use **Approve and queue** separately. Approval checks the actual source, exact reviewed identity, selected field eligibility and final identifier decisions again. It applies only saved selections to a metadata copy, and saves role and work evidence separately. All other tags, identity evidence, completed-import consent, release consistency and output-profile checks stay. For a different identity, approval clears earlier role/work authority and promotes only the exact new selections. Unselected fields keep the new source's imported values. The existing staging, validation and read-back path publishes the first copy or replaces the earlier output. Earlier output stays unchanged through review, draft actions, final approval and failed replacement work, until a replacement passes validation. An ordinary approval without relationship choices stays unchanged.

```mermaid
flowchart LR
    A[Separate exact identity review] --> B[Fresh relationship preview]
    B --> C[Unchecked fields and separate credit consent]
    C --> D[Source-bound unapproved selections]
    D --> E[Separate final approval and rechecks]
    E --> F[Validated publication]
    B -->|Failure or late result| G[No actionable values]
```

Relationship actions return the ordinary Review form on success and rejection. Valid optional-tag choices, identifier evidence and the choices to keep MusicBrainz and AcoustID checks stay in that form only for the exact current review and unchanged source bytes, including after a failed provider request. These inputs are not saved or approved by a relationship action. Only separate final approval accepts the chosen checks. Stale evidence-retention choices are shown as read-only text, not selected in the current form. A conflicting identifier or uncertain designation blocks selection of that relationship field, including on retry. Stale inputs and malformed tag choices are shown escaped as unsaved text, not copied into current tag controls. A changed review or source also keeps old core edits and notes outside the current controls. Reloading or leaving the page can discard unsaved inputs; final approval saves tag decisions separately.

Restart keeps current previews and selections. A scanned source change, a same/different identity decision, replacement of the separate title-identity consent, or Skip clears them. A later review save makes an earlier preview non-actionable; saved selections remain subject to final identity and eligibility checks. A new preview replaces selections; **Discard relationship choices** removes them with separate consent and without a request. Permitted source-link cancellation restores the prior unapproved review; only a preview that was current before linking is rebound to the restored revision. Same-identity approved upgrades, links and provider-free rebuilds retain exact role/work evidence. Different-identity approval does not inherit earlier role/work evidence. It requires its own current-source title identity, preview, field choices, written credit evidence and consent. Job and History writes are atomic; History contains no written credit evidence.

**Limits:** source hashing is synchronous and cannot be interrupted by the request context. Checks observe current bytes, not all intervening writes; stop other source writers. Synthetic offline checks do not establish live catalogue identity, matching coverage or content-use permission. MusicBrainz core-data terms do not grant rights to other providers' images or lyrics. Real media, browser, keyboard/screen-reader and Plex/Plexamp acceptance remain open. No new provider, relationship type, classification, movement, performer, Chinese conversion, album-credit mapping, parent-work traversal or complete classical model is implemented. The broader Proposal remains the target, not a delivered capability.

### MusicBrainz relationship refresh

A separately accepted recording identity can also authorize this published lookup for its original approved source path and hash.
It supplies no title authority, original-credit evidence or field consent.
The bridge checks the complete fresh supported inventory before requesting the exact recording.
Changed retained authority blocks stale previews and application.
Each selected role or work value still needs independent selection, written credit evidence and unchecked consent.
Existing source, owned-output, revision, protected-field and validated-replacement gates remain required.
Original full evidence stays once on the job, within the existing identity and projected-job limits.
See [exact scope and exclusions](PUBLISHED-RELATIONSHIP-IDENTITY.md).

This is a separate on-request preview for a published track with explicit approval of its current source. It uses either **consistent saved MusicBrainz title provenance**, or **one complete reviewed MusicBrainz outcome in the approved title resolution** when the current title is from iTunes or a manual correction. The latter need not have won title priority. It must retain a successful eligible outcome, written identity/title evidence and consent time. The service independently checks the exact release, release track and recording, complete positions and totals, and known duration within 3 seconds. An eligible label alone is not authority. Missing, failed, duplicate or inconsistent evidence is refused before a provider request.

Saved approved identifier tags and available MusicBrainz or fingerprint evidence can block a conflicting identity; they cannot supply a missing decision. Drafts, optional identifier verification, raw input tags and equal title text never establish authority. New source tags cannot replace the saved tuple. A broken winning MusicBrainz title decision is refused without fallback. The first-approval resolution stays historical: later approved iTunes title refreshes and manual title corrections do not replace its identity outcome. This does not grant the named MusicBrainz title action, create a new identity-selection form or weaken source approval and completed-import consent. The separate title-priority action can use this reviewed identity, but requires fresh title evidence and consent.

```mermaid
flowchart LR
  T[Reviewed winning MusicBrainz title] --> A[Approved source and revalidated exact tuple]
  R[Reviewed MusicBrainz outcome in approved title resolution] --> A
  A --> B[Check revision and actual source/output]
  B --> C[Retire earlier preview; acquire metadata job]
  C --> D[Fresh release lookup; check exact tuple and structure]
  D --> E[Fresh recording lookup with direct work and artist relationships]
  E --> F[Recheck revision and actual source/output]
  F --> G[Preview complete roles, direct work title and exact evidence]
  G --> H[Choose each field; written original-credit evidence and consent]
  H --> I[Recheck preview and files; save separate work and role decisions]
  I --> J[Validate and publish replacement]
```

1. Select **Refresh metadata**. The page shows **Saved MusicBrainz relationship identity** separately from title provenance: exact tuple, reviewed title, positions, totals, duration, evidence source version, written evidence and consent time. This identity approves no returned role or work. Select **Preview MusicBrainz relationships**. This retires the current preview from any provider before waiting. It uses the existing two-job limit and paced MusicBrainz client, with a total 25-second deadline, one-second request spacing, a 10-second transport timeout, no redirects and a 4-mebibyte response limit. Each lookup can retry one transient failure. No relationship cache is used.
2. A fresh release lookup checks the saved release/release-track/recording tuple, complete unique structure, accepted positions/totals and known duration within 3 seconds. It uses the same conservative title-text checks as title refresh but never applies that title. After provider pacing and before each request or transient retry, the service rechecks the revision, eligibility and actual source/output. It repeats the checks between the two lookups and before accepting the result. Cancellation after a response also stops acceptance. The shared metadata slot stays occupied through the final save or discard. A fresh recording lookup requests `inc=artist-rels work-rels work-level-rels` and `fmt=json`. These parameters request direct artist/work relationships, the linked works' relationships and JavaScript Object Notation (JSON), respectively. A different returned recording is a conflict. Neither request searches or reads identity from input tags.
3. Work text comes only from **one direct, unqualified performance relationship to one work**, with a valid identifier and exact nonempty title. It does not require composer evidence or a work relationship list. Multiple work edges, qualifiers, conflicting type/direction/target, invalid or padded text, or a nonempty `target-credit` different from the work title offer no work text. An equal target credit is allowed; no differing title is guessed or normalized. Composer comes from that direct work and all of its direct unqualified composer relationships. Conductor comes only from all direct unqualified conductor relationships on the accepted recording. No parent work, arranger, lyricist, writer, chorus master, release artist or track artist supplies either role.
4. Every role has its own result: available, missing, unsupported or conflict. Multiple work relationships and any qualifying attributes make the affected full role unsupported. A mixture of qualified and unqualified credits offers no partial role. Inconsistent type/direction/target, repeated artist relationships or an incomplete work relationship list is a conflict. Missing roles never erase saved tags. Malformed responses fail the preview. A role above the 64-value tag limit is unsupported.
5. The page shows work and artist identifiers, work titles, relationship type identifiers and directions, qualifiers and exact credited names. A nonempty `target-credit` is the displayed/tagged artist name, including for backward relationships; otherwise the artist's exact `name` is the documented implicit credit. `source-credit`, aliases, sort names and artist-credit strings are not substituted. No script conversion or name normalization occurs.
6. Only changed nonempty **full** `COMPOSER`, `CONDUCTOR` and `WORK` tags are offered, independently, with none selected by default. `WORK` receives only the exact work title. No work identifier is created, changed or verified. A manual correction or a tag explicitly designated as an identifier or uncertain is never offered, even when the identifier values are verified. Select each field to replace and write the original-credit evidence. Approval checks the revision, preview number, named action, accepted tuple and actual source/output again. A stale result, another provider's preview, duplicate/unknown field, missing evidence or consent is refused.
7. Approval saves the exact preview evidence, written note and time in a separate work decision or the chosen role decision. A work-only choice never approves previewed roles. A later conductor decision keeps the earlier composer and work decisions; a later work decision keeps both role decisions. Other tags, identifiers and their decisions, manual corrections, artwork, lyrics, ownership, encoding profile and earlier identity approval stay. No file changes until normal audio/tag validation and journalled publication succeed. The exact tag read-back must pass; otherwise the previous output stays.

All named refresh previews are bound to the job revision that produced them. An intervening decision, rebuild or link cannot make an older preview actionable again. Previews from an older application version without that binding require a new request. Failed source/output checks also retire actionable values; restoring bytes does not revive them. Same-identity upgrades and links keep the approved identity outcome and work and role decisions, but the new source needs its own approval before another request. Link cancellation restores the prior review and keeps the original track's decisions. A different-identity approval removes the earlier work and role evidence. Existing approvals are not migrated or retagged. Work text that is unavailable never erases saved text. Rebuild and publication never request a provider.

#### Public relationship interface evidence

The public [MusicBrainz interface documentation](https://musicbrainz.org/doc/MusicBrainz_API) documents `artist-rels`, `work-rels` and `work-level-rels` on recording lookups. The relationship pages define the supported edges:

| Edge from the requested entity | Relationship type identifier | Direction |
| --- | --- | --- |
| Recording to directly performed work | [`a3005666-a872-32c3-ad06-98af558e99b0`](https://musicbrainz.org/relationship/a3005666-a872-32c3-ad06-98af558e99b0), performance | forward |
| Work to composer artist | [`d59d99ea-23d4-4a80-b066-edca32ee158f`](https://musicbrainz.org/relationship/d59d99ea-23d4-4a80-b066-edca32ee158f), composer | backward |
| Recording to conductor artist | [`234670ce-5f22-4fd0-921b-ef1662695c5d`](https://musicbrainz.org/relationship/234670ce-5f22-4fd0-921b-ef1662695c5d), conductor | backward |

The public upstream [relationship serializer](https://github.com/metabrainz/musicbrainz-server/blob/master/lib/MusicBrainz/Server/WebService/Serializer/JSON/2/Relationship.pm) confirms `type-id`, `direction`, `target-type`, `attributes`, attribute maps, dates and source/target credits. The upstream [relationship loader](https://github.com/metabrainz/musicbrainz-server/blob/master/lib/MusicBrainz/Server/Data/Relationship.pm) confirms that backward relationships swap the source and target credits: `target-credit` still belongs to the returned artist. Its merge rules also document an empty credit as the implicit entity name. This is interface research, not copied implementation code or live catalogue evidence. Only documentation and public source were read; no live service lookup was sent.

Limits: this action establishes no classical classification, full composer catalogue coverage, parent-work or movement model, artist mapping, complete provider priority or player acceptance. An available role means complete within the supported direct relationship set, not proof that the catalogue contains every real credit. An available work title identifies only the direct returned work; it does not establish a parent work, movement name/order or automatic recording match. The work choice uses the same existing requests, not another provider operation. Written review against original credits remains required. Live access, matching/coverage, browser, screen-reader and player checks remain open. Tests use distinct synthetic works, artists, performances and release tracks, not real catalogue entries. Stop other filesystem writers; file checks observe current bytes, not all intervening history.

### Metadata job limit

At most two metadata jobs run at a time, for all providers together. A metadata job is one on-request operation that asks a provider: a lookup (**Search iTunes** or **Retry lookup**), a candidate choice (**Use this**), a MusicBrainz check, an AcoustID check or a refresh preview. A job first saves the fields and note as entered, where the operation saves them, and then waits for a free place. Other pages are not blocked during the wait. The place is kept for the source copy, the media tools, the provider requests and the save or discard of the result. The time limit of the request includes the wait: 25 seconds, or one minute for an AcoustID check. If the limit ends first, the request stops with an error: it copies no source and sends nothing, and the saved fields and note stay. A job that finishes, fails, is stopped or has its result discarded returns its place. Each provider keeps its own rate limit, so a free place does not increase the request rate. The limit is kept in memory for one service process.

Scans and lyric-file inspection ask no provider, so they are not metadata jobs and do not use these places. Discovery hashes, copies and inspects outside the job-state lock; its final short save checks the revision and source again. Lyric-file inspection reads at most two files of up to 64 KiB with that lock. Publication uses the single encoding worker.

### SQLite and bounded reads

The main store sets write-ahead logging (WAL), `synchronous=FULL` and a 5,000 ms busy timeout when each connection opens. The separate scan recovery connection uses the saved WAL mode, `synchronous=FULL` and a 1,000 ms busy timeout. Each handle keeps one open connection. Provider cache and cooldown writes can bypass the store mutex. A larger pool would allow those writes to contend with store transactions on the main handle.

Songs decodes at most 100 tracks per page. It uses one extra row key to find the next page. The headings of the list count that page. The links above the list count the saved tracks of each state on all pages, and each link shows only that state. The numbers on Overview are the numbers of these lists. **Searching** is a song that automatic matching still checks; **Needs review** waits for a person, and a second row of links gives the reason. **Find** looks for a text in the title, artist, album and path, in the values of the file, of your draft and of the approval. Simplified and Traditional spellings find each other. The filter stays while the list refreshes, on older pages and after an action on a row. After an approval in Review, Songs shows that track without the filter. Track links open at the saved track key. A refused request opens a page with the reason, the menu and **Back**. The same page opens when the form expired. A client that does not ask for HTML gets plain text, and so does a request without a sign-in, from another site or with a form that is too large. Worker startup still validates the full library. Release lookup indexes cover filters on the release key, including latest and history reads in row order. When an action moves a track to another state than the filter shows, a line says that the track left the list.

Albums decodes every saved job in one read transaction. It sorts row keys, membership numbers and source paths, then rereads members of each displayed release for completeness. It retains approved metadata and accepted identity evidence for one displayed release at a time. The 100-row limit applies to the track table. Other-page selections and saved provider request links can add entries. Selections travel in the request address. The server configures a 16 KiB header limit. A browser or proxy can impose a smaller limit. Individual saved jobs have no new size cap.

Compare and Associate decode every saved job in one read transaction. They retain only the chosen tracks, every member of their release and a digest of each retained body. When a chosen track is a member, the read decodes the library a second time in the same transaction. A large release is retained whole. An undecodable job, a saved number that differs from its row key, or an ambiguous membership in any job refuses the comparison. Associate then takes the writer lock and reads every saved job again. A changed or removed covered track, or another job that now belongs to the release, refuses the association. This also applies to a change from an independent SQLite connection. A new release reads every saved job once more to find the highest saved release number, including older numbers that the `releases` table does not record.

An unreadable job or a mismatch between its saved number and row key hides the chooser. The warning gives the total and up to 100 affected row keys. Saved provider requests remain accessible when their own reads succeed.

Startup marks pending album correction previews as interrupted in batches of 32. Each batch takes the writer lock before it reads. It uses the full preview decoder and retains unknown fields on updated rows. Completed and malformed previews keep their saved bytes.

Discovery reuses the first source digest when it neither copies the source for inspection nor reads owned outputs. It still checks the source witness before saving. Copies and owned-output checks retain a fresh source digest. Suspect output evidence keeps its separate recheck.

The MusicBrainz album-artist guard compares exact ordered records under the writer lock. Membership, holds, settings and other release evidence can affect the decision. The initial-library replacement guard checks total saved job bytes. The automatic-intake dry run reads global counts in its saved snapshot. These checks retain their current scope.

### Queue validation and reservation

SQLite jobs remain authoritative. Startup fully decodes every job in Go and checks that its saved identifier matches its row key before recovery changes any job or History. It keeps only queued row keys and exact retry deadlines in memory. A record that cannot be used is held, as [described below](#one-unusable-record).

Ordinary job inserts, updates and deletes mark row keys in the same transaction, including both keys when a row key changes. The existing worker still checks once a second. Under the store lock, it takes the database writer lock before reading, fully decodes every marked row regardless of state, and removes deleted keys from its candidate queue. It holds a record that cannot be used. Only after validation does it select the smallest due row key. Validation can read a full marked body before it applies size rules. A single large saved body can still cost memory. It reads that complete job again and checks eligibility and saved source approval. Reservation, normal review invalidation, History and mark acknowledgement commit together. The candidate queue becomes visible only after commit. A failure rolls back the whole transaction and returns an error; it does not start an automatic database retry. Pause still returns before queue validation or reservation.

```mermaid
flowchart LR
    A[Job write] --> B[Persistent row-key mark]
    B --> C[Writer lock and full changed-row validation]
    C --> D[Oldest due job and source approval check]
    D --> E[Save job, History and acknowledgement together]
    E --> F[Commit, then update in-memory queue]
```

Do not edit the database while the service runs. Ordinary writes from the same or an independent connection were checked, but this does not make external edits supported. Marks do not detect page corruption, removed triggers, mark-table tampering or a replaced database file. Uncontrolled external `REPLACE`, `INSERT OR REPLACE` and `UPDATE OR REPLACE` can remove another row without marking its old key under default connection settings. Restart rebuilds the projection from full validation; it is not a corruption repair. Existing source checks, publication recovery, initial-selection atomicity and retry limits remain required. This queue change does not raise initial-library capacity or establish slow-storage or whole-library acceptance.

The publication guard reads only the jobs in the `publication_guard` table and the jobs with a capacity hold, by row key. Three triggers on `jobs` add a job to that table when its body is not a valid JSON object, or has a top-level `Pending` field that is not null, or has a top-level field name with a NUL character. A raw `sqlite3` edit of `jobs` updates the table through the same triggers.

### Automatic publication retries

Only approved publication work can use this retry budget. The qualifying cause is a single wrapped `ESTALE` operating-system error, which means a stale file handle. Error-message words never determine eligibility. A safety hold always wins, including when it wraps that cause. Joined errors, other operating-system errors, tool failures and generic technical failures are not eligible. Provider requests have their own existing limits and never enter this publication retry path.

The single worker uses the existing saved queue. After a qualifying failure, one transaction saves Queued, the retry count, the earliest next start, the bounded cause and its History event. There are three automatic retries, with waits of **5, 15 and 30 seconds**. The count includes the next scheduled retry; the separate worker-attempt count covers all starts. The worker checks once a second, so the due time is a lower bound, not a promise of an exact start. A delayed job without a journal does not block later ready jobs.

```mermaid
flowchart TD
    A[Approved queued job is due] --> B[Existing publication worker]
    B --> C{Outcome}
    C -->|Success| D[Published]
    C -->|Safety hold| E[Held; human decision]
    C -->|Other failure| F[Failed; check cause]
    C -->|Single wrapped ESTALE| G{Three retries already scheduled?}
    G -->|Yes| F
    G -->|No| H[Save wait, count, cause and history together]
    H --> A
```

Songs and History show the queued retry count, cause and due time in Coordinated Universal Time (UTC). Existing ordinary forms remain available: Pause in Settings prevents starts, and Cancel saves a skip only when no publication journal is pending. A paused active job finishes safely. Stale forms cannot cancel work, reset a budget or override a journal. A pending journal must recover before cancellation is available.

Songs polls a small progress panel. The panel shows the current coarse stage for each active worker attempt. Songs reloads the track list after work completes. Select **Refresh the list** to reload it at any time. The stage is temporary; it does not change saved jobs, revisions or History. Short stages can finish between refreshes. After restart or a failed worker save, Songs falls back to the last saved message. Journal recovery shows only stages it actually enters; it does not imply a new encode.

Restart retains the saved count and deadline. Shutdown while waiting changes neither. An interrupted active job keeps its budget through the existing restart path. Shutdown recovery requires a typed context cancellation or a child process killed while the context is cancelled. An unrelated permanent error stays Failed even during shutdown. A qualifying stale-handle failure still consumes its budget when shutdown occurs; a safety hold stays Held. If a worker state or History save fails, the worker returns the error and the service stops. It does not start an in-memory retry. Restart uses only the last committed state and journal.

A retry with no journal repeats the normal source, ownership, audio, profile and identifier checks. The private stage of the last attempt remains for inspection. Repair lists such folders under **Private copies that no work uses**, with the track and the size. A new attempt first makes a verified copy of the source, then removes the earlier stages of the same track that qualify under the [rules for superseded stages](#superseded-stages). A retry with a journal uses its saved stages through the existing identifier and file-set recovery path. It never re-encodes or deletes journal evidence to force progress. Recovery checks the hashes on both sides of a prior exchange and repeats directory synchronization before completion, including after obsolete-file retirement. Existing rules keep external bytes and unrelated files. A new external edit, missing stage, collision or prohibited identifier can turn a queued retry into Held.

When one supported automatic retry has a pending journal, the worker leaves other work queued until that retry is due. It then starts the journal owner first. This applies only when the saved record, approval, profile, journal layout and retry evidence pass the queue checks, no other journal blocks the guard, and the deadline is at most 30 seconds away. A backwards clock change can put a valid deadline beyond that window. Other ambiguous or unsupported records keep the existing safety behavior and can still hold unrelated work. If an already active direct worker waits for a journal owner that schedules a supported retry, it returns to the queue without consuming its retry budget. It follows later attempts only when their saved retry bytes match. A missing, replaced or unsupported retry retains the safety hold. The ordinary service runs one worker.

The earlier synthetic retry check is `/tmp/music-flow-retry-fairness-red.log`. A separate synthetic bind-mount check showed that two different Unicode names can refer to the same file, even when both journals initially pass the untouched-journal check. See `/tmp/music-flow-narrow-journal-aEFpsvFu/evidence/INVESTIGATION.md`. The queue change does not permit another publication while a journal remains. The integrated startup, queue, wait and source-link checks and scoped `go vet` passed in `/tmp/music-flow-startup-queue-link-integrated.log`. The concurrent retry race check passed in `/tmp/music-flow-startup-queue-final-race.log`. These tests use synthetic records and media.

Synthetic checks found that the earlier retry path could rewrite unrecognized, null or missing journal fields. It could also stop the queue on an array-shaped journal. The service now refuses unsupported journal rewrites. A hold records a digest of the unchanged job. Pending journals continue to block other publication. An unsupported journal holds its record. Preserve the database and staging for investigation; do not edit an unsupported journal to force a retry. The earlier failures are in `/tmp/music-flow-journal-review.I1GJTjNM/checkout-red.log`, `/tmp/music-flow-startup-repro.log` and `/var/folders/g9/1chy74390538p4nsnb7yc4xw0000gn/T/music-flow-current-stage-pe5l3gno/`. The final synthetic startup checks are recorded in `/tmp/music-flow-genre-history-checks.txt`.

If the third automatic retry has another qualifying failure, the job stays Failed with its stage and latest cause. Check the local filesystem before **Check and retry**. That action keeps the approved profile, metadata, corrections and identifier decisions and resets the automatic budget only after its normal checks pass. Explicit approval, Rebuild, approved metadata/title/relationship refresh and lyric refresh also reset the budget. Rebuild alone can select the current default profile. Release-wide corrections reset the old budget of affected approved members; failed and skipped members still do not queue. Cancel, Skip and Return to review clear retry state. Discovery leaves queued work alone and clears the old budget when it accepts a changed source for review.

### Retry all failed songs

Overview and Songs show how many songs failed, with one button: **Retry all failed songs**. Use it after an update of the app or after you corrected a cause. It needs no new approval. It runs **Check and retry** for each failed track:

| Track | Result |
| --- | --- |
| The source file, the published copy and the saved approval agree | Queued with the saved approval and corrections. |
| The source file changed | Back in Review, with the reason. The published copy stays. |
| The saved approval does not belong to this source version | Back in Review, with the reason. |
| Somebody changed or removed a published copy | Held, with the reason. The changed file stays. |
| The source file or a published copy cannot be read, or the source file is missing | Failed, with the text "Not retried:", the reason and what to do. |
| The source file changed, but the app cannot use the new file, or scans are running or on hold | Failed, with the text "Not retried:", the reason and what to do. |
| The app cannot read the saved record | Unchanged. The answer counts it, and the service log names it. The other tracks continue. |

A correction that you confirmed on a failed track or its release is an approval. The retry uses the corrected values. Held tracks are not part of this action, because each of them needs a decision.

Each track is saved alone. The retry continues when you close or reload the page. A restart keeps the tracks that are already queued, and the others stay failed for the next press. A track that another action took in the meantime is left alone. A second press during a retry is refused, and a later press takes only tracks that are failed then. One press reads each source file and published copy completely, stops after two minutes and says how many tracks it did not check. A large number of failed tracks can need more than one press. While the worker is paused, the queued tracks wait.

When a track fails, its message first says in plain words what is wrong and what to do, then gives the technical details.

These limits have synthetic offline checks, not a live stale-handle, storage-fault or power-loss test. No new retry is inferred for provider failures, full disks, permissions, missing sources or integrity failures. Native filesystem and player acceptance remain open.

## Investigate a wrong song

In **Settings → Automatic approval**, select **Let the app approve songs** to let passing tracks enter the ordinary publication queue. **Start the test** records what the app would do and approves nothing. **Turn automatic approval off** stops new approvals. Published corrections still require review.

| Question | Where to look |
| --- | --- |
| Which song was this? | In Repair, open **Song versions**. Search by current or earlier title, artist, identifier or source path. Simplified and Traditional spellings find each other. |
| Why did automation accept it? | In the song’s **History**, expand **Why this song qualified**. Check the source revision, identifiers, fingerprint score, duration and edition checks. |
| What other matches were considered? | Open **Match history** for the provider searches and candidates returned by completed catalogue matching. |
| Did only the displayed credit change? | Open an approved version and select **Use these credits in a correction**. Compare the proposed title and artists with the current values before saving. |
| Is it a different recording or edition? | Select **Correct wrong recording or edition** on the published track. Reopen identity review, record the correct identity and approve its replacement. Release members and classical mappings need separate review. |

The earlier published copy remains available until the replacement passes validation. The version list retains metadata and source hashes. It does not archive playable audio. Version recording starts at installation or upgrade. Earlier changes cannot be reconstructed from the current tags.

## Job history

Each saved job state adds one event to the `history` table of the SQLite database, in the same transaction as the state change. If the event cannot be written, the state change fails like any other database error, so recovery and ownership checks still apply. An event records the time in Coordinated Universal Time (UTC), the worker attempt, the state, the job message, the output profile, the source version and the owned output paths. A processing failure names its stage, such as `Source copy` or `Publication check`; a validated output records whether the audio was encoded or kept. Messages are limited to 4 kibibytes. Approval notes, tag values and credentials are not recorded. A save that repeats the previous event, such as a rescan of an unchanged hold, adds no event.

Select History on a job row, or on a review page, to see the events. History is never deleted automatically. Jobs created before history recording show that their earlier history is unavailable; no events are invented for them, and their attempts are counted from the upgrade. Do not run an older image against data written by this version. Older images cannot use the new profile indexes and can remove the job attempt counts and history markers. A rollback requires a matching pre-upgrade backup of both the database and the complete output tree, including staging. Restoring that backup discards later changes and requires explicit approval.

### First-approval title priority

This title action uses source priority between the existing iTunes selection and the existing MusicBrainz release-track check. No new lookup, provider interface or automatic match is added. Manual title corrections stay first, including saved edits equal to provider text.

```mermaid
flowchart TD
  A[Existing selected iTunes candidate] --> B[Exact candidate, duration and contradiction checks]
  B --> C[Written recording and original-title evidence plus consent]
  D[Existing MusicBrainz check] --> E[Unchanged exact-edition title gate and written consent]
  C --> F[Resolve eligible titles with displayed Settings order]
  E --> F
  F --> G[Save exact order, proposal, decisions and separate attempt outcomes]
  G --> H{Order and evidence still current?}
  H -->|No| I[Refuse approval; explicit resolution required]
  H -->|Yes| J[Manual title first, then resolved provider]
  J --> K[Existing identity, import, source and revision gates]
  K --> L[Approve, validate and publish through existing worker]
```

1. Choose the iTunes candidate through the existing release-confirmation action. **Review iTunes title** shows its exact storefront, collection, track, title, duration and positions. Older selections without a saved unique-track check must be selected again; **Use this** remains available for them. The new decision itself sends no request.
2. The selected track must occur exactly once in its collection. A release response that repeats a known positive track identifier in that collection is refused before unreadable text or unsupported entry types can hide the duplicate. Missing identifiers are not inferred. Its exact title must be valid nonempty text with no surrounding whitespace. Source and candidate durations must be known and within 3 seconds. Imported and reviewed known positions and totals must not conflict. Available MusicBrainz and fingerprint contradictions also block the decision. Missing or failed MusicBrainz evidence does not make that service a requirement.
3. Enter written evidence. Confirm that this exact candidate is the same recording/performance and agrees with documented original title credits. For an instrumental, the evidence must establish the imported-edition title. This is not a claim that the storefront edition is the imported edition. It changes no artist, album, identifier, position, artwork or date.
4. Either provider-title review saves its own exact decision, then resolves eligible titles with the displayed global order. **Resolve titles with displayed order** can resolve existing decisions again without a new provider review or request. Inspect the resulting proposal before separate approval. A successful lookup without original-title consent stays ineligible. Each source records its attempt as succeeded, failed or unqueried, separately from eligibility. A retained eligible iTunes decision can coexist with a later failed lookup; its failure remains visible.
5. Review keeps the saved proposal even after Settings changes. An unchanged form submission is compared with that proposal, not with a new order. Approval refuses a stale order or changed eligibility. Reload and explicitly resolve again; neither page display nor approval silently applies Settings. Forms also reject missing or repeated order values and stale revisions. New manual text, including text equal to an unselected provider or the imported title, has manual provenance.
6. Approval records the selected provider from the resolution, not from equal provider text. Direct approval of imported or manual text also saves source-attempt and eligibility outcomes before clearing the lookup panels. It records the submitted title and its already determined source; it sends no request and does not apply a new provider choice. The first-approval snapshot retains the exact order, result, both source decisions and outcomes. The selected source also has its own current title evidence. The normal import-completion, identity, source, identifier, required-field and publication checks remain in force.
7. Restart, rebuild and explicitly approved same-identity upgrades or source links keep that snapshot. An unchanged link cancellation restores the exact prior draft and choices. A different identity or changed unapproved source clears draft choices. Choosing another iTunes candidate clears its unapproved title decision; the old displayed proposal stays until explicit resolution, and cannot be approved against changed evidence.
8. Named refresh actions remain provider-specific. The separate [published title-priority action](#published-title-priority-refresh) can use current Settings with these saved reviewed identities. New text needs fresh evidence and consent. An artist-only refresh does not change title evidence. Same-identity links can refresh only after approval and publication of the new source. The first-approval order and decisions remain history, not a new refresh result.

All new controls are ordinary authenticated forms with cross-site request forgery (CSRF) protection. Evidence is escaped and errors link to labelled controls. No browser or screen-reader acceptance is claimed for these new controls. Content-use permission, deployment-network access, representative identity/credit coverage and player acceptance remain open. Other fields, providers, Chinese conversion, classical mapping and complete cross-provider refresh remain outside this slice.

### Source priority

**Settings → Which source wins** saves the complete source order in one protected request. The order must name every configured source once; otherwise the saved order is kept and shown with the error. Drag a source by the handle at the right of its row with a mouse, pen or touch. With a keyboard, focus the handle, press Space to pick the source up, the arrow keys to move it, then Space to drop it or Escape to cancel; Escape also cancels a pointer drag. Rows slide to their new places unless the system asks for reduced motion. Without JavaScript, a form below the list moves one source to a chosen position. If the server cannot be reached or the session has ended, the page restores the saved order and reports that it was not saved. Settings marks iTunes as available for requested lookups, MusicBrainz as a check, separate title review and bounded published-role preview, and other sources as not connected. Eligibility precedes priority: separate first-approval title, artist, genre and date reviews use the displayed order, and manual corrections stay first. An applicable Settings change requires a new explicit resolution. Published copies and saved approvals never change automatically.

A synthetic check found that earlier settings saves erased unrecognized fields. The corrected settings reader refuses unsupported or damaged saved records and preserves their bytes. Settings forms carry separate versions for processing settings and source order; stale submissions are refused. Preserve the database and its companion files if a record cannot be read. The earlier regression is `/var/folders/g9/1chy74390538p4nsnb7yc4xw0000gn/T/music-flow-itunes-combined-check-t22opm3a/settings-checkout-red.log`. Focused synthetic checks are recorded in `/tmp/music-flow-settings-review.uE0OHklK/REPORT.md`.

Synthetic browser checks covered Settings forms. Pointer drag still needs a browser check.

### Required Chinese-provider entry checks

QQ Music remains required for the first release. Review now supports consented, unapproved QQ Music candidate search only; see [the integration evidence and licence limits](QQ-MUSIC-PLAN.md). NetEase is deferred to a future release and is not connected. Public documentation alone does not establish access from the deployment network, correct-version matching, or permission to keep provider content in permanent tags and sidecars.

- [Tencent's music-service documentation](https://cloud.tencent.com/document/product/1081/67456) describes search, song details and lyrics in its device-panel interface. It requires login authorization for those operations. This is not a direct Go request contract. [QQ Music's user licence](https://y.qq.com/i/user_terms.html), effective 22 December 2025, restricts automated access without prior written permission. An applicable partner agreement may have different conditions; none has been verified for this project.
- [NetEase's official command-line tool](https://music.163.com/st/ncmcli) documents search and lyric retrieval. Its [tool instructions](https://github.com/NetEase/skills/blob/master/netease-music-cli/SKILL.md) describe application credentials and a login workflow. They do not establish a complete direct service contract for details and artwork. A [NetEase-hosted agreement](https://y.music.163.com/g/yida/36a81250504747a19283b29e4e9ff38c), effective 3 September 2025, restricts unauthorized third-party access and copying. Its applicability to an approved developer application is not established.
- The user chose the [music-tag-web](https://github.com/xhongc/music-tag-web) reference approach without provider outreach. The earlier reference-shaped searches returned no results. Later bounded library probes returned results from both providers; see [provider entry evidence](PROVIDER-ENTRY.md#required-chinese-providers). Neither provider is integrated or verified on the deployment network. The user's choice does not establish provider permission or rights for cached content, permanent tags, artwork or lyric files. Do not claim provider matching until representative checks pass.

## Publication, holds and recovery

Before touching published files, the service saves a journal of the old owned file set and the validated new set. First publication uses a no-replace rename. Replacement exchanges the validated file with the owned file, retaining the previous bytes in private staging. The new set is checked before obsolete owned extensions or lyric sidecars are retired. Retirement also records recoverable bytes in staging. Several file operations are **not** one atomic transaction.

An interrupted publication finishes before new publications start. While another job holds a pending journal without a live attempt, approved work stays queued, is not encoded and keeps its approval; work that publishes nothing continues. Overview and Songs show **New publications wait** with the reason and a link to the song to resolve.

Before saving a new publication journal and again before publishing, the worker checks other saved jobs for pending journals. Another live worker can finish before this worker repeats the checks. A saved journal without a live attempt, an ambiguous duplicate journal field, an unsafe NUL field name, an unreadable held job, or a changed hold whose job still has a `job-N-*` staging directory, blocks publication. When this evidence appears during processing, the current job enters Held and retains its staged files and any existing journal. Ambiguous root journal fields and unsafe field names retain their exact saved bytes. Recover or inspect the other job first; do not delete its evidence.

The worker checks its own saved source, active attempt and exact journal under a SQLite writer lock. It keeps that lock through publication and the completion save. A failed completion save leaves the committed journal for recovery. Synthetic tests changed the saved journal and source from a second connection before publication; the earlier code published despite all four changes, and the current code refused them. The current-checkout red result is `/var/folders/g9/1chy74390538p4nsnb7yc4xw0000gn/T/music-flow-current-journal-08uii1zc/test.log`; the combined candidate passed `/tmp/music-flow-wait-current-check.log`. A stalled filesystem operation can hold the store and database writer locks indefinitely. Cancellation cannot interrupt a kernel operation already in progress. Once publication starts, the worker does not use cancellation to abandon the protected transition. Stop external filesystem writers: the database lock does not prevent them from changing files.

A checked archive can also resolve a clean, unused journal when another saved journal blocks publication. Pause the worker and give separate consent. The service checks the current source, ownership, journal fields and staged arrangement. It keeps all files and the exact pre-action record. It refuses ambiguous fields, unsafe field names and current job records larger than 524,288 bytes. Under a database writer lock, it rechecks the target record, pause setting, other journals, held-record digests and classical authority before it archives. Synthetic concurrent-writer regressions and the combined archive, journal and queue checks passed in `/tmp/music-flow-archive-recovery-validation.whc7kZ/test.log`; scoped static analysis passed in `vet.log` there. Stop other filesystem writers during these checks.

Before publication or recovery, the worker checks the saved journal layout and compares its old files and external markers with current ownership. An empty replacement list or an ownership mismatch puts the job on hold and preserves the files. Recovery can resume a partially completed exchange after those checks. For new publications, the worker checks the staged file against the 512 MiB limit while hashing it, before saving the journal. An oversized stage stays private for inspection and leaves other jobs free to publish.

A restart resumes a saved journal by checking both staged and published integrity. It does not erase unknown files, accept an unrelated collision, overwrite an external edit or recreate an externally deleted owned file. Interrupted preparation can start again from the approved source. Source deletion never deletes listening copies.

A job with edition, recording or saved Chinese search evidence has a 524,288-byte stored-size limit. If its next update would exceed that limit, the service keeps the saved record and creates a separate hold. The hold also applies to protected evidence that this version cannot safely decode or preserve. Songs shows the reason. The worker skips the held record and can process other queued jobs. Some actions that need every saved record can remain unavailable when a record cannot be decoded.

The hold preserves the saved job and any journal. Duplicate root `Classical` or `Release` fields also cause a hold. This prevents a later value from hiding an accepted mapping or membership. Review and approval also refuse an ambiguous peer so it cannot hide a conflicting release position. A journal-free hold can permit unrelated work when the service can check its identity, journal and protected evidence. Mixed unsupported evidence or an oversized genre diagnostic can still block unrelated publication.

A damaged record is a saved song that the app cannot decode, that has the number of another song, or that names another file than its row. Review and Songs name it, and its own page says what is known. The app changes nothing in it, and the worker puts it on hold. No page and no action, scan or start uses it for the other song. While one exists, **Approve** refuses every song, because the app must know which songs belong to the same release. Review says this before you approve, with the path of the damaged song; the service log has the cause. Keep a copy of the database, then repair or replace the record. Other songs can be approved again as soon as the record is right.

To resolve a capacity hold when Songs is available, open **Songs > Review capacity hold**. Review the saved reason. Pause external file writers before checking the source and output. Keep them paused until any publication or recovery for this job finishes. Enter why release is safe and confirm consent. The service rechecks the exact hold under a database writer lock. It checks whether the next save fits and verifies current source and file integrity where it applies. History retains the saved reason, job digest and rationale. Release keeps the exact job, journal and files. Restart the service after release if the job was active.

A failed update can leave only a diagnostic. Review the original failure before granting consent. If release refuses or publication may have exchanged files, stop the service before offline inspection. Preserve the database and its `-wal` and `-shm` files together with private staging and output. Keep the saved record and hold intact. See [capacity hold resolution and limits](CAPACITY-HOLD-RESOLUTION.md).

A synthetic test reproduced the earlier defect: a job grew from 524,187 to 524,341 bytes when it saved a pending journal, and the next save and restart failed. The current hold was also tested with generated audio left in staging across restart. This does not prove recovery from a power loss or every publication interruption.

A saved job that no longer matches its hold, or a damaged hold record, stays held. Startup and the worker leave both records unchanged and continue with other jobs. Songs shows the job as On hold with this reason, and release is refused. Preserve the database for offline investigation. When the job also has a `job-N-*` staging directory, a publication may have started before the change, so new publications wait.

<a id="one-unusable-record"></a>
One unusable record does not stop the service. When startup or the worker cannot read a saved job, or its identifier or source path differs from its row, it holds only that record, keeps every byte and shows the reason on Songs. Review leaves it out. Discovery and other jobs continue; a scan can report the record as an error. New publications wait, because the record can hide an interrupted publication, and some actions that need every saved job are not available. Keep the database for investigation and do not edit identifiers to force recovery. When the saved bytes make each release impossible, the hold page offers no release and shows the two ways out. To continue publication, restore a verified backup or [start with a new database](#start-with-a-new-database).

During processing, **Held** is an explicit safety result, not a search for words in an error message or filename. It applies to source changes or disappearance, changed or missing owned files, collisions, unsafe paths, file-size limit violations, staged or backup integrity failures, prohibited identifiers and changes to encoded audio during copying or tagging. Ordinary technical failures, such as an unavailable staging directory or a failed tool or read, remain **Failed**, except for the single wrapped stale-handle cause within the [bounded automatic retry budget](#automatic-publication-retries). Both states keep saved approval, ownership and any pending journal. Shutdown interruption queues technical work for restart, but an explicit safety hold keeps its Held state and diagnostic even when shutdown cancels the context. Fix the reported cause before **Check and retry**; a missing or changed source cannot use a technical retry to bypass source review.

External changes cause a hold at startup, scanning, rebuild, metadata refresh or publication checks. There is no continuous output watcher. Stop other writers before using the managed library. Do not change parent directories or staging while the service runs. If a file changes during an atomic exchange, the changed bytes remain in staging and the job stops for review.

For a held track, you can restore the recorded files from your own backup and select Check and retry. A song with **Review capacity hold** does not have that action: open the hold to see its cause and what you can do. Alternatively, select **Check outputs** on the held row. The Outputs page shows each owned file as Unchanged, Changed, Missing or Cannot be retained, with short recorded and current content hashes, and the consequences of retaining. To retain, select **Retain current files**. The form sends back the state shown on the page. The service checks the files again and saves nothing if a file or the track changed after the page loaded. Retaining:

- keeps changed files in place and records their current content as the owned version, marked as retained external bytes;
- removes missing files from the owned set and does not create them again;
- does not change the approval, corrections, metadata, source or unrelated files;
- returns a skipped source to Skipped without queuing work. Otherwise, it returns the track to Published, or to Review when the current source version has no approval of its own. The job message and history name the changed and missing files.

Retain is refused while a publication journal is pending, when the owned files match the record (for example a collision or a source hold), and for a symbolic link, a directory, a file above 512 mebibytes or an unreadable file at an owned path. Startup, scans, Rebuild and publication check the retained state again, so a later change causes a new hold. A later explicit Rebuild replaces retained files with new copies from the approved source and creates missing files again; an unrelated file now at a missing path is a collision. The replaced or retired retained bytes stay in private staging and are never removed automatically. Copy them elsewhere before you clean staging.

A journal saved before identifier verification can hold a staged copy whose identifiers have no verification. Before publication continues, the service reads the staged audio, wherever an interrupted exchange left it, and holds the track if it holds an audio fingerprint tag or a recognized or explicitly designated identifier that is not verified, or a tag designated uncertain. For MP3, ambiguous release-track keys selected for output or a missing or changed approved release-track value also hold the journal. Identifier decisions can still be saved while the journal remains held. It reads the tags from a private copy in staging whose hash matches the journal, so a file exchanged at the path during the check cannot change the result; the copy is then removed. If no file matches the journal, the track is held as changed or missing. Nothing is rewritten, discarded or published further. Open **Identifiers** on the held row: when every identifier in the staged copy is verified and it holds no fingerprint tag, select Check and retry to finish publication. A staged fingerprint tag cannot be published. To omit a prohibited tag, first check whether the entire journal still has the unused arrangement described below. If that narrow action is refused, keep the hold, or stop the service and restore the complete state and output pair from a backup taken before that approval, as [Backup and restore](#backup-and-restore) describes. Never delete staging that a pending or archived journal needs.

Do not delete the database or journal to bypass a hold. A differing collision must be resolved outside the application without overwriting the unrelated file. A matching collision can use the checked adoption action above.

After the completed state is durable, successful jobs check known private staging files against saved hashes before removing them. A file that another process replaced after this check stays in staging, and the log names it. The removal uses the private name described in [private copies](#input-discovery) above. Keep other writers out of private staging. Retained external bytes and archived journal directories are excluded from cleanup. Failed stages and stages orphaned before a journal was saved remain private for inspection until a start or a later publication of the track removes them as superseded, as described below. There is no automatic age-based cleanup. Stop the service and inspect the database and file ownership before removing such files; never delete staging that a pending or archived journal needs.

<a id="superseded-stages"></a>
After startup recovery and before any worker starts, the service removes each superseded publication stage and logs its name and size. It does the same for one job after its publication succeeds. A stage is superseded only when it is a directory named `job-N-*` directly under `.staging`, job N is published with no pending journal (or it is active, and its new attempt has a verified copy of the same source), neither another job's pending journal nor an archived journal names it, and it holds only regular files of two kinds: `source.*` files whose SHA-256 equals the job's approved source hash, the same check that publication cleanup uses, and unfinished conversions of this service. Those have the exact names `clean.flac`, `partial.m4a` and `partial.mp3`, which a hard stop can leave. A conversion gets its `audio.*` name only when it is complete. An older version named its unfinished conversion `audio.m4a`, as a finished one. The service removes such a file only when job N is published, the file is an M4A without an index, which no complete M4A is, and each byte of its audio is also at the same place in the published copy, whose hash is checked. An unfinished `audio.mp3` of that version cannot be proven in this way: it stays, and Songs shows its folder. Any other entry keeps the whole folder: a subfolder, a symbolic link, retained external bytes, which keep their stage name (`audio.*`, `lyrics.*`) or an `obsolete-*` name, or any other file. One exception applies during a new attempt: a kill or a full disk can cut the copy of the source, so its hash differs. The service removes such a copy only when each of its bytes is also at the same place in the new, verified copy of the same track. An empty copy qualifies. Any other copy that differs from that hash or cannot be read keeps the folder, because it can be the only copy left. A database error keeps the folder and logs one line. Symbolic links are never followed, and a `job-N-*` symbolic link is left alone. Every file is checked before any file is removed. The check and the removal hold the job-state lock, so a publication cannot start between them. A failed removal is logged and does not stop startup. For a published job, the service first checks the original input file. When that file is missing, cannot be read or has another hash than the approved one, every folder of the job stays, and the end of a publication also keeps its own source copy. The published copy can be lossy, so the private copy can be the last whole one. The log names each folder that stays for this reason. Songs shows a folder with a source copy under **Private copies that no work uses**, with the note that the original is missing, not readable, refused or not checked by the last scan, or changed. The last two show after the next scan, and **Files that the scan refused or could not check** gives the reason of a refusal. To clean up, put the original back at its path. When the track is still published, the next start or the next publication of the track removes the folder. When a scan read other content in the meantime, the track is in Review: scan again, approve the track, and its publication removes the folder. A new attempt can still remove the folders of earlier attempts, because it has a new verified copy of the same source.

### Archive a held journal

**Archive held journal…** on a held job opens a separate preview. This is not rollback or proof that an exchange never happened. It checks only the arrangement observed now. Stop every other process that writes the source, library or staging files before preview and confirmation. Pause the worker in Settings and wait for active publication to finish. The application cannot exclude an external writer or detect earlier changes that were restored before a check.

The preview lists the complete old output and new stage sets, recorded hashes, external markers, private directory, exact effect and any refusal. The authenticated ordinary form requires request-forgery protection and the exact job revision. Confirmation repeats all checks under the job-state lock:

- The job must be Held with an active journal, with saved approval for the actual source bytes. No publication worker may be active; the worker must remain paused during the action.
- Owned files must equal the complete journal old set, including retained-external markers. Every old output and every new stage must match its recorded hash. Every new-only destination and every reserved `obsolete-N` backup path must be absent, where `N` is the old file's zero-based journal position.
- The layout must be one private staging directory with one supported audio stage and at most one lyric sidecar at the same filename stem. Repeated or uncertain paths, symbolic links, unreadable files, missing or changed files and collisions are refused. Equal old and new hashes at an overlapping path are refused: they cannot distinguish the sides of an exchange.
- There must be a saved lyric-policy conflict, an identifier or fingerprint problem in the hash-matched staged audio, or ambiguous MP3 release-track keys selected for output. A missing or changed approved MP3 release-track value is an identifier problem. The preview labels the actual reason. A lyric-policy conflict does not require an unrelated prohibited staged tag and does not claim that staged lyrics are complete. Without that conflict, tag inspection uses the existing private snapshot check. All source and file-set checks run again before saving for either reason.
- Any observed partial exchange, sidecar publication or obsolete-file retirement is refused. The action never changes exchanged output or restores a backup.

One database transaction inserts the complete raw pre-action job record, including its journal and all saved evidence, into `journal_archives`, with the job number, revision, staging directory, time and observed identifier or fingerprint issues. For a lyric-policy reason, there are no claimed prohibited keys; the archived approval keeps the conflict and History records the reason without lyric or evidence text. It then clears only active `Pending`, keeps the job Held and adds a history event and message. Approvals, corrections, identifier decisions, skips, ownership and earlier history stay. A database failure rolls back the archive, job and event together. No output, stage or archive file is moved, rewritten or deleted, and nothing is queued. The archive survives restart, is not deleted automatically and protects its directory from normal cleanup. There is no archive-removal action or archive-history page; the archive remains in the backed-up database with the files at their original paths.

```mermaid
flowchart TD
    A[Held identifier or lyric-policy journal] --> B[Pause worker and stop other writers]
    B --> C[Preview current complete unused arrangement]
    C --> D{Checks pass and consent given?}
    D -->|No| E[Keep journal and every file]
    D -->|Yes: repeat checks| F[Archive evidence and clear active journal in one transaction]
    F --> G[Keep Held; keep all files; queue nothing]
    G --> P[For a lyric-policy conflict: separate policy preview and confirmation]
    P --> H[Separate Check and retry]
    G -->|Identifier reason| H
    H --> I[Current source, ownership, approval and skip checks]
    I --> J[Fresh stage and normal validation before publication]
```

For a saved lyric-policy conflict, archive leaves the approval unchanged and publication still blocked. Separately preview and confirm the saved lyric policy before retrying. To create a new listening copy, separately select **Check and retry**, then resume the worker when ready. Retry rechecks the current source and owned output, preserves an explicit skip and uses the saved approval without a provider refresh. It creates a different staging directory and applies the current identifier decisions through the existing tag, audio and publication validation. It does not reuse or clean the archived stage. A later validated replacement may change the owned library files; their archived journal is evidence, not a backup of those old output bytes.

Keep archived staging directories permanently with the database. Their files can still contain the prohibited tags; they remain private, outside the listening library. There is no automatic rollback, retagging, staging deletion or backup restoration in this action. Do not run an older application version against these records.

### Backup and restore

Do not open the active database from the host or another operating system. SQLite write-ahead logging requires all database processes to share the same host and shared memory ([SQLite documentation](https://sqlite.org/wal.html)). In an OrbStack synthetic test, a host `sqlite3` query followed by a container write lost a previously committed value in one forced-stop run and two graceful-stop runs. Three forced-stop controls without a host query retained it; see `/tmp/music-flow-sqlite-persistence.dpA5wJoW/REPORT.md`. These tests do not establish production behavior. Stop the service before inspecting or copying its database. Keep the database and its `-wal` and `-shm` files together. Do not remove either companion file to force recovery.

Stop the local service cleanly with `docker --context desktop-linux stop music-flow-test`. Copy the whole state volume and output volume together, including staging and all SQLite companion files. Keep the source files and password separately. Restore the complete pair while the service is stopped, preserve ownership for user `10001`, then start one instance with the same roots. Do not restore the database alone over newer output. There is no online backup endpoint or production recovery procedure in this milestone.

## Automatic classification proposal

Before first approval, complete the independent MusicBrainz identity review and the exact iTunes edition review. The edition review requires a complete, separately supported track inventory. Select **Look up MusicBrainz release for classification** in Review. This sends the release identifier in a separate request.

The action retains the MusicBrainz release response and the exact iTunes collection response. A Classical proposal requires Classical on the collection wrapper and every track, a positive Classical genre on the MusicBrainz release or release group, no other unsupported genre and no release-group secondary type. Score and crossover markers in the release, group, collection or track titles refuse the proposal. Missing fields, incomplete tracks and conflicting evidence remain uncertain. The saved proposal identifies both sources and their response hashes. It does not approve tags or processing.

The normal classification acceptance and individual composer-mapping gates remain separate. The source, identity and edition must still agree at acceptance and final approval. This conservative path can miss valid classical editions. It cannot detect a film score or crossover when both catalogues omit all contrary evidence. No live-media, browser or player acceptance is claimed.

## Manual classification draft

Manual classification is available only in Review before first approval or after an explicit different-recording/edition decision, with no pending work.

1. Separately review the current source's exact MusicBrainz identity through the existing title review. Its written identity/original-title evidence and consent must be current. A manual or iTunes title can still win. Imported genre/composer text, equal names, candidates and old approvals are not authority.
2. Select **Classical**, **Non-classical** or **Uncertain**. Enter a written catalogue reference for the exact release and separate reasoning. Each text requires 1–2000 bytes after surrounding whitespace removal. No reference is fetched or automatically verified.
3. Select **Save classification draft unapproved** to record separate draft consent. The action rechecks revision, actual source bytes, exact reviewed identity, complete structure, positions, known duration and available contradictions. It saves only the draft and generic History, in one transaction. It preserves other decisions and earlier approval/output. No provider, metadata, tag, artist, file or queue changes occur.
4. Read the saved result and exact source/identity/evidence. Core edits, optional-tag controls, profile and other submitted evidence stay unsaved in the returned ordinary form; leaving or reloading can lose them. Stale or malformed repeated inputs stay escaped and read-only rather than move to a newer review. A saved action advances the review revision and invalidates an earlier complete initial review or actionable relationship preview.
5. Read the saved classification and evidence. For a definite result that this review can approve, select **Accept saved classification at individual approval** to record separate consent. Review shows why the action is unavailable: Classical needs a possible mapping of its own (first approval, accepted release composer authority, exact position); Non-classical is refused when the release has accepted composer authority. To replace the evidence or use Reviewed initial library, select **Discard classification draft** first.
6. Complete the normal individual approval. It rechecks the actual source and exact identity. Classical also requires this track's independently reviewed mapping from accepted release composer authority. Non-classical conflicts with a classical mapping. Uncertain stays blocked until explicit discard and review. The accepted result, evidence, consent times and final approval save together. The approval message identifies the accepted result and any earlier classification removed by a different-identity approval. Each catalogue reference in that message is limited to 600 bytes. History clips long messages after 4,096 bytes and adds a truncation marker. It omits the earlier reasoning. Automation never accepts a classification.

```mermaid
flowchart LR
    A[Separate current-source identity review] --> B[Manual classification draft]
    B -->|Definite result| C[Separate consent to accept saved evidence]
    C --> D[Individual approval and mapping checks]
    D --> E[Accepted classification kept on rebuild]
    B -->|Explicit discard| F[Ordinary individual or initial-library review]
```

Restart keeps a current draft. A changed source, identity decision, replacement MusicBrainz title consent or Skip clears it, without changing previous approval/output. Returning from Skip does not restore it. Linking removes it from active review and retains it only in the exact prior review. Permitted cancellation restores it with that review; any later saved decision closes the cancellation window. Failed actions and transaction rollback do not remove it. A draft never supplies accepted release values or another member's classification authority.

Ordinary rebuild keeps the accepted snapshot unchanged, without a provider lookup. The snapshot is a record and changes no tags. Its source path, hash and exact identity identify the original decision after a same-identity link. An eligible different-identity approval replaces or clears that snapshot. The [release composer review](#human-release-composer-review) controls edition authority independently. Refresh of accepted classifications remains open. Catalogue labels and composer credits alone cannot resolve a mixed release or film score. See the [catalogue sources and policy limits](DELIVERY-PLAN.md).

## Checks

The Go test coverage and other acceptance evidence are in [MILESTONES.md](MILESTONES.md#acceptance-evidence).

For a machine without Go or audio tools, run the tests inside the pinned Go image from the repository root, because the command mounts `$PWD`. `--rm` removes the temporary container; `--workdir` selects the project directory; `sh -ec` stops on an error and executes the supplied command. Run the tests as a non-root user so permission regressions can exercise real file permissions. Capture the noisy package installation outside the repository.

```sh
log="$(mktemp)"
docker --context desktop-linux run --rm \
  --mount "type=bind,source=$PWD,target=/src" --workdir /src \
  golang:1.27.3-bookworm@sha256:972b4110ba0f47539a975c31e52c64765e1ff19f2d74469ae4a595c6676e80a5 \
  sh -ec 'apt-get update -qq && apt-get install -y --no-install-recommends ffmpeg=7:5.1.9-0+deb12u1 && runuser -u nobody -- env HOME=/tmp GOPATH=/tmp/go GOCACHE=/tmp/go-build sh -ec "go test ./... && go vet ./..."' \
  >"$log" 2>&1
result=$?
if [ "$result" -eq 0 ]; then tail -n 20 "$log"; else tail -n 80 "$log"; fi
printf 'Check exit status: %s\n' "$result"
```

Here `-qq` reduces package-manager output; `-y` confirms the package installation; `--no-install-recommends` excludes optional packages; and `tail -n` limits displayed lines. `runuser -u nobody` runs the checks as the unprivileged `nobody` account. `GOPATH` and `GOCACHE` place downloaded modules and build data in temporary storage.

## Unapproved release layout

This is a layout prerequisite, not full classical evidence. On **Albums**, use **Use reviewed identity of…** for an associated member. The member must be in first-approval review or an explicitly different-identity review, with its current source's separate written MusicBrainz identity/title decision. Raw tags, a release group, an optional identifier check, an earlier approval and cached `TitleStructure` cannot supply full-release evidence. A genuine manual or iTunes title can still win; the separate MusicBrainz identity is required.

```mermaid
flowchart LR
  A[Separate current-source identity and explicit membership] --> B[Unchecked fresh-lookup consent]
  B --> C[Check exact members and source bytes]
  C --> D[Fresh paced release lookup]
  D --> E[Check observed positions and unchanged binding]
  E --> F[One release-owned unapproved preview]
  D --> G[Failure: keep earlier preview and show error]
  E --> G
```

The ordinary form carries an integrity token for the exact release, requesting member, complete reviewed identity, duration, membership, revisions, source paths, source versions and imported positions. A release-owned request number refuses repeated forms and late results. All member source bytes and the binding are checked before the request, after shared-slot and provider-pacing waits, before any transport retry and before saving the result. A changed identity, review, membership or source refuses the result. Applicable peer identities can also contradict the request: the existing current-source review validator supplies unapproved reviewed identities, the existing published relationship-identity validator supplies reviewed approved identities, and exact verified release identifiers apply only when the approval belongs to the current source. None supplies capture authority for the requesting member. Missing identities, raw tags and an earlier source's verification do not become mandatory peer approvals. Stop other source writers: hashing observes bytes and cannot exclude a later external write.

The existing documented release lookup is unchanged: `GET /ws/2/release/<release>?fmt=json&inc=recordings+artist-credits`. The existing MusicBrainz client supplies its contact agent, no redirects, the ten-second transport timeout, one transient retry and shared one-second pacing. The provider phase has a 25-second context, including the shared two-operation metadata limit. Source hashing is synchronous and cannot be interrupted by that context. Layout capture itself sends no recording, relationship, artwork or per-position requests. The separate position action below requires its own consent. Neither observation path reads or writes the title cache.

The [pinned upstream medium serializer](https://github.com/metabrainz/musicbrainz-server/blob/1bedfed82b794a23ced029d397da01f2bd4d4256/lib/MusicBrainz/Server/WebService/Serializer/JSON/2/Medium.pm#L9-L54), supplied during review, emits an explicit numeric `track-offset` when it emits tracks. Fresh layout capture therefore requires an explicit integer zero on every medium. Missing, null and nonzero offsets are refused on this path only; the existing title check and cache keep their decoding rules. Hand-written response bodies, independent of the application's encoder, test ordinary tracks, pregaps, data tracks, partial lists, empty media and missing/null/nonzero offsets through the fake provider. The parser also reads `data-track-count` and `data-track-offset`. Nonempty pregaps or data-track lists, nonzero data counts or offsets, incomplete observed positions and duplicate release-track identifiers are refused. Recording identifiers may repeat at distinct release-track positions.

Fresh requesting-track identity, observed positions/counts and known duration must agree with the separate review. This is not independent proof of the release's total number of media: a contiguous returned array and an agreeing earlier observed count cannot prove that a medium was not omitted. The pinned source describes intended upstream serialization, not the deployed service version, live response behavior, catalogue accuracy or complete credits. The offline probe uses the pinned Go 1.27.3 toolchain and checks the existing endpoint, query and contact agent. No live provider or upstream network request was made for these corrections.

Bounds apply before retention:

- At most 100 associated local members, 8,388,608 encoded member bytes in total and 524,288 bytes per member, checked before decoding their bodies. The audit read repeats the per-member byte guard even after a request fails.
- At most 100 observed media and 1,000 track positions across them, checked from raw response collections before full typed decoding. Repeated modeled release, medium, track and recording fields are refused first, including case variants recognized by Go's decoder. Track and recording guards run inside the bounded track visitor before full typed decoding. An earlier oversized collection or unsupported value cannot be hidden by a later field; separate incomplete recording objects cannot merge into apparently complete evidence. Data-track collections are refused before typed decoding when nonempty. Every medium must have a complete nonempty list with distinct positions, and release-track identifiers must be unique across all observed media.
- At most 4,194,304 response bytes through the existing transport. Existing identifier and text checks apply to the whole response.
- At most 1,048,576 encoded bytes for the complete saved record, including the earlier preview on failure. A count-valid release can still exceed this byte limit.
- The existing 131,072-byte request-body limit applies. Required fields must occur once; unknown fields, missing consent and repeated values are refused. A form submission must have an empty query string; mixed query/body fields are refused.

One `release_layouts` row per explicit local release retains the latest successful preview, current request number, attempt time and bounded failure. Its update and a generic requesting-member History event commit together. Start records an incomplete attempt before waiting; interruption therefore leaves an explicit warning beside the earlier preview. A failed save cannot erase the earlier preview. If the requesting member grows beyond its byte limit during transport, the failure-audit read refuses it without decoding its body; the durable request-start warning and earlier preview stay unchanged. If state or History cannot be written, the response reports the database failure; a new durable error cannot be promised then. No job body or revision changes. In particular, a saved complete initial review is neither approved nor rewritten by this observation.

Each saved position retains its disc, track, disc total, release-track identifier, recording identifier and title. The local member column means only that an explicitly associated file had that imported position at capture time. It is not verification of the local recording. A position with no associated member is reported explicitly; the capture does not scan for unassociated files, create missing-track jobs or infer import completion. The exact saved binding stays visible. Opening the page checks saved membership and revisions, not actual source bytes; the page states this. A fresh request repeats byte checks.

The layout page has no acceptance action. Separate per-position lookup consent can save the observations described below, but the preview cannot approve classification, establish composer or performer coverage, infer roles from track artists, change tags, approve sources or queue processing. Individual and reviewed initial-library approval retain all existing gates; initial-library processing requires explicit discard of every classification draft. Individual processing requires discard or separate acceptance consent. Full composer coverage, ordered complete composer identities and accepted release evidence require the separate [human review](#human-release-composer-review). Individual mapping requires separate principal-performer review. Conversion of releases with current approved members remains unsupported.

Focused synthetic tests cover complete and repeated-recording layouts, absent associated positions, unsupported representations, bounds, fresh cache bypass, stale forms and results during slot/pacing waits, source/member/identity changes, restart, failed writes, retained earlier previews, unchanged jobs and initial reviews, unchanged synthetic source/output, separate approval gates and protected ordinary forms. Browser, assistive-technology, player, live-provider, production and broader classical acceptance remain open. Main's final source review and full validation are separate.

### Position relationship observations

After a successful layout capture, select **Observe relationships** beside one exact position. The server selects the saved recording, including when there is no associated local member. The ordinary protected form accepts only the release, saved anchor member, position index, request binding and browser request token. It refuses unknown, repeated and mixed query/body fields. It accepts no arbitrary recording identifier. Opening the page sends no provider request and rereads no source bytes.

```mermaid
flowchart TD
  A[Complete current saved layout] --> B[Separate consent for one exact position]
  B --> C[Check capture, attempt, membership and source bytes]
  C --> D[Shared metadata slot and provider pacing]
  D --> E[Recheck before request and each retry]
  E --> F[Fresh recording relationships and exact returned identifier]
  F --> G[Validate bounded response and extract supported evidence]
  G --> H[Recheck bytes and generation; reread sibling observations]
  H --> I[Atomic release record and generic History]
  F --> J[Failure keeps earlier observation]
  G --> J
  H --> J
```

One request uses the existing fresh recording endpoint, `GET /ws/2/recording/<recording>?fmt=json&inc=artist-rels+work-rels+work-level-rels`. It uses the existing contact agent, redirect refusal, 4,194,304-byte response cap, ten-second transport timeout, one transient retry and shared pacing. Its 25-second context includes the two-operation metadata slot. Source hashing remains synchronous. The response identifier must equal the exact requested recording. There is no release lookup, automatic position loop, recording deduplication, classification or artist inference in this action.

The request binding covers the complete saved capture, its layout request number and time, exact anchor and tuple, source and membership evidence, position index and position attempt. Source bytes and the binding are checked at admission, after pacing, before each request or retry and before commit. Late successes and failures cannot overwrite a newer attempt. The final save rereads the release record to preserve results for other positions. A failed or incomplete latest layout makes earlier evidence visible but read-only. Successful layout recapture clears all position observations and attempts. Stop other source writers: these checks cannot exclude an external write after the last hash.

The shared recording-response guard runs before typed decoding. It refuses repeated modeled fields, including case variants, merged targets and hidden qualifiers. It permits at most 256 relationships in total across the recording and its directly related works. Deeper relationship lists, including artist relationship lists, are unsupported; general response nesting is limited to 16 levels. It refuses excess data rather than truncating it. Existing Composer, Conductor and Work extraction keeps supported, missing, unsupported and conflicting evidence and its exact qualifiers. These statuses describe the returned catalogue evidence, not complete real-world credits.

Position evidence and its separate observation time stay in the same `release_layouts` row. The unchanged 1,048,576-byte limit includes layout, all position observations, attempt times and errors. There is no guarantee that all 1,000 positions fit. A start or result that would overflow fails explicitly without deleting sibling evidence. The layout record and generic History event commit together, without job body or revision changes. Audit member and latest History text reads are bounded to 524,288 bytes before decoding or loading. If an audit or write fails, the durable request-start warning can remain incomplete; the response reports the refusal and earlier observations stay unchanged. Restart retains that state.

The page keeps catalogue positions, local imported-position observations and recording responses separate. It escapes provider text, shows failures and earlier evidence, and offers no role selection or accepted-identity label. A position without a local member creates no job. Repeated recordings at separate positions need separate consent and requests; results never transfer between them. Even observations for every position cannot establish full-release composer coverage, principal performers, release completeness or accepted identity. There is no classification, identity acceptance, tag change, job revision, initial-review change, approval or queue effect. These observations are never promoted to future jobs. Normal approval paths remain separate.

Focused offline checks and their limits are recorded in [acceptance evidence](MILESTONES.md#acceptance-evidence). No provider network or production data was used. Browser, assistive-technology, player, deployed-provider and production acceptance remain open.

## Human release composer review

From the layout page, select **Separate human composer review**. This is a release-owned human decision, not approval to process audio or write metadata. It requires **no current approved members**. It does not establish never-approved history. An accepted record remains immutable when membership, sources, jobs or later observations change.

1. Capture a complete supported layout with a separately reviewed current-source anchor. Unsupported pregaps, data tracks and incomplete layouts cannot be overridden. The catalogue's medium count and relationship results are observations, not proof of complete release material or real-world credits.
2. Select **Start or restart the unaccepted review from the current layout**. The saved snapshot retains exact edition, source identity, membership, position and observation evidence. Restart explicitly replaces only the unaccepted composer draft. It cannot replace an accepted record.
3. Review every captured position, including positions with no local file and separate positions for a repeated recording. Enter one composer per line: `stable identity | exact credited name | identity and name evidence`. Use a documented person identity, not the name as a key. Distinct people with equal names stay separate. Also document the exact-edition material and why its credits are complete at this position. Ordinary browser multiline text is supported, including CRLF, which means carriage return followed by line feed. Written material and assessment text are retained without line-ending conversion.
4. After all positions are saved, select every distinct composer identity in the separate shared list. Choose the exact shared name and rank yourself. Document why each differing credited name refers to that identity. The service never infers identity or shared order from names, track order or provider order. Changing position credits or their evidence clears the shared list and classification/completeness assessment. Changing the shared list clears that assessment. Review the dependent decisions again; earlier consent cannot cover new evidence.
5. Save the separate exact-edition reference, independent complete inventory assessment, all-position composer coverage, classification and classification reasoning. Composer availability alone cannot establish Classical classification. Non-classical and Uncertain remain drafts.
6. Review the saved revision and confirm its classification. Select the saved classification again, then **Accept the exact saved composer authority**. This one action accepts the classification with its completeness, and the composer identities, names, reconciliation and shared order. Acceptance records the time and the exact saved evidence. It changes only `release_composers` and an atomic generic History event for the anchor member.

```mermaid
flowchart TD
    A[Current reviewed identity and supported layout] --> B[Start unaccepted release review]
    B --> C[Review every position against release material]
    C --> D[Select shared identities, names and order]
    D --> E[Save separate classification and completeness assessment]
    E --> F[Two independent final consents for the exact revision]
    F --> G[Immutable historical composer record and atomic History]
    C -->|Position evidence changes| D
    G --> H[No metadata, job, file or queue change]
```

Each mutation rechecks actual source bytes, current membership, member revisions, anchor identity and the exact saved layout, observations and composer revision under the store lock. A stale form cannot overwrite another review. A fresh form cannot accept a stale layout snapshot: recapture where needed, then explicitly restart the unaccepted review. Stop other source writers. These checks observe current bytes and cannot prove that no external write occurs after the check.

The composer record has a 1,048,576-byte encoded limit, including its retained layout. Limits are 1,000 positions, 32 composers per position and 256 shared identities. Identities use at most 256 bytes; names use at most 512 bytes; each evidence or assessment field uses at most 2,000 bytes. A position composer input uses at most 32 lines and 32,768 bytes. The whole ordinary form uses at most 65,536 bytes. These are byte limits, not character counts. Not every maximum-size combination fits.

Composer records and all saved layouts used by these actions are bounded before typed decoding. The checks reject duplicate fields under Unicode case matching, integer position-key aliases, excessive collections and excessive nesting. Position keys use canonical integers from 0 through 999. Qualifier map keys remain exact, case-sensitive strings. Current-member and latest History reads retain their existing byte limits. The exact encoded result is checked before saving. Overflow or a record/History write failure leaves the earlier saved review and History unchanged.

Opening the page makes no provider request and does not read source bytes. An unreadable or oversized current layout does not hide a readable accepted historical record. The page shows the specific failure, keeps historical evidence read-only, and retains rejected form fields as escaped text. Authentication, request protection, exact single known fields and body-only submissions apply. Rejected consent is not copied into new controls.

Acceptance does not change source identity verification, per-track classification or relationship drafts, saved initial reviews, tags, approvals, output or queue state. No later job automatically inherits source approval from this record. Individual performer selection and mapping now use the separate action below. Initial-library processing permits only an existing independently reviewed first-approval mapping draft. It never supplies a missing identity, principal choice or consent. Accepted mappings remain excluded. Broader automatic classification, conversion of releases with current approved members, browser and assistive-technology checks, real media, live provider, player and deployment acceptance remain open.

## Individual classical mapping

This is an individual first-approval action, not automatic classification or a bulk import action. It uses the immutable accepted Classical composer record. Acceptance alone never approves audio.

```mermaid
flowchart TD
    A[Immutable accepted edition composers] --> C[Job-local mapping review]
    B[This source's separately reviewed exact tuple] --> C
    C --> D[Explicit typed ordered principals and original-credit evidence]
    D --> E[Separate performer and mapping consents]
    E --> F[Unapproved mapping draft only]
    F --> G[Independent identity, completed-import, profile and processing approval]
    G --> H[Atomic accepted snapshot and queue]
    H --> I[Existing private staging, validation and publication]
```

1. Accept complete composer authority through the release review above. It must cover every supported position, not just imported tracks.
2. In each track's Review, separately review its current-source MusicBrainz release, release-track and recording tuple with original-title evidence. The title winner can still be manual or another eligible provider. A catalogue observation, classification draft, optional identifier choice or another member's approval is not this identity review.
3. Open **Review individual classical mapping**. Check the exact immutable authority revision, shared composer order and this job's exact position. The accepted record is checked by version, integrity and position, not by its old mutable layout or member revisions. Later members can use the same edition authority only after their own identity review.
4. Enter one principal per line, in output order: `performer` or `ensemble` | stable identity | exact credited name | written original-credit evidence. The stable identity must be unique in the list. Names do not establish identity. Pipe characters separate fields. There is no inference from composer, conductor or provider artist order. The input limit is 64 lines and 32,768 bytes; identity, name and evidence limits are 256, 512 and 2,000 bytes. These are byte limits, not character counts.
5. Give separate, initially unchecked principal-credit and mapping consents. This saves only a source-bound draft and History. No source file, approved metadata or queue changes. A later replacement needs both consents again. Rejected fields remain escaped text separate from new controls; rejected consent is not restored.
6. Return to Review. Mapped proposals are labelled **Classical mapping — unapproved**, even when imported or provider text is equal. A separate manual edit keeps its own label. `ALBUMARTIST` contains exact accepted shared composer names in their explicit order. `ARTIST` contains exact ordered principal names. `COMPOSER` contains exact composers for the reviewed release-track position. No other tag is mapped. Mapping changes a metadata copy, never imported metadata or source bytes.
7. Complete the normal independent identity, completed-import, identifier, output-profile and processing review. A saved manual classification draft requires explicit discard or separate consent to accept the saved Classical result with this mapping. Final approval rechecks the actual source, separate identity, accepted authority and conflicting decisions, then atomically saves the accepted snapshot, approval, queue and History. The worker uses existing encoding, audio-integrity, tag read-back, ownership and safe-publication checks.

For initial-library processing, save the complete review after the separate mapping draft. The preview shows frozen principal roles, identities, names, order, evidence, release authority and both mapping consents as proposed, not accepted for processing. It retains exact Before/After job snapshots. Only the newly generated processing acceptance time is zero in the proposed snapshot; all prior consent times remain exact. Final apply rechecks the exact snapshots and complete proposed group, then stamps private final mapping copies before transaction-local exact saved-byte checks. It never changes frozen pointers. The processing time uses whole-second Coordinated Universal Time (UTC) precision: it identifies the second containing final apply, not the exact commit instant or ordering relative to subsecond consents. Preview/display size projections use the same fixed-width time representation but save no acceptance. Jobs, queues, History and preview consumption still commit or roll back together. An older preview without composer bindings must be recreated; opening it cannot silently add authority. No provider request is added.

Mapping refuses duplicate outgoing names, surrounding whitespace or control characters, invalid text, exact-key aliases/collisions, conflicting manual/provider/release choices and mapped-field identifier or uncertain designations. An explicit manual, provider, relationship or release-field choice blocks mapping save and final approval even when its text is equal. Equal text does not replace its authority or evidence. Refusal keeps both decisions unchanged; resolve the competing choice separately before mapping. This slice adds no general conflict-resolution action. Each outgoing tag can hold at most 64 values. A composer authority with more than 64 shared identities can remain accepted historical evidence, but cannot be mapped by this slice. Distinct people with equal exact names stay distinct in that evidence; mapping refuses their unrepresentable shared name list rather than merge, rename or discard them.

Encoded request limits account for percent encoding, which can use three bytes per input byte. `/review/classical` permits 102,400 encoded bytes: three times the 32,768-byte principal limit plus 4,096 bytes for its other exact controls. The main approval form permits 328,436 encoded bytes: its previous 131,072-byte allowance plus two mapped core fields, each with 64 names of up to 512 bytes and two-byte browser line separators, all percent encoded. This limit applies to `/approve` and every button that submits the same complete form: `/review/lookup`, `/review/select`, `/review/musicbrainz`, `/review/title`, `/review/itunes-title`, `/review/itunes-artist`, `/review/resolve-titles`, `/review/recordings/artists`, `/review/artists/resolve`, `/review/acoustid`, `/review/lyrics`, `/review/release-values`, `/review/relationships`, `/review/classification`, `/review/instrumental` and `/review/initial`. These actions still require their own consent and eligibility checks; the larger request limit grants no processing permission. Decoded credit and name limits stay unchanged. Only mapped artist fields get a larger editable text-area limit. Independent request caps stay unchanged, including 65,536 bytes for `/release/composers` and 131,072 bytes for `/review/identity` and `/settings`. The separate `/review/classical` form keeps its own 102,400-byte cap.

| Action | Mapping protection |
| --- | --- |
| First approval or later member | Mapping is required even when no draft exists. Each source needs its own exact identity review. |
| Initial preparation, preview or application | Permit existing independently reviewed first-approval mapping drafts only. Keep classification and all ordinary processing gates. Freeze exact composer-record presence, acceptance, revision and integrity separately from job revisions. Refuse changed authority, including later acceptance, without changing any selected job or consuming the preview. |
| Title or album correction | Keep the existing independent action. A changed mapped artist or album artist is refused. |
| Provider or relationship refresh | Keep unrelated title, work and conductor rules. Do not offer mapped artist/composer replacement; the transaction check also refuses a forged application. |
| Identifier and optional-tag review | Keep independent identifier rules. A decision that would remove or reinterpret a mapped field is refused. |
| Skip, cancel and return to Review | Keep accepted protection. Skip clears an unapproved mapping draft but cannot remove the release requirement. |
| Changed unapproved source | Clear the source-bound mapping draft. Keep accepted-release protection and require this source's new identity review. |
| Same-identity rebuild or upgrade | Keep the immutable accepted snapshot. A changed source still needs normal explicit same-identity and completed-import approval. No metadata refresh is implied. |
| Same-identity source link | Transfer accepted protection with membership and output ownership, but not approval of the new source. Exact permitted cancellation restores the earlier protection and the new job's prior review. |
| Membership removal or different identity | Refuse unsupported conversion instead of dropping accepted protection. Published conversion is not implemented. |
| Retry and journal recovery | Check accepted authority and the protected saved values. Read the exact mapped values from hash-matched private staged audio before publication, and recheck the actual approved source before a file move. A mismatch keeps files and the journal; never rewrite staged evidence to force recovery. |

Limitations: no broader automatic classification, performer discovery, role inference, name conversion, general credit editor, accepted-authority revision, published conversion, different-identity replacement or automatic initial-library mapping. Mapping does not prove catalogue accuracy or complete real-world credits; the human release-material review supplies that evidence. It does not make an old journal valid by changing metadata. The existing archive action retains its bounded identifier/lyric reasons and unused-arrangement checks; a classical-only mismatch has no new automatic archive action. Other filesystem writers must stay stopped. No live provider, real-media, browser or assistive-technology, player, production-filesystem, migration or deployment acceptance is claimed.

## Unapproved recording identity draft

This optional Review action records no processing permission.
Ordinary approval and reviewed-initial-library approval revalidate a saved draft before promoting its exact identity evidence.
A stale or invalid saved draft refuses approval until review or explicit discard.
Without a draft, the existing manual approval path stays unchanged.
See [complete binding, lifecycle and limits](RECORDING-IDENTITY.md).

1. Select one saved MusicBrainz recording explicitly.
2. Inspect a bare release identifier separately.
3. Choose one actual saved release-track occurrence that references the selected recording.
4. Enter independent source recording, performance and position evidence.
5. Give its separate recording consent.
6. Cite actual material for the exact edition.
7. Explain its complete inventory independently of the observed provider array.
8. Give separate edition and inventory consent.
9. Select **Save recording identity draft unapproved**.
10. Read the exact saved source, tuple, position, durations, evidence and consent times.

The application fetches no address from written evidence and cannot verify its truth.
Observed media alone do not establish a complete physical-edition inventory.
The exact chosen release-track and source durations must be known and within 3 seconds, inclusive.
Older observations without release-track durations remain readable but require fresh inspection before drafting.
Each evidence field permits 1 to 2,000 bytes; exact saved text can include line breaks.

Save and discard also save valid current core edits unapproved.
They change no tags, approved metadata, identifier verification, membership, ownership, files or queue.
They check the current source bytes and existing owned output.
Written evidence and separate consent times commit with the job and generic History, or not at all.
The existing 131,072-byte selected-recording path and 524,288-byte projected job limits include this evidence.
Initial-library limits do not increase.

**Discard unapproved recording identity draft** discards it.
Replacement requires explicit discard first.
A changed source, identity decision, Skip, new accepted search list, reselection or new inspection attempt also clears this draft.
A failed new inspection retains older observations without restoring their draft authority.
A failed or empty search retains the exact earlier draft only with its unchanged selected list and inspection binding.
Restart and permitted exact link cancellation preserve or restore it under the existing checks.

Other buttons never consume these identity choices or consents.
Stale, repeated or differently bound fields stay escaped and read-only.
A successful separate Review action can show pending identity fields read-only with a continuation link instead of redirecting immediately.
Continuing can lose unsaved fields; it does not save identity consent.
The new endpoint `/review/recordings/identity` keeps the same 328,436-byte main-form request limit as recording selection and inspection.
Request tokens, authenticated sessions, origin checks, singleton fields and body-only action submissions remain required.

VERIFIED: Focused offline synthetic tests and scoped static analysis passed in `music-flow-check:dev` with pinned Go 1.27.3.
Checkout and dependency-cache mounts were read-only; network access and image pulls were disabled.
NOT CHECKED: Browser, screen-reader, scripts-disabled, physical-device, real-edition, live-provider, player and production acceptance for these controls.
Identity promotion follows the separate rules below. Automatic catalogue matching can gather evidence before manual review. Future-import approval still needs the automatic-intake policy.


## Recording identity promotion

1. Save the independently evidenced draft described above.
2. Check the proposed identity separately from outgoing metadata and identifier decisions.
3. Complete ordinary approval, or save the complete review for a frozen initial selection.
4. Give the separate processing consent only after checking the exact saved evidence.

Both paths use `constructApproval` and repeat current-source, decision, duration, position, contradiction and owned-output checks.
Invalid drafts refuse approval rather than disappear or fall back to manual approval.
Explicit discard remains separate.
Promotion retains exact notes, both original consent times, the selected recording and the complete successful inspection outside the cleared search path.
It creates no identifier tag and grants no title, artist, original-credit, relationship or classical permission.

| Later operation | Identity rule |
| --- | --- |
| Same-identity upgrade, rebuild or source link | Keep original evidence source/version. A new source still needs its own completed-import and processing approval. |
| Different-identity approval | Clear earlier identity authority; promote only a valid new draft. Keep existing release-removal behavior. |
| Association, identifier decision or release correction | Compare accepted identity with separately verified tags and every associated approved member. |
| Link cancellation | Recheck the restored release with its original accepted identity and restore the exact prior unapproved review. |
| Initial preview or apply | Freeze complete evidence, preserve consent times and fresh folder checks, and refuse any changed source, decision, membership or preview. |
| Any failed write | Roll back approvals, identity, queue state, History and initial-preview consumption together. |

Complete accepted inventories constrain release identities, exact positions and totals even when outgoing tags omit identifiers or totals.
One release track belongs to one member; identical authority channels on that member count once.
The same recording can occur at distinct release tracks.
Unapproved peers supply no authority.

Existing 1,000-member, retained-path, job, aggregate, composer and preview limits do not increase.
Every projection counts the complete snapshot and refuses overflow without truncation.
No file changes before the existing validated publication path.
See [snapshot contents, tests and remaining gaps](RECORDING-IDENTITY.md#accepted-identity-snapshot).

## Conditional first-approval original title

Use this action only for a never-approved track with a separately saved recording identity draft.
Its exact saved release-track occurrence supplies the title, positions and duration, not the recording result's title.

| Step | Required action or result |
| --- | --- |
| Identity | Save the recording identity draft with its independent recording and complete edition-inventory evidence and separate consents. |
| Original title | Write independent original-title evidence, including the imported-edition title for instrumentals. |
| Consent | Select the separate unchecked conditional-title consent. |
| Save | Select **Save conditional original title unapproved**. This saves valid core edits against the earlier displayed proposal first. |
| Priority | Review the saved source order and title proposal. Manual corrections and iTunes priority stay first. |
| Processing | Give separate individual processing consent, or save a complete review and approve its exact reviewed initial-library selection. |

The title note permits 1 to 2,000 valid bytes and preserves internal line endings verbatim.
Surrounding whitespace and invalid text are refused, not trimmed.
The exact provider title must satisfy the existing title-text limits without surrounding whitespace.
Saving the choice sends no provider request and changes no approval, outgoing identifier, file or queue.
Other buttons never consume its consent.
Pending title text stays escaped and read-only; rejected consent never returns checked.

| Later event | Result |
| --- | --- |
| Identity discard, recording reselection or new inspection start | Retire the dependent title, including when inspection later fails. |
| Successful nonempty replacement search list | Retire selection and its dependent title. |
| Empty or failed search | Keep the earlier exact choice and original consent. Keep the latest search outcome separate. |
| Stale source order, observation or saved title resolution | Refuse processing until explicit review and resolution. Never infer a manual correction from unchanged old provider text. |
| Invalid nonwinning choice | Refuse both processing paths, even when iTunes or manual text wins. |
| Skip, source change or different identity | Remove current conditional authority. Keep earlier approved evidence separately where applicable. |
| Permitted source-link cancellation | Restore the exact prior choice, reference, evidence and consent time. |
| Same-identity rebuild | Reuse the saved title and its original independent evidence. |
| Same-identity source upgrade | Retain historical evidence without granting current-source lookup or processing permission. |

The existing per-observation, accepted-snapshot, projected-job and initial-library limits remain unchanged.
Capacity refusals retain complete evidence without truncation or limit increases.
Frozen initial details show proposed identity and conditional-title evidence separately from outgoing tags.
Final application reconstructs the exact selection and original timestamps before its single transaction.
A changed member or failed job, History or preview write rolls back the complete operation.

Published exact-source title-priority and relationship previews distinguish this saved-inspection origin from optional identifier checks.
Failed optional checks and recording searches remain visible independently of the successful inspection.
Shared title-identity, unapproved relationship, classification, release-layout and classical-mapping gates do not gain this authority.
See [the slice contract and exact validation](FIRST-TITLE-CHOICE.md).

## Published manual genre correction

Open **Correct genre** from a published Songs row.
Enter one exact descriptive value to replace the complete displayed canonical set.
Supply independent genre rationale, select the field, confirm unchanged recording/exact edition and consent to queue the replacement.
Genre never establishes classification or original music credits, including when its value is `Classical`.
Existing output remains until normal exact native tag read-back and validated replacement succeed.
See [integrity checks, refusals, evidence, lifecycle, offline validation and remaining gates](GENRE-CORRECTION.md).

## Media tool resource limits

`ffmpeg` and `ffprobe` start through `/usr/bin/prlimit` (util-linux 2.38.1-5+deb12u3, fixed by the pinned Debian base image), without a shell. `prlimit` sets the limits and then replaces itself with the tool, so the limits apply before the tool runs: no core dumps, and no written file over 1 GiB (`toolFileLimit` in `internal/flow/media.go`; sources are capped at 512 MiB). The existing 10-minute timeout and 8 KiB diagnostic capture are unchanged. `TestToolStartsWithResourceLimits` fails without the wrapper. Memory and CPU are not limited per process, because a per-process address-space limit can break FFmpeg threads; the deployment must set a container memory and CPU limit. That setting belongs to Server-Configs and is not verified here.
