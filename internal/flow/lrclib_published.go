package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"time"
)

// PublishedLRCLIBPreview binds a fresh response to one approved lyric decision.
type PublishedLRCLIBPreview struct {
	Revision        int
	Evidence        LRCLIBLyricEvidence
	Status, Failure string
	Outcome         LRCLIBLyricOutcome
	ObservedAt      time.Time
	Order           []string `json:",omitempty"`
	PriorityEpoch   *uint64  `json:",omitempty"`
	Winner          string   `json:",omitempty"`
	WinnerExt       string   `json:",omitempty"`
	WinnerText      string   `json:",omitempty"`
}

func (j Job) retainedLRCLIBLyrics() *LRCLIBLyricEvidence {
	if j.Approved != nil && j.Approved.LRCLIBLyrics != nil {
		return j.Approved.LRCLIBLyrics
	}
	if j.Approved != nil && j.Approved.LyricRanking != nil {
		r := j.Approved.LyricRanking
		if r.Source == j.Source && r.SourceHash == j.SourceHash && r.Winner == "QQ Music" && r.LRCLIB != nil && r.LRCLIB.SourceHash == j.SourceHash && j.QQMusicApproval != nil && j.QQMusicApproval.Selected != nil {
			c := j.QQMusicApproval.Selected
			raw, plain, err := parseLyrics(c.LyricExt, c.Lyric)
			if err == nil && raw == j.Approved.Lyrics && plain == j.Approved.Value("LYRICS") && (c.LyricExt == ".lrc") == j.Approved.TimedLyrics {
				return r.LRCLIB.LRCLIB
			}
		}
	}
	return nil
}

func (j Job) CanRefreshLRCLIBLyrics() error {
	if err := j.canRefreshPublished(); err != nil {
		return err
	}
	if err := j.CanChooseLyrics(); err != nil {
		return err
	}
	if j.FieldPolicies["LYRICS"].Locked {
		return errors.New("lyrics are locked; unlock them before refreshing")
	}
	if j.LyricRefresh != nil {
		return errors.New("a lyric file refresh is already pending; resolve it before requesting provider lyrics")
	}
	e := j.retainedLRCLIBLyrics()
	if !e.valid() || e.Selection.Source != j.Source || e.Selection.SourceHash != j.SourceHash {
		return errors.New("the approved lyrics have no retained LRCLIB rights and identity evidence")
	}
	if j.Approved.Value("TITLE") != e.Title || j.Approved.Value("ARTIST") != e.Artist || j.Approved.Value("ALBUM") != e.Album || j.Duration != e.Duration || e.Duration <= 0 {
		return errors.New("the approved recording or its duration changed since the lyric decision")
	}
	return nil
}

func (j Job) LRCLIBLyricsRefreshable() bool { return j.CanRefreshLRCLIBLyrics() == nil }

func (s *Store) checkPublishedLRCLIB(j *Job, rev int) error {
	if j.Revision != rev {
		return errors.New("track changed; request a new lyric preview")
	}
	if err := j.CanRefreshLRCLIBLyrics(); err != nil {
		return err
	}
	if err := checkNoEditionHold(s.db, j.ID); err != nil {
		return err
	}
	return s.checkPublished(j)
}

// RetainedLRCLIBLyrics reports the rights evidence used by the refresh form.
func (j Job) RetainedLRCLIBLyrics() *LRCLIBLyricEvidence { return j.retainedLRCLIBLyrics() }

func (s *Store) saveLyricPriorityIfBody(j *Job, body string) error {
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		if err := s.checkLyricPrioritySettings(tx); err != nil {
			return err
		}
		var source, current string
		if err := tx.QueryRow("SELECT source, body FROM jobs WHERE id=?", j.ID).Scan(&source, &current); err != nil {
			return err
		}
		if source != j.Source || current != body {
			return errors.New("track changed; request a new lyric preview")
		}
		return nil
	}, j)
}

