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

// A preview retains both independent written decisions with the exact native request.
type ProviderAlbumPreview struct {
	Number                  int64 `json:"-"`
	Version                 int
	AttemptID               int64
	Attempt                 ProviderAlbumAttempt
	TitleNote, NonMixedNote string
	TitleAt, NonMixedAt, At time.Time
}

type ProviderAlbumEffect struct {
	ID      int64
	Before  []string
	Source  string
	Applied bool
}

type albumReadQuery interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type ProviderAlbumDecision struct {
	Version     int
	Preview     int64
	Review      ProviderAlbumPreview
	ConsentedAt time.Time
	Members     []ProviderAlbumEffect
}

func readAlbumPreview(raw []byte, id int64) (ProviderAlbumPreview, error) {
	var p ProviderAlbumPreview
	bad := errors.New("unsupported or damaged MusicBrainz ALBUM preview; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(p), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "AttemptID", "Attempt", "TitleNote", "NonMixedNote", "TitleAt", "NonMixedAt", "At"}, "", &p) != nil {
		return p, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return p, bad
	}
	a, err := readAlbumAttempt(fields["Attempt"], p.AttemptID)
	if err != nil || id < 1 || p.Version != 1 || a.Status != "observed" || originalRecordingTitleNote(p.TitleNote) != nil || originalRecordingTitleNote(p.NonMixedNote) != nil || p.TitleAt.IsZero() || p.NonMixedAt.IsZero() || p.At.Before(a.ObservedAt) || p.TitleAt.After(p.At) || p.NonMixedAt.After(p.At) || p.TitleAt.Before(a.ObservedAt) || p.NonMixedAt.Before(a.ObservedAt) {
		return p, bad
	}
	p.Attempt = a
	p.Number = id
	return p, nil
}

func (s *Store) loadProviderAlbumPreviews(release int64) ([]ProviderAlbumPreview, int, error) {
	return s.loadProviderAlbumPreviewsUsing(s.db, release)
}

func (s *Store) loadProviderAlbumPreviewsUsing(q albumReadQuery, release int64) ([]ProviderAlbumPreview, int, error) {
	attempts, _, err := s.loadAlbumAttemptsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Query("SELECT id,CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_album_previews WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var previews []ProviderAlbumPreview
	total := 0
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid || len(previews) >= maxLayoutMembers {
			return nil, 0, errors.New("MusicBrainz ALBUM preview history exceeds capacity; it was preserved")
		}
		total += len(raw.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("MusicBrainz ALBUM preview history exceeds capacity; it was preserved")
		}
		p, err := readAlbumPreview([]byte(raw.String), id)
		if err != nil {
			return nil, 0, err
		}
		i := slices.IndexFunc(attempts, func(a ProviderAlbumAttempt) bool { return a.Number == p.AttemptID })
		if i < 0 || !reflect.DeepEqual(attempts[i], p.Attempt) {
			return nil, 0, errors.New("saved MusicBrainz ALBUM preview does not match its request; it was preserved")
		}
		previews = append(previews, p)
	}
	return previews, total, rows.Err()
}

func (s *Store) loadProviderAlbumPreview(release int64) (*ProviderAlbumPreview, error) {
	return s.loadProviderAlbumPreviewUsing(s.db, release)
}

func (s *Store) loadProviderAlbumPreviewUsing(q albumReadQuery, release int64) (*ProviderAlbumPreview, error) {
	previews, _, err := s.loadProviderAlbumPreviewsUsing(q, release)
	if err != nil || len(previews) == 0 {
		return nil, err
	}
	return &previews[len(previews)-1], nil
}

func (s *Store) loadProviderAlbumDecisions(release int64) ([]ProviderAlbumDecision, int, error) {
	return s.loadProviderAlbumDecisionsUsing(s.db, release)
}

