package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// WithdrawConflictingInstrumental removes only a conflicting earlier decision
// and the stale lyric refresh. Policy confirmation and source approval stay separate.
func (s *Store) WithdrawConflictingInstrumental(id int64, rev int, token string, consent bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !consent {
		return errors.New("separate instrumental withdrawal consent is required; no lyric policy or source approval is granted")
	}
	p, raw, e := s.lyricPolicyPreview(id)
	if e != nil {
		return e
	}
	if p.Job.Revision != rev || token == "" || token != p.Token {
		return errors.New("track or preview changed; reload the lyric policy preview before withdrawal")
	}
	if p.WithdrawalBlocked != "" {
		return errors.New(p.WithdrawalBlocked)
	}
	var body map[string]json.RawMessage
	if e = json.Unmarshal([]byte(raw), &body); e != nil {
		return e
	}
	at := time.Now().UTC()
	// Strings retain the exact stored bytes, including unknown decision fields.
	evidence, e := json.Marshal(struct {
		PreActionJob, PreviousInstrumental, Scope       string
		Source, SourceHash, ApprovedSourceHash, Preview string
		LinkCancellationConsequence                     string
		Consent                                         bool
		At                                              time.Time
	}{
		PreActionJob: raw, PreviousInstrumental: string(body["Instrumental"]),
		Scope:  "Earlier saved instrumental decision only; no lyric policy, current-source approval or identity decision",
		Source: p.Job.Source, SourceHash: p.Job.SourceHash, ApprovedSourceHash: p.Job.ApprovedSourceHash, Preview: p.Token,
		LinkCancellationConsequence: p.LinkCancellationConsequence, Consent: true, At: at,
	})
	if e != nil {
		return e
	}
	// Recheck current bytes before writing. Other filesystem writers must stop.
	if e = s.checkLyricPolicySource(p.Job); e != nil {
		return e
	}
	return s.update(func(tx *sql.Tx) error {
		if e := checkNoEditionHold(tx, id); e != nil {
			return e
		}
		var updated string
		if e := tx.QueryRow("SELECT json_set(json_remove(body, '$.Instrumental', '$.LyricRefresh'), '$.Revision', ?) FROM jobs WHERE id=? AND body=?", p.Job.Revision+1, id, raw).Scan(&updated); e != nil {
			return e
		}
		if e := checkNativeEditionSize(tx, id, updated); e != nil {
			return e
		}
		if _, e := tx.Exec("INSERT INTO instrumental_withdrawals(job, revision, at, body) VALUES(?, ?, ?, ?)", id, rev, at.Format(time.RFC3339Nano), string(evidence)); e != nil {
			return e
		}
		p.Job.Revision++
		if _, e := tx.Exec("UPDATE jobs SET body=? WHERE id=?", updated, id); e != nil {
			return e
		}
		p.Job.decision = "Conflicting earlier instrumental decision withdrawn with separate consent. Exact pre-action record and old evidence retained; stale lyric refresh cleared. Lyric policy remains blocked until separate confirmation. Current-source approval, identity and review stay unchanged. No files changed or work queued."
		if p.Job.Replaces != 0 {
			p.Job.decision += " Any remaining source-link cancellation window is now closed."
		}
		return record(tx, &p.Job)
	})
}
