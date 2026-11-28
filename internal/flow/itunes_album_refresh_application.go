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
type ITunesAlbumRefreshPreview struct {
	Number                  int64 `json:"-"`
	Version                 int
	AttemptID               int64
	Attempt                 ITunesAlbumRefreshAttempt
	TitleNote, NonMixedNote string
	TitleAt, NonMixedAt, At time.Time
}

type ITunesAlbumRefreshEffect struct {
	ID      int64
	Before  []string
	Source  string
	Applied bool
}

type ITunesAlbumRefreshPage struct {
	Release        int64
	Order          []string
	Members        []ProviderDateMember
	Token          string
	Attempts       []ITunesAlbumRefreshAttempt
	Latest         *ITunesAlbumRefreshAttempt
	Interrupted    bool
	RequestBlocked error
	Blocked        error
	Preview        *ITunesAlbumRefreshPreview
	Previews       []ITunesAlbumRefreshPreview
	Rows           []CorrectionRow
	Decisions      []ITunesAlbumRefreshDecision
}

type ITunesAlbumRefreshDecision struct {
	Version     int
	Preview     int64
	Review      ITunesAlbumRefreshPreview
	ConsentedAt time.Time
	Members     []ITunesAlbumRefreshEffect
}

func readITunesAlbumRefreshPreview(raw []byte, id int64) (ITunesAlbumRefreshPreview, error) {
	var p ITunesAlbumRefreshPreview
	bad := errors.New("unsupported or damaged iTunes ALBUM preview; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(p), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "AttemptID", "Attempt", "TitleNote", "NonMixedNote", "TitleAt", "NonMixedAt", "At"}, "", &p) != nil {
		return p, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return p, bad
	}
	a, err := readITunesAlbumRefreshAttempt(fields["Attempt"], p.AttemptID)
	if err != nil || id < 1 || p.Version != 1 || a.Status != "observed" || originalRecordingTitleNote(p.TitleNote) != nil || originalRecordingTitleNote(p.NonMixedNote) != nil || p.TitleAt.IsZero() || p.NonMixedAt.IsZero() || p.At.Before(a.ObservedAt) || p.TitleAt.After(p.At) || p.NonMixedAt.After(p.At) || p.TitleAt.Before(a.ObservedAt) || p.NonMixedAt.Before(a.ObservedAt) {
		return p, bad
	}
	p.Attempt = a
	p.Number = id
	return p, nil
}

func (s *Store) loadITunesAlbumRefreshPreviews(release int64) ([]ITunesAlbumRefreshPreview, int, error) {
	return s.loadITunesAlbumRefreshPreviewsUsing(s.db, release)
}

func (s *Store) loadITunesAlbumRefreshPreviewsUsing(q albumReadQuery, release int64) ([]ITunesAlbumRefreshPreview, int, error) {
	attempts, _, err := s.loadITunesAlbumRefreshAttemptsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Query("SELECT id,CASE WHEN octet_length(body) <= ? THEN body END FROM release_itunes_album_previews WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var previews []ITunesAlbumRefreshPreview
	total := 0
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid || len(previews) >= maxLayoutMembers {
			return nil, 0, errors.New("iTunes ALBUM preview history exceeds capacity; it was preserved")
		}
		total += len(raw.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("iTunes ALBUM preview history exceeds capacity; it was preserved")
		}
		p, err := readITunesAlbumRefreshPreview([]byte(raw.String), id)
		if err != nil {
			return nil, 0, err
		}
		i := slices.IndexFunc(attempts, func(a ITunesAlbumRefreshAttempt) bool { return a.Number == p.AttemptID })
		if i < 0 || !reflect.DeepEqual(attempts[i], p.Attempt) {
			return nil, 0, errors.New("saved iTunes ALBUM preview does not match its request; it was preserved")
		}
		previews = append(previews, p)
	}
	return previews, total, rows.Err()
}

func (s *Store) loadITunesAlbumRefreshPreview(release int64) (*ITunesAlbumRefreshPreview, error) {
	return s.loadITunesAlbumRefreshPreviewUsing(s.db, release)
}

