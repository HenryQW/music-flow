package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Stores are the iTunes storefronts offered for lookup. Earlier public music
// searches in mainland China returned no results; availability is not established.
var Stores = []struct{ Code, Name string }{{"CN", "Mainland China"}, {"HK", "Hong Kong"}, {"TW", "Taiwan"}, {"JP", "Japan"}, {"US", "United States"}, {"GB", "United Kingdom"}}

// Candidate is one iTunes song from a search, scoped to the storefront that
// returned it. Positions and totals are the store's digital layout.
type Candidate struct {
	TrackID, CollectionID               int64
	Store                               string
	Title, Artist, Album                string
	Disc, Discs, Track, Tracks          int
	Millis                              int64
	Released, TrackURL, AlbumURL        string
	TitleMatch, ArtistMatch, AlbumMatch bool
}

// ITunes reads the public iTunes Search and Lookup endpoints. All requests
// share one rate limit, one retry policy and a short cache in the store's
// database, so cached answers survive a restart.
type ITunes struct {
	// Base is the service address; tests point it at a local server.
	Base   string
	db     *sql.DB
	client *http.Client
	limit  int
	window time.Duration
	ttl    time.Duration

	mu          sync.Mutex
	calls       []time.Time
	pausedUntil time.Time
	dispatch    chan struct{}
}
type itunesResult struct {
	WrapperType       string `json:"wrapperType"`
	Kind              string `json:"kind"`
	TrackID           int64  `json:"trackId"`
	CollectionID      int64  `json:"collectionId"`
	TrackName         string `json:"trackName"`
	ArtistName        string `json:"artistName"`
	CollectionName    string `json:"collectionName"`
	DiscNumber        int    `json:"discNumber"`
	DiscCount         int    `json:"discCount"`
	TrackNumber       int    `json:"trackNumber"`
	TrackCount        int    `json:"trackCount"`
	TrackTimeMillis   int64  `json:"trackTimeMillis"`
	TrackViewURL      string `json:"trackViewUrl"`
	CollectionViewURL string `json:"collectionViewUrl"`
	ReleaseDate       string `json:"releaseDate"`
}

// ProviderError is a lookup failure that is safe to show and record. It never
// contains the request address or its query values.
type ProviderError struct{ Message string }

func (e *ProviderError) Error() string { return e.Message }

