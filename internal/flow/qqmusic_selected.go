package flow

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// QQMusicReviewedFields is an in-memory proposal. The caller must bind and save
// the complete review before treating any value as approval evidence.
type QQMusicReviewedFields struct {
	Candidate                   QQMusicResult
	Title, Artist               string
	Lyric, PlainLyric, LyricExt string
}

// reviewQQMusicCandidate evaluates one saved search result without fetching or
// saving content. Evidence for identity, each field and lyric rights is separate.
func reviewQQMusicCandidate(j Job, id int64, identity string, titleEvidence, artistEvidence string, lyricExt, lyric, lyricIdentity, lyricRights string) (QQMusicReviewedFields, error) {
	var out QQMusicReviewedFields
	p := j.QQMusicSearch
	if j.Approved != nil || j.SourceHash == "" || p == nil || p.Source != j.Source || p.SourceHash != j.SourceHash || p.Status != "results" || p.ResultAt.IsZero() || p.ResultRevision <= 0 || len(p.Results) == 0 || len(p.Results) > 10 {
		return out, errors.New("select a current QQ Music search result for the unapproved source")
	}
	validNote := func(s string) bool {
		return utf8.ValidString(s) && len(s) <= 1024 && strings.TrimSpace(s) != "" && text(s)
	}
	if !validNote(identity) {
		return out, errors.New("independent recording identity evidence is required")
	}
	ids, mids := map[int64]bool{}, map[string]bool{}
	var selected QQMusicResult
	found := false
	for _, r := range p.Results {
		if r.ID <= 0 || r.MID == "" || !text(r.MID) || len(r.MID) > 100 || ids[r.ID] || mids[r.MID] || !text(r.Title) || strings.TrimSpace(r.Title) == "" || !text(r.Artist) || strings.TrimSpace(r.Artist) == "" || r.Duration < 0 || r.Duration > 86400 {
			return out, errors.New("saved QQ Music search results are invalid")
		}
		ids[r.ID], mids[r.MID] = true, true
		if r.ID == id {
			selected, found = r, true
		}
	}
	if !found {
		return out, errors.New("selected song is not in the saved QQ Music results")
	}
	if titleEvidence != "" {
		if !validNote(titleEvidence) || j.FieldPolicies["TITLE"].Locked {
			return out, errors.New("QQ Music title needs original-credit evidence and an unlocked field")
		}
		out.Title = selected.Title
	}
	if artistEvidence != "" {
		if !validNote(artistEvidence) || j.FieldPolicies["ARTIST"].Locked {
			return out, errors.New("QQ Music artist needs original-credit evidence and an unlocked field")
		}
		out.Artist = selected.Artist
	}
	if lyric != "" || lyricExt != "" || lyricIdentity != "" || lyricRights != "" {
		if !validNote(lyricIdentity) || !validNote(lyricRights) {
			return QQMusicReviewedFields{}, errors.New("licensed lyrics need separate recording and rights evidence")
		}
		if j.FieldPolicies["LYRICS"].Locked || (j.ChosenLyrics != nil && j.ChosenLyrics.LRCLIB == nil) || j.DraftInstrumental != nil {
			return QQMusicReviewedFields{}, errors.New("locked or previously selected lyrics and instrumental decisions require separate review")
		}
		if (lyricExt != ".lrc" && lyricExt != ".txt") || len(lyric) > maxLyricFile || !utf8.ValidString(lyric) {
			return QQMusicReviewedFields{}, errors.New("licensed lyric text must be UTF-8, at most 64 KiB, and plain or timed")
		}
		raw, plain, err := parseLyrics(lyricExt, lyric)
		if err != nil {
			return QQMusicReviewedFields{}, err
		}
		out.Lyric, out.PlainLyric, out.LyricExt = raw, plain, lyricExt
	}
	out.Candidate = selected
	return out, nil
}

// QQMusicSelection retains the exact candidate and the operator's separate evidence.
type QQMusicSelection struct {
	Source, SourceHash                          string
	ResultRevision                              int
	Candidate                                   QQMusicResult
	Identity, TitleEvidence, ArtistEvidence     string
	LyricExt, Lyric, LyricIdentity, LyricRights string
	Order                                       []string `json:",omitempty"`
	PriorityEpoch                               *uint64  `json:",omitempty"`
	At                                          time.Time
}

func (c *QQMusicSelection) UnmarshalJSON(raw []byte) error {
	type wire QQMusicSelection
	var value wire
	fields := []string{"Source", "SourceHash", "ResultRevision", "Candidate", "Identity", "TitleEvidence", "ArtistEvidence", "LyricExt", "Lyric", "LyricIdentity", "LyricRights", "At"}
	if err := readSavedLRCLIB(raw, fields, "", &value); err != nil {
		return err
	}
	if rejectRepeatedLayoutFields(raw, "Order", "PriorityEpoch") != nil || checkOptionalSnapshot(raw, "Order") != nil || checkOptionalSnapshot(raw, "PriorityEpoch") != nil {
		return &lrclibEvidenceError{}
	}
	*c = QQMusicSelection(value)
	return nil
}

