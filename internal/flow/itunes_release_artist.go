package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
)

// ErrITunesReleaseArtistStorage marks a database failure, not a refusal of the request.
var ErrITunesReleaseArtistStorage = errors.New("iTunes album artist evidence could not be read or saved")

func isStorageError(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone)
}

func artistStorageError(err error) error {
	if isStorageError(err) {
		return errors.Join(ErrITunesReleaseArtistStorage, err)
	}
	return err
}

// releaseEvidenceUsage counts and sizes all retained rows of one release in SQL.
// The sum is bounded because admission refuses rows beyond these limits.
func releaseEvidenceUsage(q albumReadQuery, table string, release int64) (int, int, error) {
	var count, bytes int
	err := q.QueryRow(`SELECT count(*),coalesce(sum(octet_length(body)),0) FROM `+table+` WHERE release=?`, release).Scan(&count, &bytes)
	return count, bytes, err
}

func itunesArtistObservationUsage(q albumReadQuery, release int64) (int, int, error) {
	count, bytes, err := releaseEvidenceUsage(q, "release_itunes_artist_observations", release)
	return count, bytes, artistStorageError(err)
}

// Each review binds the displayed observation, member lifetime, edition and before-values.
// The application timestamp is set exactly once in the transaction that queues the jobs.
type ITunesReleaseArtistReview struct {
	Number                                              int64  `json:"-"`
	Applied                                             string `json:"-"`
	Version                                             int
	AttemptID                                           int64
	Attempt                                             ITunesAlbumRefreshAttempt
	Artist, CreditNote, LanguageNote, ApplicabilityNote string
	At                                                  time.Time
	Members                                             []ProviderAlbumArtistEffect
	Lifetimes                                           []int64
	Editions                                            []string
}

func (r ITunesReleaseArtistReview) Token() string { return recordingRelationshipHash(r) }

type ITunesReleaseArtistPage struct {
	Release                 int64
	Token                   string
	Members                 []ProviderDateMember
	Latest                  *ITunesAlbumRefreshAttempt
	Artist                  string
	Interrupted             bool
	Preview, LastApplied    *ITunesReleaseArtistReview
	Rows                    []CorrectionRow
	RequestBlocked, Blocked error
}

func latestITunesArtistObservation(q albumReadQuery, release int64) (*ITunesAlbumRefreshAttempt, error) {
	var id int64
	var raw []byte
	err := q.QueryRow(`SELECT id,CASE WHEN octet_length(body)<=? THEN body END FROM release_itunes_artist_observations WHERE release=? ORDER BY id DESC LIMIT 1`, maxProviderAlbumBytes, release).Scan(&id, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, artistStorageError(err)
	}
	a, err := readITunesAlbumRefreshAttempt(raw, id)
	return &a, err
}

func itunesArtistReview(q albumReadQuery, release int64, appliedOnly bool) (*ITunesReleaseArtistReview, error) {
	return readITunesArtistReview(q, release, appliedOnly, 0)
}

