# Read-only release arrival comparison

VERIFIED: The existing explicit association page compares each chosen unapproved arrival with saved accepted edition inventory.
This is a review prerequisite, not automatic matching or first-release acceptance.

## Scope and authority

The display uses an `Association` method and one template fragment.
This keeps callers, `Store.Associate`, `associate`, `Store.Join` and all shared approval gates unchanged.
The method reads only the association's existing saved snapshot.
It adds no filesystem read, provider request, persistent field, consent control or dependency.

```mermaid
flowchart LR
    A[Explicit existing member and arrival choices] --> B[Existing association snapshot]
    B --> C[Validate current-source approved member evidence]
    C --> D[Compare complete saved inventories]
    D --> E[Seven independent read-only rows]
    E --> F[Existing separate membership evidence and consent]
```

| Boundary | Rule |
| --- | --- |
| Arrival | Compare only explicitly chosen nonmembers without a saved approval. |
| Existing release | Use only members of the already selected release. Do not search other releases or suggest members. |
| Eligible authority | Require approval of the member's saved current source, non-replaced status and a complete valid accepted recording identity. |
| Exact source | Require identical accepted-evidence and member source paths, hashes and measured durations. Historical upgrade or link evidence stays historical. |
| Validation | Use existing accepted-evidence, saved-approval, complete-layout, original-recording, size and duration validators. Reject ambiguous saved approval positions. |
| Multiple authorities | Require the same release, media, complete positions, totals, exact identifiers, saved titles, duration-key presence and duration values. Array order does not matter. |
| Disagreement | Show Unknown on every comparison row and explain that eligible peers disagree. Never choose a winning peer. |
| Missing authority | Show Unknown, including for newly assembled releases and releases with no eligible approved inventory. |
| Excluded members | Show eligible and excluded member counts. Invalid or stale evidence supplies no inventory authority. |

The comparison does not rebind, repair or copy accepted identity evidence.
Agreement never verifies current bytes, recording identity, edition membership, completed import, outgoing identifiers or processing consent.
Album and album-artist values stay in the existing association table, outside these rows.

## Independent rows

| Row | Agrees | Conflicts | Unknown |
| --- | --- | --- | --- |
| Imported release identifier | One valid imported identifier equals the accepted release. | One valid identifier differs. | Missing, malformed, repeated or multiple values or aliases. |
| Imported disc and total | A valid listed disc and explicit total agree. | A known disc or total contradicts the inventory. | Missing or ambiguous position, invalid input or absent total. |
| Imported track and total | A valid listed position and explicit total agree. | A valid position is absent or its total differs. | Missing or ambiguous position, invalid input or absent total. |
| Imported release-track identifier | One valid identifier equals that position's release track. | One valid identifier differs. | Invalid identifier input or no unique valid imported position. |
| Imported recording identifier | One valid identifier equals that position's recording. | One valid identifier differs. | Invalid identifier input or no unique valid imported position. |
| Measured length | Known positive saved source and catalogue lengths differ by at most three seconds. | Known lengths differ by more than three seconds. | Missing or invalid length, or no unique valid imported position. |
| Position occupancy | No non-replaced member occupies the valid position, and all member positions are readable. | Another non-replaced member occupies the valid position. | Invalid arrival position or ambiguous member positions without a known occupant. |

Every row stays Unknown when usable inventory authority is absent or contradictory.
Missing totals never count as agreement in their respective position rows.
Identifier aliases use existing family recognition; repeated identical values remain ambiguous.
Occupancy reads saved approved positions, or imported positions for unapproved members.
It does not establish that either source actually contains the recording at that position.

Length comparison uses the existing inclusive integer-millisecond endpoints without source rounding or an additional tolerance.
Exactly 3,000 milliseconds agrees; 3,001 milliseconds conflicts.
An absent catalogue length stays Unknown.
The display retains source seconds without rounding and catalogue lengths as exact milliseconds.

## Rendering, state and limits

VERIFIED: Existing association errors, blockers and separate consent controls remain visible and unchanged.
The added fragment contains no form or consent input and makes no membership suggestion.
Native row and column headers, a caption and a named keyboard-focusable scroll region keep the table accessible.
Go templates escape all displayed untrusted values.
Single raw key/value displays are shortened after approximately 256 bytes and explicitly labelled when shortened.
Ambiguous inputs show key/value counts rather than an arbitrarily selected value.

