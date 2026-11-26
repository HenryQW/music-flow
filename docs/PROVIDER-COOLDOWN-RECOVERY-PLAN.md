# Provider cooldown recovery

## Goal

Let an authenticated administrator clear an interrupted provider cooldown from the app. Today a transport error, timeout or cancellation after dispatch leaves the cooldown marker at `pending` for good, and only a manual database edit clears it. See `docs/PROVIDER-ENTRY.md` (LRCLIB, Cover Art Archive and QQ Music sections).

## Evidence

- Pending markers: `internal/flow/cover_art_archive.go`, `internal/flow/lrclib.go`, `internal/flow/qqmusic.go`.
- `internal/flow/provider_holds.go` only reports the hold. No code path writes a recovered value.

## Design

- One store method per provider family, for example `RecoverProviderCooldown(provider, observed string, consent bool) error`.
- Take the provider dispatch slot, so recovery is refused while a request is active.
- Under the SQLite writer lock, compare the saved marker with the value the administrator saw. Change only `pending`, an unparseable value or a set disabled flag. Never shorten a valid future cooldown.
- Write `now + 1 hour` as the new cooldown, or the later backoff that the provider announced in this process if its save failed. This replaces a backoff that the service never sent, so it is deliberately conservative. A shorter pause than a known backoff is never saved. Save the cooldown and the audit row in one transaction. Clear the in-memory disabled flag after the commit.
- Recovery sends no provider request. QQ Music recovery grants no access: QQ Music permission and rights stay unverified, and each search still needs its own consent.
- A protected POST from the Jobs hold notice, with the existing session, CSRF and origin checks, an explicit consent control and a History or audit record.

## Tests (synthetic, each must fail before the fix)

- After restart, recovery clears the hold, and the next request is dispatched once, only after the pause.
- Refusals leave the marker unchanged: no consent, active dispatch, marker changed since it was viewed, valid future cooldown.
- A failed write keeps the hold.
- Unauthenticated and cross-origin POSTs are refused.

## Status

Built and checked with synthetic offline tests only. Not deployed or published. Decision: a pause of at least 1 hour, or the longer backoff the provider announced in this process, because the real provider backoff is unknown (*reversible*). The form text says the same. Known limit: `retryAfter` has no upper bound (existing behavior), so a hostile `Retry-After` can set a very long pause, and recovery keeps it. Busy-provider refusal returns HTTP 400 like other refusals.

- Built: `Store.RecoverProviderCooldown(provider, observed string, consent bool) (string, error)` in `internal/flow/provider_holds.go` for QQ Music, LRCLIB and Cover Art Archive. It returns the notice text. It saves the pause and an audit row in `provider_cooldown_recoveries` in one transaction. The in-memory disabled flag is cleared after the commit, while the dispatch slot is still held, because the flag is not stored in the database.
- Built: `POST /providers/cooldown/recover` (`internal/web/provider_cooldown.go`). Jobs shows one form for each held provider with a readable marker. The forms sit above the polled job list, so a refresh does not reset the consent box; a hold that appears after the page loads needs a reload to show its form.
- Tests: `internal/flow/provider_cooldown_recovery_test.go` (all three providers) and `internal/web/provider_cooldown_recovery_test.go`. They replace the two single-provider transport-failure tests.
- Independent review found that recovery saved 1 hour after a failed save of a 2-hour `Retry-After`. Fixed: recovery keeps the later in-memory backoff. `TestCooldownRecoveryKeepsKnownBackoff` failed before the fix and passes after (`/tmp/music-flow-backoff-fix.3v5cxN/red.log`, `green.log`).
- Not checked: a live provider, a browser submission, a deployed service, more than one service process on one database, and whether 1 hour matches any real provider backoff. The audit table is not shown in the app.
