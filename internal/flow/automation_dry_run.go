package flow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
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
	AutomationDryRunLimit           = 20
	automationJobTimeout            = 2 * time.Minute // one job, including a first-sighting hash
	automationPassTimeout           = 5 * time.Minute // one pass; later jobs wait for the next pass
	automationQuiet                 = 10 * time.Minute
	automationMinScore              = 0.90
	automationDurationLimit         = 3000     // milliseconds
	automationEditionLimit          = 200      // matching jobs retained for one edition check
	automationMembershipPage        = 16       // release the database connection between pages
	automationMembershipRecordLimit = 16 << 20 // read an oversized membership record one at a time
	automationReportLimit           = 1000     // rows shown on the page
	automationReasonLimit           = 1024     // bytes kept of one reason
	automationResultsLimit          = 64 << 10
	automationTime                  = "2006-01-02T15:04:05.000000000Z"
)

// One row a job keeps the latest result; one row a job keeps the source
// witness of the quiet period. Neither table changes a job.
const automationDryRunSchema = `
CREATE TABLE IF NOT EXISTS automation_dry_runs(job INTEGER PRIMARY KEY, job_revision INTEGER NOT NULL, source_hash TEXT NOT NULL,
	policy_revision INTEGER NOT NULL, rules_version INTEGER NOT NULL, at TEXT NOT NULL,
	outcome TEXT NOT NULL CHECK(outcome IN ('approve','review')), results TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS automation_active_runs(job INTEGER PRIMARY KEY, job_revision INTEGER NOT NULL, source_hash TEXT NOT NULL,
 policy_revision INTEGER NOT NULL, rules_version INTEGER NOT NULL, at TEXT NOT NULL,
 outcome TEXT NOT NULL CHECK(outcome IN ('approve','review')), results TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS automation_applied(id INTEGER PRIMARY KEY, job INTEGER NOT NULL, lifetime INTEGER NOT NULL, job_revision INTEGER NOT NULL,
 source_hash TEXT NOT NULL, policy_revision INTEGER NOT NULL, rules_version INTEGER NOT NULL, at TEXT NOT NULL, results TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS automation_applied_track ON automation_applied(lifetime,id);
CREATE TABLE IF NOT EXISTS automation_source_witness(job INTEGER PRIMARY KEY, source_hash TEXT NOT NULL, witness TEXT NOT NULL, first_seen TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS automation_membership_revision(id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(typeof(revision)='integer'));
INSERT OR IGNORE INTO automation_membership_revision VALUES(1,0);
CREATE TRIGGER IF NOT EXISTS automation_membership_insert AFTER INSERT ON jobs BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_membership_update AFTER UPDATE ON jobs WHEN OLD.id!=NEW.id OR OLD.source!=NEW.source OR OLD.body!=NEW.body BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_membership_delete AFTER DELETE ON jobs BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
-- These saved inputs can change Exclusions without updating a job row.
CREATE TRIGGER IF NOT EXISTS automation_hold_insert AFTER INSERT ON edition_capacity_holds BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_hold_update AFTER UPDATE ON edition_capacity_holds WHEN OLD.job!=NEW.job OR OLD.body_hash!=NEW.body_hash OR OLD.cause!=NEW.cause BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_hold_delete AFTER DELETE ON edition_capacity_holds BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_composer_insert AFTER INSERT ON release_composers BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_composer_update AFTER UPDATE ON release_composers WHEN OLD.release!=NEW.release OR OLD.body!=NEW.body BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_composer_delete AFTER DELETE ON release_composers BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_hint_insert AFTER INSERT ON lidarr_hints BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_hint_update AFTER UPDATE ON lidarr_hints WHEN OLD.id!=NEW.id OR OLD.path!=NEW.path OR OLD.body!=NEW.body BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TRIGGER IF NOT EXISTS automation_hint_delete AFTER DELETE ON lidarr_hints BEGIN
 UPDATE automation_membership_revision SET revision=revision+1 WHERE id=1;
END;
CREATE TABLE IF NOT EXISTS automation_run_basis(job INTEGER PRIMARY KEY, at TEXT NOT NULL, membership_revision INTEGER NOT NULL, priority_version TEXT NOT NULL);
`

// AutomationRuleResult is the result of one rule for one job.
type AutomationRuleResult struct {
	Rule   string `json:"rule"`
	Pass   bool   `json:"pass"`
	Reason string `json:"reason"`
}

// AutomationResult is the latest saved evaluation of one job. Stale records a
// detected change or missing evidence about the inputs used at evaluation.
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
	approval       *automationApproval
}

// AutomationRuleCount counts saved evaluations with a failed rule and no detected change.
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
var errAutomationBasisChanged = errors.New("saved jobs, Lidarr reports or source priority changed during the dry-run pass")

const automationMembershipRevision = "SELECT revision FROM automation_membership_revision WHERE id=1"

