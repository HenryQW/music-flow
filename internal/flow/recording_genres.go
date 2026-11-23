package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

const maxRecordingGenreWireBytes = 32 << 10

// RecordingGenres is a separately consented observation, never a field decision.
// Preview retains the last nonempty success across an empty or failed retry.
type RecordingGenres struct {
	Source, SourceHash, Selection, Authority, Recording string
	Number, RequestRevision                             int
	Status, Failure                                     string
	AttemptedAt                                         time.Time
	Empty                                               *RecordingGenreResult `json:",omitempty"`
	Preview                                             *RecordingGenreResult `json:",omitempty"`
}

type RecordingGenreResult struct {
	Attempt, RequestRevision int
	ConsentedAt, At          time.Time
	Genres                   []RecordingGenre
	Response                 []byte
}

type RecordingGenre struct{ ID, Name string }

type recordingGenreEvidenceError struct{}

func (*recordingGenreEvidenceError) Error() string {
	return "unsupported saved recording genre observation"
}
func (*recordingGenreEvidenceError) Is(target error) bool { return target == ErrEditionUnsupported }

func (g *RecordingGenre) UnmarshalJSON(raw []byte) error {
	type plain RecordingGenre
	if readSavedMediumFormat(raw, []string{"ID", "Name"}, "", (*plain)(g)) != nil {
		return &recordingGenreEvidenceError{}
	}
	return nil
}

func (r *RecordingGenreResult) UnmarshalJSON(raw []byte) error {
	type plain RecordingGenreResult
	if !validJSONUnicode(raw) || readSavedMediumFormat(raw, []string{"Attempt", "RequestRevision", "ConsentedAt", "At", "Genres", "Response"}, "", (*plain)(r)) != nil {
		return &recordingGenreEvidenceError{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &recordingGenreEvidenceError{}
	}
	encoded, err := json.Marshal(r.Response)
	if err != nil {
		return &recordingGenreEvidenceError{}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Response") && !bytes.Equal(bytes.TrimSpace(value), encoded) {
			return &recordingGenreEvidenceError{}
		}
	}
	return nil
}

func (o *RecordingGenres) UnmarshalJSON(raw []byte) error {
	type plain RecordingGenres
	fields := []string{"Source", "SourceHash", "Selection", "Authority", "Recording", "Number", "RequestRevision", "Status", "Failure", "AttemptedAt"}
	all := append(append([]string{}, fields...), "Empty", "Preview")
	if !validJSONUnicode(raw) || rejectRepeatedLayoutFields(raw, all...) != nil || readSavedMediumFormat(raw, fields, "", (*plain)(o)) != nil {
		return &recordingGenreEvidenceError{}
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return &recordingGenreEvidenceError{}
	}
	for key, value := range values {
		if (strings.EqualFold(key, "Empty") || strings.EqualFold(key, "Preview")) && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return &recordingGenreEvidenceError{}
		}
	}
	if o.Source == "" || o.SourceHash == "" || len(o.Selection) != 64 || len(o.Authority) != 64 || !mbid.MatchString(o.Recording) || o.Number < 1 || o.RequestRevision < 1 || o.AttemptedAt.IsZero() {
		return &recordingGenreEvidenceError{}
	}
	for _, r := range []*RecordingGenreResult{o.Empty, o.Preview} {
		if r == nil {
			continue
		}
		genres, err := readRecordingGenres(r.Response, o.Recording)
		if err != nil || !reflect.DeepEqual(genres, r.Genres) || r.Attempt < 1 || r.Attempt > o.Number || r.RequestRevision < 1 || r.RequestRevision > o.RequestRevision || r.ConsentedAt.IsZero() || r.At.IsZero() || r.At.Before(r.ConsentedAt) {
			return &recordingGenreEvidenceError{}
		}
		if r.Attempt == o.Number && (r.RequestRevision != o.RequestRevision || !r.ConsentedAt.Equal(o.AttemptedAt)) {
			return &recordingGenreEvidenceError{}
		}
	}
	if o.Preview != nil && len(o.Preview.Genres) == 0 || o.Empty != nil && len(o.Empty.Genres) != 0 {
		return &recordingGenreEvidenceError{}
	}
	switch o.Status {
	case "incomplete":
		if o.Failure != "" || o.Empty != nil || o.Preview != nil && o.Preview.Attempt >= o.Number {
			return &recordingGenreEvidenceError{}
		}
	case "failed":
		if o.Failure == "" || len(o.Failure) > 1000 || !text(o.Failure) || o.Empty != nil || o.Preview != nil && o.Preview.Attempt >= o.Number {
			return &recordingGenreEvidenceError{}
		}
	case "empty":
		if o.Failure != "" || o.Empty == nil || o.Empty.Attempt != o.Number || o.Preview != nil && o.Preview.Attempt >= o.Number {
			return &recordingGenreEvidenceError{}
		}
	case "observed":
		if o.Failure != "" || o.Empty != nil || o.Preview == nil || o.Preview.Attempt != o.Number {
			return &recordingGenreEvidenceError{}
		}
	default:
		return &recordingGenreEvidenceError{}
	}
	return nil
}

