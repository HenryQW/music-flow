# Published relationship lookup from accepted identity

## Scope

A separately accepted recording identity can authorize one exact MusicBrainz relationship lookup for its original approved source.
Identity never supplies original-credit evidence, field consent or permission to process a new source.
The existing independently reviewed title path remains available.

| Boundary | Rule |
| --- | --- |
| Published source | Require current-source approval, the original accepted source path and hash, and unchanged measured duration. |
| Accepted evidence | Revalidate the complete snapshot, original notes, independent consents, selection, inspection binding, exact tuple and supported inventory. |
| Contradictions | Refuse conflicting approved/imported identifiers, positions, known totals, saved MusicBrainz observations, title authority or fingerprint evidence. |
| Legacy title authority | Preserve separate reviewed title authority. Never bypass a broken winner or a conflicting saved reviewed outcome. |
| Shared consumers | Accepted identity alone does not authorize release layout or classical mapping. Independently approved title decisions remain separate authority. |
| Fresh inventory | Read the complete supported release layout without cache. Compare every accepted position, release-track identifier, recording and total. |
| Durations | Require a strictly positive chosen-track duration within three seconds of the source. Compare other inventory durations only when both are positive; zero is unknown. |
| Recording request | Request relationships only after inventory validation, and only for the exact bound recording. |
| Files and concurrency | Keep existing actual source, owned-output, revision, admission, pacing and late-result checks. |
| Authority binding | Hash the exact authority used for lookup. Source-mismatched snapshots stay historical evidence only. Recheck the reference after waits and responses, and at application. |
| Field permission | Composer, Conductor and Work retain independent offered-field choices, written original-credit evidence and separate unchecked consent. |
| Protected values | Keep manual corrections, immutable classical composers and designated identifier/uncertain fields protected. |
| Persistence | Keep full accepted identity once on the job. Preview and independently approved role/work evidence retain its exact authority reference. |
| Capacity | Retain the 131,072-byte accepted-identity and 524,288-byte projected-job limits, including new preview and selected-field evidence. Refuse without truncation. |
| Publication | Queue only explicitly selected fields. Keep old output until normal validated replacement. Never write source bytes. |

A reference hash identifies evidence; it is not authentication or consent.
Earlier relationship previews without this reference require a new preview.
Existing approved role/work decisions remain unchanged.
A returned title is observation only and never becomes a `TitleChoice` through this path.
Known identifiers can contradict identity but never supply missing lookup permission.
Same-identity upgrades and source links retain original evidence without changing its path, version or original consents.
A source-mismatched snapshot cannot authorize the accepted-identity lookup, but does not veto independently valid legacy title authority.
Its complete historical evidence must still validate and agree with that authority; malformed or conflicting evidence cannot gain fallback permission.
Without valid legacy title authority, the old-source accepted snapshot remains blocked.
Existing legacy title lookup eligibility keeps its prior lifecycle rules.

```mermaid
flowchart TD
  A[Published current-source approval] --> B[Revalidate exact retained identity and contradictions]
  B --> C[Fresh complete supported release layout]
  C --> D[Compare every accepted inventory position]
  D --> E[Exact bound recording relationships]
  E --> F[Preview only: no metadata or credit consent]
  F --> G[Independent field choices, written credits and unchecked consent]
  G --> H[Recheck files, revision and exact authority reference]
  H --> I[Save selected provenance and queue validated replacement]
  I --> J[Replace only after validation; source stays unchanged]
```

## Display and exclusions

Refresh shows the accepted source/version, original identity evidence, both original consents and complete retained inspection.
It keeps legacy title decisions separate when present.
Review and History retain the existing complete accepted-identity display.
Saved role/work decisions show their own written credit evidence and exact lookup authority reference.
Go templates escape all displayed evidence.
No identity note or timestamp becomes a field decision.

This relationship bridge adds no original-title authority, first-approval enrichment, initial-library behavior, classical mapping, identifier tagging or automatic matching.
A separate [published title-priority lookup](PUBLISHED-TITLE-IDENTITY.md) now accepts the same exact current-source identity contract.
That lookup requires independent title evidence and consent before it can save a reviewed title decision.
It adds no relationship type, parent-work traversal, movement inference, provider or dependency.
It does not verify the truth of written edition material or establish live catalogue completeness.

## Validation

Focused synthetic regressions cover identifier-free published lookup, independent field approval, full inventory conflicts and stale authority.
They also cover exact source/version, conflicting legacy title authority, protected fields, restart/rebuild, source preservation and projected capacity refusal.
The web regression separates identity and field consent, checks escaped evidence and preserves protected ordinary-form behavior.
The web saved-state fixture is not an audio publication claim; flow tests perform actual synthetic validated replacement.

Checks use the documented offline `music-flow-check:dev` container, with read-only checkout and dependency-cache mounts.
Network access and image pulls remain disabled.
Temporary container storage holds build caches and synthetic files.
VERIFIED: The following focused offline checks passed on this implementation.

