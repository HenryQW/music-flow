package flow

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func publishedTitle(t *testing.T, s *Store) (Job, string, *fakeMusicBrainz) {
	t.Helper()
	j, src, f := checkedTitle(t, s)
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Original booklet and listening", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Same edition and recording", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || !j.TitleRefreshable() {
		t.Fatal(j.Message, j.CanTitleRefresh())
	}
	return j, src, f
}

func offerTitle(t *testing.T, f *fakeMusicBrainz, title string) {
	t.Helper()
	r := titleRelease(t)
	r.Media[0].Tracks[0].Title = title
	f.respond(func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/ws/2/release/"+mbReleaseID {
			t.Error("refresh did not use the accepted release", req.URL.Path)
		}
		json.NewEncoder(w).Encode(r)
		return true
	})
}

func TestTitleRefreshSavedEligibility(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Job)
		allowed bool
	}{
		{"older accepted evidence", func(j *Job) { j.Title.Evidence.SourceHash = "older source" }, true},
		{"different input identifiers", func(j *Job) { j.Proposed.Tags = map[string][]string{} }, true},
		{"source not approved", func(j *Job) { j.ApprovedSourceHash = "older source" }, false},
		{"pending journal", func(j *Job) { j.Pending = &Journal{} }, false},
		{"not published", func(j *Job) { j.State = "review" }, false},
		{"manual", func(j *Job) { j.FieldSources["TITLE"] = "manual" }, false},
		{"missing title decision", func(j *Job) { j.Title = nil }, false},
		{"changed approved title", func(j *Job) { j.Approved.Tags["TITLE"] = []string{"Other"} }, false},
		{"position conflict", func(j *Job) { j.Approved.Tags["TRACKNUMBER"] = []string{"2/2"} }, false},
		{"invalid saved tuple", func(j *Job) { j.Title.Evidence.Release = "bad" }, false},
		{"no original credit evidence", func(j *Job) { j.Title.Note = " " }, false},
		{"failed evidence", func(j *Job) { j.Title.Evidence.Failure = "failed" }, false},
		{"unknown source duration", func(j *Job) { j.Duration = 0 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := metadata()
			m.Tags["TITLE"], m.Tags["DISCNUMBER"], m.Tags["TRACKNUMBER"] = []string{"Original <title>"}, []string{"1/1"}, []string{"1/1"}
			e := evidence(titleRelease(t), Metadata{Tags: titleTags()}.Identifiers())
			e.At, e.SourceHash = time.Now(), "source"
			j := Job{State: "published", SourceHash: "source", ApprovedSourceHash: "source", Duration: 1, Approved: &m,
				Title: &TitleChoice{Evidence: e, At: time.Now(), Note: "Booklet"}, FieldSources: map[string]string{"TITLE": "MusicBrainz"}}
			tc.change(&j)
			if err := j.CanTitleRefresh(); (err == nil) != tc.allowed {
				t.Fatal(err)
			}
		})
	}
}

