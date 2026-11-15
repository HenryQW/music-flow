package flow

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

// InstrumentalDecision is explicit evidence, not a lyric lookup result. A
// draft remains separate until approval. Its source stays exact through same-identity
// upgrades and links; it is not rewritten as evidence for the newer bytes.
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

// SetInstrumentalDraft saves or discards an unapproved identity decision with the
// current review edits. All checks precede the single job and History save.
func (s *Store) SetInstrumentalDraft(id int64, rev int, sourceHash string, draft map[string]string, save bool, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("instrumental draft consent is required; confirm this separate draft action")
	}
	note = strings.TrimSpace(note)
	if save && (note == "" || len(note) > 2000) {
		return errors.New("instrumental draft evidence must contain 1 to 2000 bytes")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev || j.SourceHash != sourceHash {
		return errors.New("review changed; reload before changing the instrumental draft")
	}
	if !j.CanLookup() {
		return errors.New("an instrumental draft needs a first approval or an explicitly different identity review with no pending work")
	}
	if save && j.DraftInstrumental != nil {
		return errors.New("discard the instrumental draft explicitly before saving a replacement")
	}
	if !save && j.DraftInstrumental == nil {
		return errors.New("no instrumental draft exists to discard")
	}
	if save && (hasInstrumentalLyrics(j.Proposed) || (j.ChosenLyrics != nil && j.ChosenLyrics.Text != "")) {
		return errors.New("imported or selected lyrics exist; an instrumental draft cannot remove or change them")
	}
	if e = j.setDraft(draft); e != nil {
		return e
	}
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it before changing the instrumental draft")
	}
	j.DraftInstrumental = nil
	j.decision = "Instrumental draft discarded. Review edits saved unapproved; no files changed or work queued."
	if save {
		j.DraftInstrumental = &InstrumentalDecision{Source: j.Source, SourceHash: h, Note: note, At: time.Now().UTC()}
		j.decision = "Instrumental draft saved with separate evidence and consent. Review edits saved unapproved; no files changed or work queued."
	}
	return s.save(&j)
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
