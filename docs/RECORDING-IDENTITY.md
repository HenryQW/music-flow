# Recording identity draft and reviewed approval

## Scope

A recording identity draft proposes one source recording on one exact edition and release-track position.
It remains UNAPPROVED until a separate processing approval revalidates and promotes its exact identity evidence.
The existing manual approval path stays unchanged when no draft exists.

| Decision | This slice |
| --- | --- |
| Source recording, performance and position | Require independent written evidence and separate unchecked consent. |
| Exact edition and complete inventory | Require an actual edition-material reference, independent inventory evidence and separate unchecked consent. |
| Processing approval | Both paths revalidate a saved draft and promote valid evidence atomically with approval, queue state and History. |
| Title, artist and original credits | Identity supplies no consent or provenance. A separate [conditional first-title choice](FIRST-TITLE-CHOICE.md) can review the exact saved occurrence. |
| Outgoing identifiers | No identifier is fabricated or verified. Missing imported identifiers are allowed. |
| Release membership | No membership is supplied or changed. Applicable verified peer identities can contradict the proposal. |
| External material | Evidence is written administrator attestation. The application fetches no evidence address and cannot verify its truth. |

Observed media alone cannot establish complete physical-edition inventory.
A complete provider array is not independent edition material.
The administrator must establish the actual edition inventory and explain how every observed position agrees.

```mermaid
flowchart TD
  A[Exact selected recording] --> B[Latest successful supported release inspection]
  B --> C[Explicit unselected release-track occurrence]
  C --> D[Source, duration, structure and contradiction checks]
  D --> E[Independent recording evidence and consent]
  D --> F[Actual edition material and inventory evidence with separate consent]
  E --> G[Atomic UNAPPROVED draft, core edits and generic History]
  F --> G
  G --> H[Ordinary approval revalidation]
  G --> I[Frozen reviewed-initial-library proposal]
  I --> L[Separate final processing consent and revalidation]
  H --> M[Atomic accepted identity, approval, queue and History]
  L --> M
  G --> J[Explicit consented discard]
  J --> K[Existing separate manual approval remains available]
```

## Binding and eligibility

| Check | Rule |
| --- | --- |
| Review | First approval or explicitly different-identity Review, with the exact current revision and no pending work. |
| Source | Bind the actual current source path, hash and measured duration. Recheck unscanned bytes before saving or discarding. |
| Observation | Bind the exact retained selected list, saved recording, selection time, successful inspection number/time and complete supported layout. |
| Latest attempt | Failed, incomplete or superseded inspections cannot authorize a draft. Earlier retained observations remain observation only. |
| Choice | Accept one actual server-saved release-track identifier whose recording equals the selected recording. Repeated occurrences stay separate. |
| Structure | Require complete supported observed positions and totals, unique release-track identifiers and no repeated position. |
| Duration | Retain exact supplied release-track milliseconds in the recording-specific observation. Require positive source and chosen-track durations within 3 seconds, inclusive. |
| Older observations | Keep them readable. Missing release-track duration requires fresh inspection; search duration cannot substitute. |
| Position | Reviewed positions must agree. Nonempty imported positions and known totals cannot conflict. |
| Contradictions | Check imported identifier aliases, applicable current MusicBrainz checks, separately reviewed title identity, fingerprint evidence and verified release peers. |
| Earlier approval | Keep approved evidence and output separate. Different identity never inherits its authority. |
| Output | Check existing owned output before saving or discarding. Never edit source or output files. |

The binding uses a content hash for snapshot identity, not authentication.
It excludes the latest search-attempt number and the mutable job revision.
The request separately checks the exact current revision.
This preserves the exact original consent through a retained empty search or permitted link cancellation without transferring it to another observation.

## Persistence, lifecycle and limits

Save and discard commit valid current core edits, the draft change and generic History in one transaction.
A failed job or History write leaves the durable state unchanged.
Evidence retains exact text, source version, chosen tuple, observed position, source/track durations and independent consent times.
History contains the action, not the written evidence.
Explicit discard is required before replacement.

