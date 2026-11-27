package flow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Automatic-intake dry-run rules, in display order. A rule passes only on
// positive evidence: a missing check, a provider failure or an unknown value
// fails it with a reason.
const (
	RuleQuietPeriod = "Quiet period"
	RuleLidarrQueue = "Lidarr queue"
	RuleIdentifiers = "Embedded identifiers"
	RuleCatalogue   = "Catalogue consistency"
	RuleDuration    = "Duration"
	RuleAudio       = "Audio evidence"
	RuleEdition     = "Edition"
	RuleCore        = "Core metadata"
	RuleExclusions  = "Exclusions"
)

// AutomationRules lists the rule names in display order.
var AutomationRules = []string{RuleQuietPeriod, RuleLidarrQueue, RuleIdentifiers, RuleCatalogue, RuleDuration, RuleAudio, RuleEdition, RuleCore, RuleExclusions}

const (
	// AutomationDryRunLimit bounds the evaluations of one pass.
	AutomationDryRunLimit   = 20
	automationJobTimeout    = 2 * time.Minute // one job, including a first-sighting hash
	automationPassTimeout   = 5 * time.Minute // one pass; later jobs wait for the next pass
	automationQuiet         = 10 * time.Minute
	automationMinScore      = 0.90
	automationDurationLimit = 3000 // milliseconds
	automationEditionLimit  = 200  // matching jobs retained for one edition check
	automationReportLimit   = 1000 // rows shown on the page
	automationReasonLimit   = 1024 // bytes kept of one reason
	automationResultsLimit  = 64 << 10
	automationTime          = "2006-01-02T15:04:05.000000000Z"
)

// One row a job keeps the latest result; one row a job keeps the source
// witness of the quiet period. Neither table changes a job.
const automationDryRunSchema = `
CREATE TABLE IF NOT EXISTS automation_dry_runs(job INTEGER PRIMARY KEY, job_revision INTEGER NOT NULL, source_hash TEXT NOT NULL,
	policy_revision INTEGER NOT NULL, rules_version INTEGER NOT NULL, at TEXT NOT NULL,
	outcome TEXT NOT NULL CHECK(outcome IN ('approve','review')), results TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS automation_source_witness(job INTEGER PRIMARY KEY, source_hash TEXT NOT NULL, witness TEXT NOT NULL, first_seen TEXT NOT NULL);
`

// AutomationRuleResult is the result of one rule for one job.
type AutomationRuleResult struct {
	Rule   string `json:"rule"`
	Pass   bool   `json:"pass"`
	Reason string `json:"reason"`
}

// AutomationResult is the latest dry-run result of one job. Stale is set when
// the job changed after the evaluation.
type AutomationResult struct {
	Job            int64
	Source         string
	JobRevision    int
	SourceHash     string
	PolicyRevision int64
	RulesVersion   int
	At             time.Time
	Outcome        string
	Results        []AutomationRuleResult
	Stale          string
}

// AutomationRuleCount counts current results that wait on one rule.
type AutomationRuleCount struct {
	Rule  string
	Count int
}

// AutomationDryRunReport is what the dry-run page shows.
type AutomationDryRunReport struct {
	Policy  AutomationPolicy
	Approve int
	Stale   int
	Waiting []AutomationRuleCount
	Pending int
	// Unreadable counts jobs whose latest evaluation failed; TooLarge counts
	// jobs larger than the read limit, which are never evaluated.
	Unreadable       int
	TooLarge         int
	Runs             []AutomationResult
	After, NextAfter *int64
}

var errAutomationPolicyChanged = errors.New("the automatic-intake policy changed during the dry-run pass")

// automationReview selects readable Review jobs. The size check comes first,
// so SQLite never parses a body that is larger than the read limit.
var automationReview = fmt.Sprintf("octet_length(%%[1]sbody) <= %d AND json_valid(%%[1]sbody) AND json_extract(%%[1]sbody,'$.State')='review'", MaxInitialRecordBytes)

// automationUnreadable marks a result row of a job that could not be
// evaluated; such a row is neither current nor stale.
const automationUnreadable = -1

// sourceWitness is the file state a quiet period compares.
type sourceWitness struct {
	hash, witness string
	first         time.Time
}