func (s *Store) loadProviderAlbumDecisionsUsing(q albumReadQuery, release int64) ([]ProviderAlbumDecision, int, error) {
	previews, _, err := s.loadProviderAlbumPreviewsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Query("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_album_applications WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var decisions []ProviderAlbumDecision
	total := 0
	for rows.Next() {
		var raw sql.NullString
		if err = rows.Scan(&raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid || len(decisions) >= maxLayoutMembers {
			return nil, 0, errors.New("MusicBrainz ALBUM application history exceeds capacity; it was preserved")
		}
		total += len(raw.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("MusicBrainz ALBUM application history exceeds capacity; it was preserved")
		}
		var d ProviderAlbumDecision
		var fields map[string]json.RawMessage
		bad := errors.New("unsupported or damaged MusicBrainz ALBUM application; it was preserved")
		b := []byte(raw.String)
		if !json.Valid(b) || !validJSONUnicode(b) || checkEditionRawEvidence(b, reflect.TypeOf(d), 0) != nil || readSavedMediumFormat(b, []string{"Version", "Preview", "Review", "ConsentedAt", "Members"}, "", &d) != nil || json.Unmarshal(b, &fields) != nil {
			return nil, 0, bad
		}
		p, err := readAlbumPreview(fields["Review"], d.Preview)
		i := slices.IndexFunc(previews, func(saved ProviderAlbumPreview) bool { return saved.Number == d.Preview })
		if err != nil || i < 0 || !reflect.DeepEqual(previews[i], p) || d.Version != 1 || d.ConsentedAt.Before(p.At) || len(d.Members) != len(p.Attempt.Members) || slices.ContainsFunc(decisions, func(old ProviderAlbumDecision) bool { return old.Preview == d.Preview }) {
			return nil, 0, bad
		}
		var members []json.RawMessage
		if json.Unmarshal(fields["Members"], &members) != nil || len(members) != len(d.Members) {
			return nil, 0, bad
		}
		changed := false
		for i, effect := range d.Members {
			var checked ProviderAlbumEffect
			want := p.Attempt.Members[i].Approved && !slices.Equal(effect.Before, []string{p.Attempt.Title})
			if readSavedMediumFormat(members[i], []string{"ID", "Before", "Source", "Applied"}, "Before", &checked) != nil || effect.ID != p.Attempt.Members[i].ID || effect.Applied != want || effect.Applied && effect.Source != "imported" && effect.Source != "MusicBrainz" {
				return nil, 0, bad
			}
			changed = changed || effect.Applied
		}
		if !changed {
			return nil, 0, bad
		}
		d.Review = p
		decisions = append(decisions, d)
	}
	return decisions, total, rows.Err()
}

// Capture the exact retained evidence rows, including IDs and raw bytes. The
// existing parsers still validate them before any decision is saved.
type albumEvidenceRow struct {
	ID   int64
	Body string
}

func albumEvidenceSnapshot(q albumReadQuery, release int64) ([3][]albumEvidenceRow, error) {
	var snapshot [3][]albumEvidenceRow
	queries := [...]string{
		"SELECT id, CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_album_observations WHERE release=? ORDER BY id LIMIT ?",
		"SELECT id, CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_album_previews WHERE release=? ORDER BY id LIMIT ?",
		"SELECT id, CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_album_applications WHERE release=? ORDER BY id LIMIT ?",
	}
	for i, query := range queries {
		rows, err := q.Query(query, maxProviderAlbumBytes, release, maxLayoutMembers+1)
		if err != nil {
			return snapshot, err
		}
		total := 0
		for rows.Next() {
			var row albumEvidenceRow
			var body sql.NullString
			if err = rows.Scan(&row.ID, &body); err != nil {
				break
			}
			if !body.Valid || len(snapshot[i]) >= maxLayoutMembers {
				err = errors.New("MusicBrainz ALBUM evidence history exceeds capacity; it was preserved")
				break
			}
			total += len(body.String)
			if total > maxProviderAlbumBytes {
				err = errors.New("MusicBrainz ALBUM evidence history exceeds capacity; it was preserved")
				break
			}
			row.Body = body.String
			snapshot[i] = append(snapshot[i], row)
		}
		if err == nil {
			err = rows.Err()
		}
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return snapshot, err
		}
	}
	return snapshot, nil
}

// A previous provider value is replaceable only when this slice's retained,
// applied decision proves which source and member it came from.
func priorAlbumApplication(j Job, decisions []ProviderAlbumDecision) bool {
	for i := len(decisions) - 1; i >= 0; i-- {
		d := decisions[i]
		for n, effect := range d.Members {
			if effect.ID == j.ID && effect.Applied {
				return d.Review.Attempt.Title == j.Approved.Value("ALBUM") && d.Review.Attempt.Members[n].SourceHash == j.SourceHash
			}
		}
	}
	return false
}

// checkProviderAlbumApplication revalidates the latest native observation,
// source and output files, member bodies, exact identities, layout and priority.
// The caller holds s.mu.
func (s *Store) checkProviderAlbumApplication(release int64, a ProviderAlbumAttempt) ([]CorrectionRow, error) {
	return s.checkProviderAlbumApplicationUsing(s.db, release, a)
}

func (s *Store) checkProviderAlbumApplicationUsing(q albumReadQuery, release int64, a ProviderAlbumAttempt) ([]CorrectionRow, error) {
	attempts, _, err := s.loadAlbumAttemptsUsing(q, release)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 || !reflect.DeepEqual(attempts[len(attempts)-1], a) || a.Status != "observed" {
		return nil, errors.New("the latest MusicBrainz ALBUM request is not this successful observation")
	}
	if err := s.checkAlbumPriorityUsing(q); err != nil {
		return nil, err
	}
	if !slices.Equal(s.settings.Priority, a.Order) || s.settings.PriorityEpoch != a.Epoch {
		return nil, errors.New("source order changed or a higher-priority provider is unresolved")
	}
	jobs, members, err := s.albumSnapshotUsing(q, context.Background(), release)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(members, a.Members) {
		return nil, errors.New("release members or saved source evidence changed since the observation")
	}
	title, err := checkAlbumLayout(a.Response, a.Release, jobs)
	if err != nil {
		return nil, err
	}
	if title != a.Title {
		return nil, errors.New("MusicBrainz title differs from the retained native observation")
	}
	decisions, _, err := s.loadProviderAlbumDecisionsUsing(q, release)
	if err != nil {
		return nil, err
	}
	var artist []string
	for _, j := range jobs {
		if j.Approved != nil {
			artist = slices.Clone(j.Approved.Tags["ALBUMARTIST"])
			break
		}
	}
	rows := s.correctionRows(jobs, map[string][]string{"ALBUM": {title}, "ALBUMARTIST": artist}, true)
	changes := 0
	for _, row := range rows {
		if row.Problem != "" {
			return nil, fmt.Errorf("%s: %s", row.Job.Source, row.Problem)
		}
		if !row.Approved || !row.CorrectsTags {
			continue
		}
		j := row.Job
		if _, ok := j.TrackCorrections["ALBUM"]; ok || j.FieldSources["ALBUM"] == "manual" || j.Correction != nil && slices.Contains(j.Correction.Fields, "ALBUM") {
			return nil, fmt.Errorf("%s: manual ALBUM correction is protected", j.Source)
		}
		if j.AcceptedAlbumTitle != nil || j.AcceptedChineseAlbumTitle != nil || j.FirstChineseAlbumTitle != nil || j.RecordingAlbumTitleChoice() != nil || j.ITunesAlbumReview() != nil || j.AcceptedITunesEdition != nil && j.AcceptedITunesEdition.AlbumReview != nil {
			return nil, fmt.Errorf("%s: earlier reviewed ALBUM evidence is protected", j.Source)
		}
		source := j.FieldSources["ALBUM"]
		if source != "imported" && !(source == "MusicBrainz" && priorAlbumApplication(j, decisions)) {
			return nil, fmt.Errorf("%s: existing ALBUM provenance %q cannot be safely replaced", j.Source, source)
		}
		changes++
	}
	if changes == 0 {
		return nil, errors.New("the observed ALBUM equals all approved values; no application is needed")
	}
	if _, _, err := prepareProviderAlbumApplication(rows, title); err != nil {
		return nil, err
	}
	return rows, nil
}

func prepareProviderAlbumApplication(rows []CorrectionRow, title string) ([]*Job, []ProviderAlbumEffect, error) {
	var updated []*Job
	var effects []ProviderAlbumEffect
	var after []Job
	for i := range rows {
		j := rows[i].Job
		m := j.Proposed
		if j.Approved != nil {
			m = *j.Approved
		}
		effect := ProviderAlbumEffect{ID: j.ID, Before: slices.Clone(m.Tags["ALBUM"]), Source: j.FieldSources["ALBUM"], Applied: rows[i].Approved && rows[i].CorrectsTags}
		effects = append(effects, effect)
		if effect.Applied {
			m.Tags = maps.Clone(m.Tags)
			m.Tags["ALBUM"] = []string{title}
			j.FieldSources = maps.Clone(j.FieldSources)
			if j.FieldSources == nil {
				j.FieldSources = map[string]string{}
			}
			j.FieldSources["ALBUM"] = "MusicBrainz"
			if err := m.Validate(); err != nil {
				return nil, nil, err
			}
			if !slices.Equal(m.Published()["ALBUM"], []string{title}) {
				return nil, nil, errors.New("ALBUM would be omitted by publication policy")
			}
			j.Approved = &m
			if j.State == "published" {
				if j.Retry != nil {
					return nil, nil, fmt.Errorf("%s: saved retry state must be resolved first", j.Source)
				}
				j.queue()
			}
			j.Message = "MusicBrainz release ALBUM applied with separate consent. Existing output stays until validated replacement."
			if err := checkRecordingObservationSize(j); err != nil {
				return nil, nil, err
			}
			// Do not silently discard unrelated revision-bound previews or requests.
			projected := jobForSave(j)
			projected.Revision = j.Revision
			if !reflect.DeepEqual(projected, j) {
				return nil, nil, fmt.Errorf("%s: other saved review or request state would change; resolve it first", j.Source)
			}
			updated = append(updated, &j)
		}
		after = append(after, j)
	}
	if err := releaseConflict(after); err != nil {
		return nil, nil, err
	}
	return updated, effects, nil
}

func (s *Store) PreviewProviderAlbum(release, attempt int64, titleNote, nonMixedNote string, titleConsent, nonMixedConsent bool) (int64, error) {
	if !titleConsent || !nonMixedConsent {
		return 0, errors.New("original album title and non-mixed release require separate consents")
	}
	if err := originalRecordingTitleNote(titleNote); err != nil {
		return 0, err
	}
	if err := originalRecordingTitleNote(nonMixedNote); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts, _, err := s.loadAlbumAttempts(release)
	if err != nil {
		return 0, err
	}
	if len(attempts) == 0 || attempts[len(attempts)-1].Number != attempt || attempts[len(attempts)-1].Status != "observed" {
		return 0, errors.New("the latest MusicBrainz ALBUM request has no successful title observation")
	}
	a := attempts[len(attempts)-1]
	rows, err := s.checkProviderAlbumApplication(release, a)
	if err != nil {
		return 0, err
	}
	previews, previewBytes, err := s.loadProviderAlbumPreviews(release)
	if err != nil {
		return 0, err
	}
	if len(previews) >= maxLayoutMembers {
		return 0, errors.New("MusicBrainz ALBUM preview history is full")
	}
	decisions, total, err := s.loadProviderAlbumDecisions(release)
	if err != nil {
		return 0, err
	}
	if len(decisions) >= maxLayoutMembers {
		return 0, errors.New("MusicBrainz ALBUM application history is full")
	}
	now := time.Now().UTC()
	if now.Before(a.ObservedAt) {
		return 0, errors.New("system time precedes the retained observation")
	}
	p := ProviderAlbumPreview{Version: 1, AttemptID: attempt, Attempt: a, TitleNote: titleNote, NonMixedNote: nonMixedNote, TitleAt: now, NonMixedAt: now, At: now}
	_, effects, err := prepareProviderAlbumApplication(rows, a.Title)
	if err != nil {
		return 0, err
	}
	reservation := ProviderAlbumDecision{Version: 1, Preview: math.MaxInt64, Review: p, ConsentedAt: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC), Members: effects}
	reserved, err := json.Marshal(reservation)
	if err != nil {
		return 0, err
	}
	if total+len(reserved) > maxProviderAlbumBytes {
		return 0, errors.New("MusicBrainz ALBUM application history cannot retain this decision")
	}
	b, err := json.Marshal(p)
	if err != nil || previewBytes+len(b) > maxProviderAlbumBytes {
		return 0, errors.New("MusicBrainz ALBUM preview history is full")
	}
	result, err := s.db.Exec("INSERT INTO release_album_previews(release,body) VALUES(?,?)", release, string(b))
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) ProviderAlbum(release int64) (ProviderAlbumPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page := ProviderAlbumPage{Release: release, Order: slices.Clone(s.settings.Priority)}
	var err error
	page.Attempts, _, err = s.loadAlbumAttempts(release)
	if err != nil {
		return page, err
	}
	page.Previews, _, err = s.loadProviderAlbumPreviews(release)
	if err != nil {
		return page, err
	}
	if len(page.Previews) > 0 {
		page.Preview = &page.Previews[len(page.Previews)-1]
	}
	page.Decisions, _, err = s.loadProviderAlbumDecisions(release)
	if err != nil {
		return page, err
	}
	if len(page.Attempts) > 0 {
		last := page.Attempts[len(page.Attempts)-1]
		page.Latest = &last
		page.Interrupted = last.Status == "pending" && s.albumRequests[release] != last.Number
	}
	_, page.Members, page.RequestBlocked = s.albumSnapshot(context.Background(), release)
	if page.RequestBlocked == nil {
		page.Token = albumSnapshotToken(release, page.Members, s.settings)
		page.RequestBlocked = s.checkAlbumPriority()
	}
	if page.Preview != nil {
		page.Blocked = page.RequestBlocked
		if slices.ContainsFunc(page.Decisions, func(d ProviderAlbumDecision) bool { return d.Preview == page.Preview.Number }) {
			page.Blocked = errors.New("this preview was already applied")
		}
		if page.Blocked == nil {
			page.Rows, page.Blocked = s.checkProviderAlbumApplication(release, page.Preview.Attempt)
		}
	}

	return page, nil
}

