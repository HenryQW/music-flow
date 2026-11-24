package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// This record is separate from correction previews and does not authorize any
// metadata, identity or processing decision.
const (
	maxProviderDateRecordBytes = 1 << 20
	maxProviderDateHistory     = maxLayoutMembers
)

// ErrProviderDateOutcomeNotSaved means the reserved request still needs attention.
var ErrProviderDateOutcomeNotSaved = errors.New("The MusicBrainz request outcome could not be saved. Its pending record remains. Reload to review saved evidence and resolve the storage error before retrying.")

type ProviderDateMember struct {
	ID                           int64
	Revision                     int
	Approved                     bool
	Source, SourceHash, BodyHash string
}

type ProviderDateEvidence struct {
	Generation                         int64
	Release, Date, Precision, Response string
	Members                            []ProviderDateMember
	ConsentedAt, ObservedAt            time.Time
}

type ProviderDateAttempt struct {
	Version         int
	Generation      int64
	Status, Failure string
	Members         []ProviderDateMember
	ConsentedAt     time.Time
	Observation     *ProviderDateEvidence  `json:",omitempty"`
	History         []ProviderDateEvidence `json:",omitzero"`
}

type ProviderDatePage struct {
	Release           int64
	Members           []ProviderDateMember
	Token             string
	Attempt           *ProviderDateAttempt
	Interrupted       bool
	MembershipUnknown bool
}

func dateMembersToken(release int64, members []ProviderDateMember) string {
	b, _ := json.Marshal(struct {
		Release int64
		Members []ProviderDateMember
	}{release, members})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func validDateMembers(members []ProviderDateMember) bool {
	if len(members) == 0 || len(members) > maxLayoutMembers {
		return false
	}
	var last int64
	for _, m := range members {
		if m.ID <= last || m.Revision < 1 || m.Source == "" || len(m.Source) > 4096 || len(m.SourceHash) != 64 || len(m.BodyHash) != 64 {
			return false
		}
		if _, err := hex.DecodeString(m.SourceHash); err != nil {
			return false
		}
		if _, err := hex.DecodeString(m.BodyHash); err != nil {
			return false
		}
		last = m.ID
	}
	return true
}

// loadProviderDate refuses unsupported saved evidence before any rewrite.
// Missing and explicit null are distinct; duplicate and unknown fields are not
// allowed to disappear through typed decoding.
func (s *Store) loadProviderDate(release int64) (*ProviderDateAttempt, error) {
	var body sql.NullString
	err := s.db.QueryRow("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_date_observations WHERE release=?", maxProviderDateRecordBytes, release).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	bad := errors.New("unsupported or damaged saved MusicBrainz date evidence; no request was saved")
	if !body.Valid || !json.Valid([]byte(body.String)) || !validJSONUnicode([]byte(body.String)) {
		return nil, bad
	}
	raw := []byte(body.String)
	if checkEditionRawEvidence(raw, reflect.TypeOf(ProviderDateAttempt{}), 0) != nil {
		return nil, bad
	}
	var a ProviderDateAttempt
	if readSavedMediumFormat(raw, []string{"Version", "Generation", "Status", "Failure", "Members", "ConsentedAt"}, "", &a) != nil {
		return nil, bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, bad
	}
	for k, v := range fields {
		if (strings.EqualFold(k, "Observation") || strings.EqualFold(k, "History")) && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return nil, bad
		}
	}
	if a.Version != 1 || a.Generation < 1 || a.ConsentedAt.IsZero() || !validDateMembers(a.Members) || len(a.Failure) > 4096 {
		return nil, bad
	}
	if a.Status != "pending" && a.Status != "observed" && a.Status != "failed" {
		return nil, bad
	}
	if (a.Status == "failed") != (a.Failure != "") {
		return nil, bad
	}
	if err := validateDateMemberFields(fields, "Members"); err != nil {
		return nil, bad
	}
	if a.Observation != nil {
		var obsRaw json.RawMessage
		for k, v := range fields {
			if strings.EqualFold(k, "Observation") {
				obsRaw = v
			}
		}
		if validateProviderDateEvidence(obsRaw, *a.Observation, a.Generation) != nil {
			return nil, bad
		}
	}
	var historyRaw []json.RawMessage
	for k, v := range fields {
		if strings.EqualFold(k, "History") {
			if json.Unmarshal(v, &historyRaw) != nil || historyRaw == nil || len(historyRaw) > maxProviderDateHistory {
				return nil, bad
			}
		}
	}
	if len(historyRaw) != len(a.History) || len(a.History) > 0 && a.Observation == nil {
		return nil, bad
	}
	var previous int64
	for i, evidence := range a.History {
		if evidence.Generation <= previous || evidence.Generation >= a.Observation.Generation || validateProviderDateEvidence(historyRaw[i], evidence, a.Generation) != nil {
			return nil, bad
		}
		previous = evidence.Generation
	}
	if a.Status == "observed" && (a.Observation == nil || a.Observation.Generation != a.Generation || !reflect.DeepEqual(a.Observation.Members, a.Members) || !a.Observation.ConsentedAt.Equal(a.ConsentedAt)) {
		return nil, bad
	}
	if a.Status != "observed" && a.Observation != nil && a.Observation.Generation >= a.Generation {
		return nil, bad
	}
	return &a, nil
}

