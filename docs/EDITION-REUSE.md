# First-approval edition-only reuse

VERIFIED: Edition-only reuse has ordinary and frozen initial-library approval consumers.
The decision reuses complete accepted edition inventory, not recording identity.
It makes no provider request.
Earlier approvals are not migrated.

```mermaid
flowchart TD
    A[Existing independent Join decision] --> B[Never-approved Review recipient]
    C[All independently eligible approved members] --> D[Agreeing complete frozen edition inventories]
    B --> E[Explicit occurrence and source-bound actual-edition applicability]
    D --> E
    E --> F[Separate unchecked edition-only consent]
    F --> G[Unapproved bounded decision]
    G --> H[Ordinary approval reconstruction]
    G --> I[Complete initial review and frozen preview]
    I --> J[Separate final initial processing consent]
    J --> H
    H --> K[Atomic edition-only provenance, approval, queue and History]
    G --> L[Separate explicit discard]
```

## Authority and binding

| Boundary | Contract |
| --- | --- |
| Recipient | Require a never-approved Review track already associated through the existing independent Join decision. |
| Release | Inspect only the recipient's explicitly selected release. Never search for a release or recipient. |
| Supplier | Require a non-replaced member with current-source approval and complete valid accepted recording identity. |
| Original source | Require identical accepted and current source path, hash and measured duration. Historical evidence supplies no current-source authority. |
| Approved position | Require one unambiguous approved disc and track position. Validate full accepted evidence with the existing strict validator. |
| Busy suppliers | Refuse independently eligible suppliers with queued, active or pending work. Replaced members supply no authority. |
| Full comparison | Compare every independently eligible supplier's release, media, positions, totals, titles, identifiers and duration presence and values. |
| Ordering | Inventory array order does not select a supplier. Repeated recordings remain distinct release-track occurrences. |
| Missing versus zero | An absent duration and a supplied zero differ, including at nonselected positions. Neither supplies a positive chosen duration. |
| Conflicts | Contradictory eligible inventories refuse save and approval. No supplier wins. |
| Frozen set | Bind exact membership and every eligible supplier's revision, source version and complete original accepted identity. |
| Set changes | Newly eligible, changed, removed or no-longer-eligible peers make the saved decision stale. Membership changes also make it stale. |
| Excluded members | Display missing, historical, invalid or ambiguous authority reasons separately. They contribute no inventory. |
| Choice | Require an explicit single supported occurrence, without a default. No tag, fingerprint, duration or membership selects it. |
| Applicability | Require independent written actual-edition applicability evidence for the exact recipient source and occurrence, with separate unchecked consent. |

The saved decision contains complete original supplier evidence, not only a hash.
It retains each original accepted identity, selected recording, provider inspection, source version, timestamps and independent supplier consents unchanged.
Recipient source, measured duration, original decision revision, occurrence, applicability note and independent consent time remain separate.
Hashes identify exact evidence; they do not replace or authenticate it.

## Approval consumer and independent gates

Both approval paths use `constructApproval` and reconstruct any saved edition-only draft before promotion.
They compare the exact eligible authority set again and recheck actual supplier and recipient bytes.
Recipient revision, state and owned-output checks remain mandatory.
Preparation, frozen preview creation and final initial application all run these checks.
Proposed initial members never supply authority to another proposed member.

| Input | Approval behavior |
| --- | --- |
| No saved edition-only draft | Keep the existing independent approval path. |
| Valid saved draft | Promote a separately labelled complete edition-only record atomically with approval, queue state and History. |
| Stale, malformed, null, repeated-field, unknown-field, invalid or oversized draft | Refuse approval. Never silently omit it or fall back to manual approval. |
| Missing imported identifiers | Remain unknown. They provide no recording evidence and generate no identifiers. |
| Merely agreeing imported tags | Supply contradiction checks only, never independent recording evidence. |
| Known contradictions | Refuse conflicting selected recording/occurrence, source duration, imported or effective positions/totals, and imported or verified MusicBrainz identifiers. |
| Manual recording/performance note | Remain independently required by normal approval. Edition applicability does not replace it. |
| Completed import, profile and processing | Keep their existing independent requirements and separate consent. |
| Title, artists, relationships and classification | Keep all existing first-only, conditional-choice, shared identity and classical-mapping gates. |

The edition action creates no `RecordingObservation`, `RecordingIdentityDraft` or `AcceptedRecordingIdentity`.
It grants no field authority, outgoing identifier verification, membership, completed-import consent or processing permission.
An independently saved recipient recording draft still follows its existing separate validation and promotion rules.
Edition-only accepted provenance cannot become a transitive supplier of recording identity.

Frozen preview display rechecks saved authority and membership, without reading source files or constructing approvals.
Final application repeats actual byte checks and all shared approval checks.
A stale peer or write failure refuses the entire selection, without partial promotion or preview consumption.
Existing independent worker publication behavior remains unchanged.

## Lifecycle and historical evidence

