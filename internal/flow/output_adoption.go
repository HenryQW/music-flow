package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// CollisionEvidence binds a validated staged file to the exact held job.
type CollisionEvidence struct {
	Path, Hash, Source, SourceHash, ApprovalHash string
	Revision, Profile                            int
}

func collisionApprovalHash(j Job) (string, error) {
	b, err := json.Marshal(j.Approved)
	if err != nil {
		return "", err
	}
	return editionBodyDigest(string(b)), nil
}

// collisionHold saves evidence only after the complete stage passes publication checks.
func (s *Store) collisionHold(ctx context.Context, j *Job, journal Journal, cause error) error {
	var collision collisionError
	if !errors.As(cause, &collision) {
		return cause
	}
	if held, err := s.stagedMetadata(journal, *j.Approved, j); err != nil {
		return err
	} else if len(held) != 0 {
		return safetyHold{fmt.Errorf("staged metadata needs review: %s", strings.Join(held, ", "))}
	}
	for _, f := range journal.New {
		if err := checkHashContext(ctx, s.output, f.Stage, f.Hash, "validated stage changed"); err != nil {
			return err
		}
	}
	if err := checkHashContext(ctx, s.input, j.Source, j.ApprovedSourceHash, "approved source changed; scan and review again"); err != nil {
		return err
	}
	approval, err := collisionApprovalHash(*j)
	if err != nil {
		return err
	}
	j.CollisionEvidence = &CollisionEvidence{Path: collision.file.Path, Hash: collision.file.Hash, Source: j.Source, SourceHash: j.SourceHash, ApprovalHash: approval, Revision: j.Revision + 1, Profile: j.Profile}
	return cause
}

func checkCollisionBody(body string) error {
	if err := rejectRepeatedLayoutFields([]byte(body), "Revision", "Profile", "CollisionEvidence"); err != nil {
		return err
	}
	var fields struct{ CollisionEvidence json.RawMessage }
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		return err
	}
	if len(fields.CollisionEvidence) > 0 && string(fields.CollisionEvidence) != "null" {
		return rejectRepeatedLayoutFields(fields.CollisionEvidence, "Path", "Hash", "Source", "SourceHash", "ApprovalHash", "Revision", "Profile")
	}
	return nil
}

// CollisionOutput observes only the path from this track's saved collision hold.
func (s *Store) CollisionOutput(ctx context.Context, id int64) (Job, OutputCheck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return j, OutputCheck{}, err
	}
	if err := checkOwnershipBody(j, id, body); err != nil {
		return j, OutputCheck{}, err
	}
	if err := checkCollisionBody(body); err != nil {
		return j, OutputCheck{}, err
	}
	path, err := collisionPath(j)
	if err != nil {
		return j, OutputCheck{}, err
	}
	if err := checkHashContext(ctx, s.input, j.Source, j.ApprovedSourceHash, "approved source changed; scan and review again"); err != nil {
		return j, OutputCheck{}, err
	}
	checks := observeContext(ctx, s.output, []OwnedFile{{Path: path, Hash: j.CollisionEvidence.Hash}})
	if err := ctx.Err(); err != nil {
		return j, OutputCheck{}, err
	}
	if checks[0].Problem != "" || checks[0].Current == "" {
		return j, checks[0], errors.New("collision file cannot be read; check the output again")
	}
	if checks[0].Current != checks[0].Hash {
		return j, checks[0], errors.New("collision differs from validated output; it cannot be adopted")
	}
	return j, checks[0], nil
}