The display builds one validated inventory index of at most 1,000 positions and seven rows per chosen unapproved arrival.
With usable authority, it builds member occupancy counts and one ambiguous-position marker once, before comparing arrivals.
Without usable authority, including contradictory inventories, it skips occupancy construction.
Occupancy entries cannot exceed the number of members in the already loaded association snapshot.
Counts retain out-of-inventory positions to preserve the existing Unknown-row display.
It does not clone complete inventories or identity evidence for every arrival.
Existing association loading, request limits and persistent evidence limits stay unchanged.
The display does not introduce a new library-size or response-size guarantee.

## Initial implementation validation

VERIFIED: These checks passed on the initial candidate in local Docker context `desktop-linux`.
They predate the review fixes below.
The existing image was `music-flow-check:dev`, identifier `sha256:abf763c2dce1f1be323c74a69e5e5ae69210953ed0c3dd137e9cb84606e58abd`.
It supplied Go 1.27.3.
Checkout and dependency-cache mounts were read-only; networking and image pulls were disabled.
Temporary container storage held build caches and synthetic fixtures.
No real source media or provider contact was used.

| Check | Exact command | Result |
| --- | --- | --- |
| New and related regressions | Test command below. | Exit 0; both packages passed. |
| Static analysis | `go vet ./internal/flow ./internal/web` | Exit 0. |
| Formatting | `gofmt -l internal/flow/release_arrival.go internal/flow/release_arrival_test.go internal/web/release_arrival_test.go` | Exit 0; no listed files. |

```sh
go test -run '^(TestReleaseArrival|TestReleaseAssociationNeedsConsent|TestRecordingIdentityApproval|TestAssociateRefusals|TestReleaseConflicts|TestReleaseSingleMemberAndLaterJoin)' -count=1 -timeout=180s ./internal/flow ./internal/web
```

In the test command, `-run` selects test names, `-count=1` disables saved test results, and `-timeout=180s` bounds each test process.
For formatting, `-l` lists files that need formatting; the check fails if the list is nonempty.
The regular expression's vertical bar separates alternatives.

| Synthetic regression | Evidence |
| --- | --- |
| Positive authority | Real draft promotion supplies valid complete accepted identity; all seven rows agree. |
| Distinct mismatches | Release, disc, disc total, track, track total, release-track identifier, recording, length and occupancy produce conflicts. |
| Untrusted inputs | Missing, malformed, empty, repeated, multi-valued and aliased identifiers and positions cannot agree. Missing totals stay Unknown. |
| Duration | Both inclusive endpoints, the 3,001-millisecond boundary, fractional excess, invalid measurements and absent/invalid catalogue lengths are checked. |
| Authority limits | Incomplete, unapproved, invalid-consent, changed-source, linked, historical-upgrade, nonmember, wrong-release and replaced evidence stays Unknown. |
| Peer disagreements | Independently valid inventories disagree on release, position identifiers, recordings, titles, lengths and totals. Both peer orders stay Unknown. |
| Occupancy | Unapproved occupants conflict; ambiguous member positions stay Unknown; replaced and wrong-release occupants do not count. |
| Read-only store | Association comparison preserves raw jobs, revisions, History count, queued keys/deadlines and synthetic file manifests. |
| Protected web | Authenticated real-store requests promote valid identity first, then preserve raw jobs, exact History, queued state and source/output files. |
| Existing consent | All-agree rows cannot bypass missing membership evidence, separate identity consent, request protection or stale revisions. Successful ordinary Join copies no identity or consent. |
| Escaping and blockers | Malicious source paths and identifiers stay escaped. Existing Join blockers and rejected evidence remain visible. |

## Review follow-up: duration presence and repeated occupancy scans

VERIFIED: Main confirmed two independently reviewed findings on the preceding candidate.

| Finding | Cause | Fix |
| --- | --- | --- |
| Missing versus supplied-zero duration | Value-only map reads returned zero for both states, so eligible peers incorrectly appeared to agree. | Compare duration-key presence and value at every inventory position. Any difference makes every arrival row Unknown. |
| Repeated member-position work | Each arrival scanned and parsed all member positions, even without usable inventory authority. | Construct occupancy counts and the ambiguous-position marker once per usable association. Each arrival reads its count directly. |

`SuppliedMillis` already distinguishes a supplied zero from an absent length.
The comparison now preserves that distinction even outside the chosen arrival and both accepted peer bindings.
Neither state supplies a positive catalogue length for a duration agreement.

