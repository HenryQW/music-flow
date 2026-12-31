package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"slices"
	"strings"
	"time"
)

// The projection is disposable; results and the switch survive restarts.
const autoMatchSchema = `
CREATE TABLE IF NOT EXISTS auto_match_policy(id INTEGER PRIMARY KEY CHECK(id=1), enabled INTEGER NOT NULL, revision INTEGER NOT NULL);
INSERT INTO auto_match_policy(id,enabled,revision) VALUES(1,1,0) ON CONFLICT(id) DO NOTHING;
UPDATE auto_match_policy SET enabled=1,revision=1 WHERE id=1 AND enabled=0 AND revision=0;
CREATE TABLE IF NOT EXISTS auto_match_results(job INTEGER PRIMARY KEY, token TEXT NOT NULL, status TEXT NOT NULL, body BLOB NOT NULL, attempts INTEGER NOT NULL, due INTEGER NOT NULL, stopped INTEGER NOT NULL, witness TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS auto_match_history(id INTEGER PRIMARY KEY, lifetime INTEGER NOT NULL, source_hash TEXT NOT NULL, revision INTEGER NOT NULL, at INTEGER NOT NULL, body BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS auto_match_history_job_id ON auto_match_history(lifetime,id DESC);
CREATE TABLE IF NOT EXISTS auto_match_projection(job INTEGER PRIMARY KEY, token TEXT NOT NULL, eligible INTEGER NOT NULL, queued INTEGER NOT NULL DEFAULT (unixepoch()));
CREATE TRIGGER IF NOT EXISTS auto_match_projection_update AFTER UPDATE OF body,id ON jobs BEGIN DELETE FROM auto_match_projection WHERE job=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS auto_match_projection_delete AFTER DELETE ON jobs BEGIN DELETE FROM auto_match_projection WHERE job=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS auto_match_projection_source AFTER UPDATE OF source ON jobs BEGIN DELETE FROM auto_match_projection WHERE job=OLD.id; UPDATE review_list SET waiting=NULL,item=NULL WHERE job=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS auto_match_results_insert AFTER INSERT ON auto_match_results BEGIN UPDATE review_list SET warning=NULL,song=NULL WHERE job=NEW.job; END;
CREATE TRIGGER IF NOT EXISTS auto_match_results_update AFTER UPDATE OF job,token,status,body ON auto_match_results BEGIN UPDATE review_list SET warning=NULL,song=NULL WHERE job IN (OLD.job,NEW.job); END;
CREATE TRIGGER IF NOT EXISTS auto_match_results_delete AFTER DELETE ON auto_match_results BEGIN UPDATE review_list SET warning=NULL,song=NULL WHERE job=OLD.job; END;
DELETE FROM auto_match_projection;
-- A match from before the comparison with the file tags runs again. Its history stays.
DELETE FROM auto_match_results WHERE status='matched' AND json_valid(CAST(body AS TEXT)) AND json_extract(CAST(body AS TEXT),'$.Song') IS NULL;`

// autoMatchRules is part of the token of a saved result. A higher number makes
// the matcher check waiting tracks again with changed rules.
const autoMatchRules = 2

