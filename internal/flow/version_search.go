package flow

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// TrackVersionHit links a matching historical name to its current job lifetime.
type TrackVersionHit struct {
	Job int64
	TrackVersion
}

// SearchTrackVersions searches the recorded fields literally, including old names.
func (s *Store) SearchTrackVersions(ctx context.Context, term string, before int64) ([]TrackVersionHit, int64, error) {
	term = strings.TrimSpace(term)
	if term == "" || len(term) > 256 {
		return nil, 0, errors.New("invalid song history search")
	}
	const pageSize = 25
	rows, err := s.db.QueryContext(ctx, `SELECT l.job,v.id,v.body FROM track_versions v JOIN job_lifetimes l ON l.id=v.lifetime
 WHERE (?=0 OR v.id<?) AND (instr(lower(json_extract(v.body,'$.Source')),lower(?))>0 OR EXISTS (
 SELECT 1 FROM json_each(v.body,'$.Tags') t, json_each(t.value) a WHERE instr(lower(a.value),lower(?))>0) OR EXISTS (SELECT 1 FROM json_each(v.body,'$.Identity') i WHERE instr(lower(i.value), lower(?))>0))
 ORDER BY v.id DESC LIMIT ?`, before, before, term, term, term, pageSize+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var hits []TrackVersionHit
	var next int64
	for rows.Next() {
		if len(hits) == pageSize {
			next = hits[len(hits)-1].ID
			break
		}
		var hit TrackVersionHit
		var raw []byte
		var id int64
		if err := rows.Scan(&hit.Job, &id, &raw); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal(raw, &hit.TrackVersion); err != nil {
			return nil, 0, err
		}
		hit.ID = id
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if next != 0 {
		return hits, next, nil
	}
	// A negative search cursor identifies a live legacy job. These jobs follow
	// recorded versions until their first normal save creates a baseline.
	rows, err = s.db.QueryContext(ctx, `SELECT j.id,j.body FROM jobs j WHERE (? >= 0 OR -j.id < ?) AND NOT EXISTS (
	 SELECT 1 FROM job_lifetimes l JOIN track_versions v ON v.lifetime=l.id WHERE l.job=j.id) ORDER BY j.id`, before, before)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	term = strings.ToLower(term)
	for rows.Next() {
		var id int64
		var body []byte
		if err := rows.Scan(&id, &body); err != nil {
			return nil, 0, err
		}
		var j Job
		if err := unmarshalJob(body, &j); err != nil {
			return nil, 0, err
		}
		v := versionSnapshot(j)
		if !v.matchesVersionTerm(term) {
			continue
		}
		if len(hits) == pageSize {
			next = hits[len(hits)-1].ID
			break
		}
		v.ID = -id
		hits = append(hits, TrackVersionHit{Job: id, TrackVersion: v})
	}
	return hits, next, rows.Err()
}

func (s *Store) TrackVersionByID(ctx context.Context, job, version int64) (TrackVersion, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT v.body FROM track_versions v JOIN job_lifetimes l ON l.id=v.lifetime WHERE l.job=? AND v.id=?`, job, version).Scan(&raw)
	if err != nil {
		return TrackVersion{}, err
	}
	var v TrackVersion
	if err := json.Unmarshal(raw, &v); err != nil {
		return TrackVersion{}, err
	}
	v.ID = version
	return v, nil
}

func (v TrackVersion) matchesVersionTerm(term string) bool {
	matches := func(value string) bool { return strings.Contains(strings.ToLower(value), term) }
	if matches(v.Source) {
		return true
	}
	for _, values := range v.Tags {
		for _, value := range values {
			if matches(value) {
				return true
			}
		}
	}
	for _, id := range v.Identity {
		if matches(id) {
			return true
		}
	}
	return false
}

// CurrentTrackVersion gives untouched legacy jobs a read-only current view.
func (j Job) CurrentTrackVersion() TrackVersion { return versionSnapshot(j) }