func readITunesArtistReview(q albumReadQuery, release int64, appliedOnly bool, id int64) (*ITunesReleaseArtistReview, error) {
	query := `SELECT id,CASE WHEN octet_length(body)<=? THEN body END,applied FROM release_itunes_artist_reviews WHERE release=?`
	args := []any{maxProviderAlbumBytes, release}
	if id != 0 {
		query += ` AND id=?`
		args = append(args, id)
	}
	if appliedOnly {
		query += ` AND applied IS NOT NULL`
	}
	query += ` ORDER BY id DESC LIMIT 1`
	var r ITunesReleaseArtistReview
	var raw []byte
	var applied sql.NullString
	err := q.QueryRow(query, args...).Scan(&r.Number, &raw, &applied)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	bad := errors.New("unsupported or damaged iTunes album artist review")
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(r), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "AttemptID", "Attempt", "Artist", "CreditNote", "LanguageNote", "ApplicabilityNote", "At", "Members", "Lifetimes", "Editions"}, "", &r) != nil || r.Version != 1 || !independentAlbumArtistNotes(r.CreditNote, r.LanguageNote, r.ApplicabilityNote) {
		return nil, bad
	}
	var observed []byte
	if err = q.QueryRow(`SELECT CASE WHEN octet_length(body)<=? THEN body END FROM release_itunes_artist_observations WHERE release=? AND id=?`, maxProviderAlbumBytes, release, r.AttemptID).Scan(&observed); err != nil {
		return nil, err
	}
	a, err := readITunesAlbumRefreshAttempt(observed, r.AttemptID)
	r.Attempt.Number = r.AttemptID
	if err != nil || a.Status != "observed" || !reflect.DeepEqual(r.Attempt, a) || r.At.Before(a.ObservedAt) || len(r.Members) != len(a.Members) || len(r.Editions) != len(r.Members) || len(r.Lifetimes) != len(r.Members) {
		return nil, bad
	}
	artist, err := itunesAlbumArtistValue(a.Response, a.CollectionID)
	if err != nil || artist != r.Artist {
		return nil, bad
	}
	changed := false
	for i, m := range r.Members {
		if m.ID != a.Members[i].ID || r.Lifetimes[i] < 1 || a.Members[i].Approved != (len(r.Editions[i]) == 64) || m.Applied != (a.Members[i].Approved && !slices.Equal(m.Before, []string{artist})) || m.Applied && (len(m.IdentityHash) != 64 || m.Source != "imported" && m.Source != "iTunes") {
			return nil, bad
		}
		changed = changed || m.Applied
	}
	if !changed {
		return nil, bad
	}
	if applied.Valid {
		r.Applied = applied.String
		at, err := time.Parse(time.RFC3339Nano, r.Applied)
		if err != nil || at.Before(r.At) {
			return nil, bad
		}
	}
	return &r, nil
}