VERIFIED: Source inspection confirms that `compareArrival` no longer receives an association or scans member metadata.
Only the once-per-association occupancy loop parses member positions for occupancy.
Existing authority validation still checks each eligible member independently.
The same selected-release and non-replaced-member rules remain in effect.
Approved positions still take precedence over imported positions for occupancy.
An ambiguous member still prevents a free-position agreement but does not hide a known occupant.
The validated inventory limit remains 1,000 positions; no numeric position controls allocation size.
Templates, request handlers, association transactions and persistence remain unchanged by these fixes.

### Regression evidence

VERIFIED: The duration-presence regression failed before the implementation change.
Both peer orders incorrectly reported seven agreements, with two eligible authorities and no exclusions.
The fixture creates separate real draft promotions for distinct sources, hashes and accepted occurrences at positions one and two.
The arrival occupies position three; only position four differs between missing and supplied-zero duration evidence.
Each peer alone must supply all seven agreements before the test checks their combined disagreement.

```sh
go test -run '^TestReleaseArrivalMissingVersusZeroLengthPeers$' -count=1 -timeout=180s ./internal/flow
```

VERIFIED: This command exited 1 before the fix, failing both `missing-first` and `zero-first`.
The post-fix focused command below includes this regression and passed.

| Current check | Exact command | Result |
| --- | --- | --- |
| Focused flow and web regressions | `go test -run '^TestReleaseArrival' -count=1 -timeout=180s ./internal/flow ./internal/web` | Exit 0; both packages passed. |
| Formatting | `gofmt -l internal/flow/release_arrival.go internal/flow/release_arrival_test.go internal/web/release_arrival_test.go` | Exit 0; no listed files. |
| Whitespace | `git -c safe.directory=/src diff --check` | Exit 0. |

Here, `-c` supplies a process-local Git setting, and `--check` reports whitespace errors in the tracked diff.
The test and formatting checks used the existing `music-flow-check:dev` image described above.
That image has no Git executable; its attempted Git check exited 127 without changing files.
The whitespace check used existing local `golang:1.27.3-bookworm`, identifier `sha256:972b4110ba0f47539a975c31e52c64765e1ff19f2d74469ae4a595c6676e80a5`.
Git 2.39.5 supplied that successful check, with trust limited to this process's read-only `/src` mount.
Every check container used network mode `none`, disabled image pulls and read-only checkout/cache mounts.
Fixtures used synthetic bytes without provider contact.

`TestReleaseArrivalMultipleArrivalsShareOccupancy` checks six chosen arrivals against occupied, free, ambiguous, outside-inventory and invalid positions.
Its cases include replaced members, replacement markers, another release, absent authority and contradictory authority.
It checks exact saved occupant counts, preserves arrival order and confirms that the input snapshot stays unchanged.
Existing protected web and store regressions continue to check state, files, escaping and separate consent.
No timing threshold or performance test substitutes for algorithm inspection.

## Remaining acceptance gaps

VERIFIED: The corrected combined checkout passed `go test -p=1 -count=1 -timeout=600s ./...` and `go vet -p=1 ./...`.
Both commands exited zero in offline containers with read-only checkout and dependency-cache mounts and a two-gibibyte limit.
The two reviewers independently rechecked their fixes and reported no remaining findings.
An independent combined review also reported no findings; application file hashes matched the checked browser snapshot.

A fresh private candidate passed 32 synthetic browser assertions at 390 and 1,440 pixels.
The check covered both rows with ordinary evidence and all-Unknown rows for missing-versus-zero peer lengths.
Generated source, output, jobs, History and queue stayed unchanged; no provider request or Join submission occurred.
Two earlier harness attempts failed on temporary execution and an offscreen click; no application protection changed.
The isolated browser session and owned runtimes closed.
Commands, screenshots and audit are in `/var/folders/6y/58h3_t417xdb67x996096jjr0000gn/T/music-flow-arrival-final-e128ddb4-retry-k4u3uk9w/report.txt`.
This temporary evidence can expire; the durable result and scope are recorded here.

NOT CHECKED: Assistive technology, scripts-disabled interaction and race tests for this slice.
NOT CHECKED: Live catalogues, real edition evidence, real media, players, deployment and production acceptance.
Automatic identity matching, automatic membership, future-import approval and inferred completed import remain unimplemented.
Existing broader provider, classical, publication and first-release acceptance gaps remain open.
The evidence reflects saved observations only and deliberately cannot detect unscanned byte changes during display.
