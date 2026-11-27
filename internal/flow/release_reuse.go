package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ReleaseSupplier describes current accepted values, not the historical values
// of a Correction. Correction records contain no historical tag values.
type ReleaseSupplier struct {
	ID                 int64
	Revision           int
	Source, SourceHash string
	Tags               map[string][]string
	Sources            map[string]string
}

// ReleaseAuthority binds the entire explicit membership and every current
// supplying approval. Unapproved members' unrelated review edits do not affect it.
type ReleaseAuthority struct {
	Members   map[int64]Membership
	Suppliers []ReleaseSupplier
}

// ReleaseReuse is a separate consent to reuse exact accepted shared values.
// It is unapproved in DraftRelease and provenance only in AcceptedRelease.
type ReleaseReuse struct {
	Source, SourceHash string
	Revision           int
	Authority          ReleaseAuthority
	Keys               []string
	At                 time.Time
}

type ReleaseReuseField struct {
	Key                         string
	Imported, Current, Accepted []string
	Manual, Equal               bool
}

type ReleaseReusePage struct {
	Authority ReleaseAuthority
	Token     string
	Fields    []ReleaseReuseField
	Problem   string
}

func (j Job) canReuseRelease() error {
	if j.State != "review" || j.Approved != nil || j.Pending != nil || j.Release == nil {
		return errors.New("release values need a first-ever approval review, explicit release membership and no pending work")
	}
	return nil
}

// releaseAuthority checks current saved approvals and actual source bytes.
// Call under the store lock. Neither imports nor correction history supply tags.
func (s *Store) releaseAuthority(j Job, jobs []Job) (ReleaseAuthority, error) {
	return s.releaseAuthorityContext(context.Background(), j, jobs)
}

func (s *Store) releaseAuthorityContext(ctx context.Context, j Job, jobs []Job) (ReleaseAuthority, error) {
	a := ReleaseAuthority{Members: map[int64]Membership{}}
	if err := j.canReuseRelease(); err != nil {
		return a, err
	}
	for _, member := range members(jobs, j.Release.ID) {
		a.Members[member.ID] = *member.Release
		if member.ID == j.ID || member.Approved == nil {
			continue
		}
		if member.State == "replaced" || member.ApprovedSourceHash != member.SourceHash {
			return a, errors.New("a release member's current source lacks approval; review it before reusing release values")
		}
		if err := s.checkTitleSourceContext(ctx, member); err != nil {
			return a, fmt.Errorf("release member %d: %w", member.ID, err)
		}
		p := ReleaseSupplier{ID: member.ID, Revision: member.Revision, Source: member.Source, SourceHash: member.SourceHash,
			Tags: map[string][]string{}, Sources: map[string]string{}}
		for _, key := range Correctable {
			p.Tags[key], p.Sources[key] = member.Approved.Tags[key], member.FieldSources[key]
		}
		if err := checkCorrection(p.Tags); err != nil {
			return a, fmt.Errorf("release member %d: %w", member.ID, err)
		}
		if len(a.Suppliers) > 0 && !reflect.DeepEqual(p.Tags, a.Suppliers[0].Tags) {
			return a, errors.New("approved release members disagree on current shared values; resolve the release correction first")
		}
		a.Suppliers = append(a.Suppliers, p)
	}
	if len(a.Suppliers) == 0 {
		return a, errors.New("this release has no approved member to supply accepted values")
	}
	return a, s.checkTitleSourceContext(ctx, j)
}

// releaseToken protects the exact comparison, including the target review.
func releaseToken(j Job, a ReleaseAuthority) string {
	b, _ := json.Marshal(struct {
		ID                 int64
		Revision           int
		Source, SourceHash string
		Authority          ReleaseAuthority
	}{j.ID, j.Revision, j.Source, j.SourceHash, a})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (s *Store) ReleaseValues(id int64) (ReleaseReusePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return ReleaseReusePage{}, err
	}
	return s.releaseValues(j)
}

// ReviewReleaseValues bounds only the optional Review comparison. Mutation and
// approval paths retain their existing contracts and independently recheck it.
func (s *Store) ReviewReleaseValues(id int64) (ReleaseReusePage, error) {
	return s.reviewReleaseValues(id, nil)
}

