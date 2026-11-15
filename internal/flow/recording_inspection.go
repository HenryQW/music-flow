package flow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

const maxRecordingObservationBytes = 128 << 10

// RecordingObservation is an explicitly selected search result, not an accepted
// recording identity. Inspection is restricted to this exact saved selection.
type RecordingObservation struct {
	Source, SourceHash, ListToken string
	Result                        RecordingSearchResult
	Revision                      int
	At                            time.Time
	Inspection                    RecordingInspection
	IdentityDraft                 *RecordingIdentityDraft           `json:",omitempty"`
	TitleChoice                   *TitleChoice                      `json:",omitempty"`
	RelationshipObservation       *RecordingRelationshipObservation `json:",omitempty"`
	RelationshipChoice            *RecordingRelationshipChoice      `json:",omitempty"`
	TrackCreditObservation        *TrackCreditObservation           `json:",omitempty"`
	TrackArtistChoice             *TrackArtistChoice                `json:",omitempty"`
}

type RecordingInspection struct {
	Number                   int
	Release, Status, Failure string
	AttemptedAt              time.Time
	Preview                  *RecordingReleaseObservation
}

type RecordingReleaseObservation struct {
	Number int
	Title  string
	Layout ReleaseLayout
	At     time.Time
	// Millis keeps exact supplied release-track lengths, not recording lengths.
	// Older observations lack this map and cannot authorize an identity draft.
	Millis map[string]int64 `json:",omitempty"`
}

// ResultToken identifies the retained nonempty list, not the latest attempt.
// Earlier lists remain selectable after an empty or failed search.
func (p RecordingSearch) ResultToken() string {
	if len(p.Results) == 0 || p.ResultAt.IsZero() {
		return ""
	}
	b, err := json.Marshal(struct {
		Source, SourceHash, Title, Artist string
		At                                time.Time
		Revision                          int
		Results                           []RecordingSearchResult
	}{p.Source, p.SourceHash, p.ResultTitle, p.ResultArtist, p.ResultAt, p.ResultRevision, p.Results})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (p RecordingObservation) token() string {
	b, err := json.Marshal(struct {
		Source, SourceHash, ListToken string
		Result                        RecordingSearchResult
		Revision                      int
		At                            time.Time
	}{p.Source, p.SourceHash, p.ListToken, p.Result, p.Revision, p.At})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// RequestToken changes with every inspection attempt, including same-state retries.
func (p RecordingObservation) RequestToken() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d", p.token(), p.Inspection.Number))))
}

// SuppliedMillis distinguishes a supplied zero from an absent duration.
func (p RecordingReleaseObservation) SuppliedMillis(track string) string {
	if n, ok := p.Millis[track]; ok {
		return fmt.Sprint(n)
	}
	return "Unknown"
}

func (p RecordingReleaseObservation) References(recording string) int {
	n := 0
	for _, position := range p.Layout.Positions {
		if position.Recording == recording {
			n++
		}
	}
	return n
}

func (p RecordingSearch) result(source, hash, pick string) (RecordingSearchResult, error) {
	token, id, ok := strings.Cut(pick, ":")
	if !ok || len(token) != 64 || !mbid.MatchString(id) || p.Source != source || p.SourceHash != hash || token != p.ResultToken() {
		return RecordingSearchResult{}, errors.New("recording result list or source changed; select from the current retained list")
	}
	var found RecordingSearchResult
	count := 0
	for _, r := range p.Results {
		if r.ID == id {
			found = r
			count++
		}
	}
	if count != 1 {
		return found, errors.New("select exactly one uniquely identified saved recording result")
	}
	return found, nil
}

func (j Job) RecordingPickCurrent(pick string) bool {
	if !j.CanLookup() || j.RecordingSearch == nil {
		return false
	}
	_, err := j.RecordingSearch.result(j.Source, j.SourceHash, pick)
	return err == nil
}

// RecordingObservation returns only a selection bound to the exact saved list.
// This display check does not read source bytes or grant approval authority.
func (j Job) RecordingObservation() *RecordingObservation {
	p := j.RecordingSearch
	if !j.CanLookup() || p == nil || p.Selected == nil {
		return nil
	}
	selected := p.Selected
	if selected.Source != j.Source || selected.SourceHash != j.SourceHash {
		return nil
	}
	r, err := p.result(j.Source, j.SourceHash, selected.ListToken+":"+selected.Result.ID)
	if err != nil || !reflect.DeepEqual(r, selected.Result) {
		return nil
	}
	return selected
}

func checkRecordingObservationSize(j Job) error {
	if err := checkEditionReuseSize(j); err != nil {
		return err
	}
	if err := checkArtistResolutionSize(j.DraftArtistResolution); err != nil {
		return err
	}
	if err := checkArtistResolutionSize(j.ArtistResolution); err != nil {
		return err
	}
	if j.AcceptedRecordingIdentity != nil {
		b, err := json.Marshal(j.AcceptedRecordingIdentity)
		if err != nil {
			return err
		}
		if len(b) > maxRecordingObservationBytes {
			return errors.New("accepted recording identity exceeds 131072 encoded bytes; full evidence was kept without truncation")
		}
	}
	if j.AcceptedRecordingRelationships != nil {
		b, err := json.Marshal(j.AcceptedRecordingRelationships)
		if err != nil {
			return err
		}
		if len(b) > maxRecordingObservationBytes {
			return errors.New("accepted conditional relationships exceed 131072 encoded bytes; complete evidence was kept without truncation")
		}
	}
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		b, err := json.Marshal(j.RecordingSearch.Selected)
		if err != nil {
			return err
		}
		if len(b) > maxRecordingObservationBytes {
			return errors.New("recording observation exceeds 131072 encoded bytes; earlier observation was kept without truncation")
		}
	}
	b, err := json.Marshal(jobForSave(j))
	if err != nil {
		return err
	}
	if len(b) > MaxInitialRecordBytes {
		return errors.New("recording observation would exceed 524288 encoded job bytes; earlier state was kept")
	}
	return nil
}

