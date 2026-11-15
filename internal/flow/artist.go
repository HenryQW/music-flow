package flow

import (
	"errors"
	"reflect"
	"strings"
	"time"
)

// ITunesArtistChoice is a separate original track-artist credit decision.
// Selection keeps the exact provider text and source version, not inferred roles.
type ITunesArtistChoice struct {
	Source    string `json:",omitempty"`
	Selection Selection
	Note      string
	At        time.Time
	Revision  int
}

func (j Job) ITunesArtistProblem() string { return j.itunesArtistProblem(j.Selection(), j.Shown) }

func (j Job) itunesArtistProblem(c *Selection, value func(string) string) string {
	if problem := j.itunesIdentityProblem(c, value); problem != "" {
		return problem
	}
	if c.Artist != strings.TrimSpace(c.Artist) || !text(c.Artist) {
		return "the exact iTunes artist must be valid nonempty text without surrounding whitespace"
	}
	return ""
}

func (j Job) artistChoiceProblem(value func(string) string) string {
	if problem := j.itunesArtistProblem(j.Selection(), value); problem != "" {
		return problem
	}
	c := j.DraftITunesArtist
	if c == nil || c.At.IsZero() || strings.TrimSpace(c.Note) == "" || !reflect.DeepEqual(c.Selection, *j.Selection()) {
		return "this exact iTunes candidate has no original track-artist decision; review the artist again"
	}
	return ""
}

// ReviewITunesArtist changes only the artist proposal. Approval is separate.
func (s *Store) ReviewITunesArtist(id int64, rev int, draft map[string]string, note string, confirmed bool) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("iTunes artist evidence is required (up to 2000 characters) for the same recording/performance and documented original track-artist credit")
	}
	if !confirmed {
		return errors.New("iTunes artist confirmation is required for the same recording/performance and documented original track-artist credit")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanLookup() {
		return errors.New("review changed; reload before selecting an artist")
	}
	if j.Approved == nil {
		if err = checkTrackCreditSize(j); err != nil {
			return err
		}
		if err = s.checkArtistOrder(draft[ArtistOrderField]); err != nil {
			return err
		}
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if problem := j.ITunesArtistProblem(); problem != "" {
		return errors.New(problem)
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	j.DraftITunesArtist = &ITunesArtistChoice{Source: j.Source, Selection: *j.Selection(), Note: note, At: time.Now().UTC(), Revision: j.Revision + 1}
	if j.Approved == nil {
		if err = j.checkArtistChoices(artistMetadata(j, j.Shown)); err != nil {
			return err
		}
		if err = checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		if j.TrackArtistChoice() != nil {
			a, identityErr := j.prospectiveRecordingIdentity(artistMetadata(j, j.Shown))
			if identityErr != nil {
				return identityErr
			}
			if err = s.checkArtistSource(j, a); err != nil {
				return err
			}
			if err = s.checkTrackArtistClassical(j); err != nil {
				return err
			}
		}
		j.DraftArtistResolution = j.resolveArtists(s.settings.Priority, j.Shown)
		if err = checkRecordingObservationSize(j); err != nil {
			return err
		}
	}
	j.Message = "iTunes artist reviewed for the same recording/performance and documented original track-artist credit. Manual corrections stay first. No title, other field or file changed. Approve separately."
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

// DiscardITunesArtist removes only the unapproved artist decision, not the
// selected candidate or approved evidence. Submitted edits use the old proposal.
func (s *Store) DiscardITunesArtist(id int64, rev int, sourceHash string, draft map[string]string, confirmed bool) error {
	if !confirmed {
		return errors.New("iTunes artist discard consent is required for this separate action")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRelationshipSource(j, rev, sourceHash, true); err != nil {
		return err
	}
	if j.DraftITunesArtist == nil {
		return errors.New("no unapproved iTunes artist decision exists to discard")
	}
	if j.DraftITunesArtist.Selection.SourceHash != j.SourceHash {
		return errors.New("iTunes artist decision belongs to another source; scan and review it again")
	}
	if j.Approved == nil {
		if err = checkTrackCreditSize(j); err != nil {
			return err
		}
	}
	// Do this before removal: unchanged provider text must not become a manual
	// correction, and an explicit edit to the imported value must stay manual.
	if err = j.setDraft(draft); err != nil {
		return err
	}
	j.DraftITunesArtist = nil
	if j.Approved == nil {
		if err = checkRecordingObservationSize(j); err != nil {
			return err
		}
	}
	j.Message = "Unapproved iTunes artist decision discarded. Review edits saved unapproved; candidate, title decisions and earlier approvals kept. Other review requirements remain. No provider request, file change or work queued."
	return s.save(&j)
}

// refreshITunesArtistProblem uses accepted positions and current contradictions.
// Historic approvals get no new consent until this separate review is applied.
func (j Job) refreshITunesArtistProblem() string {
	c, saved := j.Refresh.Fetched, j.ITunesRefreshSelection()
	if saved == nil || !saved.Is(c.Candidate) || c.Disc != saved.Disc || c.Discs != saved.Discs || c.Track != saved.Track || c.Tracks != saved.Tracks {
		return "the refreshed artist does not describe the saved storefront, collection, track and positions"
	}
	j.Proposed = *j.Approved
	return j.itunesArtistProblem(c, j.Approved.Value)
}

// ApplyArtistRefresh cannot apply titles or use their consent or evidence.
func (s *Store) ApplyArtistRefresh(id int64, rev, number int, note string, confirmed bool) error {
	if strings.TrimSpace(note) == "" || len(strings.TrimSpace(note)) > 2000 {
		return errors.New("iTunes artist evidence is required (up to 2000 characters) for the same recording/performance and documented original track-artist credit")
	}
	if !confirmed {
		return errors.New("iTunes artist confirmation is required for the same recording/performance and documented original track-artist credit")
	}
	return s.applyRefresh(id, rev, number, []string{"ARTIST"}, note, "iTunes artist")
}
