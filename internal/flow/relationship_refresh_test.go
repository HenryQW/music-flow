package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

const (
	workID            = "44444444-4444-4444-8444-444444444444"
	composerID        = "55555555-5555-4555-8555-555555555555"
	secondComposerID  = "66666666-6666-4666-8666-666666666666"
	conductorID       = "77777777-7777-4777-8777-777777777777"
	secondRecordingID = "88888888-8888-4888-8888-888888888888"
)

// These names deliberately differ from the release/recording artist credits,
// artist canonical names, source credits and each other.
func syntheticRelationships(t *testing.T) mbRecordingRelations {
	t.Helper()
	var r mbRecordingRelations
	err := json.Unmarshal([]byte(`{"id":"`+mbRecording+`","title":"Accepted performance","relations":[
{"type":"performance","type-id":"`+performanceRelation+`","direction":"forward","target-type":"work","attributes":[],"work":{"id":"`+workID+`","title":"Work <title>","relations":[
{"type":"composer","type-id":"`+composerRelation+`","direction":"backward","target-type":"artist","source-credit":"Not an artist","target-credit":"作曲 <credit>","attributes":[],"artist":{"id":"`+composerID+`","name":"Canonical composer"}},
{"type":"composer","type-id":"`+composerRelation+`","direction":"backward","target-type":"artist","attributes":[],"artist":{"id":"`+secondComposerID+`","name":"Second composer"}}]}},
{"type":"conductor","type-id":"`+conductorRelation+`","direction":"backward","target-type":"artist","source-credit":"Not conductor","target-credit":"指揮 <credit>","attributes":[],"artist":{"id":"`+conductorID+`","name":"Canonical conductor"}}
]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func offerRelationships(t *testing.T, f *fakeMusicBrainz, r mbRecordingRelations, during func()) {
	t.Helper()
	f.respond(func(w http.ResponseWriter, req *http.Request) bool {
		switch req.URL.Path {
		case "/ws/2/release/" + mbReleaseID:
			json.NewEncoder(w).Encode(titleRelease(t))
		case "/ws/2/recording/" + mbRecording:
			if req.URL.Query().Get("inc") != "artist-rels work-rels work-level-rels" || req.URL.Query().Get("fmt") != "json" || req.Header.Get("User-Agent") != userAgent {
				t.Error("wrong relationship interface", req.URL)
			}
			if during != nil {
				during()
			}
			json.NewEncoder(w).Encode(r)
		default:
			t.Error("used an unsaved identity", req.URL)
			w.WriteHeader(404)
		}
		return true
	})
}

func TestRelationshipRoles(t *testing.T) {
	for _, tc := range []struct {
		name                string
		change              func(*mbRecordingRelations)
		composer, conductor string
	}{
		{"direct exact credits", func(*mbRecordingRelations) {}, "available", "available"},
		{"missing work", func(r *mbRecordingRelations) { r.Relations = r.Relations[1:] }, "missing", "available"},
		{"missing composer", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations = []MBRelation{} }, "missing", "available"},
		{"missing conductor", func(r *mbRecordingRelations) { r.Relations = r.Relations[:1] }, "available", "missing"},
		{"multiple works", func(r *mbRecordingRelations) { r.Relations = append(r.Relations, r.Relations[0]) }, "unsupported", "available"},
		{"partial work", func(r *mbRecordingRelations) { r.Relations[0].Attributes = []string{"partial"} }, "unsupported", "available"},
		{"additional composer", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations[1].Attributes = []string{"additional"} }, "unsupported", "available"},
		{"assistant conductor", func(r *mbRecordingRelations) { r.Relations[1].Attributes = []string{"assistant"} }, "available", "unsupported"},
		{"attribute map", func(r *mbRecordingRelations) {
			r.Relations[1].AttributeValues = map[string]string{"instrument": "baton"}
		}, "available", "unsupported"},
		{"reversed work", func(r *mbRecordingRelations) { r.Relations[0].Direction = "backward" }, "conflict", "available"},
		{"reversed composer", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations[0].Direction = "forward" }, "conflict", "available"},
		{"wrong conductor type", func(r *mbRecordingRelations) { r.Relations[1].TypeID = composerRelation }, "available", "conflict"},
		{"conflicting credited names", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations[1].Artist.ID = composerID }, "conflict", "available"},
		{"incomplete work", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations = nil }, "conflict", "available"},
		{"role value limit", func(r *mbRecordingRelations) {
			base := r.Relations[0].Work.Relations[0]
			r.Relations[0].Work.Relations = nil
			for i := 0; i < 65; i++ {
				rel := base
				artist := *base.Artist
				artist.ID = fmt.Sprintf("99999999-9999-4999-8999-%012d", i)
				rel.Artist = &artist
				r.Relations[0].Work.Relations = append(r.Relations[0].Work.Relations, rel)
			}
		}, "unsupported", "available"},
		{"writer not composer", func(r *mbRecordingRelations) {
			for i := range r.Relations[0].Work.Relations {
				r.Relations[0].Work.Relations[i].Type, r.Relations[0].Work.Relations[i].TypeID = "writer", mbOther
			}
		}, "missing", "available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := syntheticRelationships(t)
			tc.change(&r)
			e := relationshipEvidence(Evidence{}, r)
			for i, status := range []string{tc.composer, tc.conductor} {
				if e.Roles[i].Status != status || (status != "available" && len(e.Roles[i].Names) != 0) {
					t.Fatalf("partial or incorrect role: %+v", e.Roles[i])
				}
			}
			if tc.name == "direct exact credits" && (!reflect.DeepEqual(e.Roles[0].Names, []string{"作曲 <credit>", "Second composer"}) || e.Roles[1].Names[0] != "指揮 <credit>") {
				t.Fatal("credited names replaced or collapsed", e)
			}
		})
	}
}

func TestRelationshipWorkEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		change       func(*mbRecordingRelations)
	}{
		{"exact title", "available", func(*mbRecordingRelations) {}},
		{"equal target credit", "available", func(r *mbRecordingRelations) { r.Relations[0].TargetCredit = r.Relations[0].Work.Title }},
		{"no composer", "available", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations = nil }},
		{"qualified composer", "available", func(r *mbRecordingRelations) { r.Relations[0].Work.Relations[0].Attributes = []string{"additional"} }},
		{"missing", "missing", func(r *mbRecordingRelations) { r.Relations = r.Relations[1:] }},
		{"multiple", "unsupported", func(r *mbRecordingRelations) { r.Relations = append(r.Relations, r.Relations[0]) }},
		{"qualified", "unsupported", func(r *mbRecordingRelations) { r.Relations[0].Attributes = []string{"partial"} }},
		{"attribute map", "unsupported", func(r *mbRecordingRelations) {
			r.Relations[0].AttributeCredits = map[string]string{"partial": "credit"}
		}},
		{"wrong type", "conflict", func(r *mbRecordingRelations) { r.Relations[0].TypeID = composerRelation }},
		{"wrong direction", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Direction = "backward" }},
		{"wrong target", "conflict", func(r *mbRecordingRelations) { r.Relations[0].TargetType = "artist" }},
		{"ambiguous target", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Artist = r.Relations[1].Artist }},
		{"missing target", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Work = nil }},
		{"differing credit", "conflict", func(r *mbRecordingRelations) { r.Relations[0].TargetCredit = "Other title" }},
		{"empty title", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Work.Title = "" }},
		{"blank title", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Work.Title = " " }},
		{"padded title", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Work.Title += " " }},
		{"invalid title", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Work.Title = "bad\ntitle" }},
		{"invalid identifier", "conflict", func(r *mbRecordingRelations) { r.Relations[0].Work.ID = "invalid" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := syntheticRelationships(t)
			tc.change(&r)
			w := relationshipEvidence(Evidence{}, r).Work
			if w.Status != tc.status {
				t.Fatalf("work result: %+v", w)
			}
			if tc.status == "available" {
				if w.Title != "Work <title>" || w.ID != workID {
					t.Fatal("work text or identity changed", w)
				}
			} else if w.Title != "" || w.ID != "" || w.Reason == "" {
				t.Fatal("ineligible work offered", w)
			}
		})
	}
}

func publishedRelationshipTitle(t *testing.T, s *Store, winner string) (Job, string, *fakeMusicBrainz) {
	t.Helper()
	if winner == "MusicBrainz" {
		return publishedTitle(t, s)
	}
	j, src, f := checkedTitle(t, s)
	draft := form(j)
	if winner == "manual" {
		draft["TITLE"] = "Manual <title>"
	} else {
		j = priorityCandidate(t, s, j, "Store <title>")
	}
	if err := s.ReviewTitle(j.ID, j.Revision, draft, "Separate <identity> and original title", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if winner == "iTunes" {
		j = reviewPriorityITunes(t, s, j)
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Same exact edition and performance", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || j.FieldSources["TITLE"] != winner || j.Title != nil || j.TitleRefreshable() || !j.RelationshipRefreshable() {
		t.Fatal("relationship authority confused with title choice", j.Message, j.CanRelationshipRefresh())
	}
	return j, src, f
}

func TestRelationshipRefreshApprovalAndLifecycle(t *testing.T) {
	for _, winner := range []string{"MusicBrainz", "iTunes", "manual"} {
		t.Run(winner, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src, f := publishedRelationshipTitle(t, s, winner)
			resolution, title, itunesTitle := j.TitleResolution, j.Title, j.ITunesTitle
			j.FieldSources["ALBUM"] = "manual"
			j.Approved.Tags["WORK"] = []string{"Imported work"}
			j.Approved.Tags["MUSICBRAINZ_WORKID"] = []string{workID}
			j.Approved.Tags["MOVEMENTNAME"], j.Approved.Tags["MOVEMENTNUMBER"] = []string{"Imported movement"}, []string{"3"}
			j.Approved.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Values: []string{mbRecording}, Evidence: "Recording evidence"}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			approved, owned, profile, sources := j.Approved, j.Owned, j.Profile, j.FieldSources
			hash, _ := fileHash(src)
			output := filepath.Join(s.OutputPath, j.Owned[0].Path)
			before, _ := os.ReadFile(output)
			r := syntheticRelationships(t)
			offerRelationships(t, f, r, nil)
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if len(j.RefreshFields()) != 3 || !j.RefreshFields()[0].Offered || !j.RefreshFields()[1].Offered || !reflect.DeepEqual(j.Approved, approved) {
				t.Fatal("preview changed approval or missed role", j)
			}
			for _, tc := range []struct {
				keys    []string
				note    string
				consent bool
				number  int
			}{
				{nil, "Booklet", true, j.Refresh.Number}, {[]string{"COMPOSER"}, "", true, j.Refresh.Number}, {[]string{"COMPOSER"}, strings.Repeat("x", 2001), true, j.Refresh.Number},
				{[]string{"COMPOSER"}, "Booklet", false, j.Refresh.Number}, {[]string{"ARTIST"}, "Booklet", true, j.Refresh.Number},
				{[]string{"COMPOSER", "COMPOSER"}, "Booklet", true, j.Refresh.Number}, {[]string{"COMPOSER"}, "Booklet", true, j.Refresh.Number + 1},
			} {
				if s.ApplyRelationshipRefresh(j.ID, j.Revision, tc.number, tc.keys, tc.note, tc.consent) == nil {
					t.Fatal("invalid choice accepted")
				}
				if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
					t.Fatal("invalid choice saved")
				}
			}
			if s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet", true) == nil || s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"ARTIST"}, "Booklet") == nil {
				t.Fatal("cross-provider apply")
			}
			if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"COMPOSER"}, "Booklet <roles>", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if len(j.Roles) != 1 || j.Roles["COMPOSER"].Note != "Booklet <roles>" || !reflect.DeepEqual(j.Roles["COMPOSER"].Evidence.Works[0], r.Relations[0]) || !reflect.DeepEqual(j.Owned, owned) || j.Profile != profile || !reflect.DeepEqual(j.FieldSources, sources) {
				t.Fatal("evidence or unrelated decisions changed")
			}
			for k, v := range approved.Tags {
				if k != "COMPOSER" && !reflect.DeepEqual(j.Approved.Tags[k], v) {
					t.Fatal("changed", k)
				}
			}
			if !reflect.DeepEqual(j.Approved.Verified, approved.Verified) {
				t.Fatal("identifier decisions lost")
			}
			if b, _ := os.ReadFile(output); !reflect.DeepEqual(b, before) {
				t.Fatal("early publication")
			}
			s.Close()
			s = reopen()
			s.MusicBrainz.Base = "http://127.0.0.1:1"
			j = mustJob(t, s)
			if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); err != nil || ran {
				t.Fatal("cancelled role publication ran", err)
			}
			j = mustJob(t, s)
			if j.State != "skipped" || len(j.Roles) != 1 {
				t.Fatal("cancellation discarded role approval")
			}
			if b, _ := os.ReadFile(output); !reflect.DeepEqual(b, before) {
				t.Fatal("cancel changed published output")
			}
			if err := s.Action(j.ID, j.Revision, "review"); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same identity after cancellation", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || len(j.Roles) != 1 {
				t.Fatal(j.Message)
			}
			m, err := readMetadata(output)
			if err != nil || !reflect.DeepEqual(m.Tags["COMPOSER"], []string{"作曲 <credit>", "Second composer"}) || m.Value("CONDUCTOR") != approved.Value("CONDUCTOR") {
				t.Fatal("published role differs", m, err)
			}
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			if h, _ := fileHash(src); h != hash {
				t.Fatal("source changed")
			}
			// Work is independent, even when the work's composer list is unavailable.
			s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
			r.Relations[0].Work.Relations = nil
			offerRelationships(t, f, r, nil)
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			beforeWork := j
			before, _ = os.ReadFile(output)
			for _, keys := range [][]string{nil, {"WORK", "WORK"}, {"WORK", "MUSICBRAINZ_WORKID"}, {"WORK", "MOVEMENTNAME"}} {
				if s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, keys, "Work booklet", true) == nil {
					t.Fatal("invalid work selection accepted")
				}
			}
			if s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "", true) == nil || s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Booklet", false) == nil {
				t.Fatal("work needs evidence and consent")
			}
			if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Work <booklet>", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Work == nil || j.Work.Note != "Work <booklet>" || !reflect.DeepEqual(j.Work.Evidence, *beforeWork.Refresh.Relationships) || !reflect.DeepEqual(j.Roles, beforeWork.Roles) || !reflect.DeepEqual(j.Title, beforeWork.Title) || !reflect.DeepEqual(j.Approved.Verified, beforeWork.Approved.Verified) || !reflect.DeepEqual(j.FieldSources, beforeWork.FieldSources) {
				t.Fatal("work decision changed other evidence")
			}
			want := *beforeWork.Approved
			want.Tags = maps.Clone(want.Tags)
			want.Tags["WORK"] = []string{"Work <title>"}
			if !reflect.DeepEqual(*j.Approved, want) {
				t.Fatal("work changed other metadata")
			}
			if b, _ := os.ReadFile(output); !reflect.DeepEqual(b, before) {
				t.Fatal("work replaced output before validation")
			}
			work := j.Work
			s.Close()
			s = reopen()
			s.MusicBrainz.Base = "http://127.0.0.1:1"
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(j.Work, work) {
				t.Fatal("restart lost work decision", j.Message)
			}
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			m, err = readMetadata(output)
			if j.State != "published" || err != nil || m.Value("WORK") != "Work <title>" || len(m.Tags["MUSICBRAINZ_WORKID"]) != 0 || !reflect.DeepEqual(j.Work, work) {
				t.Fatal("work publication or rebuild", j.Message, err)
			}
			// A later role choice must keep both the composer and work decisions.
			s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.RefreshFields()[0].Offered {
				t.Fatal("unchanged role offered")
			}
			if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"CONDUCTOR"}, "Conductor booklet", true); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			roles := j.Roles
			if !reflect.DeepEqual(j.TitleResolution, resolution) || !reflect.DeepEqual(j.Title, title) || !reflect.DeepEqual(j.ITunesTitle, itunesTitle) {
				t.Fatal("relationship approval, restart or rebuild changed title provenance")
			}
			if h, _ := fileHash(src); h != hash {
				t.Fatal("relationship publication changed source bytes")
			}
			if !reflect.DeepEqual(j.Work, work) {
				t.Fatal("role decision replaced work evidence")
			}
			if winner == "iTunes" {
				// A later approved title changes no historical identity outcome.
				sel := j.ITunesTitle.Selection
				sel.Title, sel.At = "Refreshed store title", time.Now().UTC()
				j.Refresh = &Refresh{Number: 1, Revision: j.Revision + 1, SourceHash: j.SourceHash, At: sel.At, Provider: "iTunes", Fetched: &sel}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyRefresh(j.ID, j.Revision, 1, []string{"TITLE"}, "New original title credits"); err != nil {
					t.Fatal(err)
				}
				j = runJob(t, s)
				if !j.RelationshipRefreshable() || j.TitleRefreshable() || !reflect.DeepEqual(j.TitleResolution, resolution) {
					t.Fatal("title refresh changed relationship authority", j.CanRelationshipRefresh())
				}
				if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.Action(j.ID, j.Revision, "review"); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				m := shownMetadata(j)
				m.Tags["TITLE"] = []string{"Later manual title"}
				if err := s.Approve(j.ID, j.Revision, m, "Same identity; manual original title", true, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
				j = runJob(t, s)
				if !j.RelationshipRefreshable() || j.TitleRefreshable() || j.FieldSources["TITLE"] != "manual" || !reflect.DeepEqual(j.TitleResolution, resolution) {
					t.Fatal("manual correction changed relationship authority", j.CanRelationshipRefresh())
				}
			}
			// Same identity retains the tuple and decisions despite different new tags.
			if err := taglib.WriteTags(src, map[string][]string{"MUSICBRAINZ_ALBUMID": {mbOther}, "TITLE": {"New source"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.RelationshipRefreshable() {
				t.Fatal("unapproved upgrade eligible")
			}
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same identity", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if !reflect.DeepEqual(j.Roles, roles) || !reflect.DeepEqual(j.Work, work) {
				t.Fatal("same identity lost relationship decisions")
			}
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Refresh.Relationships.Identity.Release != mbReleaseID {
				t.Fatal("used new input tags")
			}
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Other recording"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.Work, work) || j.Approved.Value("WORK") != "Work <title>" {
				t.Fatal("identity review discarded the approval before replacement approval")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Different recording", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Roles != nil || j.Work != nil || j.RelationshipRefreshable() {
				t.Fatal("different identity inherited relationship decisions")
			}
		})
	}
}

func TestRelationshipApprovedResolutionAuthority(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := publishedRelationshipTitle(t, s, "iTunes")
	for _, tc := range []struct {
		name   string
		change func(*Job)
	}{
		{"no resolution", func(j *Job) { j.TitleResolution = nil }},
		{"draft only", func(j *Job) { j.DraftResolution, j.TitleResolution = j.TitleResolution, nil }},
		{"optional check only", func(j *Job) {
			j.MusicBrainz = &j.TitleResolution.Outcomes[1].MusicBrainz.Evidence
			j.TitleResolution = nil
		}},
		{"same text only", func(j *Job) {
			j.Approved.Tags["TITLE"] = []string{j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.TrackTitle}
			j.TitleResolution = nil
		}},

		{"imported winner", func(j *Job) { j.FieldSources["TITLE"], j.TitleResolution.Provider = "imported", "imported" }},
		{"no outcome", func(j *Job) { j.TitleResolution.Outcomes = nil }},
		{"duplicate outcome", func(j *Job) {
			j.TitleResolution.Outcomes = append(j.TitleResolution.Outcomes, j.TitleResolution.Outcomes[1])
		}},
		{"ineligible", func(j *Job) { j.TitleResolution.Outcomes[1].Eligibility = "ineligible" }},
		{"failed attempt", func(j *Job) { j.TitleResolution.Outcomes[1].Attempt = "failed" }},
		{"outcome conflict", func(j *Job) { j.TitleResolution.Outcomes[1].Reason = "Conflict" }},
		{"outcome failure", func(j *Job) { j.TitleResolution.Outcomes[1].Failure = "Failed" }},
		{"eligibility string only", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz = nil }},
		{"no note", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Note = " " }},
		{"no consent time", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.At = time.Time{} }},
		{"oversized note", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Note = strings.Repeat("x", 2001) }},
		{"no evidence time", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.At = time.Time{} }},
		{"no evidence source", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.SourceHash = "" }},
		{"failed evidence", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.Failure = "Failed" }},
		{"invalid identifiers", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.Problem = "Ambiguous" }},
		{"invalid tuple", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.ReleaseTrack = "bad" }},
		{"conflicting tuple", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.RecordingID = mbOther }},
		{"incomplete structure", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.TitleStructure = false }},
		{"missing totals", func(j *Job) {
			j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.Tracks = 0
			j.Approved.Tags["TRACKNUMBER"] = []string{"1"}
		}},
		{"position conflict", func(j *Job) { j.Approved.Tags["TRACKNUMBER"] = []string{"2/2"} }},
		{"saved identifier conflict", func(j *Job) { j.Approved.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbOther} }},
		{"saved identifier alias conflict", func(j *Job) { j.Approved.Tags["MusicBrainz Track Id"] = []string{mbOther} }},
		{"saved check conflict", func(j *Job) {
			e := j.TitleResolution.Outcomes[1].MusicBrainz.Evidence
			e.RecordingID = mbOther
			j.MusicBrainz = &e
		}},
		{"saved check total conflict", func(j *Job) {
			e := j.TitleResolution.Outcomes[1].MusicBrainz.Evidence
			e.Tracks++
			j.Approved.Tags["TRACKNUMBER"] = []string{"1"}
			j.MusicBrainz = &e
		}},
		{"saved fingerprint conflict", func(j *Job) {
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Results: []Match{{Recordings: []string{mbOther}}}}
		}},
		{"failed fingerprint retains conflict", func(j *Job) {
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Failure: "Unavailable", Results: []Match{{Recordings: []string{mbOther}}}}
		}},
		{"unknown evidence duration", func(j *Job) { j.TitleResolution.Outcomes[1].MusicBrainz.Evidence.Millis = 0 }},
		{"unknown source duration", func(j *Job) { j.Duration = 0 }},
		{"duration conflict", func(j *Job) { j.Duration = 4.001 }},
		{"unapproved source", func(j *Job) { j.ApprovedSourceHash = "older" }},
		{"no identity note", func(j *Job) { j.ApprovalNote = "" }},
		{"pending journal", func(j *Job) { j.Pending = &Journal{} }},
		{"not published", func(j *Job) { j.State = "review" }},
		{"broken winning title cannot fall back", func(j *Job) {
			j.FieldSources["TITLE"] = "MusicBrainz"
			j.TitleResolution.Provider = "MusicBrainz"
			j.Title = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(j)
			var candidate Job
			json.Unmarshal(b, &candidate)
			tc.change(&candidate)
			if err := s.save(&candidate); err != nil {
				t.Fatal(err)
			}
			n := f.count()
			if candidate.RelationshipRefreshable() || s.PreviewRelationshipRefresh(t.Context(), candidate.ID, candidate.Revision) == nil || f.count() != n {
				t.Fatal("incomplete authority allowed a relationship lookup")
			}
		})
	}
	// Optional evidence is not required. Missing identifiers and unknown or
	// unrelated-source checks cannot replace or contradict the saved decision.
	for _, change := range []func(*Job){
		func(j *Job) { delete(j.Approved.Tags, "MUSICBRAINZ_ALBUMID") },
		func(j *Job) { j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, Failure: "Unavailable"} },
		func(j *Job) {
			j.AcoustID = &Fingerprint{SourceHash: "unrelated", At: time.Now().UTC(), Results: []Match{{Recordings: []string{mbOther}}}}
		},
		func(j *Job) {
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Results: []Match{{Recordings: []string{mbRecording}}}}
		},
	} {
		b, _ := json.Marshal(j)
		var candidate Job
		json.Unmarshal(b, &candidate)
		change(&candidate)
		if err := candidate.CanRelationshipRefresh(); err != nil {
			t.Fatal("optional evidence became required", err)
		}
	}
	// Independently valid identity does not authorize a protected field.
	j.Approved.Designated = map[string]string{"COMPOSER": "uncertain", "CONDUCTOR": "identifier"}
	j.FieldSources["WORK"] = "manual"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	offerRelationships(t, f, syntheticRelationships(t), nil)
	if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	for _, field := range j.RefreshFields() {
		if field.Offered || s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{field.Key}, "Booklet", true) == nil {
			t.Fatal("protected field offered or applied", field.Key)
		}
	}
}

func TestRelationshipResolutionFreshIdentityConflicts(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := publishedRelationshipTitle(t, s, "manual")
	// Totals absent from tags still have to agree with the accepted evidence.
	j.Approved.Tags["TRACKNUMBER"] = []string{"1"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*mbRelease){
		func(r *mbRelease) { r.ID = mbOther },
		func(r *mbRelease) { r.Media[0].Tracks[0].ID = mbOther },
		func(r *mbRelease) { r.Media[0].Tracks[0].Recording.ID = mbOther },
		func(r *mbRelease) { r.Media[0].Tracks[0].Position = 2 },
		func(r *mbRelease) { r.Media[0].Tracks[0].Length = nil },
		func(r *mbRelease) { n := int64(4001); r.Media[0].Tracks[0].Length = &n },
		func(r *mbRelease) {
			r.Media[0].TrackCount = 2
			r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
			r.Media[0].Tracks[1].ID, r.Media[0].Tracks[1].Position = mbOther, 2
		},
	} {
		offerRelationships(t, f, syntheticRelationships(t), nil)
		if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		number, approved, resolution := j.Refresh.Number, j.Approved, j.TitleResolution
		r := titleRelease(t)
		change(&r)
		f.respond(func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/ws/2/release/"+mbReleaseID {
				t.Error("conflicting release allowed a recording request")
			}
			json.NewEncoder(w).Encode(r)
			return true
		})
		if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if j.Refresh.Conflict == "" || j.Refresh.Relationships != nil || !reflect.DeepEqual(j.Approved, approved) || !reflect.DeepEqual(j.TitleResolution, resolution) || s.ApplyRelationshipRefresh(j.ID, j.Revision, number, []string{"WORK"}, "Booklet", true) == nil {
			t.Fatal("conflict retained authority or changed approval")
		}
	}
}

func TestRelationshipRefreshGatesFailuresAndRetirement(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := publishedTitle(t, s)
	for _, change := range []func(*Job){
		func(j *Job) { j.Title = nil }, func(j *Job) { j.ApprovedSourceHash = "old" },
		func(j *Job) { j.Title.Evidence.Recording = mbOther }, func(j *Job) { j.ApprovalNote = "" },
		func(j *Job) { j.Title.Evidence.Media = 0; j.Approved.Tags["DISCNUMBER"] = []string{"1"} },
	} {
		b, _ := json.Marshal(j)
		var candidate Job
		json.Unmarshal(b, &candidate)
		change(&candidate)
		if candidate.RelationshipRefreshable() {
			t.Fatal("inconsistent identity allowed")
		}
	}
	// A saved optional check is not an identity decision.
	optional := j
	optional.MusicBrainz = &j.Title.Evidence
	optional.Title = nil
	if optional.RelationshipRefreshable() {
		t.Fatal("optional check established identity")
	}
	j.FieldSources["CONDUCTOR"] = "manual"
	j.Approved.Tags["WORK"] = []string{"Saved work"}
	j.Approved.Verified = map[string]Verification{"WORK": {Values: []string{"Saved work"}, Evidence: "Explicit identifier evidence"}}
	offerRelationships(t, f, syntheticRelationships(t), nil)
	for _, designation := range []string{"identifier", "uncertain"} {
		j.Approved.Designated = map[string]string{"COMPOSER": designation, "WORK": designation}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		for _, field := range j.RefreshFields() {
			if field.Offered {
				t.Fatal("designated or manual field offered")
			}
		}
		if s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Booklet", true) == nil {
			t.Fatal("protected work overwritten")
		}
	}
	delete(j.Approved.Designated, "COMPOSER")
	delete(j.Approved.Designated, "WORK")
	delete(j.FieldSources, "CONDUCTOR")
	j.FieldSources["WORK"] = "manual"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RefreshFields()[2].Offered || s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Booklet", true) == nil {
		t.Fatal("manual work overwritten")
	}
	delete(j.FieldSources, "WORK")
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*mbRecordingRelations){
		func(r *mbRecordingRelations) { r.Relations = r.Relations[1:] },
		func(r *mbRecordingRelations) { r.Relations = append(r.Relations, r.Relations[0]) },
		func(r *mbRecordingRelations) { r.Relations[0].Attributes = []string{"partial"} },
		func(r *mbRecordingRelations) { r.Relations[0].TargetCredit = "Different work credit" },
	} {
		r := syntheticRelationships(t)
		change(&r)
		offerRelationships(t, f, r, nil)
		if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if j.RefreshFields()[2].Offered || j.Approved.Value("WORK") != "Saved work" || s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Booklet", true) == nil {
			t.Fatal("unavailable work erased or replaced saved text")
		}
	}
	for _, kind := range []string{"wrong recording", "invalid name", "invalid work title", "ambiguous performance", "ambiguous composer", "ambiguous conductor", "missing list", "failure", "deadline", "rebuild", "title action"} {
		t.Run(kind, func(t *testing.T) {
			offerRelationships(t, f, syntheticRelationships(t), nil)
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			number := j.Refresh.Number
			switch kind {
			case "rebuild":
				if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
					t.Fatal(err)
				}
				j = runJob(t, s)
			case "title action":
				offerTitle(t, f, "Another title")
				if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			case "deadline":
				a, _ := s.metadataJob(t.Context())
				b, _ := s.metadataJob(t.Context())
				n := f.count()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
				err := s.PreviewRelationshipRefresh(ctx, j.ID, j.Revision)
				cancel()
				a()
				b()
				if err == nil || f.count() != n {
					t.Fatal("job limit bypassed")
				}
				j = mustJob(t, s)
			default:
				r := syntheticRelationships(t)
				switch kind {
				case "wrong recording":
					r.ID = mbOther
				case "invalid name":
					r.Relations[1].TargetCredit = "bad\nname"
				case "invalid work title":
					r.Relations[0].Work.Title = "bad\nwork"
				case "ambiguous performance":
					r.Relations[0].Artist = r.Relations[1].Artist
				case "ambiguous composer":
					r.Relations[0].Work.Relations[0].Work = &mbWork{ID: workID, Title: "Other work"}
				case "ambiguous conductor":
					r.Relations[1].Work = &mbWork{ID: workID, Title: "Other work"}
				case "missing list":
					r.Relations = nil
				}
				offerRelationships(t, f, r, nil)
				if kind == "failure" {
					f.respond(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(404); return true })
				}
				if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if j.Refresh.Failure+j.Refresh.Conflict == "" || j.Refresh.Relationships != nil {
					t.Fatal("failed response retained role values")
				}
				if kind == "wrong recording" && (j.Refresh.Conflict == "" || j.Refresh.Failure != "") {
					t.Fatal("recording mismatch must be an identity conflict, not a provider failure", j.Refresh)
				}
				if kind == "failure" && (j.Refresh.Failure == "" || j.Refresh.Conflict != "") {
					t.Fatal("provider failure must not be an identity conflict", j.Refresh)
				}
				if s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"COMPOSER", "CONDUCTOR"}, "Booklet", true) == nil {
					t.Fatal("failed response authorized role changes")
				}
			}
			if s.ApplyRelationshipRefresh(j.ID, j.Revision, number, []string{"WORK"}, "Booklet", true) == nil {
				t.Fatal("old preview revived")
			}
		})
	}
}

func TestRelationshipRefreshFileRaces(t *testing.T) {
	for _, phase := range []string{"before preview", "before approval", "during recording request", "during release request"} {
		for _, change := range []string{"source", "output", "revision"} {
			t.Run(change+" "+phase, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, src, f := publishedRelationshipTitle(t, s, "manual")
				approved := j.Approved
				output := filepath.Join(s.OutputPath, j.Owned[0].Path)
				mutate := func() {
					if change == "revision" {
						current := mustJob(t, s)
						if err := s.Action(current.ID, current.Revision, "rebuild"); err != nil {
							t.Error(err)
						}
						return
					}
					path := src
					if change == "output" {
						path = output
					}
					if err := os.WriteFile(path, []byte("external change"), 0600); err != nil {
						t.Error(err)
					}
				}
				var callback func()
				if phase == "during recording request" {
					callback = mutate
				}
				offerRelationships(t, f, syntheticRelationships(t), callback)
				if phase == "during release request" {
					if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					f.respond(func(w http.ResponseWriter, req *http.Request) bool {
						if req.URL.Path != "/ws/2/release/"+mbReleaseID {
							t.Error("changed job sent a recording request")
							w.WriteHeader(404)
							return true
						}
						mutate()
						json.NewEncoder(w).Encode(titleRelease(t))
						return true
					})
				}
				n := f.count()
				if phase == "before preview" {
					mutate()
				}
				err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision)
				if phase == "before preview" && f.count() != n {
					t.Fatal("failed entry checks sent a provider request")
				}
				if phase != "before approval" {
					if err == nil {
						t.Fatal("race accepted")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					mutate()
					if s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Booklet", true) == nil {
						t.Fatal("race applied")
					}
				}
				j = mustJob(t, s)
				if phase == "during release request" && (f.count() != n+1 || j.Refresh.Relationships != nil || j.Refresh.Failure == "" || len(j.RefreshFields()) != 0) {
					t.Fatal("release race sent another request or revived the earlier preview")
				}
				if !reflect.DeepEqual(j.Approved, approved) {
					t.Fatal("race changed approval")
				}
				if change == "output" {
					b, _ := os.ReadFile(output)
					if j.State != "held" || string(b) != "external change" {
						t.Fatal("external output not kept")
					}
				}
			})
		}
	}
}

func TestRelationshipSourceLinkAndCancellation(t *testing.T) {
	for _, winner := range []string{"MusicBrainz", "iTunes", "manual"} {
		t.Run(winner, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, old := linkPair(t, s)
			identity := evidence(titleRelease(t), Metadata{Tags: titleTags()}.Identifiers())
			identity.SourceHash, identity.At = old.SourceHash, time.Now().UTC()
			old.Title = &TitleChoice{Evidence: identity, At: time.Now().UTC(), Note: "Booklet"}
			old.FieldSources["TITLE"] = "MusicBrainz"
			old.Approved.Tags["TITLE"], old.Approved.Tags["DISCNUMBER"], old.Approved.Tags["TRACKNUMBER"] = []string{identity.TrackTitle}, []string{"1"}, []string{"1"}
			old.Approved.Tags["MUSICBRAINZ_ALBUMID"] = []string{identity.Release}
			e := relationshipEvidence(identity, syntheticRelationships(t))
			old.Roles = map[string]RoleChoice{"COMPOSER": {Evidence: e, Note: "Composer decision", At: time.Now().UTC()}}
			old.Approved.Tags["COMPOSER"] = e.Roles[0].Names
			old.Work = &WorkChoice{Evidence: e, Note: "Work decision", At: time.Now().UTC()}
			old.Approved.Tags["WORK"] = []string{e.Work.Title}
			if winner != "MusicBrainz" {
				old.TitleResolution = &TitleResolution{Provider: winner, Value: "Other title", Outcomes: []TitleOutcome{{Source: "MusicBrainz", Attempt: "succeeded", Eligibility: "eligible", MusicBrainz: old.Title}}}
				old.Title = nil
				old.FieldSources["TITLE"] = winner
				old.Approved.Tags["TITLE"] = []string{"Other title"}
			}
			old.Duration, j.Duration, old.Release = 1, 1, nil
			if err := s.save(&j, &old); err != nil {
				t.Fatal(err)
			}
			for _, cancel := range []bool{true, false} {
				if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and edition"); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(j.ID)
				old, _ = s.Get(old.ID)
				if !reflect.DeepEqual(j.Roles, old.Roles) || !reflect.DeepEqual(j.Work, old.Work) || j.RelationshipRefreshable() {
					t.Fatal("link lost evidence or approved source")
				}
				if cancel {
					if err := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); err != nil {
						t.Fatal(err)
					}
					j, _ = s.Get(j.ID)
					old, _ = s.Get(old.ID)
					if j.TitleResolution != nil || j.Roles != nil || j.Work != nil || old.Work.Note != "Work decision" || old.Roles["COMPOSER"].Note != "Composer decision" || old.State != "published" {
						t.Fatal("cancellation lost original decision or kept inherited role")
					}
				} else {
					if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same identity", true, false, false, true, j.Profile); err != nil {
						t.Fatal(err)
					}
					j, _ = s.Get(j.ID)
					// This fixture has text files. Audio publication is tested above.
					j.State = "published"
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
					if !j.RelationshipRefreshable() || !reflect.DeepEqual(j.TitleResolution, old.TitleResolution) || !reflect.DeepEqual(j.Roles, old.Roles) || !reflect.DeepEqual(j.Work, old.Work) {
						t.Fatal("approved link lost role provenance", j.CanRelationshipRefresh())
					}
					if s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true) == nil {
						t.Fatal("later approval allowed cancellation")
					}
				}
			}
		})
	}
}

func TestRelationshipDistinctRecordingsAndReleaseTracks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	first, src, f := publishedTitle(t, s)
	r := titleRelease(t)
	r.Media[0].TrackCount = 2
	r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
	r.Media[0].Tracks[1].ID, r.Media[0].Tracks[1].Position, r.Media[0].Tracks[1].Recording.ID = mbOther, 2, secondRecordingID
	first.Approved.Tags["TRACKNUMBER"] = []string{"1/2"}
	e := evidence(r, first.Title.Evidence.Identifiers)
	e.At, e.SourceHash = time.Now().UTC(), first.SourceHash
	first.Title.Evidence = e
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID, second.Revision, second.Source, second.Owned = 0, 0, "second.flac", nil
	b, _ := os.ReadFile(src)
	if err := os.WriteFile(filepath.Join(s.InputPath, second.Source), b, 0600); err != nil {
		t.Fatal(err)
	}
	m := metadata()
	m.Tags["TITLE"], m.Tags["DISCNUMBER"], m.Tags["TRACKNUMBER"] = []string{e.TrackTitle}, []string{"1/1"}, []string{"2/2"}
	second.Approved = &m
	ids := e.Identifiers
	ids.ReleaseTrack, ids.Recording = mbOther, secondRecordingID
	e = evidence(r, ids)
	e.At, e.SourceHash = time.Now().UTC(), second.SourceHash
	second.Title = &TitleChoice{Evidence: e, At: time.Now().UTC(), Note: "Second performance"}
	if err := s.save(&second); err != nil {
		t.Fatal(err)
	}
	f.respond(func(w http.ResponseWriter, req *http.Request) bool {
		if strings.HasPrefix(req.URL.Path, "/ws/2/release/") {
			json.NewEncoder(w).Encode(r)
			return true
		}
		rels := syntheticRelationships(t)
		if req.URL.Path == "/ws/2/recording/"+secondRecordingID {
			rels.ID = secondRecordingID
			rels.Relations[0].Work.Relations[0].TargetCredit = "Other performance composer credit"
			rels.Relations[1].TargetCredit = "Other conductor"
		} else if req.URL.Path != "/ws/2/recording/"+mbRecording {
			t.Error("unexpected recording", req.URL.Path)
		}
		json.NewEncoder(w).Encode(rels)
		return true
	})
	for _, j := range []Job{first, second} {
		if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Get(j.ID)
		if got.Refresh.Relationships == nil || got.Refresh.Relationships.Identity.Identifiers != j.Title.Evidence.Identifiers {
			t.Fatal("release-track identity collapsed", got.Message)
		}
		want := "指揮 <credit>"
		if j.ID == second.ID {
			want = "Other conductor"
		}
		if got.RefreshFields()[1].Fetched != want {
			t.Fatal("relationship from another recording")
		}
	}
	// The same recording at another release position still keeps its own tuple.
	r.Media[0].Tracks[1].Recording.ID = mbRecording
	second, _ = s.Get(second.ID)
	ids.Recording = mbRecording
	e = evidence(r, ids)
	e.At, e.SourceHash = time.Now().UTC(), second.SourceHash
	second.Title.Evidence = e
	if err := s.save(&second); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewRelationshipRefresh(t.Context(), second.ID, second.Revision); err != nil {
		t.Fatal(err)
	}
	second, _ = s.Get(second.ID)
	if second.Refresh.Relationships.Identity.ReleaseTrack != mbOther || second.RefreshFields()[1].Fetched != "指揮 <credit>" {
		t.Fatal("shared recording collapsed release tracks")
	}
}

func TestRefreshWaitRechecksBeforeRequest(t *testing.T) {
	for _, provider := range []string{"iTunes", "MusicBrainz", "MusicBrainz relationships"} {
		for _, change := range []string{"cancel", "revision", "source", "output"} {
			t.Run(provider+" "+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, src, mb := publishedTitle(t, s)
				it := newFakeITunes(t)
				s.Catalogue.Base = it.URL
				j.Selected = &Selection{SourceHash: j.SourceHash, Candidate: Candidate{Store: "HK", TrackID: 1721464906, CollectionID: 1721464893}}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				offerTitle(t, mb, "Changed title")
				if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				preview := s.PreviewRefresh
				if provider == "MusicBrainz" {
					preview = s.PreviewTitleRefresh
				}
				if provider == "MusicBrainz relationships" {
					preview = s.PreviewRelationshipRefresh
				}
				a, _ := s.metadataJob(t.Context())
				defer a()
				b, _ := s.metadataJob(t.Context())
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				result := make(chan error, 1)
				n := mb.count() + it.count()
				go func() { result <- preview(ctx, j.ID, j.Revision) }()
				var current Job
				for {
					current = mustJob(t, s)
					if current.Revision != j.Revision {
						break
					}
					if ctx.Err() != nil {
						b()
						t.Fatal("preview did not retire its predecessor")
					}
					time.Sleep(time.Millisecond)
				}
				switch change {
				case "cancel":
					cancel()
				case "revision":
					if err := s.Action(current.ID, current.Revision, "rebuild"); err != nil {
						b()
						t.Fatal(err)
					}
				default:
					path := src
					if change == "output" {
						path = filepath.Join(s.OutputPath, j.Owned[0].Path)
					}
					if err := os.WriteFile(path, []byte("changed while waiting"), 0600); err != nil {
						b()
						t.Fatal(err)
					}
				}
				b()
				if err := <-result; err == nil || mb.count()+it.count() != n {
					t.Fatal("stale or cancelled preview sent a request", err)
				}
				current = mustJob(t, s)
				if current.Refresh.Title != nil || current.Refresh.Fetched != nil || current.Refresh.Relationships != nil || current.Refresh.Failure == "" || !reflect.DeepEqual(current.Approved, j.Approved) {
					t.Fatal("wait failure revived a preview or changed approval")
				}
				if change == "output" {
					b, _ := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
					if current.State != "held" || string(b) != "changed while waiting" {
						t.Fatal("external output was not held and preserved")
					}
				}
			})
		}
	}
}