| Event | Result |
| --- | --- |
| Restart and unrelated saved review edits | Retain the exact decision. Final approval checks effective values and current request revision. |
| New scanned source | Clear actionable drafts. Keep accepted evidence attributed to its original source separately. |
| Identity save/discard, recording reselection or successful replacement search list | Clear actionable edition-only drafts. Failed or empty retained searches grant no new authority. |
| New inspection, identity decision, Skip or release removal | Clear actionable drafts through the existing equivalent lifecycle boundary. |
| Rebuild or confirmed same-identity upgrade | Retain the original complete accepted provenance and consent times. Do not rebind it to the new source. |
| Source link | Transfer historical approval evidence without resealing it. Retire the new source's actionable draft into the exact cancellation snapshot. |
| Exact permitted cancellation | Restore the exact saved prior draft, including invalid evidence that must still block approval. Absent drafts remain absent. |
| Different-identity approval | Retire the earlier edition-only record as historical evidence. It supplies no authority to the replacement identity. |
| Later supplier change | Leave accepted historical provenance unchanged. Provider-free rebuild never consults mutable supplier state. |

Historical evidence is not approval of a new source.
Independent same-identity confirmation, completed import and processing approval remain necessary.
The first-only edition action cannot create another reuse decision during different-identity review.
No automatic matching or membership is added.

## Forms and limits

The authenticated ordinary page is `/review/edition?id=...`.
Its separate forms use body-only singleton fields, request-token and origin protection, server-bound authority tokens and current revisions.
There are no editable posted supplier values.
Occurrence selection starts empty; save and discard each require separate initially unchecked consent.
Rejected values remain escaped and read-only, without restored consent or another job's controls.

Original supplier and recipient evidence remains accessible through labelled sections, native disclosures and a keyboard-focusable inventory table.
Review and History distinguish unapproved, accepted historical and retired earlier-identity evidence.
Initial detail labels frozen evidence as proposed, not approved for processing.
The new page uses saved Review values; navigation does not carry unsaved ordinary Review edits.

| Limit | Unchanged bound |
| --- | --- |
| Applicability note | 1 to 2,000 valid bytes, with nonempty trimmed content and no null character. Exact written text remains saved. |
| Each original accepted identity | 131,072 encoded bytes through the existing accepted-evidence validator. |
| Complete authority and complete decision | Each fits within 131,072 encoded bytes. Multiple complete suppliers may exhaust this limit. |
| Current/projected job for this action and promotion | 524,288 stored bytes before recipient decoding, including whitespace, and 524,288 projected encoded bytes, including complete evidence and cancellation snapshots. |
| Initial current/projected jobs | 1,000 records, 8,388,608 aggregate encoded bytes and 524,288 bytes per record, including unselected jobs. |
| Frozen initial preview | 1,000 members and 25,165,824 encoded bytes. |
| Existing observations and composer records | Retain all existing independent limits. |

Capacity or write failures retain the earlier decision and History atomically.
Evidence is never truncated to fit.
Oversized saved drafts remain stored and block approval; display refuses their oversized content and offers explicit discard.
Complete bounded evidence uses JSON, meaning JavaScript Object Notation, with strict draft reconstruction.

## Focused offline validation

VERIFIED: The final focused test, static-analysis and formatting checks exited zero.
Checks used installed `music-flow-check:dev` with Go 1.27.3.
Container checkout and dependency-cache mounts were read-only.
Networking and image pulls were disabled; temporary storage held build caches and synthetic fixtures.
No real source media, provider service, dependency installation or production state was used.

The test flag `-p=1` selects one package worker.
The flag `-run` selects test names; `-count=1` disables cached test results; `-timeout=240s` bounds each test process.

```sh
go test -p=1 -run '^(TestEditionReuse|TestRecordingIdentity|TestReleaseArrival|TestReleaseReuse|TestInitial(PreviewResourceRefusal|EncodingBudget|PreparationSaveCapacity|ProjectedGrowthAfterPreview)|TestCancelLink|TestClassicalMapping(BypassAndRollback|FrozenInitialAndLaterMember)|TestClassificationDraftOnlyAndApprovalBlock|TestTitlePriorityStaleOrderAndIndependentOutcomes|TestArtistPriorityExactOrdersBothApprovals|TestManualApprovalAndSavedRebuild)' -count=1 -timeout=240s ./internal/flow ./internal/web
go vet -p=1 ./internal/flow ./internal/web
```

The formatting flag `-l` lists files that need formatting; the check fails if the list is nonempty.

```sh
gofmt -l internal/flow/edition_reuse.go internal/flow/edition_reuse_test.go internal/flow/edition_reuse_boundary_test.go internal/flow/edition_reuse_link_test.go internal/flow/store.go internal/flow/initial.go internal/flow/link.go internal/flow/discovery.go internal/flow/release.go internal/flow/recording_identity.go internal/flow/recording_inspection.go internal/flow/recording_search.go internal/web/edition_reuse.go internal/web/edition_reuse_test.go internal/web/server.go
```

