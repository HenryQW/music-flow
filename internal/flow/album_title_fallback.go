package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The iTunes album fallback applies an accepted iTunes edition title only after
// the latest MusicBrainz request found no release title. The source order must
// put MusicBrainz first and iTunes immediately second. It is a separate action;
// the named MusicBrainz and iTunes refreshes keep their own rules.

var ErrAlbumTitleFallbackOutcomeNotSaved = errors.New("iTunes album fallback outcome could not be saved; the pending request was preserved")

// ErrAlbumTitleFallbackStorage marks a database failure, not a refusal of the request.
var ErrAlbumTitleFallbackStorage = errors.New("iTunes album fallback evidence could not be read or saved")

func fallbackStorageError(err error) error {
	if isStorageError(err) && !errors.Is(err, ErrAlbumTitleFallbackStorage) {
		return errors.Join(ErrAlbumTitleFallbackStorage, err)
	}
	return err
}

// albumTitleFallbackWrite takes the database writer lock before fn reads, so
// capacity admission and its insert cannot interleave with an independent
// writer. A refusal rolls back and changes nothing.
func (s *Store) albumTitleFallbackWrite(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM release_album_fallback_observations WHERE 0"); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// AlbumTitleFallbackAttempt binds one iTunes request to the MusicBrainz request
// that found no title. BasisHash is the SHA-256 of the canonical JSON encoding
// of that parsed request, including its native response, not of the stored row text.
type AlbumTitleFallbackAttempt struct {
	Number    int64 `json:"-"`
	Version   int
	Basis     int64
	BasisHash string
	ITunes    ITunesAlbumRefreshAttempt
}

type AlbumTitleFallbackPreview struct {
	Number                  int64 `json:"-"`
	Version                 int
	AttemptID               int64
	Attempt                 AlbumTitleFallbackAttempt
	TitleNote, NonMixedNote string
	TitleAt, NonMixedAt, At time.Time
}

// AlbumTitleFallbackDecision retains both provider references: the
// MusicBrainz basis in Review.Attempt and the native iTunes response.
type AlbumTitleFallbackDecision struct {
	Version     int
	Preview     int64
	Review      AlbumTitleFallbackPreview
	ConsentedAt time.Time
	Members     []ITunesAlbumRefreshEffect
}

type AlbumTitleFallbackPage struct {
	Release        int64
	Order          []string
	Members        []ProviderDateMember
	Token          string
	Basis          *ProviderAlbumAttempt
	BasisHash      string
	Attempts       []AlbumTitleFallbackAttempt
	Latest         *AlbumTitleFallbackAttempt
	Interrupted    bool
	RequestBlocked error
	Blocked        error
	Preview        *AlbumTitleFallbackPreview
	Previews       []AlbumTitleFallbackPreview
	Rows           []CorrectionRow
	Decisions      []AlbumTitleFallbackDecision
}

var albumTitleFallbackTables = [3]string{"release_album_fallback_observations", "release_album_fallback_previews", "release_album_fallback_applications"}

func albumTitleFallbackOrderValid(order []string) bool {
	return albumOrderValid(order) && order[1] == "iTunes"
}

// albumTitleFallbackRequestID keeps an in-flight fallback request distinct from
// title (positive) and artist (negative) requests with the same row number.
func albumTitleFallbackRequestID(number int64) int64 { return math.MinInt64 + number }

func (s *Store) checkAlbumTitleFallbackPriorityUsing(q albumReadQuery) error {
	bad := errors.New("source priority must be saved with MusicBrainz first and iTunes immediately second")
	if !albumTitleFallbackOrderValid(s.settings.Priority) {
		return bad
	}
	saved, _, err := readSettingsUsing(q)
	if err != nil {
		if errors.Is(err, errUnsupportedSettings) {
			return bad
		}
		return err
	}
	if !reflect.DeepEqual(saved, s.settings) {
		return bad
	}
	return nil
}

func albumAttemptHash(a ProviderAlbumAttempt) string {
	return fmt.Sprintf("%x", sha256.Sum256(mustAlbumAttemptBytes(a)))
}

// albumTitleFallbackBasisUsing returns the latest MusicBrainz request when it
// found no title on the current full edition layout, members and source order.
func (s *Store) albumTitleFallbackBasisUsing(q albumReadQuery, release int64, jobs []Job, members []ProviderDateMember) (ProviderAlbumAttempt, string, error) {
	attempts, _, err := s.loadAlbumAttemptsUsing(q, release)
	if err != nil {
		return ProviderAlbumAttempt{}, "", err
	}
	if len(attempts) == 0 {
		return ProviderAlbumAttempt{}, "", errors.New("request the MusicBrainz album title first; no MusicBrainz request is retained")
	}
	b := attempts[len(attempts)-1]
	if b.Status != "absent" {
		return b, "", errors.New("the latest MusicBrainz request did not find an absent release title")
	}
	if !reflect.DeepEqual(b.Members, members) || !slices.Equal(b.Order, s.settings.Priority) || b.Epoch != s.settings.PriorityEpoch {
		return b, "", errors.New("the latest MusicBrainz request does not match the current members and source order")
	}
	if err := matchAlbumLayout(b.Response, b.Release, jobs); err != nil {
		return b, "", err
	}
	return b, albumAttemptHash(b), nil
}

func albumTitleFallbackToken(release int64, members []ProviderDateMember, settings Settings, basis int64, hash string) string {
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s|%d|%s", albumSnapshotToken(release, members, settings), basis, hash)))
}

func readAlbumTitleFallbackAttempt(raw []byte, id int64) (AlbumTitleFallbackAttempt, error) {
	var a AlbumTitleFallbackAttempt
	bad := errors.New("unsupported or damaged saved iTunes album fallback request; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(a), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "Basis", "BasisHash", "ITunes"}, "", &a) != nil {
		return a, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return a, bad
	}
	nested, err := readITunesAlbumAttemptOrdered(fields["ITunes"], id, albumTitleFallbackOrderValid)
	if err != nil || a.Version != 1 || a.Basis < 1 || len(a.BasisHash) != 64 || strings.Trim(a.BasisHash, "0123456789abcdef") != "" {
		return a, bad
	}
	a.ITunes, a.Number = nested, id
	return a, nil
}

func (s *Store) loadAlbumTitleFallbackAttemptsUsing(q albumReadQuery, release int64) ([]AlbumTitleFallbackAttempt, int, error) {
	saved, err := releaseEvidenceRows(q, release, "iTunes album fallback", albumTitleFallbackTables[0])
	if err != nil {
		return nil, 0, err
	}
	var attempts []AlbumTitleFallbackAttempt
	total := 0
	for _, row := range saved {
		a, err := readAlbumTitleFallbackAttempt([]byte(row.Body), row.ID)
		if err != nil {
			return nil, 0, err
		}
		total += len(row.Body)
		attempts = append(attempts, a)
	}
	return attempts, total, nil
}

func albumTitleFallbackAttemptBytes(a AlbumTitleFallbackAttempt) ([]byte, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if len(b) > maxProviderAlbumBytes {
		return nil, errors.New("iTunes album fallback request exceeds capacity")
	}
	return b, nil
}

// ObserveAlbumTitleFallback requests the accepted iTunes collection again. The
// token binds members, source order and the absent MusicBrainz request.
func (s *Store) ObserveAlbumTitleFallback(ctx context.Context, release int64, token string, consent bool) (err error) {
	defer func() { err = fallbackStorageError(err) }()
	if !consent {
		return errors.New("separate iTunes request consent is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s.mu.Lock()
	jobs, members, err := s.albumSnapshot(ctx, release)
	if err == nil {
		err = s.checkAlbumTitleFallbackPriorityUsing(s.db)
	}
	var basis ProviderAlbumAttempt
	var hash string
	if err == nil {
		basis, hash, err = s.albumTitleFallbackBasisUsing(s.db, release, jobs, members)
	}
	if err == nil && token != albumTitleFallbackToken(release, members, s.settings, basis.Number, hash) {
		err = errors.New("release members, source priority or MusicBrainz evidence changed; reload before requesting")
	}
	if err == nil && s.albumRequests[release] != 0 {
		err = errors.New("a release album request is already in progress")
	}
	// Decisions validate every retained request and preview of this release.
	if err == nil {
		_, _, err = s.loadAlbumTitleFallbackDecisionsUsing(s.db, release)
	}
	if err == nil {
		_, _, err = s.loadITunesAlbumRefreshDecisionsUsing(s.db, release)
	}
	if err == nil {
		_, _, err = s.loadProviderAlbumDecisionsUsing(s.db, release)
	}
	var store string
	var collection int64
	if err == nil {
		_, store, collection, err = itunesAlbumRefreshTarget(jobs)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	a := AlbumTitleFallbackAttempt{Version: 1, Basis: basis.Number, BasisHash: hash, ITunes: ITunesAlbumRefreshAttempt{Version: 1, Status: "pending", Release: basis.Release, Store: store, CollectionID: collection, Response: []byte{}, Members: members, Order: slices.Clone(s.settings.Priority), Epoch: s.settings.PriorityEpoch, ConsentedAt: time.Now().UTC()}}
	// Reserve for a maximum native response, title, error and timestamp before dispatch.
	worst := a
	worst.ITunes.Response = make([]byte, maxCollectionWireBytes)
	worst.ITunes.Title = strings.Repeat("\x00", 1024)
	worst.ITunes.Failure = strings.Repeat("\x00", 2000)
	worst.ITunes.ObservedAt = time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
	reserve, err := albumTitleFallbackAttemptBytes(worst)
	var b []byte
	if err == nil {
		b, err = albumTitleFallbackAttemptBytes(a)
	}
	if err == nil {
		// Count and size the history under the writer lock that also inserts.
		err = s.albumTitleFallbackWrite(func(tx *sql.Tx) error {
			count, used, err := releaseEvidenceUsage(tx, albumTitleFallbackTables[0], release)
			if err != nil {
				return err
			}
			if count >= maxLayoutMembers {
				return errors.New("iTunes album fallback request history is full")
			}
			if used+len(reserve) > maxProviderAlbumBytes {
				return errors.New("iTunes album fallback request history cannot retain another bounded response")
			}
			result, err := tx.Exec("INSERT INTO release_album_fallback_observations(release,body) VALUES(?,?)", release, string(b))
			if err == nil {
				a.Number, err = result.LastInsertId()
			}
			return err
		})
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	a.ITunes.Number = a.Number
	if s.albumRequests == nil {
		s.albumRequests = map[int64]int64{}
	}
	requestID := albumTitleFallbackRequestID(a.Number)
	s.albumRequests[release] = requestID
	s.mu.Unlock()

	// current checks the saved request, members, order and MusicBrainz basis.
	// The caller holds s.mu.
	current := func() error {
		attempts, _, err := s.loadAlbumTitleFallbackAttemptsUsing(s.db, release)
		if err != nil {
			return err
		}
		if len(attempts) == 0 || !reflect.DeepEqual(attempts[len(attempts)-1], a) || s.albumRequests[release] != requestID {
			return errors.New("iTunes album fallback request changed or was superseded")
		}
		jobs, now, err := s.albumSnapshot(ctx, release)
		if err != nil {
			return err
		}
		if err := s.checkAlbumTitleFallbackPriorityUsing(s.db); err != nil {
			return err
		}
		if !reflect.DeepEqual(now, a.ITunes.Members) || !slices.Equal(s.settings.Priority, a.ITunes.Order) || s.settings.PriorityEpoch != a.ITunes.Epoch {
			return errors.New("release members or source priority changed during the request")
		}
		b, h, err := s.albumTitleFallbackBasisUsing(s.db, release, jobs, now)
		if err != nil {
			return err
		}
		if b.Number != a.Basis || h != a.BasisHash {
			return errors.New("MusicBrainz evidence changed during the request")
		}
		return ctx.Err()
	}
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return current()
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, artistRefreshRequestKey{}, true)
	wire := &itunesAlbumRefreshWire{}
	ctx = context.WithValue(ctx, itunesAlbumRefreshWireKey{}, wire)
	requestErr := check()
	if requestErr == nil {
		var done func()
		done, requestErr = s.metadataJob(ctx)
		if requestErr == nil {
			_, requestErr = s.Catalogue.get(ctx, "/lookup", albumQuery(store, collection), true)
			done()
		}
	}
	body := wire.body
	var title string
	if requestErr == nil {
		var actualStore string
		var actualCollection int64
		title, actualStore, actualCollection, requestErr = checkITunesAlbumLayout(body, jobs)
		if requestErr == nil && (actualStore != store || actualCollection != collection) {
			requestErr = errors.New("iTunes collection identity changed")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if s.albumRequests[release] == requestID {
			delete(s.albumRequests, release)
		}
	}()
	saved, _, err := s.loadAlbumTitleFallbackAttemptsUsing(s.db, release)
	if err != nil {
		return err
	}
	if len(saved) == 0 || !reflect.DeepEqual(saved[len(saved)-1], a) || s.albumRequests[release] != requestID {
		return errors.New("iTunes album fallback request changed or was superseded; its result was not saved")
	}
	if requestErr == nil {
		requestErr = current()
	}
	old := string(mustAlbumTitleFallbackAttemptBytes(a))
	a.ITunes.ObservedAt = time.Now().UTC()
	if a.ITunes.ObservedAt.Before(a.ITunes.ConsentedAt) {
		requestErr = errors.New("system time changed during the iTunes request")
		a.ITunes.ObservedAt = a.ITunes.ConsentedAt
	}
	a.ITunes.Response = slices.Clone(body)
	if a.ITunes.Response == nil {
		a.ITunes.Response = []byte{}
	}
	if requestErr != nil {
		message := requestErr.Error()
		if isStorageError(requestErr) {
			// A local database fault is not an iTunes failure. The returned
			// error keeps the cause for the server log.
			message = "a local storage error stopped this request; the server log has the details"
		} else if len(message) > 2000 || !utf8.ValidString(message) {
			message = "iTunes request failed; earlier evidence was preserved"
		}
		a.ITunes.Status, a.ITunes.Failure, a.ITunes.Title = "failed", message, ""
	} else {
		a.ITunes.Status, a.ITunes.Title = "observed", title
	}
	b, err = albumTitleFallbackAttemptBytes(a)
	if err == nil {
		var result sql.Result
		result, err = s.db.Exec("UPDATE release_album_fallback_observations SET body=? WHERE id=? AND release=? AND body=?", string(b), a.Number, release, old)
		if err == nil {
			var n int64
			n, err = result.RowsAffected()
			if err == nil && n != 1 {
				err = errors.New("iTunes album fallback request changed before its outcome could be saved")
			}
		}
	}
	if err != nil {
		return errors.Join(ErrAlbumTitleFallbackOutcomeNotSaved, err)
	}
	return requestErr
}

func mustAlbumTitleFallbackAttemptBytes(a AlbumTitleFallbackAttempt) []byte {
	b, _ := albumTitleFallbackAttemptBytes(a)
	return b
}

func readAlbumTitleFallbackPreview(raw []byte, id int64) (AlbumTitleFallbackPreview, error) {
	var p AlbumTitleFallbackPreview
	bad := errors.New("unsupported or damaged iTunes album fallback preview; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(p), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "AttemptID", "Attempt", "TitleNote", "NonMixedNote", "TitleAt", "NonMixedAt", "At"}, "", &p) != nil {
		return p, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return p, bad
	}
	a, err := readAlbumTitleFallbackAttempt(fields["Attempt"], p.AttemptID)
	at := a.ITunes.ObservedAt
	if err != nil || id < 1 || p.Version != 1 || a.ITunes.Status != "observed" || originalRecordingTitleNote(p.TitleNote) != nil || originalRecordingTitleNote(p.NonMixedNote) != nil || p.TitleAt.IsZero() || p.NonMixedAt.IsZero() || p.At.Before(at) || p.TitleAt.After(p.At) || p.NonMixedAt.After(p.At) || p.TitleAt.Before(at) || p.NonMixedAt.Before(at) {
		return p, bad
	}
	p.Attempt, p.Number = a, id
	return p, nil
}

func (s *Store) loadAlbumTitleFallbackPreviewsUsing(q albumReadQuery, release int64) ([]AlbumTitleFallbackPreview, int, error) {
	attempts, _, err := s.loadAlbumTitleFallbackAttemptsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	saved, err := releaseEvidenceRows(q, release, "iTunes album fallback", albumTitleFallbackTables[1])
	if err != nil {
		return nil, 0, err
	}
	var previews []AlbumTitleFallbackPreview
	total := 0
	for _, row := range saved {
		p, err := readAlbumTitleFallbackPreview([]byte(row.Body), row.ID)
		if err != nil {
			return nil, 0, err
		}
		i := slices.IndexFunc(attempts, func(a AlbumTitleFallbackAttempt) bool { return a.Number == p.AttemptID })
		if i < 0 || !reflect.DeepEqual(attempts[i], p.Attempt) {
			return nil, 0, errors.New("saved iTunes album fallback preview does not match its request; it was preserved")
		}
		total += len(row.Body)
		previews = append(previews, p)
	}
	return previews, total, nil
}

func (s *Store) loadAlbumTitleFallbackDecisionsUsing(q albumReadQuery, release int64) ([]AlbumTitleFallbackDecision, int, error) {
	previews, _, err := s.loadAlbumTitleFallbackPreviewsUsing(q, release)
	if err != nil {
		return nil, 0, err
	}
	saved, err := releaseEvidenceRows(q, release, "iTunes album fallback", albumTitleFallbackTables[2])
	if err != nil {
		return nil, 0, err
	}
	var decisions []AlbumTitleFallbackDecision
	total := 0
	bad := errors.New("unsupported or damaged iTunes album fallback application; it was preserved")
	for _, row := range saved {
		var d AlbumTitleFallbackDecision
		var fields map[string]json.RawMessage
		b := []byte(row.Body)
		if !json.Valid(b) || !validJSONUnicode(b) || checkEditionRawEvidence(b, reflect.TypeOf(d), 0) != nil || readSavedMediumFormat(b, []string{"Version", "Preview", "Review", "ConsentedAt", "Members"}, "", &d) != nil || json.Unmarshal(b, &fields) != nil {
			return nil, 0, bad
		}
		p, err := readAlbumTitleFallbackPreview(fields["Review"], d.Preview)
		i := slices.IndexFunc(previews, func(saved AlbumTitleFallbackPreview) bool { return saved.Number == d.Preview })
		if err != nil || i < 0 || !reflect.DeepEqual(previews[i], p) || d.Version != 1 || d.ConsentedAt.Before(p.At) || len(d.Members) != len(p.Attempt.ITunes.Members) || slices.ContainsFunc(decisions, func(old AlbumTitleFallbackDecision) bool { return old.Preview == d.Preview }) {
			return nil, 0, bad
		}
		var members []json.RawMessage
		if json.Unmarshal(fields["Members"], &members) != nil || len(members) != len(d.Members) {
			return nil, 0, bad
		}
		changed := false
		for i, effect := range d.Members {
			var checked ITunesAlbumRefreshEffect
			want := p.Attempt.ITunes.Members[i].Approved && !slices.Equal(effect.Before, []string{p.Attempt.ITunes.Title})
			if readSavedMediumFormat(members[i], []string{"ID", "Before", "Source", "Applied"}, "Before", &checked) != nil || effect.ID != p.Attempt.ITunes.Members[i].ID || effect.Applied != want || effect.Applied && effect.Source != "imported" {
				return nil, 0, bad
			}
			changed = changed || effect.Applied
		}
		if !changed {
			return nil, 0, bad
		}
		d.Review = p
		total += len(row.Body)
		decisions = append(decisions, d)
	}
	return decisions, total, nil
}

// checkAlbumTitleFallbackApplicationUsing revalidates the latest fallback
// request, its MusicBrainz basis, priority, members, edition layout and every
// approved ALBUM value. Only imported values are replaced.
func (s *Store) checkAlbumTitleFallbackApplicationUsing(q albumReadQuery, release int64, a AlbumTitleFallbackAttempt) ([]CorrectionRow, error) {
	attempts, _, err := s.loadAlbumTitleFallbackAttemptsUsing(q, release)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 || !reflect.DeepEqual(attempts[len(attempts)-1], a) || a.ITunes.Status != "observed" {
		return nil, errors.New("the latest iTunes album fallback request is not this successful observation")
	}
	if err := s.checkAlbumTitleFallbackPriorityUsing(q); err != nil {
		return nil, err
	}
	if !slices.Equal(s.settings.Priority, a.ITunes.Order) || s.settings.PriorityEpoch != a.ITunes.Epoch {
		return nil, errors.New("source order changed since the iTunes request")
	}
	jobs, members, err := s.albumSnapshotUsing(q, context.Background(), release)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(members, a.ITunes.Members) {
		return nil, errors.New("release members or saved source evidence changed since the observation")
	}
	basis, hash, err := s.albumTitleFallbackBasisUsing(q, release, jobs, members)
	if err != nil {
		return nil, err
	}
	if basis.Number != a.Basis || hash != a.BasisHash || basis.Release != a.ITunes.Release {
		return nil, errors.New("MusicBrainz evidence changed since the iTunes request")
	}
	title, store, collection, err := checkITunesAlbumLayout(a.ITunes.Response, jobs)
	if err != nil {
		return nil, err
	}
	if title != a.ITunes.Title || store != a.ITunes.Store || collection != a.ITunes.CollectionID {
		return nil, errors.New("iTunes title differs from the retained native observation")
	}
	if _, _, err := s.loadProviderAlbumDecisionsUsing(q, release); err != nil {
		return nil, err
	}
	if _, _, err := s.loadITunesAlbumRefreshDecisionsUsing(q, release); err != nil {
		return nil, err
	}
	if _, _, err := s.loadAlbumTitleFallbackDecisionsUsing(q, release); err != nil {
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
		if source := j.FieldSources["ALBUM"]; source != "imported" {
			return nil, fmt.Errorf("%s: the fallback replaces only imported ALBUM values, not %q", j.Source, source)
		}
		changes++
	}
	if changes == 0 {
		return nil, errors.New("the observed ALBUM equals all approved values; no application is needed")
	}
	if _, _, err := prepareAlbumTitleFallback(rows, title); err != nil {
		return nil, err
	}
	return rows, nil
}

func prepareAlbumTitleFallback(rows []CorrectionRow, title string) ([]*Job, []ITunesAlbumRefreshEffect, error) {
	return prepareITunesAlbumTitle(rows, title, "iTunes ALBUM applied after MusicBrainz found no release title, with separate consent. Existing output stays until validated replacement.")
}

func (s *Store) PreviewAlbumTitleFallback(release, attempt int64, titleNote, nonMixedNote string, titleConsent, nonMixedConsent bool) (id int64, err error) {
	defer func() { err = fallbackStorageError(err) }()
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
	// All reads, capacity admission and the insert share one writer-locked
	// transaction, as for the iTunes album artist review.
	err = s.albumTitleFallbackWrite(func(tx *sql.Tx) error {
		attempts, _, err := s.loadAlbumTitleFallbackAttemptsUsing(tx, release)
		if err != nil {
			return err
		}
		if len(attempts) == 0 || attempts[len(attempts)-1].Number != attempt || attempts[len(attempts)-1].ITunes.Status != "observed" {
			return errors.New("the latest iTunes album fallback request has no successful title observation")
		}
		a := attempts[len(attempts)-1]
		rows, err := s.checkAlbumTitleFallbackApplicationUsing(tx, release, a)
		if err != nil {
			return err
		}
		previewCount, previewBytes, err := releaseEvidenceUsage(tx, albumTitleFallbackTables[1], release)
		if err != nil {
			return err
		}
		if previewCount >= maxLayoutMembers {
			return errors.New("iTunes album fallback preview history is full")
		}
		decisionCount, decisionBytes, err := releaseEvidenceUsage(tx, albumTitleFallbackTables[2], release)
		if err != nil {
			return err
		}
		if decisionCount >= maxLayoutMembers {
			return errors.New("iTunes album fallback application history is full")
		}
		now := time.Now().UTC()
		if now.Before(a.ITunes.ObservedAt) {
			return errors.New("system time precedes the retained observation")
		}
		p := AlbumTitleFallbackPreview{Version: 1, AttemptID: attempt, Attempt: a, TitleNote: titleNote, NonMixedNote: nonMixedNote, TitleAt: now, NonMixedAt: now, At: now}
		_, effects, err := prepareAlbumTitleFallback(rows, a.ITunes.Title)
		if err != nil {
			return err
		}
		reservation := AlbumTitleFallbackDecision{Version: 1, Preview: math.MaxInt64, Review: p, ConsentedAt: time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC), Members: effects}
		reserved, err := json.Marshal(reservation)
		if err != nil {
			return err
		}
		if decisionBytes+len(reserved) > maxProviderAlbumBytes {
			return errors.New("iTunes album fallback application history cannot retain this decision")
		}
		b, err := json.Marshal(p)
		if err != nil || previewBytes+len(b) > maxProviderAlbumBytes {
			return errors.New("iTunes album fallback preview history is full")
		}
		result, err := tx.Exec("INSERT INTO release_album_fallback_previews(release,body) VALUES(?,?)", release, string(b))
		if err == nil {
			id, err = result.LastInsertId()
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// AlbumTitleFallback returns refusals in RequestBlocked and Blocked. A storage
// error is returned instead, so the page never prints database detail.
func (s *Store) AlbumTitleFallback(release int64) (_ AlbumTitleFallbackPage, err error) {
	defer func() { err = fallbackStorageError(err) }()
	s.mu.Lock()
	defer s.mu.Unlock()
	page := AlbumTitleFallbackPage{Release: release}
	saved, _, settingsErr := readSettingsUsing(s.db)
	if settingsErr != nil && !errors.Is(settingsErr, errUnsupportedSettings) {
		return page, settingsErr
	}
	if settingsErr == nil && reflect.DeepEqual(saved, s.settings) {
		page.Order = slices.Clone(saved.Priority)
	}
	page.Attempts, _, err = s.loadAlbumTitleFallbackAttemptsUsing(s.db, release)
	if err != nil {
		return page, err
	}
	page.Previews, _, err = s.loadAlbumTitleFallbackPreviewsUsing(s.db, release)
	if err != nil {
		return page, err
	}
	if len(page.Previews) > 0 {
		page.Preview = &page.Previews[len(page.Previews)-1]
	}
	page.Decisions, _, err = s.loadAlbumTitleFallbackDecisionsUsing(s.db, release)
	if err != nil {
		return page, err
	}
	if len(page.Attempts) > 0 {
		last := page.Attempts[len(page.Attempts)-1]
		page.Latest = &last
		page.Interrupted = last.ITunes.Status == "pending" && s.albumRequests[release] != albumTitleFallbackRequestID(last.Number)
	}
	var jobs []Job
	jobs, page.Members, page.RequestBlocked = s.albumSnapshot(context.Background(), release)
	if page.RequestBlocked == nil {
		page.RequestBlocked = s.checkAlbumTitleFallbackPriorityUsing(s.db)
	}
	if page.RequestBlocked == nil {
		var basis ProviderAlbumAttempt
		basis, page.BasisHash, page.RequestBlocked = s.albumTitleFallbackBasisUsing(s.db, release, jobs, page.Members)
		if page.RequestBlocked == nil {
			page.Basis = &basis
			page.Token = albumTitleFallbackToken(release, page.Members, s.settings, basis.Number, page.BasisHash)
		}
	}
	if page.RequestBlocked == nil {
		_, _, _, page.RequestBlocked = itunesAlbumRefreshTarget(jobs)
	}
	if isStorageError(page.RequestBlocked) {
		return page, page.RequestBlocked
	}
	if page.Preview != nil {
		if slices.ContainsFunc(page.Decisions, func(d AlbumTitleFallbackDecision) bool { return d.Preview == page.Preview.Number }) {
			page.Blocked = errors.New("this preview was already applied")
		} else {
			page.Rows, page.Blocked = s.checkAlbumTitleFallbackApplicationUsing(s.db, release, page.Preview.Attempt)
		}
	}
	if isStorageError(page.Blocked) {
		return page, page.Blocked
	}
	return page, nil
}

// AlbumTitleFallbackReleases keeps retained requests visible after membership leaves.
func (s *Store) AlbumTitleFallbackReleases() ([]int64, error) {
	return s.itunesObservationReleases("SELECT DISTINCT release FROM release_album_fallback_observations ORDER BY release")
}

func (s *Store) ApplyAlbumTitleFallback(release, number int64, consent bool) (err error) {
	defer func() { err = fallbackStorageError(err) }()
	if !consent {
		return errors.New("separate iTunes album fallback application consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := func(q albumReadQuery) ([3][3][]albumEvidenceRow, error) {
		var all [3][3][]albumEvidenceRow
		var err error
		if all[0], err = albumEvidenceSnapshot(q, release); err != nil {
			return all, err
		}
		if all[1], err = itunesAlbumRefreshEvidenceSnapshot(q, release); err != nil {
			return all, err
		}
		all[2], err = releaseEvidenceSnapshot(q, release, "iTunes album fallback", albumTitleFallbackTables)
		return all, err
	}
	evidence, err := snapshot(s.db)
	if err != nil {
		return err
	}
	previews, _, err := s.loadAlbumTitleFallbackPreviewsUsing(s.db, release)
	if err != nil {
		return err
	}
	if len(previews) == 0 || previews[len(previews)-1].Number != number {
		return errors.New("this iTunes album fallback preview is no longer current")
	}
	p := previews[len(previews)-1]
	rows, err := s.checkAlbumTitleFallbackApplicationUsing(s.db, release, p.Attempt)
	if err != nil {
		return err
	}
	decisions, total, err := s.loadAlbumTitleFallbackDecisionsUsing(s.db, release)
	if err != nil {
		return err
	}
	if len(decisions) >= maxLayoutMembers {
		return errors.New("iTunes album fallback application history is full")
	}
	if slices.ContainsFunc(decisions, func(d AlbumTitleFallbackDecision) bool { return d.Preview == number }) {
		return errors.New("this iTunes album fallback preview was already applied")
	}
	now := time.Now().UTC()
	if now.Before(p.At) {
		return errors.New("system time precedes this preview")
	}
	updated, effects, err := prepareAlbumTitleFallback(rows, p.Attempt.ITunes.Title)
	if err != nil {
		return err
	}
	d := AlbumTitleFallbackDecision{Version: 1, Preview: number, Review: p, ConsentedAt: now, Members: effects}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if total+len(b) > maxProviderAlbumBytes {
		return errors.New("iTunes album fallback application history is full")
	}
	return s.update(func(tx *sql.Tx) error {
		// Take the writer lock before the recheck reads.
		if _, err := tx.Exec("DELETE FROM release_album_fallback_applications WHERE 0"); err != nil {
			return err
		}
		current, err := snapshot(tx)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(evidence, current) {
			return errors.New("ALBUM evidence changed; preview again")
		}
		checked, err := s.checkAlbumTitleFallbackApplicationUsing(tx, release, p.Attempt)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(checked, rows) {
			return errors.New("iTunes album fallback application changed; preview again")
		}
		_, err = tx.Exec("INSERT INTO release_album_fallback_applications(release,body) VALUES(?,?)", release, string(b))
		return err
	}, updated...)
}
