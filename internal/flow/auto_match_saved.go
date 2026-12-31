package flow

import (
	"encoding/json"
	"slices"
	"time"
)

// A search can end without a match and give candidates. These stay as a match
// does, see earlier: while a new search fails, and while the file has other
// content. AutoMatchResult.Saved holds them in a row with the status "retry".

// savedLists is the number of file contents whose candidates a row keeps.
const savedLists = 3

// named gives a result of an earlier version of the app the inputs of its search.
func (r AutoMatchResult) named(j Job, token string) AutoMatchResult {
	if r.Inputs == "" && token == autoMatchToken(j) {
		r.SourceHash, r.MatchingToken, r.Inputs = j.SourceHash, token, autoMatchInputs(j)
	}
	return r
}

// replaces reports a list that stays when a failed search gave the list r for the
// same inputs. A finished search read all answers, a failed one only a part.
func (v AutoMatchResult) replaces(r AutoMatchResult) bool {
	return v.Status == "exhausted" || len(v.Candidates) > len(r.Candidates)
}

// lists returns the saved candidates of a row, the newest first, with one list
// for the same inputs.
func (r AutoMatchResult) lists() []AutoMatchResult {
	saved := r.Saved
	r.Saved, r.Changed = nil, false
	if r.Inputs == "" || r.Status != "exhausted" && (r.Status != "retry" || len(r.Candidates) == 0) {
		return saved
	}
	same := func(v AutoMatchResult) bool { return v.Inputs == r.Inputs }
	if i := slices.IndexFunc(saved, same); i >= 0 && r.Status == "retry" && saved[i].replaces(r) {
		return saved
	}
	saved = append([]AutoMatchResult{r}, slices.DeleteFunc(slices.Clone(saved), same)...)
	return saved[:min(len(saved), savedLists)]
}

// withSaved shows the candidates of an earlier search in a search that did not
// finish. Candidates of other content of the file are no help, so they stay hidden.
func (r AutoMatchResult) withSaved(j Job) AutoMatchResult {
	inputs := autoMatchInputs(j)
	if r.Inputs != inputs {
		r.Candidates, r.Names, r.NotOffered, r.Attempts = nil, nil, nil, nil
	}
	if i := slices.IndexFunc(r.Saved, func(v AutoMatchResult) bool { return v.Inputs == inputs }); i >= 0 && !r.Changed {
		if v := r.Saved[i]; len(v.Candidates) > 0 && v.replaces(r) {
			r.Candidates, r.Names, r.NotOffered, r.Earlier = v.Candidates, v.Names, v.NotOffered, true
		}
	}
	r.Saved, r.Changed = nil, false
	return r
}

// returned gives the saved result of a row that belongs to the present content of
// the file again. The caller compares the bytes with those of the job.
func (r AutoMatchResult) returned(j Job, token string) (AutoMatchResult, bool) {
	want := autoMatchToken(j)
	if r.Status == "kept" {
		match, ok := r.earlier(j, token, "")
		switch {
		case !ok || match.SourceHash != j.SourceHash:
			return r, false
		case match.MatchingToken == want && match.Song.Rules == songRules:
			match.Status, match.Kept, match.Failed, match.Changed = "matched", "", "", false
			return match, true
		}
		match.Kept, match.Failed, match.Changed = keptForInput, "", false
		return match, r.Changed
	}
	inputs := autoMatchInputs(j)
	i := slices.IndexFunc(r.Saved, func(v AutoMatchResult) bool { return v.Inputs == inputs })
	if r.Status != "retry" || i < 0 {
		return r, false
	}
	if v := r.Saved[i]; v.Status == "exhausted" && (v.MatchingToken == want || r.Changed) {
		return v, true
	}
	changed := r.Changed
	r.Changed, r.Summary = false, ""
	return r, changed
}

// restoreAutoMatch saves a result that returned found. Hold s.mu.
func (s *Store) restoreAutoMatch(id int64, token, witness, current string, r AutoMatchResult) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	now := token
	if r.Status == "matched" || r.Status == "exhausted" {
		now = r.MatchingToken
	}
	_, err = s.db.Exec("UPDATE auto_match_results SET token=?,status=?,body=?,attempts=0,due=?,stopped=0,witness=? WHERE job=? AND token=? AND witness=? AND status IN ('retry','kept')",
		now, r.Status, body, time.Now().Unix(), current, id, token, witness)
	s.wakeAutoMatch()
	return err
}

// retireCandidates keeps the candidates of a search without a match for the
// earlier content of the file, and starts a new search. Hold s.mu.
func (s *Store) retireCandidates(id int64, token, witness, current string, r AutoMatchResult) error {
	body, err := json.Marshal(AutoMatchResult{Status: "retry", Changed: true, Saved: r.lists()})
	if err != nil {
		return err
	}
	_, err = s.db.Exec("UPDATE auto_match_results SET status='retry',body=?,attempts=0,due=?,stopped=0,witness=? WHERE job=? AND token=? AND witness=? AND status='exhausted'",
		body, time.Now().Unix(), current, id, token, witness)
	s.wakeAutoMatch()
	return err
}

// searchAgain gives a search that ended new attempts. The text of its failure is
// not true any more. A row with status "retry" and no attempt shows none.
const searchAgain = `UPDATE auto_match_results SET attempts=0,due=0,stopped=0,
 body=CASE WHEN status='kept' AND json_valid(CAST(body AS TEXT)) THEN CAST(json_set(CAST(body AS TEXT),'$.Failed','','$.Kept','` + keptForAgain + `') AS BLOB) ELSE body END
 WHERE stopped=1 AND status IN ('retry','kept')`
