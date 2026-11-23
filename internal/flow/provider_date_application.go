package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"time"
)

const (
	maxProviderDateApplications     = maxLayoutMembers
	maxProviderDateApplicationBytes = 1 << 20
)

type ProviderDateApplicationPreview struct {
	Number   int64 `json:"-"`
	Version  int
	Evidence ProviderDateEvidence
	At       time.Time
}

type ProviderDateApplicationMember struct {
	ID      int64
	Before  []string
	Source  string
	Applied bool
}

type ProviderDateDecision struct {
	Version                  int
	Preview                  int64
	PreviewedAt, ConsentedAt time.Time
	Evidence                 ProviderDateEvidence
	Members                  []ProviderDateApplicationMember
}

type ProviderDateApplicationPage struct {
	Release   int64
	Preview   *ProviderDateApplicationPreview
	Rows      []CorrectionRow
	Decisions []ProviderDateDecision
	Blocked   error
}

// The native response remains a string, so its exact bytes survive JSON storage.
// The enclosing records are strict: unknown, duplicate, missing or null evidence
// must not be discarded by a later write.
func readDateApplicationRecord(raw []byte, dst any, required []string) error {
	if len(raw) == 0 || len(raw) > maxProviderDateApplicationBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(dst).Elem(), 0) != nil || readSavedMediumFormat(raw, required, "", dst) != nil {
		return errors.New("unsupported or damaged saved MusicBrainz DATE application evidence")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return errors.New("invalid MusicBrainz DATE application evidence")
	}
	var evidence json.RawMessage
	for k, v := range fields {
		if k == "Evidence" {
			evidence = v
		}
	}
	var e ProviderDateEvidence
	if json.Unmarshal(evidence, &e) != nil || validateProviderDateEvidence(evidence, e, e.Generation) != nil {
		return errors.New("invalid retained MusicBrainz DATE evidence")
	}
	return nil
}

