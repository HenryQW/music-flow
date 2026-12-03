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
	"unicode/utf8"
)

const maxProviderAlbumBytes = 1 << 20

var ErrProviderAlbumOutcomeNotSaved = errors.New("MusicBrainz ALBUM outcome could not be saved; the pending request was preserved")

// ProviderAlbumAttempt is an observation only. It grants no identity or processing authority.
type ProviderAlbumAttempt struct {
	Number                          int64 `json:"-"`
	Version                         int
	Status, Failure, Release, Title string
	Response                        []byte
	Members                         []ProviderDateMember
	Order                           []string
	Epoch                           uint64
	ConsentedAt, ObservedAt         time.Time
}

func (a ProviderAlbumAttempt) NativeResponse() string { return string(a.Response) }

type ProviderAlbumPage struct {
	Release        int64
	Members        []ProviderDateMember
	Token          string
	Order          []string
	Attempts       []ProviderAlbumAttempt
	Latest         *ProviderAlbumAttempt
	Interrupted    bool
	RequestBlocked error
	Blocked        error
	Preview        *ProviderAlbumPreview
	Previews       []ProviderAlbumPreview
	Rows           []CorrectionRow
	Decisions      []ProviderAlbumDecision
}

// Only these providers have independently reviewable edition-bound album evidence.
func albumOrderValid(order []string) bool {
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
	return slices.Index(order, "MusicBrainz") < slices.Index(order, "iTunes")
}

// Refuse ambiguous, externally changed or incomplete saved priority settings.
// The caller holds s.mu.
func (s *Store) checkAlbumPriority() error {
	return s.checkAlbumPriorityUsing(s.db)
}

func (s *Store) checkAlbumPriorityUsing(q albumReadQuery) error {
	bad := errors.New("source priority is invalid, changed or has unresolved higher-priority providers")
	if !albumOrderValid(s.settings.Priority) {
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

func albumSnapshotToken(release int64, members []ProviderDateMember, settings Settings) string {
	b, _ := json.Marshal(struct {
		Release int64
		Members []ProviderDateMember
		Order   []string
		Epoch   uint64
	}{release, members, settings.Priority, settings.PriorityEpoch})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func albumBoundary(j Job) error {
	metadata := []Metadata{j.Proposed}
	if j.Approved != nil {
		metadata = append(metadata, *j.Approved)
	}
	for _, m := range metadata {
		for k := range m.Tags {
			if normalized(k) == "ALBUM" && k != "ALBUM" {
				return errors.New("ALBUM has a noncanonical tag alias")
			}
		}
		for k := range m.Designated {
			if normalized(k) == "ALBUM" {
				return errors.New("ALBUM has a separate designation")
			}
		}
		for k := range m.Verified {
			if normalized(k) == "ALBUM" {
				return errors.New("ALBUM has a separate identifier decision")
			}
		}
	}
	for _, fields := range []map[string]string{j.FieldSources} {
		for k := range fields {
			if normalized(k) == "ALBUM" && k != "ALBUM" {
				return errors.New("ALBUM has noncanonical provenance")
			}
		}
	}
	for k := range j.TrackCorrections {
		if normalized(k) == "ALBUM" && k != "ALBUM" {
			return errors.New("ALBUM has noncanonical correction evidence")
		}
	}
	return nil
}

// albumSnapshot shares the strict raw membership scan, then checks ALBUM and
// source/output conditions independently of DATE values and choices.
// The caller holds s.mu.
func (s *Store) albumSnapshot(ctx context.Context, release int64) ([]Job, []ProviderDateMember, error) {
	return s.albumSnapshotUsing(s.db, ctx, release)
}

func (s *Store) albumSnapshotUsing(q albumReadQuery, ctx context.Context, release int64) ([]Job, []ProviderDateMember, error) {
	jobs, members, err := s.dateSnapshotUsing(q, ctx, release, false)
	if err != nil {
		return nil, nil, err
	}
	var title, artist []string
	approved := 0
	for i, j := range jobs {
		// Recheck that the member bytes still match the shared snapshot.
		var raw sql.NullString
		if err = q.QueryRowContext(ctx, "SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, j.ID).Scan(&raw); err != nil {
			return nil, nil, err
		}
		if !raw.Valid || fmt.Sprintf("%x", sha256.Sum256([]byte(raw.String))) != members[i].BodyHash {
			return nil, nil, fmt.Errorf("%s: saved member changed during profile validation", j.Source)
		}
		if err = albumBoundary(j); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", j.Source, err)
		}
		if j.Pending != nil || j.State == "held" || j.State == "queued" || j.State == "active" || j.State == "replaced" {
			return nil, nil, fmt.Errorf("%s: held, queued, processing, replaced or pending work must be resolved first", j.Source)
		}
		if j.Approved == nil {
			if j.State != "review" && j.State != "skipped" {
				return nil, nil, fmt.Errorf("%s: unsupported unapproved member state", j.Source)
			}
			if err = checkOwnedContext(ctx, s.output, j.Owned); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", j.Source, err)
			}
			continue
		}
		if j.State != "published" && j.State != "skipped" && j.State != "failed" {
			return nil, nil, fmt.Errorf("%s: unsupported approved member state", j.Source)
		}
		if _, err = providerDateIdentity(j); err != nil {
			return nil, nil, err
		}
		values := j.Approved.Tags["ALBUM"]
		if len(values) != 1 || values[0] != strings.TrimSpace(values[0]) || !text(values[0]) {
			return nil, nil, fmt.Errorf("%s: saved ALBUM is ambiguous or invalid", j.Source)
		}
		if approved == 0 {
			title, artist = slices.Clone(values), slices.Clone(j.Approved.Tags["ALBUMARTIST"])
		} else if !slices.Equal(title, values) {
			return nil, nil, errors.New("approved members disagree on saved ALBUM")
		}
		approved++
	}
	if approved == 0 {
		return nil, nil, errors.New("provider album refresh needs an approved member")
	}
	if err = releaseConflict(jobs); err != nil {
		return nil, nil, err
	}
	rows := s.correctionRowsContext(ctx, jobs, map[string][]string{"ALBUM": title, "ALBUMARTIST": artist}, true)
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		if row.Problem != "" {
			return nil, nil, fmt.Errorf("%s: %s", row.Job.Source, row.Problem)
		}
	}
	return jobs, members, nil
}

