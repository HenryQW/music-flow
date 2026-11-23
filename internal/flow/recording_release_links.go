package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// RecordingReleaseLinks is only an observation of one previously inspected release.
type RecordingReleaseLinks struct {
	Number                                    int
	Release, InspectionToken, Status, Failure string
	AttemptedAt                               time.Time
	Preview                                   *RecordingReleaseLinkPreview `json:",omitempty"`
}
type RecordingReleaseLinkPreview struct {
	Release, InspectionToken string
	InspectionNumber         int
	InspectionAt, At         time.Time
	Links                    []ObservedAppleLink
	Other                    int
	Native                   *ReleaseLinksNativeEvidence `json:",omitempty"`
}

// ReleaseLinksNativeEvidence retains the exact response to one consented request.
// It is an observation, not identity, field or processing authority.
type ReleaseLinksNativeEvidence struct {
	Response                      []byte
	Source, SourceHash, Selection string
	RequestRevision, Attempt      int
	ConsentedAt                   time.Time
}

func (p RecordingReleaseLinkPreview) NativeText() string {
	if p.Native == nil {
		return ""
	}
	return string(p.Native.Response)
}

type ObservedAppleLink struct{ URL, Store, Collection, Relation string }

// Older observations have the same link fields as new ones. Refuse malformed
// entries rather than rewriting missing or null provider evidence as empty text.
func (link *ObservedAppleLink) UnmarshalJSON(raw []byte) error {
	type plain ObservedAppleLink
	if err := readSavedMediumFormat(raw, []string{"URL", "Store", "Collection", "Relation"}, "", (*plain)(link)); err != nil {
		return &releaseLinksEvidenceError{}
	}
	return nil
}

type releaseLinksEvidenceError struct{}

func (*releaseLinksEvidenceError) Error() string        { return "unsupported saved release URL evidence" }
func (*releaseLinksEvidenceError) Is(target error) bool { return target == ErrEditionUnsupported }

// Old previews have no Native field. New evidence must be complete and must
// reproduce its displayed summary before any typed read or rewrite.
func (p *RecordingReleaseLinkPreview) UnmarshalJSON(raw []byte) error {
	type plain RecordingReleaseLinkPreview
	var fields map[string]json.RawMessage
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(RecordingReleaseLinkPreview{}), 0) != nil || json.Unmarshal(raw, &fields) != nil || rejectRepeatedLayoutFields(raw, "Release", "InspectionToken", "InspectionNumber", "InspectionAt", "At", "Links", "Other", "Native") != nil {
		return &releaseLinksEvidenceError{}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Native") && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return &releaseLinksEvidenceError{}
		}
	}
	if err := readSavedMediumFormat(raw, []string{"Release", "InspectionToken", "InspectionNumber", "InspectionAt", "At", "Links", "Other"}, "Links", (*plain)(p)); err != nil {
		return &releaseLinksEvidenceError{}
	}
	if p.Native != nil {
		n := p.Native
		links, other, err := readReleaseLinks(n.Response, p.Release)
		if err != nil || !reflect.DeepEqual(links, p.Links) || other != p.Other || n.Source == "" || n.SourceHash == "" || n.Selection == "" || n.RequestRevision < 1 || n.Attempt < 1 || n.ConsentedAt.IsZero() || p.InspectionToken == "" || p.InspectionNumber < 1 || p.InspectionAt.IsZero() || p.At.IsZero() {
			return &releaseLinksEvidenceError{}
		}
	}
	return nil
}

func (n *ReleaseLinksNativeEvidence) UnmarshalJSON(raw []byte) error {
	type plain ReleaseLinksNativeEvidence
	if err := readSavedMediumFormat(raw, []string{"Response", "Source", "SourceHash", "Selection", "RequestRevision", "Attempt", "ConsentedAt"}, "", (*plain)(n)); err != nil {
		return &releaseLinksEvidenceError{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &releaseLinksEvidenceError{}
	}
	encoded, err := json.Marshal(n.Response)
	if err != nil {
		return &releaseLinksEvidenceError{}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Response") && !bytes.Equal(bytes.TrimSpace(value), encoded) {
			return &releaseLinksEvidenceError{}
		}
	}
	return nil
}