func validateProviderDateEvidence(raw json.RawMessage, o ProviderDateEvidence, generation int64) error {
	bad := errors.New("unsupported saved MusicBrainz date observation")
	var checked ProviderDateEvidence
	if readSavedMediumFormat(raw, []string{"Generation", "Release", "Date", "Precision", "Response", "Members", "ConsentedAt", "ObservedAt"}, "", &checked) != nil {
		return bad
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || validateDateMemberFields(fields, "Members") != nil || o.Generation < 1 || o.Generation > generation || !mbid.MatchString(o.Release) || !validDateMembers(o.Members) || o.ConsentedAt.IsZero() || o.ObservedAt.Before(o.ConsentedAt) || len(o.Response) == 0 || len(o.Response) > maxReleaseInspectionWireBytes {
		return bad
	}
	parsed, err := parseReleaseDate([]byte(o.Response))
	if err != nil || parsed.Status != "supplied" || parsed.Precision != o.Precision || len(parsed.Fields) != 1 {
		return bad
	}
	var value string
	if json.Unmarshal([]byte(parsed.Fields[0].Value), &value) != nil || value != o.Date {
		return bad
	}
	var r mbRelease
	if checkLayoutCollections([]byte(o.Response)) != nil || json.Unmarshal([]byte(o.Response), &r) != nil {
		return bad
	}
	if _, err = r.fullLayout(o.Release); err != nil {
		return bad
	}
	return nil
}

func validateDateMemberFields(fields map[string]json.RawMessage, name string) error {
	var raw json.RawMessage
	for k, v := range fields {
		if strings.EqualFold(k, name) {
			raw = v
		}
	}
	var members []json.RawMessage
	if json.Unmarshal(raw, &members) != nil || len(members) == 0 || len(members) > maxLayoutMembers {
		return errors.New("invalid members")
	}
	for _, m := range members {
		var checked ProviderDateMember
		if readSavedMediumFormat(m, []string{"ID", "Revision", "Approved", "Source", "SourceHash", "BodyHash"}, "", &checked) != nil {
			return errors.New("invalid member")
		}
	}
	return nil
}

// reserveProviderDateCapacity refuses a request unless its largest supported
// native response and the previous success can fit in the existing record.
// JSON can encode each response byte as six bytes (for example, "\\u0000").
func reserveProviderDateCapacity(a *ProviderDateAttempt) error {
	capacity := errors.New("MusicBrainz date evidence capacity reached; no request was sent. Preserve the saved evidence and arrange additional durable capacity before retrying")
	projected := *a
	projected.History = slices.Clone(a.History)
	if a.Observation != nil {
		if len(projected.History) >= maxProviderDateHistory {
			return capacity
		}
		projected.History = append(projected.History, *a.Observation)
	}
	latest := time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
	projected.Status = "observed"
	projected.Failure = ""
	projected.Observation = &ProviderDateEvidence{
		Generation: a.Generation, Release: strings.Repeat("f", 36), Date: "2000-01-01", Precision: "month",
		Response: strings.Repeat("\x00", maxReleaseInspectionWireBytes), Members: a.Members,
		ConsentedAt: a.ConsentedAt, ObservedAt: latest,
	}
	b, err := json.Marshal(&projected)
	if err != nil {
		return err
	}
	if len(b) > maxProviderDateRecordBytes {
		return capacity
	}
	return nil
}

func (s *Store) saveProviderDate(release int64, a *ProviderDateAttempt) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if len(b) > maxProviderDateRecordBytes {
		return errors.New("MusicBrainz date evidence exceeds the saved record limit")
	}
	_, err = s.db.Exec("INSERT INTO release_date_observations(release,body) VALUES(?,?) ON CONFLICT(release) DO UPDATE SET body=excluded.body", release, string(b))
	return err
}

