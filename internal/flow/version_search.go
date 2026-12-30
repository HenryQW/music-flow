package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// TrackVersionHit links a matching historical name to its current job lifetime.
type TrackVersionHit struct {
	Job int64
	TrackVersion
}

// SearchTrackVersions searches the recorded fields literally, including old
// names. Simplified and Traditional spellings of the same text are equal.
func (s *Store) SearchTrackVersions(ctx context.Context, term string, before int64) ([]TrackVersionHit, int64, error) {
	term = strings.TrimSpace(term)
	if term == "" || len(term) > 256 {
		return nil, 0, errors.New("invalid song history search")
	}
	const pageSize, batchSize = 25, 500
	var hits []TrackVersionHit
	var next int64
	// A batch of versions shares one text conversion.
	collect := func(rows *sql.Rows, scan func() (TrackVersionHit, error)) error {
		defer rows.Close()
		var batch []TrackVersionHit
		check := func() {
			var texts []string
			for _, hit := range batch {
				texts = append(texts, hit.searchTexts()...)
			}
			match := foldedSearch(ctx, term, texts)
			for _, hit := range batch {
				if !slices.ContainsFunc(hit.searchTexts(), match) {
					continue
				}
				if len(hits) == pageSize {
					next = hits[len(hits)-1].ID
					break
				}
				hits = append(hits, hit)
			}
			batch = batch[:0]
		}
		for next == 0 && rows.Next() {
			hit, err := scan()
			if err != nil {
				return err
			}
			if batch = append(batch, hit); len(batch) == batchSize {
				check()
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if next == 0 {
			check()
		}
		return ctx.Err()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT l.job,v.id,v.body FROM track_versions v JOIN job_lifetimes l ON l.id=v.lifetime
 WHERE (?=0 OR v.id<?) ORDER BY v.id DESC`, before, before)
	if err != nil {
		return nil, 0, err
	}
	if err = collect(rows, func() (hit TrackVersionHit, err error) {
		var raw []byte
		var id int64
		if err = rows.Scan(&hit.Job, &id, &raw); err == nil {
			err = json.Unmarshal(raw, &hit.TrackVersion)
		}
		hit.ID = id
		return hit, err
	}); err != nil {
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
	if err = collect(rows, func() (hit TrackVersionHit, err error) {
		var body []byte
		var j Job
		if err = rows.Scan(&hit.Job, &body); err == nil {
			err = unmarshalJob(body, &j)
		}
		hit.TrackVersion = versionSnapshot(j)
		hit.ID = -hit.Job
		return hit, err
	}); err != nil {
		return nil, 0, err
	}
	return hits, next, nil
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

func (v TrackVersion) searchTexts() []string {
	texts := []string{v.Source}
	for _, values := range v.Tags {
		texts = append(texts, values...)
	}
	for _, id := range v.Identity {
		texts = append(texts, id)
	}
	return texts
}

// CurrentTrackVersion gives untouched legacy jobs a read-only current view.
func (j Job) CurrentTrackVersion() TrackVersion { return versionSnapshot(j) }
