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
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MusicBrainz reads release and recording relationship lookups. All requests
// share one schedule of at most one per second, send a contact User-Agent and
// follow no redirects. Successful release answers are cached for one hour;
// relationship previews always request fresh data.
type MusicBrainz struct {
	// Base is the service address; tests point it at a local server.
	Base     string
	db       *sql.DB
	client   *http.Client
	ttl      time.Duration
	dispatch chan struct{}
	pace
}

// pace spaces the requests to one service at least interval apart and keeps
// any longer pause the service asks for.
type pace struct {
	interval time.Duration
	mu       sync.Mutex
	next     time.Time
}

// userAgent names the application and a contact, as MusicBrainz requires.
const userAgent = "music-flow/0.1 (https://henry.wang)"

func newMusicBrainz(db *sql.DB) *MusicBrainz {
	return &MusicBrainz{Base: "https://musicbrainz.org", db: db, pace: pace{interval: time.Second}, ttl: time.Hour, dispatch: make(chan struct{}, 1),
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Identifiers are the imported MusicBrainz release, release-track and
// recording identifiers of a source version. Problem explains why they cannot
// be looked up; nothing is queried then.
type Identifiers struct{ Release, ReleaseTrack, Recording, Problem string }

var mbid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Identifiers reads the tags that Picard and Lidarr write. TagLib reports the
// same keys for FLAC comments, MP4 atoms and MP3 frames. Each tag must hold
// exactly one valid identifier.
func (m Metadata) Identifiers() Identifiers {
	var ids Identifiers
	for _, f := range []struct {
		key, name string
		to        *string
	}{{"MUSICBRAINZ_ALBUMID", "release", &ids.Release}, {"MUSICBRAINZ_RELEASETRACKID", "release track", &ids.ReleaseTrack}, {"MUSICBRAINZ_TRACKID", "recording", &ids.Recording}} {
		v := m.Tags[f.key]
		if len(v) == 0 {
			return Identifiers{Problem: "the imported tags have no MusicBrainz " + f.name + " identifier"}
		}
		*f.to = strings.ToLower(strings.TrimSpace(v[0]))
		if len(v) != 1 || !mbid.MatchString(*f.to) {
			return Identifiers{Problem: "the imported MusicBrainz " + f.name + " identifier is not one valid identifier"}
		}
	}
	return ids
}

// Evidence is the latest MusicBrainz check of a source version's imported
// identifiers. It is review evidence only: it proposes no field values and
// does not establish identity. A failed check keeps the earlier result beside
// the failure.
type Evidence struct {
	Number     int
	SourceHash string
	Identifiers
	At    time.Time
	Fresh bool
	// The release as returned. Listed is true when it lists the imported release
	// track; the track and recording fields are empty otherwise.
	ReleaseID, ReleaseTitle, ReleaseArtist       string
	Media                                        int
	Listed                                       bool
	TrackTitle, TrackArtist                      string
	RecordingID, RecordingTitle, RecordingArtist string
	Disc, Track, Tracks                          int
	// Millis is the release track's length; 0 when MusicBrainz has none.
	Millis   int64
	Failure  string
	FailedAt time.Time
	// Accepted marks evidence the administrator chose to save with approval.
	Accepted bool `json:",omitempty"`
	// TitleStructure permits a separate title review only for a complete,
	// consistent release layout. The check itself remains evidence-only.
	TitleStructure bool `json:",omitempty"`
}

// Check compares one imported or proposed value with MusicBrainz. Result is
// agrees, conflicts or unknown.
type Check struct{ Name, Ours, Theirs, Result string }

// Checks compares the evidence with the imported identifiers, the positions
// given by value and the source duration in seconds.
func (e Evidence) Checks(value func(string) string, seconds float64) []Check {
	result := func(known, same bool) string {
		switch {
		case !known:
			return "unknown"
		case same:
			return "agrees"
		}
		return "conflicts"
	}
	out := []Check{{"Imported release", e.Release, e.ReleaseID, result(true, e.Release == e.ReleaseID)}}
	if !e.Listed {
		return append(out, Check{"Imported release track", e.ReleaseTrack, "not listed on this release", "conflicts"})
	}
	out = append(out, Check{"Imported recording", e.Recording, e.RecordingID, result(true, e.Recording == e.RecordingID)})
	for _, p := range []struct {
		name, key string
		n, total  int
	}{{"Proposed disc", "DISCNUMBER", e.Disc, e.Media}, {"Proposed track", "TRACKNUMBER", e.Track, e.Tracks}} {
		ours := value(p.key)
		n, total, ok := position(ours)
		out = append(out, Check{p.name, ours, fmt.Sprintf("%d/%d", p.n, p.total), result(ok, n == p.n && (total == 0 || total == p.total))})
	}
	theirs := "none given"
	if e.Millis > 0 {
		theirs = clock(int64(math.Round(float64(e.Millis) / 1000)))
	}
	return append(out, Check{"Source duration", clock(int64(math.Round(seconds))), theirs,
		result(e.Millis > 0 && seconds > 0, durationWithin(e.Millis, seconds, 3000))})
}
func clock(s int64) string { return fmt.Sprintf("%d:%02d", s/60, s%60) }

// position reads a position with an optional total, such as 3 or 3/12.
func position(s string) (int, int, bool) {
	a, b, slash := strings.Cut(s, "/")
	n, e := strconv.Atoi(a)
	if e != nil || n < 1 {
		return 0, 0, false
	}
	if !slash {
		return n, 0, true
	}
	total, e := strconv.Atoi(b)
	return n, total, e == nil && total >= n
}

// conflicts counts the checks that disagree.
func conflicts(checks []Check) int {
	n := 0
	for _, c := range checks {
		if c.Result == "conflicts" {
			n++
		}
	}
	return n
}

// MusicBrainzChecks compares current evidence with the values offered for review.
func (j Job) MusicBrainzChecks() []Check {
	if j.MusicBrainz == nil || j.MusicBrainz.At.IsZero() {
		return nil
	}
	seconds := j.Duration
	if j.MatchExcluded("DURATION") {
		seconds = 0
	}
	checks := j.MusicBrainz.Checks(func(key string) string {
		if j.MatchExcluded(key) {
			return ""
		}
		return j.Shown(key)
	}, seconds)
	return checks
}

// CheckMusicBrainz looks up the release named by the imported identifiers of
// a track awaiting its first approval or a different identity and saves the
// result beside the review.
// It changes no proposed value, edit or iTunes candidate. The submitted draft
// is saved first, the request runs without the store lock, and the result is
// discarded if the review or source version changed. A provider failure is
// saved beside the earlier result and returns no error.
func (s *Store) CheckMusicBrainz(ctx context.Context, id int64, rev int, draft map[string]string, fresh bool) error {
	var ids Identifiers
	j, e := s.beginReview(id, rev, draft, func(j *Job) error {
		ids = j.matchFields(j.Proposed).Identifiers()
		if ids.Problem != "" {
			return errors.New("MusicBrainz was not asked: " + ids.Problem)
		}
		return s.checkTitleSource(*j)
	})
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, err := s.current(id, j)
		if err != nil {
			return err
		}
		return s.checkTitleSource(current)
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, e := s.metadataJob(ctx)
	if e != nil {
		return e
	}
	defer done()
	seconds, e := s.duration(ctx, j)
	if e != nil {
		return e
	}
	release, err := s.MusicBrainz.Release(ctx, ids.Release, fresh)
	found := evidence(release, ids)

	s.mu.Lock()
	defer s.mu.Unlock()
	j, e = s.current(id, j)
	if e != nil {
		return e
	}
	if e = s.checkTitleSource(j); e != nil {
		return e
	}
	j.Duration = seconds
	n := 1
	if j.MusicBrainz != nil {
		n = j.MusicBrainz.Number + 1
	}
	how := fmt.Sprintf("MusicBrainz check %d of release %s", n, ids.Release)
	if fresh {
		how += ", cache bypassed"
	}
	var provider *ProviderError
	switch {
	case errors.As(err, &provider):
		if j.MusicBrainz == nil {
			j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, Identifiers: ids}
		}
		j.MusicBrainz.Number, j.MusicBrainz.Failure, j.MusicBrainz.FailedAt = n, how+" failed: "+provider.Message, time.Now().UTC()
		j.Message = j.MusicBrainz.Failure + " " + j.MusicBrainz.Kept()
	case err != nil:
		return err
	default:
		if old := j.MusicBrainz; old == nil || old.TrackTitle != found.TrackTitle {
			if e = s.compareMatchAgain(j.ID); e != nil {
				return e
			}
		}
		found.Number, found.SourceHash, found.At, found.Fresh = n, j.SourceHash, time.Now().UTC(), fresh
		j.MusicBrainz = &found
		checks := j.MusicBrainzChecks()
		j.Message = fmt.Sprintf("%s: %d of %d checks conflict. Review the evidence; it changes no field and does not verify identity.", how, conflicts(checks), len(checks))
	}
	return s.save(&j)
}

// Kept says what a failed check left in place.
func (e Evidence) Kept() string {
	if e.At.IsZero() {
		return "No MusicBrainz evidence was received. iTunes candidates and your edits are kept."
	}
	return "Earlier MusicBrainz evidence, iTunes candidates and your edits are kept."
}

type mbCredit []struct{ Name, Joinphrase string }

func (c mbCredit) String() string {
	var b strings.Builder
	for _, a := range c {
		b.WriteString(a.Name + a.Joinphrase)
	}
	return b.String()
}

// mbRelease holds the fields of a release lookup that evidence uses.
type mbRelease struct {
	ID, Title string
	Credit    mbCredit `json:"artist-credit"`
	Media     []struct {
		Position        int
		TrackCount      int               `json:"track-count"`
		TrackOffset     int               `json:"track-offset,omitempty"`
		Pregap          json.RawMessage   `json:"pregap,omitempty"`
		DataTracks      []json.RawMessage `json:"data-tracks,omitempty"`
		DataTrackCount  int               `json:"data-track-count,omitempty"`
		DataTrackOffset int               `json:"data-track-offset,omitempty"`
		Tracks          []struct {
			ID, Title string
			Position  int
			Length    *int64
			Credit    mbCredit `json:"artist-credit"`
			Recording struct {
				ID, Title string
				Credit    mbCredit `json:"artist-credit"`
			}
		}
	}
}

// evidence finds the imported release track in a validated release.
func evidence(r mbRelease, ids Identifiers) Evidence {
	e := Evidence{Identifiers: ids, ReleaseID: r.ID, ReleaseTitle: r.Title, ReleaseArtist: r.Credit.String(), Media: len(r.Media), TitleStructure: r.titleStructure()}
	for _, m := range r.Media {
		for _, t := range m.Tracks {
			if t.ID == ids.ReleaseTrack {
				e.Listed, e.Disc, e.Track, e.Tracks = true, m.Position, t.Position, m.TrackCount
				e.TrackTitle, e.TrackArtist = t.Title, t.Credit.String()
				e.RecordingID, e.RecordingTitle, e.RecordingArtist = t.Recording.ID, t.Recording.Title, t.Recording.Credit.String()
				if t.Length != nil {
					e.Millis = *t.Length
				}
			}
		}
	}
	return e
}

// valid checks every value that evidence can keep, for every track, before
// the release is cached: a cached release is then readable for any track.
func (r mbRelease) valid() bool {
	credit := func(c mbCredit) bool { v := c.String(); return v == "" || text(v) }
	if !mbid.MatchString(r.ID) || !text(r.Title) || !credit(r.Credit) {
		return false
	}
	for _, m := range r.Media {
		for _, t := range m.Tracks {
			if !mbid.MatchString(t.ID) || !mbid.MatchString(t.Recording.ID) || !text(t.Title) || !text(t.Recording.Title) ||
				!credit(t.Credit) || !credit(t.Recording.Credit) || (t.Length != nil && *t.Length < 0) {
				return false
			}
		}
	}
	return true
}

type releaseIdentityMismatch struct {
	*ProviderError
}

func (e *releaseIdentityMismatch) Unwrap() error { return e.ProviderError }

// Release looks up a release with its media, recordings and artist credits.
// id must already be a valid identifier.
func (c *MusicBrainz) Release(ctx context.Context, id string, fresh bool) (mbRelease, error) {
	var r mbRelease
	key := "/ws/2/release/" + id + "?" + url.Values{"inc": {"recordings artist-credits"}, "fmt": {"json"}}.Encode()
	if !fresh {
		var saved mbRelease
		hit, _, err := cached(c.db, "musicbrainz_cache", key, c.ttl, &saved)
		if err != nil {
			return r, err
		}
		if hit && saved.ID == id {
			return saved, nil
		}
	}
	body, e := c.get(ctx, key)
	if e != nil {
		return r, e
	}
	if json.Unmarshal(body, &r) != nil || !r.valid() {
		return mbRelease{}, &ProviderError{"MusicBrainz returned data that could not be read."}
	}
	if r.ID != id {
		return mbRelease{}, &releaseIdentityMismatch{&ProviderError{"MusicBrainz returned a different release than requested."}}
	}
	return r, keep(c.db, "musicbrainz_cache", key, time.Now(), c.ttl, r)
}

// get shares pacing, bounded transport and one transient retry across lookups.
func (c *MusicBrainz) get(ctx context.Context, key string) ([]byte, error) {
	if err := checkArtistProviderBoundary(ctx); err != nil {
		return nil, err
	}
	done, err := lockProviderRequest(ctx, c.dispatch)
	if err != nil {
		return nil, err
	}
	defer done()
	var body []byte
	var e error
	for try := 0; try < 2; try++ {
		if e = checkArtistProviderBoundary(ctx); e != nil {
			return nil, e
		}
		if e = c.wait(ctx, "MusicBrainz", "about one request per second"); e != nil {
			return nil, e
		}
		if e = checkProviderRequest(ctx); e != nil {
			return nil, e
		}
		release, err := lockAutomationDispatch(ctx)
		if err != nil {
			return nil, err
		}
		var retry bool
		body, retry, e = c.fetch(ctx, key, release)
		// Account at completion while dispatch is held. Slow checks or
		// transport cannot let the next request overtake this request.
		c.mu.Lock()
		if next := time.Now().Add(c.interval); next.After(c.next) {
			c.next = next
		}
		c.mu.Unlock()
		if e == nil || !retry {
			break
		}
	}
	return body, e
}
func (c *MusicBrainz) fetch(ctx context.Context, key string, release func()) ([]byte, bool, error) {
	var r []byte
	request, e := http.NewRequestWithContext(ctx, "GET", c.Base+key, nil)
	if e != nil {
		release()
		return r, false, &ProviderError{"The MusicBrainz request could not be prepared."}
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "application/json")
	response, e := c.client.Do(request)
	release()
	if e != nil {
		if err := ctx.Err(); err != nil {
			return r, false, err
		}
		var timeout interface{ Timeout() bool }
		if errors.As(e, &timeout) && timeout.Timeout() {
			return r, true, &ProviderError{"MusicBrainz did not answer in time."}
		}
		return r, true, &ProviderError{"MusicBrainz could not be reached."}
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == 404:
		if strings.HasPrefix(key, "/ws/2/release/") {
			return r, false, &ProviderError{"MusicBrainz has no release with the imported release identifier."}
		}
		return r, false, &ProviderError{"MusicBrainz has no recording with the requested recording identifier."}
	case response.StatusCode == 429 || response.StatusCode == 503:
		// MusicBrainz refuses with 503 when requests arrive too fast.
		wait := c.pause(response.Header)
		return r, true, &ProviderError{fmt.Sprintf("MusicBrainz is busy or limiting requests (HTTP %d). Wait %.0f seconds, then check again.", response.StatusCode, math.Ceil(wait.Seconds()))}
	case response.StatusCode >= 500:
		return r, true, &ProviderError{fmt.Sprintf("MusicBrainz is unavailable (HTTP %d).", response.StatusCode)}
	case response.StatusCode != 200:
		return r, false, &ProviderError{fmt.Sprintf("MusicBrainz returned an unexpected response (HTTP %d).", response.StatusCode)}
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, 4<<20+1))
	if err := ctx.Err(); err != nil {
		return r, false, err
	}
	if e != nil {
		return r, true, &ProviderError{"The MusicBrainz response was interrupted."}
	}
	if len(body) > 4<<20 {
		if ctx.Value(artistRefreshRequestKey{}) != nil {
			return r, false, &artistResponseError{errors.New("MusicBrainz artist response exceeds the existing byte limit")}
		}
		return r, false, &ProviderError{"MusicBrainz returned data that could not be read."}
	}
	return body, false, nil
}

