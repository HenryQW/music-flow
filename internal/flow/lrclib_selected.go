package flow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// LRCLIBLyricPreview records permission for exactly one selected record.
type LRCLIBLyricPreview struct {
	Selection            LRCLIBLyricSelection
	Basis                string
	Title, Artist, Album string
	Duration             float64
	PermittedAt          time.Time
	ObservedAt           time.Time
	Status, Failure      string
	Outcome              LRCLIBLyricOutcome
}

// LRCLIBLyricEvidence remains with approved metadata through later rebuilds.
type LRCLIBLyricEvidence struct {
	Selection                         LRCLIBLyricSelection
	Record                            LRCLIBResult
	ResponseSHA256                    string
	Basis, IdentityNote               string
	Title, Artist, Album              string
	Duration                          float64
	PermittedAt, ObservedAt, ChosenAt time.Time
}

func (p *LRCLIBLyricPreview) UnmarshalJSON(raw []byte) error {
	type wire LRCLIBLyricPreview
	var v wire
	if err := readSavedLRCLIB(raw, []string{"Selection", "Basis", "Title", "Artist", "Album", "Duration", "PermittedAt", "ObservedAt", "Status", "Failure", "Outcome"}, "", &v); err != nil {
		return err
	}
	*p = LRCLIBLyricPreview(v)
	return nil
}

func (e *LRCLIBLyricEvidence) UnmarshalJSON(raw []byte) error {
	type wire LRCLIBLyricEvidence
	var v wire
	if err := readSavedLRCLIB(raw, []string{"Selection", "Record", "ResponseSHA256", "Basis", "IdentityNote", "Title", "Artist", "Album", "Duration", "PermittedAt", "ObservedAt", "ChosenAt"}, "", &v); err != nil {
		return err
	}
	*e = LRCLIBLyricEvidence(v)
	return nil
}

func (sel *LRCLIBLyricSelection) UnmarshalJSON(raw []byte) error {
	type wire LRCLIBLyricSelection
	var v wire
	if err := readSavedLRCLIB(raw, []string{"Source", "SourceHash", "Record", "SearchTitle", "SearchArtist", "SearchAt", "SearchRevision"}, "", &v); err != nil {
		return err
	}
	*sel = LRCLIBLyricSelection(v)
	return nil
}

func (out *LRCLIBLyricOutcome) UnmarshalJSON(raw []byte) error {
	type wire LRCLIBLyricOutcome
	var v wire
	if err := readSavedLRCLIB(raw, []string{"Selection", "Record", "Status", "Reasons", "Plain", "Timed", "ResponseSHA256"}, "Reasons", &v); err != nil {
		return err
	}
	*out = LRCLIBLyricOutcome(v)
	return nil
}

func (e *LRCLIBLyricEvidence) valid() bool {
	if e == nil || strings.TrimSpace(e.Basis) == "" || strings.TrimSpace(e.IdentityNote) == "" || e.Selection.Record.ID <= 0 || e.Selection.Source == "" || e.Selection.SourceHash == "" || e.PermittedAt.IsZero() || e.ObservedAt.IsZero() || e.ChosenAt.IsZero() {
		return false
	}
	hash, err := hex.DecodeString(e.ResponseSHA256)
	return err == nil && len(hash) == sha256.Size
}

