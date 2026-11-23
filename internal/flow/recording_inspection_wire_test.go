package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestInspectionNativeWireAndLegacy(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording)
	before := j
	wire := " \n" + strings.Replace(recordingInspectionLayout(3, "Position"), `"length":1000`, `"length":null,"future":{"field":1,"field":2}`, 1) + "\n "
	wire = strings.Replace(wire, `,"length":1000`, ``, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := j.RecordingObservation()
	n := p.Inspection.Preview.Native
	if n == nil || string(n.Response) != wire || n.Source != before.Source || n.SourceHash != before.SourceHash || n.Selection != p.token() || n.Recording != mbRecording || n.Attempt != 1 || n.RequestRevision != before.Revision+1 {
		t.Fatalf("wrong wire or binding: %+v", n)
	}
	if len(p.Inspection.Preview.Millis) != 1 {
		t.Fatalf("null and omitted lengths changed: %#v", p.Inspection.Preview.Millis)
	}
	saved := p.Inspection.Preview
	s.Close()
	s = reopen()
	j, err = s.Get(j.ID)
	if err != nil || !reflect.DeepEqual(j.RecordingObservation().Inspection.Preview, saved) {
		t.Fatal("restart lost exact response", err)
	}
	legacy := *saved
	legacy.Native = nil
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var read RecordingReleaseObservation
	if err = json.Unmarshal(raw, &read); err != nil || read.Native != nil || !reflect.DeepEqual(read, legacy) {
		t.Fatal("legacy observation did not remain readable", err)
	}
}

func TestInspectionNativeRejectsCorruptSavedEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	raw, err := json.Marshal(j.RecordingSearch.Selected)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(map[string]any){
		"missing native field": func(m map[string]any) {
			delete(m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any), "SourceHash")
		},
		"null native field": func(m map[string]any) {
			m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any)["Response"] = nil
		},
		"unknown native field": func(m map[string]any) {
			m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any)["Future"] = true
		},
		"oversized native field": func(m map[string]any) {
			m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any)["Response"] = strings.Repeat("x", maxRecordingObservationBytes)
		},
		"wrong duration": func(m map[string]any) {
			m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Millis"].(map[string]any)["00000001-0000-4000-8000-000000000000"] = 123
		},
		"missing layout field": func(m map[string]any) {
			delete(m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Layout"].(map[string]any), "Media")
		},
		"wrong medium": func(m map[string]any) {
			m["MediumFormatObservation"].(map[string]any)["Media"].([]any)[0].(map[string]any)["Position"] = 2
		},
		"wrong source binding": func(m map[string]any) {
			m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any)["Source"] = "other"
		},
		"null duration map": func(m map[string]any) { m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Millis"] = nil },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			change(m)
			b, _ := json.Marshal(m)
			var p RecordingObservation
			if err := json.Unmarshal(b, &p); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("accepted corrupt evidence: %v", err)
			}
		})
	}
	duplicate := strings.Replace(string(raw), `"RequestRevision":`, `"RequestRevision":1,"requestrevision":`, 1)
	var p RecordingObservation
	if err := json.Unmarshal([]byte(duplicate), &p); !errors.Is(err, ErrEditionUnsupported) {
		t.Fatalf("accepted duplicate binding: %v", err)
	}
}

func TestInspectionNativeOversizeRetainsPriorAndReservesFailure(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	prior := j.RecordingObservation().Inspection.Preview
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(recordingInspectionLayout(3, "Title") + strings.Repeat(" ", maxReleaseInspectionWireBytes)), nil
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
		t.Fatal("oversized response accepted")
	}
	j, err := s.Get(j.ID)
	if err != nil || calls != 1 || j.RecordingObservation().Inspection.Status != "failed" || !reflect.DeepEqual(j.RecordingObservation().Inspection.Preview, prior) {
		t.Fatal("failure lost prior", err)
	}
	s.Close()
	s = reopen()
	j, err = s.Get(j.ID)
	if err != nil || !reflect.DeepEqual(j.RecordingObservation().Inspection.Preview, prior) {
		t.Fatal("restart lost prior", err)
	}
	// Fit the current review but leave less than the failure reserve.
	j.Proposed.Tags["COMMENT"] = []string{""}
	b, _ := json.Marshal(jobForSave(j))
	j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(b)-3000)}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	calls = 0
	if _, err = s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil || calls != 0 {
		t.Fatalf("insufficient failure space reached provider: %v %d", err, calls)
	}
}

func TestInspectionNativeCorruptionHoldsQueueAndJournal(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	j.State = "active"
	j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: "synthetic", Stage: ".staging/synthetic/file"}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	native := m["RecordingSearch"].(map[string]any)["Selected"].(map[string]any)["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any)
	native["SourceHash"] = nil
	b, _ := json.Marshal(m)
	raw = string(b)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("recovery changed corrupted bytes")
	}
	if err := s.checkOtherPublications(0); err == nil || !strings.Contains(err.Error(), "interrupted publication journal") {
		t.Fatalf("journal did not block publication: %v", err)
	}
	other := Job{Source: "unrelated-synthetic.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated queue: %v %v", ran, err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("queue changed corrupted bytes")
	}
}

func TestInspectionNativeApprovalHistory(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := saveRecordingIdentity(t, s, recordingIdentityReview(t, s))
			expected := append([]byte(nil), j.RecordingObservation().Inspection.Preview.Native.Response...)
			j = identityApprove(t, s, j, initial)
			a := j.AcceptedRecordingIdentity
			if a == nil || a.Inspection.Preview.Native == nil || string(a.Inspection.Preview.Native.Response) != string(expected) {
				t.Fatal("approved history lost wire")
			}
			raw, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err = json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			m["Inspection"].(map[string]any)["Preview"].(map[string]any)["Native"].(map[string]any)["Future"] = true
			corrupt, _ := json.Marshal(m)
			var accepted AcceptedRecordingIdentity
			if err = json.Unmarshal(corrupt, &accepted); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("accepted unknown history field: %v", err)
			}
			s.Close()
			s = reopen()
			j, err = s.Get(j.ID)
			if err != nil || string(j.AcceptedRecordingIdentity.Inspection.Preview.Native.Response) != string(expected) {
				t.Fatal("restart lost approved wire", err)
			}
		})
	}
}

func TestInspectionNativeRefusesSameRevisionRawChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	prior := j.RecordingObservation().Inspection.Preview
	var changed string
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		changed = recoveryBody(t, s, j.ID) + " "
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
			t.Fatal(err)
		}
		return recordingSearchResponse(recordingInspectionLayout(3, "later")), nil
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil || !strings.Contains(err.Error(), "saved review evidence changed") {
		t.Fatalf("accepted altered saved evidence: %v", err)
	}
	if recoveryBody(t, s, j.ID) != changed {
		t.Fatal("stale result rewrote raw evidence")
	}
	current, err := s.Get(j.ID)
	if err != nil || !reflect.DeepEqual(current.RecordingObservation().Inspection.Preview, prior) {
		t.Fatal("stale result lost previous preview", err)
	}
}

func TestInspectionNativeRejectsDuplicateParentOnRead(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	raw := recoveryBody(t, s, j.ID)
	for _, extra := range []string{`,"RecordingSearch":null}`, `,"FutureProtectedState":true}`} {
		corrupt := raw[:len(raw)-1] + extra
		var decoded Job
		if err := unmarshalJob([]byte(corrupt), &decoded); !errors.Is(err, ErrEditionUnsupported) {
			t.Fatalf("accepted parent corruption %s: %v", extra, err)
		}
	}
}
