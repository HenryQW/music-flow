package flow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// LookupDisplayMessage removes an ordinal that historical lookup records did
// not bind to their candidate evidence. Stored messages stay unchanged.
func LookupDisplayMessage(message string) string {
	if !strings.HasPrefix(message, "Lookup ") {
		return message
	}
	number, rest, ok := strings.Cut(strings.TrimPrefix(message, "Lookup "), " in the iTunes ")
	if !ok {
		return message
	}
	digits := strings.TrimPrefix(number, "-")
	if digits == "" {
		return message
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return message
		}
	}
	return "Lookup in the iTunes " + rest
}

// Query is one user-requested lookup: the storefront, whether the title is
// paired with the artist or the album, and whether to bypass cached results.
type Query struct {
	Store, By string
	Fresh     bool `json:"-"`
}

// searchTerm preserves the draft fallback when a classic form omits an input.
func searchTerm(terms map[string]string, key, fallback string) string {
	if value, ok := terms[key]; ok {
		return value
	}
	return fallback
}

// These explicit, bounded search hints do not classify the language of
// imported or returned text, and never change the search text.
const (
	SimplifiedChineseStores  = "simplified-chinese"
	TraditionalChineseStores = "traditional-chinese"
	JapaneseStores           = "japanese"
	EnglishStores            = "english"
)

func lookupField(store, by string) (string, error) {
	if store != SimplifiedChineseStores && store != TraditionalChineseStores && store != JapaneseStores && store != EnglishStores && !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == store }) {
		return "", errors.New("choose a listed iTunes storefront")
	}
	other := map[string]string{"artist": "ARTIST", "album": "ALBUM"}[by]
	if other == "" {
		return "", errors.New("search by title and artist, or by title and album")
	}
	return other, nil
}

// Lookup searches iTunes for an unapproved review. The submitted draft is
// saved first, the request runs without the store lock, and the result is
// saved only if the review and source version are unchanged. A provider
// failure is saved beside earlier results and returns no error.
func (s *Store) Lookup(ctx context.Context, id int64, rev int, draft map[string]string, q Query, terms ...map[string]string) error {
	return s.lookup(ctx, id, rev, draft, q, false, false, terms...)
}

// LookupSearchVariant consumes the current matching preview after explicit confirmation.
func (s *Store) LookupSearchVariant(ctx context.Context, id int64, rev int, draft map[string]string, q Query, confirmed bool) error {
	return s.lookup(ctx, id, rev, draft, q, true, confirmed)
}

