# Published title-priority lookup from accepted identity

## Scope

Accepted recording identity permits an exact MusicBrainz lookup only inside the existing published title-priority refresh.
Identity supplies neither original-title evidence nor consent.
The implementation reuses the strict published relationship identity and supported inventory contracts without authorizing their other callers implicitly.

| Boundary | Rule |
| --- | --- |
| Current source | Require published approval, no pending publication, actual unchanged source bytes and intact owned output. |
| Accepted-only permission | Require the original accepted path, hash and measured duration to match the current approved source. |
| Retained evidence | Validate original recording, complete inspection, exact tuple, metadata, binding, independent written evidence and both original consents. |
| Contradictions | Refuse conflicting identifiers, positions, totals, applicable observations, fingerprints and separately reviewed title authority. |
| Legacy title review | Preserve valid separately reviewed title authority, including historical same-identity upgrades and source links. Never bypass broken or conflicting authority. |
| Fresh lookup | Bypass cache and validate the complete supported inventory before offering the exact accepted release-track occurrence. |
| Repeated recordings | Select the exact accepted release track, not another occurrence of the same recording. |
| Durations | Require the selected fresh duration within three seconds. Treat a nonselected zero as unknown, not a conflicting positive duration. |
| Priority | Retain displayed source order, bounded admission, pacing, retries, visible failures and stopping at the first eligible title, including unchanged text. |
| Binding | Bind the complete lookup authority, including notes and consent times. Recheck after admission, pacing and responses, and at application. |
| Changed authority | Discard late results and refuse stale application, including authority changes without a revision increment. |
| Title approval | Require an independent selected changed title, new written original-title evidence and separate unchecked consent. |
| Equal text and manual titles | Create no new provenance for equal text. Never refresh manual title corrections. |
| Persistence | Save a separate `TitleChoice` and the exact accepted snapshot reference. Keep full identity evidence once on the job. |
| Capacity | Keep the 131,072-byte accepted evidence and 524,288-byte projected job limits at admission, preview completion and application. |
| Replacement | Commit title approval, queue and History transactionally. Retain output until normal validated replacement. Never write source bytes. |

The preview outcome's `Authority` identifies lookup permission, not a title decision.
An accepted-only preview contains no synthesized `TitleChoice`, identity note copied as title evidence or new identity consent time.
`TitleChoice.Authority` references the exact retained accepted snapshot after independent title approval.
A reference identifies evidence; it is neither authentication nor consent.

```mermaid
flowchart TD
  A[Published current-source approval] --> B[Exact accepted identity or separately reviewed legacy title]
  B --> C[Bind complete lookup authority]
  C --> D[Fresh complete supported inventory for accepted source]
  D --> E[Exact selected release-track title preview]
  E --> F{Changed title?}
  F -->|No| G[Keep saved title and provenance]
  F -->|Yes| H[Independent original-title evidence and unchecked consent]
  H --> I[Recheck authority, revision, priority, source and output]
  I --> J[Atomic separate title decision, reference and queue]
  J --> K[Validated replacement, original source unchanged]
```

## Lifecycle and exclusions

Restart and rebuild retain the separate title decision and exact accepted reference.
Same-identity upgrades and links retain original evidence but require independent approval of the new source.
An old-source accepted identity alone never authorizes a new-source lookup.
A separately reviewed title can retain its existing historical lookup permission without rebinding the accepted identity to that new source.
A named title refresh preserves an existing exact accepted reference when it independently updates the title decision.
A later iTunes priority winner retains the independently reviewed identity-backed MusicBrainz title decision separately from current title provenance.
Broken retained decisions and broken historical reviewed outcomes refuse fallback.
Different-identity approval clears earlier title and identity authority under the existing lifecycle rules.

The separate [conditional first-title slice](FIRST-TITLE-CHOICE.md) now supports both first-processing approval paths.
Its explicit saved-inspection origin is not a successful imported-identifier check.
Winning and nonwinning choices retain independent title evidence and the complete accepted identity reference.
Published consumers validate that origin separately without changing historical attempt results.
The named imported-identifier title action and shared layout consumers do not accept this origin.
Only the existing exact-current-source published bridge can request fresh evidence from its accepted identity.
An unrelated source upgrade cannot inherit that lookup permission.
All other ordinary first-approval and named title eligibility gates remain unchanged.
Accepted identity alone cannot authorize shared release-layout or classical mapping consumers.
Identity permission supplies no identifier verification, artist or relationship credit, completed-import consent or processing approval.
No provider, dependency, automatic matching, movement inference or release-shared field is added.
Other providers, artwork, lyrics and complete field priority remain outside this slice.

Native headings, labels and disclosure controls distinguish lookup identity from the independent title decision.
Templates escape evidence, titles and references.
Title selection and original-credit consent start unchecked.
Rejected consent never returns checked.

## Invalid release response failures

`releaseLayoutResponseError` marks invalid provider response data only after successful transport.
The release parser classifies malformed data, unsupported layouts and inventory limits at that boundary.
It preserves existing specific diagnostic text without saving the response body.
Title-priority refresh saves this MusicBrainz failure and can try an independently eligible lower-priority title.
The failure remains visible after restart beside the offered fallback title.

