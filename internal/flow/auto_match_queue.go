package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	var excluded []string
	for key, policy := range j.FieldPolicies {
		if policy.ExcludeMatch {
			excluded = append(excluded, key)
		}
	}
	slices.Sort(excluded)
	b, err := json.Marshal(struct {
		Rules              int
		Source, SourceHash string
		Duration           float64
		Tags               map[string][]string
		Excluded           []string `json:",omitempty"`
		Hints              map[string]hint
		Evidence           *catalogueEvidence
		Audio              *audioEvidence
	}{autoMatchRules, j.Source, j.SourceHash, j.Duration, tags, excluded, hints, evidence, audio})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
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

// savedMatchInputs reads the inputs of a search without a match for the lists. A
// list needs them only while matching is off.
const savedMatchInputs = `CASE WHEN a.status='exhausted' AND json_valid(CAST(a.body AS TEXT)) THEN json_extract(CAST(a.body AS TEXT),'$.Inputs') END`

// savedMatchFits is the rule of AutoMatchStatus for a list.
func savedMatchFits(j Job, enabled bool, token, status, inputs string) bool {
	return token == autoMatchToken(j) || !enabled && AutoMatchResult{Status: status, Inputs: inputs}.sameInputs(j)
}

func (s *Store) autoMatchWitnessCurrent(source, witness, status string) bool {
	if status != "matched" && status != "exhausted" {
		return true
	}
	current, err := s.automationFileWitness(source)
	return err == nil && witness != "" && current == witness
}

func autoMatchTerminal(want, token, status string, stopped bool) bool {
	return want != "" && want == token && (status == "matched" || status == "exhausted" || stopped)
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
		if _, err = tx.Exec("UPDATE auto_match_results SET attempts=0, due=0, stopped=0 WHERE status='retry' AND stopped=1"); err != nil {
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
	if s.autoMatchWake != nil {
		select {
		case s.autoMatchWake <- struct{}{}:
		default:
		}
	}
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
	err = s.db.QueryRow("SELECT token,body,witness FROM auto_match_results WHERE job=?", id).Scan(&token, &raw, &witness)
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) || err == nil && enabled && token != autoMatchToken(j) {
		if !enabled {
			return AutoMatchResult{}, nil
		}
		return AutoMatchResult{Status: "pending"}, nil
	}
	if err != nil {
		return AutoMatchResult{}, err
	}
	var result AutoMatchResult
	if err = json.Unmarshal(raw, &result); err != nil {
		return AutoMatchResult{}, err
	}
	if token != autoMatchToken(j) && !result.sameInputs(j) {
		return AutoMatchResult{}, nil // Matching is off, and the answers do not fit.
	}
	if result.Status == "matched" || result.Status == "exhausted" {
		current, witnessErr := s.automationFileWitness(j.Source)
		if !enabled && (witnessErr != nil || current != witness) {
			return AutoMatchResult{}, nil // The source changed. A later start checks it again.
		}
		if witnessErr != nil || current != witness {
			s.mu.Lock()
			_, err = s.db.Exec("DELETE FROM auto_match_results WHERE job=? AND token=? AND witness=?", id, token, witness)
			s.mu.Unlock()
			if err != nil {
				return AutoMatchResult{}, err
			}
			if s.autoMatchWake != nil {
				select {
				case s.autoMatchWake <- struct{}{}:
				default:
				}
			}
			return AutoMatchResult{Status: "pending"}, nil
		}
	}
	return result, nil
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

// One lane bounds concurrent provider work. No job body changes for attempts.
func (s *Store) autoMatchOne(ctx context.Context) error {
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
	err = s.db.QueryRow(`SELECT p.job,j.body,j.source,p.token,COALESCE(CASE WHEN a.token=p.token THEN a.attempts END,0),policy.revision
 FROM auto_match_projection p JOIN review_list r ON r.job=p.job JOIN jobs j ON j.id=p.job
 JOIN auto_match_policy policy ON policy.id=1 AND policy.enabled=1
 LEFT JOIN auto_match_results a ON a.job=p.job
 WHERE p.eligible=1 AND r.waiting IN (1,2) AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=p.job)
 AND (a.job IS NULL OR a.token<>p.token OR (a.status='retry' AND a.stopped=0 AND a.due<=?))
 ORDER BY CASE WHEN a.token=p.token THEN a.due ELSE p.queued END,p.job LIMIT 1`, time.Now().Unix()).Scan(&id, &raw, &source, &token, &tries, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		s.mu.Unlock()
		return nil
	}
	if err != nil {
		s.mu.Unlock()
		return err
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

	witness, err := s.automationFileWitness(j.Source)
	if err == nil {
		var hash string
		hash, _, err = scanHash(requestCtx, s.input, j.Source)
		if err == nil && hash != j.SourceHash {
			err = errors.New("source changed since discovery")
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
	if err == nil {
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
	if result.Status != "retry" || len(result.Searches) > 0 {
		historyBody, err = boundedAutoMatchHistory(result)
		if err != nil {
			return err
		}
	}
	// Full responses belong to history, not the disposable queue projection.
	result.Searches = nil
	result = result.shortened()
	tries++
	stopped := result.Status == "retry" && tries >= 3
	if stopped {
		result.Summary = "Automatic matching could not finish after three attempts: " + result.Summary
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
