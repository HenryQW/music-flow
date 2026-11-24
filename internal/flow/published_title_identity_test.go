package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

// Non-audio fixtures exercise permission boundaries without running the worker.
// The lifecycle test below publishes real synthetic audio through validation.
func publishedTitleIdentityFixture(t *testing.T, s *Store, position int) Job {
	t.Helper()
	j := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "identity.flac", mbReleaseID, position)), false)
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func publishTitleIdentity(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	return jobAt(t, s, j.Source)
}

func TestPublishedTitleIdentityApproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, src := publishedAcceptedRelationships(t, s)
	before := j
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	bytes, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if j.Title != nil || j.TitleRefreshable() || !j.PriorityTitleRefreshable() {
		t.Fatal("lookup permission supplied original-title authority")
	}
	if _, err := j.RelationshipIdentity(); err == nil {
		t.Fatal("accepted identity implicitly broadened layout identity")
	}
	if s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision) == nil {
		t.Fatal("identity alone authorized the named title action")
	}
	calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
	j = previewPriority(t, s, j)
	o := j.Refresh.Resolution.Outcomes[1]
	if len(*calls) != 1 || o.Authority == "" || o.MusicBrainz != nil || o.Attempt != "succeeded" || !j.RefreshFields()[0].Offered || j.Title != nil || !reflect.DeepEqual(j.Approved, before.Approved) {
		t.Fatal("identifier-free preview inferred a title decision or missed lookup", j.Refresh, *calls)
	}
	for _, input := range []struct {
		keys    []string
		note    string
		consent bool
	}{{[]string{"TITLE"}, "Separate booklet", false}, {[]string{"TITLE"}, " ", true}, {nil, "Separate booklet", true}, {[]string{"ARTIST"}, "Separate booklet", true}, {[]string{"TITLE", "TITLE"}, "Separate booklet", true}} {
		if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, input.keys, input.note, input.consent) == nil || !reflect.DeepEqual(jobAt(t, s, j.Source), j) {
			t.Fatal("identity bypassed independent title choice/evidence/consent", input)
		}
	}
	if _, err := s.db.Exec("CREATE TRIGGER refuse_identity_title BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Separate booklet", true) == nil || !reflect.DeepEqual(jobAt(t, s, j.Source), j) {
		t.Fatal("failed History transaction changed title approval")
	}
	if _, err := s.db.Exec("DROP TRIGGER refuse_identity_title"); err != nil {
		t.Fatal(err)
	}
	note := "Independent original <title> and exact edition booklet"
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, note, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Title == nil || j.Title.Note != note || j.Title.Authority != before.AcceptedRecordingIdentity.Reference() || j.Title.At.Equal(before.AcceptedRecordingIdentity.RecordingAt) || j.Title.At.Equal(before.AcceptedRecordingIdentity.EditionAt) || !reflect.DeepEqual(j.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) || !reflect.DeepEqual(j.TitleResolution, before.TitleResolution) || j.Roles != nil || j.Work != nil || j.ITunesArtist != nil || j.Classical != nil || j.Release != nil {
		t.Fatal("title decision reused identity evidence or changed unrelated decisions")
	}
	for key, value := range before.Approved.Tags {
		if key != "TITLE" && !reflect.DeepEqual(value, j.Approved.Tags[key]) {
			t.Fatal("unselected metadata changed", key)
		}
	}
	if got, _ := os.ReadFile(output); !reflect.DeepEqual(bytes, got) || !reflect.DeepEqual(j.Owned, before.Owned) {
		t.Fatal("apply replaced output before validation")
	}
	body, _ := json.Marshal(j)
	if strings.Count(string(body), `"InventoryNote"`) != 1 {
		t.Fatal("title provenance duplicated full accepted identity")
	}
	title := j.Title
	s.Close()
	s = reopen()
	j = publishTitleIdentity(t, s, j)
	if j.State != "published" || !j.TitleRefreshable() || !j.RelationshipRefreshable() || !reflect.DeepEqual(j.Title, title) {
		t.Fatal("restart lost separately reviewed title authority", j.Message, j.CanRelationshipRefresh())
	}
	m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || m.Value("TITLE") != "Observed <position>" {
		t.Fatal("validated title replacement failed", err)
	}
	for key := range m.Tags {
		if _, known := identifierFamily(key); known {
			t.Fatal("title lookup created identifier tag", key)
		}
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = publishTitleIdentity(t, s, j)
	if j.State != "published" || !reflect.DeepEqual(title, j.Title) {
		t.Fatal("rebuild changed title evidence", j.Message)
	}
	acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
	if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal("new separately reviewed title could not authorize existing relationships", err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Independent original work credit", true); err != nil {
		t.Fatal(err)
	}
	j = publishTitleIdentity(t, s, j)
	if j.State != "published" || j.Work == nil || j.Work.Note != "Independent original work credit" || !reflect.DeepEqual(j.Title, title) || !reflect.DeepEqual(j.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) {
		t.Fatal("existing relationship operation lost or merged separate title/identity decisions", j.Message)
	}
	if h, err := fileHash(src); err != nil || h != before.SourceHash {
		t.Fatal("source bytes changed", err)
	}
}