// albumNative distinguishes a genuinely absent title from malformed data.
// An absent or invalid response never authorizes the MusicBrainz application.
// The separate iTunes album fallback uses only an absent response as its basis.
func albumNative(body []byte, release string) (string, string, error) {
	if len(body) == 0 || len(body) > maxReleaseInspectionWireBytes || !utf8.Valid(body) || !json.Valid(body) || !validJSONUnicode(body) {
		return "", "", errors.New("MusicBrainz release response is invalid or exceeds the retained evidence limit")
	}
	if err := rejectRepeatedLayoutFields(body, "title"); err != nil {
		return "", "", err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return "", "", errors.New("MusicBrainz release response is not an object")
	}
	for k := range fields {
		if strings.EqualFold(k, "title") && k != "title" {
			return "", "", errors.New("MusicBrainz release title uses an ambiguous key")
		}
	}
	raw, exists := fields["title"]
	var title string
	if exists && string(raw) != "null" {
		if err := json.Unmarshal(raw, &title); err != nil {
			return "", "", errors.New("MusicBrainz release title is not text")
		}
	}
	absent := title == ""
	if !absent && (title != strings.TrimSpace(title) || !text(title)) {
		return "", "", errors.New("MusicBrainz release title is invalid")
	}
	if err := checkLayoutCollections(body); err != nil {
		return "", "", err
	}
	var r mbRelease
	if err := json.Unmarshal(body, &r); err != nil {
		return "", "", errors.New("MusicBrainz release response cannot be read")
	}
	// Validate the release ID and full layout even when no title was returned.
	// This placeholder is never retained or offered as provider evidence.
	if absent {
		r.Title = "missing title"
	}
	if _, err := r.fullLayout(release); err != nil {
		return "", "", err
	}
	if absent {
		return "", "absent", nil
	}
	return title, "observed", nil
}

// checkAlbumLayout compares the entire fresh inventory to every independently
// accepted edition, including the selected track's duration.
func checkAlbumLayout(body []byte, releaseID string, jobs []Job) (string, error) {
	title, status, err := albumNative(body, releaseID)
	if err != nil {
		return "", err
	}
	if status != "observed" {
		return "", errors.New("MusicBrainz release title is absent")
	}
	if err := matchAlbumLayout(body, releaseID, jobs); err != nil {
		return "", err
	}
	return title, nil
}

