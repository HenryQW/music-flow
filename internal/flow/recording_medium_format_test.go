package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMediumFormatWireEvidence(t *testing.T) {
	const id = "11111111-2222-4333-8444-555555555555"
	for _, tc := range []struct {
		name, fields, formatStatus, idStatus string
		format, formatID                     []ObservedMediumFormatValue
	}{
		{"missing", ``, "missing", "missing", nil, nil},
		{"null", `,"format":null,"format-id":null`, "null", "null", []ObservedMediumFormatValue{{`"format"`, `null`}}, []ObservedMediumFormatValue{{`"format-id"`, `null`}}},
		{"unknown and empty", `,"format":"Unknown","format-id":""`, "supplied", "empty", []ObservedMediumFormatValue{{`"format"`, `"Unknown"`}}, []ObservedMediumFormatValue{{`"format-id"`, `""`}}},
		{"exact spelling", `,"\u0066ormat":"Digital \u004dedia","format-id":"` + id + `"`, "supplied", "supplied", []ObservedMediumFormatValue{{`"\u0066ormat"`, `"Digital \u004dedia"`}}, []ObservedMediumFormatValue{{`"format-id"`, `"` + id + `"`}}},
		{"malformed", `,"format":{"name":"<bad>"},"format-id":"bad-id"`, "malformed", "malformed", []ObservedMediumFormatValue{{`"format"`, `{"name":"<bad>"}`}}, []ObservedMediumFormatValue{{`"format-id"`, `"bad-id"`}}},
		{"duplicate", `,"format":"CD","FORMAT":null,"format-id":5,"format-id":[]`, "duplicate", "duplicate", []ObservedMediumFormatValue{{`"format"`, `"CD"`}, {`"FORMAT"`, `null`}}, []ObservedMediumFormatValue{{`"format-id"`, `5`}, {`"format-id"`, `[]`}}},
		{"ambiguous case", `,"Format":"CD","FORMAT-ID":"` + id + `"`, "ambiguous", "ambiguous", []ObservedMediumFormatValue{{`"Format"`, `"CD"`}}, []ObservedMediumFormatValue{{`"FORMAT-ID"`, `"` + id + `"`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format, id, err := captureMediumFormatFields([]byte(`{"position":1` + tc.fields + `}`))
			if err != nil || format.Status != tc.formatStatus || id.Status != tc.idStatus || !reflect.DeepEqual(format.Fields, tc.format) || !reflect.DeepEqual(id.Fields, tc.formatID) {
				t.Fatalf("format=%+v id=%+v err=%v", format, id, err)
			}
		})
	}
}

func mediumFormatLayout() string {
	return fmt.Sprintf(`{"id":"%s","title":"Release","media":[`+
		`{"position":2,"format":"Unknown","format-id":null,"track-count":1,"track-offset":0,"tracks":[{"id":"22222222-0000-4000-8000-000000000000","position":1,"length":1000,"title":"Two","recording":{"id":"%s","title":"Recording"}}]},`+
		`{"position":1,"format":"CD","format":"Digital <other>","format-id":{"raw":"<bad>"},"track-count":1,"track-offset":0,"tracks":[{"id":"11111111-0000-4000-8000-000000000000","position":1,"length":1000,"title":"One","recording":{"id":"%s","title":"Recording"}}]}]}`, mbReleaseID, mbRecording, mbRecording)
}

func TestRecordingMediumFormatInspection(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording)
	before := j
	files := recoveryFiles(t, s)
	body := mediumFormatLayout()
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	p := j.RecordingObservation()
	o := p.ObservedMediumFormats()
	if o == nil || o.Source != j.Source || o.SourceHash != j.SourceHash || o.Selection != p.token() || o.Release != mbReleaseID || o.Number != p.Inspection.Preview.Number || o.SelectionRevision != p.Revision || o.InspectionRevision <= p.Revision || !o.InspectedAt.Equal(p.Inspection.Preview.At) || len(o.Media) != 2 {
		t.Fatalf("invalid binding: %+v", o)
	}
	if o.Media[0].Position != 2 || o.Media[0].Format.Status != "supplied" || o.Media[0].Format.Fields[0].Value != `"Unknown"` || o.Media[0].FormatID.Status != "null" || o.Media[1].Position != 1 || o.Media[1].Format.Status != "duplicate" || o.Media[1].FormatID.Status != "malformed" || len(o.Media[1].Format.Fields) != 2 {
		t.Fatalf("medium evidence changed or merged: %+v", o.Media)
	}
	if !reflect.DeepEqual(before.Proposed, j.Proposed) || j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.MusicBrainz != nil || j.Release != nil || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("format observation changed metadata, authority, files or queue")
	}
	identityToken, linkToken := j.RecordingIdentityToken(), p.ReleaseLinksToken()
	if identityToken == "" || linkToken == "" {
		t.Fatal("expected identity and release-link references")
	}
	p.MediumFormatObservation = nil
	if j.RecordingIdentityToken() != identityToken || p.ReleaseLinksToken() != linkToken {
		t.Fatal("format observation changed an existing identity or release-link binding")
	}
	p.MediumFormatObservation = o
	for _, change := range []struct {
		name  string
		apply func(*MediumFormatObservation)
	}{
		{"source", func(e *MediumFormatObservation) { e.Source += "other" }},
		{"source hash", func(e *MediumFormatObservation) { e.SourceHash += "other" }},
		{"selection", func(e *MediumFormatObservation) { e.Selection += "other" }},
		{"release", func(e *MediumFormatObservation) { e.Release = mbOther }},
		{"attempt", func(e *MediumFormatObservation) { e.Number++ }},
		{"selection revision", func(e *MediumFormatObservation) { e.SelectionRevision++ }},
		{"inspection revision", func(e *MediumFormatObservation) { e.InspectionRevision = e.SelectionRevision }},
		{"inspection time", func(e *MediumFormatObservation) { e.InspectedAt = e.InspectedAt.Add(time.Second) }},
		{"medium position", func(e *MediumFormatObservation) { e.Media[0].Position = e.Media[1].Position }},
	} {
		altered := *o
		altered.Media = append([]ObservedMediumFormat(nil), o.Media...)
		change.apply(&altered)
		p.MediumFormatObservation = &altered
		if p.ObservedMediumFormats() != nil {
			t.Fatalf("mismatched %s was displayed as current", change.name)
		}
	}
	p.MediumFormatObservation = o
	for _, bad := range []string{
		strings.Replace(body, `"Unknown"`, `"\ud800"`, 1),
		strings.Replace(body, `"Unknown"`, `"`+strings.Repeat("x", maxRecordingObservationBytes)+`"`, 1),
	} {
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(bad), nil })
		if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
			t.Fatal("invalid Unicode or oversized format evidence accepted")
		}
		j, _ = s.Get(j.ID)
		p = j.RecordingObservation()
		if p.Inspection.Status != "failed" || !reflect.DeepEqual(p.ObservedMediumFormats(), o) || p.Inspection.Preview.Number != o.Number {
			t.Fatal("failure replaced the earlier bound format observation")
		}
	}
	s.Close()
	s = reopen()
	j, _ = s.Get(j.ID)
	if !reflect.DeepEqual(j.RecordingObservation().ObservedMediumFormats(), o) {
		t.Fatal("restart lost format evidence")
	}
	body = strings.Replace(body, `"Unknown"`, `"New exact value"`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	newEvidence := j.RecordingObservation().ObservedMediumFormats()
	if newEvidence == nil || newEvidence.Number <= o.Number || newEvidence.InspectionRevision <= o.InspectionRevision || newEvidence.Media[0].Format.Fields[0].Value != `"New exact value"` {
		t.Fatalf("reinspection did not bind new evidence: %+v", newEvidence)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.RecordingSearch.Selected.MediumFormatObservation.Media[0].Format.Fields[0].Value',NULL) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("null medium evidence was accepted")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart rewrote unsupported medium evidence")
	}
}