func TestPublishedTitleIdentityOccurrenceAndInventory(t *testing.T) {
	for _, mode := range []string{"selected-repeat", "equal-title", "other-recording", "other-track", "total", "selected-zero", "other-zero", "duration", "offset", "duplicate-field", "pregap", "partial", "whitespace-title", "failed"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedTitleIdentityFixture(t, s, 3)
			wire := acceptedRelationshipWire()
			switch mode {
			case "equal-title":
				wire = strings.ReplaceAll(wire, "Observed <position>", j.Approved.Value("TITLE"))
			case "other-recording":
				wire = strings.Replace(wire, mbOther, secondRecordingID, 1)
			case "other-track":
				wire = strings.Replace(wire, "00000001-0000-4000-8000-000000000000", mbOther, 1)
			case "total":
				wire = strings.Replace(wire, `"track-count":3`, `"track-count":4`, 1)
			case "selected-zero":
				at := strings.LastIndex(wire, `"length":1000`)
				wire = wire[:at] + strings.Replace(wire[at:], `"length":1000`, `"length":0`, 1)
			case "other-zero":
				wire = strings.Replace(wire, `"length":1000`, `"length":0`, 1)
			case "duration":
				wire = strings.Replace(wire, `"length":1000`, `"length":4001`, 1)
			case "offset":
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":1`, 1)
			case "duplicate-field":
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":1,"track-offset":0`, 1)
			case "pregap":
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":0,"pregap":{}`, 1)
			case "partial":
				wire = strings.Replace(wire, `"track-count":3`, `"track-count":2`, 1)
			case "whitespace-title":
				wire = strings.ReplaceAll(wire, `Observed <position>`, ` Observed <position> `)
			}
			// The first and third rows reference the same recording. Only the
			// third accepted occurrence may supply this title.
			wire = strings.Replace(wire, `Observed <position>`, `First occurrence`, 1)
			calls := 0
			recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/ws/2/release/"+mbReleaseID {
					t.Fatal("title lookup requested another identity", r.URL)
				}
				if mode == "failed" {
					return &http.Response{StatusCode: 403, Body: recordingSearchResponse("").Body}, nil
				}
				return recordingSearchResponse(wire), nil
			})
			_ = s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
			got := jobAt(t, s, j.Source)
			valid := mode == "selected-repeat" || mode == "other-zero" || mode == "equal-title"
			if calls != 1 || !reflect.DeepEqual(got.Approved, j.Approved) || got.Title != nil {
				t.Fatal("preview changed approval or made extra provider calls")
			}
			if valid {
				title := "Observed <position>"
				if mode == "equal-title" {
					title = j.Approved.Value("TITLE")
				}
				if got.Refresh.Title == nil || got.Refresh.Title.ReleaseTrack != j.AcceptedRecordingIdentity.Binding.ReleaseTrack || got.Refresh.Title.TrackTitle != title || got.RefreshFields()[0].Offered != (mode != "equal-title") {
					t.Fatal("repeated recording supplied the wrong occurrence", got.Refresh)
				}
				if mode == "equal-title" && s.ApplyPriorityTitleRefresh(got.ID, got.Revision, got.Refresh.Number, []string{"TITLE"}, "Separate title", true) == nil {
					t.Fatal("equal text gained title provenance")
				}
			} else if got.Refresh.Title != nil || len(got.RefreshFields()) > 0 && got.RefreshFields()[0].Offered {
				t.Fatal("conflicting/incomplete inventory offered a title", got.Refresh)
			}
			if mode == "failed" && got.Refresh.Resolution.Outcomes[1].Failure == "" {
				t.Fatal("provider failure hidden")
			}
		})
	}
}

