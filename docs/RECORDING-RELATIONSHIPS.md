# First-approval relationship observation only

## Delivered scope

This explicit action saves an UNAPPROVED observation, not enrichment.
It creates no field selection, original-credit consent or processing permission.
A [separate second slice](CONDITIONAL-RELATIONSHIPS.md) can select supported observed fields with independent evidence and consent before first processing approval.
The observation request itself still consumes no field consent.

| Boundary | Contract |
| --- | --- |
| Eligibility | Require `Job.Approved == nil`, current Review, `CanLookup()` and no pending work. |
| Separate identity | Require an already saved, independently evidenced recording identity draft with both original consents. |
| Ordinary action | Use **Request UNAPPROVED relationship observation only** at `/review/recordings/relationships`. |
| Storage | Keep `RecordingObservation.RelationshipObservation` separate from `IdentityDraft` and `TitleChoice`. |
| Binding | Bind source path/hash, original start revision, attempt generation and the complete prospective `AcceptedRecordingIdentity.Reference()`. |
| Complete reference | Include original notes, consent times, selection revision, recording result, complete successful inspection, durations and nonselected positions. |
| Fresh inventory | Save every supported fresh position, separate recording/release-track identifiers, totals, exact titles and supplied durations. |
| Exact recording | Require the exact requested returned recording identifier; save its complete supported direct recording/work relationship evidence. |
| Authority | Supply no accepted field provenance, title resolution, role/work decision, layout, classification or classical mapping authority. |
| Requests | Reuse existing fresh release and exact recording operations, bounded parsers, pacing, timeout, one transport retry and two-job admission. If the performed work has a parent, request up to eight exact work relationship lists. |
| Limits | Keep 131,072 encoded selected-observation bytes and 524,288 encoded job bytes. Check current and projected state. |

The application saves core edits against the earlier displayed proposal before it retires this path's previous relationship observation.
It saves an incomplete attempt before provider admission.
It preserves the identity draft, conditional title, protected edits and independent legacy relationship decisions.
Every saved decision invalidates prepared initial review through the existing save contract.

```mermaid
flowchart TD
    A[Separately saved exact identity draft] --> B[Explicit observation request]
    B --> C[Save core edits and incomplete attempt]
    C --> D[Shared bounded admission and pacing]
    D --> E[Fresh complete supported inventory]
    E --> F[Compare every position and supplied duration]
    F --> G[Request exact bound recording]
    G --> H[Fetch bounded parent work lists when present]
    H --> J[Save complete UNAPPROVED observation only]
    J --> I[Read-only escaped display]
```

## Revalidation and failures

The application rechecks actual source bytes, owned output, first-only eligibility, job revision, attempt generation and complete identity reference.
It repeats these checks after admission and pacing, before every send/retry, between requests, after responses and at result/failure save.
A changed reference without a revision change still refuses the operation.
A late response cannot attach evidence or a failure to changed authority.
It cannot send the recording request after a failed inventory or authority check.

Every independently reviewed position, recording, release track and total must agree, including repeated recording occurrences.
The selected fresh duration must be positive and within three seconds of the source, inclusive.
Other durations compare only when both saved and fresh values are positive.
Malformed or unsupported inventory refuses the recording request.
The exact returned recording identifier must equal the requested identifier.

Cancellation, local state errors and provider failures remain failures, never valid observations.
A refused complete result is not retained partially or truncated to fit.
A bounded failed attempt replaces its incomplete state when that failure fits.
If even the bounded failure cannot fit, the incomplete attempt remains and the response reports refusal.
Earlier results never return after failure or overflow.
Job and History writes commit together or roll back together.
A failed result write keeps the already saved incomplete attempt, not an earlier completed result.

## Lifecycle and ordinary forms

| Event | Observation behavior |
| --- | --- |
| New relationship request | Retire only the earlier relationship observation and its dependent conditional field choice before admission. |
| Identity discard or recording reselection | Retire the dependent observation. |
| New identity inspection start | Retire it even if the inspection later fails. |
| Successful nonempty replacement recording search | Retire it with the old selected recording. |
| Empty or failed recording search | Preserve the exact prior observation, identity notes and consents. |
| Scanned source change or Skip | Retire the selected recording path and observation. |
| Restart | Retain completed, failed or incomplete saved state without a request. |
| Source link | Retain the exact prior review only in the existing cancellation snapshot. Grant no observation authority to the linked approval. |
| Permitted exact link cancellation | Restore the complete prior review without rebinding consent or the attempt's original revision. |
| Late in-flight result after link/cancellation | Refuse it because the original request revision changed. |
| Ordinary or reviewed-initial approval | Without a separate valid conditional field selection, never promote this observation into accepted provenance. Keep identity and title authority separate. |

