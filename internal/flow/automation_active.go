package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

type automationObservedPath struct {
	root *os.Root
	path string
}

type automationApproval struct {
	identity  Identifiers
	candidate Job
	files     map[automationObservedPath]fs.FileInfo
}

// verifyAutomationReleaseGroup binds the queue check to the catalogue release.
func (s *Store) verifyAutomationReleaseGroup(ctx context.Context, j Job) error {
	group, problem := s.releaseGroup(ctx, j)
	if problem != "" {
		return errors.New(problem)
	}
	release := j.matchFields(j.identifierMetadata()).Identifiers().Release
	if !mbid.MatchString(release) {
		return errors.New("the release identifier is invalid")
	}
	body, err := s.MusicBrainz.get(ctx, "/ws/2/release/"+release+"?fmt=json&inc=release-groups")
	if err != nil {
		return fmt.Errorf("cannot verify the release group: %w", err)
	}
	var observed struct {
		ID    string `json:"id"`
		Group struct {
			ID string `json:"id"`
		} `json:"release-group"`
	}
	if json.Unmarshal(body, &observed) != nil || observed.ID != release || !mbid.MatchString(observed.Group.ID) || !strings.EqualFold(observed.Group.ID, group) {
		return errors.New("the Lidarr release group does not match the MusicBrainz release")
	}
	queue, err := s.LidarrQueue.Check(ctx, group)
	if err != nil {
		return err
	}
	if queue.Busy {
		return fmt.Errorf("Lidarr resumed work on release group %s before approval", group)
	}
	return nil
}

// applyAutomation saves the exact evaluated decision with the ordinary job,
// history and queue transaction. A changed input invalidates the whole pass.
func (s *Store) applyAutomation(ctx context.Context, run AutomationResult, witness *sourceWitness, basis automationBasis) error {
	if run.approval == nil || witness == nil || run.Outcome != "approve" {
		return errors.New("automatic approval lacks its observed evidence")
	}
	for _, result := range run.Results {
		if !result.Pass {
			return errors.New("automatic approval has a failed rule")
		}
	}
	results, err := json.Marshal(run.Results)
	if err != nil {
		return err
	}
	j := run.approval.candidate
	j.AutomaticIdentity = &run.approval.identity
	j.ApprovalNote = fmt.Sprintf("Automatic intake under policy revision %d and rules version %d. See the automatic approval in History for the recording, edition and audio checks.", run.PolicyRevision, run.RulesVersion)
	j.Message = fmt.Sprintf("Automatic approval saved under policy revision %d and rules version %d. Quiet files and an empty queue do not prove another writer has stopped.", run.PolicyRevision, run.RulesVersion)
	j.decision = fmt.Sprintf("Automatic approval under policy revision %d and rules version %d; rule evidence is saved with the approval.", run.PolicyRevision, run.RulesVersion)

	// The policy cannot change between the final check and the commit.
	s.automationDispatch.RLock()
	defer s.automationDispatch.RUnlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM automation_applied WHERE 0"); err != nil {
			return err
		}
		p, err := readAutomationPolicy(ctx, tx)
		if err != nil {
			return err
		}
		if !p.Active() || p.Revision != run.PolicyRevision {
			return errAutomationPolicyChanged
		}
		var membership int64
		if err := tx.QueryRowContext(ctx, automationMembershipRevision).Scan(&membership); err != nil {
			return err
		}
		settings, _, err := readSettingsUsing(automationQueries{ctx, tx})
		if err != nil {
			return err
		}
		if membership != basis.membership || settings.PriorityVersion() != basis.priority {
			return errAutomationBasisChanged
		}
		var hash, seen, first string
		if err := tx.QueryRowContext(ctx, "SELECT source_hash,witness,first_seen FROM automation_source_witness WHERE job=?", run.Job).Scan(&hash, &seen, &first); err != nil {
			return err
		}
		if hash != witness.hash || seen != witness.witness || first != witness.first.UTC().Format(automationTime) {
			return errAutomationBasisChanged
		}
		current, err := s.automationFileWitness(run.Source)
		if err != nil || current != witness.witness {
			return errAutomationBasisChanged
		}
		for file, before := range run.approval.files {
			info, err := regularFileInfo(file.root, file.path)
			if err != nil || !sameSource(before, info) {
				return errAutomationBasisChanged
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		lifetime, err := jobLifetime(tx, run.Job)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO automation_applied(job,lifetime,job_revision,source_hash,policy_revision,rules_version,at,results) VALUES(?,?,?,?,?,?,?,?)`, run.Job, lifetime, run.JobRevision, run.SourceHash, run.PolicyRevision, run.RulesVersion, run.At.UTC().Format(automationTime), string(results))
		return err
	}, &j)
}