func TestTitleRefreshConflictsAndFailures(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := publishedTitle(t, s)
	approved, choice := j.Approved, j.Title
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RefreshFields()[0].Offered || s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet", true) == nil {
		t.Fatal("unchanged title offered or applied")
	}
	for _, tc := range []struct {
		name   string
		change func(*mbRelease)
		status int
	}{
		{"release merged", func(r *mbRelease) { r.ID = mbOther }, 0},
		{"track missing", func(r *mbRelease) { r.Media[0].Tracks[0].ID = mbOther }, 0},
		{"recording changed", func(r *mbRelease) { r.Media[0].Tracks[0].Recording.ID = mbOther }, 0},
		{"incomplete", func(r *mbRelease) { r.Media[0].TrackCount = 2 }, 0},
		{"duplicate track", func(r *mbRelease) {
			r.Media[0].TrackCount = 2
			r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
			r.Media[0].Tracks[1].Position = 2
		}, 0},
		{"changed total", func(r *mbRelease) {
			r.Media[0].TrackCount = 2
			r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
			r.Media[0].Tracks[1].Position, r.Media[0].Tracks[1].ID = 2, mbOther
		}, 0},
		{"unknown duration", func(r *mbRelease) { r.Media[0].Tracks[0].Length = nil }, 0},
		{"duration conflict", func(r *mbRelease) { *r.Media[0].Tracks[0].Length = 4001 }, 0},
		{"padded title", func(r *mbRelease) { r.Media[0].Tracks[0].Title = " New title " }, 0},
		{"blank title", func(r *mbRelease) { r.Media[0].Tracks[0].Title = "" }, 0},
		{"provider failure", func(*mbRelease) {}, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offerTitle(t, f, "Changed title")
			if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Refresh.Title == nil {
				t.Fatal("no initial preview")
			}
			r := titleRelease(t)
			tc.change(&r)
			f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				} else {
					json.NewEncoder(w).Encode(r)
				}
				return true
			})
			if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Refresh.Title != nil || j.Refresh.Failure+j.Refresh.Conflict == "" || len(j.RefreshFields()) != 0 || !reflect.DeepEqual(j.Approved, approved) || !reflect.DeepEqual(j.Title, choice) {
				t.Fatal("conflict or failure kept actionable values or changed approval")
			}
			if err := s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet", true); err == nil {
				t.Fatal("failed preview applied")
			}
		})
	}
	// A deadline while waiting also retires the earlier actionable preview.
	offerTitle(t, f, "Changed title")
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	first, _ := s.metadataJob(t.Context())
	defer first()
	second, _ := s.metadataJob(t.Context())
	defer second()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	n := f.count()
	if err := s.PreviewTitleRefresh(ctx, j.ID, j.Revision); err == nil {
		t.Fatal("job limit bypassed")
	}
	j = mustJob(t, s)
	if f.count() != n || j.Refresh.Title != nil || j.Refresh.Failure == "" {
		t.Fatal("deadline queried or kept old preview")
	}
}

func TestTitleRefreshRaces(t *testing.T) {
	for _, priority := range []bool{false, true} {
		t.Run(map[bool]string{false: "named", true: "priority"}[priority], func(t *testing.T) { titleRefreshRaces(t, priority) })
	}
}

func titleRefreshRaces(t *testing.T, priority bool) {
	for _, during := range []bool{false, true} {
		for _, changed := range []string{"revision", "source", "output"} {
			t.Run(changed+map[bool]string{false: " before approval", true: " during request"}[during], func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, src, f := publishedTitle(t, s)
				preview := func(job Job) error {
					if priority {
						return s.PreviewPriorityTitleRefresh(t.Context(), job.ID, job.Revision, strings.Join(s.Settings().Priority, "|"))
					}
					return s.PreviewTitleRefresh(t.Context(), job.ID, job.Revision)
				}
				apply := s.ApplyTitleRefresh
				if priority {
					apply = s.ApplyPriorityTitleRefresh
				}
				output := filepath.Join(s.OutputPath, j.Owned[0].Path)
				approved := j.Approved
				mutate := func() {
					switch changed {
					case "revision":
						current := mustJob(t, s)
						if err := s.Action(current.ID, current.Revision, "rebuild"); err != nil {
							t.Error(err)
						}
					case "source":
						if err := os.WriteFile(src, []byte("changed source"), 0600); err != nil {
							t.Error(err)
						}
					case "output":
						if err := os.WriteFile(output, []byte("external edit"), 0600); err != nil {
							t.Error(err)
						}
					}
				}
				offerTitle(t, f, "New title")
				if during {
					r := titleRelease(t)
					r.Media[0].Tracks[0].Title = "New title"
					f.respond(func(w http.ResponseWriter, _ *http.Request) bool { mutate(); json.NewEncoder(w).Encode(r); return true })
					if err := preview(j); err == nil {
						t.Fatal("race accepted")
					}
				} else {
					if err := preview(j); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					mutate()
					if err := apply(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet", true); err == nil {
						t.Fatal("race approved")
					}
				}
				j = mustJob(t, s)
				if !reflect.DeepEqual(j.Approved, approved) || (during && j.Refresh.Title != nil) {
					t.Fatal("race changed approval or saved result")
				}
				if changed == "output" {
					b, _ := os.ReadFile(output)
					if j.State != "held" || string(b) != "external edit" {
						t.Fatal("external output not held and preserved")
					}
				}
			})
		}
	}
}