The action uses the existing ordinary form without a new consent control or writable provider text.
Its named button alone requests observation.
Other buttons reject that action field and never consume it.
Existing pending identity, conditional-title and relationship notes remain escaped and unsaved through ordinary actions and initial preparation.
Rejected consent never returns checked.
Legacy title-backed first/different-identity relationship routes remain separate and unchanged.

Authentication, request tokens, origin checks, body-only singleton fields, mixed-action refusal and the 328,436-byte main-form limit remain mandatory.
Stale and repeated inputs stay read-only instead of attaching to current evidence.
Read-only display sends no request.
Native headings, a named keyboard-focusable inventory table and a disclosure expose complete supported evidence.
Existing wrapping styles protect long identifiers, references and serialized evidence.

## Validation and remaining gaps

VERIFIED: Focused offline synthetic regressions, formatting and package static analysis passed.
All provider responses and source/output fixtures in these checks are synthetic.
No live provider, production state or real media was accessed.

The tests cover explicit identifier-free success, independent first-only/shared gates and complete evidence retention.
They cover changed other positions, repeated recordings, zero/missing durations, exact duration boundaries and malformed inventory refusal before recording lookup.
They change source bytes, output bytes, notes, consent, nonselected evidence, scope and generation without a job revision change.
These changes occur across admission, dispatch, pacing, release/recording retries, both responses and the final save boundary.
Other checks cover cancellation, deadline, bounded retry, capacity refusal, job/History rollback, retirement, retained searches, restart and exact link cancellation.
Protected ordinary forms cover authentication, origin, request tokens, query/body mixing, duplicate/mixed actions, body limits, escaping, pending text and initial preparation/approval.

Checks used local `music-flow-check:dev`, Go 1.27.3 and no image pull or network access.
The checkout and existing dependency-cache volume were read-only.
Temporary container storage held build caches and synthetic fixtures.
The container environment was `GOPATH=/cache GOCACHE=/tmp/go-build GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local`.
These variables select dependencies, temporary build storage, disabled module/checksum downloads and the installed toolchain.

Here, `-run` selects tests, `-skip` excludes completed tests, `-count=1` disables saved results and `-timeout` bounds each package process.
For formatting, `-l` lists unformatted files; an empty-output assertion decides success.

| Exact package command | Result |
| --- | --- |
| `go test -run '^(TestRecording\|TestRelationship\|TestDifferentRelationship\|TestPublishedRelationship\|TestPublishedTitle\|TestReleaseLayout\|TestClassification\|TestClassicalMapping\|TestInitial\|TestLink)' -count=1 -timeout=300s ./internal/flow` | VERIFIED: Exit 0; 105.645 seconds. |
| `go test -run '^(TestRecording\|TestRelationship\|TestDifferentRelationship\|TestPublishedRelationship\|TestPublishedTitle\|TestReleaseLayout\|TestClassification\|TestClassicalMapping\|TestInitial\|TestLink)' -skip '^TestRecordingRelationship' -count=1 -timeout=300s ./internal/web` | VERIFIED: Exit 0; 53.956 seconds. |
| `go test -run '^TestRecordingRelationship' -count=1 -timeout=120s ./internal/web` | VERIFIED: Exit 0; 5.533 seconds on the corrected complete selection. |
| `go vet ./internal/flow ./internal/web` | VERIFIED: Exit 0. |
| `gofmt -l` for the twelve touched Go files, with an empty-output assertion | VERIFIED: Exit 0; no unformatted files. |

Earlier development checks exposed an incorrect test type and two mixed-action fixtures without their existing button fields.
The fixtures were corrected without weakening request protection.
The previously unsuccessful web selection then passed.
No branch change, staging, commit, push, deployment or image publication was performed.

The combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
Focused recording-relationship, identity and conditional-title race checks passed in both packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.
An independent source review reported no remaining findings.

A private browser check used synthetic audio and a local fake provider.
It saved a recording identity and requested the unapproved relationship observation.
A pending original-title note stayed escaped and unsaved; its separate consent stayed unchecked.
The observed inventory fit a 390-pixel viewport and used a keyboard-focusable table.
The browser session and task-owned container were closed after the check.
The initial browser output-directory emptiness assertion was invalid: application startup creates output directories and a lock file.
The offline observation regression compares the complete source and output fixture state before and after the action.

Desktop layout, screen-reader, physical-device, live catalogue, real edition, real media, player and production acceptance remain unverified.
Source hashing remains synchronous and cannot exclude another writer after its final check.
This slice adds no field selection, credit consent, title change, identifiers, metadata, queue, processing, relationship promotion or automatic request.
It adds no new shared authority, external operation, dependency, retry layer or increased limit.
This observation-only slice does not deliver identifier-free relationship enrichment or complete the required first release.
The separate conditional field slice adds only the explicitly reviewed selections described in [its contract](CONDITIONAL-RELATIONSHIPS.md).
