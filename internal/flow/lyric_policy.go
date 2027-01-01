package flow

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// LyricPolicyTag shows every saved content value and decision, not a new
// canonical lyric selection. Values retain their exact order and empty entries.
type LyricPolicyTag struct {
	Key, Designated, Reason, VerificationStatus string
	Values                                      []string
	Present                                     bool
	Verified                                    *Verification
}

func (m Metadata) lyricPolicyTags() []LyricPolicyTag {
	keys := map[string]bool{}
	for k := range m.Tags {
		keys[k] = true
	}
	for k := range m.Designated {
		keys[k] = true
	}
	for k := range m.Verified {
		keys[k] = true
	}
	var out []LyricPolicyTag
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if !lyricContentKey(k) {
			continue
		}
		values, present := m.Tags[k]
		t := LyricPolicyTag{Key: k, Values: values, Present: present, Designated: m.Designated[k]}
		if v, ok := m.Verified[k]; ok {
			t.Verified = &v
			t.VerificationStatus = "Full: exact saved values"
			if !present {
				t.VerificationStatus = "Decision only: no saved tag"
			} else if !slices.Equal(values, v.Values) {
				t.VerificationStatus = "Stale: values differ from the saved tag"
			}
		}
		var reasons []string
		if t.Designated != "" {
			reasons = append(reasons, "Saved identifier/uncertain designation conflicts with lyric content")
		}
		if t.Verified != nil {
			reasons = append(reasons, "Saved identifier verification conflicts with lyric content")
		}
		n := normalized(k)
		if !m.LyricContentProtected && (strings.HasSuffix(n, "ID") || strings.HasSuffix(n, "FINGERPRINT")) {
			reasons = append(reasons, "The older suffix policy could omit this lyric content")
		}
		t.Reason = strings.Join(reasons, "; ")
		out = append(out, t)
	}
	return out
}

// LyricPolicyConflict is also the independent reason for archiving an unused
// journal. It never establishes that the staged bytes have the required lyrics.
func (j Job) LyricPolicyConflict() string {
	if j.Approved != nil {
		if e := j.Approved.checkLyricContent(); e != nil {
			return e.Error()
		}
	}
	return ""
}

type LyricPolicyPreview struct {
	Job                                       Job
	Tags                                      []LyricPolicyTag
	Outputs                                   []OutputCheck
	Token, Blocked, Sidecar, SidecarExtension string
	LinkCancellationConsequence               string
	WithdrawalBlocked                         string
}

// These checks are shared by policy confirmation and the separate withdrawal.
// Neither action grants approval of the current source.
func (s *Store) checkLyricPolicySource(j Job) error {
	if j.Pending != nil {
		return errors.New("an active publication journal blocks lyric policy confirmation; check the separate archive action first")
	}
	if j.State == "queued" || j.State == "active" || j.State == "replaced" || j.ReplacedBy != 0 {
		return errors.New("lyric policy confirmation needs no queued or active work and no replaced track")
	}
	// Current scanned bytes must match. A missing or different
	// ApprovedSourceHash grants no approval.
	if j.Approved == nil || j.SourceHash == "" {
		return errors.New("lyric policy confirmation needs an earlier saved approval and a current scanned source version")
	}
	if j.LyricPolicyConflict() == "" {
		return errors.New("the saved approval has no lyric policy conflict")
	}
	if e := checkHash(s.input, j.Source, j.SourceHash, "current scanned source changed or is missing"); e != nil {
		return e
	}
	return checkOwned(s.output, j.Owned)
}

func (s *Store) lyricPolicyPreview(id int64) (LyricPolicyPreview, string, error) {
	var raw string
	p := LyricPolicyPreview{}
	if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); e != nil {
		return p, raw, e
	}
	var e error
	if p.Job, e = decodeJob(id, raw); e != nil {
		return p, raw, e
	}
	// The digest identifies the exact preview, including fields unknown to
	// this version. It is not evidence of file integrity or consent.
	p.Token = fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	if p.Job.Approved != nil {
		p.Tags = p.Job.Approved.lyricPolicyTags()
		p.Sidecar, p.SidecarExtension = p.Job.Approved.LyricSidecar()
	}
	if p.Job.Replaces != 0 {
		p.LinkCancellationConsequence = "Confirmation is a later decision and closes any remaining source-link cancellation window. Preview alone does not change cancellation eligibility."
	}
	p.Outputs = observe(s.output, p.Job.Owned)
	if e := checkNoEditionHold(s.db, id); e != nil {
		p.Blocked, p.WithdrawalBlocked = e.Error(), e.Error()
	} else if e := s.checkLyricPolicySource(p.Job); e != nil {
		p.Blocked, p.WithdrawalBlocked = e.Error(), e.Error()
	} else if p.Job.InstrumentalLyricConflict() {
		p.Blocked = "a saved instrumental decision conflicts with lyric policy confirmation; use the separate audited withdrawal first"
	} else {
		p.WithdrawalBlocked = "withdrawal needs a saved instrumental decision that conflicts with saved lyric content and its lyric policy"
	}
	return p, raw, nil
}