func (s *Store) lookup(ctx context.Context, id int64, rev int, draft map[string]string, q Query, variant, confirmed bool, terms ...map[string]string) error {
	other, e := lookupField(q.Store, q.By)
	if e != nil {
		return e
	}
	if variant && !confirmed {
		return errors.New("confirm the displayed search variant")
	}
	var used *SearchVariantPreview
	var term, searchTitle, searchOther string
	var tracked bool
	stores := []string{q.Store}
	switch q.Store {
	case SimplifiedChineseStores:
		stores = []string{"CN", "HK", "TW"}
	case TraditionalChineseStores:
		stores = []string{"TW", "HK", "CN"}
	case JapaneseStores:
		stores = []string{"JP", "US", "GB"}
	case EnglishStores:
		stores = []string{"US", "GB"}
	}
	var attempts []LookupAttempt
	if len(stores) > 1 {
		for _, store := range stores {
			attempts = append(attempts, LookupAttempt{Store: store, Status: "not attempted"})
		}
	}
	const capacityFailure = "Search result exceeded the saved-job limit; no result accepted."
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
		title, with := j.Shown("TITLE"), j.Shown(other)
		if !variant && len(terms) > 0 {
			title, with = searchTerm(terms[0], "TITLE", title), searchTerm(terms[0], other, with)
		}
		if variant {
			p := j.SearchVariantPreview
			if p == nil || p.Revision != rev || p.Source != j.Source || p.SourceHash != j.SourceHash || p.Store != q.Store || p.By != q.By || !reflect.DeepEqual(p.Draft, draft) || len(p.Fields) == 0 || len(p.Fields) > 2 {
				return errors.New("search preview does not match this review and submitted draft; preview again")
			}
			config, ok := searchConversion(p.Direction)
			if !ok {
				return errors.New("search preview direction is invalid; preview again")
			}
			if p.Title.Original != title || p.Other.Original != with {
				return errors.New("search preview terms changed; preview again")
			}
			for field, v := range p.Fields {
				if (field != "TITLE" && field != other) || v.Original != j.Shown(field) || v.Source != j.Source || v.SourceHash != j.SourceHash || v.Converted == "" || v.ConfigSHA256 != config.configHash || v.PhraseSHA256 != config.phraseHash || v.CharacterSHA256 != config.characterHash {
					return errors.New("search preview fields or converter identity changed; preview again")
				}
				if field == "TITLE" {
					title = v.Converted
				} else {
					with = v.Converted
				}
			}
			if title != p.Title.Search || with != p.Other.Search {
				return errors.New("search preview conversion changed; preview again")
			}
			used = p
		}
		if j.MatchExcluded("TITLE") {
			title = ""
		}
		if j.MatchExcluded(other) {
			with = ""
		}
		title, with = words(title), words(with)
		if title == "" && with == "" || !j.MatchExcluded("TITLE") && title == "" || !j.MatchExcluded(other) && with == "" {
			return fmt.Errorf("enter the non-excluded title and %s search fields", strings.ToLower(fieldName[other]))
		}
		searchTitle, searchOther = title, with
		term = words(title + " " + with)
		if len(term) > 300 {
			return errors.New("the title and search field are too long to search")
		}
		tracked = variant || (j.SearchAttempt != nil && (j.SearchAttempt.Variant != nil || j.SearchAttempt.VariantRelated)) || (j.Lookup != nil && j.Lookup.Variant != nil)
		if tracked {
			n := 1
			if j.Lookup != nil {
				n = j.Lookup.Number + 1
			}
			if j.SearchAttempt != nil && j.SearchAttempt.Number >= n {
				n = j.SearchAttempt.Number + 1
			}
			j.SearchAttempt = &TextSearchAttempt{Number: n, Store: q.Store, By: q.By, Title: title, Other: with, Status: "incomplete", Fresh: q.Fresh, VariantRelated: true, Variant: used, At: time.Now().UTC()}
			// Reserve room for a bounded refusal or interrupted guided search.
			reserved := *j
			attempt := *j.SearchAttempt
			attempt.Status, attempt.Failure = "failed", capacityFailure
			attempt.Attempts = append([]LookupAttempt(nil), attempts...)
			for i := range attempt.Attempts {
				attempt.Attempts[i].Status = "candidates returned"
			}
			reserved.SearchAttempt = &attempt
			return checkRecordingObservationSize(reserved)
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
	if e = s.recheckLookup(id, j); e != nil {
		return e
	}
	seconds, e := s.duration(ctx, j)
	if e != nil {
		return e
	}
	check := func() error { return s.recheckLookup(id, j) }
	recordInterrupted := func(current *Job) error {
		current.SearchAttempt.Attempts = attempts
		if err := checkRecordingObservationSize(*current); err != nil {
			return err
		}
		return s.save(current)
	}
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
			if tracked && i > 0 {
				s.mu.Lock()
				current, saveErr := s.current(id, j)
				if saveErr == nil {
					saveErr = s.checkTitleSource(current)
				}
				if saveErr == nil {
					saveErr = recordInterrupted(&current)
				}
				s.mu.Unlock()
				if saveErr != nil {
					return errors.Join(e, saveErr)
				}
			}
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

	jBeforeCompletion := j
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
		if tracked && len(attempts) > 0 {
			if saveErr := recordInterrupted(&j); saveErr != nil {
				return errors.Join(e, saveErr)
			}
		}
		return e
	}
	j.Duration = seconds
	n := 1
	if j.Lookup != nil {
		n = j.Lookup.Number + 1
	}
	if tracked {
		n = j.SearchAttempt.Number
	} else if j.SearchAttempt != nil && j.SearchAttempt.Separate && j.SearchAttempt.Number >= n {
		n = j.SearchAttempt.Number + 1
	}
	// The result save advances the review revision once. Use that saved
	// revision rather than the unsealed lookup number to distinguish events.
	how := fmt.Sprintf("Lookup in the iTunes %s storefront by title and %s (review revision %d)", store, q.By, j.Revision+1)
	if q.Fresh {
		how += ", cache bypassed"
	}
	if tracked {
		j.SearchAttempt.Attempts = attempts
		switch {
		case err != nil:
			j.SearchAttempt.Status = "failed"
		case len(found) == 0:
			j.SearchAttempt.Status = "empty"
		default:
			j.SearchAttempt.Status = "candidates returned"
		}
	}
	retainedNumeric := j.Lookup != nil && j.Lookup.Origin == collectionOrigin
	previousAttempt := j.SearchAttempt
	listNumber := 0
	if j.Lookup != nil {
		listNumber = j.Lookup.Number
	}
	if e = failed(&j, n, how, err); e != nil {
		return e
	}
	if err != nil && (tracked || retainedNumeric) {
		if tracked {
			j.SearchAttempt.Failure = j.Lookup.Failure
		} else {
			j.SearchAttempt = &TextSearchAttempt{Number: n, Store: q.Store, By: q.By, Title: searchTitle, Other: searchOther, Status: "failed", Failure: j.Lookup.Failure, Fresh: q.Fresh, Separate: true, At: time.Now().UTC(), Attempts: attempts}
		}
		if len(j.Lookup.Candidates) > 0 {
			j.Lookup.Number = listNumber
		}
	}
	retainedEmpty := err == nil && len(found) == 0 && j.Lookup != nil && tracked
	if err == nil && !retainedEmpty {
		var collection *CollectionAttempt
		var collectionIntegrity, selectionIntegrity string
		if j.Lookup != nil {
			collection, collectionIntegrity, selectionIntegrity = j.Lookup.Collection, j.Lookup.CollectionIntegrity, j.Lookup.CollectionSelectionIntegrity
		}
		rank(found, j, q.By, seconds)
		j.Lookup = &Lookup{Number: n, SourceHash: j.SourceHash, Store: store, By: q.By, At: time.Now().UTC(), Fresh: q.Fresh, Candidates: found, Skipped: skipped, Variant: used, Collection: collection, CollectionIntegrity: collectionIntegrity, CollectionSelectionIntegrity: selectionIntegrity}
		j.Message = fmt.Sprintf("%s: %d candidates. Choose the matching release, or enter the fields manually.", how, len(found))
		if len(found) == 0 {
			j.Message = how + ": no songs found. Check the title, try another storefront or search field, or enter the fields manually."
		}
	}
	if retainedEmpty {
		j.Lookup.Failure = ""
		j.Lookup.FailedAt = time.Time{}
		j.Message = how + ": no songs found. Earlier candidates and your edits are kept."
	}
	if j.Lookup != nil && !(err != nil && retainedNumeric) && (!tracked || (err == nil && !retainedEmpty)) {
		j.Lookup.Attempts = attempts
	}
	if err != nil && retainedNumeric && !tracked && checkNumericReviewSize(j) != nil {
		// Keep the ordinary numeric-backed capacity boundary if the optional
		// separate failure observation cannot fit.
		j.SearchAttempt = previousAttempt
	}
	if tracked {
		if e = checkRecordingObservationSize(j); e != nil {
			// Reload the reserved state so no unaccepted provider data is saved.
			current, reloadErr := s.current(id, jBeforeCompletion)
			if reloadErr != nil {
				return errors.Join(e, reloadErr)
			}
			current.SearchAttempt.Status = "failed"
			current.SearchAttempt.Failure = capacityFailure
			current.SearchAttempt.Attempts = attempts
			if saveErr := checkRecordingObservationSize(current); saveErr != nil {
				return errors.Join(e, saveErr)
			}
			if saveErr := s.save(&current); saveErr != nil {
				return errors.Join(e, saveErr)
			}
			return e
		}
	}
	if e = checkNumericReviewSize(j); e != nil {
		return e
	}
	return s.save(&j)
}