| Synthetic coverage | Evidence |
| --- | --- |
| Both real approval consumers | Promote supplier identity through the real recording draft consumer, then approve edition-only recipients individually and through frozen initial forms. |
| Exact provenance | Keep complete original supplier evidence and recipient consent without fabricated recording or field authority. |
| Independent gates | Check recording note, membership, import, profile, processing, title/artist, classification and classical-mapping safeguards. |
| Complete peers | Check agreeing duplicates, title/identifier/duration conflicts, missing-versus-zero durations and changed eligible sets. |
| Staleness | Check supplier source, duration, revision, bytes, evidence, position, membership and busy/replaced state before save and later approval stages. |
| Recipient contradictions | Check occurrence, actual bytes, revision, duration boundary, effective positions/totals, identifier conflicts and invalid nonwinning identity. |
| Invalid drafts and capacity | Check malformed/null/repeated/unknown drafts, discard, observation/job overflow, projected initial aggregate and oversized frozen preview. |
| Atomicity | Refuse draft, approval and History write failures. Multi-recipient stale or failed final writes promote nothing. |
| Lifecycle | Check restart, source scan, identity retirement, Skip, release removal, rebuild, upgrade, link, exact cancellation, different identity and nontransitive authority. |
| Protected forms | Check authentication, request token, origin, body-only fields, repeated/mixed/unknown/stale inputs, escaping and unchecked consent. |
| Files and publication | Preserve synthetic source/output files during decisions and refusals. Existing bounded publication regressions remain selected. |

A focused regression found that an absent cancellation draft could serialize as explicit null.
Adding omission for the absent snapshot field preserves exact restoration without treating an explicit invalid null draft as absent.
A conflicting-recording fixture initially used the agreeing identifier; the corrected fixture checks a genuine contradiction through both consumers.

## Review corrections: parsing and current stored-byte admission

VERIFIED: Focused regressions reproduce the reviewed failures before correction and pass afterward.
The tests exercise ordinary approval and final application of a real frozen initial preview.
They alter otherwise valid saved drafts, retaining matching frozen/current review data so unrelated staleness cannot mask a parsing failure.

| Boundary | Corrected behavior |
| --- | --- |
| Struct fields | Follow the existing `reviewJSONBounds` convention, using Unicode simple-fold equivalence rather than lowercasing. |
| Folded duplicate consent | Reject `ConsentAt` followed by `ConſentAt`, including a null first value and valid second value. |
| Member map | Reject duplicate effective integer identifiers, including `1` and `01`. A single noncanonical integer spelling remains valid. |
| Duration map | Keep exact string keys distinct. `Case`, `case` and `Caſe` do not become duplicate struct fields. |
| Invalid Unicode | Reuse `validJSONUnicode` before decoding. Refuse unpaired escaped surrogates instead of accepting replacement text. |
| Valid Unicode | Preserve paired surrogates, literal replacement characters and escaped backslashes. |
| Current stored recipient | Check actual SQLite byte length before returning or decoding its body for edition preview, save or approval. |
| Ordinary form entry | Apply the same admission through `ApprovalJob`, then repeat it at final `Approve`. |
| Oversized ordinary body | Inspect only top-level keys to recognize all Unicode-equivalent edition fields, including explicit nulls. Unrelated no-edition approvals retain their existing behavior. |
| Projected record | Keep all existing projected-job checks. Initial current, projected, aggregate and preview checks remain unchanged. |
| Explicit discard | Keep consent, exact token/revision, source, owned-output and classical-save guards. Change only the draft, revision and invalidated complete review. |
| Unknown job fields | Preserve them with native SQLite JSON operations during discard, instead of typed whole-job replacement. Refuse ambiguous affected outer fields. |
| Discard capacity | Permit oversized or malformed draft recovery separately. Check actual resulting stored bytes within the transaction. History failure rolls everything back. |
| Inventory table | Use the existing `table-responsive` pattern. Retain its region role, accessible name and keyboard focus. |

The stored-byte query uses `CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END`.
Here, BLOB means binary large object.
The refusal therefore precedes transfer and decoding of an oversized recipient body.
Explicit discard remains separate from this admission; an earlier exact token remains valid after padding that changes no revision or draft.
Discard does not create approval or queue state, normalize another decision, or delete unknown fields.

The Unicode helper checks UTF-16, meaning Unicode's 16-bit encoding, escape pairs before the JSON decoder can replace invalid text.
The saved-draft boundary also limits nesting to 64 levels, consistent with existing review boundaries.

### Exact red and green evidence

All commands below used installed `music-flow-check:dev`, Go 1.27.3, read-only checkout/cache mounts and temporary build storage.
Networking and image pulls were disabled.
Fixtures used synthetic bytes and saved observations, with no provider service or production media.

```sh
# Red: exit 1. Green after the initial fixes: exit 0.
go test -p=1 -run '^TestEditionReuse(RawDecoderBoundary|StoredRecipientAdmission|DiscardPreservesUnknownRecord)$' -count=1 -timeout=180s ./internal/flow

# Additional recovery red: exit 1 before folded outer-field removal was corrected.
go test -p=1 -run '^TestEditionReuseDiscardPreservesUnknownRecord$/folded-outer-field$' -count=1 -timeout=180s ./internal/flow
```