func collisionPath(j Job) (string, error) {
	const prefix = "Publication check: unrelated output collision: "
	if j.State != "held" || j.Pending != nil || j.Approved == nil || j.ApprovedSourceHash == "" || j.ApprovedSourceHash != j.SourceHash || !strings.HasPrefix(j.Message, prefix) {
		return "", errors.New("this track has no eligible collision")
	}
	path := strings.TrimPrefix(j.Message, prefix)
	stem := j.PublishedStem
	if stem == "" {
		stem = filepath.Join("library", strings.TrimSuffix(j.Source, filepath.Ext(j.Source)))
	}
	if !filepath.IsLocal(path) || filepath.Clean(path) != path || !filepath.IsLocal(stem) || !strings.HasPrefix(stem, "library"+string(filepath.Separator)) {
		return "", errors.New("collision path is invalid")
	}
	allowed := path == stem+".m4a" || path == stem+".mp3"
	if lyrics, ext := j.Approved.LyricSidecar(); lyrics != "" && path == stem+ext {
		allowed = true
	}
	if !allowed {
		return "", errors.New("collision path is not part of this track's approved output")
	}
	evidence := j.CollisionEvidence
	approval, err := collisionApprovalHash(j)
	if err != nil {
		return "", err
	}
	if evidence == nil || evidence.Revision != j.Revision || evidence.Path != path || evidence.Source != j.Source || evidence.SourceHash != j.SourceHash || evidence.Profile != j.Profile || evidence.ApprovalHash != approval || checkHoldHash(evidence.Hash) != nil {
		return "", errors.New("collision has no current validated output evidence; check and retry to create it")
	}
	for _, f := range j.Owned {
		if f.Path == path {
			return "", errors.New("collision path is already owned")
		}
	}
	return path, nil
}

// checkUnowned scans all saved jobs under the writer lock and rejects ambiguity.
func checkUnowned(tx *sql.Tx, owner int64, path string) error {
	rows, err := tx.Query(`SELECT j.id, j.source, CASE WHEN octet_length(j.body)<=? THEN j.body END, h.body_hash FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id WHERE j.id<>?`, MaxInitialRecordBytes, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var source string
		var raw, hold sql.NullString
		if err := rows.Scan(&id, &source, &raw, &hold); err != nil {
			return err
		}
		if hold.Valid || !raw.Valid {
			return errors.New("another track cannot be safely checked for ownership")
		}
		j, err := decodeJob(id, raw.String)
		if err != nil || j.Source != source || checkOwnershipBody(j, id, raw.String) != nil {
			return errors.New("another track cannot be safely checked for ownership")
		}
		for _, f := range j.Owned {
			if f.Path == path {
				return fmt.Errorf("output is already owned by track %d", id)
			}
		}
	}
	return rows.Err()
}

// AdoptCollision records external bytes but never changes or queues a file.
func (s *Store) AdoptCollision(id int64, rev int, path, seen string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm adoption of this external file")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if err := checkOwnershipBody(j, id, body); err != nil {
		return err
	}
	if err := checkCollisionBody(body); err != nil {
		return err
	}
	if j.Revision != rev {
		return errors.New("track changed; check the collision again")
	}
	candidate, err := collisionPath(j)
	if err != nil {
		return err
	}
	if candidate != path || seen == "" || seen != j.CollisionEvidence.Hash {
		return errors.New("collision check is incomplete; check the output again")
	}
	if len(s.processing) != 0 {
		return errors.New("wait for active processing to finish before adoption")
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	if err := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved source changed; scan and review again"); err != nil {
		return err
	}
	if err := checkHash(s.output, path, seen, "collision changed; check the output again"); err != nil {
		return err
	}
	j.Owned = append(j.Owned, OwnedFile{Path: path, Hash: seen, External: true})
	j.Message = "External collision adopted by the administrator. No file changed or work queued. Check and retry to build from the approved source; replaced external bytes are kept in private staging."
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		var source, current string
		if err := tx.QueryRow("SELECT source, body FROM jobs WHERE id=?", id).Scan(&source, &current); err != nil {
			return err
		}
		if source != j.Source || current != body {
			return errors.New("track changed; check the collision again")
		}
		currentJob, err := decodeJob(id, current)
		if err != nil {
			return err
		}
		currentPath, err := collisionPath(currentJob)
		if err != nil || currentPath != path || currentJob.CollisionEvidence.Hash != seen {
			return errors.New("validated collision evidence changed; check the output again")
		}
		if err := s.checkOtherPublicationsIn(tx, id); err != nil {
			return err
		}
		if err := checkUnowned(tx, id, path); err != nil {
			return err
		}
		if err := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved source changed; scan and review again"); err != nil {
			return err
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		return nil
	}, &j)
}