// newITunes uses Apple's documented limit of about 20 calls per minute.
func newITunes(db *sql.DB) *ITunes {
	return &ITunes{Base: "https://itunes.apple.com", db: db, limit: 20, window: time.Minute, ttl: time.Hour, dispatch: make(chan struct{}, 1),
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Search returns up to 25 songs for free-text terms in one storefront.
func (c *ITunes) Search(ctx context.Context, store, term string, fresh bool) ([]Candidate, int, error) {
	query := url.Values{"term": {term}, "country": {store}, "media": {"music"}, "entity": {"song"}, "limit": {"25"}}
	results, e := c.get(ctx, "/search", query, fresh)
	if e != nil {
		return nil, 0, e
	}
	var out []Candidate
	skipped := 0
	seen := map[int64]bool{}
	for _, r := range results {
		switch {
		case r.WrapperType == "collection" || r.WrapperType == "artist":
			continue
		case r.WrapperType == "track" && r.Kind == "music-video":
			continue
		case r.WrapperType != "track" || r.Kind != "song":
			skipped++
			continue
		}
		if song, ok := candidate(r, store); ok {
			if seen[song.TrackID] {
				if _, e := c.db.Exec("DELETE FROM itunes_cache WHERE key=?", "/search?"+query.Encode()); e != nil {
					return nil, 0, e
				}
				return nil, 0, &ProviderError{"iTunes returned a repeated track identifier; candidate selection is ambiguous."}
			}
			seen[song.TrackID] = true
			out = append(out, song)
		} else {
			skipped++
		}
	}
	if len(out) == 0 && skipped > 0 {
		if _, e := c.db.Exec("DELETE FROM itunes_cache WHERE key=?", "/search?"+query.Encode()); e != nil {
			return nil, 0, e
		}
		return nil, skipped, &ProviderError{"iTunes returned unreadable songs; the search did not continue."}
	}
	return out, skipped, nil
}

// Release is a collection lookup: its title, album artist, album-wide track
// count and the songs the storefront lists for it.
type Release struct {
	Title, Artist string
	Tracks        int
	Songs         []Candidate
}

var errCollectionNotListed = errors.New("The iTunes storefront returned no collection for this identifier.")

// Album looks up one collection in the storefront that returned it. The album
// artist comes from the collection wrapper, never from a track. Without a
// limit the endpoint lists only 50 songs; 200 covers the largest checked
// release. fresh bypasses the cache.
func (c *ITunes) Album(ctx context.Context, store string, id int64, fresh bool) (Release, error) {
	var out Release
	results, e := c.get(ctx, "/lookup", albumQuery(store, id), fresh)
	if e != nil {
		return out, e
	}
	if _, strict := ctx.Value(collectionResponseKey{}).(int64); strict && len(results) == 0 {
		return out, errCollectionNotListed
	}
	found := false
	seen := map[int64]bool{}
	for _, r := range results {
		// Check raw identity before text or type filtering can hide a duplicate.
		if r.CollectionID == id && r.TrackID > 0 {
			if seen[r.TrackID] {
				return out, &ProviderError{"the iTunes collection repeats a track identifier; its track identity is not unique."}
			}
			seen[r.TrackID] = true
		}
		switch {
		case r.WrapperType == "collection" && r.CollectionID == id:
			if !text(r.ArtistName) || !text(r.CollectionName) {
				return out, &ProviderError{"iTunes returned an unreadable album or album artist for this release."}
			}
			out.Title, out.Artist, out.Tracks, found = r.CollectionName, r.ArtistName, r.TrackCount, true
		case r.WrapperType == "track" && r.Kind == "song" && r.CollectionID == id:
			if song, ok := candidate(r, store); ok {
				out.Songs = append(out.Songs, song)
			}
		}
	}
	if !found {
		return out, &ProviderError{"The iTunes " + store + " storefront does not list this release."}
	}
	return out, nil
}
func albumQuery(store string, id int64) url.Values {
	return url.Values{"id": {fmt.Sprint(id)}, "entity": {"song"}, "country": {store}, "limit": {"200"}}
}

// ForgetAlbum drops a cached release that could not be used, so the next
// choice asks iTunes again instead of reusing it for an hour.
func (c *ITunes) ForgetAlbum(store string, id int64) error {
	key := "/lookup?" + albumQuery(store, id).Encode()
	_, e := c.db.Exec("DELETE FROM itunes_cache WHERE key=? OR key=?", key, numericCollectionCachePrefix+key)
	return e
}

// get answers from an unexpired cached result unless fresh is set. Empty
// results are cached too; failures never are.
func (c *ITunes) get(ctx context.Context, path string, query url.Values, fresh bool) ([]itunesResult, error) {
	key := path + "?" + query.Encode()
	cacheKey := key
	collection, strictCollection := ctx.Value(collectionResponseKey{}).(int64)
	if strictCollection {
		cacheKey = numericCollectionCachePrefix + key
	}
	var results []itunesResult
	if !fresh {
		if hit, _, e := cached(c.db, "itunes_cache", cacheKey, c.ttl, &results); hit || e != nil {
			if e == nil && strictCollection {
				e = validateCollectionResults(results, collection)
			}
			return results, e
		}
	}
	if err := checkArtistProviderBoundary(ctx); err != nil {
		return nil, err
	}
	done, err := lockProviderRequest(ctx, c.dispatch)
	if err != nil {
		return nil, err
	}
	defer done()
	var e error
	// One retry for an unreachable or failing service; a refusal is not retried.
	for try := 0; try < 2; try++ {
		if e = checkArtistProviderBoundary(ctx); e != nil {
			return nil, e
		}
		if e = c.wait(ctx); e != nil {
			return nil, e
		}
		if e = checkProviderRequest(ctx); e != nil {
			return nil, e
		}
		var retry bool
		results, retry, e = c.fetch(ctx, key)
		// Count only requests that passed the final check. Completion time
		// keeps the rolling window conservative while dispatch is held.
		c.mu.Lock()
		c.calls = append(c.calls, time.Now())
		if len(c.calls) > c.limit {
			c.calls = c.calls[len(c.calls)-c.limit:]
		}
		c.mu.Unlock()
		if e == nil || !retry {
			break
		}
	}
	if e != nil {
		return nil, e
	}
	if ctx.Value(artistITunesWireKey{}) != nil || ctx.Value(collectionWireKey{}) != nil || ctx.Value(itunesAlbumRefreshWireKey{}) != nil {
		return results, nil // Exact wire evidence never enters the typed cache.
	}
	return results, keep(c.db, "itunes_cache", cacheKey, time.Now(), c.ttl, results)
}

// cached reads an unexpired entry of a provider cache table into v and
// reports whether there was one and when the provider response was received.
func cached(db *sql.DB, table, key string, ttl time.Duration, v any) (bool, time.Time, error) {
	now := time.Now()
	var body []byte
	var at int64
	e := db.QueryRow("SELECT at, body FROM "+table+" WHERE key=? AND at>? AND at<=?", key, now.Add(-ttl).UnixNano(), now.UnixNano()).Scan(&at, &body)
	if errors.Is(e, sql.ErrNoRows) {
		return false, time.Time{}, nil
	}
	if e != nil {
		return false, time.Time{}, e
	}
	return true, time.Unix(0, at).UTC(), json.Unmarshal(body, v)
}

// keep saves v, received at the given time, in a provider cache table, then
// keeps at most 256 unexpired entries, the newest first.
func keep(db *sql.DB, table, key string, at time.Time, ttl time.Duration, v any) error {
	body, e := json.Marshal(v)
	if e != nil {
		return e
	}
	now := time.Now()
	if _, e = db.Exec("INSERT OR REPLACE INTO "+table+" VALUES(?,?,?)", key, at.UnixNano(), body); e != nil {
		return e
	}
	_, e = db.Exec("DELETE FROM "+table+" WHERE at<=? OR key NOT IN (SELECT key FROM "+table+" ORDER BY at DESC LIMIT 256)", now.Add(-ttl).UnixNano())
	return e
}
func (c *ITunes) fetch(ctx context.Context, key string) ([]itunesResult, bool, error) {
	request, e := http.NewRequestWithContext(ctx, "GET", c.Base+key, nil)
	if e != nil {
		return nil, false, &ProviderError{"The iTunes request could not be prepared."}
	}
	response, e := c.client.Do(request)
	if e != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var timeout interface{ Timeout() bool }
		if errors.As(e, &timeout) && timeout.Timeout() {
			return nil, true, &ProviderError{"iTunes did not answer in time."}
		}
		return nil, true, &ProviderError{"iTunes could not be reached."}
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusForbidden:
		pause := retryAfter(response.Header)
		if pause <= 0 {
			if response.StatusCode == http.StatusForbidden {
				return nil, false, &ProviderError{"iTunes refused the request (HTTP 403)."}
			}
			pause = time.Minute
		}
		c.mu.Lock()
		c.pausedUntil = time.Now().Add(pause)
		c.mu.Unlock()
		return nil, false, &ProviderError{fmt.Sprintf("iTunes refused the request (HTTP %d). Wait %.0f seconds, then retry.", response.StatusCode, math.Ceil(pause.Seconds()))}
	case response.StatusCode >= 500:
		return nil, true, &ProviderError{fmt.Sprintf("iTunes is unavailable (HTTP %d).", response.StatusCode)}
	case response.StatusCode != 200:
		return nil, false, &ProviderError{fmt.Sprintf("iTunes returned an unexpected response (HTTP %d).", response.StatusCode)}
	}
	limit := 4 << 20
	if ctx.Value(collectionWireKey{}) != nil || ctx.Value(itunesAlbumRefreshWireKey{}) != nil {
		limit = maxCollectionWireBytes
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if e != nil {
		return nil, true, &ProviderError{"The iTunes response was interrupted."}
	}
	if wire, ok := ctx.Value(itunesAlbumRefreshWireKey{}).(*itunesAlbumRefreshWire); ok {
		if len(body) > maxCollectionWireBytes {
			return nil, false, &ProviderError{"iTunes collection response exceeds 131072 bytes; earlier observation was kept."}
		}
		wire.body = append([]byte(nil), body...)
		return nil, false, nil
	}
	if wire, ok := ctx.Value(collectionWireKey{}).(*collectionWire); ok {
		if len(body) > maxCollectionWireBytes {
			return nil, false, &ProviderError{"iTunes collection response exceeds 131072 bytes; earlier observation was kept."}
		}
		return nil, false, wire.parse(body)
	}
	if wire, ok := ctx.Value(artistITunesWireKey{}).(*artistITunesWire); ok {
		if len(body) > 4<<20 {
			return nil, false, &artistResponseError{errors.New("iTunes artist response exceeds the existing byte limit")}
		}
		return nil, false, wire.parse(body)
	}
	if collection, ok := ctx.Value(collectionResponseKey{}).(int64); ok {
		if len(body) > 4<<20 {
			return nil, false, &ProviderError{"iTunes collection response exceeds the existing byte limit."}
		}
		results, err := collectionResponse(body, collection)
		return results, false, err
	}
	var data struct {
		Results *[]itunesResult `json:"results"`
	}
	if len(body) > 4<<20 || json.Unmarshal(body, &data) != nil || data.Results == nil {
		return nil, false, &ProviderError{"iTunes returned data that could not be read."}
	}
	return *data.Results, false, nil
}

// wait leaves capacity unchanged until dispatch sends a request. It fails at
// once when the request deadline would pass before a free slot.
func (c *ITunes) wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	now := time.Now()
	at := now
	// After an idle period the window has passed: never count from the past.
	if n := len(c.calls); n >= c.limit && c.calls[n-c.limit].Add(c.window).After(now) {
		at = c.calls[n-c.limit].Add(c.window)
	}
	paused := c.pausedUntil.After(at)
	if paused {
		at = c.pausedUntil
	}
	c.mu.Unlock()
	if d, ok := ctx.Deadline(); ok && at.After(d) {
		seconds := int64(at.Sub(now)/time.Second) + 1
		if paused {
			return &ProviderError{fmt.Sprintf("iTunes asked for a pause. Wait %d seconds, then retry.", seconds)}
		}
		return &ProviderError{fmt.Sprintf("The lookup limit of about %d per minute is reached. Wait %d seconds, then retry.", c.limit, seconds)}
	}
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// candidate validates provider data at the boundary. An unavailable title
// does not discard artist evidence. Other required text stays mandatory, and
// only Apple store links are kept.
func candidate(r itunesResult, store string) (Candidate, bool) {
	if r.TrackID < 1 || r.CollectionID < 1 || !text(r.ArtistName) || !text(r.CollectionName) {
		return Candidate{}, false
	}
	// Do not trim or repair an invalid title into an eligible provider value.
	if !text(r.TrackName) || r.TrackName != strings.TrimSpace(r.TrackName) {
		r.TrackName = ""
	}
	c := Candidate{TrackID: r.TrackID, CollectionID: r.CollectionID, Store: store, Title: r.TrackName, Artist: r.ArtistName, Album: r.CollectionName,
		Disc: max(r.DiscNumber, 0), Discs: max(r.DiscCount, 0), Track: max(r.TrackNumber, 0), Tracks: max(r.TrackCount, 0), Millis: max(r.TrackTimeMillis, 0),
		TrackURL: storeLink(r.TrackViewURL), AlbumURL: storeLink(r.CollectionViewURL)}
	if t, e := time.Parse(time.RFC3339, r.ReleaseDate); e == nil {
		c.Released = t.Format("2006-01-02")
	}
	return c, true
}
func text(s string) bool {
	return s != "" && len(s) <= 1024 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
func storeLink(s string) string {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || (u.Host != "music.apple.com" && u.Host != "itunes.apple.com") || u.User != nil {
		return ""
	}
	return u.String()
}

// SuggestStore is a search hint from the script of the title and artist. It
// does not establish the language of any field.
func SuggestStore(s string) string {
	switch {
	case strings.IndexFunc(s, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana) }) >= 0:
		return "JP"
	case strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0:
		return "HK"
	}
	return "US"
}
