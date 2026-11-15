package flow

import (
	"errors"
	"reflect"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// recordingDraftTitleOrigin distinguishes saved inspection text from an imported
// identifier check. It grants no authority to shared title-identity consumers.
const recordingDraftTitleOrigin = "recording-identity-draft"

func (j Job) RecordingTitleChoice() *TitleChoice {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.TitleChoice
	}
	return nil
}

func originalRecordingTitleNote(note string) error {
	if len(note) == 0 || len(note) > 2000 || note != strings.TrimSpace(note) || !utf8.ValidString(note) || strings.IndexFunc(note, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) >= 0 {
		return errors.New("conditional title needs 1 to 2000 bytes of valid original-title evidence without surrounding whitespace")
	}
	return nil
}

// recordingTitleEvidence derives only the exact saved release-track occurrence.
// This is not a provider request or a successful imported-identifier check.
func recordingTitleEvidence(a *AcceptedRecordingIdentity) (Evidence, error) {
	if a == nil || a.Inspection.Preview == nil {
		return Evidence{}, errors.New("save a separate recording identity draft before choosing its conditional title")
	}
	b := a.Binding
	for _, p := range a.Inspection.Preview.Layout.Positions {
		if p.ReleaseTrack != b.ReleaseTrack {
			continue
		}
		if p.Title != strings.TrimSpace(p.Title) || !text(p.Title) {
			return Evidence{}, errors.New("the exact saved release-track title must be valid text without surrounding whitespace")
		}
		return Evidence{Identifiers: Identifiers{Release: b.Release, ReleaseTrack: b.ReleaseTrack, Recording: b.Recording},
			SourceHash: b.SourceHash, Number: b.Inspection, At: b.InspectedAt, ReleaseID: b.Release,
			ReleaseTitle: a.Inspection.Preview.Title, RecordingID: p.Recording, TrackTitle: p.Title,
			Disc: p.Disc, Media: b.Media, Track: p.Track, Tracks: p.Tracks, Millis: a.Inspection.Preview.Millis[p.ReleaseTrack],
			Listed: true, TitleStructure: true}, nil
	}
	return Evidence{}, errors.New("the saved conditional title occurrence is missing")
}

func checkRecordingTitle(c *TitleChoice, a *AcceptedRecordingIdentity) error {
	if c == nil {
		return nil
	}
	if c.Origin != recordingDraftTitleOrigin || c.At.IsZero() || a == nil || c.Authority == "" || c.Authority != a.Reference() {
		return errors.New("conditional title authority changed; review or discard the dependent recording identity draft")
	}
	if err := originalRecordingTitleNote(c.Note); err != nil {
		return err
	}
	e, err := recordingTitleEvidence(a)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(c.Evidence, e) {
		return errors.New("conditional title differs from its exact saved release-track occurrence")
	}
	return nil
}

// Always validate a saved choice, even when a manual or iTunes title wins.
func (j Job) checkConditionalRecordingTitle(value func(string) string) error {
	c := j.RecordingTitleChoice()
	if c == nil {
		return nil
	}
	if j.Approved != nil || !j.CanLookup() {
		return errors.New("conditional recording titles are available only before the first processing approval")
	}
	m := j.Proposed
	m.Tags = map[string][]string{}
	for _, key := range Core {
		m.Tags[key] = strings.Split(value(key), "\n")
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return err
	}
	if a == nil {
		return errors.New("conditional title needs its separately saved recording identity draft")
	}
	return checkRecordingTitle(c, a)
}

func (j Job) RecordingTitleToken() string {
	if j.Approved != nil || !j.CanLookup() || j.RecordingIdentityDraft() == nil {
		return ""
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return ""
	}
	if _, err = recordingTitleEvidence(a); err != nil {
		return ""
	}
	return a.Reference()
}

// ReviewRecordingTitle saves independent title consent only. Core edits are
// compared with the old displayed proposal before this dependency changes.
func (s *Store) ReviewRecordingTitle(id int64, rev int, token string, draft map[string]string, note string, consent bool) (int, error) {
	if !consent {
		return rev, errors.New("conditional title requires its separate unchecked original-title consent")
	}
	if err := originalRecordingTitleNote(note); err != nil {
		return rev, err
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil {
			return errors.New("conditional title is limited to the first processing approval")
		}
		if err := s.checkTitleOrder(draft[TitleOrderField]); err != nil {
			return err
		}
		if token == "" || token != j.RecordingTitleToken() {
			return errors.New("conditional title identity changed; reload its saved draft")
		}
		if j.RecordingTitleChoice() != nil {
			return errors.New("discard the dependent identity draft before replacing its conditional title")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		m := Metadata{Tags: map[string][]string{}}
		for _, key := range Core {
			m.Tags[key] = strings.Split(j.Shown(key), "\n")
		}
		a, err := j.prospectiveRecordingIdentity(m)
		if err != nil {
			return err
		}
		if err = s.recordingIdentityRelease(*j, a.Binding); err != nil {
			return err
		}
		e, err := recordingTitleEvidence(a)
		if err != nil {
			return err
		}
		j.RecordingSearch.Selected.TitleChoice = &TitleChoice{Evidence: e, Note: note, At: time.Now().UTC(), Authority: a.Reference(), Origin: recordingDraftTitleOrigin}
		j.DraftResolution = j.resolveTitles(s.settings.Priority, j.Shown)
		j.decision = "Conditional original title choice saved UNAPPROVED against the separately saved recording identity draft. No identity, identifiers, other metadata, processing or queue authority granted. Approve processing separately."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}