| Check | Observed result |
| --- | --- |
| Initial red command | Eight ambiguous Unicode/member draft cases wrongly approved across both consumers. Two legitimate distinct-map controls were wrongly refused. |
| Initial red capacity cases | Save, preview and ordinary promotion accepted oversized whitespace-padded stored bodies. Initial boundaries already refused them. |
| Initial red discard cases | Malformed and oversized draft discard dropped unknown job evidence. |
| First green command | All three selected regression families passed after the parsing, admission and native discard changes. |
| Additional folded outer-field red | Canonical-only removal left the Unicode-equivalent outer draft field present. Exact affected-field removal corrected it. |
| First combined focused run | Exited 1 because the older `TestEditionReuseAtomicAndCapacity/job` fixture expected preview loading before capacity refusal. The web package passed. |
| Capacity fixture correction | Require the new early stored-byte refusal and unchanged durable state. No approval or discard safeguard was relaxed. |
| Final focused flow rerun | Exit 0. Includes all new recovery, ambiguity, current-byte and positive-control regressions. |
| Static analysis | Exit 0 for both packages. |
| Formatting | Exit 0 with no unformatted files across the seven scoped Go files. |

The first combined run used this exact command:

```sh
go test -p=1 -run '^Test(EditionReuse|RecordingIdentityApproval|ReleaseArrival|ReleaseReuse|CancelLink|Initial(PreparationSaveCapacity|PreviewResourceRefusal)|TrackCreditUnicodeIntegrity|ReleaseComposerRecordBoundaries|ClassicalMappingBypassAndRollback)' -count=1 -timeout=240s ./internal/flow ./internal/web
```

Only the failed flow package needed a rerun after the test-only fixture correction.
The previously passed web package was not repeated.
Final application code matches both package checks.

```sh
go test -p=1 -run '^Test(EditionReuse|RecordingIdentityApproval|ReleaseArrival|ReleaseReuse|CancelLink|Initial(PreparationSaveCapacity|PreviewResourceRefusal)|TrackCreditUnicodeIntegrity|ReleaseComposerRecordBoundaries|ClassicalMappingBypassAndRollback)' -count=1 -timeout=240s ./internal/flow
go vet -p=1 ./internal/flow ./internal/web
gofmt -l internal/flow/edition_reuse.go internal/flow/edition_reuse_test.go internal/flow/edition_reuse_review_test.go internal/flow/store.go internal/web/edition_reuse.go internal/web/edition_reuse_review_test.go internal/web/server.go
```

Protected-form regressions also check current-byte refusal at preview, save and ordinary approval, plus token-bound discard with unknown evidence retained.
Refusals compare complete stored records, exact raw draft bytes, History, frozen preview and queue state.
Exact 524,288-byte controls remain accepted where all other gates pass.

Jobs now offers [capacity hold review and release](CAPACITY-HOLD-RESOLUTION.md). Release preserves the exact record and requires consent after current checks pass. Unsupported evidence and over-limit records stay held.

At that stage, browser rendering, final independent review, assistive technology, race checks and the full suite were not checked.
Later combined validation is recorded below.

## Fresh bounded discard recovery and unsupported recipient protection

VERIFIED: An oversized recipient can now obtain a fresh protected discard form at `/review/edition` when safe bounded recovery succeeds.
“Discard-only recovery” means a page that permits only explicit removal of one stored unapproved edition draft.
It never enables inventory preview, edition selection, approval or queueing.
It displays no evidence fragment as complete.

| Boundary | Current contract |
| --- | --- |
| Minimal recovery view | Retrieve only current identifier, revision, source path/hash, state, ownership, approval/pending/classical presence and required History fields. |
| Field registry | Bound its encoded bytes to 131,072 before transfer. Reject ambiguous relevant Unicode-equivalent fields. |
| Minimal provenance | Bound its encoded bytes to 131,072 before transfer. Reject malformed, unsupported, invalid-Unicode or repeated effective struct fields, including nested output ownership. |
| Exact draft | Bound the extracted value to 524,288 bytes. This recovery bound does not increase the normal 131,072-byte decision limit. |
| Exact byte proof | Read exact `json.RawMessage` values for current records within 524,288 bytes. Require native stored-span proof only for oversized current records. |
| Fresh token | Bind the exact draft digest and byte count to the recipient identifier, current revision, source path and source hash. |
| Consent | Require an independent initially unchecked discard consent on the authenticated, token-protected, body-only form. |
| Source and outputs | Repeat actual source and owned-output checks before mutation. |
| Classical safety | Refuse any saved classical snapshot without approval, matching the existing classical-save restriction. Membership and classical fields cannot change in this field-only operation. |
| Remaining record | Check actual native replacement size before transfer or mutation. It must fit within 524,288 bytes. |
| Final retained-state validation | Decode only the bounded post-removal record and retain the existing observation/job checks. Reject invalid remaining Unicode. |
| Transaction | Remove only the draft and invalidated complete review, advance revision and append generic History atomically. Preserve unrelated and unknown fields natively. |

