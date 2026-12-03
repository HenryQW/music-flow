# Conditional first-approval relationship fields

## Delivered scope

A successful [explicit relationship observation](RECORDING-RELATIONSHIPS.md) can support separately selected Composer, Conductor and Work fields.
It can also offer one combined work and movement hierarchy selection.
Observation and identity consent alone still supply no field consent.
Separate first processing approval promotes valid saved choices through the existing transaction.
This is bounded conditional field selection, not automatic matching or complete provider enrichment.

| Decision | Contract |
| --- | --- |
| Eligibility | Require `Job.Approved == nil`, current Review, `CanLookup()` and no pending work at selection and approval. |
| Prior observation | Require the separately requested complete successful observation, not a failed, incomplete or retained older attempt. |
| Separate field consent | Select each offered key explicitly. Supply independent written original-credit evidence and separate unchecked consent. |
| Input | Accept keys only, never client-written values. Refuse empty, duplicate, unoffered and identifier keys. |
| Supported values | Recompute complete unqualified Composer/Conductor roles, one direct Work title or the supported ordered hierarchy from retained evidence. |
| Work independence | Missing Composer does not suppress eligible Work. A Work choice never generates or verifies its identifier. |
| Identity reference | Bind the complete prospective `AcceptedRecordingIdentity.Reference()`, including original notes, consent times and nonselected positions. |
| Observation reference | Bind every fresh inventory title, position, supplied duration, exact returned recording identifier and supported relationship or qualifier. |
| Decision integrity | Bind exact selected keys, original note, source, references and original field-consent time. A checksum detects unversioned decision changes, not authentication. |
| Draft storage | Keep `RecordingObservation.RelationshipChoice` separate from identity, title and raw observation siblings. |
| Accepted storage | Retain full raw evidence once in `Job.AcceptedRecordingRelationships`, separately from `AcceptedRecordingIdentity`. |
| Per-field provenance | Save original notes/times and origin-specific references beside existing role/work evidence. Keep published lookup `Authority` empty for this origin. |
| Competing paths | Require explicit discard before selecting or promoting a competing legacy relationship draft, even for disjoint fields. |
| Protected fields | Refuse manual/designated fields, raw tag aliases and Composer conflicts with accepted or drafted classical mapping, including equal text. Never clear either decision. |
| Other authority | Grant no title, artist, edition, outgoing identifier, shared identity, release-layout, classification or classical mapping permission. |

The origin is `first-approval-recording-observation`.
`RelationshipEvidence.Conditional` identifies it separately from the published relationship lookup token.
Hashes reference evidence; they never replace the complete raw inventory or recording relationships.
The saved record also retains supported relationships that do not produce an offered field.
Later explicit field refresh can supersede current role/work provenance without rewriting this historical record.

```mermaid
flowchart TD
    A[Independent exact recording identity draft] --> B[Separately requested successful raw observation]
    B --> C[Explicit field keys and independent original-credit note]
    C --> D[Separate unchecked field consent]
    D --> E[Conditional UNAPPROVED choice]
    E --> F[Ordinary first processing approval]
    E --> G[Complete initial review and frozen proposal]
    G --> H[Separate whole-selection processing consent]
    F --> I[Shared constructor rechecks full evidence and final metadata]
    H --> I
    I --> J[Atomic identity, full provenance, selected metadata, queue and History]
    J --> K[Existing staging, validation and publication]
```

## Work and movement hierarchy

