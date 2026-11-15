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
)

func TestTitleRefreshProviderActions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, mb := publishedTitle(t, s)
	it := newFakeITunes(t)
	s.Catalogue.Base = it.URL
	j.Selected = &Selection{SourceHash: j.SourceHash, Candidate: Candidate{Store: "HK", TrackID: 1721464906, CollectionID: 1721464893, Disc: 1, Discs: 1, Track: 3, Tracks: 11, Millis: 269747}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	offerTitle(t, mb, "New original title")
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	first := j.Refresh.Number
	if err := s.ApplyRefresh(j.ID, j.Revision, first, []string{"TITLE"}, "Wrong provider"); err == nil {
		t.Fatal("iTunes applied a MusicBrainz preview")
	}
	if err := s.PreviewRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Refresh.Number != first+1 || j.Refresh.Title != nil || j.Refresh.Fetched == nil || j.Refresh.From() != "iTunes" {
		t.Fatal("iTunes action was not kept separate")
	}
	if err := s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Wrong provider", true); err == nil {
		t.Fatal("MusicBrainz applied an iTunes preview")
	}
	for _, f := range j.RefreshFields() {
		if f.Key == "TITLE" && f.Offered {
			t.Fatal("iTunes offered MusicBrainz title")
		}
	}
	// A failed new provider request must also replace the other preview.
	mb.respond(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(404); return true })
	if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Refresh.From() != "MusicBrainz" || j.Refresh.Fetched != nil || j.Refresh.Title != nil || j.Refresh.Failure == "" {
		t.Fatal("provider failure retained the other preview")
	}
}

func TestITunesRefreshFilesChangedDuringRequest(t *testing.T) {
	for _, changed := range []string{"source", "output"} {
		t.Run(changed, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src, _ := publishedTitle(t, s)
			f := newFakeITunes(t)
			s.Catalogue.Base = f.URL
			j.Selected = &Selection{SourceHash: j.SourceHash, Candidate: Candidate{Store: "HK", TrackID: 1721464906, CollectionID: 1721464893, Disc: 1, Discs: 1, Track: 3, Tracks: 11, Millis: 269747}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			path := src
			if changed == "output" {
				path = filepath.Join(s.OutputPath, j.Owned[0].Path)
			}
			f.mu.Lock()
			f.reply = func(http.ResponseWriter, *http.Request) bool {
				if err := os.WriteFile(path, []byte("external change"), 0600); err != nil {
					t.Error(err)
				}
				return false
			}
			f.mu.Unlock()
			if err := s.PreviewRefresh(t.Context(), j.ID, j.Revision); err == nil {
				t.Fatal("iTunes preview accepted changed files")
			}
			got := mustJob(t, s)
			if got.Refresh.Fetched != nil || got.Refresh.Failure == "" || !reflect.DeepEqual(got.Approved, j.Approved) || (changed == "output" && got.State != "held") {
				t.Fatal("iTunes result remained actionable after a file change")
			}
		})
	}
}

func TestTitleRefreshDistinctReleaseTracks(t *testing.T) {
	for _, priority := range []bool{false, true} {
		t.Run(map[bool]string{false: "named", true: "priority"}[priority], func(t *testing.T) { titleRefreshDistinctReleaseTracks(t, priority) })
	}
}