func checkRecordingGenreSelection(p RecordingObservation) error {
	o := p.GenreObservation
	if o == nil {
		return nil
	}
	if p.IdentityDraft == nil || o.Source != p.Source || o.SourceHash != p.SourceHash || o.Selection != p.token() || o.Recording != p.Result.ID || o.RequestRevision < p.Revision {
		return &recordingGenreEvidenceError{}
	}
	a := AcceptedRecordingIdentity{RecordingIdentityDraft: *p.IdentityDraft, Result: p.Result, Revision: p.Revision, Inspection: p.Inspection}
	if a.Binding.Source != p.Source || a.Binding.SourceHash != p.SourceHash || a.Binding.Recording != p.Result.ID || a.Reference() != o.Authority {
		return &recordingGenreEvidenceError{}
	}
	// Validate the retained identity without assuming that a hash grants consent.
	// The saved binding supplies the positions only for this self-consistency check.
	b := a.Binding
	m := Metadata{Tags: map[string][]string{
		"DISCNUMBER":  {fmt.Sprintf("%d/%d", b.Disc, b.Media)},
		"TRACKNUMBER": {fmt.Sprintf("%d/%d", b.Track, b.Tracks)},
	}}
	if a.checkMetadata(m) != nil {
		return &recordingGenreEvidenceError{}
	}
	return nil
}

