package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrITunesAlbumOutcomeNotSaved = errors.New("iTunes ALBUM outcome could not be saved; the pending request was preserved")

type ITunesAlbumRefreshAttempt struct {
	Number                                 int64 `json:"-"`
	Version                                int
	Status, Failure, Release, Title, Store string
	CollectionID                           int64
	Response                               []byte
	Members                                []ProviderDateMember
	Order                                  []string
	Epoch                                  uint64
	ConsentedAt, ObservedAt                time.Time
}

func (a ITunesAlbumRefreshAttempt) NativeResponse() string { return string(a.Response) }

func itunesAlbumRefreshOrderValid(order []string) bool {
	if len(order) != len(defaultPriorityOrder) {
		return false
	}
	seen := map[string]bool{}
	for _, name := range order {
		if !slices.Contains(defaultPriorityOrder, name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return slices.Index(order, "iTunes") < slices.Index(order, "MusicBrainz")
}

func (s *Store) checkITunesAlbumRefreshPriority() error {
	return s.checkITunesAlbumRefreshPriorityUsing(s.db)
}

func (s *Store) checkITunesAlbumRefreshPriorityUsing(q albumReadQuery) error {
	bad := errors.New("source priority is invalid, changed or has unresolved higher-priority providers")
	if !itunesAlbumRefreshOrderValid(s.settings.Priority) {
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

func readITunesAlbumRefreshAttempt(raw []byte, id int64) (ITunesAlbumRefreshAttempt, error) {
	return readITunesAlbumAttemptOrdered(raw, id, itunesAlbumRefreshOrderValid)
}

// readITunesAlbumAttemptOrdered validates a saved iTunes ALBUM request whose
// source order the caller's action accepts.
func readITunesAlbumAttemptOrdered(raw []byte, id int64, orderValid func([]string) bool) (ITunesAlbumRefreshAttempt, error) {
	var a ITunesAlbumRefreshAttempt
	bad := errors.New("unsupported or damaged saved iTunes ALBUM request; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(a), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "Status", "Failure", "Release", "Title", "Store", "CollectionID", "Response", "Members", "Order", "Epoch", "ConsentedAt", "ObservedAt"}, "", &a) != nil {
		return a, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || validateDateMemberFields(fields, "Members") != nil || id < 1 || a.Version != 1 || !mbid.MatchString(a.Release) || !validDateMembers(a.Members) || !orderValid(a.Order) || a.ConsentedAt.IsZero() || len(a.Response) > maxCollectionWireBytes || len(a.Failure) > 2000 || a.CollectionID <= 0 || !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == a.Store }) {
		return a, bad
	}
	switch a.Status {
	case "pending":
		if a.Failure != "" || a.Title != "" || len(a.Response) != 0 || !a.ObservedAt.IsZero() {
			return a, bad
		}
	case "failed":
		if a.Failure == "" || a.Title != "" || a.ObservedAt.Before(a.ConsentedAt) {
			return a, bad
		}
	case "observed":
		title, err := itunesAlbumWireTitle(a.Response, a.CollectionID)
		if err != nil || title != a.Title || a.Failure != "" || a.ObservedAt.Before(a.ConsentedAt) {
			return a, bad
		}
	default:
		return a, bad
	}
	a.Number = id
	return a, nil
}

func (s *Store) loadITunesAlbumRefreshAttempts(release int64) ([]ITunesAlbumRefreshAttempt, int, error) {
	return s.loadITunesAlbumRefreshAttemptsUsing(s.db, release)
}

func (s *Store) loadITunesAlbumRefreshAttemptsUsing(q albumReadQuery, release int64) ([]ITunesAlbumRefreshAttempt, int, error) {
	rows, err := q.Query("SELECT id,CASE WHEN octet_length(body) <= ? THEN body END FROM release_itunes_album_observations WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var attempts []ITunesAlbumRefreshAttempt
	total := 0
	for rows.Next() {
		var id int64
		var body sql.NullString
		if err = rows.Scan(&id, &body); err != nil {
			return nil, 0, err
		}
		if !body.Valid || len(attempts) >= maxLayoutMembers {
			return nil, 0, errors.New("iTunes ALBUM request history exceeds capacity; it was preserved")
		}
		total += len(body.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("iTunes ALBUM request history exceeds capacity; it was preserved")
		}
		a, err := readITunesAlbumRefreshAttempt([]byte(body.String), id)
		if err != nil {
			return nil, 0, err
		}
		attempts = append(attempts, a)
	}
	return attempts, total, rows.Err()
}

func itunesAlbumRefreshAttemptBytes(a ITunesAlbumRefreshAttempt) ([]byte, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if len(b) > maxProviderAlbumBytes {
		return nil, errors.New("iTunes ALBUM request exceeds capacity")
	}
	return b, nil
}

func (s *Store) ObserveITunesAlbumRefresh(ctx context.Context, release int64, token string, consent bool) error {
	return s.observeITunesAlbumField(ctx, release, token, consent, false)
}

func (s *Store) ObserveITunesAlbumArtistRefresh(ctx context.Context, release int64, token string, consent bool) error {
	return s.observeITunesAlbumField(ctx, release, token, consent, true)
}

func (s *Store) observeITunesAlbumField(ctx context.Context, release int64, token string, consent, artist bool) error {
	table := "release_itunes_album_observations"
	loadAttempts := s.loadITunesAlbumRefreshAttempts
	layout := checkITunesAlbumLayout
	if artist {
		table = "release_itunes_artist_observations"
		loadAttempts = func(release int64) ([]ITunesAlbumRefreshAttempt, int, error) {
			a, err := latestITunesArtistObservation(s.db, release)
			if a == nil || err != nil {
				return nil, 0, err
			}
			return []ITunesAlbumRefreshAttempt{*a}, 0, nil
		}
		layout = checkITunesAlbumArtistLayout
	}
	// Guard both artist observation writes. A database trigger on either write
	// could otherwise change a job or its History before an artist preview exists.
	exec := s.db.Exec
	if artist {
		exec = func(query string, args ...any) (sql.Result, error) {
			var result sql.Result
			err := s.artistWrite(func(tx *sql.Tx) error {
				var err error
				result, err = tx.Exec(query, args...)
				return err
			})
			return result, err
		}
	}
	if !consent {
		return errors.New("separate iTunes request consent is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s.mu.Lock()
	jobs, members, err := s.albumSnapshot(ctx, release)
	if err == nil {
		err = s.checkITunesAlbumRefreshPriority()
	}
	if err == nil && token != albumSnapshotToken(release, members, s.settings) {
		err = errors.New("release members or source priority changed; reload before requesting")
	}
	if err == nil && s.albumRequests[release] != 0 {
		err = errors.New("a release album request is already in progress")
	}
	var attempts []ITunesAlbumRefreshAttempt
	var total int
	if err == nil {
		attempts, total, err = loadAttempts(release)
	}
	count := len(attempts)
	if err == nil && artist {
		// The artist loader decodes only the latest attempt. Admission counts every
		// retained artist observation of this release without reading its body.
		count, total, err = itunesArtistObservationUsage(s.db, release)
	}
	if err == nil && !artist {
		_, _, err = s.loadITunesAlbumRefreshDecisionsUsing(s.db, release)
	}
	if err == nil && !artist {
		_, _, err = s.loadProviderAlbumDecisionsUsing(s.db, release)
	}
	if err == nil && count >= maxLayoutMembers {
		err = errors.New("iTunes ALBUM request history is full")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	var releaseID string
	for _, j := range jobs {
		if j.Approved != nil {
			releaseID = j.AcceptedRecordingIdentity.Binding.Release
			break
		}
	}
	_, store, collection, err := itunesAlbumRefreshTarget(jobs)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	a := ITunesAlbumRefreshAttempt{Version: 1, Status: "pending", Release: releaseID, Store: store, CollectionID: collection, Response: []byte{}, Members: members, Order: slices.Clone(s.settings.Priority), Epoch: s.settings.PriorityEpoch, ConsentedAt: time.Now().UTC()}
	// Reserve for a maximum native response, title, error and timestamp before dispatch.
	worst := a
	worst.Response = make([]byte, maxCollectionWireBytes)
	worst.Title = strings.Repeat("\x00", 1024)
	worst.Failure = strings.Repeat("\x00", 2000)
	worst.ObservedAt = time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
	reserve, err := itunesAlbumRefreshAttemptBytes(worst)
	if err == nil && total+len(reserve) > maxProviderAlbumBytes {
		err = errors.New("iTunes ALBUM request history cannot retain another bounded response")
	}
	var b []byte
	if err == nil {
		b, err = itunesAlbumRefreshAttemptBytes(a)
	}
	var result sql.Result
	if err == nil {
		result, err = exec("INSERT INTO "+table+"(release,body) VALUES(?,?)", release, string(b))
	}
	if err == nil {
		a.Number, err = result.LastInsertId()
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if s.albumRequests == nil {
		s.albumRequests = map[int64]int64{}
	}
	requestID := a.Number
	// Observation tables have independent row numbers. Distinguish the artist
	// request from a pending title request with the same number after restart.
	if artist {
		requestID = -a.Number
	}
	s.albumRequests[release] = requestID
	s.mu.Unlock()

	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.albumRequests[release] != requestID {
			return errors.New("iTunes ALBUM request was superseded")
		}
		current, _, err := loadAttempts(release)
		if err != nil {
			return err
		}
		if len(current) == 0 || !reflect.DeepEqual(current[len(current)-1], a) {
			return errors.New("iTunes ALBUM request changed or was superseded")
		}
		_, now, err := s.albumSnapshot(ctx, release)
		if err != nil {
			return err
		}
		if err := s.checkITunesAlbumRefreshPriority(); err != nil {
			return err
		}
		if !reflect.DeepEqual(now, a.Members) || !slices.Equal(s.settings.Priority, a.Order) || s.settings.PriorityEpoch != a.Epoch {
			return errors.New("release members or source priority changed during the request")
		}
		return ctx.Err()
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
	status, title := "observed", ""
	if requestErr == nil {
		var actualStore string
		var actualCollection int64
		title, actualStore, actualCollection, requestErr = layout(body, jobs)
		if requestErr == nil && (actualStore != store || actualCollection != collection) {
			requestErr = errors.New("iTunes collection identity changed")
		}
	}
	if requestErr == nil {
		requestErr = check()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if s.albumRequests[release] == requestID {
			delete(s.albumRequests, release)
		}
	}()
	current, _, err := loadAttempts(release)
	if err != nil {
		return err
	}
	if len(current) == 0 || !reflect.DeepEqual(current[len(current)-1], a) || s.albumRequests[release] != requestID {
		return errors.New("iTunes ALBUM request changed or was superseded; its result was not saved")
	}
	if requestErr == nil {
		_, now, e := s.albumSnapshot(ctx, release)
		if e != nil {
			requestErr = e
		} else if e = s.checkITunesAlbumRefreshPriority(); e != nil {
			requestErr = e
		} else if !reflect.DeepEqual(now, a.Members) || !slices.Equal(s.settings.Priority, a.Order) || s.settings.PriorityEpoch != a.Epoch {
			requestErr = errors.New("release members or source priority changed during the request")
		}
	}
	if requestErr == nil {
		requestErr = ctx.Err()
	}
	a.ObservedAt = time.Now().UTC()
	if a.ObservedAt.Before(a.ConsentedAt) {
		requestErr = errors.New("system time changed during the iTunes request")
		a.ObservedAt = a.ConsentedAt
	}
	a.Response = slices.Clone(body)
	if a.Response == nil {
		a.Response = []byte{}
	}
	if requestErr != nil {
		message := requestErr.Error()
		if len(message) > 2000 || !utf8.ValidString(message) {
			message = "iTunes request failed; earlier evidence was preserved"
		}
		a.Status, a.Failure, a.Title = "failed", message, ""
	} else {
		a.Status, a.Title = status, title
	}
	b, err = itunesAlbumRefreshAttemptBytes(a)
	if err == nil {
		var result sql.Result
		result, err = exec("UPDATE "+table+" SET body=? WHERE id=? AND release=? AND body=?", string(b), a.Number, release, string(mustITunesAlbumRefreshAttemptBytes(current[len(current)-1])))
		if err == nil {
			var n int64
			n, err = result.RowsAffected()
			if err == nil && n != 1 {
				err = errors.New("iTunes ALBUM request changed before its outcome could be saved")
			}
		}
	}
	if err != nil {
		return errors.Join(ErrITunesAlbumOutcomeNotSaved, err)
	}
	return requestErr
}

func mustITunesAlbumRefreshAttemptBytes(a ITunesAlbumRefreshAttempt) []byte {
	b, _ := itunesAlbumRefreshAttemptBytes(a)
	return b
}
