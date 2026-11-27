package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"time"
)

// A preview retains three independent written decisions with the exact native request.
type ProviderAlbumArtistPreview struct {
	Number                                      int64 `json:"-"`
	Version                                     int
	AttemptID                                   int64
	Attempt                                     ProviderAlbumAttempt
	CreditNote, NonMixedNote, ApplicabilityNote string
	CreditAt, NonMixedAt, ApplicabilityAt, At   time.Time
}

type ProviderAlbumArtistEffect struct {
	ID           int64
	Before       []string
	Source       string
	Applied      bool
	IdentityHash string `json:",omitempty"`
}

type ProviderAlbumArtistDecision struct {
	Version     int
	Preview     int64
	Review      ProviderAlbumArtistPreview
	ConsentedAt time.Time
	Members     []ProviderAlbumArtistEffect
}

func readAlbumArtistPreview(raw []byte, id int64) (ProviderAlbumArtistPreview, error) {
	var p ProviderAlbumArtistPreview
	bad := errors.New("unsupported or damaged MusicBrainz ALBUMARTIST preview; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(p), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "AttemptID", "Attempt", "CreditNote", "NonMixedNote", "ApplicabilityNote", "CreditAt", "NonMixedAt", "ApplicabilityAt", "At"}, "", &p) != nil {
		return p, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return p, bad
	}
	a, err := readAlbumAttempt(fields["Attempt"], p.AttemptID)
	_, _, creditErr := providerAlbumArtistCredit(a.Response)
	if err != nil || creditErr != nil || id < 1 || p.Version != 1 || (a.Status != "observed" && a.Status != "absent") || !independentAlbumArtistNotes(p.CreditNote, p.NonMixedNote, p.ApplicabilityNote) || p.CreditAt.IsZero() || p.NonMixedAt.IsZero() || p.ApplicabilityAt.IsZero() || p.At.Before(a.ObservedAt) || p.CreditAt.After(p.At) || p.NonMixedAt.After(p.At) || p.ApplicabilityAt.After(p.At) || p.CreditAt.Before(a.ObservedAt) || p.NonMixedAt.Before(a.ObservedAt) || p.ApplicabilityAt.Before(a.ObservedAt) {
		return p, bad
	}
	p.Attempt = a
	p.Number = id
	return p, nil
}

func (s *Store) loadProviderAlbumArtistPreviews(release int64) ([]ProviderAlbumArtistPreview, int, error) {
	return s.loadProviderAlbumArtistPreviewsUsing(s.db, release)
}

func (s *Store) loadProviderAlbumArtistPreviewsUsing(q albumReadQuery, release int64) ([]ProviderAlbumArtistPreview, int, error) {
	attempts, _, err := s.loadAlbumAttemptsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Query("SELECT id,CASE WHEN octet_length(body) <= ? THEN body END FROM release_album_artist_previews WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var previews []ProviderAlbumArtistPreview
	total := 0
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid || len(previews) >= maxLayoutMembers {
			return nil, 0, errors.New("MusicBrainz ALBUMARTIST preview history exceeds capacity; it was preserved")
		}
		total += len(raw.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("MusicBrainz ALBUMARTIST preview history exceeds capacity; it was preserved")
		}
		p, err := readAlbumArtistPreview([]byte(raw.String), id)
		if err != nil {
			return nil, 0, err
		}
		i := slices.IndexFunc(attempts, func(a ProviderAlbumAttempt) bool { return a.Number == p.AttemptID })
		if i < 0 || !reflect.DeepEqual(attempts[i], p.Attempt) {
			return nil, 0, errors.New("saved MusicBrainz ALBUMARTIST preview does not match its request; it was preserved")
		}
		previews = append(previews, p)
	}
	return previews, total, rows.Err()
}

func (s *Store) loadProviderAlbumArtistPreview(release int64) (*ProviderAlbumArtistPreview, error) {
	previews, _, err := s.loadProviderAlbumArtistPreviews(release)
	if err != nil || len(previews) == 0 {
		return nil, err
	}
	return &previews[len(previews)-1], nil
}