type automationBasis struct {
	membership int64
	priority   string
}

// Prefer the current key spelling and accept legacy casing when it is absent.
const automationSavedState = `COALESCE(json_extract(%[1]sbody,'$.State'),
	(SELECT value FROM json_each(%[1]sbody) WHERE lower(replace(key,'ſ','s'))='state' LIMIT 1))`

// Check the read limit before SQLite parses a saved job.
var automationReview = "CASE WHEN octet_length(%[1]sbody) <= " + fmt.Sprint(MaxInitialRecordBytes) +
	" AND json_valid(%[1]sbody) THEN " + automationSavedState + "='review' END"

// Use the same validation in shared readers with the pass deadline.
type automationQueries struct {
	ctx context.Context
	albumReadQuery
}

func (q automationQueries) QueryRow(query string, args ...any) *sql.Row {
	return q.QueryRowContext(q.ctx, query, args...)
}

func (q automationQueries) Query(query string, args ...any) (*sql.Rows, error) {
	return q.QueryContext(q.ctx, query, args...)
}

// automationUnreadable marks a result row of a job that could not be
// evaluated; such a row is neither current nor stale.
const automationUnreadable = -1

// sourceWitness is the file state a quiet period compares.
type sourceWitness struct {
	hash, witness string
	first         time.Time
}

