package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// AcoustID looks up audio fingerprints with the AcoustID web service. Nothing
// is sent until an application key is set. Each lookup is a POST form, so the
// key and fingerprint never appear in an address; requests share one schedule
// of at most three per second and follow no redirects. Manual checks always
// request a fresh result.
type AcoustID struct {
	// Base is the service address; tests point it at a local server.
	Base        string
	key         string
	client      *http.Client
	dispatch    chan struct{}
	dryRunCache map[string]Fingerprint // successful dry-run lookups by source hash, under pace.mu
	pace
}

func newAcoustID() *AcoustID {
	return &AcoustID{Base: "https://api.acoustid.org", pace: pace{interval: 334 * time.Millisecond}, dispatch: make(chan struct{}, 1),
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

var acoustIDKey = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)

// SetKey sets the application key read from its mounted file. The key is
// never shown, logged or recorded.
func (c *AcoustID) SetKey(key string) error {
	if !acoustIDKey.MatchString(key) {
		return errors.New("the AcoustID application key file must hold one key of 1 to 128 visible ASCII characters")
	}
	c.key = key
	return nil
}

// Ready reports whether an application key is set.
func (c *AcoustID) Ready() bool { return c.key != "" }

// Fingerprint is the latest AcoustID lookup of a source version's audio
// fingerprint. It is review evidence only: similar audio does not establish
// the recording, edition, release track or position, and it proposes no
// value. The fingerprint itself is not kept. A failed lookup keeps the
// earlier result beside the failure.
type Fingerprint struct {
	Number     int
	SourceHash string
	At         time.Time
	// Seconds is the duration sent with the fingerprint.
	Seconds  int
	Results  []Match
	Failure  string
	FailedAt time.Time
	// Accepted marks evidence the administrator chose to save with approval.
	Accepted bool `json:",omitempty"`
}

// Match is one AcoustID track, a cluster of similar fingerprints, with its
// score from 0 to 1 and the MusicBrainz recordings linked to it.
type Match struct {
	ID         string
	Score      float64
	Recordings []string
}

// Recordings lists each returned recording identifier once.
func (f Fingerprint) Recordings() []string {
	var out []string
	seen := make(map[string]struct{})
	for _, m := range f.Results {
		for _, r := range m.Recordings {
			if _, ok := seen[r]; !ok {
				seen[r] = struct{}{}
				out = append(out, r)
			}
		}
	}
	return out
}

// RecordingFingerprintComparison compares saved discovery evidence only. It
// does not read source bytes or establish the identity of a recording.
func (j Job) RecordingFingerprintComparison(id string) string {
	if j.fingerprintExcluded() {
		return "Fingerprint comparison is excluded for this song."
	}
	f, p := j.AcoustID, j.RecordingSearch
	if !j.CanLookup() || j.SourceHash == "" || f == nil || f.At.IsZero() || f.SourceHash != j.SourceHash || p == nil || p.Source != j.Source || p.SourceHash != j.SourceHash {
		return "No saved fingerprint recording identifiers are available for comparison with this source."
	}
	ids := f.Recordings()
	if len(ids) == 0 {
		return "No saved fingerprint recording identifiers are available for comparison with this source."
	}
	prior := "This compares saved evidence for the last scanned source version; the file may have changed since then. "
	if f.Failure != "" {
		prior += "A recorded fingerprint attempt failed; this comparison uses an earlier saved result. "
	}
	var ambiguity string
	if len(ids) > 1 {
		ambiguity = fmt.Sprintf(" The saved fingerprint lists %d recordings and does not choose between them.", len(ids))
	}
	if slices.Contains(ids, id) {
		return prior + "The saved fingerprint lists this recording identifier. Similar audio does not establish identity." + ambiguity
	}
	return prior + "The saved fingerprint does not list this recording identifier. Its absence does not rule out this recording." + ambiguity
}

// Kept says what a failed lookup left in place.
func (f Fingerprint) Kept() string {
	if f.At.IsZero() {
		return "No AcoustID evidence was received. Other evidence and your edits are kept."
	}
	return "Earlier AcoustID evidence, other evidence and your edits are kept."
}

// ImportedRecording is the single valid MusicBrainz recording identifier in
// the imported tags, or empty.
func (j Job) ImportedRecording() string {
	v := j.Proposed.Tags["MUSICBRAINZ_TRACKID"]
	if len(v) != 1 || !mbid.MatchString(strings.ToLower(strings.TrimSpace(v[0]))) {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(v[0]))
}

// FingerprintSummary describes the current AcoustID evidence without
// treating it as identity.
func (j Job) FingerprintSummary() string {
	if j.fingerprintExcluded() {
		return "Fingerprint comparison is excluded for this song."
	}
	f := j.AcoustID
	if f == nil || f.At.IsZero() {
		return ""
	}
	ids := f.Recordings()
	var b strings.Builder
	switch {
	case len(f.Results) == 0:
		b.WriteString("AcoustID returned no match. This is not evidence against the imported identity: its coverage is incomplete.")
	case len(ids) == 0:
		fmt.Fprintf(&b, "AcoustID matched %d fingerprint cluster(s) without a linked MusicBrainz recording.", len(f.Results))
	case len(ids) == 1:
		b.WriteString("AcoustID returned one MusicBrainz recording.")
	default:
		fmt.Fprintf(&b, "Ambiguous: AcoustID returned %d different MusicBrainz recordings, and the fingerprint does not choose between them.", len(ids))
	}
	switch imported := j.ImportedRecording(); {
	case len(ids) == 0:
	case imported == "":
		b.WriteString(" The imported tags have no recording identifier to compare.")
	case slices.Contains(ids, imported):
		b.WriteString(" The imported recording identifier is among them.")
	default:
		b.WriteString(" The imported recording identifier is not among them.")
	}
	b.WriteString(" Similar audio does not establish the recording, edition, release track or position; no field was changed.")
	return b.String()
}

// CheckFingerprint sends the audio fingerprint of a track awaiting its first
// approval or a different identity to AcoustID and saves the returned
// recording identifiers beside the review. It changes no proposed value,
// edit, candidate or other check. Nothing is sent without an application key.
// The submitted draft is saved first, the fingerprint comes from a private
// snapshot of the reviewed source version, and the result is discarded if the
// review or source version changed. A provider failure is saved beside the
// earlier result and returns no error.
func (s *Store) CheckFingerprint(ctx context.Context, id int64, rev int, draft map[string]string) error {
	j, e := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.fingerprintExcluded() {
			return errors.New("fingerprint lookup requires the fingerprint and duration matching fields")
		}
		if !s.AcoustID.Ready() {
			return errors.New("AcoustID is not set up: no application key is configured, so nothing was sent")
		}
		return nil
	})
	if e != nil {
		return e
	}
	// One bound covers the wait for a slot, the snapshot, the fingerprint and
	// the request.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	done, e := s.metadataJob(ctx)
	if e != nil {
		return e
	}
	defer done()
	seconds, print, e := s.fingerprintSource(ctx, j, filepath.Join(s.OutputPath, ".staging"))
	if e != nil {
		return e
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
		return s.recheckLookup(id, j)
	})
	found, err := s.AcoustID.Lookup(ctx, int(math.Round(seconds)), print)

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
	if j.AcoustID != nil {
		n = j.AcoustID.Number + 1
	}
	how := fmt.Sprintf("AcoustID check %d", n)
	var provider *ProviderError
	switch {
	case errors.As(err, &provider):
		if j.AcoustID == nil {
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash}
		}
		j.AcoustID.Number, j.AcoustID.Failure, j.AcoustID.FailedAt = n, how+" failed: "+provider.Message, time.Now().UTC()
		j.Message = j.AcoustID.Failure + " " + j.AcoustID.Kept()
	case err != nil:
		return err
	default:
		j.AcoustID = &Fingerprint{Number: n, SourceHash: j.SourceHash, At: time.Now().UTC(), Seconds: int(math.Round(seconds)), Results: found}
		j.Message = how + ": " + j.FingerprintSummary()
	}
	return s.save(&j)
}