When the directly performed work has a parent, the observation requests its work relationships and those of its parents.
MusicBrainz documents the [`work-rels` include](https://musicbrainz.org/doc/MusicBrainz_API) and the [parts relationship](https://musicbrainz.org/relationship/ca8d3642-ce5f-49f8-91f2-125d72524e6a).
The request uses the existing pacing and deadline, and retains at most eight work lookups.
The review shows the retained work titles, order and refusal reason.

Select **Work and movement hierarchy** with separate original-credit evidence and consent.
This selection applies `WORK`, `MOVEMENTNAME`, `MOVEMENTNUMBER` and `MOVEMENTCOUNT` together at first processing approval.
The immediate parent supplies `WORK`. Movement numbers and counts refer to that parent. The performed work supplies `MOVEMENTNAME`. The observation retains the full parent chain.
The immediate parent's ordered movement relations supply the number and count, never release-track order.
The direct Work choice and the hierarchy cannot both be selected.
Manual or designated values, aliases, missing lists, cycles, branches, incomplete order and unsupported qualifiers refuse the hierarchy.
The observation and the existing accepted relationship record retain the provider evidence across restart and rebuild.

This hierarchy does not establish that a recording is classical.
Automatic classification and automatic matching integration remain open.
The hierarchy is available only through the first-approval conditional relationship workflow; published refresh remains unchanged.

## Selection, construction and limits

Selection sends no provider request and changes no imported metadata, approval, file or queue.
It saves valid core edits against the earlier displayed proposal before changing dependencies.
It preserves conditional title evidence, manual corrections and identity notes/consents.
Replacement requires an explicit separate discard first.
Any successful decision invalidates prepared initial review through the existing save contract.

The application revalidates original identity evidence and the full fresh inventory at selection and final construction.
It requires the exact returned recording identifier and compares every position, recording, release track and total, including repeated recordings.
The selected fresh duration must be positive and within three seconds of the source, inclusive.
Other durations compare only when both are positive.
Raw supported relationships are revalidated and extracted again; earlier extraction is not authority.
Changed notes, consent times, nonselected positions, fresh evidence or selected choices refuse approval even without a job revision change.
Every selected choice is validated, even when a competing manual/designation decision would otherwise keep equal text.

Final construction applies only server-derived selected values to a metadata copy after effective identifier/designation and core decisions.
Independent source-byte, owned-output, profile, completed-import, identity and processing checks remain mandatory.
No review or approval action touches source files or old output.
Normal validated publication remains separate.

| Limit | Unchanged protection |
| --- | --- |
| Selected recording observation | 131,072 encoded bytes, including its conditional choice. |
| Accepted identity | Existing independent 131,072-byte snapshot bound. |
| Accepted conditional relationship record | 131,072 encoded bytes, including full raw observation and original choice. |
| Projected job | 524,288 encoded bytes, including duplicated per-role/work evidence. |
| Initial jobs | At most 1,000 records, 8,388,608 aggregate bytes and 524,288 bytes per record. |
| Frozen initial preview | Existing 25,165,824-byte bound, counting complete Before/After evidence. |
| Composer records | Existing per-record and aggregate bounds remain unchanged. |

Overflow refuses the complete operation without truncating evidence or raising a limit.
Failed job or History writes roll back the whole decision.
Initial preparation and application reuse `constructApproval`.
Frozen proposals retain exact Before/After records, raw evidence, references, selected keys and original consent times.
Final application reconstructs every member and refuses the whole selection if any member or authority changed.
Jobs, provenance, approvals, queue, History and preview consumption commit or roll back together.

## Lifecycle and discard

| Event | Conditional choice behavior |
| --- | --- |
| New relationship observation start | Retire only the earlier relationship observation and dependent field choice before admission. Preserve identity, title and legacy decisions. |
| Identity discard, reinspection or reselection | Retire dependent fields, including when reinspection later fails. |
| Successful nonempty replacement search | Retire the old selected recording and its dependent fields. |
| Failed or empty search | Retain exact earlier observation, choice and original consents. |
| Skip or scanned source change | Retire unapproved dependent choices. Keep earlier accepted provenance separately where applicable. |
| Restart | Retain exact saved evidence and consents without a provider request. |
| Conditional field discard | Remove only this selection. Preserve identity, conditional title and raw observation. |
| Stale or invalid choice | Block approval. Permit separately consented discard bound to the stored decision and current revision, without requiring valid lookup authority. |
| Source link and permitted exact cancellation | Preserve and restore the exact prior review through the existing cancellation snapshot. Never rebind consent or attempt revisions. |
| Same-identity rebuild or upgrade | Keep original accepted evidence and its source version. New source processing still needs independent approval. |
| Different-identity approval | Never inherit this field authority. Existing legacy different-identity routes remain separate. |

Discard retains actual-source and owned-output checks, current Review/no-pending/first-only scope and valid core-edit validation.
It does not require the stale identity or observation to become valid again.
It cannot remove a newer stored decision using an older token or revision.

## Ordinary forms and display

The dedicated action is `/review/recordings/relationship-fields`.
Field checkboxes, original-credit text, selection consent and discard consent have distinct names from legacy relationship controls.
Every offered field starts unchecked.
Other buttons never consume these selections or consents.
Pending identity, title, legacy relationship and conditional fields stay escaped and unsaved across ordinary actions and initial preparation.
Stale/repeated inputs stay read-only, and consent never returns checked.

Authentication, request tokens, origin checks, singleton fields, body-only submissions, mixed-action refusal and existing request-size limits remain mandatory.
The main-form bound remains 328,436 encoded bytes.
Native headings, labelled controls, a keyboard-focusable comparison table and disclosures distinguish observed, conditional, frozen-proposed and approved evidence.
Existing wrapping styles protect long references and complete serialized evidence.
Read-only views send no provider request.

## Validation and remaining gates

VERIFIED: Focused offline synthetic tests, scoped static analysis and nineteen-file formatting passed.
Fixtures and provider responses remained synthetic; no live provider, production state or real media was accessed.

The checks cover each independent field and all fields through both processing paths, with exact original notes, timestamps and references.
They cover missing/forged consent, duplicate/unoffered keys, qualified/ambiguous roles, independent Work, manual/designated/classical conflicts and competing legacy paths.
Other checks cover unversioned identity, fresh inventory, recording and choice changes; stale discard; lifecycle; restart; exact link cancellation and independent processing gates.
Two-member initial checks refuse stale members and roll back an earlier member when the last member's job or History write fails.
Capacity regressions reach the actual encoded observation, projected job and initial aggregate limits without invalidating their input evidence.
Synthetic publication and provider-free rebuild checks read the selected fields back and preserve source bytes.
Protected forms cover request safety, all shared Review buttons, pending notes/keys, escaping, initial details and separate processing consent.

Checks used local `music-flow-check:dev`, pinned Go 1.27.3, no image pull and no network access.
The checkout and existing dependency-cache volume were read-only.
Temporary container storage held build caches, synthetic fixtures and private mutation copies.
The environment was `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local`.
These variables select cached dependencies, temporary build storage, disabled module/checksum downloads and the installed toolchain.

Here, `-run` selects tests, `-count=1` disables saved results and `-timeout` bounds each package process.
For formatting, `-l` lists unformatted files; an empty-output assertion decides success.

| Exact check | Result |
| --- | --- |
| `go test -run '^(TestConditionalRelationship\|TestRecording\|TestRelationship\|TestDifferentRelationship\|TestPublishedRelationship\|TestPublishedTitle\|TestTitle\|TestReleaseLayout\|TestClassification\|TestClassicalMapping\|TestInitial\|TestLink\|TestTrackCorrection)' -count=1 -timeout=360s ./internal/flow ./internal/web` | VERIFIED: Exit 0; flow 127.856 seconds, web 122.754 seconds. |
| `go test -run '^TestConditionalRelationship' -count=1 -timeout=180s ./internal/flow` | VERIFIED: Exit 0; 1.710 seconds after the final raw-alias protection and regression. |
| `go test -run '^TestConditionalRelationshipLinkCancellation$' -count=1 -timeout=60s ./internal/flow` | VERIFIED: Exit 0; 0.012 seconds after extending exact cancellation to retain the earlier accepted conditional provenance too. |
| `go vet ./internal/flow ./internal/web` | VERIFIED: Exit 0 on the final implementation. |
| `gofmt -l` for all nineteen touched Go files, with an empty-output assertion | VERIFIED: Exit 0; no unformatted files. |
| Private mutation: bypass choice-integrity validation | VERIFIED: The selection-note regression failed with unsafe approval accepted. |
| Private mutation: bypass selection's projected encoded limits | VERIFIED: Both observation and job boundary regressions failed with unsafe saves accepted. |

The broad related suite preceded the final additional raw-alias guard.
The final guard received its focused conditional-flow selection, package static analysis and formatting checks without repeating the broad passed selection.
The final accepted-link regression and its file-format assertion also passed separately.
Private mutation checks changed disposable container copies, not the checkout.
Earlier development checks caught a helper-name collision and an unused test import; both were corrected.
No branch change, staging, commit, push, deployment or image publication was performed.
The combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
Focused conditional-relationship, observation and conditional-title race checks passed in both packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.
An independent source review reported no remaining findings.

A private browser check used synthetic audio and a local fake provider.
The form refused a field selection without its separate consent and retained the pending evidence as escaped text.
Separate consent saved Composer and Work; separate processing approval then published the synthetic copy.
History retained the recording identity and original-credit evidence separately.
The checked pages fit 390-pixel and 1,440-pixel viewports.
The browser session and task-owned container were closed after the check.

TagLib read the selected Composer and Work values from the synthetic `.m4a` file.
It found no Conductor value or MusicBrainz work identifier, neither of which was selected.
FFprobe displayed the Composer value but did not expose the Work value in its format-tag output.
This does not establish how a player displays Work.

Screen-reader, physical-device, live catalogue, real-edition, real-media, player and production acceptance remain unverified.
Source hashing remains synchronous and cannot exclude another writer after its final check.
Written original-credit and edition notes remain human attestations; the application cannot prove their truth.
No new provider request, automatic choice, dependency, external operation, retry layer or increased limit is added.
Broader credits, artist mapping, shared identity changes, automatic matching and the required full first release remain outside this slice.