// PreviewLyricPolicy is read-only. Confirmation repeats source and output checks.
func (s *Store) PreviewLyricPolicy(id int64) (LyricPolicyPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, _, e := s.lyricPolicyPreview(id)
	return p, e
}

// ConfirmLyricPolicy changes only the policy and conflicting decisions. Raw
// objects preserve unknown fields. Previous decisions and consent are durable
// outside the job so later ordinary saves cannot remove this evidence.
func (s *Store) ConfirmLyricPolicy(id int64, rev int, token string, consent bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !consent {
		return errors.New("confirm lyric policy consent to preserve all displayed saved content in future validated copies")
	}
	p, raw, e := s.lyricPolicyPreview(id)
	if e != nil {
		return e
	}
	if p.Job.Revision != rev || token == "" || token != p.Token {
		return errors.New("track or preview changed; reload the lyric policy preview before confirming")
	}
	if p.Blocked != "" {
		return errors.New(p.Blocked)
	}
	var body, approved map[string]json.RawMessage
	if e = json.Unmarshal([]byte(raw), &body); e != nil {
		return e
	}
	if e = json.Unmarshal(body["Approved"], &approved); e != nil {
		return e
	}
	previous := map[string]map[string]json.RawMessage{}
	for _, field := range []string{"Designated", "Verified"} {
		if len(approved[field]) == 0 {
			continue
		}
		var decisions map[string]json.RawMessage
		if e = json.Unmarshal(approved[field], &decisions); e != nil {
			return e
		}
		removed := map[string]json.RawMessage{}
		for key, value := range decisions {
			if lyricContentKey(key) && (field == "Verified" || p.Job.Approved.Designated[key] != "") {
				removed[key] = value
				delete(decisions, key)
			}
		}
		if len(removed) != 0 {
			previous[field] = removed
			approved[field], e = json.Marshal(decisions)
			if e != nil {
				return e
			}
		}
	}
	approved["LyricContentProtected"] = json.RawMessage("true")
	changed, e := json.Marshal(approved)
	if e != nil {
		return e
	}
	// A string keeps the pre-action record byte-exact through serialization.
	evidence, e := json.Marshal(struct {
		Source, SourceHash, ApprovedSourceHash, Preview  string
		Scope, PreActionJob, LinkCancellationConsequence string
		Consent                                          bool
		PreviousProtected                                bool
		Tags                                             []LyricPolicyTag
		Previous                                         map[string]map[string]json.RawMessage
	}{
		Source: p.Job.Source, SourceHash: p.Job.SourceHash, ApprovedSourceHash: p.Job.ApprovedSourceHash, Preview: p.Token,
		Scope: "Saved Approved snapshot only; no current-source approval or identity decision", PreActionJob: raw,
		LinkCancellationConsequence: p.LinkCancellationConsequence, Consent: true,
		PreviousProtected: p.Job.Approved.LyricContentProtected, Tags: p.Tags, Previous: previous,
	})
	if e != nil {
		return e
	}
	// Check actual bytes again immediately before the transaction. External
	// writers must still be stopped; the application cannot lock them out.
	if e = s.checkLyricPolicySource(p.Job); e != nil {
		return e
	}
	return s.update(func(tx *sql.Tx) error {
		if e := checkNoEditionHold(tx, id); e != nil {
			return e
		}
		var updated string
		if e := tx.QueryRow("SELECT json_set(body, '$.Approved', json(?), '$.Revision', ?) FROM jobs WHERE id=? AND body=?", string(changed), p.Job.Revision+1, id, raw).Scan(&updated); e != nil {
			return e
		}
		if e := checkNativeEditionSize(tx, id, updated); e != nil {
			return e
		}
		if _, e := tx.Exec("INSERT INTO lyric_policy_confirmations(job, revision, at, body) VALUES(?, ?, ?, ?)", id, rev, time.Now().UTC().Format(time.RFC3339Nano), string(evidence)); e != nil {
			return e
		}
		p.Job.Revision++
		if _, e := tx.Exec("UPDATE jobs SET body=? WHERE id=?", updated, id); e != nil {
			return e
		}
		p.Job.decision = "Lyric content policy explicitly confirmed for the earlier saved approval only. Current-source approval, identity and review stay unchanged. Pre-action record, previous conflicting decisions and consent retained. No files changed or work queued; source approval and retry or rebuild remain separate."
		if p.Job.Replaces != 0 {
			p.Job.decision += " Any remaining source-link cancellation window is now closed."
		}
		return record(tx, &p.Job)
	})
}