// fingerprintSource computes a fingerprint from a private copy bound to the scanned bytes.
func (s *Store) fingerprintSource(ctx context.Context, j Job, parent string) (float64, string, error) {
	var seconds float64
	var print string
	e := s.snapshotIn(ctx, j, parent, "fingerprint-", func(dir, p string) error {
		info, e := inspect(ctx, p)
		if e != nil {
			return e
		}
		seconds = info.Duration
		fingerprint := filepath.Join(dir, "fingerprint")
		defer func() {
			if err := os.Remove(fingerprint); err != nil && !errors.Is(err, os.ErrNotExist) {
				logPrivateStagingRemoval("fingerprint", dir, err)
			}
		}()
		print, e = chromaprint(ctx, p, fingerprint)
		return e
	})
	return seconds, print, e
}

// automationFingerprint reuses only successful, source-bound lookups. The
// process cache avoids a repeat request on each scan and writes no job evidence.
func (s *Store) automationFingerprint(ctx context.Context, j Job, witness string) (*Fingerprint, error) {
	client := s.AcoustID
	client.mu.Lock()
	cached, hit := client.dryRunCache[j.SourceHash]
	client.mu.Unlock()
	if hit && time.Since(cached.At) < time.Hour {
		return &cached, nil
	}
	parent, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return nil, err
	}
	for _, path := range []string{s.InputPath, s.OutputPath} {
		root, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		if rel, err := filepath.Rel(root, parent); err != nil || filepath.IsLocal(rel) {
			return nil, errors.New("the fingerprint temporary directory must be outside the media roots")
		}
	}
	seconds, print, err := s.fingerprintSource(ctx, j, parent)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
		seen, err := s.automationFileWitness(j.Source)
		if err != nil || seen != witness {
			return errors.New("the source changed before the fingerprint request")
		}
		return nil
	})
	duration := int(math.Round(seconds))
	found, err := client.Lookup(ctx, duration, print)
	if err != nil {
		return nil, err
	}
	f := Fingerprint{Number: 1, SourceHash: j.SourceHash, At: time.Now().UTC(), Seconds: duration, Results: found}
	client.mu.Lock()
	if client.dryRunCache == nil {
		client.dryRunCache = make(map[string]Fingerprint)
	}
	if len(client.dryRunCache) >= AutomationDryRunLimit {
		var oldest string
		for hash, entry := range client.dryRunCache {
			if oldest == "" || entry.At.Before(client.dryRunCache[oldest].At) {
				oldest = hash
			}
		}
		delete(client.dryRunCache, oldest)
	}
	client.dryRunCache[j.SourceHash] = f
	client.mu.Unlock()
	return &f, nil
}