func (j Job) checkedQQMusicSelection() (*QQMusicSelection, error) {
	if j.QQMusicSearch == nil || j.QQMusicSearch.Selected == nil {
		return nil, nil
	}
	c := j.QQMusicSearch.Selected
	if c.Source != j.Source || c.SourceHash != j.SourceHash || c.ResultRevision != j.QQMusicSearch.ResultRevision || c.At.IsZero() {
		return nil, errors.New("QQ Music selection no longer matches this source or search; review it again")
	}
	// Eligibility is checked without treating later manual edits as invalid: those edits win.
	copy := j
	copy.Draft = nil
	copy.FieldPolicies = nil
	copy.ChosenLyrics = nil
	copy.DraftInstrumental = nil
	fields, err := reviewQQMusicCandidate(copy, c.Candidate.ID, c.Identity, c.TitleEvidence, c.ArtistEvidence, c.LyricExt, c.Lyric, c.LyricIdentity, c.LyricRights)
	if err != nil || !reflect.DeepEqual(fields.Candidate, c.Candidate) {
		return nil, errors.New("QQ Music selection or its evidence changed; review it again")
	}
	return c, nil
}

func (s *Store) SelectQQMusic(id int64, rev int, sourceHash string, draft map[string]string, candidateID int64, identity, titleEvidence, artistEvidence, lyricExt, lyric, lyricIdentity, lyricRights string) (int, error) {
	j, err := s.beginReviewModeWithReader(id, rev, draft, func(j *Job) error {
		if sourceHash != j.SourceHash {
			return errors.New("source changed; reload the review")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}

		if candidateID == 0 {
			if j.QQMusicSearch == nil || j.QQMusicSearch.Selected == nil {
				return errors.New("no QQ Music selection to discard")
			}
			j.QQMusicSearch.Selected = nil
			if j.DraftResolution != nil {
				j.DraftResolution = j.resolveTitles(s.settings.Priority, j.Shown)
			}
			if j.DraftArtistResolution != nil {
				j.DraftArtistResolution = j.resolveArtists(s.settings.Priority, j.Shown)
			}
			j.decision = "QQ Music selection discarded; no approval granted."
			return nil
		}
		fields, err := reviewQQMusicCandidate(*j, candidateID, identity, titleEvidence, artistEvidence, lyricExt, lyric, lyricIdentity, lyricRights)
		if err != nil {
			return err
		}
		if fields.Lyric != "" {
			if err = s.checkQQLyricConflict(*j); err != nil {
				return err
			}
		}
		priorityEpoch := s.settings.PriorityEpoch
		j.QQMusicSearch.Selected = &QQMusicSelection{Source: j.Source, SourceHash: j.SourceHash, ResultRevision: j.QQMusicSearch.ResultRevision, Candidate: fields.Candidate, Identity: identity, TitleEvidence: titleEvidence, ArtistEvidence: artistEvidence, LyricExt: lyricExt, Lyric: lyric, LyricIdentity: lyricIdentity, LyricRights: lyricRights, Order: slices.Clone(s.settings.Priority), PriorityEpoch: &priorityEpoch, At: time.Now().UTC()}
		if titleEvidence != "" || j.DraftResolution != nil {
			j.DraftResolution = j.resolveTitles(s.settings.Priority, j.Shown)
		}
		if artistEvidence != "" || j.DraftArtistResolution != nil {
			j.DraftArtistResolution = j.resolveArtists(s.settings.Priority, j.Shown)
		}
		j.decision = "QQ Music selection reviewed; approval and lyric rights remain separate."
		return checkRecordingObservationSize(*j)
	}, false, true, func(id int64) (Job, string, error) {
		return s.qqMusicGetWithBody(id, MaxInitialRecordBytes, MaxInitialRecordBytes)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

func (s *Store) checkQQLyricConflict(j Job) error {
	if j.FieldPolicies["LYRICS"].Locked || (j.ChosenLyrics != nil && j.ChosenLyrics.LRCLIB == nil) || j.DraftInstrumental != nil || j.Proposed.Lyrics != "" || len(j.Proposed.lyricPolicyTags()) != 0 {
		return errors.New("existing lyrics, a lock or an instrumental decision require separate review")
	}
	return s.checkQQLyricFiles(j)
}

func (s *Store) checkQQLyricFiles(j Job) error {
	for _, f := range lyricFiles(s.input, j.Source) {
		if f.Hash != "" || f.Problem != "" {
			return errors.New("source lyric files require separate review before QQ Music lyrics")
		}
	}
	return nil
}