// EvaluateAutomation runs one bounded dry-run pass. It reads the policy first:
// when the policy is off it reads no job and sends no request. It records one
// result row a job and changes no job, history, queue or file.
func (s *Store) EvaluateAutomation(ctx context.Context) (int, error) {
	p, err := readAutomationPolicy(ctx, s.db)
	if err != nil || !p.DryRun() {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, automationPassTimeout)
	defer cancel()
	// Results of jobs that left Review are not current; remove them.
	review := "SELECT id FROM jobs WHERE " + fmt.Sprintf(automationReview, "")
	for _, table := range []string{"automation_dry_runs", "automation_source_witness"} {
		if _, err = s.db.Exec("DELETE FROM " + table + " WHERE job NOT IN (" + review + ")"); err != nil {
			return 0, err
		}
	}
	// Never-evaluated jobs come first, oldest first; then the least recently
	// evaluated, so a quiet period completes when more than one pass is needed.
	rows, err := s.db.Query(`SELECT j.id FROM jobs j LEFT JOIN automation_dry_runs d ON d.job=j.id
		WHERE `+fmt.Sprintf(automationReview, "j.")+`
		ORDER BY d.at IS NOT NULL, d.at, j.id LIMIT ?`, AutomationDryRunLimit)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	order := s.Settings().Priority
	var queue automationQueue
	checkPolicy := func(ctx context.Context) error {
		now, err := readAutomationPolicy(ctx, s.db)
		if err != nil {
			return err
		}
		if !now.DryRun() || now.Revision != p.Revision {
			return errAutomationPolicyChanged
		}
		return ctx.Err()
	}
	// The lock spans the final policy read and dispatch, so Off cannot
	// commit between them. It is released before reading the response body.
	ctx = context.WithValue(ctx, automationDispatchKey{}, func(requestCtx context.Context) (func(), error) {
		s.automationDispatch.RLock()
		if err := checkPolicy(requestCtx); err != nil {
			s.automationDispatch.RUnlock()
			return nil, err
		}
		return s.automationDispatch.RUnlock, nil
	})
	n := 0
	var errs []error
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return n, err
		}
		if err = checkPolicy(ctx); errors.Is(err, errAutomationPolicyChanged) {
			return n, nil
		} else if err != nil {
			return n, err
		}
		done, err := s.metadataJob(ctx)
		if err != nil {
			return n, err
		}
		// A per-job deadline makes a long provider pause fail its rule at
		// once instead of holding the provider and metadata slots.
		jobCtx, cancel := context.WithTimeout(ctx, automationJobTimeout)
		run, witness, err := s.evaluateAutomationJob(jobCtx, id, order, &queue)
		cancel()
		done()
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		if errors.Is(err, errAutomationPolicyChanged) {
			return n, nil
		}
		if err != nil {
			// Record the failure, so the job takes its turn at the back of the
			// rotation instead of blocking every later pass.
			errs = append(errs, fmt.Errorf("job %d: %w", id, err))
			run = AutomationResult{Job: id, JobRevision: automationUnreadable, Outcome: "review", At: time.Now().UTC()}
			for _, rule := range AutomationRules {
				run.Results = append(run.Results, fail(rule, clip("this job could not be evaluated: "+err.Error())))
			}
			witness = nil
		}
		run.PolicyRevision, run.RulesVersion = p.Revision, AutomationRuleVersion
		if err = s.saveAutomationDryRun(run, witness); errors.Is(err, errAutomationPolicyChanged) {
			return n, nil
		} else if err != nil {
			return n, err
		}
		n++
	}
	return n, errors.Join(errs...)
}

