package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// classifyRelease uses only retained, exact-edition provider responses. A
// missing field or a conflicting genre leaves the release for human review.
func classifyRelease(e *ITunesEditionEligibility, release []byte) (string, error) {
	uncertain := errors.New("release classification is uncertain; review the evidence manually")
	if e == nil || e.Collection.Retained == nil || len(release) == 0 || len(release) > 64<<10 || !validJSONUnicode(release) || rejectWireDuplicates(release, 0) != nil {
		return "", uncertain
	}
	var mb struct {
		ID             string `json:"id"`
		Title          string `json:"title"`
		Disambiguation string `json:"disambiguation"`
		Genres         []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"genres"`
		Group struct {
			ID             string   `json:"id"`
			Title          string   `json:"title"`
			Disambiguation string   `json:"disambiguation"`
			Types          []string `json:"secondary-types"`
			Genres         []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"genres"`
		} `json:"release-group"`
	}
	if json.Unmarshal(release, &mb) != nil || mb.ID != e.Identity.Binding.Release || !mbid.MatchString(mb.Group.ID) || mb.Group.Types == nil || len(mb.Group.Types) != 0 || mb.Genres == nil || mb.Group.Genres == nil {
		return "", uncertain
	}
	classical := false
	for _, g := range append(mb.Genres, mb.Group.Genres...) {
		if g.Count <= 0 {
			return "", uncertain
		}
		switch strings.ToLower(strings.TrimSpace(g.Name)) {
		case "classical":
			classical = true
		case "baroque", "romantic", "renaissance", "medieval", "classical period":
		default:
			return "", uncertain
		}
	}
	if !classical || classificationExcluded(mb.Title, mb.Disambiguation, mb.Group.Title, mb.Group.Disambiguation) {
		return "", uncertain
	}
	snap := e.Collection.Retained
	wire := collectionWire{selected: snap.Selection}
	if wire.parse(snap.Wire) != nil {
		return "", uncertain
	}
	var collection struct {
		Results []json.RawMessage `json:"results"`
	}
	if json.Unmarshal(snap.Wire, &collection) != nil {
		return "", uncertain
	}
	songs, wrappers := 0, 0
	for _, raw := range collection.Results {
		var fields map[string]json.RawMessage
		var row itunesResult
		if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &row) != nil {
			return "", uncertain
		}
		var genre string
		if json.Unmarshal(fields["primaryGenreName"], &genre) != nil || genre != "Classical" {
			return "", uncertain
		}
		switch row.WrapperType {
		case "collection":
			wrappers++
		case "track":
			songs++
		default:
			return "", uncertain
		}
		if classificationExcluded(row.CollectionName, row.TrackName) {
			return "", uncertain
		}
	}
	if wrappers != 1 || songs != snap.Selection.Total {
		return "", uncertain
	}
	return fmt.Sprintf("MusicBrainz release %s, release group %s; iTunes collection %d (%s); release or release-group genre Classical and all %d exact-edition tracks Classical. Response hashes: MusicBrainz %s, iTunes %s.", mb.ID, mb.Group.ID, snap.Selection.CollectionID, snap.Selection.Store, songs, recordingRelationshipHash(release), recordingRelationshipHash(snap.Wire)), nil
}