// A separately saved draft can belong to first approval or an explicitly
// different current-source identity. An earlier approval alone grants nothing.
func (j Job) recordingGenreIdentity() (*AcceptedRecordingIdentity, error) {
	if !j.CanLookup() || j.RecordingIdentityDraft() == nil {
		return nil, errors.New("recording genre observation needs a separately saved current-source recording identity draft in Review with no pending work")
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	return j.prospectiveRecordingIdentity(m)
}

func (j Job) RecordingGenreToken() string {
	a, err := j.recordingGenreIdentity()
	if err != nil {
		return ""
	}
	n := 0
	if p := j.RecordingObservation(); p != nil && p.GenreObservation != nil {
		n = p.GenreObservation.Number
	}
	return fmt.Sprintf("%s:%d", a.Reference(), n)
}

// readRecordingGenres keeps provider spelling and order without assigning a genre.
func readRecordingGenres(body []byte, recording string) ([]RecordingGenre, error) {
	bad := errors.New("MusicBrainz returned unsupported or ambiguous recording genres")
	if len(body) > maxRecordingGenreWireBytes || !utf8.Valid(body) || !validJSONUnicode(body) || rejectRepeatedLayoutFields(body, "id", "genres") != nil {
		return nil, bad
	}
	var root struct {
		ID     string
		Genres json.RawMessage
	}
	if json.Unmarshal(body, &root) != nil || root.ID != recording {
		return nil, bad
	}
	genres := []RecordingGenre{}
	_, err := layoutArray(root.Genres, 128, "recording genres", func(raw json.RawMessage) error {
		if rejectRepeatedLayoutFields(raw, "id", "name") != nil {
			return bad
		}
		var g RecordingGenre
		// Provider objects can include other native fields, which remain in Response.
		var native struct{ ID, Name string }
		if json.Unmarshal(raw, &native) != nil || !mbid.MatchString(native.ID) || len(native.Name) > 512 || strings.TrimSpace(native.Name) == "" || !text(native.Name) {
			return bad
		}
		g.ID, g.Name = native.ID, native.Name
		genres = append(genres, g)
		return nil
	})
	if err != nil {
		return nil, bad
	}
	return genres, nil
}

func (s *Store) ObserveRecordingGenres(ctx context.Context, id int64, rev int, token string, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz recording genre observation consent is required")
	}
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && (j.Revision != rev || token == "" || token != j.RecordingGenreToken()) {
		err = errors.New("recording identity or genre attempt changed; reload before requesting")
	}
	if err == nil && j.InitialReview != nil {
		err = errors.New("a complete initial review is saved; retain it before requesting recording genres")
	}
	var authority *AcceptedRecordingIdentity
	if err == nil {
		authority, err = j.recordingGenreIdentity()
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	if err == nil {
		err = s.recordingIdentityRelease(j, authority.Binding)
	}
	if err == nil {
		err = checkRecordingRelationshipSize(j)
	}
	if err == nil {
		p := j.RecordingSearch.Selected
		n := 1
		var prior *RecordingGenreResult
		if p.GenreObservation != nil {
			if p.GenreObservation.Number == int(^uint(0)>>1) {
				err = errors.New("genre observation generation is invalid")
			} else {
				n = p.GenreObservation.Number + 1
				prior = p.GenreObservation.Preview
			}
		}
		if err == nil {
			p.GenreObservation = &RecordingGenres{Source: j.Source, SourceHash: j.SourceHash, Selection: p.token(), Authority: authority.Reference(), Recording: authority.Binding.Recording, Number: n, RequestRevision: rev, Status: "incomplete", AttemptedAt: time.Now().UTC(), Preview: prior}
			j.decision = "MusicBrainz recording genre observation started; no identity, field or processing permission granted."
			probe := j
			search := *j.RecordingSearch
			selected := *search.Selected
			attempt := *selected.GenreObservation
			attempt.Status, attempt.Failure = "failed", strings.Repeat("x", 6000)
			selected.GenreObservation, search.Selected = &attempt, &selected
			probe.RecordingSearch = &search
			probe.Revision++
			err = checkRecordingRelationshipSize(probe)
			if err == nil {
				err = checkRecordingRelationshipSize(j)
			}
			if err == nil {
				err = s.save(&j)
			}
		}
	}
	var raw string
	if err == nil {
		err = s.db.QueryRow("SELECT body FROM jobs WHERE id=? AND length(CAST(body AS BLOB))<=?", id, MaxInitialRecordBytes).Scan(&raw)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	checkLocked := func() (Job, error) {
		current, e := s.current(id, j)
		if e != nil {
			return current, e
		}
		var now string
		if e = s.db.QueryRow("SELECT body FROM jobs WHERE id=? AND length(CAST(body AS BLOB))<=?", id, MaxInitialRecordBytes).Scan(&now); e != nil {
			return current, e
		}
		if now != raw {
			return current, errors.New("saved review evidence changed; genre result discarded")
		}
		a, e := current.recordingGenreIdentity()
		if e == nil && a.Reference() != authority.Reference() {
			e = errors.New("recording identity changed; genre result discarded")
		}
		if e == nil {
			e = s.checkTitleSource(current)
		}
		if e == nil {
			e = checkOwned(s.output, current.Owned)
		}
		if e == nil {
			e = s.recordingIdentityRelease(current, a.Binding)
		}
		if e == nil {
			e = checkRecordingRelationshipSize(current)
		}
		return current, e
	}
	check := func() error { s.mu.Lock(); defer s.mu.Unlock(); _, e := checkLocked(); return e }
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, requestErr := s.metadataJob(ctx)
	var body []byte
	var genres []RecordingGenre
	if requestErr == nil {
		defer done()
		if requestErr = check(); requestErr == nil {
			requestCtx := context.WithValue(ctx, providerRequestCheckKey{}, check)
			body, requestErr = s.MusicBrainz.get(requestCtx, "/ws/2/recording/"+authority.Binding.Recording+"?inc=genres&fmt=json")
			if requestErr == nil {
				genres, requestErr = readRecordingGenres(body, authority.Binding.Recording)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := checkLocked()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		requestErr = ctx.Err()
	}
	p := current.RecordingSearch.Selected.GenreObservation
	prior := p.Preview
	if requestErr == nil {
		r := &RecordingGenreResult{Attempt: p.Number, RequestRevision: rev, ConsentedAt: p.AttemptedAt, At: time.Now().UTC(), Genres: genres, Response: body}
		if len(genres) == 0 {
			p.Status, p.Empty = "empty", r
		} else {
			p.Status, p.Preview = "observed", r
		}
		if err = checkRecordingRelationshipSize(current); err != nil {
			requestErr = err
		}
	}
	if requestErr != nil {
		p.Status, p.Failure, p.Empty, p.Preview = "failed", requestErr.Error(), nil, prior
		if len(p.Failure) > 1000 || !utf8.ValidString(p.Failure) || !text(p.Failure) {
			p.Failure = "Request failed or response could not be safely retained."
		}
	}
	if err = checkRecordingRelationshipSize(current); err != nil {
		return errors.Join(requestErr, err)
	}
	current.decision = "MusicBrainz recording genre observation: " + p.Status + "; no identity, field or processing permission granted."
	if err = s.save(&current); err != nil {
		return err
	}
	return requestErr
}

func (r RecordingGenreResult) NativeText() string { return string(r.Response) }
