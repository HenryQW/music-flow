package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

// dateCorrectionBoundary prevents a whole-field change from hiding another DATE decision.
func dateCorrectionBoundary(j Job) error {
	for _, m := range []Metadata{j.Proposed, *j.Approved} {
		for k := range m.Tags {
			if normalized(k) == "DATE" && k != "DATE" {
				return errors.New("DATE has a noncanonical tag alias")
			}
		}
		for k := range m.Designated {
			if normalized(k) == "DATE" {
				return errors.New("DATE has a separate designation")
			}
		}
		for k := range m.Verified {
			if normalized(k) == "DATE" {
				return errors.New("DATE has a separate identifier decision")
			}
		}
	}
	for k := range j.FieldSources {
		if normalized(k) == "DATE" && k != "DATE" {
			return errors.New("DATE has noncanonical provenance")
		}
	}
	for k := range j.TrackCorrections {
		if normalized(k) == "DATE" && k != "DATE" {
			return errors.New("DATE has noncanonical correction evidence")
		}
	}
	return nil
}

// Validate all saved members before their typed representation supplies preview evidence.
func (s *Store) dateCorrectionRaw(tracks []Job) error {
	return s.dateCorrectionRawContext(context.Background(), tracks)
}

func (s *Store) dateCorrectionRawContext(ctx context.Context, tracks []Job) error {
	return s.dateCorrectionRawContextUsing(s.db, ctx, tracks)
}

func (s *Store) dateCorrectionRawContextUsing(q albumReadQuery, ctx context.Context, tracks []Job) error {
	return s.dateCorrectionRawContextSnapshot(q, ctx, tracks, nil)
}

func (s *Store) dateCorrectionRawContextSnapshot(q albumReadQuery, ctx context.Context, tracks []Job, bodies map[int64]reviewJobBody) error {
	for _, j := range tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		var raw sql.NullString
		if err := q.QueryRowContext(ctx, "SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, j.ID).Scan(&raw); err != nil {
			return err
		}
		if !raw.Valid {
			return ErrEditionRecipientCapacity
		}
		if bodies != nil {
			if body, ok := bodies[j.ID]; !ok || body.hash != sha256.Sum256([]byte(raw.String)) {
				return errors.New("a track changed during review; reload and try again")
			}
		}
		if _, err := checkRawEditionFields(raw.String, true); err != nil {
			return err
		}
		if !validJSONUnicode([]byte(raw.String)) {
			return ErrEditionUnsupported
		}
		if err := checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(Job{}), 0); err != nil {
			return err
		}
		d := json.NewDecoder(strings.NewReader(raw.String))
		d.DisallowUnknownFields()
		if err := d.Decode(new(Job)); err != nil {
			return fmt.Errorf("%w: %v", ErrEditionUnsupported, err)
		}
	}
	return ctx.Err()
}

func (s *Store) dateCorrectionPage(c CorrectionPage, tracks []Job, bodies map[int64]reviewJobBody) (CorrectionPage, error) {
	p := c.Preview
	if p.Pending || p.Interrupted || p.Conversion != nil || len(p.Tags) != 1 || len(p.Tags["DATE"]) != 1 || validateFirstDate(p.Tags["DATE"][0], "edition evidence") != nil {
		c.Blocked = errors.New("invalid date correction preview; preview again")
		return c, nil
	}
	if err := s.dateCorrectionRawContextSnapshot(s.db, context.Background(), tracks, bodies); err != nil {
		c.Blocked = err
		return c, nil
	}
	c.Rows = s.correctionRows(tracks, p.Tags, false)
	stale, changes, approved := len(p.Seen) != len(tracks), false, 0
	for i := range c.Rows {
		r := &c.Rows[i]
		j := r.Job
		if rev, ok := p.Seen[j.ID]; !ok || rev != j.Revision {
			stale = true
		}
		if r.Approved {
			approved++
			changes = changes || r.CorrectsTags
			if err := dateCorrectionBoundary(j); err != nil {
				r.Problem = err.Error()
			}
		}
		if r.Problem != "" && c.Blocked == nil {
			c.Blocked = fmt.Errorf("%s: %s", j.Source, r.Problem)
		}
	}
	switch {
	case stale:
		c.Blocked = errors.New("a member joined, left or changed after this preview; preview again")
	case approved == 0:
		c.Blocked = errors.New("the release has no approved member to correct")
	case !changes:
		c.Blocked = errors.New("the proposed date equals the approved values")
	}
	return c, nil
}

