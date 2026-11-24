package flow

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestReleaseDateObservation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording)
	body := strings.Replace(recordingInspectionLayout(3, "Position"), `,"media":`, `,"date":"2020-02-29","media":`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	before := j
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	p := j.RecordingObservation()
	o := p.ReleaseDateObservation
	if o == nil || o.Status != "supplied" || o.Precision != "day" || o.Source != j.Source || o.SourceHash != j.SourceHash || o.Selection != p.token() || o.Release != p.Inspection.Preview.Layout.Release || o.Number != p.Inspection.Preview.Number || o.Revision != p.Revision || !o.InspectedAt.Equal(p.Inspection.Preview.At) || !reflect.DeepEqual(o.Fields, []ReleaseDateField{{`"date"`, `"2020-02-29"`}}) {
		t.Fatalf("bad date observation: %+v", o)
	}
	if !reflect.DeepEqual(before.Proposed, j.Proposed) || j.Approved != nil || j.MusicBrainz != nil || j.Release != nil || len(s.queued) != 0 {
		t.Fatal("date observation changed metadata or authority")
	}
	token, linkToken := j.RecordingIdentityToken(), p.ReleaseLinksToken()
	if token == "" || linkToken == "" {
		t.Fatal("expected usable identity and release-link references")
	}
	p.ReleaseDateObservation = nil
	if j.RecordingIdentityToken() != token || p.ReleaseLinksToken() != linkToken {
		t.Fatal("date changed an existing identity or release-link reference")
	}
	p.ReleaseDateObservation = o
	for _, bad := range []string{strings.Replace(body, `"2020-02-29"`, `"\ud800"`, 1), strings.Replace(body, `"2020-02-29"`, `"`+strings.Repeat("x", maxRecordingObservationBytes)+`"`, 1)} {
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(bad), nil })
		if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
			t.Fatal("invalid Unicode or oversized evidence accepted")
		}
		j, _ = s.Get(j.ID)
		if p = j.RecordingObservation(); p.Inspection.Status != "failed" || !reflect.DeepEqual(p.ReleaseDateObservation, o) || p.Inspection.Preview.Number != o.Number {
			t.Fatal("failure changed earlier observation")
		}
	}
	s.Close()
	s = reopen()
	j, _ = s.Get(j.ID)
	if !reflect.DeepEqual(j.RecordingObservation().ReleaseDateObservation, o) {
		t.Fatal("restart lost date observation")
	}
}

func TestReleaseDateWireEvidence(t *testing.T) {
	j := Job{RecordingSearch: &RecordingSearch{Selected: &RecordingObservation{}}}
	preview := &RecordingReleaseObservation{}
	for _, tc := range []struct {
		fields, status, precision string
		count                     int
	}{
		{``, "missing", "", 0},
		{`,"date":null`, "null", "", 1},
		{`,"date":"2020"`, "supplied", "year", 1},
		{`,"date":"2020-02"`, "supplied", "month", 1},
		{`,"date":"2020-02-29"`, "supplied", "day", 1},
		{`,"date":"2021-02-29"`, "invalid", "", 1},
		{`,"date":"2020-2"`, "invalid", "", 1},
		{`,"date":{"raw":"<unsafe>"}`, "invalid", "", 1},
		{`,"date":"2020","DATE":"2021"`, "ambiguous", "", 2},
		{`,"date":"2020","date":"2021"`, "ambiguous", "", 2},
		{`,"\u0064ate":"2020"`, "supplied", "year", 1},
		{`,"Date":"2020"`, "ambiguous", "", 1},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			o, err := captureReleaseDate([]byte(`{"id":"x"`+tc.fields+`}`), j, preview)
			if err != nil || o.Status != tc.status || o.Precision != tc.precision || len(o.Fields) != tc.count {
				t.Fatalf("observation: %+v, %v", o, err)
			}
			if tc.count > 0 && !strings.Contains(tc.fields, o.Fields[0].Key+":"+o.Fields[0].Value) {
				t.Fatal("original field evidence changed", o.Fields)
			}
		})
	}
	for _, body := range []string{`{"date":"\ud800"}`, "{\"date\":\"\xff\"}"} {
		if _, err := captureReleaseDate([]byte(body), j, preview); err == nil {
			t.Fatal("invalid Unicode was accepted")
		}
	}
}