func TestPublishedTitleIdentityRefusals(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base := publishedTitleIdentityFixture(t, s, 1)
	for _, mode := range []string{"path", "hash", "approval", "recording-consent", "inventory-consent", "note", "revision", "binding", "inventory", "position", "approved-metadata", "identifier", "imported-identifier", "fingerprint", "observation", "broken-winner", "broken-outcome", "conflicting-outcome", "manual"} {
		t.Run(mode, func(t *testing.T) {
			body, _ := json.Marshal(base)
			var j Job
			json.Unmarshal(body, &j)
			a := j.AcceptedRecordingIdentity
			switch mode {
			case "path":
				a.Binding.Source = "old.flac"
			case "hash":
				a.Binding.SourceHash = "old"
			case "approval":
				j.ApprovedSourceHash = "old"
			case "recording-consent":
				a.RecordingAt = time.Time{}
			case "inventory-consent":
				a.EditionAt = time.Time{}
			case "note":
				a.InventoryNote = " "
			case "revision":
				a.Revision = 0
			case "binding":
				a.Binding.Observation = strings.Repeat("0", 64)
			case "inventory":
				a.Inspection.Preview.Layout.Positions[1].Recording = secondRecordingID
			case "position":
				j.Approved.Tags["TRACKNUMBER"] = []string{"2/3"}
			case "approved-metadata":
				delete(j.Approved.Tags, "ARTIST")
			case "identifier":
				j.Approved.Tags["MUSICBRAINZ_TRACKID"] = []string{mbOther}
			case "imported-identifier":
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbOther}
			case "fingerprint":
				j.AcoustID = &Fingerprint{At: time.Now(), SourceHash: j.SourceHash, Results: []Match{{Recordings: []string{mbOther}}}}
			case "observation":
				j.MusicBrainz = &Evidence{At: time.Now(), SourceHash: j.SourceHash, Identifiers: Identifiers{Recording: mbOther}}
			case "broken-winner":
				j.FieldSources["TITLE"] = "MusicBrainz"
			case "broken-outcome":
				j.TitleResolution.Outcomes[1].Eligibility = "eligible"
			case "conflicting-outcome":
				var release mbRelease
				json.Unmarshal([]byte(acceptedRelationshipWire()), &release)
				e := evidence(release, Identifiers{Release: mbReleaseID, ReleaseTrack: a.Binding.ReleaseTrack, Recording: mbOther})
				e.SourceHash, e.At, e.RecordingID = j.SourceHash, time.Now(), mbOther
				j.FieldSources["TITLE"] = "iTunes"
				j.TitleResolution.Outcomes[1] = TitleOutcome{Source: "MusicBrainz", Eligibility: "eligible", Attempt: "succeeded", MusicBrainz: &TitleChoice{Evidence: e, Note: "Separate title", At: time.Now()}}
			case "manual":
				j.FieldSources["TITLE"] = "manual"
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if err := s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err == nil || len(*calls) != 0 {
				t.Fatal("malformed or conflicting authority requested a title", mode, err)
			}
		})
	}
}

