package flow

import (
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

func titleRelease(t *testing.T) mbRelease {
	t.Helper()
	var r mbRelease
	if err := json.Unmarshal([]byte(`{"id":"`+mbReleaseID+`","title":"Edition","media":[{"position":1,"track-count":1,"tracks":[{"id":"`+mbTrack+`","title":"Original <title>","position":1,"length":1000,"artist-credit":[{"name":"Composer, not artist"}],"recording":{"id":"`+mbRecording+`","title":"Recording title, not the release-track title"}}]}]}`), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func titleTags() map[string][]string {
	return map[string][]string{"TITLE": {"Imported title"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"},
		"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording},
		"COMPOSER": {"Original composer"}, "WORK": {"Original work"}, "GENRE": {"Original genre"}}
}

func TestTitleEligibility(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   func(*mbRelease, *Job)
		eligible bool
	}{
		{"exact", func(*mbRelease, *Job) {}, true},
		{"three seconds", func(_ *mbRelease, j *Job) { j.Duration = 4 }, true},
		{"over three seconds", func(_ *mbRelease, j *Job) { j.Duration = 4.001 }, false},
		{"unknown source duration", func(_ *mbRelease, j *Job) { j.Duration = 0 }, false},
		{"unknown track duration", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].Length = nil }, false},
		{"other release", func(r *mbRelease, _ *Job) { r.ID = mbOther }, false},
		{"other release track", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].ID = mbOther }, false},
		{"other recording", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].Recording.ID = mbOther }, false},
		{"repeated imported identifier", func(_ *mbRelease, j *Job) {
			j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording, mbRecording}
		}, false},
		{"missing imported identifier", func(_ *mbRelease, j *Job) { delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID") }, false},
		{"repeated release track", func(r *mbRelease, _ *Job) {
			r.Media[0].TrackCount = 2
			r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
			r.Media[0].Tracks[1].Position = 2
		}, false},
		{"repeated position", func(r *mbRelease, _ *Job) {
			r.Media[0].TrackCount = 2
			r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
			r.Media[0].Tracks[1].ID = mbOther
		}, false},
		{"repeated disc", func(r *mbRelease, _ *Job) { r.Media = append(r.Media, r.Media[0]) }, false},
		{"incomplete listing", func(r *mbRelease, _ *Job) { r.Media[0].TrackCount = 2 }, false},
		{"invalid disc", func(r *mbRelease, _ *Job) { r.Media[0].Position = 0 }, false},
		{"invalid track", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].Position = 0 }, false},
		{"reviewed position conflict", func(_ *mbRelease, j *Job) { j.Draft = map[string]string{"TRACKNUMBER": "2/2"} }, false},
		{"imported position conflict", func(_ *mbRelease, j *Job) {
			j.Proposed.Tags["TRACKNUMBER"] = []string{"2/2"}
			j.Draft = map[string]string{"TRACKNUMBER": "1/1"}
		}, false},
		{"same recording at two positions", func(r *mbRelease, j *Job) {
			r.Media[0].TrackCount = 2
			r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
			r.Media[0].Tracks[1].ID, r.Media[0].Tracks[1].Position = mbOther, 2
			j.Proposed.Tags["TRACKNUMBER"] = []string{"1/2"}
		}, true},
		{"surrounding spaces", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].Title = " Original title " }, false},
		{"surrounding Unicode whitespace", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].Title = "\u00a0Original title\u2003" }, false},
		{"blank title", func(r *mbRelease, _ *Job) { r.Media[0].Tracks[0].Title = " " }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := titleRelease(t)
			j := Job{SourceHash: "source", Duration: 1, Proposed: Metadata{Tags: titleTags()}}
			ids := j.Proposed.Identifiers()
			tc.change(&r, &j)
			e := evidence(r, ids)
			e.At, e.SourceHash = time.Now(), j.SourceHash
			j.MusicBrainz = &e
			if problem := j.TitleProblem(); (problem == "") != tc.eligible {
				t.Fatalf("eligible=%v: %s", tc.eligible, problem)
			}
		})
	}
}

