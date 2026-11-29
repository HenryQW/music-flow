package flow

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

// InstrumentalDecision is explicit evidence, not a lyric lookup result. Its
// source stays exact through same-identity upgrades and links.
type InstrumentalDecision struct {
	Source, SourceHash, Note string
	At                       time.Time
}

// lyricContentKey recognizes content, not LYRICIST credits. A colon suffix
// is a description, even when it says ID or FINGERPRINT.
func lyricContentKey(key string) bool {
	name, _, _ := strings.Cut(key, ":")
	switch normalized(name) {
	case "LYRICS", "SYNCEDLYRICS", "UNSYNCEDLYRICS", "SYNCHRONIZEDLYRICS", "UNSYNCHRONIZEDLYRICS", "USLT", "SYLT":
		return true
	}
	return false
}

func hasInstrumentalLyrics(m Metadata) bool {
	if m.Lyrics != "" {
		return true
	}
	for key, values := range m.Tags {
		if lyricContentKey(key) {
			for _, value := range values {
				if value != "" {
					return true
				}
			}
		}
	}
	return false
}

// DiscardInstrumentalDraft removes an unresolved decision saved by earlier versions.
func (s *Store) DiscardInstrumentalDraft(id int64, rev int, sourceHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if j.ID != id || j.State != "review" || j.Pending != nil || j.Revision != rev || sourceHash == "" || j.SourceHash != sourceHash {
		return errors.New("review changed; reload before discarding the instrumental draft")
	}
	if j.DraftInstrumental == nil {
		return errors.New("no instrumental draft exists to discard")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	// Patch the stored record so even unmodeled fields in earlier approvals survive.
	return s.update(func(tx *sql.Tx) error {
		if err := checkNoEditionHold(tx, id); err != nil {
			return err
		}
		var updated string
		err := tx.QueryRow(`UPDATE jobs SET body=json_set(json_remove(body, '$.DraftInstrumental', '$.InitialReview'), '$.Revision', ?)
			WHERE id=? AND source=? AND body=? RETURNING body`, rev+1, id, j.Source, body).Scan(&updated)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("review changed; reload before discarding the instrumental draft")
		}
		if err != nil {
			return err
		}
		saved, err := decodeJob(id, updated)
		if err != nil {
			return err
		}
		if saved.DraftInstrumental != nil || saved.InitialReview != nil || saved.Revision != rev+1 {
			return errors.New("ambiguous saved review fields prevent discarding the instrumental draft")
		}
		if err := checkNativeEditionSize(tx, id, updated); err != nil {
			return err
		}
		saved.decision = "Unapproved instrumental draft discarded."
		return record(tx, &saved)
	})
}

// InstrumentalLyricConflict requires actual saved content, not verification-only
// evidence. Only this conflict can use the audited policy-page withdrawal.
func (j Job) InstrumentalLyricConflict() bool {
	return j.Instrumental != nil && j.Approved != nil && j.LyricPolicyConflict() != "" && hasInstrumentalLyrics(*j.Approved)
}

// CanSetInstrumental checks the saved state for verification or withdrawal.
// Both actions need a published copy and approval of the current source.
func (j Job) CanSetInstrumental() error {
	if j.InstrumentalLyricConflict() {
		return errors.New("saved instrumental evidence conflicts with the lyric policy; use the separate audited withdrawal on the Lyric content policy page")
	}
	switch {
	case j.State != "published" || j.Pending != nil:
		return errors.New("instrumental status needs a published track with no queued or active work or pending publication journal")
	case j.Approved == nil || j.ApprovedSourceHash != j.SourceHash:
		return errors.New("the current source has no saved approval; scan and review it first")
	case len(j.Owned) == 0:
		return errors.New("instrumental status needs owned published output to check")
	}
	if j.Instrumental == nil {
		if hasInstrumentalLyrics(*j.Approved) {
			return errors.New("approved outgoing lyrics exist; instrumental verification cannot remove or change them")
		}
		for _, f := range j.Owned {
			if ext := filepath.Ext(f.Path); ext == ".lrc" || ext == ".txt" {
				return errors.New("an owned lyric file exists; instrumental verification cannot remove or change it")
			}
		}
	}
	return nil
}

// SetInstrumental saves only a consented status decision and its History event.
// Failed checks must not hold, queue or otherwise change the job or its files.
func (s *Store) SetInstrumental(id int64, rev int, verified bool, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm the instrumental status change; nothing is inferred from missing lyrics")
	}
	note = strings.TrimSpace(note)
	if verified && (note == "" || len(note) > 2000) {
		return errors.New("record instrumental evidence for this recording (1 to 2000 bytes)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; reload before changing instrumental status")
	}
	if e = j.CanSetInstrumental(); e != nil {
		return e
	}
	if verified == (j.Instrumental != nil) {
		return errors.New("instrumental status is already set; reload before continuing")
	}
	if e = checkOwned(s.output, j.Owned); e != nil {
		return e
	}
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it before changing instrumental status")
	}
	j.Instrumental = nil
	j.decision = "Instrumental verification withdrawn. Status is unknown; no media changed or work queued. Saved lyric refresh preview cleared."
	if verified {
		j.Instrumental = &InstrumentalDecision{Source: j.Source, SourceHash: h, Note: note, At: time.Now().UTC()}
		j.decision = "Instrumental status explicitly verified with written evidence and consent. No media changed or work queued. Saved lyric refresh preview cleared."
	}
	// A lyric preview is not revision-bound. Clear it on both transitions so
	// withdrawal cannot make an earlier preview actionable again.
	j.LyricRefresh = nil
	return s.save(&j)
}
