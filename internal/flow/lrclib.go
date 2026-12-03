package flow

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// LRCLIBSearch is unapproved search evidence for a single source version.
type LRCLIBSearch struct {
	Source, SourceHash             string
	Number                         int
	Status, Failure, Title, Artist string
	AttemptedAt                    time.Time
	Results                        []LRCLIBResult
	ResultTitle, ResultArtist      string
	ResultAt                       time.Time
	ResultRevision                 int
}
type LRCLIBResult struct {
	ID                                                                        int64
	Title, Artist, Album                                                      string
	Duration                                                                  float64
	Instrumental, HasWordSync, HasPlainLyrics, HasSyncedLyrics, HasLyricsfile bool
}

// Saved evidence must not silently turn missing or null values into zero values.
type lrclibEvidenceError struct{}

func (*lrclibEvidenceError) Error() string { return "unsupported saved LRCLIB evidence" }

func readSavedLRCLIB(raw []byte, required []string, nullable string, dst any) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, required...) != nil {
		return &lrclibEvidenceError{}
	}
	for _, field := range required {
		found := false
		for key, value := range fields {
			if strings.EqualFold(key, field) {
				found = len(value) != 0 && (field == nullable || !bytes.Equal(bytes.TrimSpace(value), []byte("null")))
				break
			}
		}
		if !found {
			return &lrclibEvidenceError{}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return &lrclibEvidenceError{}
	}
	return nil
}

func (s *LRCLIBSearch) UnmarshalJSON(raw []byte) error {
	type wire LRCLIBSearch
	var value wire
	fields := []string{"Source", "SourceHash", "Number", "Status", "Failure", "Title", "Artist", "AttemptedAt", "Results", "ResultTitle", "ResultArtist", "ResultAt", "ResultRevision"}
	if err := readSavedLRCLIB(raw, fields, "Results", &value); err != nil {
		return err
	}
	*s = LRCLIBSearch(value)
	return nil
}

func (r *LRCLIBResult) UnmarshalJSON(raw []byte) error {
	type wire LRCLIBResult
	var value wire
	fields := []string{"ID", "Title", "Artist", "Album", "Duration", "Instrumental", "HasWordSync", "HasPlainLyrics", "HasSyncedLyrics", "HasLyricsfile"}
	if err := readSavedLRCLIB(raw, fields, "", &value); err != nil {
		return err
	}
	*r = LRCLIBResult(value)
	return nil
}

type lrclibDispatchGuardKey struct{}

type LRCLIB struct {
	db       *sql.DB
	disabled bool
	client   *http.Client
	base     string
	dispatch chan struct{}
	ttl      time.Duration
	pace
}