The recovery page shows exact current provenance, draft byte count and digest, and projected record bytes.
It explicitly states that evidence content is not displayed.
Normal and recovery discard forms share the same source-bound token; no raw-digest-only fallback is accepted.
Older forms with unbound tokens require a fresh form.
The token becomes stale when the draft, revision, source path or source hash changes.
A previously issued token cannot authorize removal of a subsequently changed draft.
No supplier identity, edition applicability or recording authority is inferred during recovery.

A native probe showed that SQLite JSON extraction compacts objects and arrays.
Extraction alone therefore cannot establish the exact raw draft digest.
For oversized current records, recovery verifies its bounded extraction against original stored bytes before issuing a token.
Noncompact drafts, nonadjacent key/colon representations, escaped key spellings or repeated field names can fail this oversized-record proof.
These cases are refused without normalization or evidence deletion.
For current records within 524,288 bytes, the existing raw-message decoder retains the exact draft value, including internal whitespace.
Whitespace between the draft key and value does not change that raw value.
Top-level duplicate checks still run before either extraction path.
This is not a promise that every oversized stored JSON representation is recoverable.

Drafts above the recovery bound, oversized minimal provenance and records whose remaining data cannot fit receive no recovery form.
Missing drafts, invalid job objects, ambiguous fields, busy/pending/approved state, unsafe classical state and source/output failures also refuse recovery.
Native SQLite operations may still scan stored data internally; this adds no general database-size or execution-time guarantee.

### Typed rewrite protection

VERIFIED: The common `saveJobs` transaction boundary now checks both current and proposed edition state before any typed whole-job rewrite.
This includes draft-consuming competing actions and first edition save after explicit discard.
A current or proposed draft, accepted/retired edition record or saved link-cancellation draft activates strict recipient decoding.
Unsupported structured fields refuse the entire transaction before job or History writes.
The guard uses `DisallowUnknownFields`, consistent with initial-library replacement admission.

| Regression input | Protected actions |
| --- | --- |
| Unknown root evidence | Edition save, ordinary approval, save after discard, Skip and release removal. |
| Unknown nested metadata evidence | The same actions refuse without dropping the nested field. |
| Unknown nested membership evidence | The same actions refuse without changing membership or provenance. |
| Initial preparation and frozen application | Existing strict admission remains compatible and changes nothing on refusal. |
| Supported free-form tag map | Keep valid map entries; they are not unsupported structured fields. |
| Unrelated no-edition save | Retain its existing behavior. This is not a general unknown-field migration or preservation feature. |

Explicit discard does not enter the typed rewrite path.
It preserves unknown fields through native field-only replacement, so recovery never grants permission to erase them during a later edition save.

### Validation evidence and failed checks

The new red command exited 1 before implementation.
It reproduced fifteen unsupported-data rewrites across root, metadata and membership cases, plus three missing fresh recovery forms.
The initial-library refusal controls and supported-map/no-edition controls remained distinct.
The same command exited 0 after the fixes.

```sh
go test -p=1 -run '^TestEditionReuse(UnsupportedRecipientWrites|SupportedMapValuesAndNoEdition|FreshDiscardRecovery|UnrecoverableDiscard)$' -count=1 -timeout=180s ./internal/flow ./internal/web
```

Authenticated full-handler regressions enlarge or replace a draft after an old token was issued.
They render a fresh fallback form, refuse stale or missing consent, and complete a separately consented discard.
They check exact unknown fields, unchanged earlier History and files, one new History event, no approval and no queued work.
Additional cases refuse changed provenance after fresh issuance and roll back exact raw records on History failure.
Oversized, malformed and unprovable representations are tested without provider access.

One broader check failed during setup with a missing source-file/import report.
A subsequent read-only file/cache probe and retry reached the tests. The setup failure's cause is NOT CHECKED.
The retry found two older fixture expectations that needed updating:

| Earlier fixture | Updated expectation |
| --- | --- |
| Direct discard of a draft larger than 524,288 bytes | Recover a decision larger than the normal observation limit but within the explicit recovery bound. Separate cases refuse drafts beyond that bound. |
| Oversized preview without a saved draft | Refuse with the specific missing-recovery-draft message and no form or mutation. |

The broader focused command was:

```sh
go test -p=1 -run '^Test(EditionReuse|RecordingIdentityApproval|ReleaseArrival|ReleaseReuse|CancelLink|Initial(PreparationSaveCapacity|PreviewResourceRefusal)|ClassicalMappingBypassAndRollback)' -count=1 -timeout=240s ./internal/flow ./internal/web
```

VERIFIED: The final broader command exited 0 in both packages on the completed application candidate.
`go vet` and formatting also exited 0.
A read-only probe confirmed matching host/container hashes for all ten scoped Go files before that check.

```sh
go vet -p=1 ./internal/flow ./internal/web
gofmt -l internal/flow/edition_recovery.go internal/flow/edition_save_guard.go internal/flow/edition_reuse_unknown_test.go internal/flow/edition_reuse.go internal/flow/edition_reuse_review_test.go internal/flow/store.go internal/web/edition_reuse_recovery_test.go internal/web/edition_reuse_review_test.go internal/web/edition_reuse.go internal/web/server.go
```
All check containers use the installed Go 1.27.3 image, read-only checkout/cache mounts, disabled networking and prohibited image pulls.
No real source media, provider service or production state is used.