func (s *Store) loadProviderAlbumArtistDecisions(release int64) ([]ProviderAlbumArtistDecision, int, error) {
	return s.loadProviderAlbumArtistDecisionsUsing(s.db, release)
}

func (s *Store) loadProviderAlbumArtistDecisionsUsing(q albumReadQuery, release int64) ([]ProviderAlbumArtistDecision, int, error) {
	previews, _, err := s.loadProviderAlbumArtistPreviewsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Query("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM release_album_artist_applications WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var decisions []ProviderAlbumArtistDecision
	total := 0
	for rows.Next() {
		var raw sql.NullString
		if err = rows.Scan(&raw); err != nil {
			return nil, 0, err
		}
		if !raw.Valid || len(decisions) >= maxLayoutMembers {
			return nil, 0, errors.New("MusicBrainz ALBUMARTIST application history exceeds capacity; it was preserved")
		}
		total += len(raw.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("MusicBrainz ALBUMARTIST application history exceeds capacity; it was preserved")
		}
		var d ProviderAlbumArtistDecision
		var fields map[string]json.RawMessage
		bad := errors.New("unsupported or damaged MusicBrainz ALBUMARTIST application; it was preserved")
		b := []byte(raw.String)
		if !json.Valid(b) || !validJSONUnicode(b) || checkEditionRawEvidence(b, reflect.TypeOf(d), 0) != nil || readSavedMediumFormat(b, []string{"Version", "Preview", "Review", "ConsentedAt", "Members"}, "", &d) != nil || json.Unmarshal(b, &fields) != nil {
			return nil, 0, bad
		}
		p, err := readAlbumArtistPreview(fields["Review"], d.Preview)
		i := slices.IndexFunc(previews, func(saved ProviderAlbumArtistPreview) bool { return saved.Number == d.Preview })
		if err != nil || i < 0 || !reflect.DeepEqual(previews[i], p) || d.Version != 1 || d.ConsentedAt.Before(p.At) || len(d.Members) != len(p.Attempt.Members) || slices.ContainsFunc(decisions, func(old ProviderAlbumArtistDecision) bool { return old.Preview == d.Preview }) {
			return nil, 0, bad
		}
		var members []json.RawMessage
		if json.Unmarshal(fields["Members"], &members) != nil || len(members) != len(d.Members) {
			return nil, 0, bad
		}
		changed := false
		for i, effect := range d.Members {
			var checked ProviderAlbumArtistEffect
			_, values, creditErr := providerAlbumArtistCredit(p.Attempt.Response)
			want := p.Attempt.Members[i].Approved && !slices.Equal(effect.Before, values)
			if creditErr != nil || readSavedMediumFormat(members[i], []string{"ID", "Before", "Source", "Applied"}, "Before", &checked) != nil || effect.ID != p.Attempt.Members[i].ID || effect.Applied != want {
				return nil, 0, bad
			}
			var effectFields map[string]json.RawMessage
			if canonicalCreditKeys(members[i], "IdentityHash") != nil || json.Unmarshal(members[i], &effectFields) != nil {
				return nil, 0, bad
			}
			_, hasIdentityHash := effectFields["IdentityHash"]
			if hasIdentityHash {
				b, err := hex.DecodeString(effect.IdentityHash)
				if err != nil || len(b) != sha256.Size || fmt.Sprintf("%x", b) != effect.IdentityHash {
					return nil, 0, bad
				}
			}
			if effect.Applied {
				member := p.Attempt.Members[i]
				if effect.Source == "MusicBrainz" {
					if !priorAlbumArtistApplication(member, p.Attempt.Release, effect.Before, effect.IdentityHash, decisions) {
						return nil, 0, bad
					}
				} else if effect.Source != "imported" || hasAlbumArtistApplication(member.ID, decisions) {
					return nil, 0, bad
				}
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

// A later provider value must match the latest applied decision for this exact
// member and source, including its complete ordered values and release identity.
func priorAlbumArtistApplication(member ProviderDateMember, release string, values []string, identityHash string, decisions []ProviderAlbumArtistDecision) bool {
	for i := len(decisions) - 1; i >= 0; i-- {
		d := decisions[i]
		for n, effect := range d.Members {
			if effect.ID == member.ID && effect.Applied {
				previous := d.Review.Attempt.Members[n]
				_, priorValues, err := providerAlbumArtistCredit(d.Review.Attempt.Response)
				return err == nil && identityHash != "" && effect.IdentityHash == identityHash && d.Review.Attempt.Release == release && previous.Approved && member.Approved && previous.Source == member.Source && previous.SourceHash == member.SourceHash && previous.Revision < member.Revision && slices.Equal(priorValues, values)
			}
		}
	}
	return false
}

func albumArtistIdentityHash(j Job) (string, error) {
	identity, err := providerDateIdentity(j)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(identity)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func hasAlbumArtistApplication(id int64, decisions []ProviderAlbumArtistDecision) bool {
	for _, d := range decisions {
		for _, effect := range d.Members {
			if effect.ID == id && effect.Applied {
				return true
			}
		}
	}
	return false
}

// checkProviderAlbumArtistApplication revalidates the latest native observation,
// source and output files, member bodies, exact identities, layout and priority.
// The caller holds s.mu.
func albumArtistBoundary(j Job) error {
	metadata := []Metadata{j.Proposed}
	if j.Approved != nil {
		metadata = append(metadata, *j.Approved)
	}
	for _, m := range metadata {
		for k := range m.Tags {
			if normalized(k) == "ALBUMARTIST" && k != "ALBUMARTIST" {
				return errors.New("ALBUMARTIST has a noncanonical tag alias")
			}
		}
		for k := range m.Designated {
			if normalized(k) == "ALBUMARTIST" {
				return errors.New("ALBUMARTIST has a separate designation")
			}
		}
		for k := range m.Verified {
			if normalized(k) == "ALBUMARTIST" {
				return errors.New("ALBUMARTIST has a separate identifier decision")
			}
		}
	}
	for k := range j.FieldSources {
		if normalized(k) == "ALBUMARTIST" && k != "ALBUMARTIST" {
			return errors.New("ALBUMARTIST has noncanonical provenance")
		}
	}
	for k := range j.TrackCorrections {
		if normalized(k) == "ALBUMARTIST" && k != "ALBUMARTIST" {
			return errors.New("ALBUMARTIST has noncanonical correction evidence")
		}
	}
	return nil
}

func (s *Store) checkProviderAlbumArtistApplication(release int64, a ProviderAlbumAttempt) ([]CorrectionRow, error) {
	attempts, _, err := s.loadAlbumAttempts(release)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 || !reflect.DeepEqual(attempts[len(attempts)-1], a) || (a.Status != "observed" && a.Status != "absent") {
		return nil, errors.New("latest MusicBrainz request is not this successful observation")
	}
	if err := s.checkAlbumPriority(); err != nil {
		return nil, err
	}
	if !slices.Equal(s.settings.Priority, a.Order) || s.settings.PriorityEpoch != a.Epoch {
		return nil, errors.New("source order changed")
	}
	jobs, members, err := s.albumSnapshot(context.Background(), release)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(members, a.Members) {
		return nil, errors.New("release members or saved source evidence changed since observation")
	}
	if a.Status == "absent" {
		if err := matchAlbumLayout(a.Response, a.Release, jobs); err != nil {
			return nil, errors.New("retained MusicBrainz release or edition differs from observation")
		}
	} else if title, err := checkAlbumLayout(a.Response, a.Release, jobs); err != nil || title != a.Title {
		return nil, errors.New("retained MusicBrainz release or edition differs from observation")
	}
	_, values, err := providerAlbumArtistCredit(a.Response)
	if err != nil {
		return nil, err
	}
	decisions, _, err := s.loadProviderAlbumArtistDecisions(release)
	if err != nil {
		return nil, err
	}
	var currentTitle []string
	for _, j := range jobs {
		if j.Approved != nil {
			currentTitle = slices.Clone(j.Approved.Tags["ALBUM"])
			break
		}
	}
	rows := s.correctionRows(jobs, map[string][]string{"ALBUM": currentTitle, "ALBUMARTIST": values}, true)
	changes := 0
	for _, row := range rows {
		j := row.Job
		if err := albumArtistBoundary(j); err != nil {
			return nil, fmt.Errorf("%s: %w", j.Source, err)
		}
		if row.Problem != "" {
			return nil, fmt.Errorf("%s: %s", j.Source, row.Problem)
		}
		if !row.Approved || !row.CorrectsTags {
			continue
		}
		if _, ok := j.TrackCorrections["ALBUMARTIST"]; ok || j.FieldSources["ALBUMARTIST"] == "manual" || j.Correction != nil && slices.Contains(j.Correction.Fields, "ALBUMARTIST") {
			return nil, fmt.Errorf("%s: manual ALBUMARTIST correction is protected", j.Source)
		}
		if j.AcceptedAlbumArtist != nil || j.AcceptedChineseAlbumArtist != nil || j.FirstChineseAlbumArtist != nil || len(j.HistoricalAlbumArtists) > 0 || j.RecordingAlbumArtistChoice() != nil || j.ITunesAlbumArtistReview() != nil || j.AcceptedITunesEdition != nil && j.AcceptedITunesEdition.AlbumArtistReview != nil {
			return nil, fmt.Errorf("%s: earlier reviewed ALBUMARTIST evidence is protected", j.Source)
		}
		identityHash, err := albumArtistIdentityHash(j)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(members, func(m ProviderDateMember) bool { return m.ID == j.ID })
		source := j.FieldSources["ALBUMARTIST"]
		if i < 0 || (source == "imported" && hasAlbumArtistApplication(j.ID, decisions)) || (source != "imported" && !(source == "MusicBrainz" && priorAlbumArtistApplication(members[i], a.Release, j.Approved.Tags["ALBUMARTIST"], identityHash, decisions))) {
			return nil, fmt.Errorf("%s: existing ALBUMARTIST provenance cannot be safely replaced", j.Source)
		}
		changes++
	}
	if changes == 0 {
		return nil, errors.New("the observed ALBUMARTIST equals all approved values")
	}
	if _, _, err := prepareProviderAlbumArtistApplication(rows, values); err != nil {
		return nil, err
	}
	return rows, nil
}

func prepareProviderAlbumArtistApplication(rows []CorrectionRow, values []string) ([]*Job, []ProviderAlbumArtistEffect, error) {
	return prepareAlbumArtistApplication(rows, values, "MusicBrainz")
}

func prepareAlbumArtistApplication(rows []CorrectionRow, values []string, provider string) ([]*Job, []ProviderAlbumArtistEffect, error) {
	var updated []*Job
	var effects []ProviderAlbumArtistEffect
	var after []Job
	for i := range rows {
		j := rows[i].Job
		m := j.Proposed
		if j.Approved != nil {
			m = *j.Approved
		}
		effect := ProviderAlbumArtistEffect{ID: j.ID, Before: slices.Clone(m.Tags["ALBUMARTIST"]), Source: j.FieldSources["ALBUMARTIST"], Applied: rows[i].Approved && rows[i].CorrectsTags}
		if effect.Applied {
			var err error
			effect.IdentityHash, err = albumArtistIdentityHash(j)
			if err != nil {
				return nil, nil, err
			}
		}
		effects = append(effects, effect)
		if effect.Applied {
			m.Tags = maps.Clone(m.Tags)
			m.Tags["ALBUMARTIST"] = slices.Clone(values)
			j.FieldSources = maps.Clone(j.FieldSources)
			if j.FieldSources == nil {
				j.FieldSources = map[string]string{}
			}
			j.FieldSources["ALBUMARTIST"] = provider
			if err := m.Validate(); err != nil {
				return nil, nil, err
			}
			if !slices.Equal(m.Published()["ALBUMARTIST"], values) {
				return nil, nil, errors.New("ALBUMARTIST would be omitted by publication policy")
			}
			j.Approved = &m
			if j.State == "published" {
				if j.Retry != nil {
					return nil, nil, fmt.Errorf("%s: saved retry state must be resolved first", j.Source)
				}
				j.queue()
			}
			j.Message = provider + " release ALBUMARTIST applied with separate consent. Existing output stays until validated replacement."
			if err := checkRecordingObservationSize(j); err != nil {
				return nil, nil, err
			}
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

func (s *Store) PreviewProviderAlbumArtist(release, attempt int64, creditNote, nonMixedNote, applicabilityNote string, creditConsent, nonMixedConsent, applicabilityConsent bool) (int64, error) {
	if !creditConsent || !nonMixedConsent || !applicabilityConsent {
		return 0, errors.New("original credit, non-mixed and non-classical evidence require separate consents")
	}
	if !independentAlbumArtistNotes(creditNote, nonMixedNote, applicabilityNote) {
		return 0, errors.New("three distinct written evidence notes are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts, _, err := s.loadAlbumAttempts(release)
	if err != nil {
		return 0, err
	}
	if len(attempts) == 0 || attempts[len(attempts)-1].Number != attempt || (attempts[len(attempts)-1].Status != "observed" && attempts[len(attempts)-1].Status != "absent") {
		return 0, errors.New("the latest MusicBrainz request has no usable release observation")
	}
	a := attempts[len(attempts)-1]
	rows, err := s.checkProviderAlbumArtistApplication(release, a)
	if err != nil {
		return 0, err
	}
	previews, previewBytes, err := s.loadProviderAlbumArtistPreviews(release)
	if err != nil {
		return 0, err
	}
	if len(previews) >= maxLayoutMembers {
		return 0, errors.New("MusicBrainz ALBUMARTIST preview history is full")
	}
	decisions, total, err := s.loadProviderAlbumArtistDecisions(release)
	if err != nil {
		return 0, err
	}
	if len(decisions) >= maxLayoutMembers {
		return 0, errors.New("MusicBrainz ALBUMARTIST application history is full")
	}
	now := time.Now().UTC()
	if now.Before(a.ObservedAt) {
		return 0, errors.New("system time precedes the retained observation")
	}
	p := ProviderAlbumArtistPreview{Version: 1, AttemptID: attempt, Attempt: a, CreditNote: creditNote, NonMixedNote: nonMixedNote, ApplicabilityNote: applicabilityNote, CreditAt: now, NonMixedAt: now, ApplicabilityAt: now, At: now}
	_, values, err := providerAlbumArtistCredit(a.Response)
	if err != nil {
		return 0, err
	}
	_, effects, err := prepareProviderAlbumArtistApplication(rows, values)
	if err != nil {
		return 0, err
	}
	reservation := ProviderAlbumArtistDecision{Version: 1, Preview: math.MaxInt64, Review: p, ConsentedAt: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC), Members: effects}
	reserved, err := json.Marshal(reservation)
	if err != nil {
		return 0, err
	}
	if total+len(reserved) > maxProviderAlbumBytes {
		return 0, errors.New("MusicBrainz ALBUMARTIST application history cannot retain this decision")
	}
	b, err := json.Marshal(p)
	if err != nil || previewBytes+len(b) > maxProviderAlbumBytes {
		return 0, errors.New("MusicBrainz ALBUMARTIST preview history is full")
	}
	result, err := s.db.Exec("INSERT INTO release_album_artist_previews(release,body) VALUES(?,?)", release, string(b))
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) ApplyProviderAlbumArtist(release, number int64, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz ALBUMARTIST application consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before, err := albumArtistDatabaseDigest(s.db, 0)
	if err != nil {
		return err
	}
	p, err := s.loadProviderAlbumArtistPreview(release)
	if err != nil {
		return err
	}
	if p == nil || p.Number != number {
		return errors.New("this MusicBrainz ALBUMARTIST preview is no longer current")
	}
	rows, err := s.checkProviderAlbumArtistApplication(release, p.Attempt)
	if err != nil {
		return err
	}
	decisions, total, err := s.loadProviderAlbumArtistDecisions(release)
	if err != nil {
		return err
	}
	if len(decisions) >= maxLayoutMembers {
		return errors.New("MusicBrainz ALBUMARTIST application history is full")
	}
	if slices.ContainsFunc(decisions, func(d ProviderAlbumArtistDecision) bool { return d.Preview == number }) {
		return errors.New("this MusicBrainz ALBUMARTIST preview was already applied")
	}
	now := time.Now().UTC()
	if now.Before(p.At) {
		return errors.New("system time precedes this preview")
	}
	_, values, err := providerAlbumArtistCredit(p.Attempt.Response)
	if err != nil {
		return err
	}
	updated, effects, err := prepareProviderAlbumArtistApplication(rows, values)
	if err != nil {
		return err
	}
	d := ProviderAlbumArtistDecision{Version: 1, Preview: number, Review: *p, ConsentedAt: now, Members: effects}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if total+len(b) > maxProviderAlbumBytes {
		return errors.New("MusicBrainz ALBUMARTIST application history is full")
	}
	return s.update(func(tx *sql.Tx) error {
		result, err := tx.Exec("INSERT INTO release_album_artist_applications(release,body) VALUES(?,?)", release, string(b))
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		after, err := albumArtistDatabaseDigest(tx, id)
		if err != nil {
			return err
		}
		if before != after {
			return errors.New("release data changed during application; reload and review again")
		}
		// Recheck every member's files after the database snapshot is protected.
		// External writers can still change a file after this check.
		for _, row := range rows {
			j := row.Job
			hash, err := rootHash(s.input, j.Source)
			if err != nil || hash != j.SourceHash {
				return fmt.Errorf("%s: its source changed or is missing since the scan; scan and review it first", j.Source)
			}
			if err := checkOwned(s.output, j.Owned); err != nil {
				return fmt.Errorf("%s: %w", j.Source, err)
			}
		}
		return nil
	}, updated...)
}

// Compare all membership, hold, settings and review records after acquiring the
// database write lock. An unrelated job edit can conservatively block a save.
func albumArtistDatabaseDigest(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, inserted int64) ([32]byte, error) {
	h := sha256.New()
	queries := []string{
		"SELECT 'job', CAST(id AS TEXT), source, body FROM jobs ORDER BY id",
		"SELECT 'hold', CAST(job AS TEXT), body_hash, cause FROM edition_capacity_holds ORDER BY job",
		"SELECT 'settings', CAST(id AS TEXT), '', body FROM settings ORDER BY id",
		"SELECT 'observation', CAST(id AS TEXT), CAST(release AS TEXT), body FROM release_album_observations ORDER BY id",
		"SELECT 'preview', CAST(id AS TEXT), CAST(release AS TEXT), body FROM release_album_artist_previews ORDER BY id",
		"SELECT 'decision', CAST(id AS TEXT), CAST(release AS TEXT), body FROM release_album_artist_applications WHERE id != ? ORDER BY id",
	}
	for i, query := range queries {
		var rows *sql.Rows
		var err error
		if i == len(queries)-1 {
			rows, err = q.Query(query, inserted)
		} else {
			rows, err = q.Query(query)
		}
		if err != nil {
			return [32]byte{}, err
		}
		for rows.Next() {
			var fields [4]string
			if err = rows.Scan(&fields[0], &fields[1], &fields[2], &fields[3]); err != nil {
				break
			}
			if err = json.NewEncoder(h).Encode(fields); err != nil {
				break
			}
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return [32]byte{}, err
		}
	}
	var result [32]byte
	copy(result[:], h.Sum(nil))
	return result, nil
}