| Command or check | Result |
| --- | --- |
| `go test -run '^TestPublishedRelationshipIdentity' -count=1 -timeout=180s ./internal/flow ./internal/web` | Exit 0; flow 8.914 seconds, web 0.021 seconds. |
| `go test -run '^(TestRelationship\|TestDifferentRelationship\|TestTitleRefresh\|TestPublishedTitle\|TestReleaseLayout\|TestTrackCorrection\|TestRecordingIdentity)' -count=1 -timeout=240s ./internal/flow ./internal/web` | Flow passed in 64.741 seconds. Web needed the wording correction below. |
| `go test -run '^(TestPublishedRelationshipIdentityCapacity\|TestRecordingIdentityApprovalDisplayAndProtection)$' -count=1 -timeout=180s ./internal/flow ./internal/web` | Corrected web display test passed in 0.043 seconds. Its flow capacity fixture needed valid bounded comment values. |
| `go test -run '^TestPublishedRelationshipIdentityCapacity/apply$' -count=1 -timeout=180s ./internal/flow` | Corrected capacity fixture passed; the final bridge selection also passed both capacity cases. |
| `go vet ./internal/flow ./internal/web` | Exit 0. |
| `gofmt -l` for the six affected Go files | Exit 0; no unformatted files. |
| Temporary mutation: ignore another inventory recording | Regression failed because the wrong implementation requested relationships. |
| Temporary mutation: bind only the tuple, not retained evidence | Regression failed because the wrong implementation accepted changed consent without a revision change. |

Here, `-run` selects test names, `-count=1` disables saved results, and `-timeout` bounds each test process.
Both mutation probes used private container copies; the checkout remained read-only.
The combined related command exposed one changed display phrase, not a permission failure.
The correction retained the established plural identifier warning; the targeted web rerun passed.
Capacity development also exposed an invalid oversized single-comment fixture; bounded individual values corrected that test.
VERIFIED: Final formatting, bridge tests and static analysis passed together.
NOT CHECKED: Live providers, real media, deployment, player and assistive-technology acceptance.
See [operations](OPERATIONS.md#musicbrainz-relationship-refresh) and [accepted identity](RECORDING-IDENTITY.md).

## Retained legacy authority and unknown durations

VERIFIED: The regression tests failed before these corrections and passed afterward.

| Observable case | Before correction | After correction |
| --- | --- | --- |
| Published, explicitly approved same-identity upgrade with retained accepted and separately reviewed title evidence | Refused legacy relationship preview. | Legacy preview, independent Work approval and validated publication pass; original evidence stays unchanged. |
| Published, explicitly approved same-identity source link with the same retained authorities | Refused legacy relationship preview. | The same complete legacy refresh passes without promoting old-source accepted evidence. |
| Old-source accepted evidence without valid legacy review | Refused. | Still refused; malformed snapshots, conflicting tuples and broken title authority also remain refused. |
| Nonselected fresh length zero, with an accepted six-second observation | Refused as a duration conflict. | Treats zero as unknown and requests only the exact selected recording. |
| Selected fresh length zero, with other supplied lengths agreeing | Refused. | Still refuses before requesting relationships. |

The before-correction command was `go test -v -run '^TestPublishedRelationship(RetainedLegacyAfterSourceChange\|FreshZeroDuration)$' -count=1 -timeout=180s ./internal/flow`.
Here, `-v` includes individual test results.
It exited 1 with both legacy cases and the nonselected-zero case failing; the selected-zero refusal passed.

VERIFIED: The corrected candidate passed these focused checks in the same offline, read-only check container.

| Check | Result |
| --- | --- |
| `go test -run '^(TestPublishedRelationship\|TestRelationshipRefresh\|TestRelationshipIdentity\|TestRecordingIdentityApprovedLifecycle\|TestRecordingIdentityLinkAndCancellation)' -count=1 -timeout=180s ./internal/flow ./internal/web` | Exit 0; flow 22.987 seconds, web 0.020 seconds. |
| `go vet ./internal/flow ./internal/web` | Exit 0. |
| `gofmt -l` for the three affected Go files | Exit 0; no unformatted files. |

Synthetic source fixtures and in-memory responses supplied every provider observation.
The prior identity-promotion full-suite, static-analysis and synthetic browser evidence remains recorded in [the identity document](RECORDING-IDENTITY.md#promotion-validation-and-remaining-gaps).
The corrected combined checkout passed `go test -count=1 -timeout=420s ./...` and `go vet ./...`.
Focused published relationship, relationship refresh and identity race tests passed in both packages.
The race binaries were built in the pinned Go image and run in the offline audio check image.

A private browser check used synthetic audio and a local fake provider.
It published a synthetic track, displayed accepted identity and previewed the exact recording's relationships.
Composer, Conductor, Work and original-credit consent started unchecked.
The browser required separate credit consent before it accepted the selected Composer field.
The worker then published the synthetic replacement.
At 390 and 1,440 pixels, the checked pages fit the viewport.
The browser session and task-owned container were closed after the check.
The browser check did not inspect the collapsed saved-credit details in History.

Live providers, production, real media and assistive-technology behavior remain outside these checks.