// automationJob bounds the job read and verifies the saved source path.
func (s *Store) automationJob(ctx context.Context, id int64) (Job, error) {
	var raw, source sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT CASE WHEN octet_length(body) <= ?1 THEN body END,
		CASE WHEN octet_length(source) <= ?1 THEN source END FROM jobs WHERE id=?2`, MaxInitialRecordBytes, id).Scan(&raw, &source); err != nil {
		return Job{}, err
	}
	if !raw.Valid {
		return Job{}, errors.New("the saved review is larger than the read limit")
	}
	j, err := decodeJob(id, raw.String)
	if err != nil {
		return Job{}, err
	}
	if !source.Valid || j.Source == "" || j.Source != source.String {
		return Job{}, errJobMembership
	}
	return j, nil
}

// evaluateAutomationJob evaluates every rule. It saves nothing.
func (s *Store) evaluateAutomationJob(ctx context.Context, id int64, order []string, queue *automationQueue) (AutomationResult, *sourceWitness, error) {
	j, err := s.automationJob(ctx, id)
	if err != nil {
		return AutomationResult{}, nil, err
	}
	if j.State != "review" {
		return AutomationResult{}, nil, errors.New("the job left Review")
	}
	run := AutomationResult{Job: j.ID, Source: j.Source, JobRevision: j.Revision, SourceHash: j.SourceHash, At: time.Now().UTC()}
	quiet, witness := s.quietPeriod(ctx, j, run.At)
	tagged := j.identifierMetadata()
	ids := tagged.Identifiers()
	identifiers := identifierRule(j, ids)
	// Ask MusicBrainz only for well-formed identifiers. The client keeps its
	// own pace, cooldown and one-hour cache.
	var release *mbRelease
	var releaseErr error
	if identifiers.Pass {
		var r mbRelease
		if r, releaseErr = s.MusicBrainz.Release(ctx, ids.Release, false); releaseErr == nil {
			release = &r
		} else if errors.Is(releaseErr, errAutomationPolicyChanged) {
			return AutomationResult{}, nil, releaseErr
		}
	} else {
		releaseErr = errors.New("the embedded identifiers did not pass")
	}
	queueRule := s.lidarrRule(ctx, j, queue)
	if errors.Is(queue.err, errAutomationPolicyChanged) {
		return AutomationResult{}, nil, queue.err
	}
	var members []Job
	var memberErr error
	if release != nil || j.Release == nil {
		members, memberErr = s.automationGroup(ctx, j)
	}
	run.Results = []AutomationRuleResult{
		quiet,
		queueRule,
		identifiers,
		catalogueRule(tagged, ids, release, releaseErr),
		durationRule(j, ids, release, releaseErr),
		audioRule(j, ids),
		editionRule(release, releaseErr, members, memberErr),
		coreRule(j, order),
		s.exclusionsRule(j, members, memberErr),
	}
	run.Outcome = "approve"
	for i := range run.Results {
		run.Results[i].Reason = clip(run.Results[i].Reason)
		if !run.Results[i].Pass {
			run.Outcome = "review"
		}
	}
	return run, witness, nil
}

func pass(rule, reason string) AutomationRuleResult { return AutomationRuleResult{rule, true, reason} }
func fail(rule, reason string) AutomationRuleResult { return AutomationRuleResult{rule, false, reason} }

// clip keeps a provider reason bounded on a valid UTF-8 boundary.
func clip(s string) string {
	if len(s) <= automationReasonLimit {
		return s
	}
	s = s[:automationReasonLimit]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

// quietPeriod compares the source file state with the state that an earlier
// evaluation saw. It returns the witness to save, or nil to remove it.
func (s *Store) quietPeriod(ctx context.Context, j Job, now time.Time) (AutomationRuleResult, *sourceWitness) {
	f, err := openRegularMetadata(s.input, j.Source)
	if err != nil {
		return fail(RuleQuietPeriod, "cannot read the source file state: "+err.Error()), nil
	}
	info, err := f.Stat()
	f.Close()
	if err != nil {
		return fail(RuleQuietPeriod, "cannot read the source file state: "+err.Error()), nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fail(RuleQuietPeriod, "the source file state has no inode and change time"), nil
	}
	w := fileWitness(info, st)
	current := &sourceWitness{hash: j.SourceHash, witness: w, first: now}
	// A new quiet period starts only for the bytes that the last scan saw:
	// tags, duration and fingerprint describe those bytes.
	start := func(reason string) (AutomationRuleResult, *sourceWitness) {
		hash, hinfo, err := scanHash(ctx, s.input, j.Source)
		if err != nil {
			return fail(RuleQuietPeriod, "cannot read the source file: "+err.Error()), nil
		}
		if hash != j.SourceHash {
			return fail(RuleQuietPeriod, "the file changed after the last scan; waiting for the next scan"), nil
		}
		if hst, ok := hinfo.Sys().(*syscall.Stat_t); !ok || fileWitness(hinfo, hst) != w {
			return fail(RuleQuietPeriod, "the file changed while it was read; waiting for quiet period"), nil
		}
		return fail(RuleQuietPeriod, reason), current
	}
	var hash, saved, first string
	err = s.db.QueryRow("SELECT CASE WHEN octet_length(source_hash)<=256 THEN source_hash END, CASE WHEN octet_length(witness)<=256 THEN witness END, CASE WHEN octet_length(first_seen)<=64 THEN first_seen END FROM automation_source_witness WHERE job=?", j.ID).Scan(&hash, &saved, &first)
	if errors.Is(err, sql.ErrNoRows) {
		return start("waiting for quiet period: first sighting of this source")
	}
	if err != nil {
		return start("the saved source state cannot be read; waiting for quiet period again")
	}
	seen, err := time.Parse(automationTime, first)
	if err != nil {
		return start("the saved source state is damaged; waiting for quiet period again")
	}
	if hash != j.SourceHash || saved != w {
		return start("the source changed since the last evaluation; waiting for quiet period")
	}
	current.first = seen
	if quiet := now.Sub(seen); quiet < automationQuiet {
		return fail(RuleQuietPeriod, fmt.Sprintf("waiting for quiet period: unchanged for %s of %s", quiet.Truncate(time.Second), automationQuiet)), current
	}
	return pass(RuleQuietPeriod, fmt.Sprintf("unchanged since %s", seen.Format("2006-01-02 15:04 UTC"))), current
}

// fileWitness names the file state that a quiet period compares.
func fileWitness(info fs.FileInfo, st *syscall.Stat_t) string {
	return fmt.Sprintf("size=%d mtime=%d ctime=%d dev=%d ino=%d", info.Size(), info.ModTime().UnixNano(), st.Ctim.Nano(), st.Dev, st.Ino)
}

// automationQueue keeps one validated queue snapshot or its failure per pass.
type automationQueue struct {
	snapshot *lidarrQueueSnapshot
	err      error
}

func (s *Store) lidarrRule(ctx context.Context, j Job, queue *automationQueue) AutomationRuleResult {
	group, problem := s.releaseGroup(j)
	if problem != "" {
		return fail(RuleLidarrQueue, problem)
	}
	if queue.snapshot == nil && queue.err == nil {
		if err := ctx.Err(); err != nil {
			return fail(RuleLidarrQueue, err.Error())
		}
		snapshot, err := s.LidarrQueue.snapshot(ctx)
		if err != nil && ctx.Err() != nil && !errors.Is(err, errAutomationPolicyChanged) {
			return fail(RuleLidarrQueue, err.Error())
		}
		queue.snapshot, queue.err = snapshot, err
	}
	if queue.err != nil {
		return fail(RuleLidarrQueue, queue.err.Error())
	}
	if c := queue.snapshot.check(group); c.Busy {
		return fail(RuleLidarrQueue, fmt.Sprintf("Lidarr is still busy with release group %s: %d queue item(s): %s", group, c.Blocking, strings.Join(c.Titles, "; ")))
	}
	return pass(RuleLidarrQueue, "no Lidarr queue item for release group "+group)
}

// releaseGroup reads the tagged release group, else the one that a Lidarr
// report gave for these source bytes.
func (s *Store) releaseGroup(j Job) (string, string) {
	for _, t := range j.IdentifierTags() {
		if t.Family != "MusicBrainz release group" {
			continue
		}
		if t.Conflict != "" {
			return "", "the release group tag conflicts: " + t.Conflict
		}
		if len(t.Values) == 1 && mbid.MatchString(strings.ToLower(t.Values[0])) {
			return strings.ToLower(t.Values[0]), ""
		}
		return "", "the release group tag is not one MusicBrainz identifier"
	}
	// A redelivery updates its existing row. Sort by receipt time before
	// checking the source evidence. Strip the UTC suffix to sort fractions.
	row := s.db.QueryRow(`SELECT id,`+lidarrPathRead+`,`+lidarrBodyRead+` FROM lidarr_hints
		WHERE octet_length(body) <= ? AND json_valid(body) AND json_extract(body,'$.Relative')=?
		ORDER BY rtrim(json_extract(body,'$.Received'),'Z') DESC, id DESC LIMIT 1`, lidarrHintBodyLimit, j.Source)
	h, err := readLidarrHint(row)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", "no release group: the file has no release group tag and no Lidarr report"
	case err != nil:
		return "", "cannot read the Lidarr report: " + err.Error()
	case h.State != "observed" || h.Observed.IsZero() || h.SourceHash == "" || h.SourceHash != j.SourceHash:
		return "", "no release group: the Lidarr report did not observe this source version"
	case !mbid.MatchString(h.ReleaseGroup):
		return "", "the Lidarr report gives no release group"
	}
	return h.ReleaseGroup, ""
}

// identifierRule needs one valid release, release track and recording, with
// no conflicting tag of the same family.
func identifierRule(j Job, ids Identifiers) AutomationRuleResult {
	if ids.Problem != "" {
		return fail(RuleIdentifiers, ids.Problem)
	}
	var conflicts []string
	for _, t := range j.IdentifierTags() {
		switch t.Family {
		case "MusicBrainz release", "MusicBrainz release track", "MusicBrainz recording":
			if t.Conflict != "" {
				conflicts = append(conflicts, t.Key+": "+t.Conflict)
			}
		}
	}
	if len(conflicts) > 0 {
		return fail(RuleIdentifiers, strings.Join(conflicts, " "))
	}
	return pass(RuleIdentifiers, "release "+ids.Release+", release track "+ids.ReleaseTrack+", recording "+ids.Recording)
}

// catalogueRule checks the tagged release track, recording and position
// against the MusicBrainz release, with the existing evidence comparison.
func catalogueRule(tagged Metadata, ids Identifiers, r *mbRelease, err error) AutomationRuleResult {
	if r == nil {
		return fail(RuleCatalogue, "no MusicBrainz release: "+err.Error())
	}
	var problems []string
	for _, c := range evidence(*r, ids).Checks(tagged.Value, 0) {
		if c.Name == "Source duration" || c.Result == "agrees" {
			continue
		}
		problems = append(problems, fmt.Sprintf("%s %s: ours %q, MusicBrainz %q", c.Name, c.Result, c.Ours, c.Theirs))
	}
	if len(problems) > 0 {
		return fail(RuleCatalogue, strings.Join(problems, "; "))
	}
	return pass(RuleCatalogue, "MusicBrainz lists this release track at the tagged position with the tagged recording")
}

// durationRule compares the duration measured at scan with the track length.
func durationRule(j Job, ids Identifiers, r *mbRelease, err error) AutomationRuleResult {
	if r == nil {
		return fail(RuleDuration, "no MusicBrainz track length: "+err.Error())
	}
	e := evidence(*r, ids)
	switch {
	case j.Duration <= 0:
		return fail(RuleDuration, "no measured duration is saved for this source")
	case !e.Listed || e.Millis <= 0:
		return fail(RuleDuration, "MusicBrainz gives no length for this release track")
	case !durationWithin(e.Millis, j.Duration, automationDurationLimit):
		return fail(RuleDuration, fmt.Sprintf("source %.1f s, MusicBrainz %.1f s: more than 3 s apart", j.Duration, float64(e.Millis)/1000))
	}
	return pass(RuleDuration, fmt.Sprintf("source %.1f s, MusicBrainz %.1f s", j.Duration, float64(e.Millis)/1000))
}

// audioRule uses only the saved fingerprint result for this source version.
func audioRule(j Job, ids Identifiers) AutomationRuleResult {
	f := j.AcoustID
	switch {
	case f == nil || f.At.IsZero() || f.SourceHash != j.SourceHash:
		return fail(RuleAudio, "no fingerprint result for this source")
	case f.Failure != "":
		return fail(RuleAudio, "the fingerprint lookup failed: "+f.Failure)
	case ids.Recording == "":
		return fail(RuleAudio, "no tagged recording to compare")
	}
	best := 0.0
	for _, m := range f.Results {
		if slices.Contains(m.Recordings, ids.Recording) && m.Score > best {
			best = m.Score
		}
	}
	if best < automationMinScore {
		return fail(RuleAudio, fmt.Sprintf("the best fingerprint score for the tagged recording is %.2f; it must be at least %.2f", best, automationMinScore))
	}
	return pass(RuleAudio, fmt.Sprintf("fingerprint score %.2f for the tagged recording", best))
}

// editionRule needs every track of the tagged release exactly once in the
// Review or approved jobs of this folder group, at its position and length.
func editionRule(r *mbRelease, releaseErr error, members []Job, memberErr error) AutomationRuleResult {
	if r == nil {
		return fail(RuleEdition, "no MusicBrainz release: "+releaseErr.Error())
	}
	if !r.titleStructure() {
		return fail(RuleEdition, "MusicBrainz lists an invalid release layout")
	}
	if memberErr != nil {
		return fail(RuleEdition, memberErr.Error())
	}
	members = slices.DeleteFunc(slices.Clone(members), func(m Job) bool {
		return !editionInventoryMember(m)
	})
	byTrack := map[string][]Job{}
	for _, m := range members {
		track := m.identifierMetadata().Identifiers().ReleaseTrack
		byTrack[track] = append(byTrack[track], m)
	}
	var problems []string
	listed := map[string]bool{}
	for _, medium := range r.Media {
		for _, t := range medium.Tracks {
			listed[t.ID] = true
			found := byTrack[t.ID]
			where := fmt.Sprintf("disc %d track %d", medium.Position, t.Position)
			if len(found) != 1 {
				problems = append(problems, fmt.Sprintf("%s: %d jobs, need exactly one", where, len(found)))
				continue
			}
			m := found[0].identifierMetadata()
			disc, _, okDisc := position(m.Value("DISCNUMBER"))
			track, _, okTrack := position(m.Value("TRACKNUMBER"))
			switch {
			case m.Identifiers().Release != r.ID:
				problems = append(problems, fmt.Sprintf("%s: %s is tagged with another release", where, found[0].Source))
			case !okDisc || !okTrack || disc != medium.Position || track != t.Position:
				problems = append(problems, fmt.Sprintf("%s: %s is tagged at disc %q track %q", where, found[0].Source, m.Value("DISCNUMBER"), m.Value("TRACKNUMBER")))
			case t.Length == nil || *t.Length <= 0 || found[0].Duration <= 0:
				problems = append(problems, fmt.Sprintf("%s: no length to compare", where))
			case !durationWithin(*t.Length, found[0].Duration, automationDurationLimit):
				problems = append(problems, fmt.Sprintf("%s: %s is %.1f s, MusicBrainz %.1f s", where, found[0].Source, found[0].Duration, float64(*t.Length)/1000))
			}
		}
	}
	for _, m := range members {
		if !listed[m.identifierMetadata().Identifiers().ReleaseTrack] {
			problems = append(problems, fmt.Sprintf("%s is not a track of this release", m.Source))
		}
	}
	if len(problems) > 5 {
		problems = append(problems[:5], fmt.Sprintf("%d more", len(problems)-5))
	}
	if len(problems) > 0 {
		return fail(RuleEdition, strings.Join(problems, "; "))
	}
	return pass(RuleEdition, fmt.Sprintf("all %d tracks are present once at their positions", len(listed)))
}

func editionInventoryMember(j Job) bool {
	return j.State == "review" || j.Approved != nil && j.State != "replaced" && j.State != "skipped"
}

// automationGroup reads one snapshot and uses the ordinary Review membership
// rules. Limits apply to each read and to the retained group.
func (s *Store) automationGroup(ctx context.Context, j Job) ([]Job, error) {
	var release int64
	if j.Release != nil {
		release = j.Release.ID
	}
	folder := filepath.Dir(j.Source)
	rows, err := s.db.QueryContext(ctx, `SELECT id, CASE WHEN octet_length(source) <= ?1 THEN source END,
		CASE WHEN octet_length(body) <= ?1 THEN body END FROM jobs ORDER BY id`, MaxInitialRecordBytes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []Job
	total := 0
	found := false
	for rows.Next() {
		var id int64
		var source, body sql.NullString
		if err := rows.Scan(&id, &source, &body); err != nil {
			return nil, err
		}
		if !source.Valid || !body.Valid {
			return nil, fmt.Errorf("cannot determine membership of job %d: its source or record exceeds the read limit", id)
		}
		m, err := decodeJob(id, body.String)
		if err == nil {
			m, err = reviewJob(id, source.String, body.String, m, release, id == j.ID)
		}
		if err != nil {
			return nil, fmt.Errorf("cannot determine membership of job %d: %w", id, err)
		}
		if !reviewGroup(m, release, folder) {
			continue
		}
		if id == j.ID {
			found = m.Revision == j.Revision && m.Source == j.Source && m.SourceHash == j.SourceHash && m.State == j.State
		}
		folderPeer := release == 0 && id != j.ID && m.Approved != nil && m.State != "replaced"
		if !editionInventoryMember(m) && !folderPeer {
			continue
		}
		if len(members) >= automationEditionLimit || len(body.String)+len(source.String) > MaxInitialJobBytes-total {
			return nil, errors.New("the group exceeds the safe edition check limit")
		}
		total += len(body.String) + len(source.String)
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("the job changed while checking its group")
	}
	return members, nil
}

// coreRule needs title, track artist, album, album artist and position to
// resolve through the existing priority checks without a conflict.
func coreRule(j Job, order []string) AutomationRuleResult {
	var problems []string
	m := Metadata{Tags: make(map[string][]string, len(Core))}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	if err := m.Validate(); err != nil {
		problems = append(problems, err.Error())
	}
	for _, k := range []string{"TITLE", "ALBUM"} {
		if len(j.Proposed.Tags[k]) > 1 {
			problems = append(problems, fmt.Sprintf("%s holds %d values", k, len(j.Proposed.Tags[k])))
		}
	}
	// The same title and artist resolution checks that approval runs.
	if err := j.checkTitleResolution(order, j.Shown); err != nil {
		problems = append(problems, err.Error())
	}
	if p := j.ArtistResolutionProblem(order); p != "" {
		problems = append(problems, p)
	}
	if j.ITunesAlbumReview() != nil || j.ITunesAlbumArtistReview() != nil {
		problems = append(problems, "an iTunes album review is not evaluated yet")
	}
	if len(problems) > 0 {
		return fail(RuleCore, strings.Join(problems, "; "))
	}
	return pass(RuleCore, "title, artists, album and position resolve without a conflict")
}

// exclusionsRule fails for each case that needs a person. A classical need
// uses the check that manual approval runs. A Chinese conversion choice means
// any saved, previewed or requested choice: manual approval never requires
// one, and without a choice the text is kept.
func (s *Store) exclusionsRule(j Job, members []Job, memberErr error) AutomationRuleResult {
	var problems []string
	if err := checkNoEditionHold(s.db, j.ID); err != nil {
		problems = append(problems, err.Error())
	}
	if j.Approved != nil && j.ApprovedSourceHash != j.SourceHash {
		problems = append(problems, "an approval exists for another source version")
	}
	if len(j.Draft) > 0 || len(j.Corrections()) > 0 {
		problems = append(problems, "the review has a manual correction")
	}
	if j.SkippedSourceHash != "" && j.SkippedSourceHash == j.SourceHash {
		problems = append(problems, "this source was skipped")
	}
	if j.DraftClassical != nil || j.Classical != nil {
		problems = append(problems, "the review has a classical mapping")
	}
	if j.DraftClassification != nil {
		problems = append(problems, errClassificationDraft.Error())
	}
	if j.Pending != nil {
		problems = append(problems, "a publication journal is pending")
	}
	// Approval applies these drafts instead of refusing them, so a review that
	// a person started is never treated as complete.
	for name, started := range map[string]bool{
		"lyrics choice":         j.ChosenLyrics != nil,
		"instrumental decision": j.DraftInstrumental != nil,
		"date choice":           j.DraftDate != nil,
		"genre choice":          j.DraftGenre != nil,
		"edition-only reuse":    len(j.DraftEditionReuse) > 0,
	} {
		if started {
			problems = append(problems, "the review has a started "+name)
		}
	}
	if err := j.checkCollectionEvidence(); err != nil {
		problems = append(problems, err.Error())
	}
	if j.Release == nil {
		if memberErr != nil {
			problems = append(problems, memberErr.Error())
		} else if err := folderAlbumAgrees(j, members); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if err := s.checkTrackArtistClassical(j); err != nil {
		problems = append(problems, "classical mapping needed: "+err.Error())
	}
	if j.hasChineseChoice() {
		problems = append(problems, "the review has a Chinese conversion choice")
	}
	if len(problems) > 0 {
		return fail(RuleExclusions, strings.Join(problems, "; "))
	}
	return pass(RuleExclusions, "no classical mapping, Chinese conversion choice, edition hold, other-source approval, correction or skip")
}

// folderAlbumAgrees applies approval's folder guard to the saved group.
func folderAlbumAgrees(j Job, members []Job) error {
	for _, other := range members {
		if other.ID == j.ID || other.Approved == nil || other.State == "replaced" {
			continue
		}
		for _, k := range []string{"ALBUM", "ALBUMARTIST"} {
			values := strings.Split(j.Shown(k), "\n")
			if !j.Fresh() && slices.Equal(j.Approved.Tags[k], values) {
				continue
			}
			if !slices.Equal(other.Approved.Tags[k], values) {
				return fmt.Errorf("%s must agree with approved track %s", k, other.Source)
			}
		}
	}
	return nil
}

// hasChineseChoice reports a saved, previewed or requested Chinese
// conversion choice for any field.
func (j Job) hasChineseChoice() bool {
	return j.FirstChineseTitle != nil || j.FirstChineseArtist != nil || j.FirstChineseAlbumTitle != nil || j.FirstChineseAlbumArtist != nil ||
		j.FirstChineseGenre != nil ||
		j.FirstChinesePreview != nil || j.FirstChineseArtistPreview != nil || j.FirstChineseAlbumTitlePreview != nil || j.FirstChineseAlbumArtistPreview != nil ||
		j.FirstChineseRequest != nil || j.FirstChineseArtistRequest != nil || j.FirstChineseAlbumTitleRequest != nil || j.FirstChineseAlbumArtistRequest != nil
}

// saveAutomationDryRun writes the witness and the result in one transaction,
// only while the same dry-run policy is saved.
func (s *Store) saveAutomationDryRun(run AutomationResult, w *sourceWitness) error {
	results, err := json.Marshal(run.Results)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Take the writer lock before the policy read.
	if _, err = tx.Exec("DELETE FROM automation_dry_runs WHERE 0"); err != nil {
		return err
	}
	p, err := readAutomationPolicy(context.Background(), tx)
	if err != nil {
		return err
	}
	if !p.DryRun() || p.Revision != run.PolicyRevision {
		return errAutomationPolicyChanged
	}
	if w == nil {
		_, err = tx.Exec("DELETE FROM automation_source_witness WHERE job=?", run.Job)
	} else {
		_, err = tx.Exec(`INSERT INTO automation_source_witness(job,source_hash,witness,first_seen) VALUES(?,?,?,?)
			ON CONFLICT(job) DO UPDATE SET source_hash=excluded.source_hash, witness=excluded.witness, first_seen=excluded.first_seen`,
			run.Job, w.hash, w.witness, w.first.UTC().Format(automationTime))
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO automation_dry_runs(job,job_revision,source_hash,policy_revision,rules_version,at,outcome,results) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(job) DO UPDATE SET job_revision=excluded.job_revision, source_hash=excluded.source_hash, policy_revision=excluded.policy_revision,
		rules_version=excluded.rules_version, at=excluded.at, outcome=excluded.outcome, results=excluded.results`,
		run.Job, run.JobRevision, run.SourceHash, run.PolicyRevision, run.RulesVersion, run.At.UTC().Format(automationTime), run.Outcome, string(results)); err != nil {
		return err
	}
	return tx.Commit()
}