func (s *Store) loadITunesAlbumRefreshPreviewUsing(q albumReadQuery, release int64) (*ITunesAlbumRefreshPreview, error) {
	previews, _, err := s.loadITunesAlbumRefreshPreviewsUsing(q, release)
	if err != nil || len(previews) == 0 {
		return nil, err
	}
	return &previews[len(previews)-1], nil
}

func (s *Store) loadITunesAlbumRefreshDecisions(release int64) ([]ITunesAlbumRefreshDecision, int, error) {
	return s.loadITunesAlbumRefreshDecisionsUsing(s.db, release)
}

func (s *Store) loadITunesAlbumRefreshDecisionsUsing(q albumReadQuery, release int64) ([]ITunesAlbumRefreshDecision, int, error) {
	previews, _, err := s.loadITunesAlbumRefreshPreviewsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Query("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM release_itunes_album_applications WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var decisions []ITunesAlbumRefreshDecision
	total := 0
	for rows.Next() {
		var raw sql.NullString
		if err = rows.Scan(&raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid || len(decisions) >= maxLayoutMembers {
			return nil, 0, errors.New("iTunes ALBUM application history exceeds capacity; it was preserved")
		}
		total += len(raw.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("iTunes ALBUM application history exceeds capacity; it was preserved")
		}
		var d ITunesAlbumRefreshDecision
		var fields map[string]json.RawMessage
		bad := errors.New("unsupported or damaged iTunes ALBUM application; it was preserved")
		b := []byte(raw.String)
		if !json.Valid(b) || !validJSONUnicode(b) || checkEditionRawEvidence(b, reflect.TypeOf(d), 0) != nil || readSavedMediumFormat(b, []string{"Version", "Preview", "Review", "ConsentedAt", "Members"}, "", &d) != nil || json.Unmarshal(b, &fields) != nil {
			return nil, 0, bad
		}
		p, err := readITunesAlbumRefreshPreview(fields["Review"], d.Preview)
		i := slices.IndexFunc(previews, func(saved ITunesAlbumRefreshPreview) bool { return saved.Number == d.Preview })
		if err != nil || i < 0 || !reflect.DeepEqual(previews[i], p) || d.Version != 1 || d.ConsentedAt.Before(p.At) || len(d.Members) != len(p.Attempt.Members) || slices.ContainsFunc(decisions, func(old ITunesAlbumRefreshDecision) bool { return old.Preview == d.Preview }) {
			return nil, 0, bad
		}
		var members []json.RawMessage
		if json.Unmarshal(fields["Members"], &members) != nil || len(members) != len(d.Members) {
			return nil, 0, bad
		}
		changed := false
		for i, effect := range d.Members {
			var checked ITunesAlbumRefreshEffect
			want := p.Attempt.Members[i].Approved && !slices.Equal(effect.Before, []string{p.Attempt.Title})
			if readSavedMediumFormat(members[i], []string{"ID", "Before", "Source", "Applied"}, "Before", &checked) != nil || effect.ID != p.Attempt.Members[i].ID || effect.Applied != want || effect.Applied && effect.Source != "imported" && effect.Source != "iTunes" {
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
func itunesAlbumRefreshEvidenceSnapshot(q albumReadQuery, release int64) ([3][]albumEvidenceRow, error) {
	return releaseEvidenceSnapshot(q, release, "iTunes ALBUM", [3]string{"release_itunes_album_observations", "release_itunes_album_previews", "release_itunes_album_applications"})
}

func releaseEvidenceSnapshot(q albumReadQuery, release int64, label string, tables [3]string) ([3][]albumEvidenceRow, error) {
	var snapshot [3][]albumEvidenceRow
	for i, table := range tables {
		var err error
		if snapshot[i], err = releaseEvidenceRows(q, release, label, table); err != nil {
			return snapshot, err
		}
	}
	return snapshot, nil
}

// releaseEvidenceRows reads one bounded per-release history table.
func releaseEvidenceRows(q albumReadQuery, release int64, label, table string) ([]albumEvidenceRow, error) {
	rows, err := q.Query("SELECT id, CASE WHEN octet_length(body) <= ? THEN body END FROM "+table+" WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, err
	}
	var saved []albumEvidenceRow
	total := 0
	for rows.Next() {
		var row albumEvidenceRow
		var body sql.NullString
		if err = rows.Scan(&row.ID, &body); err != nil {
			break
		}
		if !body.Valid || len(saved) >= maxLayoutMembers {
			err = errors.New(label + " evidence history exceeds capacity; it was preserved")
			break
		}
		total += len(body.String)
		if total > maxProviderAlbumBytes {
			err = errors.New(label + " evidence history exceeds capacity; it was preserved")
			break
		}
		row.Body = body.String
		saved = append(saved, row)
	}
	if err == nil {
		err = rows.Err()
	}
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	return saved, err
}

// A previous provider value is replaceable only when this slice's retained,
// applied decision proves which source and member it came from.
func priorITunesAlbumRefreshApplication(j Job, decisions []ITunesAlbumRefreshDecision) bool {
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

// checkITunesAlbumRefreshApplication revalidates the latest native observation,
// source and output files, member bodies, exact identities, layout and priority.
// The caller holds s.mu.
func (s *Store) checkITunesAlbumRefreshApplication(release int64, a ITunesAlbumRefreshAttempt) ([]CorrectionRow, error) {
	return s.checkITunesAlbumRefreshApplicationUsing(s.db, release, a)
}

func (s *Store) checkITunesAlbumRefreshApplicationUsing(q albumReadQuery, release int64, a ITunesAlbumRefreshAttempt) ([]CorrectionRow, error) {
	attempts, _, err := s.loadITunesAlbumRefreshAttemptsUsing(q, release)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 || !reflect.DeepEqual(attempts[len(attempts)-1], a) || a.Status != "observed" {
		return nil, errors.New("the latest iTunes ALBUM request is not this successful observation")
	}
	if err := s.checkITunesAlbumRefreshPriorityUsing(q); err != nil {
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
	title, store, collection, err := checkITunesAlbumLayout(a.Response, jobs)
	if err != nil {
		return nil, err
	}
	if title != a.Title || store != a.Store || collection != a.CollectionID {
		return nil, errors.New("iTunes title differs from the retained native observation")
	}
	if _, _, err := s.loadProviderAlbumDecisionsUsing(q, release); err != nil {
		return nil, err
	}
	decisions, _, err := s.loadITunesAlbumRefreshDecisionsUsing(q, release)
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
		if err := albumTitleProtection(j); err != nil {
			return nil, err
		}
		source := j.FieldSources["ALBUM"]
		if source != "imported" && !(source == "iTunes" && priorITunesAlbumRefreshApplication(j, decisions)) {
			return nil, fmt.Errorf("%s: existing ALBUM provenance %q cannot be safely replaced", j.Source, source)
		}
		changes++
	}
	if changes == 0 {
		return nil, errors.New("the observed ALBUM equals all approved values; no application is needed")
	}
	if _, _, err := prepareITunesAlbumRefreshApplication(rows, title); err != nil {
		return nil, err
	}
	return rows, nil
}

// albumTitleProtection refuses manual and earlier reviewed ALBUM values.
func albumTitleProtection(j Job) error {
	if _, ok := j.TrackCorrections["ALBUM"]; ok || j.FieldSources["ALBUM"] == "manual" || j.Correction != nil && slices.Contains(j.Correction.Fields, "ALBUM") {
		return fmt.Errorf("%s: manual ALBUM correction is protected", j.Source)
	}
	if j.AcceptedAlbumTitle != nil || j.AcceptedChineseAlbumTitle != nil || j.FirstChineseAlbumTitle != nil || j.RecordingAlbumTitleChoice() != nil || j.ITunesAlbumReview() != nil || j.AcceptedITunesEdition != nil && j.AcceptedITunesEdition.AlbumReview != nil {
		return fmt.Errorf("%s: earlier reviewed ALBUM evidence is protected", j.Source)
	}
	return nil
}

func prepareITunesAlbumRefreshApplication(rows []CorrectionRow, title string) ([]*Job, []ITunesAlbumRefreshEffect, error) {
	return prepareITunesAlbumTitle(rows, title, "iTunes release ALBUM applied with separate consent. Existing output stays until validated replacement.")
}

func prepareITunesAlbumTitle(rows []CorrectionRow, title, message string) ([]*Job, []ITunesAlbumRefreshEffect, error) {
	var updated []*Job
	var effects []ITunesAlbumRefreshEffect
	var after []Job
	for i := range rows {
		j := rows[i].Job
		m := j.Proposed
		if j.Approved != nil {
			m = *j.Approved
		}
		effect := ITunesAlbumRefreshEffect{ID: j.ID, Before: slices.Clone(m.Tags["ALBUM"]), Source: j.FieldSources["ALBUM"], Applied: rows[i].Approved && rows[i].CorrectsTags}
		effects = append(effects, effect)
		if effect.Applied {
			m.Tags = maps.Clone(m.Tags)
			m.Tags["ALBUM"] = []string{title}
			j.FieldSources = maps.Clone(j.FieldSources)
			if j.FieldSources == nil {
				j.FieldSources = map[string]string{}
			}
			j.FieldSources["ALBUM"] = "iTunes"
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
			j.Message = message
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

func (s *Store) PreviewITunesAlbumRefresh(release, attempt int64, titleNote, nonMixedNote string, titleConsent, nonMixedConsent bool) (int64, error) {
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
	attempts, _, err := s.loadITunesAlbumRefreshAttempts(release)
	if err != nil {
		return 0, err
	}
	if len(attempts) == 0 || attempts[len(attempts)-1].Number != attempt || attempts[len(attempts)-1].Status != "observed" {
		return 0, errors.New("the latest iTunes ALBUM request has no successful title observation")
	}
	a := attempts[len(attempts)-1]
	rows, err := s.checkITunesAlbumRefreshApplication(release, a)
	if err != nil {
		return 0, err
	}
	previews, previewBytes, err := s.loadITunesAlbumRefreshPreviews(release)
	if err != nil {
		return 0, err
	}
	if len(previews) >= maxLayoutMembers {
		return 0, errors.New("iTunes ALBUM preview history is full")
	}
	decisions, total, err := s.loadITunesAlbumRefreshDecisions(release)
	if err != nil {
		return 0, err
	}
	if len(decisions) >= maxLayoutMembers {
		return 0, errors.New("iTunes ALBUM application history is full")
	}
	now := time.Now().UTC()
	if now.Before(a.ObservedAt) {
		return 0, errors.New("system time precedes the retained observation")
	}
	p := ITunesAlbumRefreshPreview{Version: 1, AttemptID: attempt, Attempt: a, TitleNote: titleNote, NonMixedNote: nonMixedNote, TitleAt: now, NonMixedAt: now, At: now}
	_, effects, err := prepareITunesAlbumRefreshApplication(rows, a.Title)
	if err != nil {
		return 0, err
	}
	reservation := ITunesAlbumRefreshDecision{Version: 1, Preview: math.MaxInt64, Review: p, ConsentedAt: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC), Members: effects}
	reserved, err := json.Marshal(reservation)
	if err != nil {
		return 0, err
	}
	if total+len(reserved) > maxProviderAlbumBytes {
		return 0, errors.New("iTunes ALBUM application history cannot retain this decision")
	}
	b, err := json.Marshal(p)
	if err != nil || previewBytes+len(b) > maxProviderAlbumBytes {
		return 0, errors.New("iTunes ALBUM preview history is full")
	}
	result, err := s.db.Exec("INSERT INTO release_itunes_album_previews(release,body) VALUES(?,?)", release, string(b))
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) ITunesAlbumRefresh(release int64) (ITunesAlbumRefreshPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page := ITunesAlbumRefreshPage{Release: release}
	saved, _, settingsErr := readSettingsUsing(s.db)
	if settingsErr != nil && !errors.Is(settingsErr, errUnsupportedSettings) {
		return page, settingsErr
	}
	if settingsErr == nil && reflect.DeepEqual(saved, s.settings) {
		page.Order = slices.Clone(saved.Priority)
	}
	var err error
	page.Attempts, _, err = s.loadITunesAlbumRefreshAttempts(release)
	if err != nil {
		return page, err
	}
	page.Previews, _, err = s.loadITunesAlbumRefreshPreviews(release)
	if err != nil {
		return page, err
	}
	if len(page.Previews) > 0 {
		page.Preview = &page.Previews[len(page.Previews)-1]
	}
	page.Decisions, _, err = s.loadITunesAlbumRefreshDecisions(release)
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
		page.RequestBlocked = s.checkITunesAlbumRefreshPriority()
	}
	if page.Preview != nil {
		page.Blocked = page.RequestBlocked
		if slices.ContainsFunc(page.Decisions, func(d ITunesAlbumRefreshDecision) bool { return d.Preview == page.Preview.Number }) {
			page.Blocked = errors.New("this preview was already applied")
		}
		if page.Blocked == nil {
			page.Rows, page.Blocked = s.checkITunesAlbumRefreshApplication(release, page.Preview.Attempt)
		}
	}

	return page, nil
}

// ITunesAlbumRefreshReleases keeps retained requests visible after membership leaves.
func (s *Store) ITunesAlbumRefreshReleases() ([]int64, error) {
	return s.itunesObservationReleases("SELECT DISTINCT release FROM release_itunes_album_observations ORDER BY release")
}

func (s *Store) ITunesAlbumArtistRefreshReleases() ([]int64, error) {
	return s.itunesObservationReleases("SELECT DISTINCT release FROM release_itunes_artist_observations ORDER BY release")
}

func (s *Store) itunesObservationReleases(query string) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(query)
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
			return nil, errors.New("invalid saved iTunes ALBUM release")
		}
		releases = append(releases, id)
	}
	return releases, rows.Err()
}

func (s *Store) ApplyITunesAlbumRefresh(release, number int64, consent bool) error {
	if !consent {
		return errors.New("separate iTunes ALBUM application consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	evidence, err := itunesAlbumRefreshEvidenceSnapshot(s.db, release)
	if err != nil {
		return err
	}
	otherEvidence, err := albumEvidenceSnapshot(s.db, release)
	if err != nil {
		return err
	}
	p, err := s.loadITunesAlbumRefreshPreview(release)
	if err != nil {
		return err
	}
	if p == nil || p.Number != number {
		return errors.New("this iTunes ALBUM preview is no longer current")
	}
	rows, err := s.checkITunesAlbumRefreshApplication(release, p.Attempt)
	if err != nil {
		return err
	}
	decisions, total, err := s.loadITunesAlbumRefreshDecisions(release)
	if err != nil {
		return err
	}
	if len(decisions) >= maxLayoutMembers {
		return errors.New("iTunes ALBUM application history is full")
	}
	if slices.ContainsFunc(decisions, func(d ITunesAlbumRefreshDecision) bool { return d.Preview == number }) {
		return errors.New("this iTunes ALBUM preview was already applied")
	}
	now := time.Now().UTC()
	if now.Before(p.At) {
		return errors.New("system time precedes this preview")
	}
	updated, effects, err := prepareITunesAlbumRefreshApplication(rows, p.Attempt.Title)
	if err != nil {
		return err
	}
	d := ITunesAlbumRefreshDecision{Version: 1, Preview: number, Review: *p, ConsentedAt: now, Members: effects}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if total+len(b) > maxProviderAlbumBytes {
		return errors.New("iTunes ALBUM application history is full")
	}
	return s.update(func(tx *sql.Tx) error {
		otherCurrent, err := albumEvidenceSnapshot(tx, release)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(otherEvidence, otherCurrent) {
			return errors.New("other ALBUM evidence changed; preview again")
		}
		currentEvidence, err := itunesAlbumRefreshEvidenceSnapshot(tx, release)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(evidence, currentEvidence) {
			return errors.New("iTunes ALBUM evidence changed; preview again")
		}
		current, err := s.loadITunesAlbumRefreshPreviewUsing(tx, release)
		if err != nil {
			return err
		}
		if current == nil || !reflect.DeepEqual(current, p) {
			return errors.New("this iTunes ALBUM preview is no longer current")
		}
		checked, err := s.checkITunesAlbumRefreshApplicationUsing(tx, release, p.Attempt)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(checked, rows) {
			return errors.New("iTunes ALBUM application changed; preview again")
		}
		_, err = tx.Exec("INSERT INTO release_itunes_album_applications(release,body) VALUES(?,?)", release, string(b))
		return err
	}, updated...)
}