func matchAlbumLayout(body []byte, releaseID string, jobs []Job) error {
	var r mbRelease
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	if r.Title == "" {
		r.Title = "missing title"
	}
	layout, err := r.fullLayout(releaseID)
	if err != nil {
		return err
	}
	approved := 0
	for _, j := range jobs {
		if j.Approved == nil {
			continue
		}
		approved++
		a, err := providerDateIdentity(j)
		if err != nil {
			return err
		}
		old := a.Inspection.Preview.Layout
		if old.Release != layout.Release || old.Media != layout.Media || len(old.Positions) != len(layout.Positions) {
			return fmt.Errorf("%s: fresh edition layout differs from accepted identity", j.Source)
		}
		for _, p := range old.Positions {
			i := slices.IndexFunc(layout.Positions, func(q LayoutPosition) bool { return q.ReleaseTrack == p.ReleaseTrack })
			if i < 0 || layout.Positions[i].Recording != p.Recording || layout.Positions[i].Disc != p.Disc || layout.Positions[i].Track != p.Track || layout.Positions[i].Tracks != p.Tracks {
				return fmt.Errorf("%s: fresh edition inventory differs from accepted identity", j.Source)
			}
		}
		var millis int64
		for _, medium := range r.Media {
			for _, track := range medium.Tracks {
				if track.ID == a.Binding.ReleaseTrack && track.Length != nil {
					millis = *track.Length
				}
			}
		}
		if millis <= 0 || !durationWithin(millis, j.Duration, 3000) {
			return fmt.Errorf("%s: fresh release track duration differs from accepted identity", j.Source)
		}
	}
	if approved == 0 {
		return errors.New("provider album refresh needs an approved member")
	}
	return nil
}

func readAlbumAttempt(raw []byte, id int64) (ProviderAlbumAttempt, error) {
	var a ProviderAlbumAttempt
	bad := errors.New("unsupported or damaged saved MusicBrainz ALBUM request; it was preserved")
	if len(raw) == 0 || len(raw) > maxProviderAlbumBytes || !json.Valid(raw) || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(a), 0) != nil || readSavedMediumFormat(raw, []string{"Version", "Status", "Failure", "Release", "Title", "Response", "Members", "Order", "Epoch", "ConsentedAt", "ObservedAt"}, "", &a) != nil {
		return a, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || validateDateMemberFields(fields, "Members") != nil || id < 1 || a.Version != 1 || !mbid.MatchString(a.Release) || !validDateMembers(a.Members) || !albumOrderValid(a.Order) || a.ConsentedAt.IsZero() || len(a.Response) > maxReleaseInspectionWireBytes || len(a.Failure) > 2000 {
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
	case "absent", "observed":
		title, status, err := albumNative(a.Response, a.Release)
		if err != nil || status != a.Status || title != a.Title || a.Failure != "" || a.ObservedAt.Before(a.ConsentedAt) {
			return a, bad
		}
	default:
		return a, bad
	}
	a.Number = id
	return a, nil
}

func (s *Store) loadAlbumAttempts(release int64) ([]ProviderAlbumAttempt, int, error) {
	return s.loadAlbumAttemptsUsing(s.db, release)
}