At that stage, final independent review, browser interaction, assistive technology, full suite and live acceptance were not checked.
Later combined validation is recorded below.

## Nested ownership ambiguity and bounded whitespace correction

VERIFIED: Recovery now rejects repeated effective struct fields throughout its bounded minimal projection before typed decoding.
The existing token walker uses the same Unicode simple-fold equivalence as `encoding/json`.
The projection contains only scalars, presence flags and `OwnedFile` structures, not free-form maps.
Unknown job fields and true map keys remain outside that projection and remain stored through native field-only edits.
A single valid folded field remains valid; repetition within one structure is refused.

VERIFIED: Current records within 524,288 bytes now use a one-field raw-message projection to obtain the exact stored draft value.
They do not use native lexical proof, which compacts container whitespace and previously refused fresh ordinary forms.
The token still binds the exact raw value, recipient, revision, source path and source hash.
Whitespace-only changes inside a draft invalidate an earlier token.
Records beyond that bound still transfer no full job and retain the conservative lexical proof.
No source/output, classical, lifecycle, consent, remaining-size or transaction condition was weakened.

### Red and green evidence

The following command exited 1 before the fixes and 0 afterward:

```sh
go test -p=1 -run '^TestEditionReuse(RecoveryOwnedAmbiguity|OrdinaryWhitespaceDiscard)$' -count=1 -timeout=180s ./internal/web
```

Here, `-p=1` selects one package worker; `-run` selects test names; `-count=1` disables cached results; `-timeout=180s` bounds each test process.

| Regression or control | Before correction | After correction |
| --- | --- | --- |
| Repeated nested `Path` or `Hash` | Recovery displayed a form and accepted discard, changing the job and History. | Refuse both recovery GET and POST. Preserve exact jobs, History, queue and files. |
| Escaped, case-folded `pa\u0054H` repeated with `Path` | Accepted the final path and hid the contradictory path. | Refuse without mutation. |
| Unicode-folded `Haſh` repeated with `Hash` | Accepted the final hash and hid the contradictory hash. | Refuse without mutation. |
| Distinct fields and separate ownership entries | Accepted. | Accept, including single folded field names and case-distinct output paths. |
| True map keys `Case`/`case` and `ſ`/`s` | Accepted. | Retain their distinct values through discard. |
| Ordinary invalid draft with key-gap whitespace | Fresh ordinary form rendered, but its submission failed lexical proof. | Submit the actual authenticated fresh form successfully. |
| Ordinary invalid draft with internal or combined whitespace | Fresh ordinary form rendered, but its submission failed lexical proof. | Preserve exact token binding and complete explicit discard. |
| Stale or whitespace-only changed draft token | Stale-content refusal existed. | Refuse exact earlier tokens without changing records or files. |
| Injected History failure for a whitespace draft | Lexical refusal prevented reaching the transaction failure. | Reach the injected failure and roll back exact job and History state. |

The `Path` control combines a Unicode escape with mixed letter case.
The `Haſh` control exercises Unicode long-s folding.
The tests use current authenticated forms, real handlers, a private SQLite database and synthetic source/output bytes.
Success checks retain unknown fields, earlier History and files, append exactly one History row, and leave the recipient unapproved in Review.
The failure checks compare complete raw job/History/preview snapshots, which include persisted queue state.
Provider call counts remain zero.

VERIFIED: The final focused command exited 0 in both packages, including the strengthened whitespace-only token-change case.
Static analysis and scoped formatting exited 0.

```sh
go test -p=1 -run '^Test(EditionReuse|RecordingIdentityApproval|ReleaseArrival|ReleaseReuse|CancelLink|Initial(PreparationSaveCapacity|PreviewResourceRefusal)|ClassicalMappingBypassAndRollback)' -count=1 -timeout=240s ./internal/flow ./internal/web
go vet -p=1 ./internal/flow ./internal/web
gofmt -l internal/flow/edition_recovery.go internal/web/edition_reuse_recovery_test.go
```

`-timeout=240s` sets the final per-package time limit; `-l` lists unformatted files and returned no paths.
A read-only native-driver probe also verified removal of an escaped draft key without changing the retained revision, exit 0.
The probe used `json_remove` with the canonical draft path and the synthetic key `DraftEdition\u0052euse`.
All runs used read-only checkout/cache mounts, disabled networking, prohibited image pulls and temporary build state.
VERIFIED: `git -c safe.directory=/src diff --check` exited 0 in a read-only check container.
Here, `-c` sets process-local configuration; `--check` reports whitespace errors.
No dependency, production state, real source/media or provider service changed.
No browser interaction, independent review, full-suite or live acceptance is claimed.

## Raw outer aliases and current fingerprint contradictions