func (s *Store) RetrieveLRCLIBLyrics(ctx context.Context, id int64, rev int, sourceHash string, recordID int64, basis string, consent bool) (int, error) {
	basis = strings.TrimSpace(basis)
	if !consent || len(basis) > 2000 || basis == "" || !text(basis) {
		return rev, errors.New("confirm rights for retrieval, retention, embedding and publication, and give the basis for this record")
	}
	var sel LRCLIBLyricSelection
	j, err := s.beginReviewExact(id, rev, nil, func(j *Job) error {
		if j.Approved != nil || j.SourceHash != sourceHash {
			return errors.New("LRCLIB lyrics need the current unapproved source")
		}
		if err := j.CanChooseLyrics(); err != nil {
			return err
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := checkNoEditionHold(s.db, id); err != nil {
			return err
		}
		var err error
		sel, err = selectLRCLIBRecord(*j, recordID)
		if err != nil {
			return err
		}
		j.LRCLIBLyrics = &LRCLIBLyricPreview{Selection: sel, Basis: basis, Title: j.Shown("TITLE"), Artist: j.Shown("ARTIST"), Album: j.Shown("ALBUM"), Duration: j.Duration, PermittedAt: time.Now().UTC(), Status: "incomplete"}
		j.decision = "LRCLIB lyric retrieval permitted for one selected record; review remains unapproved."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	rev = j.Revision
	s.mu.Lock()
	pending, raw, err := s.getWithBody(id)
	s.mu.Unlock()
	if err != nil {
		return rev, err
	}
	if pending.Revision != rev || !reflect.DeepEqual(pending.LRCLIBLyrics, j.LRCLIBLyrics) {
		return rev, errors.New("the lyric permission changed; retrieve the record again")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	checkLocked := func() (Job, error) {
		current, err := s.current(id, j)
		if err != nil {
			return current, err
		}
		current, body, err := s.getWithBody(id)
		if err != nil {
			return current, err
		}
		if body != raw || current.Approved != nil || current.Source != j.Source || current.LRCLIBLyrics == nil || !reflect.DeepEqual(current.LRCLIBLyrics, j.LRCLIBLyrics) || current.Shown("TITLE") != j.LRCLIBLyrics.Title || current.Shown("ARTIST") != j.LRCLIBLyrics.Artist || current.Shown("ALBUM") != j.LRCLIBLyrics.Album || current.Duration != j.LRCLIBLyrics.Duration {
			return current, errors.New("the lyric permission changed; retrieve the record again")
		}
		if err = checkLRCLIBSelection(current, sel); err != nil {
			return current, err
		}
		if err = checkNoEditionHold(s.db, id); err != nil {
			return current, err
		}
		return current, s.checkTitleSource(current)
	}
	check := func() error { s.mu.Lock(); defer s.mu.Unlock(); _, err := checkLocked(); return err }
	guard := func() (func(), error) {
		s.mu.Lock()
		if _, err := checkLocked(); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		return s.mu.Unlock, nil
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, lrclibDispatchGuardKey{}, guard)
	done, err := s.metadataJob(ctx)
	request := &lrclibRecordRequest{job: j, selection: sel}
	var observed time.Time
	if err == nil {
		defer done()
		if err = check(); err == nil {
			_, observed, err = s.LRCLIB.request(ctx, "", "", request)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := checkLocked()
	if e != nil {
		return rev, e
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		current.LRCLIBLyrics.Status = "failed"
		current.LRCLIBLyrics.Failure = err.Error()
	} else {
		current.LRCLIBLyrics.Status = "observed"
		current.LRCLIBLyrics.ObservedAt = observed
		current.LRCLIBLyrics.Outcome = request.outcome
	}
	current.decision = "LRCLIB lyric retrieval: " + current.LRCLIBLyrics.Status + "; no lyrics approved."
	if e = checkRecordingObservationSize(current); e != nil {
		return rev, e
	}
	if e = s.saveIfBody(&current, raw); e != nil {
		return rev, e
	}
	return current.Revision, nil
}

// ChooseLRCLIBLyrics saves an explicit identity decision as an unapproved choice.
func (s *Store) ChooseLRCLIBLyrics(id int64, rev int, sourceHash, ext, identityNote string, matches, replace bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.SourceHash != sourceHash || j.Approved != nil {
		return errors.New("review changed; inspect the record again")
	}
	if err = j.CanChooseLyrics(); err != nil {
		return err
	}
	if j.FieldPolicies["LYRICS"].Locked {
		return errors.New("lyrics are locked; unlock them before choosing provider lyrics")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = checkNoEditionHold(s.db, id); err != nil {
		return err
	}
	p := j.LRCLIBLyrics
	if p == nil || p.Status != "observed" || checkLRCLIBSelection(j, p.Selection) != nil {
		return errors.New("select and retrieve the current record again")
	}
	if p.Outcome.Selection != p.Selection || p.ObservedAt.IsZero() || p.PermittedAt.IsZero() || strings.TrimSpace(p.Basis) == "" {
		return errors.New("saved lyric permission or record evidence is incomplete; retrieve again")
	}
	if p.Title != j.Shown("TITLE") || p.Artist != j.Shown("ARTIST") || p.Album != j.Shown("ALBUM") || p.Duration != j.Duration {
		return errors.New("the review identity changed; retrieve the selected record again")
	}
	identityNote = strings.TrimSpace(identityNote)
	if !matches || identityNote == "" || len(identityNote) > 2000 || !text(identityNote) {
		return errors.New("confirm this recording and provide identity evidence")
	}
	var value string
	switch ext {
	case ".txt":
		value = p.Outcome.Plain
	case ".lrc":
		value = p.Outcome.Timed
	default:
		return errors.New("choose plain or timed lyrics")
	}
	if value == "" {
		return errors.New("the selected record has no usable lyrics of that type")
	}
	if p.Outcome.Status != "candidate" && p.Outcome.Status != "review" {
		return errors.New("the provider observation does not contain selectable lyrics")
	}
	files := lyricFiles(s.input, j.Source)
	competing := j.Competing(files, ext)
	if j.ChosenLyrics != nil {
		competing = append(competing, "the previously chosen lyrics")
	}
	if len(competing) > 0 && !replace {
		return fmt.Errorf("confirm replacement of %s", strings.Join(competing, " and "))
	}
	now := time.Now().UTC()
	evidence := &LRCLIBLyricEvidence{Selection: p.Selection, Record: p.Outcome.Record, ResponseSHA256: p.Outcome.ResponseSHA256, Basis: p.Basis, IdentityNote: identityNote, Title: j.Shown("TITLE"), Artist: j.Shown("ARTIST"), Album: j.Shown("ALBUM"), Duration: j.Duration, PermittedAt: p.PermittedAt, ObservedAt: p.ObservedAt, ChosenAt: now}
	if !evidence.valid() {
		return errors.New("saved lyric evidence is incomplete; retrieve again")
	}
	j.ChosenLyrics = &LyricChoice{LyricFile: LyricFile{Path: fmt.Sprintf("LRCLIB record %d", p.Selection.Record.ID), Ext: ext, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(value))), Text: value}, SourceHash: j.SourceHash, At: now, Replaced: competing, LRCLIB: evidence}
	j.Message = "LRCLIB lyrics chosen for this recording; final approval is still required."
	return s.save(&j)
}