// Select confirms a listed candidate with its release lookup as evidence.
// Imported edition fields and drafted manual corrections stay in place.
func (s *Store) Select(ctx context.Context, id int64, rev int, draft map[string]string, track int64) error {
	return s.selectCandidate(ctx, id, rev, draft, track, false)
}

func selectionAction(c Candidate) string {
	return fmt.Sprintf("Choosing iTunes track %d in release %d (%s storefront)", c.TrackID, c.CollectionID, c.Store)
}

// FailedITunesChoice locates a saved failure only in the current list. An
// older failure stays in the lookup record after another action succeeds.
func (j Job) FailedITunesChoice() string {
	l := j.Lookup
	if !j.CanLookup() || l == nil || l.SourceHash != j.SourceHash || l.At.IsZero() || l.Failure == "" || !strings.HasPrefix(j.ReviewMessage(false), l.Failure) {
		return ""
	}
	for _, c := range l.Candidates {
		if strings.HasPrefix(l.Failure, selectionAction(c)+" failed: ") {
			return fmt.Sprint(c.TrackID)
		}
	}
	return ""
}

func (s *Store) selectCandidate(ctx context.Context, id int64, rev int, draft map[string]string, track int64, reportFailure bool) error {
	var picked Candidate
	j, e := s.beginSelectionReview(id, rev, draft, func(j *Job) error {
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
	numericTransition := !collectionRequest && j.Selected != nil && j.Selected.Origin == collectionOrigin
	selected := j.Selection()
	// A replacement or incomplete earlier selection needs a fresh release check.
	rechecking := selected != nil && (!selected.Is(picked) || !j.CandidateChosen(picked) || !selected.UniqueTrack)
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
	// Every selected release must have one unambiguous collection wrapper.
	ctx = context.WithValue(ctx, collectionResponseKey{}, picked.CollectionID)
	release, err := s.Catalogue.Album(ctx, picked.Store, picked.CollectionID, numericTransition || rechecking)
	var chosen Selection
	if err == nil {
		chosen, err = confirm(picked, release)
		mismatch := err == nil && !chosen.matchesCandidate(picked, !collectionRequest)
		if err == nil && collectionRequest {
			mismatch = mismatch || chosen.Album != j.Lookup.CollectionTitle || chosen.AlbumArtist != j.Lookup.CollectionArtist || chosen.Total != j.Lookup.CollectionTracks || chosen.Listed != len(j.Lookup.Candidates)
		}
		if mismatch {
			err = &ProviderError{"The release details differ from the displayed result. Search again before choosing it."}
		}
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
	how := selectionAction(picked)
	if e = failed(&j, j.Lookup.Number, how, err); e != nil {
		return e
	}
	if err == nil {
		chosen.SourceHash, chosen.At = j.SourceHash, time.Now().UTC()
		chosen.SearchVariant = j.Lookup.Variant
		if chosen.SearchVariant != nil {
			searchResult := picked
			chosen.SearchResult = &searchResult
		}
		if collectionRequest {
			chosen.Origin = collectionOrigin
			chosen.Integrity = selectionIntegrity(chosen)
		}
		j.Selected = &chosen
		j.ReviewSteps.ChooseITunes = false
		j.Lookup.CollectionSelectionIntegrity = ""
		if chosen.Origin == collectionOrigin {
			j.Lookup.CollectionSelectionIntegrity = chosen.Integrity
		}
		// A new selection needs its own exact original-title decision. Keep the
		// old displayed resolution until an explicit resolve, so text stays stable.
		j.DraftITunesTitle, j.DraftITunesArtist = nil, nil
		origin := "the saved search"
		if collectionRequest {
			origin = "the saved numeric collection"
		}
		j.Message = fmt.Sprintf("Candidate chosen from %s: iTunes track %d in release %d (%s storefront). Check imported edition fields and the separate title and artist reviews before approval.",
			origin, chosen.TrackID, chosen.CollectionID, chosen.Store)
	}
	if e = checkNumericReviewSize(j); e != nil {
		return e
	}
	if j.Lookup.Variant != nil || (j.Selected != nil && j.Selected.SearchVariant != nil) {
		if e = checkRecordingObservationSize(j); e != nil {
			return e
		}
	}
	if e = s.save(&j); e != nil {
		return e
	}
	// The automatic list needs the failure at the button. The lookup
	// page already reports it from the saved record.
	if reportFailure && err != nil {
		return errors.New(j.Lookup.Failure)
	}
	return nil
}

var fieldName = map[string]string{"ARTIST": "Artist", "ALBUM": "Album"}

// beginReview saves the submitted manual corrections, note and search
// controls before any network request, so they survive a failed or slow
// lookup. A rejected check saves nothing.
func (s *Store) beginReview(id int64, rev int, draft map[string]string, check func(*Job) error) (Job, error) {
	return s.beginReviewMode(id, rev, draft, check, false, false)
}

// beginReviewExact rejects an intervening write to the saved job, even when
// another writer leaves its revision unchanged.
func (s *Store) beginReviewExact(id int64, rev int, draft map[string]string, check func(*Job) error) (Job, error) {
	return s.beginReviewMode(id, rev, draft, check, false, true)
}

// A guided selection saves its draft before a provider request, under the
// same bounded-record check used for its later selection evidence.
func (s *Store) beginSelectionReview(id int64, rev int, draft map[string]string, check func(*Job) error) (Job, error) {
	return s.beginReviewMode(id, rev, draft, check, true, false)
}

func (s *Store) beginReviewMode(id int64, rev int, draft map[string]string, check func(*Job) error, deferGuidedSelection, exactBody bool) (Job, error) {
	return s.beginReviewModeWithReader(id, rev, draft, check, deferGuidedSelection, exactBody, nil)
}

func (s *Store) beginReviewModeWithReader(id int64, rev int, draft map[string]string, check func(*Job) error, deferGuidedSelection, exactBody bool, read func(int64) (Job, string, error)) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var j Job
	var body string
	var e error
	if exactBody {
		if read != nil {
			j, body, e = read(id)
		} else {
			j, body, e = s.getWithBody(id)
		}
	} else {
		j, e = s.get(id)
	}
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
	if deferGuidedSelection && ((j.Lookup != nil && j.Lookup.Variant != nil) || (j.Selected != nil && j.Selected.SearchVariant != nil)) {
		if e = checkRecordingObservationSize(j); e != nil {
			return j, e
		}
	}
	// Save before returning: the result must carry the saved revision.
	if exactBody {
		e = s.saveIfBody(&j, body)
	} else {
		e = s.save(&j)
	}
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
		if j.MatchExcluded("DURATION") {
			return n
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
		c.TitleMatch = !j.MatchExcluded("TITLE") && same(c.Title, j.Shown("TITLE"))
		c.ArtistMatch = !j.MatchExcluded("ARTIST") && (same(c.Artist, strings.Join(artists, ", ")) || slices.IndexFunc(artists, func(a string) bool {
			return words(a) == "" || !strings.Contains(strings.ToLower(c.Artist), strings.ToLower(words(a)))
		}) < 0)
		c.AlbumMatch = !j.MatchExcluded("ALBUM") && by == "album" && same(c.Album, j.Shown("ALBUM"))
	}
	slices.SortStableFunc(found, func(a, b Candidate) int { return cmp.Compare(score(b), score(a)) })
}

// NormalizedSearchTerm returns the exact text used for one iTunes search field.
func NormalizedSearchTerm(s string) string { return words(s) }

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
	return s.snapshotIn(ctx, j, "", prefix, use)
}

// snapshotIn uses staging when parent is empty.
func (s *Store) snapshotIn(ctx context.Context, j Job, parent, prefix string, use func(dir, snapshot string) error) error {
	name := "source" + strings.ToLower(filepath.Ext(j.Source))
	var dir string
	var remove func()
	var e error
	if parent == "" {
		dir, remove, e = s.createPrivateCopy(prefix, "input", j.Source, name)
	} else if dir, e = os.MkdirTemp(parent, prefix); e == nil {
		remove = func() {
			if err := os.Remove(dir); err != nil {
				logPrivateStagingRemoval("metadata", dir, err)
			}
		}
	}
	if e != nil {
		return e
	}
	p := filepath.Join(dir, name)
	var created *os.File
	defer func() {
		if created != nil {
			if err := removeCreated(p, created); err != nil {
				logPrivateStagingRemoval("metadata", dir, err)
			}
		}
		remove()
	}()
	hash, created, e := copySourceTracked(ctx, s.input, j.Source, p)
	if e != nil {
		return e
	}
	if hash != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	return use(dir, p)
}
