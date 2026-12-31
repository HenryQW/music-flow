# Automatic intake and matching plan

Automatic intake supports dry runs and opt-in active approval. Active mode records each approval and its evidence with the queued job. See [investigating a wrong song](OPERATIONS.md#investigate-a-wrong-song).

## Goal

[PROPOSAL.md](PROPOSAL.md) requires one approval for the existing library, then automatic processing of existing and future imports.
Verified tracks publish independently. Problem tracks wait in Review with a stated reason.
Delivery stage 4 in [DELIVERY-PLAN.md](DELIVERY-PLAN.md) asks for the same outcome: "Verified completion and identity evidence support automation without changing originals."

## Current state

| Part | Today |
| --- | --- |
| Discovery and Lidarr receiver | Find supported files and create Review jobs. No approval, queue or provider request. |
| Completion | Manual approval requires confirmation of a completed import. Active intake rechecks the quiet source, edition files and Lidarr queue. |
| Identity | Manual review or automatic agreement between embedded identifiers, MusicBrainz inventory and independent audio evidence. |
| Evidence tools | Embedded identifier reads, MusicBrainz release inspection, AcoustID fingerprint check, duration measurement, provider priority. Manual evidence tools require an explicit request. Dry-run uses its own saved consent. |
| Approval | Individual approval and reviewed initial-library selection recheck source integrity, revisions, holds and journals. Initial-library selection can hash selected sources before taking the shared store lock. |

## The conflict this design must settle

Verified Lidarr constraints in [PROPOSAL.md](PROPOSAL.md#verified-lidarr-constraints) state three limits:

1. A `Download` notification is not proof of a complete release or of a stopped writer.
2. Lidarr-written release, release-track and recording tags come from Lidarr's own catalogue choice. A MusicBrainz lookup confirms that the tuple is consistent, not that the audio is that recording.
3. The Lidarr release selection can change after the event.

So automation needs a new, explicit evidence rule. The application cannot prove completion or edition without an administrator decision. The design below makes that decision one durable, reviewed policy instead of a per-track assertion.

## Intake flow

```mermaid
flowchart TD
  A[Discovery or Lidarr report creates Review job] --> B{Automation policy enabled?}
  B -- no --> R[Review, as today]
  B -- yes --> C[Completion check]
  C -- not yet --> W[Wait and recheck next pass]
  C -- failed --> R
  C -- passed --> D[Evidence collection: tags, duration, MusicBrainz, AcoustID]
  D --> E{Every eligibility rule passes?}
  E -- no --> R2[Review with the failed rule]
  E -- yes --> F[Automatic approval through the existing approval path]
  F --> G[Normal queue, validation and publication]
```

### 1. Automation policy (one approval)

- One saved policy record: enabled flag, output profile, evidence rule version and the administrator's consent text, with a revision.
- Settings shows the policy and links to its report. **Let the app approve songs** gives consent for the displayed revision and rules. Section 5 describes the recommended rollout.
- Disabling it stops new automatic approvals at once. Jobs already approved continue through the normal queue.
- A policy change applies only to evaluations after the change. History records the policy revision on every automatic approval.

### 2. Completion check (replaces the per-track confirmation for automatic approvals only)

A track is complete for automation only when every check passes:

| Check | Evidence |
| --- | --- |
| Quiet period | Source identity, size and modification/change times unchanged for the quiet period across two scan passes. |
| Release present | All tracks the release expects are present in the same folder. |
| No active Lidarr work | Lidarr queue, read through its API with GET requests only, shows no pending or importing item for the release. An API error or timeout fails the check. |

Any failure leaves the job in Review with the reason. Manual approval keeps the existing confirmation.

### 3. Identity eligibility

A track is eligible only when all rules pass. Any failure sends it to Review with the named rule.

| Rule | Pass condition |
| --- | --- |
| Embedded identifiers | Release, release-track and recording identifiers present, each a single value, no conflicting aliases. |
| Catalogue consistency | MusicBrainz release inspection finds the release-track at the tagged disc and track position, linked to the tagged recording. |
| Independent audio evidence | AcoustID returns the tagged recording at or above the score threshold. A competing recording at that score, missing evidence or a provider failure fails the rule. |
| Duration | Measured duration within 3 seconds of the MusicBrainz track length. |
| Core metadata | Title, track artist, album, album artist and position pass ordinary approval's field validation. Provider priority resolves these values without a conflict between eligible sources. |
| Edition | Every track of the Lidarr-tagged release is present, with positions and durations that match the MusicBrainz inventory. |
| Exclusions | No classical mapping need, no Chinese conversion choice, no edition hold, no output collision, no existing approval for another source version, no manual correction or skip on this source. |

The rule never invents an identifier and never overrides a saved manual decision.

### 4. Automatic approval

- Reuse the existing approval path with the evidence captured in this evaluation, bound to the exact source hash and job revision.
- The evaluation runs outside the lock. The approval revalidates source bytes, revision, holds, journals and policy revision under the writer lock, like manual approval.
- History records "automatic approval", the policy revision and each rule result.
- Optional metadata (artwork, lyrics, genre, date) follows existing priority; a missing value is a warning, not a block.

### 5. Existing library rollout

1. Enable the policy in **dry-run** mode. Each pass records what would happen for each Review job: approve, or Review with the failed rule.
2. The administrator reads the dry-run report and its counts.
3. One consent switches the policy to active. The same evaluation then approves eligible existing jobs in bounded batches, oldest first.

Slice 1 status (`internal/flow/automation_dry_run.go`). When the saved policy is `dry-run`, discovery starts a pass if one is not already running. Scan timing does not wait for the pass. Each pass evaluates up to 20 Review jobs, never-evaluated jobs first, under the metadata slot limit. It keeps the latest result, saved input revisions, and quiet-period witness for each job. It saves no job, history, queue, output, or source change. The authenticated page `GET /automation` shows historical outcomes and each rule result. It flags evaluations that lack saved input revisions or whose saved inputs changed. That includes priority changes and any change to a saved job, edition hold, composer record, or Lidarr report. A change to saved library evidence during a pass can stop that pass. Discovery can start another pass after the next scan.

A dry run reads each source file one time and keeps the hash in memory until the app stops. It reads a file again when its size, times or inode change, and each time while a process holds the file open for writing. Active mode keeps the hashes for one pass. Before that, each rule and each pass read every file of the album again, and a change of any saved job made the passes start over. A changed job still marks earlier results as stale, but the next pass needs no new read. A publication always reads its source in full.

The quiet period starts only after the file hash matches the last scan. Each job has a two-minute deadline. Each pass has a five-minute deadline. An unreadable job records a failure and rotates to the back. The Exclusions rule checks drafts, collection evidence, folder consistency, and conditions that require an administrator decision. A relationship preview or draft keeps the job in Review. Output collisions remain a publication check.

Slice 2 uses saved AcoustID results for the observed source version when available. If the other rules pass and no current result exists, the evaluator can send a fingerprint and duration to the configured AcoustID service. It uses the ordinary fingerprint tool on a private temporary copy outside the media roots. The evaluator checks the source again after policy admission and before dispatch, including retries. The client uses its shared pacing and cooldown. A process cache holds up to 20 successful results for one hour. The service discards the fingerprint after the request. A failed lookup or conflicting match keeps the job in Review.

The evaluator shares one Lidarr queue snapshot per discovery pass. A job that exhausts its own deadline leaves later jobs free to try. For a multi-page queue, both reads must return the same item IDs in the same order. A release waits if either read has a blocker. A queue item without album data can belong to any release, so it holds back each track. The rule then says that the item is unknown and names it, and does not say that it belongs to the release. When the file has no release group tag, the latest Lidarr receipt must record an observation with the current source hash.

The evaluator rechecks the policy before sending each request. Turning dry-run off can wait for an admitted request to reach response headers or time out. The current rules require renewed dry-run consent. Results remain available in pages of up to 1,000 jobs. The report labels counts that cover only the current page.

Rules version 6 also refuses a release date whose year is in the future. It requires renewed consent for dry-run and active mode.

Rules version 4 requires renewed dry-run consent. The consent describes MusicBrainz and Lidarr requests and the possible transfer of an AcoustID fingerprint and duration.

The folder check compares ordered album-artist values and includes skipped peers with a saved approval. A same-identity review can keep unchanged approved album values. The edition check rejects incomplete layouts and duplicate disc positions, track positions or release-track identifiers.

The pass reads group membership in pages. Each group can retain up to 200 relevant jobs and 8 MiB (mebibytes) of records. Skipped jobs without approval count only when a draft needs all linked peers. A record above 512 KiB (kibibytes) gets a separate bounded read for membership. If the evaluator cannot resolve a record within 16 MiB, it refuses to pass any group in that evaluation.

The evaluator also checks that the saved source path matches the job row before it uses the file or contacts a provider. Restarting dry-run under a new policy revision leaves earlier results visible as stale until a new evaluation.

### Approval construction before active mode

Dry-run builds the proposed approval on a private job copy after the other rules pass. It uses the reviewed core values, saved output profile, and observed catalogue and audio evidence. Any refusal becomes an Exclusions failure with its reason. A recorded `approve` is an observation of the inputs checked during that pass.

| Requirement | Implementation boundary |
| --- | --- |
| Group admission | Validate membership before filtering. Bound the membership read and the retained group separately. Resolve valid oversized records without dropping potential members. |
| Consistent evidence | Use one snapshot for edition inventory, matching peers and raw date evidence. Read legacy membership with the ordinary decoder. |
| Save guards | Share the read-only guards that can refuse an approval. Record corrections and approval only in the ordinary writer transaction. |
| Responsiveness | Use cancellable snapshot reads. Release the shared store lock and database connection before hashing files. |
| Report validity | Recheck source and ownership observations after the guards. Recheck the job, peer and source-priority revisions before saving a pass. |

The reviewed initial-library contract counts every saved job toward its 1,000-job limit, including unrelated and previously approved tracks. Preparation, preview creation and final consent can hash selected sources before taking the shared store lock. Approval reopens each source under the lock and checks its identity, size, modification time and change time before reusing the digest. Additional supplier checks and fallback reads can still hash under the lock. See the [initial-library operating limits](OPERATIONS.md#initial-library-capacity-and-offline-evidence).

Active mode uses the same approval constructor. One passing approval ends the pass because the saved library revision changes. The next scan starts a new pass.

### 6. Upgrades

A changed source on an approved track keeps the existing rule: it needs a new review. A person must review a previously approved track. Approved metadata reuse for same-edition upgrades stays as it is today.

### 7. Limits and load

- Provider requests use the existing pacing, cooldown and cache. Automatic evaluation never shortens a cooldown.
- At most a fixed number of evaluations per pass, so a large first pass cannot block Review or the worker.
- A provider outage keeps tracks waiting with a visible reason; it never approves without the rule.

## Tests (synthetic only)

- Each identity rule: one passing case and one failing case per rule, with the failing rule named in Review.
- Completion: source change during the quiet period, partial release, stale Lidarr evidence.
- Race: source, job revision, policy revision or hold changes between evaluation and approval refuse the approval.
- Dry-run changes no approval, queue or output.
- Disable stops new approvals; already queued work continues.
- Restart during an evaluation batch leaves no partial approval.

## Decisions

| Decision | Choice |
| --- | --- |
| Identity evidence | Embedded identifiers, MusicBrainz and AcoustID must agree. |
| Approval construction | Use ordinary construction and read-only guards on one captured group. Record any refusal under Exclusions. |
| Dry-run fingerprint | Use source-bound saved evidence first. Request a match only after the other rules pass under current consent. Keep lookup results in memory. |
| AcoustID key | Stored in 1Password by the administrator. Deployment mounts it through `MUSIC_FLOW_ACOUSTID_KEY_FILE`; tests use no real key. |
| Edition | Accept the Lidarr-tagged release when every track is present and matches the inventory. |
| Completion | Quiet period, complete release folder and an empty Lidarr queue for the release. Lidarr API key is a mounted file; the app sends GET requests only. Tests use a synthetic Lidarr server. |
| Thresholds | 10-minute quiet period over two scan passes; AcoustID score at least 0.90; duration within 3 seconds. |
| Chinese conversion choice (exclusion) | Any saved, previewed or requested choice excludes the job. Text with Han characters and no choice is kept unconverted, as manual approval keeps it ([PROPOSAL.md](PROPOSAL.md): "Without sufficient evidence, keep the text"). Reversible: a stricter Han-text exclusion would also exclude Japanese kanji. |
| Partial releases | Every track of the release must be present (edition rule). Then each passing track publishes independently; a failing track waits in Review with its rule named. This matches [PROPOSAL.md](PROPOSAL.md) Matching and review. |

Accepted risk: the Lidarr API key has full access to Lidarr. The administrator accepted this.
VERIFIED in pinned `v3.1.0.4875`: `src/Lidarr.Http/Authentication/ApiKeyAuthenticationHandler.cs` compares one configured `ApiKey` and grants a single `ApiKey` claim with no scope. The key is accepted from the `X-Api-Key` header or the `apikey` query (`AuthenticationBuilderExtensions.cs`). The app sends it only in the header, so it never appears in a URL or log.

Queue read (VERIFIED, `src/Lidarr.Api.V1/Queue/QueueController.cs`, `QueueResource.cs`): `GET /api/v1/queue` is paged and accepts `includeUnknownArtistItems` and `includeAlbum`. Each item has `albumId`, an optional `album` resource, `status`, `trackedDownloadState`, `outputPath` and `title`. The release-group identifier comes from `album.foreignAlbumId`. Rule: request `includeAlbum=true&includeUnknownArtistItems=true`, read every page within a size and page bound. The check fails when any item has no album, or has the release group of the track's release. An unknown-artist item can be the same import, so it blocks every release until it leaves the queue. The app sends GET requests only, but a compromised app could use the key for writes. The key is stored in 1Password with the `NAS` tag and mounted as a file at deployment.

## Live dry-run trial host

Checked on 2026-11-26 with `ssh nas` probes (temporary files in the administrator's home directory on `/volume1`, removed afterwards): the NAS runs DSM 7.4.1 on an Intel Celeron J4125 (x86_64) with Linux kernel 4.4.302, and `/volume1` and `/volume4` are btrfs.

| Kernel feature | NAS result | Effect |
| --- | --- | --- |
| `openat2` | `ENOSYS` | The service uses the component walk described in `docs/OPERATIONS.md`. |
| `renameat2` with `RENAME_NOREPLACE` | Works | First publication of a new file works. |
| `renameat2` with `RENAME_EXCHANGE` on btrfs | `EINVAL` | Older pending journals require exchange. New replacement journals support no-replace moves through private staging. A synthetic native test on the media volume verified replacement, restart after parking, and refusal of a collision. Active intake still requires separate approval. |

A local Linux x86-64 image built and started with a read-only synthetic source. The service created one Review job and preserved the source hash. `/healthz` returned 200, and `/review` and `/automation` redirected to sign-in.

Validation of the fallback (2026-11-26): two independent reviews found no P0 to P2 issue; the follow-up P3 findings are fixed. The full offline suite passed on the exact candidate (1,601 flow tests, web, command, vet), and the whole flow package also passed with `MUSIC_FLOW_TEST_OPEN_FALLBACK=1` before the final text-only fixes. An x86_64 image built and started offline with a synthetic file: `/healthz` returned 200, protected pages redirected to sign-in, and the source hash stayed unchanged. Not checked: a run on the NAS kernel itself, and whether the NAS Docker seccomp profile returns `ENOSYS` (walk) or `EPERM` (no start) for `openat2`.
