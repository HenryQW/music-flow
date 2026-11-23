package flow

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Keep the original response bytes, not a re-encoded representation of them.
// A byte slice uses base64 in the saved job and survives JSON rewrites exactly.
const maxCollectionWireBytes = 128 << 10

type collectionWireDecodeError struct{ err error }

func (e *collectionWireDecodeError) Error() string {
	return "invalid saved iTunes collection wire evidence: " + e.err.Error()
}
func (e *collectionWireDecodeError) Unwrap() error { return e.err }

type collectionWireBytes []byte

func (b *collectionWireBytes) UnmarshalJSON(raw []byte) error {
	var encoded string
	if len(raw) == 0 || raw[0] != '"' {
		return &collectionWireDecodeError{errors.New("wire must be a base64 string")}
	}
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return &collectionWireDecodeError{err}
	}
	value, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(value) != encoded {
		return &collectionWireDecodeError{errors.New("wire must use canonical base64")}
	}
	*b = value
	return nil
}

type ITunesCollectionSnapshot struct {
	Source, SourceHash string
	ReviewRevision     int
	Selection          Selection
	At                 time.Time
	Wire               collectionWireBytes
}

// Raw displays the entire response, including the wrapper and ordered songs.
// Templates escape it; no provider value becomes HTML or a link.
func (s ITunesCollectionSnapshot) Raw() string {
	if len(s.Wire) > maxCollectionWireBytes {
		return "Saved response exceeds the supported display limit."
	}
	return string(s.Wire)
}

type ITunesCollectionAttempt struct {
	Source, SourceHash     string
	ReviewRevision, Number int
	Store                  string
	CollectionID, TrackID  int64
	At                     time.Time
	Status, Failure        string
}

type ITunesCollectionObservation struct {
	Attempt  ITunesCollectionAttempt
	Retained *ITunesCollectionSnapshot
}

// These records are new evidence. Do not silently rewrite missing or null
// scalar fields to Go zero values when a saved job is read and saved again.
func readSavedCollection(raw []byte, required []string, nullable string, dst any) error {
	var fields map[string]json.RawMessage
	bad := func() error { return &collectionWireDecodeError{errors.New("unsupported saved collection evidence")} }
	if json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, required...) != nil {
		return bad()
	}
	for _, name := range required {
		found := false
		for key, value := range fields {
			if strings.EqualFold(key, name) {
				found = len(value) != 0 && (name == nullable || !bytes.Equal(bytes.TrimSpace(value), []byte("null")))
				break
			}
		}
		if !found {
			return bad()
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var evidence *collectionWireDecodeError
		if errors.As(err, &evidence) {
			return err
		}
		return bad()
	}
	return nil
}

func (o *ITunesCollectionObservation) UnmarshalJSON(raw []byte) error {
	type plain ITunesCollectionObservation
	return readSavedCollection(raw, []string{"Attempt", "Retained"}, "Retained", (*plain)(o))
}

func (a *ITunesCollectionAttempt) UnmarshalJSON(raw []byte) error {
	type plain ITunesCollectionAttempt
	return readSavedCollection(raw, []string{"Source", "SourceHash", "ReviewRevision", "Number", "Store", "CollectionID", "TrackID", "At", "Status", "Failure"}, "", (*plain)(a))
}

func (s *ITunesCollectionSnapshot) UnmarshalJSON(raw []byte) error {
	type plain ITunesCollectionSnapshot
	if err := readSavedCollection(raw, []string{"Source", "SourceHash", "ReviewRevision", "Selection", "At", "Wire"}, "", (*plain)(s)); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || !validJSONUnicode(raw) {
		return &collectionWireDecodeError{errors.New("invalid saved selection")}
	}
	var original json.RawMessage
	for key, value := range fields {
		if strings.EqualFold(key, "Selection") {
			original = value
			break
		}
	}
	if checkEditionRawEvidence(original, reflect.TypeOf(Selection{}), 0) != nil {
		return &collectionWireDecodeError{errors.New("unsupported saved selection")}
	}
	encoded, err := json.Marshal(s.Selection)
	if err != nil {
		return &collectionWireDecodeError{err}
	}
	decode := func(value []byte) (any, error) {
		var result any
		decoder := json.NewDecoder(bytes.NewReader(value))
		decoder.UseNumber()
		err := decoder.Decode(&result)
		return result, err
	}
	before, err := decode(original)
	if err != nil {
		return &collectionWireDecodeError{err}
	}
	after, err := decode(encoded)
	if err != nil || !reflect.DeepEqual(before, after) {
		return &collectionWireDecodeError{errors.New("saved selection would be changed by decoding")}
	}
	return nil
}