// EvaluateAutomation runs a bounded pass for the saved policy.
func (s *Store) EvaluateAutomation(ctx context.Context) (int, error) {
	p, err := readAutomationPolicy(ctx, s.db)
	if err != nil || !p.evaluates() {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, automationPassTimeout)
	defer cancel()
	table := "automation_dry_runs"
	// The dry run remembers each source that it read, until the file changes or
	// the app stops. Automatic intake approves, so it remembers for one pass only.
	reads := s.dryRunReads
	if p.Active() {
		table = "automation_active_runs"
		reads = nil
	}
	if reads == nil {
		reads = map[string]earlyHash{}
	}
	if !p.Active() {
		s.dryRunReads = reads
	}
	ctx = context.WithValue(ctx, statWitnessKey{}, &statWitness{db: s.db, seen: reads})
	// Drop results and witnesses for jobs that left Review.
	review := "SELECT id FROM jobs WHERE " + fmt.Sprintf(automationReview, "")
	for _, table := range []string{table, "automation_source_witness", "automation_run_basis"} {
		if _, err = s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE job NOT IN ("+review+")"); err != nil {
			return 0, err
		}
	}
	// Never-evaluated jobs come first, oldest first; then the least recently
	// evaluated, so a quiet period completes when more than one pass is needed.
	var basis automationBasis
	if err = s.db.QueryRowContext(ctx, automationMembershipRevision).Scan(&basis.membership); err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT j.id FROM jobs j LEFT JOIN `+table+` d ON d.job=j.id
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
	if len(ids) == 0 {
		return 0, nil
	}
	settings, _, err := readSettingsUsing(automationQueries{ctx, s.db})
	if err != nil {
		return 0, err
	}
	basis.priority = settings.PriorityVersion()
	type candidate struct {
		id  int64
		job Job
		err error
	}
	candidates := make([]candidate, 0, len(ids))
	groups := map[automationGroupKey]*automationGroup{}
	for _, id := range ids {
		j, err := s.automationJob(ctx, id)
		if err == nil && j.State != "review" {
			err = errors.New("the job left Review")
		}
		candidates = append(candidates, candidate{id, j, err})
		if err == nil {
			key := automationGroupOf(j)
			g := groups[key]
			if g == nil {
				g = &automationGroup{}
				groups[key] = g
			}
			g.complete = g.complete || j.Release != nil && (j.DraftRelease != nil || j.ITunesEditionDraft() != nil)
		}
	}
	membershipErr := s.readAutomationGroups(ctx, groups)
	var membership int64
	if err = s.db.QueryRowContext(ctx, automationMembershipRevision).Scan(&membership); err != nil {
		return 0, err
	}
	if membership != basis.membership {
		return 0, nil
	}
	var queue automationQueue
	checkPolicy := func(ctx context.Context) error {
		now, err := readAutomationPolicy(ctx, s.db)
		if err != nil {
			return err
		}
		if !now.evaluates() || now.Mode != p.Mode || now.Revision != p.Revision {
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
		var current int64
		if err := s.db.QueryRowContext(requestCtx, automationMembershipRevision).Scan(&current); err != nil {
			s.automationDispatch.RUnlock()
			return nil, err
		}
		if current != basis.membership {
			s.automationDispatch.RUnlock()
			return nil, errAutomationBasisChanged
		}
		return s.automationDispatch.RUnlock, nil
	})
	n := 0
	var errs []error
	for _, candidate := range candidates {
		if err = ctx.Err(); err != nil {
			return n, err
		}
		if err = checkPolicy(ctx); errors.Is(err, errAutomationPolicyChanged) {
			return n, nil
		} else if err != nil {
			return n, err
		}
		var run AutomationResult
		var witness *sourceWitness
		if err = candidate.err; err == nil {
			done, slotErr := s.metadataJob(ctx)
			if slotErr != nil {
				return n, slotErr
			}
			// A per-job deadline bounds the time spent in provider and metadata slots.
			jobCtx, cancel := context.WithTimeout(ctx, automationJobTimeout)
			run, witness, err = s.evaluateAutomationJob(jobCtx, candidate.job, settings, basis.membership, &queue,
				groups[automationGroupOf(candidate.job)], membershipErr)
			if err == nil && run.Outcome == "approve" {
				err = jobCtx.Err()
			}
			cancel()
			done()
		}
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		if errors.Is(err, errAutomationPolicyChanged) || errors.Is(err, errAutomationBasisChanged) {
			return n, nil
		}
		if err != nil {
			// Record the failure, so the job takes its turn at the back of the
			// rotation instead of blocking every later pass.
			errs = append(errs, fmt.Errorf("job %d: %w", candidate.id, err))
			run = AutomationResult{Job: candidate.id, JobRevision: automationUnreadable, Outcome: "review", At: time.Now().UTC()}
			for _, rule := range AutomationRules {
				run.Results = append(run.Results, fail(rule, clip("this job could not be evaluated: "+err.Error())))
			}
			witness = nil
		}
		run.PolicyRevision, run.RulesVersion = p.Revision, AutomationRuleVersion
		if p.Active() && run.Outcome == "approve" && candidate.job.Approved != nil {
			run.Results[len(run.Results)-1] = fail(RuleExclusions, "automatic intake only handles first approvals")
			run.Outcome, run.approval = "review", nil
		}
		if p.Active() && run.Outcome == "approve" {
			err := s.verifyAutomationReleaseGroup(ctx, candidate.job)
			if errors.Is(err, errAutomationPolicyChanged) || errors.Is(err, errAutomationBasisChanged) {
				return n, nil
			}
			for i := range run.Results {
				if run.Results[i].Rule == RuleLidarrQueue {
					if err != nil {
						run.Results[i] = fail(RuleLidarrQueue, clip(err.Error()))
					} else {
						run.Results[i].Reason += "; the release group matches MusicBrainz"
					}
				}
			}
			if err != nil {
				run.Outcome, run.approval = "review", nil
			}
		}
		if err = s.saveAutomationEvaluation(ctx, run, witness, basis, p.Mode); errors.Is(err, errAutomationPolicyChanged) || errors.Is(err, errAutomationBasisChanged) {
			return n, nil
		} else if err != nil {
			return n, err
		}
		n++
		if p.Active() && run.Outcome == "approve" {
			if err = s.applyAutomation(ctx, run, witness, basis); errors.Is(err, errAutomationPolicyChanged) || errors.Is(err, errAutomationBasisChanged) {
				return n, nil
			} else if err != nil {
				return n, err
			}
			// Saving the approval changes the membership generation.
			return n, errors.Join(errs...)
		}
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
func (s *Store) evaluateAutomationJob(ctx context.Context, j Job, settings Settings, membership int64, queue *automationQueue, group *automationGroup, membershipErr error) (AutomationResult, *sourceWitness, error) {
	run := AutomationResult{Job: j.ID, Source: j.Source, JobRevision: j.Revision, SourceHash: j.SourceHash, At: time.Now().UTC()}
	quiet, witness := s.quietPeriod(ctx, j, run.At)
	tagged := j.matchFields(j.identifierMetadata())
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
		members, memberErr = group.forJob(j, membershipErr)
	}
	run.Results = []AutomationRuleResult{
		quiet,
		queueRule,
		identifiers,
		catalogueRule(tagged, ids, release, releaseErr),
		durationRule(j, ids, release, releaseErr),
		audioRule(j, ids),
		editionRule(release, releaseErr, members, memberErr),
		coreRule(j, settings.Priority),
		s.exclusionsRule(ctx, j, members, memberErr),
	}
	fingerprint := j.AcoustID
	if !j.fingerprintExcluded() && !currentFingerprint(j) && s.AcoustID.Ready() {
		ready := true
		for _, rule := range run.Results {
			ready = ready && (rule.Pass || rule.Rule == RuleAudio)
		}
		if ready {
			var err error
			fingerprint, err = s.automationFingerprint(ctx, j, witness.witness)
			if errors.Is(err, errAutomationPolicyChanged) {
				return AutomationResult{}, nil, err
			}
			for i, rule := range run.Results {
				if rule.Rule == RuleAudio {
					if err != nil {
						run.Results[i] = fail(RuleAudio, "fingerprint lookup: "+err.Error())
					} else {
						j.AcoustID = fingerprint
						run.Results[i] = audioRule(j, ids)
					}
					break
				}
			}
		}
	}
	run.Outcome = "approve"
	for i := range run.Results {
		run.Results[i].Reason = clip(run.Results[i].Reason)
		if !run.Results[i].Pass {
			run.Outcome = "review"
		}
	}
	if run.Outcome == "approve" {
		err := s.checkAutomationApproval(ctx, j, settings, membership, group, evidence(*release, ids), fingerprint, run.At, &run.approval)
		if errors.Is(err, errAutomationBasisChanged) {
			return AutomationResult{}, nil, err
		}
		// Recheck the quiet-period observation after construction and the read
		// guards. A same-byte rewrite also restarts the quiet period.
		seen, witnessErr := s.automationFileWitness(j.Source)
		if witnessErr != nil || seen != witness.witness {
			witness = nil
			err = errors.Join(errors.New("the source changed during the dry-run pass"), err)
		}
		if err != nil {
			run.Results[len(run.Results)-1] = fail(RuleExclusions, clip("approval check: "+err.Error()))
			run.Outcome = "review"
		} else {
			run.Results[len(run.Results)-1] = pass(RuleExclusions, "approval construction and save guards passed on the observed inputs")
		}
	}
	return run, witness, nil
}