func (s *Store) loadAlbumAttemptsUsing(q albumReadQuery, release int64) ([]ProviderAlbumAttempt, int, error) {
	rows, err := q.Query("SELECT id,CASE WHEN octet_length(body) <= ? THEN body END FROM release_album_observations WHERE release=? ORDER BY id LIMIT ?", maxProviderAlbumBytes, release, maxLayoutMembers+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var attempts []ProviderAlbumAttempt
	total := 0
	for rows.Next() {
		var id int64
		var body sql.NullString
		if err = rows.Scan(&id, &body); err != nil {
			return nil, 0, err
		}
		if !body.Valid || len(attempts) >= maxLayoutMembers {
			return nil, 0, errors.New("MusicBrainz ALBUM request history exceeds capacity; it was preserved")
		}
		total += len(body.String)
		if total > maxProviderAlbumBytes {
			return nil, 0, errors.New("MusicBrainz ALBUM request history exceeds capacity; it was preserved")
		}
		a, err := readAlbumAttempt([]byte(body.String), id)
		if err != nil {
			return nil, 0, err
		}
		attempts = append(attempts, a)
	}
	return attempts, total, rows.Err()
}

func albumAttemptBytes(a ProviderAlbumAttempt) ([]byte, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	if len(b) > maxProviderAlbumBytes {
		return nil, errors.New("MusicBrainz ALBUM request exceeds capacity")
	}
	return b, nil
}

func (s *Store) ObserveProviderAlbum(ctx context.Context, release int64, token string, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz request consent is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s.mu.Lock()
	jobs, members, err := s.albumSnapshot(ctx, release)
	if err == nil {
		err = s.checkAlbumPriority()
	}
	if err == nil && token != albumSnapshotToken(release, members, s.settings) {
		err = errors.New("release members or source priority changed; reload before requesting")
	}
	if err == nil && s.albumRequests[release] != 0 {
		err = errors.New("a MusicBrainz ALBUM request is already in progress")
	}
	var attempts []ProviderAlbumAttempt
	var total int
	if err == nil {
		attempts, total, err = s.loadAlbumAttempts(release)
	}
	if err == nil && len(attempts) >= maxLayoutMembers {
		err = errors.New("MusicBrainz ALBUM request history is full")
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
	a := ProviderAlbumAttempt{Version: 1, Status: "pending", Release: releaseID, Response: []byte{}, Members: members, Order: slices.Clone(s.settings.Priority), Epoch: s.settings.PriorityEpoch, ConsentedAt: time.Now().UTC()}
	// Reserve for a maximum native response, title, error and timestamp before dispatch.
	worst := a
	worst.Response = make([]byte, maxReleaseInspectionWireBytes)
	worst.Title = strings.Repeat("\x00", 1024)
	worst.Failure = strings.Repeat("\x00", 2000)
	worst.ObservedAt = time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
	reserve, err := albumAttemptBytes(worst)
	if err == nil && total+len(reserve) > maxProviderAlbumBytes {
		err = errors.New("MusicBrainz ALBUM request history cannot retain another bounded response")
	}
	var b []byte
	if err == nil {
		b, err = albumAttemptBytes(a)
	}
	var result sql.Result
	if err == nil {
		result, err = s.db.Exec("INSERT INTO release_album_observations(release,body) VALUES(?,?)", release, string(b))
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
	s.albumRequests[release] = a.Number
	s.mu.Unlock()

	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.albumRequests[release] != a.Number {
			return errors.New("MusicBrainz ALBUM request was superseded")
		}
		current, _, err := s.loadAlbumAttempts(release)
		if err != nil {
			return err
		}
		if len(current) == 0 || !reflect.DeepEqual(current[len(current)-1], a) {
			return errors.New("MusicBrainz ALBUM request changed or was superseded")
		}
		_, now, err := s.albumSnapshot(ctx, release)
		if err != nil {
			return err
		}
		if err := s.checkAlbumPriority(); err != nil {
			return err
		}
		if !reflect.DeepEqual(now, a.Members) || !slices.Equal(s.settings.Priority, a.Order) || s.settings.PriorityEpoch != a.Epoch {
			return errors.New("release members or source priority changed during the request")
		}
		return ctx.Err()
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, artistRefreshRequestKey{}, true)
	var body []byte
	requestErr := check()
	if requestErr == nil {
		var done func()
		done, requestErr = s.metadataJob(ctx)
		if requestErr == nil {
			_, _, body, requestErr = s.MusicBrainz.releaseLayoutResponseBounded(ctx, releaseID, maxReleaseInspectionWireBytes)
			done()
		}
	}
	status, title := "", ""
	if len(body) > 0 {
		var parseErr error
		title, status, parseErr = albumNative(body, releaseID)
		if parseErr != nil {
			requestErr = parseErr
		} else if status == "absent" {
			requestErr = matchAlbumLayout(body, releaseID, jobs)
		} else if requestErr == nil {
			title, requestErr = checkAlbumLayout(body, releaseID, jobs)
		}
	}
	if requestErr == nil {
		requestErr = check()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if s.albumRequests[release] == a.Number {
			delete(s.albumRequests, release)
		}
	}()
	current, _, err := s.loadAlbumAttempts(release)
	if err != nil {
		return err
	}
	if len(current) == 0 || !reflect.DeepEqual(current[len(current)-1], a) || s.albumRequests[release] != a.Number {
		return errors.New("MusicBrainz ALBUM request changed or was superseded; its result was not saved")
	}
	if requestErr == nil {
		_, now, e := s.albumSnapshot(ctx, release)
		if e != nil {
			requestErr = e
		} else if e = s.checkAlbumPriority(); e != nil {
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
		requestErr = errors.New("system time changed during the MusicBrainz request")
		a.ObservedAt = a.ConsentedAt
	}
	a.Response = slices.Clone(body)
	if a.Response == nil {
		a.Response = []byte{}
	}
	if requestErr != nil {
		message := requestErr.Error()
		if len(message) > 2000 || !utf8.ValidString(message) {
			message = "MusicBrainz request failed; earlier evidence was preserved"
		}
		a.Status, a.Failure, a.Title = "failed", message, ""
	} else {
		a.Status, a.Title = status, title
	}
	b, err = albumAttemptBytes(a)
	if err == nil {
		var result sql.Result
		result, err = s.db.Exec("UPDATE release_album_observations SET body=? WHERE id=? AND release=? AND body=?", string(b), a.Number, release, string(mustAlbumAttemptBytes(current[len(current)-1])))
		if err == nil {
			var n int64
			n, err = result.RowsAffected()
			if err == nil && n != 1 {
				err = errors.New("MusicBrainz ALBUM request changed before its outcome could be saved")
			}
		}
	}
	if err != nil {
		return errors.Join(ErrProviderAlbumOutcomeNotSaved, err)
	}
	return requestErr
}

func mustAlbumAttemptBytes(a ProviderAlbumAttempt) []byte {
	b, _ := albumAttemptBytes(a)
	return b
}
