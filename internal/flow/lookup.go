package flow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Query is one user-requested lookup: the storefront, whether the title is
// paired with the artist or the album, and whether to bypass cached results.
type Query struct {
	Store, By string
	Fresh     bool `json:"-"`
}

// Lookup searches iTunes for an unapproved review. The submitted draft is
// saved first, the request runs without the store lock, and the result is
// saved only if the review and source version are unchanged. A provider
// failure is saved beside earlier results and returns no error.
func (s *Store) Lookup(ctx context.Context, id int64, rev int, draft map[string]string, q Query) error {
	if !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == q.Store }) {
		return errors.New("choose a listed iTunes storefront")
	}
	other := map[string]string{"artist": "ARTIST", "album": "ALBUM"}[q.By]
	if other == "" {
		return errors.New("search by title and artist, or by title and album")
	}
	var term string
	j, e := s.beginReview(id, rev, draft, func(j *Job) error {
		j.Query = &Query{Store: q.Store, By: q.By}
		title, with := words(j.Shown("TITLE")), words(j.Shown(other))
		if title == "" || with == "" {
			return fmt.Errorf("enter the title and %s to search by", strings.ToLower(fieldName[other]))
		}
		term = title + " " + with
		if len(term) > 300 {
			return errors.New("the title and search field are too long to search")
		}
		return nil
	})
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	seconds, e := s.duration(ctx, j)
	if e != nil {
		return e
	}
	found, skipped, err := s.Catalogue.Search(ctx, q.Store, term, q.Fresh)

	s.mu.Lock()
	defer s.mu.Unlock()
	j, e = s.current(id, j)
	if e != nil {
		return e
	}
	j.Duration = seconds
	n := 1
	if j.Lookup != nil {
		n = j.Lookup.Number + 1
	}
	how := fmt.Sprintf("Lookup %d in the iTunes %s storefront by title and %s", n, q.Store, q.By)
	if q.Fresh {
		how += ", cache bypassed"
	}
	if e = failed(&j, n, how, err); e != nil {
		return e
	}
	if err == nil {
		rank(found, j, q.By, seconds)
		j.Lookup = &Lookup{Number: n, SourceHash: j.SourceHash, Store: q.Store, By: q.By, At: time.Now().UTC(), Fresh: q.Fresh, Candidates: found, Skipped: skipped}
		j.Message = fmt.Sprintf("%s: %d candidates. Choose the matching release, or enter the fields manually.", how, len(found))
		if len(found) == 0 {
			j.Message = how + ": no songs found. Check the title, try another storefront or search field, or enter the fields manually."
		}
	}
	return s.save(&j)
}

// Select confirms a listed candidate with its release lookup and proposes its
// values. Drafted manual corrections stay in place over catalogue values.
func (s *Store) Select(ctx context.Context, id int64, rev int, draft map[string]string, track int64) error {
	var picked Candidate
	j, e := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Lookup == nil || j.Lookup.SourceHash != j.SourceHash {
			return errors.New("find metadata before choosing a candidate")
		}
		i := slices.IndexFunc(j.Lookup.Candidates, func(c Candidate) bool { return c.TrackID == track })
		if i < 0 {
			return errors.New("choose one of the listed candidates")
		}
		picked = j.Lookup.Candidates[i]
		return nil
	})
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	release, err := s.Catalogue.Album(ctx, picked.Store, picked.CollectionID)
	var chosen Selection
	if err == nil {
		chosen, err = confirm(picked, release)
	}
	if err != nil {
		s.Catalogue.ForgetAlbum(picked.Store, picked.CollectionID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	j, e = s.current(id, j)
	if e != nil {
		return e
	}
	how := fmt.Sprintf("Choosing iTunes track %d in release %d (%s storefront)", picked.TrackID, picked.CollectionID, picked.Store)
	if e = failed(&j, j.Lookup.Number, how, err); e != nil {
		return e
	}
	if err == nil {
		chosen.SourceHash, chosen.At = j.SourceHash, time.Now().UTC()
		j.Selected = &chosen
		j.Message = fmt.Sprintf("Candidate chosen from lookup %d: iTunes track %d in release %d (%s storefront). Review the proposed values, then approve.",
			j.Lookup.Number, chosen.TrackID, chosen.CollectionID, chosen.Store)
	}
	return s.save(&j)
}

var fieldName = map[string]string{"ARTIST": "Artist", "ALBUM": "Album"}

// beginReview saves the submitted manual corrections, note and search
// controls before any network request, so they survive a failed or slow
// lookup. A rejected check saves nothing.
func (s *Store) beginReview(id int64, rev int, draft map[string]string, check func(*Job) error) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return j, e
	}
	if j.Revision != rev {
		return j, errors.New("review changed; reload before trying again")
	}
	if !j.CanLookup() {
		return j, errors.New("metadata lookup is available only for tracks waiting for their first approval")
	}
	if e = j.setDraft(draft); e != nil {
		return j, e
	}
	if e = check(&j); e != nil {
		return j, e
	}
	// Save before returning: the result must carry the saved revision.
	e = s.save(&j)
	return j, e
}