// PreviewPublishedLRCLIBLyrics explicitly fetches the previously approved record.
func (s *Store) PreviewPublishedLRCLIBLyrics(ctx context.Context, id int64, rev int) error {
	s.mu.Lock()
	j, body, err := s.getWithBody(id)
	if err == nil {
		err = s.checkPublishedLRCLIB(&j, rev)
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	evidence := *j.retainedLRCLIBLyrics()
	epoch := s.settings.PriorityEpoch
	order := slices.Clone(s.settings.Priority)
	j.PublishedLRCLIB = &PublishedLRCLIBPreview{Revision: j.Revision + 1, Evidence: evidence, Status: "incomplete", Order: order, PriorityEpoch: &epoch}
	j.Message = "LRCLIB lyric refresh requested; the approved lyrics and published copy stay unchanged."
	if err = s.saveLyricPriorityIfBody(&j, body); err != nil {
		s.mu.Unlock()
		return err
	}
	pending, expectedBody, err := s.getWithBody(id)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if pending.Revision != j.Revision || !reflect.DeepEqual(pending.PublishedLRCLIB, j.PublishedLRCLIB) {
		return errors.New("the approved lyric decision changed; request a new preview")
	}

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	checkLocked := func() (Job, string, error) {
		current, raw, e := s.getWithBody(id)
		if e != nil {
			return current, "", e
		}
		if raw != expectedBody || !reflect.DeepEqual(current.PublishedLRCLIB, j.PublishedLRCLIB) {
			return current, "", errors.New("the approved lyric decision changed; request a new preview")
		}
		if e = s.checkPublishedLRCLIB(&current, j.Revision); e != nil {
			return current, "", e
		}
		var rowSource string
		if e = s.db.QueryRow("SELECT source FROM jobs WHERE id=?", id).Scan(&rowSource); e != nil {
			return current, "", e
		}
		if rowSource != current.Source {
			return current, "", errors.New("track source changed; request a new preview")
		}
		if e = s.checkLyricPrioritySettings(s.db); e != nil {
			return current, "", e
		}
		if current.PublishedLRCLIB == nil || current.PublishedLRCLIB.Revision != current.Revision || !reflect.DeepEqual(current.PublishedLRCLIB.Evidence, evidence) || !reflect.DeepEqual(current.retainedLRCLIBLyrics(), &evidence) || current.PublishedLRCLIB.PriorityEpoch == nil || *current.PublishedLRCLIB.PriorityEpoch != s.settings.PriorityEpoch || !slices.Equal(current.PublishedLRCLIB.Order, s.settings.Priority) {
			return current, "", errors.New("the approved lyric decision changed; request a new preview")
		}
		return current, raw, nil
	}
	check := func() error { s.mu.Lock(); defer s.mu.Unlock(); _, _, e := checkLocked(); return e }
	guard := func() (func(), error) {
		s.mu.Lock()
		if _, _, e := checkLocked(); e != nil {
			s.mu.Unlock()
			return nil, e
		}
		return s.mu.Unlock, nil
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, lrclibDispatchGuardKey{}, guard)
	// The parser evaluates a review snapshot. Use the approved identity and only
	// the retained selected summary; no new search or identity authority exists.
	view := j
	view.Draft = map[string]string{"TITLE": evidence.Title, "ARTIST": evidence.Artist, "ALBUM": evidence.Album}
	view.LRCLIBSearch = &LRCLIBSearch{Results: []LRCLIBResult{evidence.Selection.Record}}
	request := &lrclibRecordRequest{job: view, selection: evidence.Selection}
	done, err := s.metadataJob(ctx)
	if err == nil {
		defer done()
		if err = check(); err == nil {
			_, _, err = s.LRCLIB.request(ctx, "", "", request)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, raw, errGet := checkLocked()
	if errGet != nil {
		return errGet
	}
	p := current.PublishedLRCLIB
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		p.Status, p.Failure = "failed", err.Error()
		if ctx.Err() == nil {
			winner, ext, value, rankErr := publishedLyricWinner(current, p)
			if rankErr == nil && winner == "QQ Music" && s.checkQQLyricFiles(current) == nil {
				p.Status, p.Winner, p.WinnerExt, p.WinnerText = "observed", winner, ext, value
			}
		}
	} else {
		p.Status, p.Outcome, p.ObservedAt = "observed", request.outcome, time.Now().UTC()
		r, old := request.record.LRCLIBResult, evidence.Selection.Record
		approved := evidence.Record
		if r.ID != approved.ID || !same(r.Title, approved.Title) || !same(r.Artist, approved.Artist) || !same(r.Album, approved.Album) || math.Abs(r.Duration-approved.Duration) > 2 || !same(r.Title, old.Title) || !same(r.Artist, old.Artist) || !same(r.Album, old.Album) || math.Abs(r.Duration-old.Duration) > 2 || !same(r.Title, evidence.Title) || !same(r.Artist, evidence.Artist) || !same(r.Album, evidence.Album) || math.Abs(r.Duration-evidence.Duration) > 2 || r.Instrumental {
			p.Status, p.Failure = "conflict", "The provider record no longer matches the approved recording, edition or duration."
		} else if p.Winner, p.WinnerExt, p.WinnerText, err = publishedLyricWinner(current, p); err != nil {
			p.Status, p.Failure = "conflict", err.Error()
		} else if p.Winner == "QQ Music" {
			if err = s.checkQQLyricFiles(current); err != nil {
				p.Status, p.Failure = "conflict", err.Error()
			}
		}
	}
	p.Revision = current.Revision + 1
	current.Message = "LRCLIB lyric refresh " + p.Status + "; the approved lyrics and published copy stay unchanged."
	if err = checkRecordingObservationSize(current); err != nil {
		return err
	}
	return s.saveLyricPriorityIfBody(&current, raw)
}

func publishedLyricWinner(j Job, p *PublishedLRCLIBPreview) (string, string, string, error) {
	source, ext, value := "LRCLIB", ".txt", p.Outcome.Plain
	if p.Outcome.Timed != "" {
		ext, value = ".lrc", p.Outcome.Timed
	}
	if j.QQMusicApproval != nil && j.QQMusicApproval.Selected != nil && j.QQMusicApproval.Selected.Lyric != "" {
		view := j
		view.Approved = nil
		view.QQMusicSearch = j.QQMusicApproval
		qq, err := view.checkedQQMusicSelection()
		if err != nil || qq == nil {
			return "", "", "", errors.New("retained QQ Music lyric evidence is invalid; review it before refreshing")
		}
		if value == "" || (qq.LyricExt == ".lrc" && ext != ".lrc") || (qq.LyricExt == ext && slices.Index(p.Order, "QQ Music") < slices.Index(p.Order, "LRCLIB")) {
			source, ext, value = "QQ Music", qq.LyricExt, qq.Lyric
		}
	}
	if value == "" {
		return "", "", "", errors.New("no eligible lyrics are available")
	}
	return source, ext, value, nil
}

// ApplyPublishedLRCLIBLyrics separately approves one exact preview and queues replacement.
func (s *Store) ApplyPublishedLRCLIBLyrics(id int64, rev int, ext string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm the chosen lyrics and replacement")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if err = s.checkPublishedLRCLIB(&j, rev); err != nil {
		return err
	}
	p := j.PublishedLRCLIB
	if p == nil || p.Revision != j.Revision || p.Status != "observed" || !reflect.DeepEqual(&p.Evidence, j.retainedLRCLIBLyrics()) || p.PriorityEpoch == nil || *p.PriorityEpoch != s.settings.PriorityEpoch || !slices.Equal(p.Order, s.settings.Priority) {
		return errors.New("the lyric preview is no longer current; request it again")
	}
	winner, winnerExt, value, err := publishedLyricWinner(j, p)
	if err != nil || winner != p.Winner || winnerExt != p.WinnerExt || value != p.WinnerText || ext != winnerExt {
		return errors.New("the ranked lyric choice changed; request a new preview")
	}
	if winner == "QQ Music" {
		if err = s.checkQQLyricFiles(j); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	evidence := p.Evidence
	evidence.Record, evidence.ObservedAt = p.Outcome.Record, p.ObservedAt
	evidence.ResponseSHA256, evidence.ChosenAt = p.Outcome.ResponseSHA256, now
	choice := &LyricChoice{LyricFile: LyricFile{Path: fmt.Sprintf("LRCLIB record %d", evidence.Selection.Record.ID), Ext: ext, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(value))), Text: value}, SourceHash: j.SourceHash, At: now, LRCLIB: &evidence}
	if winner == "QQ Music" {
		choice = &LyricChoice{LyricFile: LyricFile{Path: "QQ Music", Ext: ext, Text: value}, SourceHash: j.SourceHash, At: now}
	}
	m := *j.Approved
	m.Tags = maps.Clone(m.Tags)
	if err = choice.apply(&m); err != nil {
		return err
	}
	lr := choice
	if winner == "QQ Music" {
		lrExt, lrText := ".txt", p.Outcome.Plain
		if p.Outcome.Timed != "" {
			lrExt, lrText = ".lrc", p.Outcome.Timed
		}
		if lrText != "" {
			lr = &LyricChoice{LyricFile: LyricFile{Path: fmt.Sprintf("LRCLIB record %d", evidence.Selection.Record.ID), Ext: lrExt, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(lrText))), Text: lrText}, SourceHash: j.SourceHash, At: now, LRCLIB: &evidence}
		} else if j.Approved.LyricRanking != nil && j.Approved.LyricRanking.LRCLIB != nil {
			lr = j.Approved.LyricRanking.LRCLIB
		} else {
			lr = &LyricChoice{LyricFile: LyricFile{Path: fmt.Sprintf("LRCLIB record %d", p.Evidence.Selection.Record.ID), Text: j.Approved.Lyrics}, SourceHash: j.SourceHash, LRCLIB: &p.Evidence}
			if j.Approved.TimedLyrics {
				lr.Ext = ".lrc"
			} else {
				lr.Ext = ".txt"
			}
		}
	}
	ranking := &LyricRanking{Source: j.Source, SourceHash: j.SourceHash, Winner: winner, Order: slices.Clone(p.Order), PriorityEpoch: *p.PriorityEpoch, LRCLIB: lr, ResponseSHA256: p.Outcome.ResponseSHA256, LRCLIBRetrievalStatus: p.Status, LRCLIBRetrievalFailure: p.Failure}
	if p.Failure != "" {
		ranking.LRCLIBRetrievalStatus = "failed"
	}
	if prior := j.Approved.LyricRanking; prior != nil {
		ranking.LRCLIBSearchStatus, ranking.LRCLIBSearchFailure = prior.LRCLIBSearchStatus, prior.LRCLIBSearchFailure
	}
	m.LyricRanking = ranking
	unchanged := m.Lyrics == j.Approved.Lyrics && m.TimedLyrics == j.Approved.TimedLyrics && m.Value("LYRICS") == j.Approved.Value("LYRICS")
	if err = m.Validate(); err != nil {
		return err
	}
	if winner == "LRCLIB" {
		j.ChosenLyrics = choice
	}
	j.Approved, j.LyricRefresh, j.PublishedLRCLIB = &m, nil, nil
	if unchanged {
		j.Message = winner + " lyric source and evidence updated; the published text is unchanged."
	} else {
		j.queue()
		j.Warning = m.Warnings()
		j.Message = winner + " lyric priority refresh approved and queued. The published copy stays until replacement validation."
	}
	return s.saveLyricPriorityIfBody(&j, body)
}