func checkedTitle(t *testing.T, s *Store) (Job, string, *fakeMusicBrainz) {
	t.Helper()
	src := source(t, s, "flac")
	if err := taglib.WriteTags(src, titleTags(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := newFakeMusicBrainz(t)
	r := titleRelease(t)
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool { json.NewEncoder(w).Encode(r); return true })
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	j := mustJob(t, s)
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Shown("TITLE") != "Imported title" || j.DraftTitle != nil || j.TitleProblem() != "" {
		t.Fatal("check selected a title or failed eligibility")
	}
	return j, src, f
}

func shownMetadata(j Job) Metadata {
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	return m
}

func TestTitleReviewConsentManualAndStale(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, src, f := checkedTitle(t, s)
	for _, tc := range []struct {
		rev     int
		note    string
		consent bool
	}{
		{j.Revision, "", true}, {j.Revision, "Booklet", false}, {j.Revision - 1, "Booklet", true}, {j.Revision, strings.Repeat("x", 2001), true},
	} {
		if err := s.ReviewTitle(j.ID, tc.rev, nil, tc.note, tc.consent); err == nil {
			t.Fatal("invalid review accepted")
		}
		if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
			t.Fatal("refusal changed the review")
		}
	}
	// A candidate alone cannot supply or verify a title, even when it has priority.
	j.Selected = &Selection{Candidate: Candidate{Title: "Store title", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Artist: j.Proposed.Value("ARTIST"), Album: j.Proposed.Value("ALBUM")}, AlbumArtist: j.Proposed.Value("ALBUMARTIST"), SourceHash: j.SourceHash}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if j.Default("TITLE") != "Imported title" {
		t.Fatal("unverified iTunes title selected")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err == nil {
		t.Fatal("candidate replaced written identity evidence")
	}
	if err := s.ReviewTitle(j.ID, j.Revision, map[string]string{"TITLE": "Manual title"}, "Booklet and listening evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Shown("TITLE") != "Manual title" || j.DraftTitle == nil || f.count() != 1 {
		t.Fatal("manual priority or no-request rule lost")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Manual original credit", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.FieldSources["TITLE"] != "manual" || j.Title != nil || j.Approved.Value("TITLE") != "Manual title" || len(j.Approved.Verified) != 0 {
		t.Fatal("manual approval changed provenance or verified identifiers")
	}
	// New bytes without a saved approval must clear the title decision.
	j.Approved, j.DraftTitle, j.State = nil, &TitleChoice{Note: "Old decision"}, "review"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"New source title"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Booklet", true); err == nil {
		t.Fatal("unscanned bytes accepted")
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := mustJob(t, s); got.DraftTitle != nil || got.Default("TITLE") != "New source title" {
		t.Fatal("new source kept unapproved title")
	}
}

func TestTitleApprovalPublicationAndSnapshot(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, src, f := checkedTitle(t, s)
	before, _ := fileHash(src)
	if err := s.ReviewTitle(j.ID, j.Revision, form(j), "Booklet confirms edition, position and original title; listening confirms recording", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	choice := j.DraftTitle
	if j.Shown("TITLE") != "Original <title>" || j.Approved != nil || j.State != "review" {
		t.Fatal("title not proposed, or approved early")
	}
	bad := shownMetadata(j)
	bad.Tags["TRACKNUMBER"] = []string{"2/2"}
	if err := s.Approve(j.ID, j.Revision, bad, "Booklet", false, false, false, true, j.Profile); err == nil {
		t.Fatal("position changed after title review")
	}
	if err := s.Approve(j.ID, j.Revision-1, shownMetadata(j), "Booklet", false, false, false, true, j.Profile); err == nil {
		t.Fatal("stale approval accepted")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Booklet and listening", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.FieldSources["TITLE"] != "MusicBrainz" || !reflect.DeepEqual(j.Title, choice) || j.DraftTitle != nil || j.MusicBrainz != nil || len(j.Approved.Verified) != 0 {
		t.Fatal("title provenance or identifier separation lost")
	}
	preview := j
	preview.Refresh = &Refresh{Revision: j.Revision, Fetched: &Selection{Candidate: Candidate{Title: "Unverified new iTunes title"}}}
	for _, field := range preview.RefreshFields() {
		if field.Key == "TITLE" && (field.Offered || !strings.Contains(field.Reason, "MusicBrainz")) {
			t.Fatal("MusicBrainz title was offered for iTunes refresh or its source was lost")
		}
	}
	for k, v := range j.Proposed.Tags {
		if k != "TITLE" && !reflect.DeepEqual(j.Approved.Tags[k], v) {
			t.Fatalf("title changed %s", k)
		}
	}
	s.Close()
	s = reopen()
	// Requests cannot occur at approval, publication or rebuild, even after restart.
	s.MusicBrainz.Base, s.Catalogue.Base = "http://127.0.0.1:1", "http://127.0.0.1:1"
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	got, err := readMetadata(output)
	if err != nil || got.Value("TITLE") != "Original <title>" || got.Value("ARTIST") != j.Proposed.Value("ARTIST") || got.Value("COMPOSER") != "Original composer" || got.Value("MUSICBRAINZ_TRACKID") != "" {
		t.Fatalf("published metadata: %v %v", got, err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if !reflect.DeepEqual(j.Title, choice) || f.count() != 1 {
		t.Fatal("rebuild lost title snapshot or queried")
	}
	if h, _ := fileHash(src); h != before {
		t.Fatal("source changed")
	}
	// Same identity keeps the approved title even when imported text changes.
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed source title"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Default("TITLE") != choice.Evidence.TrackTitle || !reflect.DeepEqual(j.Title, choice) {
		t.Fatal("changed source lost saved title")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Default("TITLE") != "Changed source title" || j.DraftTitle != nil {
		t.Fatal("different identity used earlier title")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, false, nil, ""); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Same recording and exact edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if !reflect.DeepEqual(j.Title, choice) {
		t.Fatal("same-identity approval lost provenance")
	}
	// A different-identity approval removes it; existing output stays until publication.
	oldBytes, _ := os.ReadFile(output)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Other recording"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Other recording evidence"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Other recording evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Title != nil || j.Approved.Value("TITLE") != "Other recording" {
		t.Fatal("different approval retained title provenance")
	}
	if b, _ := os.ReadFile(output); !reflect.DeepEqual(b, oldBytes) {
		t.Fatal("approval changed existing output")
	}
}

func TestTitleApprovalRejectsLaterCheckConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := checkedTitle(t, s)
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Booklet and listening evidence", true); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"recording", "title", "failure"} {
		r := titleRelease(t)
		if change == "recording" {
			r.Media[0].Tracks[0].Recording.ID = mbOther
		}
		if change == "title" {
			r.Media[0].Tracks[0].Title = "Changed title"
		}
		f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
			if change == "failure" {
				w.WriteHeader(404)
			} else {
				json.NewEncoder(w).Encode(r)
			}
			return true
		})
		j = mustJob(t, s)
		if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if j.Shown("TITLE") != "Original <title>" {
			t.Fatal("evidence-only check changed the selected title")
		}
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Booklet", false, false, false, true, j.Profile); err == nil {
			t.Fatalf("%s conflict accepted", change)
		}
		if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
			t.Fatal("refused approval changed the review")
		}
	}
}
