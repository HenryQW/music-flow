package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"
)

const trackVersionSchema = `
 CREATE TABLE IF NOT EXISTS track_versions(id INTEGER PRIMARY KEY AUTOINCREMENT, lifetime INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS track_versions_lifetime ON track_versions(lifetime, id);`

// TrackVersion is a saved source and approved metadata snapshot. SourceHash is
// the current scanned source; ApprovedSourceHash identifies the source for the
// approval, which can differ while a changed source is awaiting review.
// Replaces and ReplacedBy refer to linked job IDs, not recording identities.
// Verified contains the exact verified identifier values; FieldSources holds
// the approved provenance known at that time. Missing legacy values stay empty.
type TrackVersion struct {
	ID                 int64
	Revision           int
	Source             string
	SourceHash         string
	ApprovedSourceHash string
	Identity           map[string]string `json:",omitempty"`
	Tags               map[string][]string
	Approved           bool
	FieldSources       map[string]string
	Verified           map[string][]string
	Designated         map[string]string
	Replaces           int64
	ReplacedBy         int64
	Captured           time.Time
}

// trackVersionPageSize bounds each history read. Pass the last ID as before;
// zero starts at the newest snapshot.
const trackVersionPageSize = 50

func versionSnapshot(j Job) TrackVersion {
	v := TrackVersion{Revision: j.Revision, Source: j.Source, SourceHash: j.SourceHash,
		ApprovedSourceHash: j.ApprovedSourceHash, Approved: j.Approved != nil,
		Replaces: j.Replaces, ReplacedBy: j.ReplacedBy}
	m := j.Proposed
	if j.Approved != nil {
		m = *j.Approved
		if a := j.AutomaticIdentity; a != nil {
			v.Identity = map[string]string{"MusicBrainz recording": a.Recording, "MusicBrainz release track": a.ReleaseTrack, "MusicBrainz release": a.Release}
		}
		if a := j.AcceptedRecordingIdentity; a != nil {
			v.Identity = map[string]string{"MusicBrainz recording": a.Binding.Recording, "MusicBrainz release track": a.Binding.ReleaseTrack, "MusicBrainz release": a.Binding.Release}
		}
	}
	v.Tags = make(map[string][]string)
	for k, values := range m.Tags {
		_, identifier := m.identifierFamily(k)
		if slices.Contains(Core, k) || k == "DATE" || k == "GENRE" || (identifier && !fingerprint(k) && !lyricContentKey(k)) {
			v.Tags[k] = slices.Clone(values)
		}
	}
	if j.Approved == nil {
		return v
	}
	for k, source := range j.FieldSources {
		if _, ok := v.Tags[k]; ok {
			if v.FieldSources == nil {
				v.FieldSources = make(map[string]string)
			}
			v.FieldSources[k] = source
		}
	}
	for k, verification := range m.Verified {
		if _, ok := v.Tags[k]; ok {
			if v.Verified == nil {
				v.Verified = make(map[string][]string)
			}
			v.Verified[k] = slices.Clone(verification.Values)
		}
	}
	for k, designation := range m.Designated {
		if _, ok := v.Tags[k]; ok {
			if v.Designated == nil {
				v.Designated = make(map[string]string)
			}
			v.Designated[k] = designation
		}
	}
	return v
}

func sameTrackVersion(a, b TrackVersion) bool {
	a.ID, b.ID = 0, 0
	a.Revision, b.Revision = 0, 0
	a.Captured, b.Captured = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// recordTrackVersion runs before the job update under the same writer lock.
// Capture the old row first if history did not exist or does not cover it.
func recordTrackVersion(tx *sql.Tx, j Job, isNew bool) error {
	current := versionSnapshot(j)
	lifetime, err := jobLifetime(tx, j.ID)
	if err != nil {
		return err
	}
	var baseline *TrackVersion
	if !isNew {
		var raw []byte
		err = tx.QueryRow("SELECT body FROM track_versions WHERE lifetime=? ORDER BY id DESC LIMIT 1", lifetime).Scan(&raw)
		var previous TrackVersion
		switch {
		case err == nil:
			if err := json.Unmarshal(raw, &previous); err != nil {
				return fmt.Errorf("decode track version: %w", err)
			}
		case errors.Is(err, sql.ErrNoRows):
			// The first save after upgrade captures the pre-existing job before it changes.
			if err := tx.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				return err
			}
			var old Job
			if err := unmarshalJob(raw, &old); err != nil {
				return err
			}
			previous = versionSnapshot(old)
			baseline = &previous
		default:
			return err
		}
		if sameTrackVersion(previous, current) {
			if baseline == nil {
				return nil
			}
			current, baseline = previous, nil
		}
	}
	// A trigger could rewrite older snapshots inside a protected job save.
	var triggers int
	if err := tx.QueryRow(`SELECT (SELECT count(*) FROM main.sqlite_schema WHERE type='trigger' AND tbl_name='track_versions' COLLATE NOCASE) + (SELECT count(*) FROM temp.sqlite_schema WHERE type='trigger' AND tbl_name='track_versions' COLLATE NOCASE)`).Scan(&triggers); err != nil {
		return err
	}
	if triggers != 0 {
		return errors.New("unsupported trigger on track versions")
	}
	if baseline != nil {
		if err := insertTrackVersion(tx, lifetime, *baseline); err != nil {
			return err
		}
	}

	return insertTrackVersion(tx, lifetime, current)
}

func insertTrackVersion(tx *sql.Tx, lifetime int64, v TrackVersion) error {
	v.Captured = time.Now().UTC()
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO track_versions(lifetime, body) VALUES(?, ?)", lifetime, string(body))
	return err
}

// TrackVersions returns at most 50 versions of the current job lifetime,
// newest first. before is an exclusive version ID, or zero for the first page.
func (s *Store) TrackVersions(id int64, before int64) ([]TrackVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if before < 0 {
		return nil, errors.New("invalid track version cursor")
	}
	query := `SELECT v.id, v.body FROM track_versions v
 JOIN job_lifetimes l ON l.id=v.lifetime WHERE l.job=?`
	args := []any{id}
	if before != 0 {
		query += ` AND v.id<?`
		args = append(args, before)
	}
	query += ` ORDER BY v.id DESC LIMIT ?`
	args = append(args, trackVersionPageSize)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []TrackVersion
	for rows.Next() {
		var id int64
		var body string
		if err = rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		var v TrackVersion
		if err = json.Unmarshal([]byte(body), &v); err != nil {
			return nil, fmt.Errorf("decode track version %d: %w", id, err)
		}
		v.ID = id
		versions = append(versions, v)
	}
	return versions, rows.Err()
}