// retryAfter reads a Retry-After pause in delay-seconds or as an HTTP-date,
// which is relative to the response Date when present. A pause too long for a
// Duration saturates rather than overflows; an invalid value asks for none.
func retryAfter(h http.Header) time.Duration {
	v := h.Get("Retry-After")
	if n, e := strconv.ParseUint(v, 10, 64); e == nil || errors.Is(e, strconv.ErrRange) {
		if n > math.MaxInt64/uint64(time.Second) {
			return math.MaxInt64
		}
		return time.Duration(n) * time.Second
	}
	at, e := http.ParseTime(v)
	if e != nil {
		return 0
	}
	if now, e := http.ParseTime(h.Get("Date")); e == nil {
		return at.Sub(now)
	}
	return time.Until(at)
}

// pause delays later requests by the Retry-After pause of a busy answer, at
// least one second, and returns it.
func (p *pace) pause(h http.Header) time.Duration {
	wait := max(retryAfter(h), time.Second)
	p.mu.Lock()
	if t := time.Now().Add(wait); t.After(p.next) {
		p.next = t
	}
	p.mu.Unlock()
	return wait
}

// reserve takes the next free slot once it has come, or fails at once when
// the request deadline would pass first. A waiting request takes no slot, so
// a pause asked for meanwhile delays it too. name and rate describe the
// service in the failure.
func (p *pace) reserve(ctx context.Context, name, rate string) error {
	for {
		if err := p.wait(ctx, name, rate); err != nil {
			return err
		}
		p.mu.Lock()
		now := time.Now()
		if !p.next.After(now) {
			p.next = now.Add(p.interval)
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
	}
}

// wait leaves capacity unchanged. Serialized dispatch accounts for sent requests.
func (p *pace) wait(ctx context.Context, name, rate string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.mu.Lock()
		now, at := time.Now(), p.next
		p.mu.Unlock()
		if !at.After(now) {
			return nil
		}
		if d, ok := ctx.Deadline(); ok && at.After(d) {
			return &ProviderError{fmt.Sprintf("%s allows %s and asked for a pause. Wait %d seconds, then check again.", name, rate, int(at.Sub(now).Seconds())+1)}
		}
		timer := time.NewTimer(time.Until(at))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}
