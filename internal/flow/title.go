package flow

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// TitleChoice records an explicit original-title decision, separate from an
// iTunes candidate and from optional identifier verification.
type TitleChoice struct {
	Evidence Evidence
	Note     string
	At       time.Time
	// Authority references the complete accepted or prospective identity.
	// The reference grants no title consent. Note and At record that separately.
	Authority string `json:",omitempty"`
	// Origin distinguishes conditional saved-inspection text from identifier checks.
	Origin string `json:",omitempty"`
}

// titleProblem checks the saved release lookup against this source and both
// imported and reviewed positions. Every check must agree; unknown is not enough.
func (j Job) titleProblem(e *Evidence, value func(string) string) string {
	if e == nil || e.At.IsZero() || e.SourceHash != j.SourceHash || e.Failure != "" {
		return "a successful MusicBrainz check of this source is required"
	}
	if ids := j.Proposed.Identifiers(); ids.Problem != "" || ids != e.Identifiers {
		return "the imported release, release-track and recording identifiers must be unique and agree with the check"
	}
	for _, values := range []func(string) string{j.Proposed.Value, value} {
		if problem := e.titleProblem(values, j.Duration); problem != "" {
			return problem
		}
	}
	return ""
}

// titleProblem checks title text, complete structure and accepted positions.
func (e Evidence) titleProblem(value func(string) string, duration float64) string {
	// Review forms trim surrounding whitespace. Refuse such provider text
	// rather than let an unchanged submission become a manual correction.
	if e.TrackTitle != strings.TrimSpace(e.TrackTitle) {
		return "the exact release-track title has surrounding whitespace that review forms cannot preserve"
	}
	if !e.TitleStructure || strings.TrimSpace(e.TrackTitle) == "" || !text(e.TrackTitle) {
		return "the release must have a complete track list with unique release-track identifiers and consistent positions and totals"
	}
	for _, c := range e.Checks(value, duration) {
		if c.Result != "agrees" {
			return c.Name + " must agree; duration must be known and within 3 seconds"
		}
	}
	return ""
}

// TitleProblem explains why the current check cannot offer a title.
func (j Job) TitleProblem() string { return j.titleProblem(j.MusicBrainz, j.Shown) }

// ReviewTitle selects only the exact release-track title after an explicit
// identity and original-credit decision. It sends no provider request and
// never replaces a manual correction or verifies an outgoing identifier.
func (s *Store) ReviewTitle(id int64, rev int, draft map[string]string, note string, confirmed bool) error {
	note = strings.TrimSpace(note)
	if note == "" {
		return errors.New("title evidence is required for the recording, exact edition, position and original release-track title")
	}
	if len(note) > 2000 {
		return errors.New("title evidence must be no more than 2000 characters")
	}
	if !confirmed {
		return errors.New("title confirmation is required for the recording, exact edition, position and original release-track title")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanLookup() {
		return errors.New("review changed; reload before selecting a title")
	}
	if order, supplied := draft[TitleOrderField]; supplied {
		if err = s.checkTitleOrder(order); err != nil {
			return err
		}
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if problem := j.TitleProblem(); problem != "" {
		return errors.New(problem)
	}
	h, err := rootHash(s.input, j.Source)
	if err != nil {
		return err
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	if err = j.checkConditionalRecordingTitle(j.Shown); err != nil {
		return err
	}
	if j.RecordingTitleChoice() != nil {
		return errors.New("discard the dependent recording identity draft before replacing its conditional title")
	}
	j.DraftTitle = &TitleChoice{Evidence: *j.MusicBrainz, Note: note, At: time.Now().UTC()}
	j.RelationshipPreview, j.DraftRelationships = nil, nil
	j.DraftResolution = j.resolveTitles(s.settings.Priority, j.Shown)
	j.Message = fmt.Sprintf("MusicBrainz release-track title reviewed with written identity and original-title evidence: release %s, release track %s, recording %s. Manual title corrections stay first. No identifier was verified; nothing was queued.", j.MusicBrainz.Release, j.MusicBrainz.ReleaseTrack, j.MusicBrainz.Recording)
	if j.DraftClassification != nil {
		j.DraftClassification = nil
		j.Message += " Unapproved classification draft cleared because its separate identity consent was replaced."
	}
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

// titleStructure rejects incomplete or conflicting release layouts. A recording
// may occur at several positions, but a release-track identifier may not.
func (r mbRelease) titleStructure() bool {
	if len(r.Media) == 0 {
		return false
	}
	discs, tracks := map[int]bool{}, map[string]bool{}
	for _, m := range r.Media {
		if m.Position < 1 || m.Position > len(r.Media) || discs[m.Position] || m.TrackCount < 1 || len(m.Tracks) != m.TrackCount {
			return false
		}
		discs[m.Position] = true
		positions := map[int]bool{}
		for _, t := range m.Tracks {
			if t.Position < 1 || t.Position > m.TrackCount || positions[t.Position] || tracks[t.ID] {
				return false
			}
			positions[t.Position], tracks[t.ID] = true, true
		}
	}
	return true
}