VERIFIED: Edition-related typed writes now inspect every raw field occurrence before decoding can overwrite or merge it.
The inspection visits only the job, each `LinkPrior` and each linked `Review` structure.
It detects root draft, accepted and retired edition fields, including explicit nulls.
It also detects `LinkPrior.Review.DraftEditionReuse` through repeated, null and Unicode-folded ancestors.
Any repeated effective field in these structures refuses an edition-relevant rewrite, including a proposed first edition save.
Without an actual or proposed edition marker, unrelated legacy decoding behavior remains unchanged.
Values inside genuine maps remain opaque to this struct-field inspection.

```mermaid
flowchart TD
    A[Bounded stored job] --> B[Inspect every root field occurrence]
    B --> C[Visit every LinkPrior object]
    C --> D[Visit every Review object]
    D --> E[Detect direct draft marker]
    B --> F[Detect root draft, accepted or retired marker]
    E --> G[Determine edition relevance]
    F --> G
    G --> H{Relevant and ambiguous?}
    H -->|Yes| I[Refuse without rewriting]
    H -->|No| J[Keep existing typed validation]
    B --> K[Do not fold or interpret free-form map keys]
```

The common `saveJobs` boundary protects competing actions as well as promotion.
`checkInitialReplacement` uses the same raw inspection before selected-record admission and replacement.
Frozen initial approval therefore cannot hide earlier raw evidence behind its unchanged typed last value.
Oversized jobs use native tree ancestry and bounded key names without transferring the full body.
This detects the real linked-review path, not matching names in unrelated maps.
Ordinary approval admission uses that same oversized marker check.
Field-only explicit discard remains separate and retains its existing ambiguity, source/output, transaction and byte limits.

VERIFIED: `checkRecipient` now applies precisely the fingerprint contradiction rule from `recordingIdentityBinding`.
A fingerprint applies only when its source hash matches and its time is nonzero.
If its associated-recording set is nonempty, that set must contain the explicitly selected occurrence recording.
The complete set applies; neither the first result nor the highest score wins.
Missing, stale, undated, empty and unlinked results supply no proof and create no contradiction.
A failed later lookup does not erase applicable retained results.
Matching results still grant no recording identity, field authority or processing consent.
Both edition save and ordinary/frozen initial approval reach this same recipient check before evidence is cleared.

### Regression evidence

| Case | Pre-fix result | Corrected result |
| --- | --- | --- |
| Repeated canonical or Unicode-folded outer draft, earlier unsupported or invalid evidence, later valid draft | Ordinary and frozen initial approval erased earlier evidence. Eight cases failed. | Refuse; retain exact body, History, preview, files and queue. |
| Earlier linked-review draft overwritten by a null ancestor | Real Skip saves erased hidden evidence, including oversized and Kelvin-sign ancestor aliases. | Refuse; oversized records retain capacity admission. |
| Repeated or escaped/case-folded Review ancestors | Typed saves lost earlier raw evidence. | Refuse without normalizing the stored record. |
| Repeated accepted or retired null markers | Bounded typed saves accepted ambiguity. | Refuse as relevant raw edition state. |
| Truly no-edition records | Legacy behavior permitted the save. | Permit bounded and oversized controls, including duplicate ancestors containing only map data. |
| Genuine tag and linked-review maps | Distinct case and Unicode keys remained separate. | Preserve exact keys; marker-like map keys do not activate structural relevance. |
| Current mismatching fingerprint, including retained results after failure | Edition save, ordinary approval and frozen initial approval succeeded incorrectly. Six corrected-input cases failed. | Refuse at the fingerprint boundary with complete state and files unchanged. |
| Matching set, including a lower-scored match after a different recording | Allowed. | Allowed without creating recipient recording identity. |
| Missing, empty, unlinked, stale or undated fingerprint | Allowed. | Allowed; evidence is not promoted to proof. |

The raw-alias command exited 1 before implementation.
The first combined green attempt exposed an incorrect fingerprint test input: its alleged mismatch was the selected recording.
The corrected fixture derives a different recording from another real inventory occurrence and asserts that the identifiers differ.
The corrected fingerprint command then exited 1 against the exact saved pre-fix `edition_reuse.go`, mounted read-only over the checkout.
The checkout's fixed source was not reverted.
That red run isolates the actual fingerprint defect, rather than treating a matching recording as contradictory.

```sh
go test -p=1 -run '^TestEditionReuseSavedFingerprintBoundary$' -count=1 -timeout=180s ./internal/flow
go test -p=1 -run '^TestEditionReuse(RawOuterAliases|RawHiddenLinkAndNullMarkers|RawMapAndNoEditionControls|SavedFingerprintBoundary)$' -count=1 -timeout=180s ./internal/flow
```

The second command exited 0 against the corrected implementation.
Here, `-p=1` selects one package worker; `-run` selects test names; `-count=1` disables cached results; `-timeout=180s` bounds each package.
One immediate post-format attempt reported an unexpected end of the test file.
A subsequent read-only probe found identical, complete host/container file hashes and tails; the retry passed.
The setup failure's cause is NOT CHECKED.

