package flow

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AlbumTitleChoice records independent first-approval evidence and two consents.
type AlbumTitleChoice struct {
	Title, Note, LanguageNote, Identity, Seal string
	TitleAt, NonMixedAt                       time.Time
}

func (c AlbumTitleChoice) reference() string {
	c.Seal = ""
	b, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (j Job) RecordingAlbumTitleChoice() *AlbumTitleChoice {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.AlbumTitleChoice
	}
	return nil
}

func albumTitle(a *AcceptedRecordingIdentity) (string, error) {
	if a == nil || a.Inspection.Preview == nil {
		return "", errors.New("save the separate recording and edition identity draft first")
	}
	title := a.Inspection.Preview.Title
	if title != strings.TrimSpace(title) || !text(title) {
		return "", errors.New("saved edition album title must be valid text without surrounding whitespace")
	}
	return title, nil
}

func (j Job) RecordingAlbumTitleToken() string {
	if j.Approved != nil || !j.CanLookup() || j.RecordingIdentityDraft() == nil {
		return ""
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return ""
	}
	if _, err = albumTitle(a); err != nil {
		return ""
	}
	return a.Reference()
}

func (j Job) checkConditionalAlbumTitle(value func(string) string) error {
	c := j.RecordingAlbumTitleChoice()
	if c == nil {
		return nil
	}
	if j.Approved != nil || !j.CanLookup() {
		return errors.New("conditional album title is available only before first approval")
	}
	if c.TitleAt.IsZero() || c.NonMixedAt.IsZero() || c.Seal == "" || c.Seal != c.reference() {
		return errors.New("conditional album title evidence or consent changed")
	}
	if err := originalRecordingTitleNote(c.Note); err != nil {
		return err
	}
	if err := originalRecordingTitleNote(c.LanguageNote); err != nil {
		return err
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(value(k), "\n")
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return err
	}
	title, err := albumTitle(a)
	if err != nil {
		return err
	}
	if c.Identity != a.Reference() || c.Title != title {
		return errors.New("conditional album title or exact edition identity changed")
	}
	return nil
}

// ReviewRecordingAlbumTitle saves no identity, processing, import or other metadata consent.
func (s *Store) ReviewRecordingAlbumTitle(id int64, rev int, token string, draft map[string]string, note, languageNote string, titleConsent, nonMixedConsent bool) (int, error) {
	if !titleConsent || !nonMixedConsent {
		return rev, errors.New("album title and non-mixed release require separate consents")
	}
	if err := originalRecordingTitleNote(note); err != nil {
		return rev, err
	}
	if err := originalRecordingTitleNote(languageNote); err != nil {
		return rev, err
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil {
			return errors.New("conditional album title is limited to first approval")
		}
		if token == "" || token != j.RecordingAlbumTitleToken() {
			return errors.New("conditional album title identity changed; reload")
		}
		if j.RecordingAlbumTitleChoice() != nil {
			return errors.New("discard the identity draft before replacing its conditional album title")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		m := Metadata{Tags: map[string][]string{}}
		for _, k := range Core {
			m.Tags[k] = strings.Split(j.Shown(k), "\n")
		}
		a, err := j.prospectiveRecordingIdentity(m)
		if err != nil {
			return err
		}
		if err := s.recordingIdentityRelease(*j, a.Binding); err != nil {
			return err
		}
		title, err := albumTitle(a)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		c := &AlbumTitleChoice{Title: title, Note: note, LanguageNote: languageNote, Identity: a.Reference(), TitleAt: now, NonMixedAt: now}
		c.Seal = c.reference()
		j.RecordingSearch.Selected.AlbumTitleChoice = c
		j.decision = "Conditional original album title saved UNAPPROVED with separate title and non-mixed release consents. Processing requires separate approval."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}
