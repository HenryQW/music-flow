# Recording selection and release inspection

## Bounded plan

1. Bind explicit selection to one exact retained search list, current review and actual source bytes.
2. Add a separate fresh release inspection through the existing bounded layout client.
3. Preserve lifecycle boundaries, initial-review limits and ordinary-form inputs.
4. Run focused offline synthetic checks and static analysis; record actual evidence below.

## Observation rules

| Operation | Exact rule |
| --- | --- |
| Eligibility | First approval or explicitly different-identity Review, without pending work. |
| List identity | Hash source path/version, retained query, receipt time, receipt revision and every exact retained result. Never use the latest search-attempt number. |
| Selection | Require the current revision and exact list token plus exactly one listed recording identifier. Copy only the server's saved result. |
| Request separation | Selection sends no provider request. Inspection requires its own explicit ordinary-form action. |
| Release input | Accept one bare 36-character MusicBrainz identifier, with uppercase normalized to lowercase. Refuse addresses, spaces and other syntax. |
| Inspection binding | Bind exact selection, current revision, source path/version and inspection attempt. Recheck actual bytes before requests, retries and acceptance. |
| Retention | Keep the latest incomplete/failed attempt separate from the last successful observation, including its release, attempt and time. |
| Search retention | Failed and empty searches keep the selected retained list and observation. A newly received nonempty list clears both. |
| Reselection | Every explicit selection replaces this observation path and clears its earlier inspection, even for the same recording. |
| Layout | Use `releaseLayout`, `checkLayoutCollections` and `fullLayout` unchanged. Keep every supported release-track position, its exact title and both identifiers. Repeated recordings remain separate. |
| Matching positions | Highlight every saved recording reference without selecting a release track. A separate [identity draft](RECORDING-IDENTITY.md) requires explicit choice and independent consent. |
| Authority | Establish no exact edition, source/recording identity, original credit, completed import or permission to process. |
| Other state | Preserve imported/approved tags, other provider evidence, identity authority, membership, profile, files and queues. Save submitted core edits unapproved. |
| Lifecycle | Source changes, identity decisions, Skip, approval and linking clear the nested path. Valid approval first retains a complete separate identity snapshot. Exact permitted cancellation restores the prior review. |

The list hash supplies snapshot identity, not authentication.
The receipt revision changes only when a nonempty result list is accepted.
Earlier saved lists without that field retain their exact receipt time and content in the token.
Existing sign-in, request-forgery protection and revision checks protect the ordinary forms.
No submitted provider text supplies provenance.
Display reads saved evidence; it does not recheck source bytes or establish current catalogue truth.
Observed media do not independently prove a complete edition inventory.

```mermaid
flowchart LR
  A[Exact retained search list] --> B[Explicit recording selection]
  B --> C[Unapproved selection only]
  C --> D[Separate bare release identifier and inspect action]
  D --> E[Save incomplete attempt and retain old observation]
  E --> F[Shared admission and fresh paced layout request]
  F --> G[Recheck source, revision, selection and attempt]
  G --> H[Complete supported saved layout and all recording references]
  F --> I[Visible failure with separately labelled earlier observation]
  H --> J[Separate independently consented identity draft and processing approval]
```

## Bounds and initial reviews

Retain at most 131,072 encoded bytes for the entire selected-recording path, including any earlier successful observation.
Each save on this path must fit the existing 524,288-byte per-job initial-review limit after normal revision and review invalidation.
Refuse excess data without truncation or removal of unrelated decisions.
The shared transport still limits response bytes to 4,194,304.
The existing layout supports at most 100 observed media and 1,000 positions, subject to the smaller retained-byte limit.
A structurally supported response can therefore be too large to save.

The nested path serializes with the job and exact initial-review snapshots.
Observation alone supplies no approval input and final approval clears it.
A separate nested identity draft requires exact revalidation before either approval path can promote it.
An invalid draft blocks approval until review or explicit discard.
Initial preparation and selection retain their unchanged aggregate, per-record and frozen-preview checks.
Saving selection or an inspection attempt invalidates an earlier complete initial review through the existing revision rule.
A frozen initial selection becomes stale; it never inherits newer observations.

## Forms and failures

Each action accepts one current revision and one exact action token, with no query-string fields.
Singleton fields cannot repeat; unrelated ordinary multi-choice groups retain their existing behavior.
Unknown fields are refused except offered ordinary fields and valid identifier/optional-tag controls.
All provider evidence and rejected fields are escaped.
Unrelated pending inputs stay unsaved in the response; stale or malformed inputs stay read-only.
The release input is optional for other actions, including ordinary approval and complete initial-review saving.

An incomplete attempt persists before waiting and never implies an active request after restart.
Late results cannot overwrite a newer selection, request or source decision.
A failed write leaves the earlier durable state; it cannot promise a newly saved failure message.
Source hashing remains synchronous and cannot exclude a later external write.

## Evidence and limits

VERIFIED: The combined offline checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
The checks used synthetic fixtures, a read-only checkout and dependency cache, and a three-gibibyte container limit.
Focused recording-search and inspection race tests passed in both flow and web packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.

An independent review found two rejected-input defects.
Focused regressions failed before correction and passed after it.
A subsequent independent review reported no remaining findings.

A private browser check used synthetic audio and a local fake provider.
At 390 and 1,440 pixels, the layout kept two occurrences of one recording separate.
Provider text remained escaped, and rejected approval retained an unsaved release identifier.
The session and task-owned container were closed after the check.
Screen-reader, scripts-disabled and physical-device behavior remain unverified.

No live provider, real-media, player, deployment or production acceptance is claimed.
The separate [unapproved identity draft](RECORDING-IDENTITY.md) now records independent recording and edition/inventory evidence.
Fresh recording-specific observations retain exact supplied release-track durations for that draft.
Older observations stay readable but need fresh inspection before drafting identity.
Both approval paths now retain complete valid identity evidence through the separate [identity promotion rules](RECORDING-IDENTITY.md).
Observation alone still supplies no authority.
