package flow

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ITunesTitleChoice binds original-credit consent to one exact selected song.
// It establishes the recording/performance, not the storefront edition.
type ITunesTitleChoice struct {
	Selection Selection
	Note      string
	At        time.Time
}

// TitleOutcome keeps attempts separate from eligibility and the final choice.
type TitleOutcome struct {
	Source, Attempt, Eligibility, Reason, Failure string
	ITunes                                        *ITunesTitleChoice `json:",omitempty"`
	MusicBrainz                                   *TitleChoice       `json:",omitempty"`
	QQMusic                                       *QQMusicSelection  `json:",omitempty"`
	// Authority binds published lookup permission, not original-title consent.
	Authority string `json:",omitempty"`
	// These observations never replace the optional identifier-check attempt.
	RecordingSearchStatus, RecordingSearchFailure, InspectionStatus string `json:",omitempty"`
}

// TitleResolution is the exact order and proposal saved by an explicit action.
// Settings changes never replace it on page display or form submission.
type TitleResolution struct {
	// Collection retains the latest numeric attempt at processing approval,
	// independently from ordinary search outcomes and field eligibility.
	Collection          *CollectionAttempt `json:",omitempty"`
	CollectionIntegrity string             `json:",omitempty"`
	Order               []string
	Provider, Value     string
	Outcomes            []TitleOutcome
}

const TitleOrderField = "title_order"

func (j Job) ITunesTitleProblem() string { return j.itunesTitleProblem(j.Selection(), j.Shown) }

func (j Job) itunesTitleProblem(c *Selection, value func(string) string) string {
	if problem := j.itunesIdentityProblem(c, value); problem != "" {
		return problem
	}
	if c.Title != strings.TrimSpace(c.Title) || !text(c.Title) {
		return "the exact iTunes title must be valid nonempty text without surrounding whitespace"
	}
	return ""
}

// itunesIdentityProblem checks recording evidence, not title or artist credits.
func (j Job) itunesIdentityProblem(c *Selection, value func(string) string) string {
	if err := j.checkCollectionEvidence(); err != nil {
		return err.Error()
	}
	if c != nil {
		if err := c.checkCollectionIntegrity(); err != nil {
			return err.Error()
		}
	}
	if c == nil || c.SourceHash != j.SourceHash || c.At.IsZero() || !c.UniqueTrack || c.TrackID < 1 || c.CollectionID < 1 ||
		!slices.ContainsFunc(Stores, func(s struct{ Code, Name string }) bool { return s.Code == c.Store }) {
		return "choose a unique iTunes track confirmed in its exact storefront and collection first"
	}
	if j.Duration <= 0 || c.Millis <= 0 || !durationWithin(c.Millis, j.Duration, 3000) {
		return "source and iTunes duration must be known and within 3 seconds"
	}
	for _, pos := range []struct {
		key           string
		number, total int
	}{{"DISCNUMBER", c.Disc, c.Discs}, {"TRACKNUMBER", c.Track, c.Tracks}} {
		if pos.number < 1 || (pos.total > 0 && pos.number > pos.total) {
			return "iTunes positions must be valid"
		}
		for _, v := range []string{j.Proposed.Value(pos.key), value(pos.key)} {
			if v == "" {
				continue
			}
			n, total, valid := position(v)
			if !valid || n != pos.number || (total > 0 && pos.total > 0 && total != pos.total) {
				return "iTunes position conflicts with imported or reviewed " + pos.key
			}
		}
	}
	// Available contradictions block selection; missing or failed MusicBrainz
	// evidence never creates a dependency on that service.
	if e := j.MusicBrainz; e != nil && e.SourceHash == j.SourceHash && !e.At.IsZero() {
		for _, values := range []func(string) string{j.Proposed.Value, value} {
			for _, check := range e.Checks(values, j.Duration) {
				if check.Result == "conflicts" {
					return "known identity conflict: " + check.Name
				}
			}
		}
	}
	if f := j.AcoustID; f != nil && f.SourceHash == j.SourceHash && !f.At.IsZero() {
		ids := f.Recordings()
		recording := j.ImportedRecording()
		if recording != "" && len(ids) > 0 && !slices.Contains(ids, recording) {
			return "the fingerprint recordings conflict with the imported recording"
		}
	}
	return ""
}

// A refresh checks the accepted positions, not a new imported edition.
func (j Job) refreshITunesTitleProblem() string {
	j.Proposed = *j.Approved
	j.MusicBrainz, j.AcoustID = nil, nil
	return j.itunesTitleProblem(j.Refresh.Fetched, j.Approved.Value)
}

func (s *Store) checkTitleOrder(order string) error {
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("source order changed; reload and explicitly resolve titles with the displayed order before approval")
	}
	return nil
}

