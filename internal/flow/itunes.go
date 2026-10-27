package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Stores are the iTunes storefronts offered for lookup. Mainland China is not
// listed: its public iTunes music search returned no results in checks.
var Stores = []struct{ Code, Name string }{{"HK", "Hong Kong"}, {"TW", "Taiwan"}, {"JP", "Japan"}, {"US", "United States"}, {"GB", "United Kingdom"}}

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
// share one rate limit, one retry policy and a short in-memory cache.
type ITunes struct {
	base   string
	client *http.Client
	limit  int
	window time.Duration
	ttl    time.Duration

	mu    sync.Mutex
	calls []time.Time
	cache map[string]cached
}
type cached struct {
	results []itunesResult
	at      time.Time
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

// NewITunes uses Apple's documented limit of about 20 calls per minute.
func NewITunes(base string) *ITunes {
	return &ITunes{base: base, limit: 20, window: time.Minute, ttl: time.Hour, cache: map[string]cached{},
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Search returns up to 25 songs for free-text terms in one storefront.
func (c *ITunes) Search(ctx context.Context, store, term string, fresh bool) ([]Candidate, int, error) {
	results, e := c.get(ctx, "/search", url.Values{"term": {term}, "country": {store}, "media": {"music"}, "entity": {"song"}, "limit": {"25"}}, fresh)
	if e != nil {
		return nil, 0, e
	}
	var out []Candidate
	skipped := 0
	for _, r := range results {
		if r.WrapperType != "track" || r.Kind != "song" {
			continue
		}
		if c, ok := candidate(r, store); ok {
			out = append(out, c)
		} else {
			skipped++
		}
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

// Album looks up one collection in the storefront that returned it. The album
// artist comes from the collection wrapper, never from a track. Without a
// limit the endpoint lists only 50 songs; 200 covers the largest checked release.
func (c *ITunes) Album(ctx context.Context, store string, id int64) (Release, error) {
	var out Release
	results, e := c.get(ctx, "/lookup", albumQuery(store, id), false)
	if e != nil {
		return out, e
	}
	found := false
	for _, r := range results {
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
func (c *ITunes) ForgetAlbum(store string, id int64) {
	c.mu.Lock()
	delete(c.cache, "/lookup?"+albumQuery(store, id).Encode())
	c.mu.Unlock()
}

func (c *ITunes) get(ctx context.Context, path string, query url.Values, fresh bool) ([]itunesResult, error) {
	key := path + "?" + query.Encode()
	c.mu.Lock()
	hit, ok := c.cache[key]
	c.mu.Unlock()
	if ok && !fresh && time.Since(hit.at) < c.ttl {
		return hit.results, nil
	}
	var results []itunesResult
	var e error
	// One retry for an unreachable or failing service; a refusal is not retried.
	for try := 0; try < 2; try++ {
		if e = c.reserve(ctx); e != nil {
			return nil, e
		}
		var retry bool
		results, retry, e = c.fetch(ctx, key)
		if e == nil || !retry {
			break
		}
	}
	if e != nil {
		return nil, e
	}
	c.mu.Lock()
	if len(c.cache) >= 256 {
		clear(c.cache)
	}
	c.cache[key] = cached{results, time.Now()}
	c.mu.Unlock()
	return results, nil
}
func (c *ITunes) fetch(ctx context.Context, key string) ([]itunesResult, bool, error) {
	request, e := http.NewRequestWithContext(ctx, "GET", c.base+key, nil)
	if e != nil {
		return nil, false, &ProviderError{"The iTunes request could not be prepared."}
	}
	response, e := c.client.Do(request)
	if e != nil {
		var timeout interface{ Timeout() bool }
		if ctx.Err() != nil || (errors.As(e, &timeout) && timeout.Timeout()) {
			return nil, ctx.Err() == nil, &ProviderError{"iTunes did not answer in time."}
		}
		return nil, true, &ProviderError{"iTunes could not be reached."}
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == 403 || response.StatusCode == 429:
		return nil, false, &ProviderError{fmt.Sprintf("iTunes refused the request (HTTP %d). This usually means its limit of about 20 lookups per minute was reached; wait a minute.", response.StatusCode)}
	case response.StatusCode >= 500:
		return nil, true, &ProviderError{fmt.Sprintf("iTunes is unavailable (HTTP %d).", response.StatusCode)}
	case response.StatusCode != 200:
		return nil, false, &ProviderError{fmt.Sprintf("iTunes returned an unexpected response (HTTP %d).", response.StatusCode)}
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, 4<<20+1))
	if e != nil {
		return nil, true, &ProviderError{"The iTunes response was interrupted."}
	}
	var data struct {
		Results *[]itunesResult `json:"results"`
	}
	if len(body) > 4<<20 || json.Unmarshal(body, &data) != nil || data.Results == nil {
		return nil, false, &ProviderError{"iTunes returned data that could not be read."}
	}
	return *data.Results, false, nil
}

// reserve waits for a free slot in the rolling one-minute window, or fails at
// once when the request deadline would pass first.
func (c *ITunes) reserve(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := now
	// After an idle period the window has passed: never reserve in the past.
	if n := len(c.calls); n >= c.limit && c.calls[n-c.limit].Add(c.window).After(now) {
		at = c.calls[n-c.limit].Add(c.window)
	}
	if n := len(c.calls); n > 0 && c.calls[n-1].After(at) {
		at = c.calls[n-1]
	}
	if d, ok := ctx.Deadline(); ok && at.After(d) {
		c.mu.Unlock()
		return &ProviderError{fmt.Sprintf("The lookup limit of about %d per minute is reached. Wait %d seconds, then retry.", c.limit, int(at.Sub(now).Seconds())+1)}
	}
	c.calls = append(c.calls, at)
	if len(c.calls) > c.limit {
		c.calls = c.calls[len(c.calls)-c.limit:]
	}
	c.mu.Unlock()
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return &ProviderError{"The lookup was stopped before iTunes was asked."}
	}
}

// candidate validates provider data at the boundary. Entries with unreadable
// text are skipped, and only Apple store links are kept.
func candidate(r itunesResult, store string) (Candidate, bool) {
	if r.TrackID < 1 || r.CollectionID < 1 || !text(r.TrackName) || !text(r.ArtistName) || !text(r.CollectionName) {
		return Candidate{}, false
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
