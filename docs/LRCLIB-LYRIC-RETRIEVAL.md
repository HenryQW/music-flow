# Selected LRCLIB lyric retrieval

Review retrieves one selected LRCLIB record only after the operator records a rights basis and confirms rights for retrieval, retention, embedding and publication, including rebuilds. The operator must establish these rights for each record. Use **Save these values** before retrieval; the record action uses saved fields. The service does not establish them. Tests use synthetic records only. See [provider entry](PROVIDER-ENTRY.md#lrclib).

## Native interface

The [interface reference](https://lrclib.net/docs.txt), read on 28 November 2026, documents `GET /api/get/{id}`. The ID comes from a search result, and the response is the v1 record. Its fields are `id`, `name` (an alias of `trackName`), `trackName`, `artistName`, `albumName`, `duration`, `instrumental`, `hasWordSync`, `plainLyrics` and `syncedLyrics` (each a string or `null`) and `lyricsfile` (a Lyricsfile YAML document that every record has, including an instrumental record; `hasWordSync` is `true` when it has word timings). A missing record returns HTTP 404 with `TrackNotFound`. The reference calls the ID stable, but it does not identify an immutable lyric revision. The outcome therefore keeps the SHA-256 of the exact response.

## Flow

```mermaid
flowchart LR
  S[Saved v2 summary search] -->|operator picks one ID| B[Selection bound to source, summary and search]
  B -->|item rights and recheck| F[GET /api/get/id with shared cooldown]
  F --> P[Strict v1 record parse]
  P --> E{Evaluation}
  E -->|exact, consistent lyrics| C[candidate, unapproved]
  C -->|identity evidence and choice| A[Normal approval and rebuild snapshot]
  R -->|identity evidence and choice| A
  E -->|any ambiguity| R[review, with reasons]
  E -->|provider flag only| I[instrumental-flag, no lyrics]
```

## Rules

| Rule | Behavior |
| --- | --- |
| Explicit selection | `selectLRCLIBRecord` binds one operator-chosen ID from the saved results. It never chooses a record. |
| Current result set | Selection needs status `results` from the latest attempt. Results kept after a later failed, empty or interrupted attempt cannot be selected. The retained set must be nonempty, at most 20 results, with unique positive IDs, nonblank titles and artists, valid text and durations, and a result time, query and revision. |
| Binding | The selection holds the source path and hash, the exact selected summary, and the original query title, artist, time and result revision. Any change, an approval, or missing evidence refuses retrieval before a request. |
| Request | Review requires a rights basis and confirmation for this record before dispatch. Record requests share LRCLIB pacing, the durable cooldown and `Retry-After` handling with summary search. Redirects are refused. |
| Record shape | All 11 documented fields are required, with no unknown or repeated fields. `lyricsfile` must be a string, but its presence shows nothing about lyrics, and the summary `hasLyricsfile` flag is not compared. The ID must equal the selected ID, and `name` must equal `trackName`. The response has a 512 KiB limit, and each lyric text a 64 KiB limit. |
| Identity changes | The identity shown at retrieval must still match at choice. Approval refuses a changed title, artist or album. |
| Draft match | The record title and artist must match the current draft title and artist. The record album must match the current draft album; an empty record album cannot confirm the edition. The record duration must be within 2 seconds of the measured source. Otherwise the outcome is `review`. |
| Competing results | Another saved result is competing when its title and artist match the draft, its album is empty or matches the draft, and its duration is within 2 seconds of the source (or the source is unmeasured). Each competing result sends the outcome to `review`. |
| Review | The outcome is also `review` when: the record differs from the selected summary; the current title or artist differs from the query; the source duration is unmeasured; the plain or timed text is invalid; the plain and timed texts disagree; or a non-instrumental record has no text. |
| Instrumental flag | `instrumental: true` with both lyric fields `null` and `hasWordSync: false` gives `instrumental-flag`. It carries no lyric text and is not a Music Flow instrumental decision. A flag with any lyric text, even blank, or with `hasWordSync: true` goes to `review`. A flag on a review with chosen lyrics, or a non-instrumental record on a review with an instrumental draft, also goes to `review`. |
| Choice and approval | Retrieval saves unapproved evidence. A separate identity confirmation and written evidence select plain or timed text. Normal approval saves the lyrics and provenance for rebuilds. |

The timed and plain text checks reuse the lyric-file rules in `parseLyrics`.

## Offline validation

The fixtures in `internal/flow/testdata/lrclib/get/` hold original synthetic lyrics. The fixture transport is in the test file. It answers only `GET https://lrclib.net/api/get/{id}` with the Music Flow user agent, and it never opens a connection. Run the check in the existing image, with no network and a read-only checkout:

```sh
docker run --rm --network none --pull never \
  -v "$PWD":/src:ro -v "$HOME/go":/cache:ro --tmpfs /tmp:exec,size=3g -w /src \
  -e GOPATH=/cache -e GOCACHE=/tmp/go-build -e GOPROXY=off -e GOSUMDB=off -e GOTOOLCHAIN=local -e CGO_ENABLED=0 \
  music-flow-check:dev go test -count=1 -run 'LRCLIB' ./internal/flow
```

To check another synthetic case, add `get/{id}.json` and a matching saved summary in `internal/flow/lrclib_lyrics_test.go`. Never add real provider lyrics.

Evidence on 28 November 2026: this command (all 16 LRCLIB tests), `go vet ./internal/flow` and `gofmt` passed (`/tmp/music-flow-lrclib-lyrics.log`). The tests use invented records only. They show how the code parses and classifies those records. They do not show live LRCLIB behavior. Ten deliberate faults each made a new test fail: no latest-status check, no retained-set validation, no draft title, artist or album check, competitors compared with the selection instead of the draft, blank instrumental text accepted, no chosen-lyrics check, no instrumental-draft check, and no redirect check. A later change added four checks, and the same command and `go vet` passed again (`/tmp/claude-1001/lrclib-check.log`). Each new check failed on the earlier behavior: a selected record without an album, a followed redirect (10 requests instead of 1), a summary without the Lyricsfile flag, and word timings on an instrumental record.

## Limits

- The operator must establish rights for every record before retrieval. The interface and software licence do not establish third-party rights.
- Synthetic tests cover record retrieval, review, approval, rebuild, rate limits and stale reviews. No live lyric requests were made for this change.
- Live response shape, coverage and correct-version matching are not verified.
- The code does not parse the `lyricsfile` YAML. It cannot show that an instrumental record's Lyricsfile has no lyric lines; only the documented `hasWordSync` flag is checked. The `instrumental-flag` status is therefore a provider observation, never an instrumental decision.
- Matching uses exact summary equality, word-normalized names and a 2-second duration tolerance. Live data can contain other ambiguities.