// dateSnapshot finds explicit membership from every saved job. It checks the
// membership key before decoding so duplicate keys cannot hide a member.
// The caller holds s.mu.
func (s *Store) dateSnapshot(ctx context.Context, release int64, files bool) ([]Job, []ProviderDateMember, error) {
	return s.dateSnapshotUsing(s.db, ctx, release, files)
}

func (s *Store) dateSnapshotUsing(q albumReadQuery, ctx context.Context, release int64, files bool) ([]Job, []ProviderDateMember, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	rows, err := q.QueryContext(ctx, "SELECT j.id,j.source,CASE WHEN length(CAST(j.body AS BLOB)) <= ? THEN j.body END,h.body_hash,h.cause FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id ORDER BY j.id", MaxInitialRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	var jobs []Job
	var members []ProviderDateMember
	for rows.Next() {
		var id int64
		var source string
		var raw, hold, cause sql.NullString
		if err = rows.Scan(&id, &source, &raw, &hold, &cause); err != nil {
			break
		}
		if !raw.Valid || !validJSONUnicode([]byte(raw.String)) || rejectRepeatedLayoutFields([]byte(raw.String), "ID", "Source", "Release") != nil {
			err = errors.New("cannot safely read release membership from saved jobs")
			break
		}
		var top map[string]json.RawMessage
		if json.Unmarshal([]byte(raw.String), &top) != nil {
			err = errors.New("cannot read saved membership")
			break
		}
		for key, value := range top {
			if !strings.EqualFold(key, "Release") {
				continue
			}
			var m Membership
			if checkEditionRawEvidence(value, reflect.TypeOf(Membership{}), 0) != nil || readSavedMediumFormat(value, []string{"ID", "Note", "At"}, "", &m) != nil || m.ID < 1 || strings.TrimSpace(m.Note) == "" || m.At.IsZero() {
				err = errors.New("cannot safely read saved membership")
				break
			}
		}
		if err != nil {
			break
		}
		var j Job
		if err = unmarshalJob([]byte(raw.String), &j); err != nil {
			j, err = readHeldProfileDiagnostic(id, source, raw.String, hold, cause, err)
			if err != nil {
				break
			}
		}
		if j.ID != id || j.Source != source {
			err = errors.New("saved job key does not match its membership evidence")
			break
		}
		if j.Release == nil || j.Release.ID != release {
			continue
		}
		if err = checkSavedProfile([]byte(raw.String), j); err != nil {
			break
		}
		if hold.Valid {
			err = errors.New("a release member has a saved evidence hold")
			break
		}
		jobs = append(jobs, j)
		members = append(members, ProviderDateMember{ID: id, Revision: j.Revision, Approved: j.Approved != nil, Source: j.Source, SourceHash: j.SourceHash, BodyHash: fmt.Sprintf("%x", sha256.Sum256([]byte(raw.String)))})
		if len(jobs) > maxLayoutMembers {
			err = errors.New("release has more than 100 members")
			break
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	if len(jobs) == 0 {
		return nil, nil, ErrReleaseNoMembers
	}
	if !validDateMembers(members) {
		return nil, nil, errors.New("release member evidence is incomplete")
	}
	if err = s.dateCorrectionRawContextUsing(q, ctx, jobs); err != nil {
		return nil, nil, err
	}
	if !files {
		return jobs, members, nil
	}
	if err = checkReviewedDateMembers(jobs); err != nil {
		return nil, nil, err
	}
	var prior []string
	approved := 0
	for _, j := range jobs {
		if j.Approved == nil {
			continue
		}
		if _, err = providerDateIdentity(j); err != nil {
			return nil, nil, err
		}
		if j.State != "published" && j.State != "skipped" && j.State != "failed" {
			return nil, nil, fmt.Errorf("%s: its state does not allow a provider observation", j.Source)
		}
		dates := j.Approved.Tags["DATE"]
		if len(dates) > 1 || len(dates) == 1 && validateFirstDate(dates[0], "saved edition date") != nil {
			return nil, nil, fmt.Errorf("%s: saved DATE is ambiguous or invalid", j.Source)
		}
		if approved == 0 {
			prior = slices.Clone(j.Approved.Tags["DATE"])
		} else if !reflect.DeepEqual(prior, j.Approved.Tags["DATE"]) {
			return nil, nil, errors.New("approved members disagree on saved DATE")
		}
		approved++
	}
	if approved == 0 {
		return nil, nil, errors.New("provider date needs an approved member")
	}
	if err = releaseConflict(jobs); err != nil {
		return nil, nil, err
	}
	corrections := s.correctionRowsContext(ctx, jobs, map[string][]string{"DATE": prior}, true)
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	for _, r := range corrections {
		if r.Problem != "" {
			return nil, nil, fmt.Errorf("%s: %s", r.Job.Source, r.Problem)
		}
	}
	return jobs, members, nil
}

// ProviderDateReleases lists releases with retained requests, including those
// whose last member has left. Each record is validated when opened.
func (s *Store) ProviderDateReleases() ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT release FROM release_date_observations ORDER BY release")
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
			return nil, errors.New("invalid saved MusicBrainz date release")
		}
		releases = append(releases, id)
	}
	return releases, rows.Err()
}