func autoMatchEligible(j Job) bool {
	return j.State == "review" && j.Approved == nil && j.Pending == nil && j.Source != "" && j.SourceHash != "" && j.SkippedSourceHash != j.SourceHash
}
func autoMatchToken(j Job) string {
	tags := make(map[string][]string)
	for key, values := range j.Proposed.Tags {
		family, ok := identifierFamily(key)
		n := normalized(key)
		if key == "TITLE" || key == "ARTIST" || key == "ALBUM" || n == "DISCNUMBER" || n == "TRACKNUMBER" || strings.EqualFold(key, "LANGUAGE") || ok && (family.group == "MusicBrainz release" || family.group == "MusicBrainz release track" || family.group == "MusicBrainz recording") {
			tags[key] = values
		}
	}
	type hint struct {
		Original string
		Chinese  bool
	}
	var hints map[string]hint
	if p := j.SearchVariantPreview; p != nil && p.Source == j.Source && p.SourceHash != "" && p.SourceHash == j.SourceHash {
		hints = make(map[string]hint)
		for _, key := range []string{"TITLE", "ARTIST"} {
			if f, ok := p.Fields[key]; ok {
				hints[key] = hint{f.Original, strings.TrimSpace(f.LanguageEvidence) != ""}
			}
		}
	}
	type catalogueEvidence struct {
		SourceHash                 string
		Identifiers                Identifiers
		Current                    bool
		ReleaseID, RecordingID     string
		Listed, TitleStructure     bool
		Media, Disc, Track, Tracks int
		Millis                     int64
		Failure                    string
	}
	var evidence *catalogueEvidence
	if e := j.MusicBrainz; e != nil {
		evidence = &catalogueEvidence{e.SourceHash, e.Identifiers, !e.At.IsZero(), e.ReleaseID, e.RecordingID, e.Listed, e.TitleStructure, e.Media, e.Disc, e.Track, e.Tracks, e.Millis, e.Failure}
	}
	type audioMatch struct {
		Score      float64
		Recordings []string
	}
	type audioEvidence struct {
		SourceHash, Failure string
		Current             bool
		Results             []audioMatch
	}
	var audio *audioEvidence
	if f := j.AcoustID; f != nil {
		audio = &audioEvidence{SourceHash: f.SourceHash, Failure: f.Failure, Current: !f.At.IsZero()}
		for _, match := range f.Results {
			audio.Results = append(audio.Results, audioMatch{match.Score, match.Recordings})
		}
	}
	b, err := json.Marshal(struct {
		Rules              int
		Source, SourceHash string
		Duration           float64
		Tags               map[string][]string
		Excluded           []string `json:",omitempty"`
		Hints              map[string]hint
		Evidence           *catalogueEvidence
		Audio              *audioEvidence
	}{autoMatchRules, j.Source, j.SourceHash, j.Duration, tags, j.ignoredInMatch(), hints, evidence, audio})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (j Job) ignoredInMatch() (keys []string) {
	for key, policy := range j.FieldPolicies {
		if policy.ExcludeMatch {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// autoMatchInputs is the token without the evidence that a person can ask for in
// Review. That evidence starts a new search, but the saved answers stay true.
func autoMatchInputs(j Job) string {
	j.MusicBrainz, j.AcoustID, j.SearchVariantPreview = nil, nil, nil
	return autoMatchToken(j)
}

// sameInputs reports a search without a match that still fits the track.
func (r AutoMatchResult) sameInputs(j Job) bool {
	return r.Status == "exhausted" && r.Inputs != "" && r.Inputs == autoMatchInputs(j)
}

// earlier returns a saved match as the one that stays until a new search
// succeeds. token is that of the saved row. A match ends when a person changed the
// fields that matching must ignore.
func (r AutoMatchResult) earlier(j Job, token, why string) (AutoMatchResult, bool) {
	if r.Song == nil || r.Status != "matched" && r.Status != "kept" {
		return AutoMatchResult{}, false
	}
	if r.SourceHash == "" { // a match of an earlier version of the app
		if token != autoMatchToken(j) {
			return AutoMatchResult{}, false
		}
		r.SourceHash, r.Ignored, r.MatchingToken = j.SourceHash, j.ignoredInMatch(), token
	}
	other := r.SourceHash != j.SourceHash
	if !slices.Equal(r.Ignored, j.ignoredInMatch()) {
		return AutoMatchResult{}, false
	}
	if r.Status == "matched" {
		r.Kept = why
	}
	r.Status, r.Changed = "kept", r.Changed || other
	return r, true
}

// retireAutoMatch starts a new search after the content of the file changed. A
// match stays readable, see earlier. Hold s.mu.
func (s *Store) retireAutoMatch(id int64, token, witness string) error {
	kept, err := s.db.Exec(keepMatch(keptForFile)+" AND job=? AND token=? AND witness=?", id, token, witness)
	if err != nil {
		return err
	}
	if n, err := kept.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		if _, err = s.db.Exec("DELETE FROM auto_match_results WHERE job=? AND token=? AND witness=? AND status<>'kept'", id, token, witness); err != nil {
			return err
		}
	}
	s.wakeAutoMatch()
	return nil
}

// recheckAutoMatch reads the files whose state changed after a saved search, such
// as after a restored backup. The same bytes keep the result as it is, and only
// other bytes start a new search. It asks no provider, so it also runs while
// matching is off. A pass is short, so that a long list delays no search.
func (s *Store) recheckAutoMatch(ctx context.Context) error {
	s.mu.Lock()
	if s.autoMatchChanged && len(s.autoMatchRechecks) == 0 {
		s.autoMatchChanged = false
		rows, err := s.db.Query("SELECT job FROM auto_match_results WHERE status IN ('matched','exhausted','kept') OR (status='retry' AND json_valid(CAST(body AS TEXT)) AND json_extract(CAST(body AS TEXT),'$.Saved') IS NOT NULL) ORDER BY job DESC")
		if err != nil {
			s.mu.Unlock()
			return err
		}
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				break
			}
			s.autoMatchRechecks = append(s.autoMatchRechecks, id)
		}
		if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Unlock()
	for start := time.Now(); ctx.Err() == nil; {
		s.mu.Lock()
		if len(s.autoMatchRechecks) == 0 {
			s.mu.Unlock()
			return nil
		}
		if time.Since(start) > 2*time.Second {
			s.wakeAutoMatch()
			s.mu.Unlock()
			return nil
		}
		id := s.autoMatchRechecks[0]
		s.autoMatchRechecks = s.autoMatchRechecks[1:]
		s.mu.Unlock()
		if err := s.recheckAutoMatchJob(ctx, id); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Store) recheckAutoMatchJob(ctx context.Context, id int64) error {
	var body, saved []byte
	var source, token, witness, status string
	s.mu.Lock()
	err := s.db.QueryRow(`SELECT j.body,j.source,a.token,a.witness,a.status,a.body FROM auto_match_results a JOIN jobs j ON j.id=a.job
 WHERE a.job=? AND a.status IN ('matched','exhausted','kept','retry')`, id).Scan(&body, &source, &token, &witness, &status, &saved)
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var j Job
	var result AutoMatchResult
	if unmarshalJob(body, &j) != nil || j.ID != id || j.Source != source || !autoMatchEligible(j) {
		return nil
	}
	current, err := s.automationFileWitness(source)
	if err != nil {
		return nil // A missing file says nothing about its content.
	}
	valid := json.Unmarshal(saved, &result) == nil
	// The earlier content of the file can be back, also with its earlier state.
	earlier, waits := AutoMatchResult{}, status == "kept" || status == "retry"
	if waits {
		back := false
		if earlier, back = result.returned(j, token); !valid || !back {
			return nil
		}
	} else if current == witness {
		return nil
	}
	known := ""
	if valid {
		result = result.named(j, token)
		known = result.SourceHash
	}
	if known == "" && token == autoMatchToken(j) { // a result of an earlier version of the app
		known = j.SourceHash
	}
	hashCtx, cancel := context.WithTimeout(context.WithValue(ctx, statWitnessKey{}, &statWitness{db: s.db}), time.Minute)
	defer cancel()
	hash, _, hashErr := scanHash(hashCtx, s.input, source)
	if ctx.Err() != nil {
		return nil
	}
	if after, err := s.automationFileWitness(source); err != nil || after != current {
		return nil // It changes now. The next visit checks it again.
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobsGeneration++
	switch {
	case waits:
		if hashErr != nil || hash != j.SourceHash {
			return nil
		}
		return s.restoreAutoMatch(id, token, witness, current, earlier)
	case hashErr == nil && known != hash:
		if status == "exhausted" && result.Inputs != "" {
			result = AutoMatchResult{Status: "retry", Changed: true, Saved: result.lists()}
			err = s.retireCandidates(id, token, witness, current, result)
		} else if err = s.retireAutoMatch(id, token, witness); err == nil {
			result.Changed = true
			_, err = s.db.Exec("UPDATE auto_match_results SET witness=?,body=CAST(json_set(CAST(body AS TEXT),'$.Changed',json('true')) AS BLOB) WHERE job=? AND token=? AND witness=? AND status='kept'", current, id, token, witness)
		}
		// The other bytes can be those of a saved list.
		if back, ok := result.returned(j, token); err == nil && ok && hash == j.SourceHash {
			err = s.restoreAutoMatch(id, token, current, current, back)
		}
		return err
	case hashErr != nil && status == "matched":
		// The search names the problem. While matching is off there is none, so the
		// match waits for the next check of a readable file.
		enabled, err := autoMatchEnabledQuery(s.db)
		if err != nil || !enabled {
			return err
		}
		return s.retireAutoMatch(id, token, witness)
	case hashErr != nil && !errors.Is(hashErr, fs.ErrPermission):
		return nil // The next visit or scan reads it again.
	}
	// New rights give a file another state, so its content is still read then.
	_, err = s.db.Exec("UPDATE auto_match_results SET witness=? WHERE job=? AND token=? AND witness=?", current, id, token, witness)
	return err
}

func (s *Store) wakeAutoMatch() {
	if s.autoMatchWake != nil {
		select {
		case s.autoMatchWake <- struct{}{}:
		default:
		}
	}
}

// savedMatchInputs reads the inputs of a search without a match for the lists. A
// list needs them only while matching is off.
const savedMatchInputs = `CASE WHEN a.status='exhausted' AND json_valid(CAST(a.body AS TEXT)) THEN json_extract(CAST(a.body AS TEXT),'$.Inputs') END`

// savedMatchFits is the rule of AutoMatchStatus for a list.
func savedMatchFits(j Job, enabled bool, token, status, inputs string) bool {
	return token == autoMatchToken(j) || !enabled && AutoMatchResult{Status: status, Inputs: inputs}.sameInputs(j)
}

// autoMatchWitnessCurrent reports a saved result whose file has the same state as
// at the search. After another state the matcher compares the content of all saved
// results again, so a list needs no visit to each track. Hold s.mu.
func (s *Store) autoMatchWitnessCurrent(source, witness, status string) bool {
	if status != "matched" && status != "exhausted" {
		return true
	}
	current, err := s.automationFileWitness(source)
	if err != nil {
		return status == "exhausted" // see AutoMatchStatus
	}
	if current != witness {
		s.autoMatchChanged = true
		s.wakeAutoMatch()
	}
	return current == witness
}

func autoMatchTerminal(want, token, status string, stopped bool) bool {
	return want != "" && want == token && (status == "matched" || status == "exhausted" || status == "kept" || stopped)
}
func autoMatchHidden(j Job, token, status string, stopped bool) bool {
	return autoMatchEligible(j) && !autoMatchTerminal(autoMatchToken(j), token, status, stopped)
}

type autoMatchQuery interface{ QueryRow(string, ...any) *sql.Row }

func autoMatchEnabledQuery(q autoMatchQuery) (bool, error) {
	var enabled bool
	err := q.QueryRow("SELECT enabled FROM auto_match_policy WHERE id=1").Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

var ErrAutoMatchPolicyChanged = errors.New("automatic matching settings changed; reload Settings")

// SetAutoMatchEnabled changes provider consent only for the revision shown to the operator.
func (s *Store) SetAutoMatchEnabled(enabled bool, revision int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE auto_match_policy SET enabled=?,revision=revision+1 WHERE id=1 AND revision=?", enabled, revision)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrAutoMatchPolicyChanged
	}
	if enabled {
		if _, err = tx.Exec(searchAgain); err != nil {
			return err
		}
		if _, err = tx.Exec(staleSongs); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.jobsGeneration++
	if !enabled && s.autoMatchCancel != nil {
		s.autoMatchCancel()
	}
	s.wakeAutoMatch()
	return nil
}

// AutoMatchPolicy returns the current provider consent and its revision.
func (s *Store) AutoMatchPolicy() (enabled bool, revision int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.db.QueryRow("SELECT enabled,revision FROM auto_match_policy WHERE id=1").Scan(&enabled, &revision)
	return
}

// AutoMatchStatus returns only current, source-bound search evidence. With
// matching off, a finished result stays readable and nothing waits.
func (s *Store) AutoMatchStatus(id int64) (AutoMatchResult, error) {
	s.mu.Lock()
	enabled, err := autoMatchEnabledQuery(s.db)
	if err != nil {
		s.mu.Unlock()
		return AutoMatchResult{}, err
	}
	var body []byte
	var source string
	if err = s.db.QueryRow("SELECT body,source FROM jobs WHERE id=?", id).Scan(&body, &source); err != nil {
		s.mu.Unlock()
		return AutoMatchResult{}, err
	}
	var j Job
	if err = unmarshalJob(body, &j); err != nil {
		s.mu.Unlock()
		return AutoMatchResult{}, err
	}
	if j.ID != id || j.Source != source || !autoMatchEligible(j) {
		s.mu.Unlock()
		return AutoMatchResult{}, nil
	}
	var token, witness string
	var raw []byte
	var stopped bool
	var attempts int
	err = s.db.QueryRow("SELECT token,body,witness,stopped,attempts FROM auto_match_results WHERE job=?", id).Scan(&token, &raw, &witness, &stopped, &attempts)
	s.mu.Unlock()
	none := AutoMatchResult{}
	if enabled {
		none.Status, none.Waiting = "pending", true
	}
	if errors.Is(err, sql.ErrNoRows) {
		return none, nil
	}
	if err != nil {
		return AutoMatchResult{}, err
	}
	var result AutoMatchResult
	if err = json.Unmarshal(raw, &result); err != nil {
		return AutoMatchResult{}, err
	}
	// Older saved failures put a semicolon after the provider's full stop.
	result.Summary = strings.ReplaceAll(result.Summary, ".; ", ". ")
	result.Failed = strings.ReplaceAll(result.Failed, ".; ", ". ")
	current := token == autoMatchToken(j)
	if !enabled {
		none.EarlierContent = result.SourceHash != "" && result.SourceHash != j.SourceHash ||
			len(result.Saved) != 0 && result.Changed
	}
	if enabled && stopped {
		// The attempts ended for another state of the file, such as a missing one.
		if now, err := s.automationFileWitness(j.Source); err == nil && now != witness {
			s.mu.Lock()
			_, err = s.db.Exec(searchAgain+" AND job=? AND token=? AND witness=?", id, token, witness)
			s.mu.Unlock()
			if err != nil {
				return AutoMatchResult{}, err
			}
			s.wakeAutoMatch()
			return s.AutoMatchStatus(id)
		}
	}
	if !enabled && (result.Status == "kept" || len(result.Saved) > 0) {
		// No search looks at the file, and its earlier content can be back.
		if now, err := s.automationFileWitness(j.Source); err == nil && now != witness {
			s.recheckFirst(id)
		}
	}
	result.Stopped = enabled && stopped && current
	why := keptForInput
	if (result.Status == "matched" || result.Status == "exhausted") && (current || !enabled) {
		now, err := s.automationFileWitness(j.Source)
		if err == nil && now != witness {
			why = keptForFile // The matcher must read the content again.
			s.recheckFirst(id)
		} else if err != nil && result.Status == "matched" {
			why = keptForFile
			if enabled { // The search names the problem.
				s.mu.Lock()
				err = s.retireAutoMatch(id, token, witness)
				s.mu.Unlock()
				if err != nil {
					return AutoMatchResult{}, err
				}
			}
		} else if current || result.sameInputs(j) {
			return result, nil
		}
	} else if result.Status == "retry" && (current || !enabled) {
		result = result.named(j, token).withSaved(j)
		if attempts > 0 && current {
			return result, nil
		}
		result.Status, result.Summary, result.Waiting = none.Status, "", none.Waiting
		result.EarlierContent = none.EarlierContent && len(result.Candidates) == 0
		if !enabled && len(result.Candidates) > 0 {
			result.Status, result.Summary = "retry", "The last search did not finish."
		}
		return result, nil
	} else if current && result.Status != "kept" {
		return result, nil
	}
	if kept, ok := result.earlier(j, token, why); ok {
		kept.Waiting = enabled && !stopped && kept.Failed == ""
		return kept, nil
	}
	return none, nil
}

// recheckFirst makes the matcher read the content of this file before others.
func (s *Store) recheckFirst(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.autoMatchRechecks = append([]int64{id}, slices.DeleteFunc(s.autoMatchRechecks, func(v int64) bool { return v == id })...)
	s.wakeAutoMatch()
}

var ErrSearchRunning = errors.New("a catalogue search is already in progress")

// SearchMatchAgain saves the draft and restarts the search in one transaction.
// A second tab can follow a running search without saving its stale edits.
func (s *Store) SearchMatchAgain(id int64, rev int, draft map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if !autoMatchEligible(j) {
		return errors.New("this track is no longer waiting for automatic matching")
	}
	enabled, err := autoMatchEnabledQuery(s.db)
	if err != nil {
		return err
	}
	if !enabled {
		return errors.New("automatic matching is off. Start it in Settings first")
	}
	token := autoMatchToken(j)
	var stopped bool
	err = s.db.QueryRow("SELECT stopped FROM auto_match_results WHERE job=? AND token=? AND status IN ('retry','kept')", id, token).Scan(&stopped)
	if err == nil && !stopped {
		return ErrSearchRunning
	}
	if errors.Is(err, sql.ErrNoRows) || rev != j.Revision {
		return errors.New("review changed. Reload before trying again")
	}
	if err != nil {
		return err
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	err = s.update(func(tx *sql.Tx) error {
		result, err := tx.Exec(searchAgain+" AND job=? AND token=?", id, token)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n == 0 {
			return ErrSearchRunning
		}
		return err
	}, &j)
	if err == nil {
		s.wakeAutoMatch()
	}
	return err
}

func (s *Store) runAutoMatch(ctx context.Context) {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for ctx.Err() == nil {
		if err := s.autoMatchOne(ctx); err != nil && ctx.Err() == nil {
			log.Printf("automatic match: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-s.autoMatchWake:
		}
	}
}

// newBeforeKept is the number of new tracks after which one saved match has its turn.
const newBeforeKept = 10

// One lane bounds concurrent provider work. No job body changes for attempts.
func (s *Store) autoMatchOne(ctx context.Context) error {
	if err := s.recheckAutoMatch(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	enabled, err := autoMatchEnabledQuery(s.db)
	if err != nil || !enabled {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	// Refresh at most one bounded batch without holding the store lock.
	s.mu.Lock()
	cursor := s.autoMatchCursor
	if cursor == 0 {
		cursor = math.MaxInt64
	}
	s.mu.Unlock()
	previous := cursor
	batch, done, err := s.readReviewBatch(&cursor)
	if err != nil {
		return err
	}
	if done && cursor != previous && (len(batch) == 0 || batch[len(batch)-1].id != cursor) {
		log.Printf("automatic match: invalid review job %d", cursor)
	}
	s.mu.Lock()
	if done && cursor == previous {
		s.autoMatchCursor = 0
	} else {
		s.autoMatchCursor = cursor
	}
	s.mu.Unlock()
	if len(batch) > 0 {
		if err = s.installReviewBatch(batch); err != nil {
			if isSQLiteBusy(err) {
				return nil
			}
			return err
		}
	}
	s.mu.Lock()
	var id int64
	var raw []byte
	var source string
	var token string
	var revision int64
	var tries int
	var old []byte
	var oldToken sql.NullString
	// A match that only needs a new comparison comes after the tracks without a
	// result, but a steady stream of these must not stop it. compareMatchAgain sets
	// due=0 for a person who waits for one.
	var again bool
	const comparedAgain = `COALESCE(a.status='kept' AND a.token=p.token AND a.due>0,0)`
	err = s.db.QueryRow(`SELECT `+comparedAgain+`,p.job,j.body,j.source,p.token,a.body,a.token,COALESCE(CASE WHEN a.token=p.token THEN a.attempts END,0),policy.revision
 FROM auto_match_projection p JOIN review_list r ON r.job=p.job JOIN jobs j ON j.id=p.job
 JOIN auto_match_policy policy ON policy.id=1 AND policy.enabled=1
 LEFT JOIN auto_match_results a ON a.job=p.job
 WHERE p.eligible=1 AND r.waiting IN (1,2) AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=p.job)
 AND (a.job IS NULL OR a.token<>p.token OR (a.status IN ('retry','kept') AND a.stopped=0 AND a.due<=?))
 ORDER BY `+comparedAgain+`<>?,CASE WHEN a.token=p.token THEN a.due ELSE p.queued END,p.job LIMIT 1`, time.Now().Unix(), s.autoMatchNew >= newBeforeKept).Scan(&again, &id, &raw, &source, &token, &old, &oldToken, &tries, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		s.mu.Unlock()
		return nil
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if s.autoMatchNew++; again {
		s.autoMatchNew = 0
	}
	var j Job
	if err = unmarshalJob(raw, &j); err != nil {
		s.mu.Unlock()
		return err
	}
	if token != autoMatchToken(j) || j.ID != id || j.Source != source || !autoMatchEligible(j) {
		_, err = s.db.Exec("DELETE FROM auto_match_projection WHERE job=?", id)
		s.mu.Unlock()
		return err
	}
	requestCtx, cancel := context.WithTimeout(ctx, autoMatchTimeout)
	s.autoMatchCancel, s.autoMatchJob = cancel, id
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); s.autoMatchCancel, s.autoMatchJob = nil, 0; s.mu.Unlock() }()

	// A damaged saved result is no earlier match. The new one replaces it.
	var kept AutoMatchResult
	hasKept, otherContent := false, false
	var lists []AutoMatchResult
	if json.Unmarshal(old, &kept) == nil {
		lists, otherContent = kept.named(j, oldToken.String).lists(), kept.Changed
		if match, ok := kept.savedMatch(j); ok {
			kept, hasKept = match, true
		} else {
			kept, hasKept = kept.earlier(j, oldToken.String, "")
		}
	}
	witness, err := s.automationFileWitness(j.Source)
	if err == nil {
		var hash string
		hash, _, err = scanHash(requestCtx, s.input, j.Source)
		if err == nil {
			kept.Changed, otherContent = hash != kept.SourceHash, hash != j.SourceHash
		}
		if err == nil && hash != j.SourceHash {
			err = errors.New("The content of the file changed since its last scan. Scan the input folder again.")
		}
	}
	sourceReady := err == nil
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if witness != "" {
			current, err := s.automationFileWitness(j.Source)
			if err != nil {
				return err
			}
			if current != witness {
				return errors.New("source changed during automatic match")
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		var saved []byte
		var currentRevision int64
		err = s.db.QueryRow(`SELECT j.body,p.revision FROM jobs j JOIN auto_match_policy p ON p.id=1 AND p.enabled=1 WHERE j.id=? AND j.source=? AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=j.id)`, id, j.Source).Scan(&saved, &currentRevision)
		if err != nil {
			return err
		}
		if currentRevision != revision || !bytes.Equal(saved, raw) {
			return errors.New("job or automatic match setting changed")
		}
		return nil
	}
	var result AutoMatchResult
	if err == nil {
		err = check()
	}
	// The same bytes, evidence and rules give the same match. Only the state of
	// the file was new, such as its time.
	same := err == nil && hasKept && !kept.Changed && kept.MatchingToken == token && kept.Song.Rules == songRules
	if same {
		result = kept
		result.Status, result.Kept, result.Failed = "matched", "", ""
	} else if i := slices.IndexFunc(lists, func(v AutoMatchResult) bool { return v.Status == "exhausted" && v.MatchingToken == token }); err == nil && (!hasKept || kept.Changed) && i >= 0 {
		result, same = lists[i], true
	} else if err == nil {
		requestCtx = context.WithValue(requestCtx, providerRequestCheckKey{}, func() error {
			if err := requestCtx.Err(); err != nil {
				return err
			}
			return check()
		})
		search := s.autoMatchSearch
		if search == nil {
			search = s.identifyAutoMatch
		}
		result, err = search(requestCtx, j)
	}
	if errors.Is(requestCtx.Err(), context.Canceled) {
		return nil
	}
	if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		err = context.DeadlineExceeded
	}
	if err != nil {
		result.Status = "retry"
		result.Summary = clip(err.Error())
	}
	if result.Status != "matched" && result.Status != "exhausted" && result.Status != "retry" {
		result = AutoMatchResult{Status: "retry", Summary: "Automatic match returned an invalid result."}
	}
	// A changed source or job invalidates every result, including errors.
	if checkErr := check(); checkErr != nil {
		return nil
	}
	if sourceReady {
		verifyCtx, verifyCancel := context.WithTimeout(ctx, time.Minute)
		hash, _, hashErr := scanHash(verifyCtx, s.input, j.Source)
		verifyCancel()
		if hashErr != nil {
			result = AutoMatchResult{Status: "retry", Summary: "Source verification failed: " + clip(hashErr.Error())}
		} else if hash != j.SourceHash {
			result = AutoMatchResult{Status: "retry", Summary: "Source changed since discovery"}
		}
	}
	if checkErr := check(); checkErr != nil {
		return nil
	}
	if len(result.Searches) > 0 {
		result.MatchingToken, result.Inputs = token, autoMatchInputs(j)
	}
	// Save completed attempts and partial results from interrupted searches.
	var historyBody []byte
	if !same && result.Status != "retry" || len(result.Searches) > 0 {
		historyBody, err = boundedAutoMatchHistory(result)
		if err != nil {
			return err
		}
	}
	// Full responses belong to history, not the disposable queue projection.
	result.Searches = nil
	result.MatchingToken, result.Inputs, result.SourceHash, result.Ignored = token, autoMatchInputs(j), j.SourceHash, j.ignoredInMatch()
	result = result.shortened()
	tries++
	stopped := result.Status == "retry" && tries >= 3
	if stopped {
		result.Summary = "Automatic matching could not finish after three attempts: " + result.Summary
	}
	if result.Status == "retry" && hasKept {
		failed := result.Summary
		result = kept
		result.Kept, result.Failed = "", failed
	} else if result.Status == "retry" {
		result.Saved, result.Changed = lists, otherContent
	} else {
		result.Saved = result.others(lists)
	}
	due := time.Now().Add([]time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}[min(tries-1, 2)]).Unix()
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if ctx.Err() != nil || errors.Is(requestCtx.Err(), context.Canceled) {
		return nil
	}
	if witness != "" {
		current, err := s.automationFileWitness(j.Source)
		if err != nil || current != witness {
			return nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	saved, err := tx.Exec(`INSERT INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness)
 SELECT ?,?,?,?,?,?,?,? WHERE EXISTS(SELECT 1 FROM jobs j JOIN auto_match_policy p ON p.id=1 AND p.enabled=1 AND p.revision=? WHERE j.id=? AND j.source=? AND CAST(j.body AS BLOB)=? AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=j.id))
 ON CONFLICT(job) DO UPDATE SET token=excluded.token,status=excluded.status,body=excluded.body,attempts=excluded.attempts,due=excluded.due,stopped=excluded.stopped,witness=excluded.witness`, id, token, result.Status, encoded, tries, due, stopped, witness, revision, id, j.Source, raw)
	if err != nil {
		return err
	}
	changed, err := saved.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return nil
	}
	if historyBody != nil {
		lifetime, err := jobLifetime(tx, id)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO auto_match_history(lifetime,source_hash,revision,at,body) VALUES(?,?,?,?,?)", lifetime, j.SourceHash, j.Revision, time.Now().UTC().UnixNano(), historyBody); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.jobsGeneration++
	return nil
}