func (s *Store) loadProviderDateApplicationPreview(release int64) (*ProviderDateApplicationPreview, error) {
	var n int64
	var body sql.NullString
	err := s.db.QueryRow("SELECT id,CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_date_application_previews WHERE release=?", maxProviderDateApplicationBytes, release).Scan(&n, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p ProviderDateApplicationPreview
	if !body.Valid || readDateApplicationRecord([]byte(body.String), &p, []string{"Version", "Evidence", "At"}) != nil || p.Version != 1 || n < 1 || p.At.IsZero() || p.At.Before(p.Evidence.ObservedAt) {
		return nil, errors.New("unsupported or damaged saved MusicBrainz DATE preview; it was preserved")
	}
	p.Number = n
	return &p, nil
}

// Applications are append-only and independently bounded, including response bytes.
func (s *Store) loadProviderDateDecisions(release int64) ([]ProviderDateDecision, int, error) {
	rows, err := s.db.Query("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_date_applications WHERE release=? ORDER BY id LIMIT ?", maxProviderDateApplicationBytes, release, maxProviderDateApplications+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var decisions []ProviderDateDecision
	total := 0
	for rows.Next() {
		var raw sql.NullString
		if err = rows.Scan(&raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid {
			return nil, 0, errors.New("saved MusicBrainz DATE application exceeds capacity")
		}
		total += len(raw.String)
		if len(decisions) >= maxProviderDateApplications || total > maxProviderDateApplicationBytes {
			return nil, 0, errors.New("MusicBrainz DATE application history capacity reached")
		}
		var d ProviderDateDecision
		if readDateApplicationRecord([]byte(raw.String), &d, []string{"Version", "Preview", "PreviewedAt", "ConsentedAt", "Evidence", "Members"}) != nil || d.Version != 1 || d.Preview < 1 || d.PreviewedAt.Before(d.Evidence.ObservedAt) || d.ConsentedAt.Before(d.PreviewedAt) || len(d.Members) != len(d.Evidence.Members) {
			return nil, 0, errors.New("unsupported or damaged saved MusicBrainz DATE application; it was preserved")
		}
		var top map[string]json.RawMessage
		var members []json.RawMessage
		if json.Unmarshal([]byte(raw.String), &top) != nil || json.Unmarshal(top["Members"], &members) != nil || len(members) != len(d.Members) {
			return nil, 0, errors.New("damaged MusicBrainz DATE application members")
		}
		changed := false
		for i, m := range d.Members {
			var checked ProviderDateApplicationMember
			wantApplied := d.Evidence.Members[i].Approved && !slices.Equal(m.Before, []string{d.Evidence.Date})
			validSource := m.Source == "imported" || m.Source == "" && len(m.Before) == 0
			if readSavedMediumFormat(members[i], []string{"ID", "Before", "Source", "Applied"}, "Before", &checked) != nil || m.ID != d.Evidence.Members[i].ID || m.Applied != wantApplied || m.Applied && !validSource {
				return nil, 0, errors.New("damaged MusicBrainz DATE application member")
			}
			changed = changed || m.Applied
		}
		if !changed {
			return nil, 0, errors.New("damaged MusicBrainz DATE application with no changed member")
		}
		decisions = append(decisions, d)
	}
	return decisions, total, rows.Err()
}

func retainedProviderDate(a *ProviderDateAttempt, generation int64) *ProviderDateEvidence {
	if a == nil {
		return nil
	}
	if a.Observation != nil && a.Observation.Generation == generation {
		return a.Observation
	}
	for i := range a.History {
		if a.History[i].Generation == generation {
			return &a.History[i]
		}
	}
	return nil
}

// Recheck both the exact retained observation and all current source, output,
// accepted identity, layout and member bindings. The caller holds s.mu.
func (s *Store) checkProviderDateApplication(release int64, e ProviderDateEvidence) ([]CorrectionRow, error) {
	a, err := s.loadProviderDate(release)
	if err != nil {
		return nil, err
	}
	retained := retainedProviderDate(a, e.Generation)
	if retained == nil || !reflect.DeepEqual(*retained, e) {
		return nil, errors.New("the selected retained MusicBrainz observation changed; preview again")
	}
	jobs, members, err := s.dateSnapshot(context.Background(), release, true)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(members, e.Members) {
		return nil, errors.New("release members or their saved evidence changed since the observation")
	}
	value, precision, err := providerDateValue([]byte(e.Response), jobs)
	if err != nil {
		return nil, err
	}
	if value != e.Date || precision != e.Precision {
		return nil, errors.New("MusicBrainz date or precision no longer matches the retained observation")
	}
	rows := s.correctionRows(jobs, map[string][]string{"DATE": {value}}, true)
	changes := 0
	for _, row := range rows {
		if row.Problem != "" {
			return nil, fmt.Errorf("%s: %s", row.Job.Source, row.Problem)
		}
		if !row.Approved || !row.CorrectsTags {
			continue
		}
		j := row.Job
		if _, ok := j.TrackCorrections["DATE"]; ok || j.FieldSources["DATE"] == "manual" {
			return nil, fmt.Errorf("%s: manual DATE correction is protected", j.Source)
		}
		if j.DraftDate != nil || j.RecordingDateChoice() != nil || j.ITunesDateReview() != nil || j.AcceptedReleaseDate != nil || j.AcceptedITunesEdition != nil && j.AcceptedITunesEdition.DateReview != nil {
			return nil, fmt.Errorf("%s: an earlier reviewed DATE decision is protected", j.Source)
		}
		src := j.FieldSources["DATE"]
		if src != "imported" && !(src == "" && len(j.Approved.Tags["DATE"]) == 0) {
			return nil, fmt.Errorf("%s: existing DATE provenance %q cannot be safely replaced", j.Source, src)
		}
		changes++
	}
	if changes == 0 {
		return nil, errors.New("the observed date equals all approved dates; no application is needed")
	}
	if _, _, err := prepareProviderDateApplication(rows, e.Date); err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) PreviewProviderDate(release, generation int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadProviderDate(release)
	if err != nil {
		return 0, err
	}
	e := retainedProviderDate(a, generation)
	if e == nil {
		return 0, errors.New("select a retained successful MusicBrainz date observation")
	}
	rows, err := s.checkProviderDateApplication(release, *e)
	if err != nil {
		return 0, err
	}
	if _, err = s.loadProviderDateApplicationPreview(release); err != nil {
		return 0, err
	}
	decisions, total, err := s.loadProviderDateDecisions(release)
	if err != nil {
		return 0, err
	}
	if len(decisions) >= maxProviderDateApplications || total >= maxProviderDateApplicationBytes {
		return 0, errors.New("MusicBrainz DATE application history capacity reached")
	}
	p := ProviderDateApplicationPreview{Version: 1, Evidence: *e, At: time.Now().UTC()}
	if p.At.Before(e.ObservedAt) {
		return 0, errors.New("system time precedes the retained observation")
	}
	_, members, err := prepareProviderDateApplication(rows, e.Date)
	if err != nil {
		return 0, err
	}
	// Reserve enough space for the largest possible preview number and time.
	reservation := ProviderDateDecision{Version: 1, Preview: math.MaxInt64, PreviewedAt: p.At, ConsentedAt: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC), Evidence: *e, Members: members}
	reserved, err := json.Marshal(reservation)
	if err != nil {
		return 0, err
	}
	if total+len(reserved) > maxProviderDateApplicationBytes {
		return 0, errors.New("MusicBrainz DATE application history capacity reached; the earlier preview was preserved")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	if len(b) > maxProviderDateApplicationBytes {
		return 0, errors.New("MusicBrainz DATE preview exceeds capacity")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM release_date_application_previews WHERE release=?", release); err != nil {
		return 0, err
	}
	result, err := tx.Exec("INSERT INTO release_date_application_previews(release,body) VALUES(?,?)", release, string(b))
	if err != nil {
		return 0, err
	}
	n, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Store) ProviderDateApplication(release int64) (ProviderDateApplicationPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page := ProviderDateApplicationPage{Release: release}
	var err error
	page.Preview, err = s.loadProviderDateApplicationPreview(release)
	if err != nil {
		return page, err
	}
	page.Decisions, _, err = s.loadProviderDateDecisions(release)
	if err != nil {
		return page, err
	}
	if page.Preview != nil {
		page.Rows, page.Blocked = s.checkProviderDateApplication(release, page.Preview.Evidence)
	}
	return page, nil
}

// Prepare the exact approved changes without mutating saved job values. The same
// validation runs for preview and apply, including publication and group rules.
func prepareProviderDateApplication(rows []CorrectionRow, date string) ([]*Job, []ProviderDateApplicationMember, error) {
	var updated []*Job
	var members []ProviderDateApplicationMember
	var after []Job
	for i := range rows {
		j := rows[i].Job
		m := j.Proposed
		if j.Approved != nil {
			m = *j.Approved
		}
		effect := ProviderDateApplicationMember{ID: j.ID, Before: slices.Clone(m.Tags["DATE"]), Source: j.FieldSources["DATE"], Applied: rows[i].Approved && rows[i].CorrectsTags}
		members = append(members, effect)
		if effect.Applied {
			m.Tags = maps.Clone(m.Tags)
			m.Tags["DATE"] = []string{date}
			j.FieldSources = maps.Clone(j.FieldSources)
			if j.FieldSources == nil {
				j.FieldSources = map[string]string{}
			}
			j.FieldSources["DATE"] = "MusicBrainz"
			if err := m.Validate(); err != nil {
				return nil, nil, err
			}
			if !slices.Equal(m.Published()["DATE"], []string{date}) {
				return nil, nil, errors.New("DATE would be omitted by publication policy")
			}
			j.Approved, j.Warning = &m, m.Warnings()
			if j.State == "published" {
				j.queue()
			}
			j.Message = "MusicBrainz release DATE applied with separate consent. Existing output stays until validated replacement."
			if err := checkRecordingObservationSize(j); err != nil {
				return nil, nil, err
			}
			updated = append(updated, &j)
		}
		after = append(after, j)
	}
	if err := releaseConflict(after); err != nil {
		return nil, nil, err
	}
	if err := checkReviewedDateMembers(after); err != nil {
		return nil, nil, err
	}
	return updated, members, nil
}

func (s *Store) ApplyProviderDate(release, number int64, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz DATE application consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.loadProviderDateApplicationPreview(release)
	if err != nil {
		return err
	}
	if p == nil || p.Number != number {
		return errors.New("this MusicBrainz DATE preview is no longer current")
	}
	rows, err := s.checkProviderDateApplication(release, p.Evidence)
	if err != nil {
		return err
	}
	decisions, total, err := s.loadProviderDateDecisions(release)
	if err != nil {
		return err
	}
	if len(decisions) >= maxProviderDateApplications {
		return errors.New("MusicBrainz DATE application history capacity reached")
	}
	at := time.Now().UTC()
	if at.Before(p.At) {
		return errors.New("system time precedes this preview")
	}
	d := ProviderDateDecision{Version: 1, Preview: number, PreviewedAt: p.At, ConsentedAt: at, Evidence: p.Evidence}
	updated, members, err := prepareProviderDateApplication(rows, p.Evidence.Date)
	if err != nil {
		return err
	}
	d.Members = members
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if total+len(b) > maxProviderDateApplicationBytes {
		return errors.New("MusicBrainz DATE application history capacity reached")
	}
	return s.update(func(tx *sql.Tx) error {
		result, err := tx.Exec("DELETE FROM release_date_application_previews WHERE release=? AND id=?", release, number)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("this MusicBrainz DATE preview is no longer current")
		}
		_, err = tx.Exec("INSERT INTO release_date_applications(release,body) VALUES(?,?)", release, string(b))
		return err
	}, updated...)
}
