# Conditional first-approval original title

## Outcome and scope

VERIFIED: Both processing approval paths can promote a separately consented conditional title from an exact saved recording identity draft.
The choice creates no new identity-acceptance state and does not approve processing.
It is available only while `Job.Approved == nil`, not during different-identity review.

| Decision | Contract |
| --- | --- |
| Storage | Save a separate `TitleChoice` sibling of `RecordingObservation.IdentityDraft`, never `Job.DraftTitle` or accepted identity. |
| Origin | `recording-identity-draft` means exact saved inspection text, not a successful imported-identifier check. |
| Identity reference | Bind `TitleChoice.Authority` to the complete prospective `AcceptedRecordingIdentity.Reference()`. |
| Complete reference | Include original selection revision, recording result, successful inspection, positions, durations, identity notes and both original identity consent times. |
| Exact occurrence | Derive title, tuple, positions and duration from the saved selected release track, including repeated recording occurrences. |
| Independent title review | Require its own written original-title note and separate unchecked consent. Identity alone supplies neither. |
| Text | Reject invalid text or surrounding whitespace instead of trimming it. Preserve the title note and original consent time verbatim. |
| Evidence | Reuse the validated saved occurrence as title-selection data. Never replace the optional MusicBrainz identifier-check record. |
| Priority | Use existing title priority locally. Preserve manual corrections, including equal text, and independent iTunes priority. |
| Attempts | Keep optional identifier-check status, recording-search status and saved inspection status separate. Failure remains failure. |
| Nonwinner | Retain the independent title choice and exact reference even when iTunes or manual text wins. Invalid choices still block approval. |
| Other authority | Grant no artist, outgoing identifier, relationship, classification, release-layout or classical-mapping authority. |

The smallest sufficient design adds one conditional decision to the existing selected observation and reuses the shared approval constructor.
Shared `titleProblem` and `relationshipDraftIdentity` contracts remain unchanged.
The shared published title-identity consumer refuses this origin instead of treating it as an imported-identifier title review.
The existing published exact-source bridge validates conditional decisions separately, including their historical outcomes.
A broken winning or retained decision cannot gain accepted-identity fallback.
A later independently approved published title remains a separate decision under its existing contract.
No outgoing identifier is created or verified.

## Lifecycle and approval

| Event | Required behavior |
| --- | --- |
| Dedicated save | Save submitted core edits against the earlier displayed proposal before changing dependencies. Save title evidence and generic History atomically. |
| Other ordinary button | Never consume title consent. Keep nonempty pending title text escaped and read-only. Never restore consent checked. |
| Identity discard | Retire its dependent title choice. |
| Recording reselection | Retire the earlier dependent choice, including reselection of the same recording. |
| Every new inspection start | Retire the dependent choice before provider admission, including later inspection failure. |
| Successful nonempty replacement search | Retire the selected observation and its dependent choice. |
| Empty or failed search | Preserve the exact earlier choice and original consent. Keep the new attempt outcome separate. |
| Stale saved resolution | Refuse processing until explicit resolution. Do not turn unchanged earlier provider text into a manual correction. |
| Skip, source change or different identity | Remove current conditional authority. |
| Permitted link cancellation | Restore the exact earlier choice, identity reference, notes and consent time. |
| First processing approval | Revalidate the full reference and exact occurrence, even without a revision change and even for a nonwinning choice. |
| Individual approval | Promote identity, independent title choice, metadata and queue state with the existing single job/History transaction. |
| Initial preparation and preview | Freeze the exact proposed decision and original timestamps, separately from proposed accepted identity and outgoing metadata. |
| Initial application | Exactly reconstruct the whole selected set. Recheck sources, membership, decisions and ordinary gates. Commit or roll back jobs, History and preview consumption together. |
| Rebuild | Reuse the approved title and original independent evidence without a provider request. |
| Same-identity source upgrade | Retain historical evidence without granting current-source lookup or processing permission. |

Source/output integrity, profile selection, completed-import confirmation and separate processing consent remain mandatory.
The existing per-observation, accepted-snapshot, projected-job and initial aggregate limits remain unchanged.
Overflow refuses the operation without truncating evidence, deleting unrelated decisions or increasing limits.
The ordinary request boundary retains authentication, origin checks, body-only singleton fields and existing request-size limits.
The new ordinary action is `/review/recordings/title`.
Controls name the choice as conditional and unapproved.
Review, frozen initial detail and History distinguish proposed evidence from approved evidence.

## Validation

VERIFIED: Focused synthetic regressions and scoped static analysis passed on the final implementation.
VERIFIED: The tests cover both processing paths, exact repeated occurrences, independent consent, priority, equal manual text and failed optional checks.
VERIFIED: They cover nonwinning published consumers, first-only enforcement, stale/unversioned evidence, lifecycle, link cancellation, atomic rollback and initial selection.
VERIFIED: They cover unchanged limits, protected ordinary forms, pending text, escaping, synthetic publication without generated identifiers and rebuild.
VERIFIED: The complete reference regression caught a missing-reference fallback during source review; the corrected implementation refuses it.

For these commands, `-run` selects tests, `-count=1` disables saved results and `-timeout` bounds each package process.
For formatting, `-l` lists unformatted files; an empty-output assertion decides success.
The checks used pinned Go 1.27.3 in local `music-flow-check:dev`, with no network or image pull.
Checkout and dependency-cache mounts were read-only. Temporary container storage held synthetic fixtures and build caches.

| Exact check | Result |
| --- | --- |
| `go test -run '^(TestRecordingTitle\|TestRecordingIdentity\|TestTitle\|TestPublishedTitle\|TestPublishedRelationship\|TestRelationship\|TestDifferentRelationship\|TestReleaseLayout\|TestClassicalMapping\|TestClassification\|TestInitial\|TestRecordingSearch\|TestRecordingInspection\|TestTrackCorrection\|TestLink)' -count=1 -timeout=300s ./internal/flow ./internal/web` | VERIFIED: Exit 0; flow 122.690 seconds, web 83.563 seconds. |
| `go vet ./internal/flow ./internal/web` | VERIFIED: Exit 0 on the final implementation. |
| `gofmt -l` for all 17 affected Go files, with an empty-output assertion | VERIFIED: Exit 0; no unformatted files. |
| Private mutation: allow an empty conditional title reference to use accepted-identity fallback | VERIFIED: The intended regression failed on the unsafe implementation. |
| Private mutation: bypass conditional-choice validation during explicit resolution | VERIFIED: The invalid nonwinner regression failed on the unsafe implementation. |

Both negative probes changed disposable container copies, not the checkout.
Synthetic transport responses replaced providers; no live provider was called.
Source/output fixtures were private and synthetic; no real media or production state was accessed.
No branch change, staging, commit, push, image publication or deployment was performed.

The combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
Focused conditional-title, recording-identity and published-title race checks passed in both packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.
An independent review reported no remaining findings.

A private browser check used synthetic audio and a local fake provider.
The dedicated title action refused missing consent and retained the submitted evidence as escaped text.
Separate title consent saved the conditional choice; separate processing consent then published the exact synthetic title.
History retained the identity and original-title evidence separately.
The checked pages fit 390-pixel and 1,440-pixel viewports.
The browser session and task-owned container were closed after the check.
The browser check covered individual approval; initial-library approval remains covered by offline tests.

Assistive-technology, live-provider, real-edition, real-media, player and production acceptance remain unverified.
Source hashing remains synchronous and cannot exclude an external write after its final check.
This slice does not complete automatic matching, future-import approval or the required full first release.