func TestPublishedTitleIdentityStale(t *testing.T) {
	for _, mode := range []string{"admission", "pacing", "late-response", "retry", "apply-note", "apply-consent", "apply-revision", "apply-source", "apply-output"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := publishedAcceptedRelationships(t, s)
			change := func() {
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.InventoryNote','changed without revision') WHERE id=?`, j.ID); err != nil {
					t.Error(err)
				}
			}
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), func(string) {
				if mode == "late-response" {
					change()
				}
			})
			order := strings.Join(s.Settings().Priority, "|")
			if mode == "retry" {
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					*calls = append(*calls, "release")
					change()
					return &http.Response{StatusCode: 500, Body: recordingSearchResponse("").Body}, nil
				})
			}
			if mode == "admission" || mode == "pacing" {
				var release func()
				if mode == "admission" {
					first, _ := s.metadataJob(t.Context())
					second, _ := s.metadataJob(t.Context())
					release = func() { first(); second() }
				} else {
					s.MusicBrainz.interval, s.MusicBrainz.next = time.Second, time.Now().Add(time.Second)
					release = func() {}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- s.PreviewPriorityTitleRefresh(ctx, j.ID, j.Revision, order) }()
				deadline := time.Now().Add(2 * time.Second)
				for {
					got := jobAt(t, s, j.Source)
					ready := got.Refresh != nil
					if mode == "pacing" {
						ready = len(s.MusicBrainz.dispatch) != 0
					}
					if ready {
						break
					}
					if time.Now().After(deadline) {
						release()
						t.Fatal("preview did not enter wait")
					}
					time.Sleep(time.Millisecond)
				}
				change()
				release()
				if err := <-result; err == nil || len(*calls) != 0 {
					t.Fatal("changed authority crossed wait", err, *calls)
				}
				return
			}
			err := s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, order)
			got := jobAt(t, s, j.Source)
			if mode == "late-response" || mode == "retry" {
				if err == nil || len(*calls) != 1 || got.Refresh.Title != nil || len(got.RefreshFields()) != 0 {
					t.Fatal("late result or retry used changed authority", err, *calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = got
			switch mode {
			case "apply-note":
				change()
			case "apply-consent":
				_, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.EditionAt',?) WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), j.ID)
			case "apply-revision":
				err = s.save(&j)
			case "apply-source":
				err = os.WriteFile(src, []byte("changed synthetic source"), 0600)
			case "apply-output":
				err = s.output.WriteFile(j.Owned[0].Path, []byte("external output"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := jobAt(t, s, j.Source)
			if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Separate original title", true) == nil {
				t.Fatal("stale title authority applied")
			}
			got = jobAt(t, s, j.Source)
			if got.Title != nil || !reflect.DeepEqual(got.Approved, before.Approved) || got.State == "queued" {
				t.Fatal("rejected apply changed approval")
			}
		})
	}
}

func TestPublishedTitleIdentitySourceLifecycle(t *testing.T) {
	for _, mode := range []string{"upgrade-identity-only", "link-identity-only", "upgrade-reviewed", "link-reviewed"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := publishedAcceptedRelationships(t, s)
			acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			reviewed := strings.HasSuffix(mode, "reviewed")
			if reviewed {
				j = previewPriority(t, s, j)
				if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Independent original title", true); err != nil {
					t.Fatal(err)
				}
				j = publishTitleIdentity(t, s, j)
			}
			accepted, title := j.AcceptedRecordingIdentity, j.Title
			if strings.HasPrefix(mode, "upgrade") {
				if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"New synthetic source version"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				bytes, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(s.InputPath, "linked.flac"), bytes, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				linked := jobAt(t, s, "linked.flac")
				if err := s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Independent same-identity link"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, linked.Source)
			}
			if j.PriorityTitleRefreshable() {
				t.Fatal("retained evidence approved the new source")
			}
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Separate current-source approval", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = publishTitleIdentity(t, s, j)
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if !reviewed {
				if s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")) == nil || len(*calls) != 0 {
					t.Fatal("old-source identity alone authorized a new-source request")
				}
				return
			}
			if !j.PriorityTitleRefreshable() || !j.TitleRefreshable() || !j.RelationshipRefreshable() || !reflect.DeepEqual(j.Title, title) || !reflect.DeepEqual(j.AcceptedRecordingIdentity, accepted) {
				t.Fatal("historical separate title review lost authority", j.CanPriorityTitleRefresh())
			}
			j = previewPriority(t, s, j)
			if len(*calls) != 1 || j.RefreshFields()[0].Offered {
				t.Fatal("legacy equal title failed or gained provenance")
			}
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal("historical separate title review lost relationship lookup", err)
			}
			j = jobAt(t, s, j.Source)
			if len(j.RefreshFields()) != 3 || !reflect.DeepEqual(j.Title, title) {
				t.Fatal("historical relationship preview lost fields or changed title authority")
			}
			// The named title action keeps the original accepted reference when
			// independently applying a later changed title on a new source.
			wire := strings.ReplaceAll(acceptedRelationshipWire(), "Observed <position>", "Later original title")
			acceptedRelationshipTransport(t, s, wire, nil)
			if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "New independent title evidence", true); err != nil {
				t.Fatal(err)
			}
			j = publishTitleIdentity(t, s, j)
			if j.Title.Authority != title.Authority || !j.RelationshipRefreshable() {
				t.Fatal("named refresh lost exact retained identity reference")
			}
			if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), map[string][]string{"TITLE": {"Different performance"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			j = identityApprove(t, s, j, false)
			j = publishTitleIdentity(t, s, j)
			if j.AcceptedRecordingIdentity != nil || j.Title != nil || j.PriorityTitleRefreshable() || j.RelationshipRefreshable() {
				t.Fatal("different identity inherited title authority")
			}
		})
	}
}

