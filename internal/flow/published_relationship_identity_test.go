package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func publishedAcceptedRelationships(t *testing.T, s *Store) (Job, string) {
	t.Helper()
	j, src := identityMedia(t, s)
	j = identityApprove(t, s, j, false)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	return j, src
}

func acceptedRelationshipTransport(t *testing.T, s *Store, wire string, during func(string)) *[]string {
	t.Helper()
	calls := []string{}
	recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Path)
		if during != nil {
			during(req.URL.Path)
		}
		switch req.URL.Path {
		case "/ws/2/release/" + mbReleaseID:
			return recordingSearchResponse(wire), nil
		case "/ws/2/recording/" + mbRecording:
			body, err := json.Marshal(syntheticRelationships(t))
			if err != nil {
				t.Fatal(err)
			}
			return recordingSearchResponse(string(body)), nil
		default:
			t.Error("requested an identity not bound to approval", req.URL)
			return nil, fmt.Errorf("unexpected provider request")
		}
	})
	return &calls
}

func acceptedRelationshipWire() string { return recordingInspectionLayout(3, "Observed <position>") }

func TestPublishedRelationshipIdentityApproval(t *testing.T) {
	for _, keys := range [][]string{{"COMPOSER"}, {"CONDUCTOR"}, {"WORK"}, {"COMPOSER", "CONDUCTOR", "WORK"}} {
		t.Run(strings.Join(keys, "+"), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src := publishedAcceptedRelationships(t, s)
			before := j
			output, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			if j.TitleRefreshable() || !j.PriorityTitleRefreshable() || j.Title != nil {
				t.Fatal("identity lookup permission and separate title authority were confused")
			}
			if _, err := j.RelationshipIdentity(); err == nil {
				t.Fatal("broadened legacy title/layout consumer")
			}
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if len(*calls) != 2 || len(j.RefreshFields()) != 3 {
				t.Fatal("missing exact identifier-free lookup", *calls, j.Message)
			}
			for _, f := range j.RefreshFields() {
				if !f.Offered {
					t.Fatal(f)
				}
			}
			if !reflect.DeepEqual(j.Approved, before.Approved) || j.Title != nil || j.Roles != nil || j.Work != nil || !reflect.DeepEqual(j.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) {
				t.Fatal("preview inferred metadata or credit consent")
			}
			for _, input := range []struct {
				keys    []string
				note    string
				consent bool
			}{{keys, "Booklet", false}, {keys, "", true}, {nil, "Booklet", true}, {[]string{"TITLE"}, "Booklet", true}} {
				if s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, input.keys, input.note, input.consent) == nil {
					t.Fatal("accepted independent-consent bypass", input)
				}
				if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
					t.Fatal("refusal changed approval")
				}
			}
			if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, keys, "Independent booklet <credits>", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(j.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) || j.Title != nil || !reflect.DeepEqual(j.FieldSources, before.FieldSources) || !reflect.DeepEqual(j.Approved.Verified, before.Approved.Verified) {
				t.Fatal("field approval mutated identity, title or identifiers")
			}
			for key, value := range before.Approved.Tags {
				if !slices.Contains(keys, key) && !reflect.DeepEqual(value, j.Approved.Tags[key]) {
					t.Fatal("unselected field changed", key)
				}
			}
			for key, role := range j.Roles {
				if !slices.Contains(keys, key) || role.Note != "Independent booklet <credits>" || role.Evidence.Authority == "" || role.At.Equal(j.AcceptedRecordingIdentity.RecordingAt) {
					t.Fatal("identity consent copied into role", role)
				}
			}
			if j.Work != nil && (!slices.Contains(keys, "WORK") || j.Work.Evidence.Authority == "" || j.Work.Note != "Independent booklet <credits>") {
				t.Fatal("work consent not independent")
			}
			encoded, _ := json.Marshal(j)
			if strings.Count(string(encoded), `"InventoryNote"`) != 1 {
				t.Fatal("full identity duplicated in field provenance")
			}
			if got, _ := os.ReadFile(filepath.Join(s.OutputPath, before.Owned[0].Path)); !reflect.DeepEqual(got, output) {
				t.Fatal("output replaced before validation")
			}
			s.Close()
			s = reopen()
			// Reopening removes the synthetic provider; processing must not ask it.
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
			m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range keys {
				if !reflect.DeepEqual(m.Tags[key], j.Approved.Tags[key]) {
					t.Fatal("selected field not published", key)
				}
			}
			for key := range m.Tags {
				if _, ok := identifierFamily(key); ok {
					t.Fatal("identity created identifier tag", key)
				}
			}
			if h, err := fileHash(src); err != nil || h != before.SourceHash {
				t.Fatal("source bytes changed", err)
			}
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			if got := jobAt(t, s, j.Source); got.State != "published" || !reflect.DeepEqual(got.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) || !reflect.DeepEqual(got.Roles, j.Roles) || !reflect.DeepEqual(got.Work, j.Work) {
				t.Fatal("rebuild lost independent evidence", got.Message)
			}
		})
	}
}