func classificationExcluded(values ...string) bool {
	for _, value := range values {
		lower := strings.ToLower(value)
		for _, marker := range []string{"soundtrack", "film score", "motion picture", "crossover", "video game", "original score", "film music", "movie music"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}

// ClassificationObservation retains the exact inputs for the automatic draft.
type ClassificationObservation struct {
	Source, SourceHash, Edition, Result, Reason string
	Release, Collection                         []byte
	At                                          time.Time
}

// automaticEdition checks every independent identity gate before and after the lookup.
// The caller holds the store lock.
func (s *Store) automaticEdition(j Job) (*ITunesEditionEligibility, *TitleChoice, error) {
	if j.Approved != nil || j.InitialReview != nil || j.DraftClassification != nil {
		return nil, nil, errors.New("automatic classification needs first Review without a saved classification or initial review")
	}
	identity, err := j.relationshipDraftIdentity(j.Shown)
	if err != nil {
		return nil, nil, err
	}
	jobs, err := s.list()
	if err != nil {
		return nil, nil, err
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return nil, nil, err
	}
	if e == nil {
		return nil, nil, errors.New("separately reviewed exact iTunes edition is required")
	}
	b := e.Identity.Binding
	if identity.Evidence.Release != b.Release || identity.Evidence.ReleaseTrack != b.ReleaseTrack || identity.Evidence.Recording != b.Recording {
		return nil, nil, errors.New("reviewed title and exact-edition identities differ")
	}
	if err = s.checkTitleSource(j); err != nil {
		return nil, nil, err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return nil, nil, err
	}
	if err = s.recordingIdentityRelease(j, b); err != nil {
		return nil, nil, err
	}
	return e, identity, nil
}

// ObserveAutomaticClassification makes a separately requested release lookup.
// A positive result creates an unapproved draft, never acceptance or tags.
func (s *Store) ObserveAutomaticClassification(ctx context.Context, id int64, rev int, source string, draft map[string]string) (int, error) {
	var edition string
	before, err := s.beginReviewExact(id, rev, draft, func(j *Job) error {
		if j.SourceHash != source {
			return errors.New("classification source changed; reload")
		}
		e, _, err := s.automaticEdition(*j)
		if err == nil {
			edition = e.Binding
		}
		return err
	})
	if err != nil {
		return rev, err
	}
	rev = before.Revision
	saved, err := json.Marshal(before)
	if err != nil {
		return rev, err
	}
	expected := string(saved)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		j, err := s.currentExactBody(id, expected)
		if err != nil {
			return err
		}
		e, _, err := s.automaticEdition(j)
		if err == nil && e.Binding != edition {
			return errors.New("edition evidence changed during classification lookup")
		}
		return err
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	if err != nil {
		return rev, err
	}
	defer done()
	if err = check(); err != nil {
		return rev, err
	}
	releaseID := before.RecordingIdentityDraft().Binding.Release
	key := "/ws/2/release/" + releaseID + "?" + url.Values{"inc": {"release-groups genres"}, "fmt": {"json"}}.Encode()
	body, err := s.MusicBrainz.get(ctx, key)
	if err != nil {
		return rev, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.currentExactBody(id, expected)
	if err != nil {
		return rev, err
	}
	e, identity, err := s.automaticEdition(j)
	if err != nil {
		return rev, err
	}
	if e.Binding != edition {
		return rev, errors.New("edition evidence changed during classification lookup")
	}
	reason, uncertain := classifyRelease(e, body)
	p := &ClassificationObservation{Source: j.Source, SourceHash: j.SourceHash, Edition: edition, Result: "Uncertain", Release: body, Collection: append([]byte(nil), e.Collection.Retained.Wire...), At: time.Now().UTC()}
	if uncertain != nil {
		p.Reason = uncertain.Error()
	} else {
		p.Result, p.Reason = "Classical", reason
		j.DraftClassification = &ClassificationDraft{Source: j.Source, SourceHash: j.SourceHash, Identity: *identity, Result: "Classical", Reference: reason, Note: "Automatic proposal from independently reviewed exact-edition correspondence and consistent release and track genres.", At: p.At, Automatic: p}
	}
	j.RecordingSearch.Selected.ClassificationObservation = p
	if err = checkRecordingObservationSize(j); err != nil {
		return rev, err
	}
	j.decision = "Automatic release classification observation: " + p.Result + ". Unapproved; separate classification acceptance and composer mapping remain required."
	if err = s.saveIfBody(&j, expected); err != nil {
		return rev, err
	}
	return j.Revision, nil
}