Fingerprint tests write actual synthetic saved evidence through the database, then call real save and approval entry points.
For final initial approval, the test also updates the frozen before-snapshot to match the saved fingerprint.
This simulates an earlier consumer's preview and prevents a stale-member refusal from hiding a missing final contradiction check.
Refusal compares complete raw job/History/preview state, derived queue keys and source/output file hashes.
Successful controls still require independent applicability and processing decisions.

### Final candidate validation

VERIFIED: Final focused flow/web tests, vet and scoped formatting exited 0.
A read-only probe confirmed matching host/container hashes for all four scoped Go files before that run.

```sh
go test -p=1 -run '^Test(EditionReuse|RecordingIdentityApproval|ReleaseArrival|ReleaseReuse|CancelLink|Initial(PreparationSaveCapacity|PreviewResourceRefusal)|ClassicalMappingBypassAndRollback)' -count=1 -timeout=240s ./internal/flow ./internal/web
go vet -p=1 ./internal/flow ./internal/web
gofmt -l internal/flow/edition_save_guard.go internal/flow/edition_reuse.go internal/flow/initial.go internal/flow/edition_authority_review_test.go
```

`-timeout=240s` bounds the final per-package test process; `-l` lists unformatted files and returned no paths.
All runs used read-only source/cache mounts, disabled networking, prohibited pulls and temporary build state.
VERIFIED: The read-only `git -c safe.directory=/src diff --check` also exited 0 for this candidate.
Here, `-c` sets process-local configuration; `--check` reports whitespace errors.
The current raw inspection is not a general duplicate validator for every nested payload; those retain their own existing validation.
Native oversized inspection may still parse stored data internally and adds no general database-size or execution-time guarantee.

VERIFIED: The final candidate passed a fresh dedicated browser smoke check with its own closed session and synthetic fixtures.
The browser completed login, displayed unchecked edition consent, refused a current fingerprint mismatch and retained exact state.
It then saved an edition decision unapproved after fixture reset and refused a real Skip save with an earlier raw alias.
The fixture verified unchanged jobs, History, previews, source/output bytes and zero provider calls on each refusal.
The application ran in a network-disabled, read-only check container.
A temporary build overlay added the private test fixture without writing the checkout.
A loopback-only proxy carried local requests through the container process; no container network access or image pull was enabled.
The browser allowed only the loopback domain.
This replaces the pre-fix browser status for these bounded checks only.
No responsive-layout, assistive-technology, full-suite, independent-review or live acceptance claim follows.

## Original supplier raw-evidence validation

The edition-only boundary now inspects saved supplier fields before typed decoding can discard evidence.
It retains the exact original identity bytes and the relevant source, membership and approval projection.
It also retains a hash of the whole saved supplier job for integrity checks.
Relevant unknown fields, repeated effective fields, invalid Unicode and inconsistent identity evidence block reuse.
Exact map keys remain distinct. No recipient recording identity or provider observation is created.

The write transaction rechecks the supplier snapshot before saving the recipient.
A supplier byte change can make the decision stale even when its revision did not change.
Membership classification scans saved jobs, and any job above 524,288 stored bytes blocks edition reuse.
This conservative bound also applies to unrelated jobs because their membership cannot be classified within the bound.
It does not change ordinary approval without edition reuse or unrelated release-value lookup.

The first supplier regression run failed before correction; the retained log is `/tmp/music-flow-edition-supplier-red.AWsUgB`.
Two implementation workers stopped without final reports. Their partial changes remained in the checkout.
The resulting candidate passed `go test -p=1 -count=1 -timeout=600s ./...` and `go vet -p=1 ./...`.
Both exited zero in offline containers with read-only checkout and cache mounts and a two-gibibyte limit.
Focused race checks also passed for raw supplier flow tests and edition web tests.
Those checks used the existing `golang:1.27.3-bookworm` image, no network or pulls, and a three-gibibyte limit.
The race commands were `go test -race -p=1 -run '^TestEditionReuseRawSupplier' -count=1 -timeout=300s ./internal/flow` and `go test -race -p=1 -run '^TestEditionReuse' -count=1 -timeout=300s ./internal/web`.
The `-race` flag enables Go's data race detector.
The original reviewer and an independent combined reviewer found no remaining actionable issues.
A fresh synthetic browser check passed at 390 and 1,440 pixels, including invalid supplier refusals and explicit discard.
The check used generated text files, fake transports and no publication worker. Its file and queue manifests stayed unchanged.
Its retained report is `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-supplier-31d901-0_tba3fu/report.txt`.
Temporary logs and screenshots can expire; this document records their scope and result.

## Explicit limitations

Source hashing is synchronous and cannot exclude an external writer after a check.
The service cannot verify the truth of human applicability evidence or fetch its referenced material.
The decision approves edition applicability only, not recording identity, original credits or physical inventory truth by catalogue agreement.
A complete multi-supplier authority may exceed the unchanged bound; no supplier can be omitted to make it fit.
Normal release-member loading retains its existing whole-job decoding behavior; this adds no general library-size guarantee.

NOT CHECKED: Full-suite race checks, assistive technology, live providers, real editions, players and production acceptance.
Browser recovery with owned media output or a populated initial review remains unchecked.