// ReviewITunesTitle sends no request and changes no field other than the title
// proposal. The written decision must cover imported-edition instrumentals.
func (s *Store) ReviewITunesTitle(id int64, rev int, draft map[string]string, order, note string, confirmed bool) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("iTunes title evidence is required (up to 2000 characters) for the same recording/performance, original credit and imported-edition title for instrumentals")
	}
	if !confirmed {
		return errors.New("iTunes title confirmation is required for the same recording/performance, original credit and imported-edition title for instrumentals")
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
	if err = s.checkTitleOrder(order); err != nil {
		return err
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if problem := j.ITunesTitleProblem(); problem != "" {
		return errors.New(problem)
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = j.checkConditionalRecordingTitle(j.Shown); err != nil {
		return err
	}
	j.DraftITunesTitle = &ITunesTitleChoice{Selection: *j.Selection(), Note: note, At: time.Now().UTC()}
	j.DraftResolution = j.resolveTitles(s.settings.Priority, j.Shown)
	j.Message = "iTunes title reviewed for the same recording/performance and original credit, including the imported-edition title for instrumentals. Title priority resolved with the displayed source order. Manual corrections stay first; no identity, other field or file changed. Approve separately."
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) checkTitleSource(j Job) error {
	return s.checkTitleSourceContext(context.Background(), j)
}

func (s *Store) checkTitleSourceContext(ctx context.Context, j Job) error {
	h, err := rootHashContext(ctx, s.input, j.Source)
	if err != nil {
		return err
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	return nil
}

// ResolveTitles reapplies Settings to existing decisions without a new source review.
func (s *Store) ResolveTitles(id int64, rev int, draft map[string]string, order string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanLookup() {
		return errors.New("review changed; reload before resolving titles")
	}
	if err = s.checkTitleOrder(order); err != nil {
		return err
	}
	// Compare submitted text with the saved proposal, never a newly ranked one.
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = j.checkConditionalRecordingTitle(j.Shown); err != nil {
		return err
	}
	j.DraftResolution = j.resolveTitles(s.settings.Priority, j.Shown)
	j.Message = "Title priority resolved with the displayed source order. Review the saved proposal, then approve separately. Manual corrections stay first; no provider was asked."
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (j Job) resolveTitles(order []string, value func(string) string) *TitleResolution {
	r := &TitleResolution{Order: slices.Clone(order), Provider: "imported", Value: j.Proposed.Value("TITLE")}
	for _, source := range order {
		o := TitleOutcome{Source: source, Attempt: "unqueried", Eligibility: "ineligible", Reason: "not connected for title selection"}
		switch source {
		case "iTunes":
			o.Attempt, o.Failure = j.itunesAttempt()
			o.ITunes = j.DraftITunesTitle
			o.Reason = j.itunesTitleProblem(j.Selection(), value)
			if o.Reason == "" {
				if o.ITunes == nil || o.ITunes.At.IsZero() || o.ITunes.Note == "" || !reflect.DeepEqual(o.ITunes.Selection, *j.Selection()) {
					o.Reason = "this exact iTunes candidate has no original-title decision"
				} else {
					o.Eligibility = "eligible"
				}
			}
		case "QQ Music":
			o.QQMusic, _ = j.checkedQQMusicSelection()
			if o.QQMusic != nil && o.QQMusic.TitleEvidence != "" && !j.FieldPolicies["TITLE"].Locked {
				o.Attempt, o.Eligibility, o.Reason = "succeeded", "eligible", ""
			}
		case "MusicBrainz":
			if e := j.MusicBrainz; e != nil {
				if !e.At.IsZero() {
					o.Attempt = "succeeded"
				}
				if e.Failure != "" {
					o.Attempt, o.Failure = "failed", e.Failure
				}
			}
			if c := j.RecordingTitleChoice(); c != nil {
				o.MusicBrainz = c
				if j.RecordingSearch != nil {
					o.RecordingSearchStatus, o.RecordingSearchFailure = j.RecordingSearch.Status, j.RecordingSearch.Failure
					o.InspectionStatus = j.RecordingSearch.Selected.Inspection.Status
				}
				o.Reason = ""
				if err := j.checkConditionalRecordingTitle(value); err != nil {
					o.Reason = err.Error()
				} else {
					o.Eligibility = "eligible"
				}
				break
			}
			o.MusicBrainz = j.DraftTitle
			o.Reason = j.titleProblem(j.MusicBrainz, value)
			if o.Reason == "" {
				if o.MusicBrainz == nil || o.MusicBrainz.At.IsZero() || o.MusicBrainz.Note == "" {
					o.Reason = "this release-track title has no original-title decision"
				} else if p := j.titleProblem(&o.MusicBrainz.Evidence, value); p != "" {
					o.Reason = p
				} else if o.MusicBrainz.Evidence.TrackTitle != j.MusicBrainz.TrackTitle {
					o.Reason = "the checked release-track title changed; review it again"
				} else {
					o.Eligibility = "eligible"
				}
			}
		}
		if r.Provider == "imported" && o.Eligibility == "eligible" {
			r.Provider = source
			if source == "iTunes" {
				r.Value = o.ITunes.Selection.Title
			} else if source == "QQ Music" {
				r.Value = o.QQMusic.Candidate.Title
			} else {
				r.Value = o.MusicBrainz.Evidence.TrackTitle
			}
		}
		r.Outcomes = append(r.Outcomes, o)
	}
	return r
}

func (j Job) checkTitleResolution(order []string, value func(string) string) error {
	if err := j.checkConditionalRecordingTitle(value); err != nil {
		return err
	}
	if j.DraftResolution == nil {
		if j.RecordingTitleChoice() != nil {
			return errors.New("explicitly resolve the conditional title before processing approval")
		}
		return nil
	}
	if !slices.Equal(j.DraftResolution.Order, order) {
		return errors.New("source order changed; reload and explicitly resolve titles with the displayed order before approval")
	}
	if !reflect.DeepEqual(j.DraftResolution, j.resolveTitles(order, value)) {
		return errors.New("title evidence or positions changed; review and explicitly resolve titles again before approval")
	}
	return nil
}