// CollectionObservationCurrent compares the source and complete selected
// evidence. A later review revision alone does not change the selection.
func (j Job) CollectionObservationCurrent() bool {
	if j.CollectionObservation == nil || j.CollectionObservation.Retained == nil {
		return false
	}
	p := j.CollectionObservation.Retained
	return p.Source == j.Source && p.SourceHash == j.SourceHash && j.Selection() != nil && reflect.DeepEqual(*j.Selection(), p.Selection) && j.Selection().checkCollectionIntegrity() == nil
}

type collectionWireKey struct{}
type collectionWire struct {
	selected Selection
	body     []byte
}

// rejectWireDuplicates rejects duplicate effective names at every depth.
// JSON values outside the supported wrappers remain opaque and are preserved.
func rejectWireDuplicates(raw []byte, depth int) error {
	if depth > 64 {
		return errors.New("iTunes response is nested too deeply")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	t, err := d.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, e := d.Token()
			if e != nil {
				return e
			}
			name, ok := key.(string)
			if !ok {
				return errors.New("invalid object field")
			}
			folded := strings.Map(func(r rune) rune {
				smallest := r
				for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
					if next < smallest {
						smallest = next
					}
				}
				return smallest
			}, name)
			if seen[folded] {
				return errors.New("duplicate response field")
			}
			seen[folded] = true
			var value json.RawMessage
			if e = d.Decode(&value); e != nil {
				return e
			}
			if e = rejectWireDuplicates(value, depth+1); e != nil {
				return e
			}
		}
		_, err = d.Token()
	case json.Delim('['):
		for d.More() {
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			if err = rejectWireDuplicates(value, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	}
	if err != nil {
		return err
	}
	if _, err = d.Token(); err != io.EOF {
		return errors.New("trailing response data")
	}
	return nil
}