// The original History table and later databases use the same named event columns.
// No event text supplies field authority. Refuse database triggers that could rewrite
// earlier events or another job inside the application transaction, including TEMP triggers.
func checkArtistWriteSchema(tx *sql.Tx) error {
	var ddl string
	if err := tx.QueryRow(`SELECT sql FROM main.sqlite_schema WHERE type='table' AND name='history'`).Scan(&ddl); err != nil {
		return err
	}
	if ddl != "CREATE TABLE history"+historyColumns {
		return errors.New("unsupported History schema; earlier events were preserved")
	}
	var temp int
	if err := tx.QueryRow(`SELECT count(*) FROM temp.sqlite_schema WHERE type IN ('trigger','table','view')`).Scan(&temp); err != nil {
		return err
	}
	if temp != 0 {
		return errors.New("temporary database objects could intercept the album artist write")
	}
	rows, err := tx.Query(`SELECT sql FROM main.sqlite_schema WHERE type='trigger' AND tbl_name COLLATE NOCASE IN ('jobs','job_changes','review_list','auto_match_projection','job_lifetimes','edition_capacity_holds','automation_membership_revision','history','release_correction_notes','release_itunes_artist_reviews','release_itunes_artist_observations')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ddl string
		if err := rows.Scan(&ddl); err != nil {
			return err
		}
		// SQLite omits IF NOT EXISTS in the stored trigger definition.
		known := strings.Replace(ddl, "CREATE TRIGGER ", "CREATE TRIGGER IF NOT EXISTS ", 1) + ";"
		if !strings.Contains(jobChangeTriggers, known) && !strings.Contains(automationDryRunSchema, known) && !strings.Contains(correctionLedgerSchema, known) && !strings.Contains(reviewListSchema, known) && !strings.Contains(autoMatchSchema, known) && !strings.Contains(publicationGuardSchema, known) {
			return errors.New("unsupported trigger on album artist evidence or History")
		}
	}
	return rows.Err()
}

func (s *Store) artistWrite(fn func(*sql.Tx) error) (err error) {
	defer func() { err = artistStorageError(err) }()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM main.job_changes WHERE 0`); err != nil {
		return err
	}
	if err = checkArtistWriteSchema(tx); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// All authority reads use the caller's snapshot. A repeat needs the applied credit
// for this same lifetime, exact digital edition, source and recording identity.
func (s *Store) artistChanges(q albumReadQuery, release int64, a ITunesAlbumRefreshAttempt) ([]CorrectionRow, []*Job, []ProviderAlbumArtistEffect, []string, error) {
	fail := func(err error) ([]CorrectionRow, []*Job, []ProviderAlbumArtistEffect, []string, error) {
		return nil, nil, nil, nil, err
	}
	latest, err := latestITunesArtistObservation(q, release)
	if err != nil {
		return fail(err)
	}
	if latest == nil || !reflect.DeepEqual(a, *latest) || a.Status != "observed" {
		return fail(errors.New("the successful album artist observation is no longer current"))
	}
	if err = s.checkITunesAlbumRefreshPriorityUsing(q); err != nil {
		return fail(err)
	}
	if !slices.Equal(a.Order, s.settings.Priority) || a.Epoch != s.settings.PriorityEpoch {
		return fail(errors.New("source priority changed"))
	}
	jobs, members, err := s.albumSnapshotUsing(q, context.Background(), release)
	if err != nil {
		return fail(err)
	}
	if !reflect.DeepEqual(members, a.Members) {
		return fail(errors.New("the release members or their evidence changed"))
	}
	title, store, collection, err := checkITunesAlbumArtistLayout(a.Response, jobs)
	if err != nil {
		return fail(err)
	}
	if title != a.Title || store != a.Store || collection != a.CollectionID {
		return fail(errors.New("the observed edition changed"))
	}
	artist, err := itunesAlbumArtistValue(a.Response, collection)
	if err != nil {
		return fail(err)
	}
	mbDecisions, _, err := s.loadProviderAlbumArtistDecisionsUsing(q, release)
	if err != nil {
		return fail(err)
	}
	var currentAlbum []string
	editions := make([]string, len(jobs))
	for i, j := range jobs {
		if j.Approved != nil {
			currentAlbum = j.Approved.Tags["ALBUM"]
			editions[i] = j.AcceptedITunesEdition.Binding
			if a.Release != j.AcceptedRecordingIdentity.Binding.Release {
				return fail(errors.New("observed release differs from the accepted edition"))
			}
		}
	}
	rows := s.correctionRows(jobs, map[string][]string{"ALBUM": currentAlbum, "ALBUMARTIST": {artist}}, true)
	composer, err := composerRecordObserved(q, release, nil)
	if err != nil {
		return fail(err)
	}
	if !composer.AcceptedAt.IsZero() || composer.Assessment.Classification != "" && composer.Assessment.Classification != "Non-classical" {
		return fail(errors.New("resolve the edition's classical classification first"))
	}
	for i, row := range rows {
		j := row.Job
		if err = albumArtistBoundary(j); err != nil {
			return fail(err)
		}
		if row.Problem != "" {
			return fail(fmt.Errorf("%s: %s", j.Source, row.Problem))
		}
		if !row.CorrectsTags {
			continue
		}
		if hasAlbumArtistApplication(j.ID, mbDecisions) {
			return fail(errors.New("an earlier MusicBrainz album artist application is protected"))
		}
		if _, manual := j.TrackCorrections["ALBUMARTIST"]; manual || j.Correction != nil && slices.Contains(j.Correction.Fields, "ALBUMARTIST") || j.AcceptedRelease != nil && slices.Contains(j.AcceptedRelease.Keys, "ALBUMARTIST") || j.AcceptedAlbumArtist != nil || j.AcceptedChineseAlbumArtist != nil || j.FirstChineseAlbumArtist != nil || len(j.HistoricalAlbumArtists) > 0 || j.RecordingAlbumArtistChoice() != nil || j.ITunesAlbumArtistReview() != nil || j.AcceptedITunesEdition.AlbumArtistReview != nil || j.DraftClassification != nil || j.DraftClassical != nil {
			return fail(fmt.Errorf("%s: earlier reviewed album artist is protected", j.Source))
		}
		if err = resolveChineseAlbumHistory(q, &j); err != nil {
			return fail(err)
		}
		for _, d := range j.ChineseAlbumHistory {
			if d.Preview.Field == "ALBUMARTIST" {
				return fail(errors.New("an earlier album artist conversion is protected"))
			}
		}
		// Find the most recent applied review for this member, even if intervening
		// reviews affected a different membership. Read just its release and key.
		var priorID int64
		err = q.QueryRow(`SELECT r.id FROM release_itunes_artist_reviews r,json_each(r.body,'$.Members') m WHERE r.release=? AND r.applied IS NOT NULL AND m.value->>'ID'=? AND m.value->>'Applied'=1 ORDER BY r.id DESC LIMIT 1`, release, j.ID).Scan(&priorID)
		source := j.FieldSources["ALBUMARTIST"]
		if errors.Is(err, sql.ErrNoRows) && source == "imported" {
			continue
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fail(err)
		}
		if source != "iTunes" || priorID == 0 {
			return fail(fmt.Errorf("%s: existing album artist provenance %q is protected", j.Source, source))
		}
		prior, err := readITunesArtistReview(q, release, true, priorID)
		if err != nil {
			return fail(err)
		}
		if prior == nil {
			return fail(errors.New("prior album artist application changed"))
		}
		hash, err := albumArtistIdentityHash(j)
		if err != nil {
			return fail(err)
		}
		var lifetime int64
		if err = q.QueryRow(`SELECT id FROM job_lifetimes WHERE job=?`, j.ID).Scan(&lifetime); err != nil {
			return fail(err)
		}
		found := false
		for n, m := range prior.Members {
			p := prior.Attempt.Members[n]
			if m.ID == j.ID && m.Applied && prior.Lifetimes[n] == lifetime && prior.Editions[n] == editions[i] && m.IdentityHash == hash && p.Source == j.Source && p.SourceHash == j.SourceHash && p.Revision < j.Revision && slices.Equal(j.Approved.Tags["ALBUMARTIST"], []string{prior.Artist}) {
				found = true
			}
		}
		if !found {
			return fail(errors.New("the prior iTunes artist application does not match the current source and edition"))
		}
	}
	updated, effects, err := prepareAlbumArtistApplication(rows, []string{artist}, "iTunes")
	if err != nil {
		return fail(err)
	}
	if len(updated) == 0 {
		return fail(errors.New("all approved members already have this album artist"))
	}
	return rows, updated, effects, editions, nil
}

func (s *Store) ITunesAlbumArtistRefresh(release int64) (ITunesReleaseArtistPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := ITunesReleaseArtistPage{Release: release}
	var err error
	p.Latest, err = latestITunesArtistObservation(s.db, release)
	if err != nil {
		return p, err
	}
	p.Preview, err = itunesArtistReview(s.db, release, false)
	if err != nil {
		return p, err
	}
	p.LastApplied, err = itunesArtistReview(s.db, release, true)
	if err != nil {
		return p, err
	}
	jobs, members, err := s.albumSnapshot(context.Background(), release)
	p.Members = members
	p.RequestBlocked = err
	if p.RequestBlocked == nil {
		_, _, _, p.RequestBlocked = itunesAlbumRefreshTarget(jobs)
	}
	if p.RequestBlocked == nil {
		p.RequestBlocked = s.checkITunesAlbumRefreshPriority()
	}
	if p.RequestBlocked == nil {
		p.Token = albumSnapshotToken(release, members, s.settings)
	}
	if p.Latest != nil {
		p.Interrupted = p.Latest.Status == "pending" && s.albumRequests[release] != -p.Latest.Number
		if p.Latest.Status == "observed" {
			p.Artist, err = itunesAlbumArtistValue(p.Latest.Response, p.Latest.CollectionID)
			if err != nil {
				return p, err
			}
		}
	}
	if p.Preview != nil {
		if p.Preview.Applied != "" {
			p.Blocked = errors.New("this preview was already applied")
		} else {
			p.Rows, _, _, _, p.Blocked = s.artistChanges(s.db, release, p.Preview.Attempt)
		}
	}
	return p, nil
}

func (s *Store) PreviewITunesAlbumArtistRefresh(release, attempt int64, credit, language, applicability string, creditConsent, languageConsent, applicabilityConsent bool) (int64, error) {
	if !creditConsent || !languageConsent || !applicabilityConsent || !independentAlbumArtistNotes(credit, language, applicability) {
		return 0, errors.New("original credit, non-mixed language and non-classical applicability each require written evidence and separate consent")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var id int64
	err := s.artistWrite(func(tx *sql.Tx) error {
		a, err := latestITunesArtistObservation(tx, release)
		if err != nil {
			return err
		}
		if a == nil || a.Number != attempt {
			return errors.New("the observation changed; reload before preview")
		}
		var count, used int64
		if err := tx.QueryRow(`SELECT count(*),coalesce(sum(octet_length(body)),0) FROM release_itunes_artist_reviews WHERE release=?`, release).Scan(&count, &used); err != nil {
			return err
		}
		if count >= maxLayoutMembers {
			return errors.New("iTunes album artist preview history is full")
		}
		_, _, effects, editions, err := s.artistChanges(tx, release, *a)
		if err != nil {
			return err
		}
		artist, err := itunesAlbumArtistValue(a.Response, a.CollectionID)
		if err != nil {
			return err
		}
		r := ITunesReleaseArtistReview{Version: 1, AttemptID: attempt, Attempt: *a, Artist: artist, CreditNote: credit, LanguageNote: language, ApplicabilityNote: applicability, At: time.Now().UTC(), Members: effects, Editions: editions}
		if r.At.Before(a.ObservedAt) {
			return errors.New("system time precedes the observation")
		}
		for _, m := range effects {
			lifetime, err := jobLifetime(tx, m.ID)
			if err != nil {
				return err
			}
			r.Lifetimes = append(r.Lifetimes, lifetime)
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if int64(len(raw)) > maxProviderAlbumBytes-used {
			return errors.New("iTunes album artist preview history exceeds the evidence limit")
		}
		result, err := tx.Exec(`INSERT INTO release_itunes_artist_reviews(release,body) VALUES(?,?)`, release, string(raw))
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		return err
	})
	return id, err
}

func (s *Store) ApplyITunesAlbumArtistRefresh(release, number int64, token string, consent bool) error {
	if !consent {
		return errors.New("separate application consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.artistWrite(func(tx *sql.Tx) error {
		p, err := itunesArtistReview(tx, release, false)
		if err != nil {
			return err
		}
		if p == nil || p.Number != number || p.Applied != "" || p.Token() != token {
			return errors.New("this album artist preview changed or was already applied")
		}
		_, updated, effects, editions, err := s.artistChanges(tx, release, p.Attempt)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(effects, p.Members) || !slices.Equal(editions, p.Editions) {
			return errors.New("member evidence changed; preview again")
		}
		for i, m := range effects {
			var life int64
			if err = tx.QueryRow(`SELECT id FROM job_lifetimes WHERE job=?`, m.ID).Scan(&life); err != nil {
				return err
			}
			if life != p.Lifetimes[i] {
				return errors.New("release member was replaced; preview again")
			}
		}
		now := time.Now().UTC()
		if now.Before(p.At) {
			return errors.New("system time precedes this preview")
		}
		if err = saveJobs(tx, updated...); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE release_itunes_artist_reviews SET applied=? WHERE id=?`, now.Format(time.RFC3339Nano), number)
		return err
	})
}