// ReviewReleaseValuesForJob refuses a comparison if the displayed row changed.
func (s *Store) ReviewReleaseValuesForJob(j Job) (ReleaseReusePage, error) {
	if j.reviewObservation == nil {
		return ReleaseReusePage{}, errors.New("release comparison incomplete: displayed review has no saved observation")
	}
	return s.reviewReleaseValues(j.ID, j.reviewObservation)
}

func (s *Store) reviewReleaseValues(id int64, expected *reviewObservation) (ReleaseReusePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reviewReleaseValuesLocked(id, expected)
}

func (s *Store) reviewReleaseValuesLocked(id int64, expected *reviewObservation) (ReleaseReusePage, error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ReleaseReusePage{}, err
	}
	defer tx.Rollback()
	var size sql.NullInt64
	if err = tx.QueryRow("SELECT octet_length(body) FROM jobs WHERE id=?", id).Scan(&size); err != nil {
		return ReleaseReusePage{}, err
	}
	if !size.Valid || size.Int64 > MaxInitialRecordBytes {
		return ReleaseReusePage{}, errors.New("release comparison incomplete: saved job is missing or too large")
	}
	if err = checkNoEditionHoldWithSourceLimit(tx, id, MaxInitialRecordBytes); err != nil {
		return ReleaseReusePage{}, err
	}
	var raw, source sql.NullString
	if err = tx.QueryRow("SELECT CASE WHEN octet_length(body) <= ? THEN body END, CASE WHEN octet_length(source) <= ? THEN source END FROM jobs WHERE id=?", MaxInitialRecordBytes, MaxInitialRecordBytes, id).Scan(&raw, &source); err != nil {
		return ReleaseReusePage{}, err
	}
	if !raw.Valid || !source.Valid {
		return ReleaseReusePage{}, errors.New("release comparison incomplete: saved job is missing or too large")
	}
	if expected != nil && (raw.String != expected.body || source.String != expected.source) {
		return ReleaseReusePage{}, errors.New("release comparison incomplete: displayed review changed; reload")
	}
	var target Job
	if err = unmarshalJob([]byte(raw.String), &target); err != nil {
		return ReleaseReusePage{}, err
	}
	rows, err := tx.Query("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs ORDER BY id DESC", MaxInitialRecordBytes)
	if err != nil {
		return ReleaseReusePage{}, err
	}
	var jobs []Job
	total := 0
	for rows.Next() {
		var body sql.NullString
		if err = rows.Scan(&body); err != nil {
			break
		}
		if !body.Valid {
			err = errors.New("release comparison incomplete: a saved job exceeds the safe size or is missing")
			break
		}
		var member Job
		if err = unmarshalJob([]byte(body.String), &member); err != nil {
			break
		}
		if target.Release != nil && member.Release != nil && member.Release.ID == target.Release.ID {
			if total+len(body.String) > MaxInitialJobBytes {
				err = errors.New("release comparison incomplete: release members exceed the safe comparison limit")
				break
			}
			total += len(body.String)
			jobs = append(jobs, member)
		}
	}
	if err == nil {
		err = rows.Err()
	}
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return ReleaseReusePage{}, err
	}
	if err = tx.Commit(); err != nil {
		return ReleaseReusePage{}, err
	}
	return s.releaseValuesFromMembers(target, jobs)
}

// readReleaseMembers decodes every job in List order before authority checks.
// Call under the store lock. Retain complete jobs only for the target release;
// a very large single release remains unbounded, as does each decoded job.
func readReleaseMembers(q holdQuery, target Job) ([]Job, error) {
	rows, err := q.Query("SELECT body FROM jobs ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var body string
		if err = rows.Scan(&body); err != nil {
			return nil, err
		}
		var j Job
		if err = unmarshalJob([]byte(body), &j); err != nil {
			return nil, err
		}
		if target.Release != nil && j.Release != nil && j.Release.ID == target.Release.ID {
			jobs = append(jobs, j)
		}
	}
	return jobs, rows.Err()
}

// releaseValues reads current authority under the caller's store lock.
func (s *Store) releaseValues(j Job) (ReleaseReusePage, error) {
	p := ReleaseReusePage{}
	jobs, err := readReleaseMembers(s.db, j)
	if err != nil {
		return p, err
	}
	return s.releaseValuesFromMembers(j, jobs)
}

