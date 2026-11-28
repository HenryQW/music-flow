# Cover Art Archive and LRCLIB cache plan

## Goal

[PROPOSAL.md](PROPOSAL.md#provider-scope) asks the service to cache provider results and respect provider limits. Before this change, only iTunes and MusicBrainz had caches (`itunes_cache`, `musicbrainz_cache`, one-hour TTL, 256 entries). Cover Art Archive (CAA) listings and LRCLIB searches sent one request each time. Twelve tracks on one album could generate twelve identical CAA listing requests.

## Design

- Add `cover_art_cache` and `lrclib_cache` tables with the same shape and the same `cached`/`keep` helpers: one-hour TTL, 256 newest unexpired entries.
- Keys: the canonical CAA release identifier; the LRCLIB request query (exact title and artist after the existing validation).
- Cache only a complete, validated success, including an empty artwork listing. LRCLIB saves only nonempty results with an observation time. Never cache a failure, a cooldown, a refusal or a partial response.
- A cache hit sends no request. It does not reserve the cooldown, write `pending`, or change pacing.
- Saved evidence must stay truthful. The cache entry keeps the time of the real provider request. A hit saves that time as the observation time (`CoverArtPreview.At`, `LRCLIBSearch.ResultAt`), never the time of the cache read. `AttemptedAt` stays the time of the user action.
- No new saved evidence fields, so the strict saved-evidence readers do not change.
- Existing per-request checks still run around a hit: source, approval and saved-review guards, and consent where the route requires it.
- A cache read error fails visibly. It does not fall back to a provider request.

## Tests (synthetic, each must fail before the fix)

- A second identical request within the TTL sends no HTTP request and saves the first observation time.
- After the TTL, a request goes to the provider again.
- A provider failure, cooldown hold or invalid response is not cached; the next request goes to the provider.
- A cache hit with a changed source or approval still discards the result.

## Limits

- Results can be up to one hour old. The evidence shows the real observation time.
- Cache entries are not shown or cleared in the app.

## Status

Commit `ee717f5` included both caches. Validation used synthetic provider responses.

| Part | Change |
| --- | --- |
| Schema | `cover_art_cache` and `lrclib_cache` in `internal/flow/store.go`, the same shape as `itunes_cache`. |
| Helpers | `cached` also returns the stored entry time. `keep` takes the provider response time. iTunes and MusicBrainz pass `time.Now()`, as before. |
| Cover Art Archive | `listing` checks the cache after the cooldown read, before the pause, the `pending` marker and the request. `coverArtListing.At` (not saved or cached) carries the response time to `CoverArtPreview.At`. |
| LRCLIB | `search` uses the request path and query as the key and returns the response time, which `SearchLRCLIB` saves as `ResultAt`. |

- A hit still runs the cooldown read (a `pending` or invalid cooldown refuses it) and the per-request source and approval check.
- A cache read error or an unreadable entry returns a provider error and sends no request.
- A cache write error after a valid response returns a provider error and discards that result. The cooldown is already saved.
- On a hit, the cooldown read can move the in-memory pause forward to the saved cooldown. This only matches memory to the durable value; the hit adds no pause.

### Evidence

- Red: `TestCoverArtListingCache` and `TestLRCLIBSearchCache` failed on the earlier code with `cache hit: calls=3` (a repeat request was sent).
- Green: the two tests, the Cover Art Archive, LRCLIB, cooldown recovery and backoff, provider dispatch and hold tests, the iTunes and MusicBrainz cache users, the related web tests, `gofmt -l` and `go vet ./...` passed in the offline non-root container.
- The tests age a cache row's `at` in SQLite to check expiry; the code has no injectable clock.
- `TestLRCLIBReviewRetentionAndFreshness` and `TestCoverArtObservationConsentAndRetention` now clear the cache before their failure step, because a repeat request within the hour is now a hit.

### Gaps

- The changed-source check is tested; the approval change uses the same check and is not tested on its own.
- The full test suite was not run; only the focused selections above.
- Entries are not shown or cleared in the app. To force a new request within the hour, an operator must delete the row in SQLite.

### Independent review follow-up

Review found no P0 or P1 issue. Two changes followed (*reversible*):

- An empty LRCLIB result is no longer cached, because its saved evidence shows no observation time.
- A failed cache write keeps the valid provider result and logs the write error. The next request asks the provider again.

`TestLRCLIBCacheEmptyAndWriteFailure` and `TestCoverArtCacheWriteFailureKeepsListing` failed before these changes and pass after (`/tmp/music-flow-cache-run.Nxxoq6/review-red.log`, `review-green.log`). Open (P3): the changed-source steps fail before the cache lookup, so they do not exercise the hit guard; cache rows have no format version, so a later field change makes old rows fail visibly for up to one hour.