func (w *collectionWire) parse(body []byte) error {
	bad := func() error {
		return &ProviderError{"iTunes returned incomplete, ambiguous or unsupported collection evidence; earlier observation was kept."}
	}
	if len(body) > maxCollectionWireBytes || !validJSONUnicode(body) || rejectWireDuplicates(body, 0) != nil {
		return bad()
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top["resultCount"] == nil || top["results"] == nil {
		return bad()
	}
	var count int
	if json.Unmarshal(top["resultCount"], &count) != nil {
		return bad()
	}
	var entries []json.RawMessage
	if json.Unmarshal(top["results"], &entries) != nil || count != len(entries) {
		return bad()
	}
	results, err := collectionResponse(body, w.selected.CollectionID)
	if err != nil || len(results) != len(entries) {
		return bad()
	}
	var wrapper *itunesResult
	var songs []itunesResult
	for i, r := range results {
		var fields map[string]json.RawMessage
		if json.Unmarshal(entries[i], &fields) != nil {
			return bad()
		}
		required := []string{"wrapperType", "collectionId"}
		if r.WrapperType == "collection" {
			required = append(required, "collectionName", "artistName", "trackCount")
			if wrapper != nil {
				return bad()
			}
			copy := r
			wrapper = &copy
		} else {
			required = append(required, "kind", "trackId", "trackName", "artistName", "collectionName", "discNumber", "discCount", "trackNumber", "trackCount")
			songs = append(songs, r)
		}
		for _, key := range required {
			if len(fields[key]) == 0 || bytes.Equal(bytes.TrimSpace(fields[key]), []byte("null")) {
				return bad()
			}
		}
	}
	// A matching count is a necessary check, not proof of completeness. The
	// native 200-song request limit cannot distinguish a complete boundary.
	if wrapper == nil || len(songs) == 0 || len(songs) >= 200 || wrapper.TrackCount != len(songs) || wrapper.TrackCount != w.selected.Total || wrapper.CollectionName != w.selected.Album || wrapper.ArtistName != w.selected.AlbumArtist {
		return bad()
	}
	positions := map[int]map[int]bool{}
	discs := 0
	selected := 0
	for _, r := range songs {
		if r.DiscNumber < 1 || r.DiscCount < 1 || r.DiscNumber > r.DiscCount || r.TrackNumber < 1 || r.TrackCount < 1 || r.TrackNumber > r.TrackCount || !text(r.TrackName) || r.TrackName != strings.TrimSpace(r.TrackName) {
			return bad()
		}
		if discs == 0 {
			discs = r.DiscCount
		}
		if r.DiscCount != discs {
			return bad()
		}
		if positions[r.DiscNumber] == nil {
			positions[r.DiscNumber] = map[int]bool{}
		}
		if positions[r.DiscNumber][r.TrackNumber] {
			return bad()
		}
		positions[r.DiscNumber][r.TrackNumber] = true
		if r.TrackID == w.selected.TrackID {
			c, ok := candidate(r, w.selected.Store)
			if !ok || !w.selected.matchesCandidate(c, false) {
				return bad()
			}
			selected++
		}
	}
	if selected != 1 || len(positions) != discs {
		return bad()
	}
	for disc := 1; disc <= discs; disc++ {
		for track := 1; track <= len(positions[disc]); track++ {
			if !positions[disc][track] {
				return bad()
			}
		}
	}
	w.body = append([]byte(nil), body...)
	return nil
}

// ObserveITunesCollection makes a separately authorized fresh lookup. It
// saves the start before dispatch and never replaces earlier evidence on error.
func (s *Store) ObserveITunesCollection(ctx context.Context, id int64, rev int, binding string, consent bool) error {
	if !consent {
		return errors.New("separate iTunes collection observation consent is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && (j.Revision != rev || !j.CanLookup() || binding == "" || binding != j.CollectionDiscoveryToken()) {
		err = errors.New("collection review changed; reload before requesting")
	}
	if err == nil && j.InitialReview != nil {
		err = errors.New("a complete unapproved review is saved; discard it separately before requesting collection evidence")
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		err = j.checkCollectionEvidence()
	}
	selection := j.Selection()
	if err == nil && (selection == nil || !selection.UniqueTrack || selection.CollectionID < 1 || selection.TrackID < 1 || selection.CollectionAlbum == "" || !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == selection.Store })) {
		err = errors.New("a current, supported selected iTunes collection and song are required")
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	chosen := *selection
	prior := j.CollectionObservation
	number := 1
	var retained *ITunesCollectionSnapshot
	if prior != nil {
		number, retained = prior.Attempt.Number+1, prior.Retained
	}
	j.CollectionObservation = &ITunesCollectionObservation{Attempt: ITunesCollectionAttempt{Source: j.Source, SourceHash: j.SourceHash, ReviewRevision: rev, Number: number, Store: chosen.Store, CollectionID: chosen.CollectionID, TrackID: chosen.TrackID, At: time.Now().UTC(), Status: "incomplete: request started; no result saved"}, Retained: retained}
	j.Message = "iTunes collection observation started. Earlier observation stays separate; no authority was granted."
	j.decision = "iTunes collection observation started; no authority granted."
	// Reserve room to record a failed attempt even if retained evidence nearly
	// fills the job. Never dispatch a request whose failure cannot be saved.
	failureProbe := j
	copyObservation := *j.CollectionObservation
	failureProbe.CollectionObservation = &copyObservation
	failureProbe.CollectionObservation.Attempt.Status = "failed"
	failureProbe.CollectionObservation.Attempt.Failure = strings.Repeat("x", 1024)
	failureProbe.Message = strings.Repeat("x", 256)
	failureProbe.decision = strings.Repeat("x", 256)
	if err = checkRecordingObservationSize(failureProbe); err == nil {
		err = checkRecordingObservationSize(j)
	}
	if err == nil {
		err = s.save(&j)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	before := j.CollectionDiscoveryToken()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, e := s.current(id, j)
		if e != nil {
			return e
		}
		if current.CollectionDiscoveryToken() != before {
			return errors.New("saved collection review changed; result discarded")
		}
		return s.checkTitleSource(current)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	wire := &collectionWire{selected: chosen}
	done, requestErr := s.metadataJob(ctx)
	if requestErr == nil {
		defer done()
		if requestErr = check(); requestErr == nil {
			requestCtx := context.WithValue(ctx, providerRequestCheckKey{}, check)
			requestCtx = context.WithValue(requestCtx, collectionWireKey{}, wire)
			_, requestErr = s.Catalogue.get(requestCtx, "/lookup", albumQuery(chosen.Store, chosen.CollectionID), true)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.current(id, j)
	if err != nil {
		return err
	}
	if current.CollectionDiscoveryToken() != before {
		return errors.New("saved collection review changed; result discarded")
	}
	if err = s.checkTitleSource(current); err != nil {
		return err
	}
	if requestErr == nil {
		requestErr = ctx.Err()
	}
	a := &current.CollectionObservation.Attempt
	if requestErr == nil {
		a.Status = "observed; completeness not established"
		current.CollectionObservation.Retained = &ITunesCollectionSnapshot{Source: current.Source, SourceHash: current.SourceHash, ReviewRevision: rev, Selection: chosen, At: time.Now().UTC(), Wire: wire.body}
		if err = checkRecordingObservationSize(current); err != nil {
			current.CollectionObservation.Retained = retained
			requestErr = err
		}
	}
	if requestErr != nil {
		a.Status, a.Failure = "failed", "Request stopped or local validation failed; earlier observation was kept."
		var provider *ProviderError
		if errors.As(requestErr, &provider) {
			a.Failure = provider.Message
		}
	}
	current.Message = "iTunes collection observation finished. Check its attempt and retained evidence; no authority was granted."
	current.decision = fmt.Sprintf("iTunes collection observation %s; no authority granted.", a.Status)
	if err = checkRecordingObservationSize(current); err != nil {
		return errors.Join(requestErr, err)
	}
	if err = s.save(&current); err != nil {
		return err
	}
	return requestErr
}
