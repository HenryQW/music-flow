package flow

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// LatestAppliedIntake reads the first-approval evidence after later manual corrections.
func (s *Store) LatestAppliedIntake(ctx context.Context, job int64) (*AutomationResult, error) {
	var r AutomationResult
	var at, results string
	err := s.db.QueryRowContext(ctx, `SELECT a.job,a.job_revision,a.source_hash,a.policy_revision,a.rules_version,a.at,a.results FROM automation_applied a JOIN job_lifetimes l ON l.id=a.lifetime WHERE l.job=? ORDER BY a.id DESC LIMIT 1`, job).Scan(&r.Job, &r.JobRevision, &r.SourceHash, &r.PolicyRevision, &r.RulesVersion, &at, &results)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.At, err = time.Parse(automationTime, at); err != nil {
		return nil, err
	}
	if r.Results, err = decodeAutomationResults(results); err != nil {
		return nil, err
	}
	return &r, nil
}