| Event | Draft behavior |
| --- | --- |
| Restart or unrelated saved core edits | Retain the exact draft. Revalidate it against effective outgoing values at approval. |
| Failed or empty search retaining the selected list | Retain its original binding and consent. No new authority is created. |
| New accepted nonempty search list | Clear the selection and nested draft. |
| Explicit reselection | Clear the earlier inspection and draft, even for the same recording. |
| New valid inspection attempt | Clear the draft before provider admission, including when the attempt later fails. |
| Changed scanned source, identity decision or Skip | Clear the nested recording path and draft. |
| Source link | Keep the exact prior draft in the existing link-cancellation snapshot; do not give the linked approval its authority. |
| Permitted link cancellation | Restore the exact prior recording path and draft. Existing source/output and revision checks remain required. |

Keep the existing 131,072-byte encoded selected-recording path and 524,288-byte projected job limits.
These include the observation, per-track durations, binding and all evidence.
Each written field permits 1 to 2,000 bytes of valid text, with nonempty content after whitespace removal.
Refuse overflow without truncation, limit increases or removal of unrelated decisions.
Initial-library aggregate, per-record and frozen-preview limits remain unchanged.
Saving a draft invalidates a complete initial review and makes an earlier frozen selection unusable.

## Ordinary forms

The exact occurrence select starts empty.
Recording consent, edition/inventory consent and discard consent are separate and initially unchecked.
Other Review buttons never save these choices or consume their consent.
Saving or discarding changes no approved metadata, ownership, membership, files or queue.

Authentication, body request tokens, origin checks, singleton fields and body-only action submission remain required.
Malformed-query refusals preserve only valid bounded body fields after authentication, without exposing request tokens.
Malformed bodies and oversized requests retain their existing plain-text refusal.

Rejected evidence remains escaped and visible.
Current bound single values can return to editable controls, but consent never returns checked.
Stale, repeated or differently bound values remain read-only.
A replaced observation cannot inherit an unsaved identity choice.
When another successful Review action normally redirects, nonempty pending identity fields keep a read-only response with an explicit continuation link.
Continuing can lose those unsaved fields; nothing saves them as identity consent.

## Earlier draft-only validation

VERIFIED: Focused synthetic identity tests passed in both flow and web packages.
They cover missing identifiers, independent evidence, separate consent, exact durations and positions, stale observations, rollback, approval blocks, lifecycle, capacity and protected forms.
Synthetic transport fixtures replace providers; the new save/discard and refusal checks make no provider requests.

VERIFIED: Related recording search/inspection, selected initial-library, link-cancellation and session regressions passed.
The combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
The checks used local `music-flow-check:dev`, pinned Go 1.27.3, no network, no image pull and read-only checkout/cache mounts.
Focused recording and duration race tests passed in both flow and web packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.
Temporary container storage held build caches, synthetic fixtures and test binaries.

An independent review found rejected-input and fractional-duration defects.
Focused regressions failed before correction and passed after it.
A subsequent independent review reported no remaining findings.
The corrected duration comparison uses inclusive integer-millisecond endpoints without a tolerance or source rounding.

A private browser check used synthetic audio and a local fake provider.
At 390 and 1,440 pixels, the page fit the viewport and kept the draft unapproved.
Approval refused the saved draft, and explicit discard removed it.
A later manual approval kept unsaved identity text escaped and read-only while confirming the queued job.
The browser session and task-owned container were closed after the check.
Screen-reader, scripts-disabled and physical-device behavior remain unverified.

Live catalogue behavior, real edition evidence, real media, player compatibility, deployment and production acceptance remain unverified.
These earlier checks predate identity promotion. Independent original-credit decisions remain separate.
Source hashing stays synchronous and cannot exclude an external write after the check.

## Accepted identity snapshot

The accepted snapshot retains identity evidence outside the retired recording-search path.
A binding hash identifies evidence; it does not replace the evidence.

| Retained item | Scope |
| --- | --- |
| Written evidence | Exact recording note, actual edition-material reference and independent inventory note. |
| Prior consents | Both original recording and edition/inventory times, without new timestamps during preview construction. |
| Evidence source | Original path, content version, measured source duration and original selection revision. |
| Selection | Exact saved recording result, list binding and selection time. |
| Inspection | Complete saved successful inspection, all supported positions, exact titles, identifiers and supplied durations. |
| Selected occurrence | Exact release, release-track, recording, position, totals and chosen duration. |