// Lookup asks AcoustID for the MusicBrainz recordings linked to a fingerprint
// of audio lasting seconds. An unreachable, failing or busy service is asked
// once more, after any pause it asks for.
func (c *AcoustID) Lookup(ctx context.Context, seconds int, print string) ([]Match, error) {
	form := url.Values{"client": {c.key}, "duration": {strconv.Itoa(seconds)}, "fingerprint": {print}, "meta": {"recordingids"}, "format": {"json"}}.Encode()
	done, err := lockProviderRequest(ctx, c.dispatch)
	if err != nil {
		return nil, err
	}
	defer done()
	var found []Match
	var e error
	for try := 0; try < 2; try++ {
		if e = c.wait(ctx, "AcoustID", "at most three requests per second"); e != nil {
			return nil, e
		}
		var retry bool
		found, retry, e = c.fetch(ctx, form)
		if e == nil || !retry {
			break
		}
	}
	return found, e
}
func (c *AcoustID) fetch(ctx context.Context, form string) ([]Match, bool, error) {
	request, e := http.NewRequestWithContext(ctx, "POST", c.Base+"/v2/lookup", strings.NewReader(form))
	if e != nil {
		return nil, false, &ProviderError{"The AcoustID request could not be prepared."}
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "application/json")
	release, e := lockAutomationDispatch(ctx)
	if e != nil {
		return nil, false, e
	}
	if e = checkProviderRequest(ctx); e != nil {
		release()
		return nil, false, e
	}
	response, e := c.client.Do(request)
	release()
	defer func() {
		c.mu.Lock()
		if next := time.Now().Add(c.interval); next.After(c.next) {
			c.next = next
		}
		c.mu.Unlock()
	}()
	if e != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var timeout interface{ Timeout() bool }
		if errors.As(e, &timeout) && timeout.Timeout() {
			return nil, true, &ProviderError{"AcoustID did not answer in time."}
		}
		return nil, true, &ProviderError{"AcoustID could not be reached."}
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == 429 || response.StatusCode == 503:
		wait := c.pause(response.Header)
		return nil, true, &ProviderError{fmt.Sprintf("AcoustID is busy or limiting requests (HTTP %d). Wait %.0f seconds, then check again.", response.StatusCode, math.Ceil(wait.Seconds()))}
	case response.StatusCode >= 500:
		return nil, true, &ProviderError{fmt.Sprintf("AcoustID is unavailable (HTTP %d).", response.StatusCode)}
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if e != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		return nil, true, &ProviderError{"The AcoustID response was interrupted."}
	}
	var reply struct {
		Status string
		Error  struct{ Code int }
		// Results is a pointer so that a missing list is told from an empty one.
		Results *[]struct {
			ID string
			// Score is required; a pointer tells a missing or null score from 0.
			Score      *float64
			Recordings []struct{ ID string }
		}
	}
	readable := len(body) <= 1<<20 && json.Unmarshal(body, &reply) == nil
	// The provider's own error text is not shown: only its numeric code.
	switch {
	case readable && reply.Status == "error" && reply.Error.Code > 0:
		return nil, false, &ProviderError{fmt.Sprintf("AcoustID refused the request (HTTP %d, error code %d).", response.StatusCode, reply.Error.Code)}
	case response.StatusCode != 200:
		return nil, false, &ProviderError{fmt.Sprintf("AcoustID returned an unexpected response (HTTP %d).", response.StatusCode)}
	case !readable || reply.Status != "ok" || reply.Results == nil:
		return nil, false, &ProviderError{"AcoustID returned data that could not be read."}
	}
	found := []Match{}
	for _, r := range *reply.Results {
		if !mbid.MatchString(r.ID) || r.Score == nil || *r.Score < 0 || *r.Score > 1 {
			return nil, false, &ProviderError{"AcoustID returned data that could not be read."}
		}
		m := Match{ID: r.ID, Score: *r.Score}
		for _, rec := range r.Recordings {
			if !mbid.MatchString(rec.ID) {
				return nil, false, &ProviderError{"AcoustID returned data that could not be read."}
			}
			m.Recordings = append(m.Recordings, rec.ID)
		}
		found = append(found, m)
	}
	return found, false, nil
}