func TestPublishedRelationshipIdentityRefusals(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, _ := publishedAcceptedRelationships(t, s)
	for _, reason := range []string{"source-path", "source-version", "approved-version", "recording-consent", "inventory-consent", "note", "binding", "inventory", "position", "total", "identifier", "imported-identifier", "check", "fingerprint", "winning-title", "conflicting-title", "pending", "state"} {
		t.Run(reason, func(t *testing.T) {
			body, _ := json.Marshal(base)
			var j Job
			if err := json.Unmarshal(body, &j); err != nil {
				t.Fatal(err)
			}
			a := j.AcceptedRecordingIdentity
			switch reason {
			case "source-path":
				a.Binding.Source = "earlier.flac"
			case "source-version":
				a.Binding.SourceHash = "old"
			case "approved-version":
				j.ApprovedSourceHash = "old"
			case "recording-consent":
				a.RecordingAt = time.Time{}
			case "inventory-consent":
				a.EditionAt = time.Time{}
			case "note":
				a.InventoryNote = " "
			case "binding":
				a.Binding.Observation = strings.Repeat("0", 64)
			case "inventory":
				a.Inspection.Preview.Layout.Positions[2].Recording = mbOther
			case "position":
				j.Approved.Tags["TRACKNUMBER"] = []string{"2/3"}
			case "total":
				j.Approved.Tags["DISCNUMBER"] = []string{"1/2"}
			case "identifier":
				j.Approved.Tags["MUSICBRAINZ_TRACKID"] = []string{mbOther}
			case "imported-identifier":
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbOther}
			case "check":
				j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now(), Identifiers: Identifiers{Recording: mbOther}}
			case "fingerprint":
				j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{mbOther}}}}
			case "winning-title":
				j.FieldSources["TITLE"] = "MusicBrainz" // Broken winner must not use accepted fallback.
			case "conflicting-title":
				var r mbRelease
				json.Unmarshal([]byte(acceptedRelationshipWire()), &r)
				e := evidence(r, Identifiers{Release: mbReleaseID, ReleaseTrack: a.Binding.ReleaseTrack, Recording: mbOther})
				e.SourceHash, e.At, e.RecordingID = j.SourceHash, time.Now(), mbOther
				j.FieldSources["TITLE"] = "manual"
				j.TitleResolution = &TitleResolution{Outcomes: []TitleOutcome{{Source: "MusicBrainz", Eligibility: "eligible", Attempt: "succeeded", MusicBrainz: &TitleChoice{Evidence: e, Note: "Independent title", At: time.Now()}}}}
			case "pending":
				j.Pending = &Journal{}
			case "state":
				j.State = "review"
			}
			if _, err := j.PublishedRelationshipIdentity(); err == nil {
				t.Fatal("invalid authority allowed", reason)
			}
		})
	}
}

func TestPublishedRelationshipIdentityFullInventory(t *testing.T) {
	for _, reason := range []string{"other-recording", "other-track", "other-total", "duration", "offset", "duplicate-field", "partial"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := publishedAcceptedRelationships(t, s)
			wire := acceptedRelationshipWire()
			switch reason {
			case "other-recording":
				wire = strings.Replace(wire, mbOther, secondRecordingID, 1)
			case "other-track":
				wire = strings.Replace(wire, `00000003-0000-4000-8000-000000000000`, mbOther, 1)
			case "other-total":
				wire = strings.Replace(wire, `"track-count":3`, `"track-count":4`, 1)
			case "duration":
				wire = strings.Replace(wire, `"length":1000`, `"length":4001`, 1)
			case "offset":
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":1`, 1)
			case "duplicate-field":
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":1,"track-offset":0`, 1)
			case "partial":
				wire = strings.Replace(wire, `"track-count":3`, `"track-count":2`, 1)
			}
			if wire == acceptedRelationshipWire() {
				t.Fatal("test did not alter wire", reason)
			}
			calls := acceptedRelationshipTransport(t, s, wire, nil)
			_ = s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision)
			got := jobAt(t, s, j.Source)
			if len(*calls) != 1 || len(got.RefreshFields()) != 0 || got.Refresh.Relationships != nil || !reflect.DeepEqual(got.Approved, j.Approved) {
				t.Fatal("conflicting full inventory reached relationship lookup", *calls, got.Message)
			}
		})
	}
}