func titleRefreshDistinctReleaseTracks(t *testing.T, priority bool) {
	s, _ := testStore(t)
	defer s.Close()
	j, src, f := publishedTitle(t, s)
	r := titleRelease(t)
	r.Media[0].TrackCount = 2
	r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
	r.Media[0].Tracks[1].ID, r.Media[0].Tracks[1].Position = mbOther, 2
	// Both accepted titles use this complete structure and the same recording.
	j.Approved.Tags["TRACKNUMBER"] = []string{"1"} // totals live in accepted evidence
	e := evidence(r, j.Title.Evidence.Identifiers)
	e.SourceHash, e.At = j.SourceHash, time.Now()
	j.Title.Evidence = e
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	second := j
	second.ID, second.Revision, second.Source, second.Owned = 0, 0, "second.flac", nil
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, second.Source), b, 0600); err != nil {
		t.Fatal(err)
	}
	m := metadata()
	m.Tags["TITLE"], m.Tags["DISCNUMBER"], m.Tags["TRACKNUMBER"] = []string{e.TrackTitle}, []string{"1"}, []string{"2"}
	second.Approved = &m
	ids := e.Identifiers
	ids.ReleaseTrack = mbOther
	e = evidence(r, ids)
	e.SourceHash, e.At = second.SourceHash, time.Now()
	second.Title = &TitleChoice{Evidence: e, At: time.Now(), Note: "Second position"}
	if err := s.save(&second); err != nil {
		t.Fatal(err)
	}
	r.Media[0].Tracks[0].Title, r.Media[0].Tracks[1].Title = "First title now", "Second title now"
	*r.Media[0].Tracks[0].Length = 4000 // exactly three seconds from source
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool { json.NewEncoder(w).Encode(r); return true })
	preview := func(job Job) error {
		if priority {
			return s.PreviewPriorityTitleRefresh(t.Context(), job.ID, job.Revision, strings.Join(s.Settings().Priority, "|"))
		}
		return s.PreviewTitleRefresh(t.Context(), job.ID, job.Revision)
	}
	for i, job := range []Job{j, second} {
		if err := preview(job); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Get(job.ID)
		if got.Refresh.Title == nil || got.Refresh.Title.TrackTitle != r.Media[0].Tracks[i].Title || got.Refresh.Title.ReleaseTrack != job.Title.Evidence.ReleaseTrack {
			t.Fatal("recording collapsed release tracks")
		}
	}
	// A new total conflicts even when the approved tags have no totals.
	j, _ = s.Get(j.ID)
	r.Media[0].TrackCount = 3
	r.Media[0].Tracks = append(r.Media[0].Tracks, r.Media[0].Tracks[0])
	r.Media[0].Tracks[2].ID, r.Media[0].Tracks[2].Position = mbRecording, 3
	if err := preview(j); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.Refresh.Title != nil || (!priority && j.Refresh.Conflict == "") || (priority && j.Refresh.Resolution.Provider != "saved") {
		t.Fatal("accepted totals were ignored")
	}
}

func TestTitleRefreshAfterSourceLink(t *testing.T) {
	for _, priority := range []bool{false, true} {
		t.Run(map[bool]string{false: "named", true: "priority"}[priority], func(t *testing.T) { titleRefreshAfterSourceLink(t, priority) })
	}
}

func titleRefreshAfterSourceLink(t *testing.T, priority bool) {
	s, _ := testStore(t)
	defer s.Close()
	j, old := linkPair(t, s)
	e := evidence(titleRelease(t), Metadata{Tags: titleTags()}.Identifiers())
	e.SourceHash, e.At = old.SourceHash, time.Now()
	e.At = e.At.UTC()
	old.Title = &TitleChoice{Evidence: e, At: time.Now().UTC(), Note: "Booklet"}
	old.Approved.Tags["MUSICBRAINZ_ALBUMID"] = []string{e.Release}
	old.Approved.Verified["MUSICBRAINZ_ALBUMID"] = Verification{Values: []string{e.Release}, Evidence: "Exact edition"}
	old.Approved.Tags["TITLE"], old.Approved.Tags["DISCNUMBER"], old.Approved.Tags["TRACKNUMBER"] = []string{e.TrackTitle}, []string{"1"}, []string{"1"}
	old.Duration, j.Duration = 1, 1
	old.Release = nil
	if err := s.save(&j, &old); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.TitleRefreshable() || j.PriorityTitleRefreshable() {
		t.Fatal("link approved the new source")
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Current source is the same identity", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	// Files are synthetic text in this link fixture; publication is covered by
	// the audio lifecycle test. Model the worker's published state here.
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if !j.TitleRefreshable() || !reflect.DeepEqual(j.Title, old.Title) {
		t.Fatal("approved link lost accepted evidence", j.CanTitleRefresh())
	}
	f := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	offerTitle(t, f, "Linked title now")
	var err error
	if priority {
		err = s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
	} else {
		err = s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision)
	}
	if err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.Refresh.Title == nil || j.Refresh.Title.SourceHash != j.SourceHash {
		t.Fatal("linked source could not refresh from accepted tuple")
	}
}