func newLRCLIB(db *sql.DB) *LRCLIB {
	return &LRCLIB{db: db, base: "https://lrclib.net", dispatch: make(chan struct{}, 1), ttl: time.Hour, pace: pace{interval: 300 * time.Millisecond}, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// search sends only the documented v2 summary request. The dispatch lock covers
// the whole response and cooldown, including a provider-requested pause.
func (c *LRCLIB) search(ctx context.Context, title, artist string) ([]LRCLIBResult, time.Time, error) {
	return c.request(ctx, title, artist, nil)
}

type lrclibRecordRequest struct {
	job       Job
	selection LRCLIBLyricSelection
	outcome   LRCLIBLyricOutcome
	record    lrclibRecord
}

func (c *LRCLIB) request(ctx context.Context, title, artist string, record *lrclibRecordRequest) (results []LRCLIBResult, observed time.Time, resultErr error) {
	done, err := lockProviderRequest(ctx, c.dispatch)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer done()
	if c.disabled {
		return nil, time.Time{}, &ProviderError{"LRCLIB cooldown is unavailable; manual recovery is required."}
	}
	if c.db != nil {
		var saved string
		err = c.db.QueryRowContext(ctx, "SELECT until FROM lrclib_cooldown WHERE id=1").Scan(&saved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, time.Time{}, &ProviderError{"LRCLIB cooldown could not be checked."}
		}
		if err == nil {
			if saved == "pending" {
				return nil, time.Time{}, &ProviderError{"LRCLIB request was interrupted before its cooldown was saved; manual recovery is required."}
			}
			at, e := time.Parse(time.RFC3339Nano, saved)
			if e != nil {
				return nil, time.Time{}, &ProviderError{"LRCLIB cooldown is invalid."}
			}
			c.mu.Lock()
			if at.After(c.next) {
				c.next = at
			}
			c.mu.Unlock()
		}
	}
	key := "/api/v2/search?" + url.Values{"track_name": {title}, "artist_name": {artist}}.Encode()
	if record != nil {
		key = "/api/get/" + strconv.FormatInt(record.selection.Record.ID, 10)
	}
	if c.db != nil && record == nil {
		// A recent validated search needs no request, pause or cooldown.
		var saved lrclibCachedResults
		hit, at, e := cached(c.db, "lrclib_cache", key, c.ttl, &saved)
		if e != nil {
			return nil, time.Time{}, &ProviderError{"LRCLIB cache could not be read."}
		}
		if hit {
			if err = checkProviderRequest(ctx); err != nil {
				return nil, time.Time{}, err
			}
			return saved, at, nil
		}
	}
	if err = c.wait(ctx, "LRCLIB", "a pause between requests"); err != nil {
		return nil, time.Time{}, err
	}
	if err = checkProviderRequest(ctx); err != nil {
		return nil, time.Time{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+key, nil)
	if err != nil {
		return nil, time.Time{}, &ProviderError{"LRCLIB request could not be prepared."}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if c.db != nil {
		// An interrupted request has an unknown provider cooldown. Refuse
		// later requests until the marker has been examined and recovered.
		if _, err := c.db.ExecContext(ctx, "INSERT INTO lrclib_cooldown(id,until) VALUES(1,'pending') ON CONFLICT(id) DO UPDATE SET until='pending'"); err != nil {
			return nil, time.Time{}, &ProviderError{"LRCLIB request could not be reserved."}
		}
	}
	unknownCooldown := false
	defer func() {
		if unknownCooldown {
			// The server may have sent a cooldown that never reached us.
			// Keep the durable pending marker until it can be investigated.
			c.disabled = true
			return
		}
		c.mu.Lock()
		if next := time.Now().Add(c.interval); next.After(c.next) {
			c.next = next
		}
		at := c.next
		c.mu.Unlock()
		if c.db != nil {
			// The cooldown survives service restarts. A failed save disables
			// further requests in this process instead of bypassing the pause.
			if _, e := c.db.Exec("INSERT INTO lrclib_cooldown(id,until) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET until=excluded.until", at.UTC().Format(time.RFC3339Nano)); e != nil {
				c.disabled = true
				results, observed = nil, time.Time{}
				resultErr = &ProviderError{"LRCLIB cooldown could not be saved; manual recovery is required."}
			}
		}
		// Only a complete validated response with results is reused. An empty
		// result is not cached, because its saved evidence shows no time. A failed
		// cache write keeps the valid result; the next search asks again.
		if c.db != nil && record == nil && resultErr == nil && len(results) > 0 {
			if e := keep(c.db, "lrclib_cache", key, observed, c.ttl, results); e != nil {
				log.Printf("LRCLIB search result was not cached: %v", e)
			}
		}
	}()
	// Keep the review stable from the final check until the request has been
	// dispatched. The client timeout bounds how long this can block changes.
	release := func() {}
	if guard, ok := ctx.Value(lrclibDispatchGuardKey{}).(func() (func(), error)); ok {
		release, err = guard()
		if err != nil {
			return nil, time.Time{}, err
		}
	}
	resp, err := func() (*http.Response, error) {
		defer release()
		client := *c.client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return client.Do(req)
	}()
	if err != nil {
		unknownCooldown = true
		return nil, time.Time{}, &ProviderError{"LRCLIB could not be reached; its cooldown is unknown and manual recovery is required."}
	}
	defer resp.Body.Close()
	wait := retryAfter(resp.Header)
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		wait = max(wait, time.Second)
	}
	if wait > 0 {
		// Add up to 10% random jitter, without overflow.
		if n, e := rand.Int(rand.Reader, big.NewInt(int64(wait/10)+1)); e == nil && wait <= time.Duration(math.MaxInt64-n.Int64()) {
			wait += time.Duration(n.Int64())
		}
		c.mu.Lock()
		if next := time.Now().Add(wait); next.After(c.next) {
			c.next = next
		}
		c.mu.Unlock()
	}
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		return nil, time.Time{}, &ProviderError{fmt.Sprintf("LRCLIB is busy or limiting requests (HTTP %d). Try again later.", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, &ProviderError{fmt.Sprintf("LRCLIB returned HTTP %d.", resp.StatusCode)}
	}
	mediaType, _, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mimeErr != nil || mediaType != "application/json" {
		return nil, time.Time{}, &ProviderError{"LRCLIB returned an unexpected response type."}
	}
	limit := 128 << 10
	if record != nil {
		limit = maxLRCLIBRecord
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(body) > limit {
		return nil, time.Time{}, &ProviderError{"LRCLIB returned an unreadable or oversized response."}
	}
	if record != nil {
		parsed, e := readLRCLIBRecord(body, record.selection.Record.ID)
		if e != nil {
			return nil, time.Time{}, e
		}
		record.record = parsed
		record.outcome = evaluateLRCLIBRecord(record.job, record.selection, parsed, body)
		return nil, time.Now().UTC(), nil
	}
	results, err = readLRCLIB(body)
	if err != nil {
		return nil, time.Time{}, &ProviderError{"LRCLIB returned an invalid summary response."}
	}
	return results, time.Now().UTC(), nil
}

const maxLRCLIBResults = 20

type lrclibCachedResults []LRCLIBResult

func (saved *lrclibCachedResults) UnmarshalJSON(raw []byte) error {
	if !validJSONUnicode(raw) {
		return &lrclibEvidenceError{}
	}
	var results []LRCLIBResult
	_, err := layoutArray(raw, maxLRCLIBResults, "cached LRCLIB summaries", func(item json.RawMessage) error {
		var r LRCLIBResult
		if err := json.Unmarshal(item, &r); err != nil {
			return err
		}
		results = append(results, r)
		return nil
	})
	if err != nil || len(results) == 0 || !validLRCLIBResults(results) {
		return &lrclibEvidenceError{}
	}
	*saved = results
	return nil
}

func validLRCLIBResults(results []LRCLIBResult) bool {
	seen := make(map[int64]bool, len(results))
	for _, r := range results {
		if r.ID <= 0 || seen[r.ID] || !text(r.Title) || strings.TrimSpace(r.Title) == "" || !text(r.Artist) || strings.TrimSpace(r.Artist) == "" || (r.Album != "" && !text(r.Album)) || r.Duration < 0 || r.Duration > 86400 {
			return false
		}
		seen[r.ID] = true
	}
	return true
}

func readLRCLIB(body []byte) ([]LRCLIBResult, error) {
	bad := errors.New("invalid LRCLIB summary")
	if !json.Valid(body) || !utf8.Valid(body) || !validJSONUnicode(body) || bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return nil, bad
	}
	var results []LRCLIBResult
	_, err := layoutArray(body, maxLRCLIBResults, "LRCLIB summaries", func(raw json.RawMessage) error {
		fields := []string{"id", "trackName", "artistName", "albumName", "duration", "instrumental", "hasWordSync", "hasPlainLyrics", "hasSyncedLyrics", "hasLyricsfile"}
		if rejectRepeatedLayoutFields(raw, fields...) != nil {
			return bad
		}
		var v struct {
			ID           *int64   `json:"id"`
			Title        *string  `json:"trackName"`
			Artist       *string  `json:"artistName"`
			Album        *string  `json:"albumName"`
			Duration     *float64 `json:"duration"`
			Instrumental *bool    `json:"instrumental"`
			Word         *bool    `json:"hasWordSync"`
			Plain        *bool    `json:"hasPlainLyrics"`
			Synced       *bool    `json:"hasSyncedLyrics"`
			File         *bool    `json:"hasLyricsfile"`
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil || v.ID == nil || v.Title == nil || v.Artist == nil || v.Album == nil || v.Duration == nil || v.Instrumental == nil || v.Word == nil || v.Plain == nil || v.Synced == nil || v.File == nil {
			return bad
		}
		results = append(results, LRCLIBResult{*v.ID, *v.Title, *v.Artist, *v.Album, *v.Duration, *v.Instrumental, *v.Word, *v.Plain, *v.Synced, *v.File})
		return nil
	})
	if err != nil || !validLRCLIBResults(results) {
		return nil, bad
	}
	return results, nil
}

// SearchLRCLIB asks only with explicit consent and saves unapproved evidence.
func (s *Store) SearchLRCLIB(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string, consent bool, terms ...map[string]string) (int, error) {
	if !consent {
		return rev, errors.New("confirm the LRCLIB search before sending title and artist")
	}
	var title, artist string
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil || j.SourceHash == "" || j.SourceHash != sourceHash {
			return errors.New("LRCLIB search needs the current source before first approval")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if j.MatchExcluded("TITLE") || j.MatchExcluded("ARTIST") {
			return errors.New("LRCLIB search requires title and artist; an excluded field cannot be sent")
		}
		title, artist = j.Shown("TITLE"), j.Shown("ARTIST")
		if len(terms) > 0 {
			title, artist = searchTerm(terms[0], "TITLE", title), searchTerm(terms[0], "ARTIST", artist)
		}
		title, artist = words(title), words(artist)
		if len(title) > 300 || len(artist) > 300 || !text(title) || !text(artist) {
			return errors.New("LRCLIB search needs title and artist of 1 to 300 bytes each")
		}
		p := LRCLIBSearch{Source: j.Source, SourceHash: j.SourceHash}
		if j.LRCLIBSearch != nil {
			if j.LRCLIBSearch.Source != j.Source || j.LRCLIBSearch.SourceHash != j.SourceHash {
				return errors.New("saved LRCLIB evidence belongs to a different source; no search was sent")
			}
			p = *j.LRCLIBSearch
		}
		p.Number++
		p.Status = "incomplete"
		p.Failure = ""
		p.Title = title
		p.Artist = artist
		p.AttemptedAt = time.Now().UTC()
		j.LRCLIBSearch = &p
		j.decision = "LRCLIB summary search started; review remains unapproved."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	rev = j.Revision
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	checkLocked := func() error {
		current, err := s.current(id, j)
		if err != nil {
			return err
		}
		if current.Approved != nil || current.Source != j.Source {
			return errors.New("review source or approval changed; result discarded")
		}
		if err = checkNoEditionHold(s.db, id); err != nil {
			return err
		}
		return s.checkTitleSource(current)
	}
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return checkLocked()
	}
	guard := func() (func(), error) {
		s.mu.Lock()
		if err := checkLocked(); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		return s.mu.Unlock, nil
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, lrclibDispatchGuardKey{}, guard)
	done, err := s.metadataJob(ctx)
	var results []LRCLIBResult
	var observed time.Time
	if err == nil {
		defer done()
		if err = check(); err == nil {
			results, observed, err = s.LRCLIB.search(ctx, title, artist)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.current(id, j)
	if e != nil {
		return rev, e
	}
	if current.Source != j.Source || current.Approved != nil {
		return rev, errors.New("review source or approval changed; result discarded")
	}
	if e = s.checkTitleSource(current); e != nil {
		return rev, e
	}
	p := current.LRCLIBSearch
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		p.Status = "failed"
		p.Failure = "The search did not complete. Earlier results are retained."
		var provider *ProviderError
		if errors.As(err, &provider) {
			p.Failure = provider.Message
		}
	} else if len(results) == 0 {
		p.Status = "empty"
	} else {
		p.Status = "results"
		p.Results = results
		p.ResultTitle = title
		p.ResultArtist = artist
		p.ResultAt = observed
		p.ResultRevision = current.Revision + 1
	}
	current.decision = "LRCLIB summary search attempt: " + p.Status + ". Discovery only; no approval or processing."
	if e = checkRecordingObservationSize(current); e != nil {
		return rev, e
	}
	if e = s.save(&current); e != nil {
		return rev, e
	}
	return current.Revision, nil
}