func padTitleIdentityJob(t *testing.T, j *Job, gap int) {
	t.Helper()
	j.Approved.Tags["COMMENT"] = make([]string, 9)
	body, err := json.Marshal(jobForSave(*j))
	if err != nil {
		t.Fatal(err)
	}
	remaining := MaxInitialRecordBytes - len(body) - gap
	for n := range j.Approved.Tags["COMMENT"] {
		count := min(remaining, 60000)
		j.Approved.Tags["COMMENT"][n] = strings.Repeat("x", count)
		remaining -= count
	}
}

func TestPublishedTitleIdentityCapacity(t *testing.T) {
	for _, phase := range []string{"admission", "result", "apply"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedTitleIdentityFixture(t, s, 1)
			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if phase == "apply" {
				j = previewPriority(t, s, j)
			}
			if phase == "result" {
				calls = acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), func(string) {
					current := jobAt(t, s, j.Source)
					padTitleIdentityJob(t, &current, 200)
					body, _ := json.Marshal(current)
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
						t.Error(err)
					}
				})
			} else {
				gap := 200
				if phase == "admission" {
					gap = -1
				}
				padTitleIdentityJob(t, &j, gap)
				if phase == "apply" {
					j.Refresh.Revision = j.Revision + 1
				}
				if phase == "admission" {
					saveLegacyOversizedRecording(t, s, &j)
				} else if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			if phase == "apply" {
				err = s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, strings.Repeat("e", 2000), true)
			} else {
				err = s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
			}
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(MaxInitialRecordBytes)) {
				t.Fatal("capacity overflow accepted or hidden", phase, err)
			}
			got := jobAt(t, s, j.Source)
			if got.Title != nil || got.State != "published" || got.Approved.Value("TITLE") != j.Approved.Value("TITLE") || !reflect.DeepEqual(got.AcceptedRecordingIdentity, j.AcceptedRecordingIdentity) {
				t.Fatal("capacity refusal changed title or truncated identity")
			}
			if phase == "admission" && len(*calls) != 0 || phase != "admission" && len(*calls) != 1 {
				t.Fatal("capacity boundary bypassed", *calls)
			}
		})
	}
}