func (s *Store) releaseValuesFromMembers(j Job, jobs []Job) (ReleaseReusePage, error) {
	p := ReleaseReusePage{}
	var err error
	p.Authority, err = s.releaseAuthority(j, jobs)
	if err != nil {
		p.Problem = err.Error()
		return p, nil
	}
	p.Token = releaseToken(j, p.Authority)
	if d := j.DraftRelease; d != nil && !reflect.DeepEqual(d.Authority, p.Authority) {
		p.Problem = "saved release choices are stale; discard them and select again from the current comparison"
	}
	for _, key := range Correctable {
		current := j.Proposed.Tags[key]
		if d := j.DraftRelease; d != nil && slices.Contains(d.Keys, key) {
			current = d.Authority.Suppliers[0].Tags[key]
		}
		v, manual := j.Draft[key]
		if manual {
			current = strings.Split(v, "\n")
		}
		accepted := p.Authority.Suppliers[0].Tags[key]
		p.Fields = append(p.Fields, ReleaseReuseField{Key: key, Imported: j.Proposed.Tags[key], Current: current,
			Accepted: accepted, Manual: manual, Equal: reflect.DeepEqual(current, accepted)})
	}
	return p, nil
}

// SelectReleaseValues saves only a source-bound decision and review edits.
// A competing manual value must be resolved in normal Review, never overwritten.
func (s *Store) SelectReleaseValues(id int64, rev int, sourceHash, token string, draft map[string]string, keys []string, confirmed bool) error {
	if !confirmed {
		return errors.New("release consent is required for these unapproved shared values")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.SourceHash != sourceHash {
		return errors.New("release review or source changed; reload before selecting values")
	}
	if j.DraftRelease != nil {
		return errors.New("discard the saved release choices before selecting again")
	}
	jobs, err := readReleaseMembers(s.db, j)
	if err != nil {
		return err
	}
	a, err := s.releaseAuthority(j, jobs)
	if err != nil {
		return err
	}
	if token != releaseToken(j, a) {
		return errors.New("release comparison changed; reload and compare again")
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if len(keys) == 0 {
		return errors.New("choose at least one release field")
	}
	seen := map[string]bool{}
	for _, key := range keys {
		if seen[key] || !slices.Contains(Correctable, key) {
			return errors.New("choose each offered release field at most once")
		}
		seen[key] = true
		if value, manual := j.Draft[key]; manual && !slices.Equal(strings.Split(value, "\n"), a.Suppliers[0].Tags[key]) {
			return fmt.Errorf("%s conflicts with your manual draft; set it to the accepted value or back to the imported value in Review before selecting", key)
		}
	}
	j.DraftRelease = &ReleaseReuse{Source: j.Source, SourceHash: j.SourceHash, Revision: j.Revision,
		Authority: a, Keys: slices.Clone(keys), At: time.Now().UTC()}
	j.decision = "Accepted release values selected UNAPPROVED with explicit consent. Review edits saved; no files changed or work queued. Final approval is separate."
	return s.save(&j)
}

func (s *Store) DiscardReleaseValues(id int64, rev int, sourceHash string, draft map[string]string, confirmed bool) error {
	if !confirmed {
		return errors.New("release consent is required to discard the unapproved choices")
	}
	_, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil || j.SourceHash != sourceHash || j.DraftRelease == nil {
			return errors.New("no current first-approval release choices can be discarded")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		j.DraftRelease = nil
		j.decision = "Unapproved release choices discarded; review edits saved. No files changed or work queued."
		return nil
	})
	return err
}

// checkReleaseReuse refuses stale authority and competing edits. It never
// substitutes new values. The normal approval path retains all its other gates.
func (s *Store) checkReleaseReuse(ctx context.Context, j Job, jobs []Job, m Metadata) error {
	d := j.DraftRelease
	if d == nil {
		return nil
	}
	if d.Source != j.Source || d.SourceHash != j.SourceHash || d.At.IsZero() {
		return errors.New("release choices belong to an earlier source; discard and review again")
	}
	a, err := s.releaseAuthorityContext(ctx, j, jobs)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(a, d.Authority) {
		return errors.New("release membership or supplying approval changed; discard and select release values again")
	}
	for _, key := range d.Keys {
		values := d.Authority.Suppliers[0].Tags[key]
		if !slices.Equal(m.Tags[key], values) {
			return fmt.Errorf("%s conflicts with the selected release value; discard the release choice to use a manual edit, or restore the selected value", key)
		}
	}
	return nil
}
