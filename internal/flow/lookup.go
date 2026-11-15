package flow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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

// These explicit, bounded search hints do not classify the language of
// imported or returned text, and never change the search text.
const (
	SimplifiedChineseStores  = "simplified-chinese"
	TraditionalChineseStores = "traditional-chinese"
	JapaneseStores           = "japanese"
)

// Lookup searches iTunes for an unapproved review. The submitted draft is
// saved first, the request runs without the store lock, and the result is
// saved only if the review and source version are unchanged. A provider
// failure is saved beside earlier results and returns no error.
func (s *Store) Lookup(ctx context.Context, id int64, rev int, draft map[string]string, q Query) error {
	if q.Store != SimplifiedChineseStores && q.Store != TraditionalChineseStores && q.Store != JapaneseStores && !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == q.Store }) {
		return errors.New("choose a listed iTunes storefront")
	}
	other := map[string]string{"artist": "ARTIST", "album": "ALBUM"}[q.By]
	if other == "" {
		return errors.New("search by title and artist, or by title and album")
	}
	var term string
	j, e := s.beginReview(id, rev, draft, func(j *Job) error {
		if err := j.checkCollectionEvidence(); err != nil {
			return err
		}
		if j.hasCollectionEvidence() {
			if err := s.checkTitleSource(*j); err != nil {
				return err
			}
		}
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
	done, e := s.metadataJob(ctx)
	if e != nil {
		return e
	}
	defer done()
	if j.hasCollectionEvidence() {
		if e = s.recheckLookup(id, j); e != nil {
			return e
		}
	}
	seconds, e := s.duration(ctx, j)
	if e != nil {
		return e
	}
	stores := []string{q.Store}
	var attempts []LookupAttempt
	switch q.Store {
	case SimplifiedChineseStores:
		stores = []string{"CN", "HK", "TW"}
	case TraditionalChineseStores:
		stores = []string{"TW", "HK", "CN"}
	case JapaneseStores:
		stores = []string{"JP", "US", "GB"}
	}
	if len(stores) > 1 {
		for _, store := range stores {
			attempts = append(attempts, LookupAttempt{Store: store, Status: "not attempted"})
		}
	}
	check := func() error { return s.recheckLookup(id, j) }
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	var found []Candidate
	var skipped int
	var err error
	store := q.Store
	for i, country := range stores {
		if err = check(); err != nil {
			return err
		}
		store = country
		found, skipped, err = s.Catalogue.Search(ctx, country, term, q.Fresh)
		if e = ctx.Err(); e != nil {
			return e
		}
		if len(attempts) > 0 {
			switch {
			case err != nil:
				attempts[i].Status = "failed"
			case len(found) > 0:
				attempts[i].Status = "candidates returned"
			default:
				attempts[i].Status = "empty"
			}
		}
		if err != nil || len(found) > 0 {
			break
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	j, e = s.current(id, j)
	if e != nil {
		return e
	}
	if e = s.checkTitleSource(j); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	j.Duration = seconds
	n := 1
	if j.Lookup != nil {
		n = j.Lookup.Number + 1
	}
	how := fmt.Sprintf("Lookup %d in the iTunes %s storefront by title and %s", n, store, q.By)
	if q.Fresh {
		how += ", cache bypassed"
	}
	if e = failed(&j, n, how, err); e != nil {
		return e
	}
	if err == nil {
		var collection *CollectionAttempt
		var collectionIntegrity, selectionIntegrity string
		if j.Lookup != nil {
			collection, collectionIntegrity, selectionIntegrity = j.Lookup.Collection, j.Lookup.CollectionIntegrity, j.Lookup.CollectionSelectionIntegrity
		}
		rank(found, j, q.By, seconds)
		j.Lookup = &Lookup{Number: n, SourceHash: j.SourceHash, Store: store, By: q.By, At: time.Now().UTC(), Fresh: q.Fresh, Candidates: found, Skipped: skipped, Collection: collection, CollectionIntegrity: collectionIntegrity, CollectionSelectionIntegrity: selectionIntegrity}
		j.Message = fmt.Sprintf("%s: %d candidates. Choose the matching release, or enter the fields manually.", how, len(found))
		if len(found) == 0 {
			j.Message = how + ": no songs found. Check the title, try another storefront or search field, or enter the fields manually."
		}
	}
	if j.Lookup != nil {
		j.Lookup.Attempts = attempts
	}
	if e = checkNumericReviewSize(j); e != nil {
		return e
	}
	return s.save(&j)
}

// Select confirms a listed candidate with its release lookup as evidence.
// Imported edition fields and drafted manual corrections stay in place.
func (s *Store) Select(ctx context.Context, id int64, rev int, draft map[string]string, track int64) error {
	var picked Candidate
	j, e := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Lookup == nil || j.Lookup.SourceHash != j.SourceHash {
			return errors.New("find metadata before choosing a candidate")
		}
		if err := j.checkCollectionEvidence(); err != nil {
			return err
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if j.Lookup.Origin == collectionOrigin {
			if err := checkRecordingObservationSize(*j); err != nil {
				return err
			}
		}
		matches := 0
		for _, candidate := range j.Lookup.Candidates {
			if candidate.TrackID == track {
				picked = candidate
				matches++
			}
		}
		if matches != 1 {
			return errors.New("choose one uniquely identified listed candidate; search again if the track is repeated")
		}
		return nil
	})
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, e := s.metadataJob(ctx)
	if e != nil {
		return e
	}
	defer done()
	before := j.CollectionDiscoveryToken()
	collectionRequest := j.Lookup.Origin == collectionOrigin
	// A text list cannot refresh a retained numeric choice from older cache.
	numericTransition := !collectionRequest && j.Selected != nil && j.Selected.Origin == collectionOrigin
	check := func() error {
		if e := s.recheckLookup(id, j); e != nil {
			return e
		}
		if collectionRequest {
			current, err := s.Get(id)
			if err != nil {
				return err
			}
			if current.CollectionDiscoveryToken() != before {
				return errors.New("saved numeric collection evidence changed before candidate revalidation")
			}
		}
		return nil
	}
	if e = check(); e != nil {
		return e
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	if collectionRequest || numericTransition {
		ctx = context.WithValue(ctx, collectionResponseKey{}, picked.CollectionID)
	}
	release, err := s.Catalogue.Album(ctx, picked.Store, picked.CollectionID, numericTransition)
	var chosen Selection
	if err == nil {
		chosen, err = confirm(picked, release)
	}
	var provider *ProviderError
	if errors.As(err, &provider) {
		if e = s.Catalogue.ForgetAlbum(picked.Store, picked.CollectionID); e != nil {
			return e
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	j, e = s.current(id, j)
	if e != nil {
		return e
	}
	if e = s.checkTitleSource(j); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if collectionRequest && j.CollectionDiscoveryToken() != before {
		return errors.New("saved numeric collection evidence changed; candidate result discarded")
	}
	how := fmt.Sprintf("Choosing iTunes track %d in release %d (%s storefront)", picked.TrackID, picked.CollectionID, picked.Store)
	if e = failed(&j, j.Lookup.Number, how, err); e != nil {
		return e
	}
	if err == nil {
		chosen.SourceHash, chosen.At = j.SourceHash, time.Now().UTC()
		if collectionRequest || numericTransition {
			chosen.Origin = collectionOrigin
			chosen.Integrity = selectionIntegrity(chosen)
		}
		j.Selected = &chosen
		j.Lookup.CollectionSelectionIntegrity = ""
		if chosen.Origin == collectionOrigin {
			j.Lookup.CollectionSelectionIntegrity = chosen.Integrity
		}
		// A new selection needs its own exact original-title decision. Keep the
		// old displayed resolution until an explicit resolve, so text stays stable.
		j.DraftITunesTitle, j.DraftITunesArtist = nil, nil
		j.Message = fmt.Sprintf("Candidate chosen from lookup %d: iTunes track %d in release %d (%s storefront). Check imported edition fields and the separate title and artist reviews before approval.",
			j.Lookup.Number, chosen.TrackID, chosen.CollectionID, chosen.Store)
	}
	if collectionRequest || numericTransition {
		if e = checkRecordingObservationSize(j); e != nil {
			return e
		}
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
		return j, errors.New("metadata lookup is available only for tracks waiting for their first approval or a different identity")
	}
	if e = j.setDraft(draft); e != nil {
		return j, e
	}
	if e = check(&j); e != nil {
		return j, e
	}
	if e = checkNumericReviewSize(j); e != nil {
		return j, e
	}
	// Save before returning: the result must carry the saved revision.
	e = s.save(&j)
	return j, e
}

// metadataJob waits, without the store lock, for one of the two slots shared
// by every on-request provider operation. The caller keeps the slot through
// its snapshot, tools, requests and the save or discard of the result, and
// returns it with done. The deadline of ctx includes the wait.
func (s *Store) metadataJob(ctx context.Context) (done func(), e error) {
	select {
	case s.slots <- struct{}{}:
		if ctx.Err() != nil {
			<-s.slots
			return nil, errors.New("the metadata request stopped before work began; nothing was sent")
		}
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, errors.New("the metadata request stopped before work began; nothing was sent")
	}
}

func (s *Store) recheckLookup(id int64, before Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.current(id, before)
	if err != nil {
		return err
	}
	return s.checkTitleSource(j)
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
	if before.hasCollectionEvidence() || j.hasCollectionEvidence() {
		if j.CollectionDiscoveryToken() != before.CollectionDiscoveryToken() {
			return j, errors.New("numeric collection review evidence changed during the lookup; result discarded")
		}
		if e = j.checkCollectionEvidence(); e != nil {
			return j, e
		}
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
	matches := 0
	for _, c := range r.Songs {
		if c.TrackID == picked.TrackID {
			matches++
		}
	}
	if matches != 1 || song.Store != picked.Store || song.CollectionID != picked.CollectionID {
		return Selection{}, &ProviderError{"the release must list the chosen track exactly once in its storefront and collection."}
	}
	if song.Disc < 1 || song.Track < 1 {
		return Selection{}, &ProviderError{"iTunes gives no disc and track position for this track."}
	}
	rawAlbum := song.Album
	song.Album = r.Title
	song.TitleMatch, song.ArtistMatch, song.AlbumMatch = picked.TitleMatch, picked.ArtistMatch, picked.AlbumMatch
	return Selection{Candidate: song, CollectionAlbum: rawAlbum, AlbumArtist: r.Artist, Listed: len(r.Songs), Total: r.Tracks, UniqueTrack: true}, nil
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
		// Discovery keeps its existing hints for unknown lengths. Separate
		// identity gates require positive, known durations before comparison.
		if durationWithin(c.Millis, seconds, 3000) {
			n += 2
		} else if durationWithin(c.Millis, seconds, 10000) {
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
	var info audioInfo
	e := s.snapshot(ctx, j, "lookup-", func(_, p string) (e error) {
		info, e = inspect(ctx, p)
		return e
	})
	return info.Duration, e
}

// snapshot gives use a private directory in staging and a copy of the
// reviewed source version in it, removed afterwards. Media tools never read
// the source itself.
func (s *Store) snapshot(ctx context.Context, j Job, prefix string, use func(dir, snapshot string) error) error {
	dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), prefix)
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "source"+strings.ToLower(filepath.Ext(j.Source)))
	hash, e := copySource(s.input, j.Source, p)
	if e != nil {
		return e
	}
	if hash != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	return use(dir, p)
}