Ordinary approval and reviewed-initial-library approval share `constructApproval`.
Both keep processing, completed import, profile, core metadata and original-credit decisions separate.
Neither identity promotion nor equal text creates title, artist, relationship or classical authority.
Promotion creates or verifies no outgoing identifier tag.

Approval repeats current revision, actual source-byte, observation, binding, separate-consent, duration and known-contradiction checks.
The shared duration comparison includes exactly three seconds and refuses one millisecond beyond it.
Effective outgoing positions and known totals must agree, even when earlier saved edits differ.
Owned-output checks remain required.
An invalid or stale saved draft refuses approval; it never disappears or falls back to manual approval.
Explicit discard remains available under its existing source and output checks.
No-draft manual approval remains unchanged.

Same-identity upgrades, rebuilds and source links keep the original accepted evidence source and version.
They never grant completed-import consent or processing approval to a new source.
Different-identity approval clears earlier identity authority and promotes only a valid new draft, when present.
Existing different-identity release removal remains unchanged.
Earlier output stays until normal validated replacement.

## Release consistency and frozen review

| Boundary | Check |
| --- | --- |
| One approved member | Its accepted tuple and separately verified release, release-track and recording tags must agree. |
| Associated approved members | Accepted and verified release identities must agree, even when outgoing identifiers are omitted. |
| Release tracks | One exact release track cannot belong to two members. Identical channels on one member count once. |
| Recordings | The same recording can occupy distinct release tracks. Recording tags must agree with each accepted inventory position. |
| Complete inventory | All accepted position identities and totals must agree. Missing outgoing totals do not remove these constraints. |
| Unapproved peers | Their observations and drafts supply no authority. The complete proposed initial selection is checked before approval. |
| Later changes | Identifier decisions, associations, release corrections, links and cancellation retain the same checks. |

Initial construction keeps `Before` for fresh-review and folder semantics.
It passes only the prospective accepted identity alongside the proposed metadata.
It checks each complete associated release once; unassociated tracks retain individual folder checks.
Initial detail freezes full proposed identity evidence separately from outgoing tags and title authority.
Changed source bytes, decisions, membership or preview refuse the entire selection.
Jobs, accepted identity, queue states, History and preview consumption commit or roll back together.

The 131,072-byte retained identity limit counts the complete accepted snapshot.
The 524,288-byte projected job limit also counts it.
Initial limits remain 1,000 jobs/members, 8,388,608 aggregate job bytes and 25,165,824 preview bytes.
All existing per-record and composer limits remain unchanged.
Overflow fails visibly without truncation, evidence removal or a limit increase.

Review and History show proposed and approved identity with original source/version labels.
Initial detail labels the frozen identity as proposed, not approved for processing.
Native headings, labelled sections and disclosure controls keep full escaped evidence available without new scripts.
Saved-draft promotion requires body-only, singleton ordinary approval fields.
No-draft ordinary request behavior stays unchanged.
Other buttons never consume unsaved identity consents.

## Promotion validation and remaining gaps

VERIFIED: Focused offline identity tests passed in both flow and web packages on the completed implementation.
They cover identifier-free promotion, original full evidence, independent gates, stale drafts, release conflicts, rollback, lifecycle, capacity and protected rendering.
They also cover corrected outgoing positions despite superseded saved edits and retained output after staged identifier-integrity refusal.
The effective-position regression failed before correction and passed afterward through both approval paths.

| Completed check | Result |
| --- | --- |
| `go test -run '^TestRecordingIdentity' -count=1 -timeout=180s ./internal/flow ./internal/web` | Exit 0; both packages passed. |
| Related selected recording, initial, release, identifier, link and publication regressions | Flow passed; one web duplicate-field fixture needed correction, then its targeted rerun passed. |
| `go vet ./internal/flow ./internal/web` | Exit 0. |
| Formatting of all 12 affected Go files | Exit 0; no unformatted files. |