func TestPublishedTitleIdentityPriorityAndRetention(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := publishedTitleIdentityFixture(t, s, 1)
	candidate := Candidate{Store: "JP", TrackID: 30, CollectionID: 20, Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000, Title: j.Approved.Value("TITLE")}
	decision := &ITunesTitleChoice{Selection: Selection{Candidate: candidate, UniqueTrack: true, SourceHash: j.SourceHash, At: time.Now()}, Note: "Separate iTunes original title", At: time.Now()}
	j.TitleResolution.Outcomes[0] = TitleOutcome{Source: "iTunes", Eligibility: "eligible", Attempt: "succeeded", ITunes: decision}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
	itCalls := 0
	itTitle, fail := candidate.Title, false
	s.Catalogue.limit = 1000
	s.Catalogue.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		itCalls++
		if r.URL.Path != "/lookup" || r.URL.Query().Get("id") != "20" || r.URL.Query().Get("country") != "JP" {
			t.Error("wrong iTunes identity", r.URL)
		}
		if fail {
			return &http.Response{StatusCode: 403, Body: recordingSearchResponse("").Body}, nil
		}
		body, _ := json.Marshal(map[string]any{"results": []itunesResult{
			{WrapperType: "collection", CollectionID: 20, CollectionName: "Album", ArtistName: "Artist", TrackCount: 3},
			{WrapperType: "track", Kind: "song", TrackID: 30, CollectionID: 20, TrackName: itTitle, ArtistName: "Artist", CollectionName: "Album", DiscNumber: 1, DiscCount: 1, TrackNumber: 1, TrackCount: 3, TrackTimeMillis: 1000},
		}})
		return recordingSearchResponse(string(body)), nil
	})}
	j = previewPriority(t, s, j)
	if itCalls != 1 || len(*calls) != 0 || j.RefreshFields()[0].Offered || j.Refresh.Resolution.Outcomes[1].Attempt != "unqueried" || j.Title != nil {
		t.Fatal("unchanged higher-priority title queried lower identity or gained provenance")
	}
	fail = true
	j = previewPriority(t, s, j)
	if itCalls != 2 || len(*calls) != 1 || j.Refresh.Resolution.Provider != "MusicBrainz" || j.Refresh.Resolution.Outcomes[0].Failure == "" {
		t.Fatal("accepted fallback lost priority/failure visibility")
	}
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "New independent MusicBrainz original title", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	title := j.Title
	j.State = "published" // Saved-state fixture; the audio lifecycle test runs the worker.
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	fail, itTitle = false, "New iTunes original title"
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	j = previewPriority(t, s, j)
	if j.Refresh.Resolution.Provider != "MusicBrainz" || j.RefreshFields()[0].Offered || itCalls != 2 || len(*calls) != 2 {
		t.Fatal("unchanged higher-priority accepted title queried iTunes or gained provenance")
	}
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	j = previewPriority(t, s, j)
	if len(*calls) != 2 || j.Refresh.Resolution.Provider != "iTunes" {
		t.Fatal("iTunes winner requested lower identity")
	}
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "New independent iTunes original title", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(title, j.Title) || !j.RelationshipRefreshable() || j.TitleRefreshable() {
		t.Fatal("iTunes switch lost retained separate MusicBrainz decision", j.CanRelationshipRefresh())
	}
	// A changed reference, missing title consent or malformed historical review
	// cannot fall back to accepted identity after a later provider switch.
	for _, mode := range []string{"reference", "title-consent", "historical-outcome", "retained-consent-with-valid-legacy", "changed-retained-evidence", "changed-retained-consent"} {
		body, _ := json.Marshal(j)
		var broken Job
		json.Unmarshal(body, &broken)
		switch mode {
		case "reference":
			broken.Title.Authority = strings.Repeat("0", 64)
		case "title-consent":
			broken.Title.At = time.Time{}
		case "changed-retained-evidence":
			broken.AcceptedRecordingIdentity.InventoryNote = "Changed retained written evidence"
		case "changed-retained-consent":
			broken.AcceptedRecordingIdentity.EditionAt = time.Now().UTC()
		case "historical-outcome":
			broken.TitleResolution.Outcomes[1].Eligibility = "eligible"
		case "retained-consent-with-valid-legacy":
			legacy := *broken.Title
			broken.TitleResolution.Outcomes[1] = TitleOutcome{Source: "MusicBrainz", Eligibility: "eligible", Attempt: "succeeded", MusicBrainz: &legacy}
			broken.Title.At = time.Time{}
		}
		if _, err := broken.PublishedRelationshipIdentity(); err == nil {
			t.Fatal("broken retained authority gained accepted fallback", mode)
		}
	}
	// Manual protection applies even with both valid lookup authorities.
	j.FieldSources["TITLE"] = "manual"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")) == nil || itCalls != 3 || len(*calls) != 2 {
		t.Fatal("manual title was queried")
	}
}
