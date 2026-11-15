package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

const collectionOrigin = "numeric collection"

// CollectionAttempt is observation only. Even an agreeing count proves no completeness.
type CollectionAttempt struct {
	Source, SourceHash string
	Number             int
	Store              string
	ID                 int64
	At                 time.Time
	Fresh              bool
	Status, Failure    string
	Listed, Reported   int
}

// CollectionDiscoveryToken binds the complete saved review, not merely its revision.
// It supplies integrity, never provider trust or identity authority.
func (j Job) CollectionDiscoveryToken() string {
	b, _ := json.Marshal(j)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// ParseCollectionID accepts only positive canonical decimal identifiers.
func ParseCollectionID(raw string) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != raw {
		return 0, errors.New("collection identifier must be a positive canonical decimal number without padding")
	}
	return n, nil
}

func lookupIntegrity(l Lookup) string {
	l.Integrity, l.Collection, l.CollectionIntegrity, l.CollectionSelectionIntegrity = "", nil, "", ""
	// Failed selection/search attempts do not change the retained candidate list.
	l.Number, l.Failure, l.FailedAt, l.Attempts = 0, "", time.Time{}, nil
	b, _ := json.Marshal(l)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func selectionIntegrity(c Selection) string {
	c.Integrity = ""
	b, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (c Selection) checkCollectionIntegrity() error {
	if c.Origin == "" && c.Integrity == "" {
		return nil
	}
	if c.Origin != collectionOrigin || c.Integrity == "" || c.Integrity != selectionIntegrity(c) {
		return errors.New("numeric collection selection evidence changed; stop and review the saved state")
	}
	return nil
}
func (a CollectionAttempt) reference() string {
	b, _ := json.Marshal(a)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (a *CollectionAttempt) check(integrity string) error {
	bad := errors.New("numeric collection attempt evidence changed or lacks integrity; do not reuse or approve it")
	if a == nil {
		if integrity != "" {
			return bad
		}
		return nil
	}
	validStatus := false
	switch a.Status {
	case "incomplete: request started; no result saved", "empty: earlier candidates retained", "candidates observed; completeness not established", "incomplete observed listing; completeness not established", "failed":
		validStatus = true
	}
	if a.Source == "" || a.SourceHash == "" || a.Number < 1 || a.ID < 1 || a.At.IsZero() || a.Listed < 0 || a.Listed > 200 || a.Reported < 0 || !validStatus ||
		!slices.ContainsFunc(Stores, func(s struct{ Code, Name string }) bool { return s.Code == a.Store }) ||
		(a.Status == "failed") != (a.Failure != "") || (a.Failure != "" && !text(a.Failure)) || integrity == "" || integrity != a.reference() {
		return bad
	}
	return nil
}

func (j Job) checkCollectionEvidence() error {
	if l := j.Lookup; l != nil {
		if err := l.Collection.check(l.CollectionIntegrity); err != nil {
			return err
		}
		if l.Origin == collectionOrigin && l.Collection == nil {
			return errors.New("numeric collection candidate evidence lost its required attempt record")
		}
		if l.Collection != nil && (l.Collection.Source != j.Source || l.Collection.SourceHash != j.SourceHash) {
			return errors.New("numeric collection attempt belongs to another source")
		}
	}
	selections := []*Selection{j.Selected, itunesTitleSelection(j.DraftITunesTitle), itunesArtistSelection(j.DraftITunesArtist)}
	for _, r := range []*TitleResolution{j.DraftResolution, j.TitleResolution} {
		if r == nil {
			continue
		}
		if err := r.Collection.check(r.CollectionIntegrity); err != nil {
			return err
		}
		for _, o := range r.Outcomes {
			selections = append(selections, itunesTitleSelection(o.ITunes))
		}
	}
	for _, r := range []*ArtistResolution{j.DraftArtistResolution, j.ArtistResolution} {
		if r == nil {
			continue
		}
		for _, o := range r.Outcomes {
			selections = append(selections, itunesArtistSelection(o.ITunes))
		}
	}
	if l := j.Lookup; l != nil && (l.Origin != "" || l.Integrity != "") {
		if l.Origin != collectionOrigin || l.CollectionID < 1 || l.Integrity == "" || l.Integrity != lookupIntegrity(*l) {
			return errors.New("numeric collection candidate evidence changed; do not approve or reuse it")
		}
	}
	for _, c := range selections {
		if c != nil {
			if err := c.checkCollectionIntegrity(); err != nil {
				return err
			}
		}
	}
	if j.CanLookup() {
		seal := ""
		if j.Selected != nil && j.Selected.Origin == collectionOrigin {
			seal = j.Selected.Integrity
			if j.Selected.SourceHash != j.SourceHash || j.Lookup == nil || j.Lookup.Collection == nil {
				return errors.New("numeric collection selection lost its current source or attempt evidence")
			}
		}
		if (j.Lookup == nil && seal != "") || (j.Lookup != nil && j.Lookup.CollectionSelectionIntegrity != seal) {
			return errors.New("numeric collection selection record or its retained integrity changed; stop and review the saved state")
		}
		for _, c := range []*Selection{itunesTitleSelection(j.DraftITunesTitle), itunesArtistSelection(j.DraftITunesArtist)} {
			if c != nil && c.Origin == collectionOrigin && (seal == "" || c.Integrity != seal) {
				return errors.New("numeric collection field decision lost its exact selected evidence")
			}
		}
	}
	return nil
}

// itunesAttempt reports the latest request, not the age or eligibility of
// retained candidates. The complete numeric attempt is retained separately.
func (j Job) itunesAttempt() (status, failure string) {
	status = "unqueried"
	if j.Selection() != nil {
		status = "succeeded"
	}
	if l := j.Lookup; l != nil {
		if !l.At.IsZero() {
			status = "succeeded"
		}
		if l.Failure != "" {
			status, failure = "failed", l.Failure
		}
		if a := l.Collection; a != nil && (l.Origin == collectionOrigin || !l.At.After(a.At)) && !l.FailedAt.After(a.At) {
			failure = a.Failure
			switch a.Status {
			case "failed":
				status = "failed"
			case "empty: earlier candidates retained":
				status = "empty"
			case "incomplete: request started; no result saved", "incomplete observed listing; completeness not established":
				status = "incomplete"
			case "candidates observed; completeness not established":
				status = "succeeded"
			}
		}
	}
	return status, failure
}

// CandidateChosen compares song evidence when either origin is numeric.
// Only numeric lists supply wrapper evidence. Ordinary-to-ordinary rows keep
// their existing identifier-only behavior.
func (j Job) CandidateChosen(c Candidate) bool {
	s := j.Selection()
	if s == nil || !s.Is(c) {
		return false
	}
	l := j.Lookup
	numericList := l != nil && l.Origin == collectionOrigin
	if !numericList && s.Origin != collectionOrigin {
		return true
	}
	if s.CollectionAlbum == "" || j.checkCollectionEvidence() != nil {
		return false
	}
	if numericList && (s.Album != l.CollectionTitle || s.AlbumArtist != l.CollectionArtist || s.Total != l.CollectionTracks || s.Listed != len(l.Candidates)) {
		return false
	}
	observed := s.Candidate
	observed.Album = s.CollectionAlbum
	// Search-match hints are not provider evidence.
	observed.TitleMatch, observed.ArtistMatch, observed.AlbumMatch = false, false, false
	c.TitleMatch, c.ArtistMatch, c.AlbumMatch = false, false, false
	return observed == c
}

// hasCollectionEvidence includes retained numeric provenance after a text search.
func (j Job) hasCollectionEvidence() bool {
	numeric := (j.Lookup != nil && (j.Lookup.Origin != "" || j.Lookup.Integrity != "" || j.Lookup.Collection != nil || j.Lookup.CollectionIntegrity != "" || j.Lookup.CollectionSelectionIntegrity != "")) ||
		(j.TitleResolution != nil && (j.TitleResolution.Collection != nil || j.TitleResolution.CollectionIntegrity != ""))
	for _, c := range []*Selection{j.Selected, itunesTitleSelection(j.DraftITunesTitle), itunesArtistSelection(j.DraftITunesArtist)} {
		numeric = numeric || (c != nil && c.Origin == collectionOrigin)
	}
	if r := j.DraftResolution; r != nil {
		for _, o := range r.Outcomes {
			numeric = numeric || (o.ITunes != nil && o.ITunes.Selection.Origin == collectionOrigin)
		}
	}
	return numeric
}

// checkNumericReviewSize leaves legacy nonnumeric reviews unchanged. A numeric
// observation or retained choice must fit after decision and provenance copies.
func checkNumericReviewSize(j Job) error {
	if !j.hasCollectionEvidence() {
		return nil
	}
	if err := j.checkCollectionEvidence(); err != nil {
		return err
	}
	return checkRecordingObservationSize(j)
}

func itunesTitleSelection(c *ITunesTitleChoice) *Selection {
	if c == nil {
		return nil
	}
	return &c.Selection
}
func itunesArtistSelection(c *ITunesArtistChoice) *Selection {
	if c == nil {
		return nil
	}
	return &c.Selection
}

// DiscoverCollection observes a collection through the existing native Album lookup.
// It saves no submitted core fields, selects nothing, and grants no field authority.
func (s *Store) DiscoverCollection(ctx context.Context, id int64, rev int, binding, store, rawID string, fresh bool) error {
	collection, err := ParseCollectionID(rawID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == store }) {
		return errors.New("choose one listed explicit iTunes storefront")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && (j.Revision != rev || !j.CanLookup() || binding == "" || binding != j.CollectionDiscoveryToken()) {
		err = errors.New("collection review changed; reload before requesting")
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		err = j.checkCollectionEvidence()
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if j.Lookup == nil {
		j.Lookup = &Lookup{SourceHash: j.SourceHash}
	}
	number := 1
	if j.Lookup.Collection != nil {
		number = j.Lookup.Collection.Number + 1
	}
	j.Lookup.Collection = &CollectionAttempt{Source: j.Source, SourceHash: j.SourceHash, Number: number, Store: store, ID: collection, At: time.Now().UTC(), Fresh: fresh, Status: "incomplete: request started; no result saved"}
	j.Lookup.CollectionIntegrity = j.Lookup.Collection.reference()
	j.Message = "Numeric iTunes collection discovery started. No candidate was selected; earlier evidence and decisions stay unchanged."
	j.decision = "Numeric iTunes collection discovery started; no authority granted."
	err = checkRecordingObservationSize(j)
	if err == nil {
		err = s.save(&j)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	before := j.CollectionDiscoveryToken()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, e := s.current(id, j)
		if e != nil {
			return e
		}
		if current.CollectionDiscoveryToken() != before {
			return errors.New("saved collection review evidence changed during the request")
		}
		return s.checkTitleSource(current)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var release Release
	done, requestErr := s.metadataJob(ctx)
	if requestErr == nil {
		defer done()
		requestErr = check()
		if requestErr == nil {
			requestCtx := context.WithValue(ctx, providerRequestCheckKey{}, check)
			requestCtx = context.WithValue(requestCtx, collectionResponseKey{}, collection)
			release, requestErr = s.Catalogue.Album(requestCtx, store, collection, fresh)
			var provider *ProviderError
			if errors.As(requestErr, &provider) {
				if e := s.Catalogue.ForgetAlbum(store, collection); e != nil {
					requestErr = e
				}
			}
		}
	}
	// Do not let a late response or audit overwrite another saved review.
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.current(id, j)
	if err != nil {
		return err
	}
	if current.CollectionDiscoveryToken() != before {
		return errors.New("saved collection review evidence changed; result discarded")
	}
	if err = s.checkTitleSource(current); err != nil {
		return err
	}
	if requestErr == nil {
		requestErr = ctx.Err()
	}
	previous := *current.Lookup
	attempt := *current.Lookup.Collection
	attempt.Listed, attempt.Reported = len(release.Songs), release.Tracks
	switch {
	case requestErr != nil:
		attempt.Status = "failed"
		var provider *ProviderError
		if errors.As(requestErr, &provider) {
			attempt.Failure = provider.Message
		} else {
			attempt.Failure = "Request stopped or local validation failed; no result accepted."
		}
	case len(release.Songs) == 0:
		attempt.Status = "empty: earlier candidates retained"
	default:
		attempt.Status = "candidates observed; completeness not established"
		if len(release.Songs) != release.Tracks {
			attempt.Status = "incomplete observed listing; completeness not established"
		}
		current.Lookup = &Lookup{Number: current.Lookup.Number + 1, SourceHash: current.SourceHash, Store: store, Origin: collectionOrigin, CollectionID: collection, CollectionTitle: release.Title, CollectionArtist: release.Artist, CollectionTracks: release.Tracks, At: time.Now().UTC(), Fresh: fresh, Candidates: release.Songs, CollectionSelectionIntegrity: previous.CollectionSelectionIntegrity}
		current.Lookup.Integrity = lookupIntegrity(*current.Lookup)
	}
	current.Lookup.CollectionIntegrity = attempt.reference()
	current.Lookup.Collection = &attempt
	current.Message = "Numeric iTunes collection discovery finished. Check the latest attempt and retained candidate origin. This request selected no candidate and granted no authority. Earlier selections and separate decisions stay unchanged."
	current.decision = "Numeric iTunes collection discovery attempt recorded; no authority granted."
	if err = checkRecordingObservationSize(current); err != nil {
		attempt.Status, attempt.Failure = "failed", "Collection evidence exceeded the existing saved-job limit; earlier candidates retained."
		current.Lookup = &previous
		current.Lookup.CollectionIntegrity = attempt.reference()
		current.Lookup.Collection = &attempt
		requestErr = err
	}
	if err = checkRecordingObservationSize(current); err != nil {
		return err
	}
	if err = s.save(&current); err != nil {
		return err
	}
	return requestErr
}

// collectionResponseKey opts the existing Album transport into stricter discovery
// decoding. Its separate cache namespace never promotes older permissive data.
type collectionResponseKey struct{}

// Earlier cached typed results cannot prove whether a number was null.
const numericCollectionCachePrefix = "numeric-collection-v2:"

func collectionResponse(body []byte, id int64) ([]itunesResult, error) {
	bad := func() ([]itunesResult, error) {
		return nil, &ProviderError{"iTunes returned ambiguous, noncanonical or unsupported collection data."}
	}
	if !validJSONUnicode(body) || rejectRepeatedLayoutFields(body, "results", "resultCount") != nil {
		return bad()
	}
	var raw struct {
		Results, ResultCount json.RawMessage
	}
	if json.Unmarshal(body, &raw) != nil {
		return bad()
	}
	var resultCount *int
	if len(raw.ResultCount) != 0 {
		var count int
		if bytes.Equal(bytes.TrimSpace(raw.ResultCount), []byte("null")) || json.Unmarshal(raw.ResultCount, &count) != nil {
			return bad()
		}
		resultCount = &count
	}
	var results []itunesResult
	_, err := layoutArray(raw.Results, 201, "iTunes collection results", func(entry json.RawMessage) error {
		if err := rejectRepeatedLayoutFields(entry, "wrapperType", "kind", "trackId", "collectionId", "trackName", "artistName", "collectionName", "discNumber", "discCount", "trackNumber", "trackCount", "trackTimeMillis", "trackViewUrl", "collectionViewUrl", "releaseDate"); err != nil {
			return err
		}
		// Check presence before typed integers erase null into zero. Omission
		// and zero keep their existing meaning for each wrapper/song field.
		var numbers struct {
			TrackID, CollectionID, DiscNumber, DiscCount, TrackNumber, TrackCount, TrackTimeMillis json.RawMessage
		}
		if err := json.Unmarshal(entry, &numbers); err != nil {
			return err
		}
		for _, number := range []json.RawMessage{numbers.TrackID, numbers.CollectionID, numbers.DiscNumber, numbers.DiscCount, numbers.TrackNumber, numbers.TrackCount, numbers.TrackTimeMillis} {
			if bytes.Equal(bytes.TrimSpace(number), []byte("null")) {
				return errors.New("iTunes collection numeric fields must not be null")
			}
		}
		var r itunesResult
		if err := json.Unmarshal(entry, &r); err != nil {
			return err
		}
		results = append(results, r)
		return nil
	})
	if err != nil || (resultCount != nil && *resultCount != len(results)) {
		return bad()
	}
	if err = validateCollectionResults(results, id); err != nil {
		return nil, err
	}
	return results, nil
}
func validateCollectionResults(results []itunesResult, id int64) error {
	bad := func() error {
		return &ProviderError{"iTunes returned ambiguous, noncanonical or unsupported collection data."}
	}
	if len(results) > 201 {
		return bad()
	}
	collections, songs := 0, 0
	seen := map[int64]bool{}
	for _, r := range results {
		if r.CollectionID != id || r.DiscNumber < 0 || r.DiscCount < 0 || r.TrackNumber < 0 || r.TrackCount < 0 || r.TrackTimeMillis < 0 {
			return bad()
		}
		switch {
		case r.WrapperType == "collection" && r.TrackID == 0:
			collections++
			if !text(r.CollectionName) || !text(r.ArtistName) {
				return bad()
			}
		case r.WrapperType == "track" && r.Kind == "song" && r.TrackID > 0:
			songs++
			if seen[r.TrackID] {
				return bad()
			}
			seen[r.TrackID] = true
			if !text(r.ArtistName) || !text(r.CollectionName) {
				return bad()
			}
		default:
			return bad()
		}
	}
	if collections > 1 || songs > 200 || (songs > 0 && collections != 1) {
		return bad()
	}
	return nil
}