Local dispatch, cancellation, source and changed-authority errors remain fatal.
The title action rechecks context and current authority before it considers fallback.
The response marker differs from `ProviderError`, the existing provider request failure type.
Relationship and inspection refusals keep their earlier return behavior.
Release capture still refuses invalid data and retains earlier evidence.
Supported inventory, response-size and projected-record limits remain unchanged.

## Bridge validation before response-failure correction

Synthetic regressions cover identifier-free preview, independent title consent, transactional failure and validated audio replacement.
They cover exact source/path/version, retained same-identity title authority, malformed or conflicting evidence and changed authority without revision increments.
They also cover complete inventories, repeated recording occurrences, priority, equality, manual protection, admission, pacing, retries and capacity refusal.
The ordinary-form regression checks protected actions, escaped evidence, independent unchecked consent and separately retained History evidence.
Its saved-state fixture does not claim audio publication; flow tests publish synthetic media.

Checks use the documented local `music-flow-check:dev` container and pinned Go 1.27.3.
Checkout and dependency-cache mounts are read-only.
Network access and image pulls are disabled.
Temporary container storage holds build caches and synthetic files.

Here, `-run` selects tests, `-count=1` disables saved results, and `-timeout` limits each package's test process.
For formatting, `-l` lists unformatted Go files.
VERIFIED: These offline checks passed on this implementation.

| Check | Result |
| --- | --- |
| `go test -run '^(TestPublishedTitle\|TestPublishedRelationship\|TestRelationship\|TestDifferentRelationship\|TestTitle\|TestRecordingIdentity\|TestReleaseLayout\|TestClassicalMapping\|TestTrackCorrection\|TestInitialPrepareRestartExactSelectionAndPublication\|TestInitialCompleteInputsAndSeparateDrafts)' -count=1 -timeout=240s ./internal/flow ./internal/web` | Exit 0 on the final candidate; flow 96.950 seconds, web 48.422 seconds. |
| `go vet ./internal/flow ./internal/web` | Exit 0 on the final candidate. |
| `gofmt -l` for all ten changed Go files | Exit 0; no unformatted files on the final candidate. |
| Private mutation: ignore a different recording at another inventory position | The intended regression failed because the incorrect implementation offered a title. |
| Private mutation: reference only the accepted binding, not its full evidence | The intended regression failed because changed retained written evidence gained fallback permission. |

VERIFIED: The approved-metadata refusal regression failed before the title-specific validation and passed in the final combined run.
The additional validation leaves relationship and layout contracts unchanged.
Both mutation probes used disposable container copies, not checkout edits.
Every media and provider fixture was synthetic.
No live provider or production mount was used.

The final combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
Focused published title, relationship and release-layout race checks passed in both packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.

A private browser check used synthetic audio and a local fake provider.
It published a track, previewed a changed title and required separate original-title consent.
After approval, the worker published the synthetic replacement and History retained both evidence records.
The title and evidence rendered as text, not markup.
The first phone-width History check exposed horizontal overflow: 537 pixels at a 390-pixel viewport.
After the wrapping correction, History measured 390 pixels at the same viewport and 1,440 pixels on desktop.
A 2,000-character unbroken evidence string also fit the phone viewport in a local browser layout probe.
The browser session and task-owned container were closed after the checks.

Live providers, real media, real edition evidence, production, deployment, player and assistive-technology behavior remain unverified.
Source hashing cannot exclude an external write after its final check.

## Response-failure correction validation

VERIFIED: The malformed-response regression failed before correction and passed afterward.
Before correction, one MusicBrainz request returned `unexpected end of JSON input`; no iTunes request occurred.
After correction, both independently authorized requests ran once.
Restart retained the exact MusicBrainz failure and offered iTunes title without changing approval or identity.

| Exact command or check | Result |
| --- | --- |
| `go test -run '^TestPublishedTitleInvalidReleaseFallback$' -count=1 -timeout=60s ./internal/flow` before correction | Exit 1; the malformed response stopped fallback. |
| The same command after correction | Exit 0; flow 0.007 seconds. |
| `go test -run '^(TestPublishedTitle\|TestPublishedRelationship\|TestRelationshipRefresh\|TestReleaseLayout\|TestRecordingInspection)' -count=1 -timeout=180s ./internal/flow ./internal/web` | Exit 0 on the completed correction; flow 46.539 seconds, web 11.766 seconds. |
| `go vet ./internal/flow ./internal/web` | Exit 0 on the completed correction. |
| `gofmt -l internal/flow/release_layout.go internal/flow/published_title_refresh.go internal/flow/published_title_provider_failure_test.go` with an empty-output assertion | Exit 0; no unformatted files. |

The final selection includes malformed, unsupported, typed-decode and invalid-identity response failures.
It checks exact persisted failure text and independently eligible fallback after restart.
Fatal regressions cover local dispatch, source-read failure, cancellation and changed authority without a revision increment.
The relationship regression preserves its error return and refuses recording requests after invalid release data.
Related layout, inventory-limit and inspection checks retain their existing refusal behavior.
These checks used the same offline, read-only container and synthetic fixtures described above.
Broader acceptance exclusions remain unchanged.