// ProviderDate returns the saved observation and current explicit membership.
func (s *Store) ProviderDate(release int64) (ProviderDatePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := ProviderDatePage{Release: release}
	var err error
	p.Attempt, err = s.loadProviderDate(release)
	if err != nil {
		return p, err
	}
	_, members, scanErr := s.dateSnapshot(context.Background(), release, false)
	if scanErr != nil && !errors.Is(scanErr, ErrReleaseNoMembers) {
		if p.Attempt == nil {
			return p, scanErr
		}
		p.MembershipUnknown = true
	} else if len(members) == 0 {
		if p.Attempt == nil {
			return p, ErrReleaseNoMembers
		}
	} else {
		p.Members, p.Token = members, dateMembersToken(release, members)
	}
	p.Interrupted = p.Attempt != nil && p.Attempt.Status == "pending" && s.dateRequests[release] != p.Attempt.Generation
	return p, nil
}

// ObserveProviderDate reserves one new generation after explicit consent. Each
// provider dispatch and final save rechecks the complete member and file state.
func (s *Store) ObserveProviderDate(ctx context.Context, release int64, token string, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz request consent is required")
	}
	// Bound admission, every retry check, and the final exact file check. A
	// single filesystem read or a wait for the store lock can still block.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s.mu.Lock()
	jobs, members, err := s.dateSnapshot(ctx, release, true)
	if err == nil && token != dateMembersToken(release, members) {
		err = errors.New("release members changed; reload before requesting")
	}
	var a *ProviderDateAttempt
	if err == nil {
		a, err = s.loadProviderDate(release)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		s.mu.Unlock()
		return err
	}
	var generation int64 = 1
	var prior *ProviderDateEvidence
	var history []ProviderDateEvidence
	if a != nil {
		if a.Generation == int64(^uint64(0)>>1) {
			s.mu.Unlock()
			return errors.New("MusicBrainz request generation is exhausted")
		}
		generation, prior, history = a.Generation+1, a.Observation, a.History
	}
	a = &ProviderDateAttempt{Version: 1, Generation: generation, Status: "pending", Members: members, ConsentedAt: time.Now().UTC(), Observation: prior, History: history}
	if err = reserveProviderDateCapacity(a); err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.mu.Unlock()
		return errors.Join(err, ctx.Err())
	}
	if err = s.saveProviderDate(release, a); err != nil {
		s.mu.Unlock()
		return errors.Join(err, ctx.Err())
	}
	if s.dateRequests == nil {
		s.dateRequests = make(map[int64]int64)
	}
	s.dateRequests[release] = generation
	s.mu.Unlock()

	check := func(ctx context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, err := s.loadProviderDate(release)
		if err != nil {
			return err
		}
		if current == nil || current.Generation != generation || current.Status != "pending" || s.dateRequests[release] != generation {
			return errors.New("MusicBrainz request was superseded")
		}
		_, now, err := s.dateSnapshot(ctx, release, true)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(now, members) {
			return errors.New("release members or saved evidence changed during the request")
		}
		return nil
	}
	capture, requestErr := s.requestProviderDate(ctx, jobs, true, check)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if s.dateRequests[release] == generation {
			delete(s.dateRequests, release)
		}
	}()
	current, err := s.loadProviderDate(release)
	if err != nil {
		return errors.Join(err, ctx.Err())
	}
	if current == nil || current.Generation != generation || current.Status != "pending" || s.dateRequests[release] != generation {
		return errors.Join(errors.New("MusicBrainz request was superseded; its result was not saved"), ctx.Err())
	}
	if requestErr == nil {
		_, now, e := s.dateSnapshot(ctx, release, true)
		if e != nil {
			requestErr = e
		} else if !reflect.DeepEqual(now, members) {
			requestErr = errors.New("release members or saved evidence changed during the request")
		}
	}
	observedAt := time.Now().UTC()
	if requestErr == nil {
		requestErr = ctx.Err()
	}
	if requestErr == nil && observedAt.Before(current.ConsentedAt) {
		requestErr = errors.New("system time changed during the MusicBrainz request")
	}
	if requestErr != nil {
		message := requestErr.Error()
		if len(message) > 4096 {
			message = "MusicBrainz request failed; saved evidence is unchanged"
		}
		current.Status, current.Failure = "failed", message
	} else {
		current.Status, current.Failure = "observed", ""
		if current.Observation != nil {
			current.History = append(current.History, *current.Observation)
		}
		current.Observation = &ProviderDateEvidence{Generation: generation, Date: capture.Date, Precision: capture.Precision, Response: string(capture.Response), Members: members, ConsentedAt: current.ConsentedAt, ObservedAt: observedAt}
		// An unapproved member can be first in the snapshot.
		for _, j := range jobs {
			if j.Approved != nil {
				current.Observation.Release = j.AcceptedRecordingIdentity.Binding.Release
				break
			}
		}
	}
	if err = s.saveProviderDate(release, current); err != nil {
		return errors.Join(ErrProviderDateOutcomeNotSaved, err, ctx.Err())
	}
	if requestErr != nil {
		return errors.Join(requestErr, ctx.Err())
	}
	return nil
}