func (s *Store) checkAutomationApproval(ctx context.Context, j Job, settings Settings, membership int64, g *automationGroup, catalogue Evidence, fingerprint *Fingerprint, at time.Time, approval **automationApproval) error {
	// Decode a new copy so approval cannot mutate values in the group snapshot.
	candidate, err := decodeJob(j.ID, g.raw[j.ID])
	if err != nil {
		return err
	}
	// Use the reviewed core values and saved profile. Apply no new identifier
	// or designation permissions. The completion and identity rules above
	// supply the hypothetical consent for this observation.
	metadata := automationCore(candidate)
	metadata.Verified = candidate.identifierMetadata().Verified
	catalogue.SourceHash, catalogue.At = candidate.SourceHash, at
	audio := *fingerprint
	candidate.AcoustID = &audio
	group := &approvalGroupSnapshot{jobs: g.members, raw: g.raw}
	view := &Store{db: s.db, input: s.input, output: s.output, settings: settings}
	files := map[automationObservedPath]fs.FileInfo{}
	ctx = context.WithValue(ctx, hashObservationKey{}, func(root *os.Root, path string, info fs.FileInfo) {
		key := automationObservedPath{root, path}
		if _, seen := files[key]; !seen {
			files[key] = info
		}
	})
	for _, member := range g.members {
		if !editionInventoryMember(member) || member.ID == j.ID {
			continue
		}
		hash, info, err := scanHash(ctx, s.input, member.Source)
		if err != nil || hash != member.SourceHash {
			return fmt.Errorf("edition member %s changed or is unreadable", member.Source)
		}
		files[automationObservedPath{s.input, member.Source}] = info
	}
	if err := view.constructApprovalObserved(ctx, &candidate, j.Revision, metadata,
		"Automatic intake: quiet source, clear Lidarr queue, complete edition, and matching catalogue and audio evidence.",
		!j.Fresh(), true, true, true, j.Profile, g.members, nil, false, group, nil, &catalogue); err != nil {
		return err
	}
	// Hashing above holds neither the Store lock nor a database connection.
	// Read all save guards in one snapshot, then recheck the generation in the
	// separate report transaction. Never take the approval writer path.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current int64
	if err := tx.QueryRowContext(ctx, automationMembershipRevision).Scan(&current); err != nil {
		return err
	}
	if current != membership {
		return errAutomationBasisChanged
	}
	if err := checkJobSaveGuards(automationQueries{ctx, tx}, nil, &candidate); err != nil {
		return err
	}
	next, body, err := prepareJobSave(candidate)
	if err != nil {
		return err
	}
	if err := checkJobSaveSize(next, body); err != nil {
		return err
	}
	if err := tx.Rollback(); err != nil {
		return err
	}
	for file, before := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := regularFileInfo(file.root, file.path)
		if err != nil || !sameSource(before, info) {
			return fmt.Errorf("%s changed after its approval hash check", file.path)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	*approval = &automationApproval{candidate: candidate, files: files, identity: catalogue.Identifiers}
	return nil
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
	w, err := s.automationFileWitness(j.Source)
	if err != nil {
		return fail(RuleQuietPeriod, "cannot read the source file state: "+err.Error()), nil
	}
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
	err = s.db.QueryRowContext(ctx, "SELECT CASE WHEN octet_length(source_hash)<=256 THEN source_hash END, CASE WHEN octet_length(witness)<=256 THEN witness END, CASE WHEN octet_length(first_seen)<=64 THEN first_seen END FROM automation_source_witness WHERE job=?", j.ID).Scan(&hash, &saved, &first)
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

func (s *Store) automationFileWitness(source string) (string, error) {
	info, err := regularFileInfo(s.input, source)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("the source file state has no inode and change time")
	}
	return fileWitness(info, st), nil
}

func regularFileInfo(root *os.Root, path string) (fs.FileInfo, error) {
	f, err := openRegularMetadata(root, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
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
	group, problem := s.releaseGroup(ctx, j)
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
	c := queue.snapshot.check(group)
	if c.Busy && c.Blocking == c.Unknown {
		return fail(RuleLidarrQueue, fmt.Sprintf("Lidarr has %d queue item(s) without album data, so nobody can know if they belong to release group %s: %s. Finish or remove them in Lidarr; until then they hold back each track", c.Unknown, group, strings.Join(c.Titles, "; ")))
	}
	if c.Busy {
		return fail(RuleLidarrQueue, fmt.Sprintf("Lidarr is still busy with release group %s: %d queue item(s): %s", group, c.Blocking-c.Unknown, strings.Join(c.Titles, "; ")))
	}
	return pass(RuleLidarrQueue, "no Lidarr queue item for release group "+group)
}

// releaseGroup reads the tagged release group, else the one that a Lidarr
// report gave for these source bytes.
func (s *Store) releaseGroup(ctx context.Context, j Job) (string, string) {
	for _, t := range j.IdentifierTags() {
		if t.Family != "MusicBrainz release group" || j.MatchExcluded(t.Key) {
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
	row := s.db.QueryRowContext(ctx, `SELECT id,`+lidarrPathRead+`,`+lidarrBodyRead+` FROM lidarr_hints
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
		if j.MatchExcluded(t.Key) {
			continue
		}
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
	case j.MatchExcluded("DURATION"):
		return fail(RuleDuration, "Duration is excluded from matching.")
	case j.Duration <= 0:
		return fail(RuleDuration, "no measured duration is saved for this source")
	case !e.Listed || e.Millis <= 0:
		return fail(RuleDuration, "MusicBrainz gives no length for this release track")
	case !durationWithin(e.Millis, j.Duration, automationDurationLimit):
		return fail(RuleDuration, fmt.Sprintf("source %.1f s, MusicBrainz %.1f s: more than 3 s apart", j.Duration, float64(e.Millis)/1000))
	}
	return pass(RuleDuration, fmt.Sprintf("source %.1f s, MusicBrainz %.1f s", j.Duration, float64(e.Millis)/1000))
}

func currentFingerprint(j Job) bool {
	return j.AcoustID != nil && !j.AcoustID.At.IsZero() && j.AcoustID.SourceHash == j.SourceHash
}

// audioRule compares fingerprint evidence bound to this source version.
func audioRule(j Job, ids Identifiers) AutomationRuleResult {
	if j.fingerprintExcluded() {
		return fail(RuleAudio, "Fingerprint or duration is excluded from matching.")
	}
	f := j.AcoustID
	switch {
	case !currentFingerprint(j):
		return fail(RuleAudio, "no fingerprint result for this source")
	case f.Failure != "":
		return fail(RuleAudio, "the fingerprint lookup failed: "+f.Failure)
	case ids.Recording == "":
		return fail(RuleAudio, "no tagged recording to compare")
	}
	best := 0.0
	competing := false
	for _, m := range f.Results {
		if m.Score >= automationMinScore && slices.ContainsFunc(m.Recordings, func(id string) bool { return id != ids.Recording }) {
			competing = true
		}
		if slices.Contains(m.Recordings, ids.Recording) && m.Score > best {
			best = m.Score
		}
	}
	if best < automationMinScore {
		return fail(RuleAudio, fmt.Sprintf("the best fingerprint score for the tagged recording is %.2f; it must be at least %.2f", best, automationMinScore))
	}
	if competing {
		return fail(RuleAudio, "the fingerprint also matches a different recording at or above the score threshold")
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
		track := m.matchFields(m.identifierMetadata()).Identifiers().ReleaseTrack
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
			m := found[0].matchFields(found[0].identifierMetadata())
			disc, _, okDisc := position(m.Value("DISCNUMBER"))
			track, _, okTrack := position(m.Value("TRACKNUMBER"))
			switch {
			case m.Identifiers().Release != r.ID:
				problems = append(problems, fmt.Sprintf("%s: %s is tagged with another release", where, found[0].Source))
			case !okDisc || !okTrack || disc != medium.Position || track != t.Position:
				problems = append(problems, fmt.Sprintf("%s: %s is tagged at disc %q track %q", where, found[0].Source, m.Value("DISCNUMBER"), m.Value("TRACKNUMBER")))
			case found[0].MatchExcluded("DURATION") || t.Length == nil || *t.Length <= 0 || found[0].Duration <= 0:
				problems = append(problems, fmt.Sprintf("%s: no length to compare", where))
			case !durationWithin(*t.Length, found[0].Duration, automationDurationLimit):
				problems = append(problems, fmt.Sprintf("%s: %s is %.1f s, MusicBrainz %.1f s", where, found[0].Source, found[0].Duration, float64(*t.Length)/1000))
			}
		}
	}
	for _, m := range members {
		if !listed[m.matchFields(m.identifierMetadata()).Identifiers().ReleaseTrack] {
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

type automationGroupKey struct {
	release int64
	folder  string
}

func automationGroupOf(j Job) automationGroupKey {
	if j.Release != nil {
		return automationGroupKey{release: j.Release.ID}
	}
	return automationGroupKey{folder: filepath.Dir(j.Source)}
}

type automationGroup struct {
	members  []Job
	raw      map[int64]string
	complete bool // a draft uses even peers without approval
	bytes    int
	err      error
}

func (g *automationGroup) forJob(j Job, membershipErr error) ([]Job, error) {
	if membershipErr != nil {
		return nil, membershipErr
	}
	if g.err != nil {
		return nil, g.err
	}
	for _, m := range g.members {
		if m.ID == j.ID && m.Revision == j.Revision && m.Source == j.Source && m.SourceHash == j.SourceHash && m.State == j.State {
			return g.members, nil
		}
	}
	return nil, errors.New("the job changed while checking its group")
}

// Read only the groups this pass needs. Validate every row before filtering:
// unreadable membership can hide a peer in any group. The caller checks the
// saved revision after this paged read and again in the result transaction.
func (s *Store) readAutomationGroups(ctx context.Context, groups map[automationGroupKey]*automationGroup) error {
	if len(groups) == 0 {
		return nil
	}
	for after := int64(math.MinInt64); ; {
		rows, err := s.automationMembershipPage(ctx, after)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !row.body.Valid && row.source.Valid {
				// The page stays small. Decode larger records separately before
				// deciding whether they belong to a retained group.
				if err := s.db.QueryRowContext(ctx, `SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?`,
					automationMembershipRecordLimit, row.id).Scan(&row.body); err != nil {
					return err
				}
			}
			if !row.source.Valid || !row.body.Valid {
				return fmt.Errorf("cannot determine membership of job %d: its source or record exceeds the read limit", row.id)
			}
			m, err := decodeJob(row.id, row.body.String)
			if err == nil {
				m, err = reviewJob(row.id, row.source.String, row.body.String, m, 0, false)
			}
			if err != nil {
				return fmt.Errorf("cannot determine membership of job %d: %w", row.id, err)
			}
			key := automationGroupOf(m)
			g := groups[key]
			if g == nil || g.err != nil {
				continue
			}
			if err := rejectRepeatedLayoutFields([]byte(row.body.String), "State", "Approved", "ApprovedSourceHash", "SourceHash", "Proposed"); err != nil {
				g.err = fmt.Errorf("cannot determine membership of job %d: %w", row.id, err)
				continue
			}
			if key.release != 0 {
				// Unknown membership fields matter only to recipients in this release.
				if _, err := reviewJob(row.id, row.source.String, row.body.String, m, key.release, false); err != nil {
					g.err = fmt.Errorf("cannot determine membership of job %d: %w", row.id, err)
					continue
				}
			}
			approvalPeer := m.Approved != nil && (key.release != 0 || m.State != "replaced")
			if !editionInventoryMember(m) && !approvalPeer && !g.complete {
				continue
			}
			size := len(row.source.String) + len(row.body.String)
			if len(g.members) >= automationEditionLimit || size > MaxInitialJobBytes-g.bytes {
				g.err = errors.New("the group exceeds the safe edition check limit")
				g.members, g.raw = nil, nil
				continue
			}
			g.bytes += size
			g.members = append(g.members, m)
			if g.raw == nil {
				g.raw = map[int64]string{}
			}
			g.raw[m.ID] = row.body.String
		}
		if len(rows) < automationMembershipPage || rows[len(rows)-1].id == math.MaxInt64 {
			for _, g := range groups {
				slices.Reverse(g.members) // ordinary approval reads descending job ID
			}
			return nil
		}
		after = rows[len(rows)-1].id + 1
	}
}

type automationMembershipRow struct {
	id           int64
	source, body sql.NullString
}

// Return the connection before decoding and retaining group members.
func (s *Store) automationMembershipPage(ctx context.Context, from int64) ([]automationMembershipRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, CASE WHEN octet_length(source) <= ?1 THEN source END,
		CASE WHEN octet_length(body) <= ?1 THEN body END FROM jobs WHERE id>=?2 ORDER BY id LIMIT ?3`,
		MaxInitialRecordBytes, from, automationMembershipPage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []automationMembershipRow
	for rows.Next() {
		var row automationMembershipRow
		if err := rows.Scan(&row.id, &row.source, &row.body); err != nil {
			return nil, err
		}
		page = append(page, row)
	}
	return page, rows.Err()
}

// coreRule needs title, track artist, album, album artist and position to
// resolve through the existing priority checks without a conflict.
func automationCore(j Job) Metadata {
	m := Metadata{Tags: make(map[string][]string, len(Core))}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	return m
}

func coreRule(j Job, order []string) AutomationRuleResult {
	var problems []string
	if err := automationCore(j).Validate(); err != nil {
		problems = append(problems, err.Error())
	}
	for _, k := range []string{"TITLE", "ALBUM"} {
		if len(j.Proposed.Tags[k]) > 1 {
			problems = append(problems, fmt.Sprintf("%s holds %d values", k, len(j.Proposed.Tags[k])))
		}
	}
	if date := j.FutureDate(time.Now()); date != "" {
		problems = append(problems, "the release date "+date+" is in the future")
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
func (s *Store) exclusionsRule(ctx context.Context, j Job, members []Job, memberErr error) AutomationRuleResult {
	var problems []string
	if err := checkNoEditionHold(automationQueries{ctx, s.db}, j.ID); err != nil {
		problems = append(problems, err.Error())
	}
	if j.Approved != nil && (j.Fresh() || j.ApprovedSourceHash != j.SourceHash) {
		problems = append(problems, "an approval exists for another source version")
	}
	if len(j.Draft) > 0 || len(j.Corrections()) > 0 || strings.TrimSpace(j.DraftNote) != "" {
		problems = append(problems, "the review has a manual correction")
	}
	if j.SkippedSourceHash != "" && j.SkippedSourceHash == j.SourceHash {
		problems = append(problems, "this source was skipped")
	}
	if j.DraftClassical != nil || j.Classical != nil {
		problems = append(problems, "the review has a classical mapping")
	}
	if j.DraftClassification != nil {
		problems = append(problems, "a manual classification draft exists; automation never accepts a classification, so a person must explicitly discard it or approve the track individually")
	}
	if j.Pending != nil {
		problems = append(problems, "a publication journal is pending")
	}
	// Approval applies these drafts instead of refusing them, so a review that
	// a person started is never treated as complete.
	for name, started := range map[string]bool{
		"initial-library review":       j.InitialReview != nil,
		"identity or edition decision": j.RecordingIdentityDraft() != nil || j.ITunesEditionDraft() != nil,
		"title or artist decision":     j.DraftTitle != nil || j.DraftITunesTitle != nil || (j.DraftResolution != nil && j.DraftResolution.Provider != "imported") || (j.DraftArtistResolution != nil && j.DraftArtistResolution.Provider != "imported") || j.DraftITunesArtist != nil || j.RecordingTitleChoice() != nil || j.TrackArtistChoice() != nil,
		"recording genre decision":     j.DraftRecordingGenre != nil || j.DraftGenreResolution != nil,
		"release choice":               j.DraftRelease != nil,
		"lyrics choice":                j.ChosenLyrics != nil,
		"instrumental decision":        j.DraftInstrumental != nil,
		"date choice":                  j.DraftDate != nil,
		"refusal of the match":         j.RefusedMatch != nil && j.RefusedMatch.SourceHash == j.SourceHash,
		"genre choice":                 j.DraftGenre != nil,
		"edition-only reuse":           len(j.DraftEditionReuse) > 0,
		"relationship choice": j.RelationshipPreview != nil || j.DraftRelationships != nil ||
			j.RecordingRelationshipChoice() != nil || j.RecordingRelationshipObservation() != nil,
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
	if err := checkTrackArtistClassicalUsing(automationQueries{ctx, s.db}, j, nil); err != nil {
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
// only while the policy, saved jobs and priority still match the pass.
func (s *Store) saveAutomationEvaluation(ctx context.Context, run AutomationResult, w *sourceWitness, basis automationBasis, mode string) error {
	table := "automation_dry_runs"
	if mode == AutomationActive {
		table = "automation_active_runs"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Take the writer lock before the policy read.
	if _, err = tx.ExecContext(ctx, "DELETE FROM automation_dry_runs WHERE 0"); err != nil {
		return err
	}
	p, err := readAutomationPolicy(ctx, tx)
	if err != nil {
		return err
	}
	if !p.evaluates() || p.Mode != mode || p.Revision != run.PolicyRevision {
		return errAutomationPolicyChanged
	}
	var membership int64
	if err = tx.QueryRowContext(ctx, automationMembershipRevision).Scan(&membership); err != nil {
		return err
	}
	settings, _, err := readSettingsUsing(automationQueries{ctx, tx})
	if err != nil {
		return err
	}
	if membership != basis.membership || settings.PriorityVersion() != basis.priority {
		return errAutomationBasisChanged
	}
	// The source can change while this save waits for the writer lock.
	if w != nil {
		seen, err := s.automationFileWitness(run.Source)
		if err != nil || seen != w.witness {
			w = nil
			run.Outcome = "review"
			run.Results[0] = fail(RuleQuietPeriod, "the source changed before the dry-run report was saved")
		}
	}
	results, err := json.Marshal(run.Results)
	if err != nil {
		return err
	}
	if w == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM automation_source_witness WHERE job=?", run.Job)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO automation_source_witness(job,source_hash,witness,first_seen) VALUES(?,?,?,?)
			ON CONFLICT(job) DO UPDATE SET source_hash=excluded.source_hash, witness=excluded.witness, first_seen=excluded.first_seen`,
			run.Job, w.hash, w.witness, w.first.UTC().Format(automationTime))
	}
	if err != nil {
		return err
	}
	at := run.At.UTC().Format(automationTime)
	if _, err = tx.ExecContext(ctx, `INSERT INTO `+table+`(job,job_revision,source_hash,policy_revision,rules_version,at,outcome,results) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(job) DO UPDATE SET job_revision=excluded.job_revision, source_hash=excluded.source_hash, policy_revision=excluded.policy_revision,
		rules_version=excluded.rules_version, at=excluded.at, outcome=excluded.outcome, results=excluded.results`,
		run.Job, run.JobRevision, run.SourceHash, run.PolicyRevision, run.RulesVersion, at, run.Outcome, string(results)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO automation_run_basis(job,at,membership_revision,priority_version) VALUES(?,?,?,?)
		ON CONFLICT(job) DO UPDATE SET at=excluded.at, membership_revision=excluded.membership_revision, priority_version=excluded.priority_version`,
		run.Job, at, basis.membership, basis.priority); err != nil {
		return err
	}
	return tx.Commit()
}

// AutomationDryRuns reads one page of results after the given job ID. A nil
// cursor starts at the first result. Result counts apply to this page.
func (s *Store) AutomationDryRuns(after *int64) (AutomationDryRunReport, error) {
	out := AutomationDryRunReport{After: after}
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if out.Policy, err = readAutomationPolicy(context.Background(), tx); err != nil {
		return out, err
	}
	settings, _, err := readSettingsUsing(tx)
	if err != nil {
		return out, err
	}
	table := "automation_dry_runs"
	if out.Policy.Active() {
		table = "automation_active_runs"
	}
	priorityVersion := settings.PriorityVersion()
	var membershipRevision int64
	if err = tx.QueryRow(automationMembershipRevision).Scan(&membershipRevision); err != nil {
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
	rows, err := tx.Query(`SELECT d.job, d.job_revision, CASE WHEN octet_length(d.source_hash)<=256 THEN d.source_hash END,
		d.policy_revision, d.rules_version, CASE WHEN octet_length(d.at)<=64 THEN d.at END, d.outcome,
		CASE WHEN octet_length(d.results)<=? THEN d.results END,
		CASE WHEN octet_length(j.source)<=4096 THEN j.source END,
		CASE WHEN `+readable+` THEN json_extract(j.body,'$.Revision') END,
		CASE WHEN `+readable+` AND octet_length(json_extract(j.body,'$.SourceHash'))<=256 THEN json_extract(j.body,'$.SourceHash') END,
		CASE WHEN `+readable+` AND octet_length(`+fmt.Sprintf(automationSavedState, "j.")+`)<=64 THEN `+fmt.Sprintf(automationSavedState, "j.")+` END,
		b.membership_revision, CASE WHEN octet_length(b.priority_version)<=4096 THEN b.priority_version END
		FROM `+table+` d LEFT JOIN jobs j ON j.id=d.job
		LEFT JOIN automation_run_basis b ON b.job=d.job AND b.at=d.at`+where+` ORDER BY d.job LIMIT ?`, args...)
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
		var hash, at, results, source, currentHash, state, priority sql.NullString
		var revision, membership sql.NullInt64
		if err = rows.Scan(&r.Job, &r.JobRevision, &hash, &r.PolicyRevision, &r.RulesVersion, &at, &r.Outcome, &results, &source, &revision, &currentHash, &state, &membership, &priority); err != nil {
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
		case !membership.Valid || !priority.Valid:
			r.Stale = "this evaluation predates the saved priority and membership checks"
		case priority.String != priorityVersion:
			r.Stale = "metadata source priority changed"
		case membership.Int64 != membershipRevision:
			r.Stale = "saved library jobs, edition evidence or Lidarr reports changed"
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
	// Close the result cursor before reading the global counts.
	if err = rows.Close(); err != nil {
		return out, err
	}
	if err = tx.QueryRow(`SELECT count(*) FROM jobs WHERE ` + fmt.Sprintf(automationReview, "") + `
		AND id NOT IN (SELECT job FROM ` + table + `)`).Scan(&out.Pending); err != nil {
		return out, err
	}
	if err = tx.QueryRow("SELECT count(*) FROM jobs WHERE octet_length(body) > ?", MaxInitialRecordBytes).Scan(&out.TooLarge); err != nil {
		return out, err
	}
	return out, tx.Commit()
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
