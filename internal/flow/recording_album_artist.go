package flow

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// ReleaseArtistObservation retains the exact release credit separately from the
// identity inspection so that existing identity references remain unchanged.
type ReleaseArtistObservation struct {
	Source, SourceHash, Selection, Release string
	Number, Revision                       int
	InspectedAt                            time.Time
	Status, Raw, Failure                   string
}

type ReleaseArtistChoice struct {
	Observation                           ReleaseArtistObservation
	Identity                              string
	Values                                []string
	Note, LanguageNote, ApplicabilityNote string
	CreditAt, NonMixedAt, ApplicabilityAt time.Time
	Seal                                  string
}

func (c ReleaseArtistChoice) reference() string { c.Seal = ""; return recordingRelationshipHash(c) }

func captureReleaseArtist(body []byte, j Job, preview *RecordingReleaseObservation) (*ReleaseArtistObservation, error) {
	if !validJSONUnicode(body) {
		return nil, errors.New("release artist credit response contains invalid Unicode")
	}
	var raw struct {
		Credit json.RawMessage `json:"artist-credit"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	p := j.RecordingSearch.Selected
	o := &ReleaseArtistObservation{Source: j.Source, SourceHash: j.SourceHash, Selection: p.token(), Release: preview.Layout.Release, Number: preview.Number, Revision: p.Revision, InspectedAt: preview.At, Raw: string(raw.Credit)}
	status, err := checkTrackCredit(raw.Credit)
	if err != nil {
		o.Status, o.Failure = "invalid", err.Error()
	} else {
		o.Status = status
	}
	return o, nil
}

func (j Job) RecordingAlbumArtistChoice() *ReleaseArtistChoice {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.AlbumArtistChoice
	}
	return nil
}

func (j Job) albumArtistEvidence(m Metadata) (*AcceptedRecordingIdentity, *ReleaseArtistObservation, []string, error) {
	if j.Approved != nil || !j.CanLookup() || j.Classical != nil || j.DraftClassical != nil || j.DraftClassification != nil {
		return nil, nil, nil, errors.New("album artist requires first approval without a classical mapping or unresolved classification")
	}
	for key := range m.Tags {
		if normalized(key) == "ALBUMARTIST" && key != "ALBUMARTIST" {
			return nil, nil, nil, errors.New("album artist conflicts with a raw tag alias")
		}
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return nil, nil, nil, err
	}
	p := j.RecordingObservation()
	if a == nil || p == nil || p.AlbumArtistObservation == nil || a.Inspection.Preview == nil {
		return nil, nil, nil, errors.New("inspect a release and save the separate recording and edition identity first")
	}
	o := p.AlbumArtistObservation
	if o.Source != j.Source || o.SourceHash != j.SourceHash || o.Selection != p.token() || o.Release != a.Binding.Release || o.Number != a.Binding.Inspection || o.Revision != p.Revision || !o.InspectedAt.Equal(a.Inspection.Preview.At) || o.Status != "supplied" || o.Failure != "" {
		return nil, nil, nil, errors.New("saved release artist credit is unavailable or does not match the exact inspected identity")
	}
	status, err := checkTrackCredit(json.RawMessage(o.Raw))
	if err != nil || status != "supplied" {
		return nil, nil, nil, errors.New("saved release artist credit is incomplete or invalid")
	}
	var entries []TrackCreditEntry
	if err = json.Unmarshal([]byte(o.Raw), &entries); err != nil {
		return nil, nil, nil, err
	}
	var values []string
	ids := map[string]bool{}
	for i, entry := range entries {
		if !text(entry.Name) || entry.Name != strings.TrimSpace(entry.Name) || ids[entry.Artist.ID] || slices.Contains(values, entry.Name) || i == len(entries)-1 && entry.Joinphrase != "" {
			return nil, nil, nil, errors.New("release credit cannot represent all exact names safely; evidence is retained")
		}
		ids[entry.Artist.ID] = true
		values = append(values, entry.Name)
	}
	return a, o, values, nil
}

func (j Job) RecordingAlbumArtistToken() string {
	a, o, _, err := j.albumArtistEvidence(artistMetadata(j, j.Shown))
	if err != nil {
		return ""
	}
	return recordingRelationshipHash(struct {
		Identity    string
		Observation *ReleaseArtistObservation
	}{a.Reference(), o})
}

func (j Job) RecordingAlbumArtistValues() []string {
	_, _, values, _ := j.albumArtistEvidence(artistMetadata(j, j.Shown))
	return values
}

func (j Job) checkConditionalAlbumArtist(m Metadata) error {
	c := j.RecordingAlbumArtistChoice()
	if c == nil {
		return nil
	}
	a, o, values, err := j.albumArtistEvidence(m)
	if err != nil {
		return err
	}
	if c.CreditAt.IsZero() || c.NonMixedAt.IsZero() || c.ApplicabilityAt.IsZero() || originalRecordingTitleNote(c.ApplicabilityNote) != nil || originalRecordingTitleNote(c.Note) != nil || originalRecordingTitleNote(c.LanguageNote) != nil || c.Seal == "" || c.Seal != c.reference() || c.Identity != a.Reference() || recordingRelationshipHash(c.Observation) != recordingRelationshipHash(o) || !slices.Equal(c.Values, values) {
		return errors.New("saved album artist evidence, exact identity or separate consents changed")
	}
	return nil
}

// ReviewRecordingAlbumArtist saves field evidence only, never processing consent.
func (s *Store) ReviewRecordingAlbumArtist(id int64, rev int, token string, draft map[string]string, note, languageNote, applicabilityNote string, creditConsent, nonMixedConsent, applicabilityConsent bool) (int, error) {
	if !creditConsent || !nonMixedConsent || !applicabilityConsent {
		return rev, errors.New("album artist, non-mixed release and non-classical applicability require separate consents")
	}
	if err := originalRecordingTitleNote(note); err != nil {
		return rev, err
	}
	if err := originalRecordingTitleNote(languageNote); err != nil {
		return rev, err
	}
	if err := originalRecordingTitleNote(applicabilityNote); err != nil {
		return rev, err
	}
	j, err := s.artistReview(id, rev, draft, func(j *Job) error {
		if j.RecordingAlbumArtistChoice() != nil {
			return errors.New("discard the identity draft before replacing its album artist choice")
		}
		if token == "" || token != j.RecordingAlbumArtistToken() {
			return errors.New("release artist credit or identity changed; reload")
		}
		a, o, values, err := j.albumArtistEvidence(artistMetadata(*j, j.Shown))
		if err != nil {
			return err
		}
		if err = s.checkArtistSource(*j, a); err != nil {
			return err
		}
		if err = s.checkTrackArtistClassical(*j); err != nil {
			return err
		}
		now := time.Now().UTC()
		c := &ReleaseArtistChoice{Observation: *o, Identity: a.Reference(), Values: values, Note: note, LanguageNote: languageNote, ApplicabilityNote: applicabilityNote, CreditAt: now, NonMixedAt: now, ApplicabilityAt: now}
		c.Seal = c.reference()
		j.RecordingSearch.Selected.AlbumArtistChoice = c
		j.decision = "Conditional original album artist saved UNAPPROVED with separate original-credit, non-mixed and non-classical evidence and consents. Processing requires separate approval."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}