func TestPublishedRelationshipIdentityStaleAndIntegrity(t *testing.T) {
	for _, reason := range []string{"revision", "consent-without-revision", "inventory-without-revision", "late-release", "late-recording", "source-bytes", "output-bytes", "protected", "size"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := publishedAcceptedRelationships(t, s)
			if reason == "protected" {
				j.FieldSources["COMPOSER"] = "manual"
				j.Approved.Designated = map[string]string{"WORK": "uncertain"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			late := strings.HasPrefix(reason, "late-")
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), func(path string) {
				if late && strings.Contains(path, strings.TrimPrefix(reason, "late-")+"/") {
					_, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.InventoryNote','changed without revision') WHERE id=?`, j.ID)
					if err != nil {
						t.Fatal(err)
					}
				}
			})
			err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision)
			got := jobAt(t, s, j.Source)
			if late {
				if err == nil || len(got.RefreshFields()) != 0 || got.Refresh.Relationships != nil {
					t.Fatal("late result revived changed authority", err)
				}
				if reason == "late-release" && len(*calls) != 1 {
					t.Fatal("request continued with changed authority")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = got
			if reason == "protected" {
				// The field gate must also protect an immutable classical composer,
				// independently of manual provenance. Persistence validates mapping separately.
				candidate := j
				candidate.FieldSources = map[string]string{"TITLE": j.FieldSources["TITLE"]}
				candidate.Classical = &ClassicalMapping{}
				for _, f := range candidate.RefreshFields() {
					if f.Key == "COMPOSER" && f.Offered {
						t.Fatal("classical composer offered")
					}
				}
				for _, f := range j.RefreshFields() {
					if (f.Key == "COMPOSER" || f.Key == "WORK") && f.Offered {
						t.Fatal("protected field offered", f)
					}
				}
				if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"COMPOSER"}, "Booklet", true); err == nil {
					t.Fatal("protected composer replaced")
				}
				return
			}
			switch reason {
			case "revision":
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			case "consent-without-revision":
				_, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.EditionAt',?) WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), j.ID)
			case "inventory-without-revision":
				_, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.InventoryNote','changed independent evidence') WHERE id=?`, j.ID)
			case "source-bytes":
				err = os.WriteFile(src, []byte("changed source"), 0600)
			case "output-bytes":
				err = s.output.WriteFile(j.Owned[0].Path, []byte("external output"), 0600)
			case "size":
				before := recoveryBody(t, s, j.ID)
				revision := j.Revision
				j.Approved.Tags["COMMENT"] = make([]string, 9)
				for i := range j.Approved.Tags["COMMENT"] {
					j.Approved.Tags["COMMENT"][i] = strings.Repeat("x", 60000)
				}
				if err := s.save(&j); err == nil || !strings.Contains(err.Error(), "524288") {
					t.Fatal("oversized save was not refused", err)
				}
				if got := recoveryBody(t, s, j.ID); got != before {
					t.Fatal("refused save changed the stored body")
				}
				// Simulate an externally edited row without bypassing the save guard in production.
				comments, err := json.Marshal(j.Approved.Tags["COMMENT"])
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Approved.Tags.COMMENT',json(?)) WHERE id=?`, string(comments), j.ID); err != nil {
					t.Fatal(err)
				}
				oversized := recoveryBody(t, s, j.ID)
				err = s.ApplyRelationshipRefresh(j.ID, revision, j.Refresh.Number, []string{"WORK"}, "Separate booklet credits", true)
				if err == nil || !strings.Contains(err.Error(), "524288") {
					t.Fatal("oversized apply was not refused", err)
				}
				if got := recoveryBody(t, s, j.ID); got != oversized {
					t.Fatal("refused apply changed the oversized body")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Separate booklet credits", true); err == nil {
				t.Fatal("changed or stale authority applied", reason)
			}
			got = jobAt(t, s, j.Source)
			if got.Work != nil || got.Roles != nil || got.State == "queued" {
				t.Fatal("refused apply changed fields or queued")
			}
		})
	}
}

func TestPublishedRelationshipIdentityCapacity(t *testing.T) {
	for _, phase := range []string{"preview", "apply"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := publishedAcceptedRelationships(t, s)
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if phase == "apply" {
				if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			j.Approved.Tags["COMMENT"] = make([]string, 9)
			body, err := json.Marshal(jobForSave(j))
			if err != nil {
				t.Fatal(err)
			}
			gap := 1500
			if phase == "apply" {
				gap = 200
				j.Refresh.Revision = j.Revision + 1
			}
			remaining := MaxInitialRecordBytes - len(body) - gap
			for n := range j.Approved.Tags["COMMENT"] {
				count := min(remaining, 60000)
				j.Approved.Tags["COMMENT"][n] = strings.Repeat("x", count)
				remaining -= count
			}
			if err = s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := jobAt(t, s, j.Source)
			if err = checkRecordingObservationSize(before); err != nil {
				t.Fatal("fixture already exceeded capacity", err)
			}
			if phase == "preview" {
				err = s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision)
			} else {
				err = s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"COMPOSER", "CONDUCTOR", "WORK"}, "Independent full credits", true)
			}
			if err == nil || !strings.Contains(err.Error(), "524288") {
				t.Fatal("projected overflow not refused", err, len(*calls))
			}
			got := jobAt(t, s, j.Source)
			if !reflect.DeepEqual(got.Approved, before.Approved) || !reflect.DeepEqual(got.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) || got.Roles != nil || got.Work != nil || got.State != "published" {
				t.Fatal("capacity refusal truncated evidence or changed approval")
			}
			if phase == "preview" && (len(*calls) != 2 || got.Refresh.Relationships != nil || got.Refresh.Failure == "") {
				t.Fatal("oversized result became actionable or skipped capacity boundary", len(*calls))
			}
			if phase == "apply" && !reflect.DeepEqual(got, before) {
				t.Fatal("oversized apply partially saved")
			}
		})
	}
}