// current rereads the job after a request and discards the result if anything
// saved the review, or changed its source, in the meantime.
func (s *Store) current(id int64, before Job) (Job, error) {
	j, e := s.get(id)
	if e != nil {
		return j, e
	}
	if j.Revision != before.Revision || j.SourceHash != before.SourceHash || !j.CanLookup() {
		return j, errors.New("the review changed during the lookup, so its result was discarded; reload and try again")
	}
	return j, nil
}

// failed records a provider failure on the job, keeping earlier candidates,
// any chosen candidate and drafted corrections. Other errors are returned.
func failed(j *Job, n int, how string, err error) error {
	var provider *ProviderError
	if err == nil {
		return nil
	}
	if !errors.As(err, &provider) {
		return err
	}
	if j.Lookup == nil {
		j.Lookup = &Lookup{SourceHash: j.SourceHash}
	}
	j.Lookup.Number = n
	j.Lookup.Failure = how + " failed: " + provider.Message
	j.Lookup.FailedAt = time.Now().UTC()
	j.Message = j.Lookup.Failure + " Earlier candidates, any chosen candidate and your edits are kept. Retry lookup, try another storefront, or enter the fields manually."
	return nil
}

// confirm takes the chosen track's values from the release lookup and
// rejects a release that does not list it with a position.
func confirm(picked Candidate, r Release) (Selection, error) {
	i := slices.IndexFunc(r.Songs, func(c Candidate) bool { return c.TrackID == picked.TrackID })
	if i < 0 {
		return Selection{}, &ProviderError{"the storefront's listing of this release does not include the chosen track."}
	}
	song := r.Songs[i]
	if song.Disc < 1 || song.Track < 1 {
		return Selection{}, &ProviderError{"iTunes gives no disc and track position for this track."}
	}
	song.Album = r.Title
	song.TitleMatch, song.ArtistMatch, song.AlbumMatch = picked.TitleMatch, picked.ArtistMatch, picked.AlbumMatch
	return Selection{Candidate: song, AlbumArtist: r.Artist, Listed: len(r.Songs), Total: r.Tracks}, nil
}

// rank marks exact text matches and orders candidates by them and by duration.
// It never removes a candidate: rank and duration are evidence, not identity.
func rank(found []Candidate, j Job, by string, seconds float64) {
	score := func(c Candidate) int {
		n := 0
		for _, ok := range []bool{c.TitleMatch, c.ArtistMatch, c.AlbumMatch} {
			if ok {
				n += 3
			}
		}
		if d := math.Abs(float64(c.Millis)/1000 - seconds); d <= 3 {
			n += 2
		} else if d <= 10 {
			n++
		}
		return n
	}
	artists := strings.Split(j.Shown("ARTIST"), "\n")
	for i := range found {
		c := &found[i]
		c.TitleMatch = same(c.Title, j.Shown("TITLE"))
		c.ArtistMatch = same(c.Artist, strings.Join(artists, ", ")) || slices.IndexFunc(artists, func(a string) bool {
			return words(a) == "" || !strings.Contains(strings.ToLower(c.Artist), strings.ToLower(words(a)))
		}) < 0
		c.AlbumMatch = by == "album" && same(c.Album, j.Shown("ALBUM"))
	}
	slices.SortStableFunc(found, func(a, b Candidate) int { return cmp.Compare(score(b), score(a)) })
}
func words(s string) string { return strings.Join(strings.Fields(s), " ") }
func same(a, b string) bool { return words(a) != "" && strings.EqualFold(words(a), words(b)) }

// duration measures the reviewed source version for jobs scanned before
// durations were recorded.
func (s *Store) duration(ctx context.Context, j Job) (float64, error) {
	if j.Duration > 0 {
		return j.Duration, nil
	}
	dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), "lookup-")
	if e != nil {
		return 0, e
	}
	defer os.RemoveAll(dir)
	snapshot := filepath.Join(dir, "source"+strings.ToLower(filepath.Ext(j.Source)))
	hash, e := copySource(s.input, j.Source, snapshot)
	if e != nil {
		return 0, e
	}
	if hash != j.SourceHash {
		return 0, errors.New("source changed; scan and review it again")
	}
	info, e := inspect(ctx, snapshot)
	return info.Duration, e
}