func TestTitleRefreshApprovalPublicationAndLifecycle(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, src, f := publishedTitle(t, s)
	sourceHash, _ := fileHash(src)
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	before, _ := os.ReadFile(output)
	approved := *j.Approved
	// Save manual and identifier decisions so refresh must preserve them too.
	j.FieldSources["ALBUM"] = "manual"
	j.Approved.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Values: []string{mbRecording}, Evidence: "Recording evidence"}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	approved = *j.Approved
	sources := j.FieldSources
	offerTitle(t, f, "New <original title>")
	n := f.count()
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision-1); err == nil || f.count() != n {
		t.Fatal("stale preview queried")
	}
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if f.count() != n+1 || j.Refresh.Title == nil || j.Refresh.Title.TrackTitle != "New <original title>" || !reflect.DeepEqual(*j.Approved, approved) {
		t.Fatal("cache bypass or preview isolation failed")
	}
	for _, tc := range []struct {
		keys      []string
		note      string
		confirmed bool
		number    int
	}{
		{[]string{"TITLE"}, "Booklet", false, j.Refresh.Number},
		{nil, "Booklet", true, j.Refresh.Number},
		{[]string{"TITLE"}, " ", true, j.Refresh.Number},
		{[]string{"TITLE"}, strings.Repeat("x", 2001), true, j.Refresh.Number},
		{[]string{"ARTIST"}, "Booklet", true, j.Refresh.Number},
		{[]string{"TITLE"}, "Booklet", true, j.Refresh.Number + 1},
	} {
		if err := s.ApplyTitleRefresh(j.ID, j.Revision, tc.number, tc.keys, tc.note, tc.confirmed); err == nil {
			t.Fatal("invalid approval accepted")
		}
		if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
			t.Fatal("refused approval saved state")
		}
	}
	if err := s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "New booklet evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if b, _ := os.ReadFile(output); !reflect.DeepEqual(b, before) {
		t.Fatal("approval changed output before validation")
	}
	if j.State != "queued" || j.Title.Note != "New booklet evidence" || j.Title.Evidence.TrackTitle != "New <original title>" || !reflect.DeepEqual(j.FieldSources, sources) || !reflect.DeepEqual(j.Approved.Verified, approved.Verified) {
		t.Fatal("title provenance or unrelated decisions changed")
	}
	events, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(event.Message, "New <original title>") || strings.Contains(event.Message, "New booklet evidence") {
			t.Fatal("history contains title text or written evidence")
		}
	}
	for k, v := range approved.Tags {
		if k != "TITLE" && !reflect.DeepEqual(j.Approved.Tags[k], v) {
			t.Fatal("changed", k)
		}
	}
	s.Close()
	s = reopen()
	s.MusicBrainz.Base, s.Catalogue.Base = "http://127.0.0.1:1", "http://127.0.0.1:1"
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	m, err := readMetadata(output)
	if err != nil || m.Value("TITLE") != "New <original title>" || m.Value("COMPOSER") != "Original composer" {
		t.Fatal(m, err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || f.count() != n+1 {
		t.Fatal("rebuild queried")
	}
	if hash, _ := fileHash(src); hash != sourceHash {
		t.Fatal("source modified")
	}
	// Same-identity upgrades use the older accepted tuple, not fresh input tags.
	if err := taglib.WriteTags(src, map[string][]string{"MUSICBRAINZ_ALBUMID": {mbOther}, "TITLE": {"New import"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.TitleRefreshable() {
		t.Fatal("new source inherited approval")
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if !j.TitleRefreshable() || j.Title.Evidence.SourceHash == j.SourceHash {
		t.Fatal("older same-identity evidence rejected")
	}
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	offerTitle(t, f, "After upgrade")
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Refresh.Title == nil || j.Refresh.Title.Release != mbReleaseID {
		t.Fatal("used fresh input tuple")
	}
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Different recording"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Refresh != nil {
		t.Fatal("changed source kept preview")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Different recording", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.Title != nil || j.TitleRefreshable() {
		t.Fatal("different identity inherited title provenance")
	}
}