// ProviderAlbumReleases keeps retained requests visible after membership leaves.
func (s *Store) ProviderAlbumReleases() ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT DISTINCT release FROM release_album_observations ORDER BY release")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var releases []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id < 1 {
			return nil, errors.New("invalid saved MusicBrainz ALBUM release")
		}
		releases = append(releases, id)
	}
	return releases, rows.Err()
}

func (s *Store) ApplyProviderAlbum(release, number int64, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz ALBUM application consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	evidence, err := albumEvidenceSnapshot(s.db, release)
	if err != nil {
		return err
	}
	p, err := s.loadProviderAlbumPreview(release)
	if err != nil {
		return err
	}
	if p == nil || p.Number != number {
		return errors.New("this MusicBrainz ALBUM preview is no longer current")
	}
	rows, err := s.checkProviderAlbumApplication(release, p.Attempt)
	if err != nil {
		return err
	}
	decisions, total, err := s.loadProviderAlbumDecisions(release)
	if err != nil {
		return err
	}
	if len(decisions) >= maxLayoutMembers {
		return errors.New("MusicBrainz ALBUM application history is full")
	}
	if slices.ContainsFunc(decisions, func(d ProviderAlbumDecision) bool { return d.Preview == number }) {
		return errors.New("this MusicBrainz ALBUM preview was already applied")
	}
	now := time.Now().UTC()
	if now.Before(p.At) {
		return errors.New("system time precedes this preview")
	}
	updated, effects, err := prepareProviderAlbumApplication(rows, p.Attempt.Title)
	if err != nil {
		return err
	}
	d := ProviderAlbumDecision{Version: 1, Preview: number, Review: *p, ConsentedAt: now, Members: effects}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if total+len(b) > maxProviderAlbumBytes {
		return errors.New("MusicBrainz ALBUM application history is full")
	}
	return s.update(func(tx *sql.Tx) error {
		currentEvidence, err := albumEvidenceSnapshot(tx, release)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(evidence, currentEvidence) {
			return errors.New("MusicBrainz ALBUM evidence changed; preview again")
		}
		current, err := s.loadProviderAlbumPreviewUsing(tx, release)
		if err != nil {
			return err
		}
		if current == nil || !reflect.DeepEqual(current, p) {
			return errors.New("this MusicBrainz ALBUM preview is no longer current")
		}
		checked, err := s.checkProviderAlbumApplicationUsing(tx, release, p.Attempt)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(checked, rows) {
			return errors.New("MusicBrainz ALBUM application changed; preview again")
		}
		_, err = tx.Exec("INSERT INTO release_album_applications(release,body) VALUES(?,?)", release, string(b))
		return err
	}, updated...)
}