func (p RecordingObservation) ReleaseLinksToken() string {
	if p.Inspection.Preview == nil {
		return ""
	}
	b, err := json.Marshal(struct {
		Selection  string
		Inspection RecordingInspection
		Number     int
	}{p.token(), p.Inspection, p.releaseLinksNumber()})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (p RecordingObservation) releaseLinksNumber() int {
	if p.ReleaseLinks == nil {
		return 0
	}
	return p.ReleaseLinks.Number
}

func readReleaseLinks(body []byte, release string) ([]ObservedAppleLink, int, error) {
	bad := errors.New("MusicBrainz returned unsupported or ambiguous release URL relationships")
	if len(body) > 4<<20 || !utf8.Valid(body) || !validJSONUnicode(body) || rejectRepeatedLayoutFields(body, "id", "relations") != nil {
		return nil, 0, bad
	}
	var root struct {
		ID        string
		Relations json.RawMessage
	}
	if json.Unmarshal(body, &root) != nil || root.ID != release {
		return nil, 0, bad
	}
	var links []ObservedAppleLink
	other := 0
	_, err := layoutArray(root.Relations, 100, "release URL relationships", func(raw json.RawMessage) error {
		if rejectRepeatedLayoutFields(raw, "target-type", "type", "url") != nil {
			return bad
		}
		var r struct {
			Target string          `json:"target-type"`
			Type   string          `json:"type"`
			URL    json.RawMessage `json:"url"`
		}
		if json.Unmarshal(raw, &r) != nil || r.Target != "url" || len(r.Type) > 256 || !text(r.Type) || strings.TrimSpace(r.Type) == "" || rejectRepeatedLayoutFields(r.URL, "resource") != nil {
			return bad
		}
		var u struct{ Resource string }
		if json.Unmarshal(r.URL, &u) != nil || len(u.Resource) > 2048 || strings.TrimSpace(u.Resource) == "" || !utf8.ValidString(u.Resource) || strings.IndexFunc(u.Resource, unicode.IsControl) >= 0 {
			return bad
		}
		parts := albumShareLink.FindStringSubmatch(u.Resource)
		if parts == nil {
			other++
			return nil
		}
		store := strings.ToUpper(parts[1])
		if !slices.ContainsFunc(Stores, func(s struct{ Code, Name string }) bool { return s.Code == store }) {
			other++
			return nil
		}
		collection, e := ParseAppleAlbumInput(u.Resource, store)
		if e != nil {
			other++
			return nil
		}
		if len(links) >= 32 {
			return bad
		}
		links = append(links, ObservedAppleLink{URL: u.Resource, Store: store, Collection: collection, Relation: r.Type})
		return nil
	})
	if err != nil {
		return nil, 0, bad
	}
	return links, other, nil
}

// ObserveRecordingReleaseLinks asks only for the saved inspected release. It
// never requests a returned URL and cannot change identity or metadata.
func (s *Store) ObserveRecordingReleaseLinks(ctx context.Context, id int64, rev int, token string, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz URL observation consent is required")
	}
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && (j.Revision != rev || !j.CanLookup()) {
		err = errors.New("review changed; reload before requesting")
	}
	if err == nil && j.InitialReview != nil {
		err = errors.New("a complete initial review is saved; retain it before requesting release URL relationships")
	}
	var release, inspection string
	var inspectionNumber int
	var inspectionAt time.Time
	if err == nil {
		p := j.RecordingObservation()
		if p == nil || p.Inspection.Preview == nil || token == "" || token != p.ReleaseLinksToken() {
			err = errors.New("recording selection or inspected release changed; reload before requesting")
		} else {
			release = p.Inspection.Preview.Layout.Release
			inspection = token
			inspectionNumber, inspectionAt = p.Inspection.Preview.Number, p.Inspection.Preview.At
			if !mbid.MatchString(release) {
				err = errors.New("inspected release identifier is invalid")
			}
		}
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		p := j.RecordingSearch.Selected
		n := p.releaseLinksNumber() + 1
		var prior *RecordingReleaseLinkPreview
		if p.ReleaseLinks != nil {
			prior = p.ReleaseLinks.Preview
		}
		p.ReleaseLinks = &RecordingReleaseLinks{Number: n, Release: release, InspectionToken: inspection, Status: "incomplete", AttemptedAt: time.Now().UTC(), Preview: prior}
		j.decision = "MusicBrainz release URL observation started; no identity or processing permission granted."
		// Error text is bounded to 1000 bytes, but JSON escaping can expand each
		// byte sixfold. Reserve that space before sending a provider request.
		failureProbe := j
		searchCopy := *j.RecordingSearch
		selectedCopy := *searchCopy.Selected
		linksCopy := *selectedCopy.ReleaseLinks
		linksCopy.Status, linksCopy.Failure = "failed", strings.Repeat("x", 6000)
		selectedCopy.ReleaseLinks = &linksCopy
		searchCopy.Selected = &selectedCopy
		failureProbe.RecordingSearch = &searchCopy
		err = checkRecordingObservationSize(failureProbe)
		if err == nil {
			err = checkRecordingObservationSize(j)
		}
		if err == nil {
			err = s.save(&j)
		}
	}
	var raw string
	if err == nil {
		err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw)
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
			return current, errors.New("saved review evidence changed; result discarded")
		}
		return current, s.checkTitleSource(current)
	}
	check := func() error { s.mu.Lock(); defer s.mu.Unlock(); _, e := checkLocked(); return e }
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, requestErr := s.metadataJob(ctx)
	var links []ObservedAppleLink
	var other int
	var body []byte
	if requestErr == nil {
		defer done()
		if requestErr = check(); requestErr == nil {
			requestCtx := context.WithValue(ctx, providerRequestCheckKey{}, check)
			body, requestErr = s.MusicBrainz.get(requestCtx, "/ws/2/release/"+release+"?"+url.Values{"inc": {"url-rels"}, "fmt": {"json"}}.Encode())
			if requestErr == nil {
				links, other, requestErr = readReleaseLinks(body, release)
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
	p := current.RecordingSearch.Selected.ReleaseLinks
	if requestErr == nil {
		p.Status = "observed"
		p.Preview = &RecordingReleaseLinkPreview{Release: release, InspectionToken: inspection, InspectionNumber: inspectionNumber, InspectionAt: inspectionAt, At: time.Now().UTC(), Links: links, Other: other,
			Native: &ReleaseLinksNativeEvidence{Response: body, Source: j.Source, SourceHash: j.SourceHash, Selection: j.RecordingSearch.Selected.token(), RequestRevision: rev, Attempt: p.Number, ConsentedAt: p.AttemptedAt}}
		if err = checkRecordingObservationSize(current); err != nil {
			requestErr = err
		}
	}
	if requestErr != nil {
		p.Status = "failed"
		p.Failure = requestErr.Error()
		if len(p.Failure) > 1000 || !utf8.ValidString(p.Failure) || !text(p.Failure) {
			p.Failure = "Request failed or response could not be safely retained."
		}
		p.Preview = j.RecordingSearch.Selected.ReleaseLinks.Preview
	}
	if err = checkRecordingObservationSize(current); err != nil {
		return errors.Join(requestErr, err)
	}
	current.decision = "MusicBrainz release URL observation: " + p.Status + "; no identity, metadata or processing permission granted."
	if err = s.save(&current); err != nil {
		return err
	}
	return requestErr
}
