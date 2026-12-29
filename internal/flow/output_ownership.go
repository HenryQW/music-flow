package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// OwnershipRelease retains the exact observed files and the prior hold reason.
type OwnershipRelease struct {
	Files                          []OutputCheck
	PreviousState, PreviousMessage string
}

// checkOwnershipBody refuses ambiguous ownership and link fields before saving.
func checkOwnershipBody(j Job, id int64, raw string) error {
	if j.ID != id || j.Source == "" || !validJSONUnicode([]byte(raw)) {
		return errors.New("saved track cannot be safely checked for ownership")
	}
	if err := rejectRepeatedLayoutFields([]byte(raw), "ID", "Source", "SourceHash", "State", "Message", "PublishedStem", "Approved", "ApprovedSourceHash", "Owned", "Pending", "Release", "Replaces", "ReplacedBy", "LinkPrior", "OwnershipReleases"); err != nil {
		return err
	}
	var fields struct {
		Owned     []json.RawMessage
		LinkPrior json.RawMessage
	}
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return err
	}
	if len(fields.LinkPrior) != 0 && string(fields.LinkPrior) != "null" {
		if err := rejectRepeatedLayoutFields(fields.LinkPrior, "Target", "Rename"); err != nil {
			return err
		}
		var prior struct{ Rename json.RawMessage }
		if err := json.Unmarshal(fields.LinkPrior, &prior); err != nil {
			return err
		}
		if len(prior.Rename) != 0 && string(prior.Rename) != "null" {
			if err := rejectRepeatedLayoutFields(prior.Rename, "Source", "SourceHash", "PreviousSource", "PreviousHash"); err != nil {
				return err
			}
		}
	}
	paths := make(map[string]bool, len(j.Owned))
	for i, file := range fields.Owned {
		if err := rejectRepeatedLayoutFields(file, "Path", "Hash", "External"); err != nil {
			return err
		}
		if i >= len(j.Owned) || paths[j.Owned[i].Path] {
			return errors.New("saved ownership contains repeated paths")
		}
		paths[j.Owned[i].Path] = true
	}
	return nil
}

// ReleaseOutputs relinquishes an observed set without changing any files.
func (s *Store) ReleaseOutputs(id int64, rev int, seen []string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm that the listed files will no longer be owned")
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
	if j.Revision != rev {
		return errors.New("track changed; check its outputs again")
	}
	if (j.State != "published" && j.State != "held" && j.State != "skipped") || j.Pending != nil || len(j.Owned) == 0 {
		return errors.New("only idle tracks with owned files and no journal can release ownership")
	}
	if len(s.processing) != 0 {
		return errors.New("wait for active processing to finish before releasing ownership")
	}
	if err := s.checkOtherPublications(j.ID); err != nil {
		return err
	}
	checks := observe(s.output, j.Owned)
	if len(seen) != len(checks) {
		return errors.New("output check is incomplete; check the outputs again")
	}
	for i, c := range checks {
		if c.Problem != "" {
			return fmt.Errorf("cannot check output %s: %s", c.Path, c.Problem)
		}
		if c.Current != seen[i] {
			return fmt.Errorf("output %s changed; check the outputs again", c.Path)
		}
	}
	if len(j.OwnershipReleases) >= 64 {
		return errors.New("ownership release history is full")
	}
	released := j.Owned
	j.OwnershipReleases = append(j.OwnershipReleases, OwnershipRelease{Files: checks, PreviousState: j.State, PreviousMessage: j.Message})
	if raw, err := json.Marshal(j); err != nil {
		return err
	} else if len(raw) > MaxInitialRecordBytes {
		return errors.New("ownership release history exceeds the safe record size")
	}
	j.Owned = nil
	j.State = "held"
	j.Message = "Output ownership released by the administrator. The files remain in place; a later publication may encounter a collision."
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		var source, current string
		if err := tx.QueryRow("SELECT source, body FROM jobs WHERE id=?", id).Scan(&source, &current); err != nil {
			return err
		}
		if source != j.Source || current != body {
			return errors.New("track changed; check its outputs again")
		}
		if err := s.checkOtherPublicationsIn(tx, j.ID); err != nil {
			return err
		}
		for i, c := range observe(s.output, released) {
			if c.Problem != "" || c.Current != seen[i] {
				return errors.New("output changed; check the outputs again")
			}
		}
		return nil
	}, &j)
}