func (s *Store) PreviewDateCorrection(release int64, value string) error {
	if err := validateFirstDate(value, "edition evidence"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tracks, _, lifetimes, err := previewMembers(tx, release)
	if err != nil {
		return err
	}
	if len(tracks) == 0 || shared(tracks) == nil {
		return errors.New("the release needs an approved member")
	}
	if err = s.dateCorrectionRawContextUsing(tx, context.Background(), tracks); err != nil {
		return err
	}
	p := CorrectionPreview{Mode: "date", Tags: map[string][]string{"DATE": {value}}, Seen: map[int64]int{}, Lifetimes: lifetimes, At: time.Now().UTC()}
	for _, j := range tracks {
		p.Seen[j.ID] = j.Revision
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM release_previews WHERE release=?", release); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO release_previews(release, body) VALUES(?, ?)", release, string(b)); err != nil {
		return err
	}
	return tx.Commit()
}

// retainDateCorrection preserves superseded evidence without making it authoritative.
func (j *Job) retainDateCorrection(c TrackCorrection) error {
	if len(j.DateCorrectionHistory) >= maxChineseTitleHistory {
		return errors.New("date correction evidence history is full")
	}
	j.DateCorrectionHistory = append(slices.Clone(j.DateCorrectionHistory), c)
	return nil
}

func (s *Store) ApplyDateCorrection(release, number int64, value, note string, edition, consent bool) error {
	if !edition || !consent {
		return errors.New("confirm exact edition evidence and separate release-wide correction consent")
	}
	if err := validateFirstDate(value, note); err != nil {
		return err
	}
	note = strings.TrimSpace(note)
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, bodies, err := s.listWithBodies(release, "")
	if err != nil {
		return err
	}
	observedPreview, previewBody, err := latestPreviewWithBody(s.db, release)
	if err != nil {
		return err
	}
	c, err := s.correctionPageSnapshot(jobs, release, bodies)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(observedPreview, c.Preview) {
		return errors.New("this date correction preview changed; preview again")
	}
	if c.Preview == nil || c.Preview.Number != number || c.Preview.Mode != "date" || !reflect.DeepEqual(c.Preview.Tags, map[string][]string{"DATE": {value}}) {
		return errors.New("this date correction preview is no longer current")
	}
	if c.Blocked != nil {
		return c.Blocked
	}
	at := time.Now().UTC()
	var updated []*Job
	var after []Job
	for i := range c.Rows {
		j := &c.Rows[i].Job
		if j.Approved != nil && !slices.Equal(j.Approved.Tags["DATE"], []string{value}) {
			m := *j.Approved
			m.Tags = maps.Clone(m.Tags)
			j.TrackCorrections = maps.Clone(j.TrackCorrections)
			if j.TrackCorrections == nil {
				j.TrackCorrections = map[string]TrackCorrection{}
			}
			j.FieldSources = maps.Clone(j.FieldSources)
			if j.FieldSources == nil {
				j.FieldSources = map[string]string{}
			}
			if prior, ok := j.TrackCorrections["DATE"]; ok {
				if err = j.retainDateCorrection(prior); err != nil {
					return err
				}
			}
			j.TrackCorrections["DATE"] = TrackCorrection{Before: slices.Clone(m.Tags["DATE"]), Values: []string{value}, Source: j.Source, SourceHash: j.SourceHash, Note: note, At: at}
			m.Tags["DATE"] = []string{value}
			j.FieldSources["DATE"] = "manual"
			if err = m.Validate(); err != nil {
				return err
			}
			if !slices.Equal(m.Published()["DATE"], []string{value}) {
				return errors.New("DATE would be omitted by publication policy")
			}
			j.Approved, j.Warning, j.Retry = &m, m.Warnings(), nil
			j.Refresh, j.LyricRefresh, j.RelationshipPreview = nil, nil, nil
			if j.State == "published" {
				j.queue()
			}
			j.Message = "Release-wide DATE correction approved with exact-edition evidence and separate consent. Existing output stays until validated replacement."
			if err = checkRecordingObservationSize(*j); err != nil {
				return fmt.Errorf("date correction was not saved: %w", err)
			}
			updated = append(updated, j)
		}
		after = append(after, *j)
	}
	if err = releaseConflict(after); err != nil {
		return err
	}
	if err = checkReviewedDateMembers(after); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error {
		if err := checkCorrectionSnapshot(tx, bodies, release, number, previewBody); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM release_previews WHERE release=? AND id=?", release, number)
		return err
	}, updated...)
}