// SelectRecordingResult makes no provider request. Only the server's saved result
// supplies text. Reselection retires this path's earlier inspection, not other evidence.
func (s *Store) SelectRecordingResult(id int64, rev int, pick string, draft map[string]string) (int, error) {
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.RecordingSearch == nil {
			return errors.New("search for recordings before selecting a saved result")
		}
		r, err := j.RecordingSearch.result(j.Source, j.SourceHash, pick)
		if err != nil {
			return err
		}
		if err = s.checkTitleSource(*j); err != nil {
			return err
		}
		j.DraftEditionReuse = nil
		j.RecordingSearch.Selected = &RecordingObservation{Source: j.Source, SourceHash: j.SourceHash, ListToken: j.RecordingSearch.ResultToken(), Result: r, Revision: j.Revision + 1, At: time.Now().UTC()}
		j.decision = "Recording selected for unapproved observation only. No identity, other evidence, metadata, files or queue changed."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

// Caller holds the store lock. Every send/retry and acceptance repeats this check.
func (s *Store) currentRecordingInspection(before Job, token string, number int) (Job, error) {
	j, err := s.current(before.ID, before)
	if err != nil {
		return j, err
	}
	p := j.RecordingObservation()
	if j.Source != before.Source || p == nil || p.token() != token || p.Inspection.Number != number {
		return j, errors.New("recording selection or inspection attempt changed; late result was discarded")
	}
	return j, s.checkTitleSource(j)
}

// InspectRecordingRelease observes one manually named release through the shared
// fresh layout client. No release track is selected or promoted to identity evidence.
func (s *Store) InspectRecordingRelease(ctx context.Context, id int64, rev int, token, release string, draft map[string]string) (int, error) {
	release = strings.ToLower(release)
	if !mbid.MatchString(release) {
		return rev, errors.New("recording release identifier must be one bare MusicBrainz identifier, not an address or text with spaces")
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		p := j.RecordingObservation()
		if p == nil || len(token) != 64 || token != p.RequestToken() {
			return errors.New("recording selection or inspection attempt changed; reload before inspection")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		j.DraftEditionReuse = nil
		p.IdentityDraft, p.TitleChoice, p.RelationshipObservation, p.RelationshipChoice, p.TrackCreditObservation, p.TrackArtistChoice = nil, nil, nil, nil, nil, nil
		p.Inspection.Number++
		p.Inspection.Release, p.Inspection.Status, p.Inspection.Failure, p.Inspection.AttemptedAt = release, "incomplete", "", time.Now().UTC()
		j.decision = "Recording release inspection started. Earlier observation retained; no identity or processing permission granted."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	rev = j.Revision
	selection, number := j.RecordingSearch.Selected.token(), j.RecordingSearch.Selected.Inspection.Number
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.currentRecordingInspection(j, selection, number)
		return err
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	var r mbRelease
	var layout ReleaseLayout
	if err == nil {
		defer done()
		if err = check(); err == nil {
			r, layout, err = s.MusicBrainz.releaseLayout(ctx, release)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.currentRecordingInspection(j, selection, number)
	if e != nil {
		return rev, e
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	p := current.RecordingSearch.Selected
	old := p.Inspection
	if err == nil {
		p.Inspection.Status, p.Inspection.Failure = "observed", ""
		millis := map[string]int64{}
		for _, medium := range r.Media {
			for _, track := range medium.Tracks {
				if track.Length != nil {
					millis[track.ID] = *track.Length
				}
			}
		}
		p.Inspection.Preview = &RecordingReleaseObservation{Number: number, Title: r.Title, Layout: layout, At: time.Now().UTC(), Millis: millis}
		err = checkRecordingObservationSize(current)
	}
	if err != nil {
		p.Inspection = old
		p.Inspection.Status, p.Inspection.Failure = "failed", err.Error()
		if len(p.Inspection.Failure) > 1000 {
			p.Inspection.Failure = "Release inspection failed; earlier observation was kept."
		}
	}
	if e = checkRecordingObservationSize(current); e != nil {
		return rev, errors.Join(err, e)
	}
	current.decision = "Recording release inspection: " + p.Inspection.Status + ". Observation only; no identity, other evidence, metadata, files or queue changed."
	if e = s.save(&current); e != nil {
		return rev, e
	}
	return current.Revision, err
}
