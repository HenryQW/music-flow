package flow

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
)

// UnlinkPreview identifies the replaced source and checks both saved versions.
func (s *Store) UnlinkPreview(id int64) (Job, Job, []OutputCheck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return j, Job{}, nil, err
	}
	if err := checkOwnershipBody(j, id, body); err != nil {
		return j, Job{}, nil, err
	}
	if j.Replaces == 0 {
		return j, Job{}, nil, errors.New("this track has no source link")
	}
	old, oldBody, err := s.getWithBody(j.Replaces)
	if err != nil {
		return j, old, nil, err
	}
	if err := checkOwnershipBody(old, old.ID, oldBody); err != nil {
		return j, old, nil, err
	}
	if err := s.checkUnlink(j, old); err != nil {
		return j, old, nil, err
	}
	return j, old, observe(s.output, j.Owned), nil
}

// checkUnlink keeps the published owner and its approval on the current source.
func (s *Store) checkUnlink(j, old Job) error {
	if j.State != "published" || j.Pending != nil || j.Approved == nil || j.ApprovedSourceHash == "" || j.SourceHash != j.ApprovedSourceHash || len(j.Owned) == 0 || j.Replaces != old.ID || old.State != "replaced" || old.ReplacedBy != j.ID || old.Pending != nil || len(old.Owned) != 0 || old.Release != nil {
		return errors.New("unlink requires the approved published track and its unchanged replaced source")
	}
	if len(s.processing) != 0 {
		return errors.New("wait for active processing to finish before unlinking")
	}
	if err := s.checkOtherPublications(j.ID); err != nil {
		return err
	}
	if err := s.checkUnlinkSources(j, old); err != nil {
		return err
	}
	return checkOwned(s.output, j.Owned)
}

// An absent predecessor is safe only when the automatic rename transaction
// recorded both exact source versions. A missing parent is ambiguous.
func (s *Store) checkUnlinkSources(j, old Job) error {
	if err := checkHash(s.input, j.Source, j.SourceHash, "source changed; scan before unlinking"); err != nil {
		return fmt.Errorf("source %s: %w", j.Source, err)
	}
	err := checkHash(s.input, old.Source, old.SourceHash, "source changed; scan before unlinking")
	if err == nil {
		return nil
	}
	p := j.LinkPrior
	if !errors.Is(err, fs.ErrNotExist) || p == nil || p.Target != old.ID || p.Rename == nil || old.SourceHash == "" || p.Rename.PreviousSource != old.Source || p.Rename.PreviousHash != old.SourceHash || p.Rename.Source != j.Source || p.Rename.SourceHash != j.SourceHash {
		return fmt.Errorf("source %s: %w", old.Source, err)
	}
	dir, e := openDirectory(s.input, filepath.Dir(old.Source))
	if e != nil {
		return fmt.Errorf("cannot verify missing source %s: %w", old.Source, e)
	}
	defer dir.Close()
	f, e := openConfinedAt(dir, filepath.Base(old.Source), 0, false)
	if e == nil {
		f.Close()
		return fmt.Errorf("source %s appeared; check the link again", old.Source)
	}
	if !errors.Is(e, fs.ErrNotExist) {
		return fmt.Errorf("cannot verify missing source %s: %w", old.Source, e)
	}
	return nil
}

// UnlinkSource separates an approved link without changing its files or approvals.
// The earlier source stays skipped until the administrator explicitly reviews it.
func (s *Store) UnlinkSource(id int64, rev int, target int64, targetRev int, seen []string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm unlinking the earlier source")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	old, oldBody, err := s.getWithBody(target)
	if err != nil {
		return err
	}
	if err := checkOwnershipBody(j, id, body); err != nil {
		return err
	}
	if err := checkOwnershipBody(old, target, oldBody); err != nil {
		return err
	}
	if j.Revision != rev || old.Revision != targetRev {
		return errors.New("a track changed; check the link again")
	}
	if err := s.checkUnlink(j, old); err != nil {
		return err
	}
	jobs, bodies, err := s.listWithBodies(0, filepath.Dir(old.Source), j.ID, old.ID)
	if err != nil {
		return err
	}
	if bodies[j.ID].hash != sha256.Sum256([]byte(body)) || bodies[old.ID].hash != sha256.Sum256([]byte(oldBody)) {
		return errors.New("a track changed; check the link again")
	}
	checks := observe(s.output, j.Owned)
	if len(seen) != len(checks) {
		return errors.New("output check is incomplete")
	}
	for i, c := range checks {
		if c.Problem != "" || c.Current != seen[i] || c.Current != c.Hash {
			return errors.New("output changed; check the link again")
		}
	}
	j.Replaces = 0
	j.Message = fmt.Sprintf("Earlier source job %d unlinked after approval. Current ownership and approval are unchanged; no file changed.", old.ID)
	old.ReplacedBy = 0
	old.State = "skipped"
	old.SkippedSourceHash = old.SourceHash
	old.Message = fmt.Sprintf("Source unlinked from job %d after its approval. This source stays skipped until returned to review; its earlier approval and history remain.", j.ID)
	if old.Approved != nil {
		if err := s.checkReviewedDateGroupSnapshot(jobs, old, *old.Approved, bodies); err != nil {
			return err
		}
		if err := checkApprovalGroup(jobs, old, *old.Approved); err != nil {
			return err
		}
	}
	return s.update(func(tx *sql.Tx) error {
		if err := checkJobBodies(tx, bodies, 0, filepath.Dir(old.Source), j.ID, old.ID); err != nil {
			return err
		}
		for _, pair := range []struct {
			job  Job
			body string
		}{{j, body}, {old, oldBody}} {
			var source, current string
			if err := tx.QueryRow("SELECT source, body FROM jobs WHERE id=?", pair.job.ID).Scan(&source, &current); err != nil {
				return err
			}
			if source != pair.job.Source || current != pair.body {
				return errors.New("a track changed; check the link again")
			}
		}
		if err := s.checkOtherPublicationsIn(tx, id); err != nil {
			return err
		}
		if err := s.checkUnlinkSources(j, old); err != nil {
			return err
		}
		return checkOwned(s.output, j.Owned)
	}, &j, &old)
}