// AutomationDryRuns reads one page of results after the given job ID. A nil
// cursor starts at the first result. Result counts apply to this page.
func (s *Store) AutomationDryRuns(after *int64) (AutomationDryRunReport, error) {
	out := AutomationDryRunReport{After: after}
	var err error
	if out.Policy, err = s.AutomationPolicy(); err != nil {
		return out, err
	}
	readable := fmt.Sprintf("octet_length(j.body) <= %d AND json_valid(j.body)", MaxInitialRecordBytes)
	args := []any{automationResultsLimit}
	where := ""
	if after != nil {
		where = " WHERE d.job>?"
		args = append(args, *after)
	}
	args = append(args, automationReportLimit+1)
	rows, err := s.db.Query(`SELECT d.job, d.job_revision, CASE WHEN octet_length(d.source_hash)<=256 THEN d.source_hash END,
		d.policy_revision, d.rules_version, CASE WHEN octet_length(d.at)<=64 THEN d.at END, d.outcome,
		CASE WHEN octet_length(d.results)<=? THEN d.results END,
		CASE WHEN octet_length(j.source)<=4096 THEN j.source END,
		CASE WHEN `+readable+` THEN json_extract(j.body,'$.Revision') END,
		CASE WHEN `+readable+` AND octet_length(json_extract(j.body,'$.SourceHash'))<=256 THEN json_extract(j.body,'$.SourceHash') END,
		CASE WHEN `+readable+` AND octet_length(json_extract(j.body,'$.State'))<=64 THEN json_extract(j.body,'$.State') END
		FROM automation_dry_runs d LEFT JOIN jobs j ON j.id=d.job`+where+` ORDER BY d.job LIMIT ?`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	waiting := map[string]int{}
	for rows.Next() {
		if len(out.Runs) == automationReportLimit {
			last := out.Runs[len(out.Runs)-1].Job
			out.NextAfter = &last
			break
		}
		var r AutomationResult
		var hash, at, results, source, currentHash, state sql.NullString
		var revision sql.NullInt64
		if err = rows.Scan(&r.Job, &r.JobRevision, &hash, &r.PolicyRevision, &r.RulesVersion, &at, &r.Outcome, &results, &source, &revision, &currentHash, &state); err != nil {
			return out, err
		}
		if !hash.Valid || !at.Valid || !results.Valid {
			return out, fmt.Errorf("the dry-run result of job %d exceeds the read limit", r.Job)
		}
		r.SourceHash, r.Source = hash.String, source.String
		if r.At, err = time.Parse(automationTime, at.String); err != nil {
			return out, fmt.Errorf("the dry-run result of job %d is damaged: %w", r.Job, err)
		}
		if r.Results, err = decodeAutomationResults(results.String); err != nil {
			return out, fmt.Errorf("the dry-run result of job %d is damaged: %w", r.Job, err)
		}
		switch {
		case r.JobRevision == automationUnreadable:
		case !revision.Valid || !state.Valid:
			r.Stale = "the job is no longer saved or is too large to read"
		case state.String != "review":
			r.Stale = "the job left Review"
		case !currentHash.Valid || currentHash.String != r.SourceHash:
			r.Stale = "the source changed"
		case revision.Int64 != int64(r.JobRevision):
			r.Stale = "the review changed"
		case r.RulesVersion != AutomationRuleVersion:
			r.Stale = "the rules changed"
		case r.PolicyRevision != out.Policy.Revision:
			r.Stale = "the automation policy changed"
		}
		switch {
		case r.JobRevision == automationUnreadable:
			out.Unreadable++
		case r.Stale != "":
			out.Stale++
		case r.Outcome == "approve":
			out.Approve++
		default:
			for _, x := range r.Results {
				if !x.Pass {
					waiting[x.Rule]++
				}
			}
		}
		out.Runs = append(out.Runs, r)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	for _, rule := range AutomationRules {
		out.Waiting = append(out.Waiting, AutomationRuleCount{rule, waiting[rule]})
	}
	// Release the single connection before reading the global counts.
	if err = rows.Close(); err != nil {
		return out, err
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM jobs WHERE ` + fmt.Sprintf(automationReview, "") + `
		AND id NOT IN (SELECT job FROM automation_dry_runs)`).Scan(&out.Pending); err != nil {
		return out, err
	}
	err = s.db.QueryRow("SELECT count(*) FROM jobs WHERE octet_length(body) > ?", MaxInitialRecordBytes).Scan(&out.TooLarge)
	return out, err
}

// decodeAutomationResults accepts only the known rules, once each, in order.
func decodeAutomationResults(raw string) ([]AutomationRuleResult, error) {
	d := json.NewDecoder(bytes.NewReader([]byte(raw)))
	d.DisallowUnknownFields()
	var out []AutomationRuleResult
	if err := d.Decode(&out); err != nil {
		return nil, err
	}
	if d.More() {
		return nil, errors.New("trailing data")
	}
	if len(out) != len(AutomationRules) {
		return nil, errors.New("unexpected rules")
	}
	for i, r := range out {
		if r.Rule != AutomationRules[i] {
			return nil, errors.New("unexpected rules")
		}
	}
	return out, nil
}