Here, `-run` selects test names, `-count=1` disables saved test results, and `-timeout=180s` bounds each test process.
Checks used local `music-flow-check:dev`, pinned Go 1.27.3 and read-only checkout and dependency-cache mounts.
The container disabled network access and image pulls; temporary storage held caches and synthetic fixtures.
The corrected combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
Focused recording identity, search, inspection and duration race tests passed in both packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.

An independent review found that the saved-draft notice incorrectly required discard.
A focused regression failed before the notice correction and passed afterward.
A subsequent independent review reported no remaining findings.
A private browser check used synthetic audio and a local fake provider.
It saved a separately consented draft, approved it, queued the track and displayed its accepted evidence in History.
At 390 and 1,440 pixels, the checked pages fit the viewport.
The browser session and task-owned container were closed after the check.
The browser harness did not run the publication worker.

Synthetic media and hand-written provider responses replace real media and providers.
Approval requests no provider and generates no outgoing identifier tags.
Screen-reader behavior, live providers, real edition evidence, real media, player behavior and deployment remain unverified.
Automatic matching, future-import approval and propagation of identity to other sources remain outside this slice.
Accepted recording identity alone supplies no title, artist, original-credit or classical field authority.
Published lookup permissions have separate, explicit contracts below.
Source hashing remains synchronous and cannot exclude an external write after the check.

## Separate conditional first-title choice

A never-approved track can save a separate `TitleChoice` beside `RecordingObservation.IdentityDraft`.
It references the complete prospective accepted snapshot, including original selection revision, observations, notes and consent times.
Its own original-title note and consent time stay exact through both approval paths.
Identity alone remains insufficient; separate original-title evidence and unchecked consent are required.
The dependent choice cannot authorize unapproved relationships, classification, release layout or classical mapping.
Invalid saved choices block approval even when another title wins.
See [first-title scope, lifecycle and checks](FIRST-TITLE-CHOICE.md).

## First-approval relationship observation only

A separately saved exact identity draft permits one explicitly requested, bounded relationship observation before any approval.
Its separate sibling binds the complete prospective accepted identity reference, including original notes, consents and nonselected positions.
It saves the complete fresh supported inventory with supplied durations and the exact returned recording with complete supported relationship evidence.
It grants no field or credit consent, shared identity authority, metadata or processing permission.
Observation alone never enters title resolution, accepted relationship provenance or queue decisions.
Separate [conditional field choices](CONDITIONAL-RELATIONSHIPS.md) need independent original-credit evidence and consent before first processing approval.
The observation request alone is not enrichment.
See [the observation-only contract and exclusions](RECORDING-RELATIONSHIPS.md).

## Published relationship lookup only

A valid accepted snapshot can authorize an exact published relationship lookup for its original approved source path and hash.
It grants no original-credit or field consent, title authority, outgoing identifier decision or new-source processing approval.
The bridge revalidates the complete supported release inventory before requesting the exact bound recording.
Preview and selected role/work provenance reference the exact retained identity without duplicating its full evidence.
Changed authority refuses application, even without a job revision change.
Legacy reviewed-title authority remains fail-closed and separate.
Release layout and classical mapping do not gain this authority.
See [the scoped relationship bridge, limits and checks](PUBLISHED-RELATIONSHIP-IDENTITY.md).

## Published title-priority lookup only

The exact current-source accepted snapshot can also permit MusicBrainz lookup inside published title-priority refresh.
It supplies no original-title evidence, title consent or `TitleChoice` before independent title approval.
Fresh complete supported inventory validation precedes the exact selected occurrence's title offer.
Preview binds the complete authority and rechecks it after waits and responses, and at application.
A changed title needs new written original-title evidence and separate unchecked consent.
The saved title decision references the exact accepted snapshot without copying identity notes, consent times or full evidence.
Separately reviewed title decisions retain their historical same-identity upgrade and source-link behavior.
Old-source accepted identity alone cannot authorize a new-source request.
First approval, initial-library processing, named title eligibility, release layout, classical mapping and other providers stay unchanged.
See [the exact title lookup scope, persistence and checks](PUBLISHED-TITLE-IDENTITY.md).
