package flow

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

// Exercise the real search, collection parser and refresh, not saved candidates.
func TestITunesArtistLookupWithoutTitle(t *testing.T) {
	for _, tc := range []struct{ name, title string }{
		{"missing", ""}, {"empty", ""}, {"control", "Unsafe\x00title"},
		{"padded", " Padded title "}, {"oversized", strings.Repeat("x", 1025)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			hash, _ := fileHash(src)
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			var refreshed atomic.Bool
			var calls atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				artist := "Original artist"
				if refreshed.Load() {
					artist = "Refreshed artist"
				}
				song := map[string]any{"wrapperType": "track", "kind": "song", "trackId": 30, "collectionId": 20,
					"artistName": artist, "collectionName": "Album", "discNumber": 2, "discCount": 3,
					"trackNumber": 3, "trackCount": 12, "trackTimeMillis": 1000}
				if tc.name != "missing" {
					song["trackName"] = tc.title
				}
				results := []any{song}
				if r.URL.Path == "/lookup" {
					results = append(results, map[string]any{"wrapperType": "collection", "collectionId": 20,
						"artistName": "Album artist", "collectionName": "Album", "trackCount": 12})
				}
				json.NewEncoder(w).Encode(map[string]any{"results": results})
			}))
			defer provider.Close()
			s.Catalogue.Base = provider.URL
			s.MusicBrainz.Base = "http://127.0.0.1:1"
			j := mustJob(t, s)
			importedTitle := j.Proposed.Value("TITLE")
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "JP", By: "artist"}); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if len(j.Lookup.Candidates) != 1 || j.Lookup.Candidates[0].Title != "" || j.Lookup.Candidates[0].TitleMatch {
				t.Fatal("unavailable title discarded artist or became title evidence")
			}
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Selection() == nil || j.Selected.Title != "" || j.Shown("TITLE") != importedTitle || j.ITunesTitleProblem() == "" || j.ITunesArtistProblem() != "" {
				t.Fatal("title and artist availability not independent")
			}
			if s.ReviewITunesTitle(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|"), "Booklet", true) == nil {
				t.Fatal("unavailable title review accepted")
			}
			for _, consent := range []struct {
				note string
				yes  bool
			}{{"", true}, {"Booklet", false}} {
				if s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), consent.note, consent.yes) == nil {
					t.Fatal("artist consent bypassed")
				}
			}
			if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Booklet original artist and same performance", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			bad := shownMetadata(j)
			bad.Tags["TITLE"] = []string{j.Selected.Title}
			if s.Approve(j.ID, j.Revision, bad, "Identity", false, false, false, true, j.Profile) == nil {
				t.Fatal("unavailable title approved")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || j.Approved.Value("ARTIST") != "Original artist" || j.FieldSources["ARTIST"] != "iTunes" || j.FieldSources["TITLE"] != "imported" || j.Approved.Value("TITLE") != importedTitle {
				t.Fatal("wrong initial approval", j.Message)
			}
			// Historic title provenance has no explicit title decision. It must
			// also reject unavailable provider titles, not rely on final validation.
			j.FieldSources["TITLE"] = "iTunes"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			refreshed.Store(true)
			if err := s.PreviewRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if calls.Load() != 3 || j.Refresh.Fetched == nil || j.Refresh.Fetched.Title != "" {
				t.Fatal("real refresh discarded artist or retained malformed title")
			}
			artistOffered := false
			for _, field := range j.RefreshFields() {
				if field.Key == "TITLE" && field.Offered {
					t.Fatal("unavailable historic title offered")
				}
				if field.Key == "ARTIST" {
					artistOffered = field.Offered
				}
			}
			if !artistOffered {
				t.Fatal("valid refreshed artist not offered")
			}
			if s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet") == nil {
				t.Fatal("unavailable title refresh accepted")
			}
			for _, consent := range []struct {
				note string
				yes  bool
			}{{"", true}, {"Booklet", false}} {
				if s.ApplyArtistRefresh(j.ID, j.Revision, j.Refresh.Number, consent.note, consent.yes) == nil {
					t.Fatal("artist refresh consent bypassed")
				}
			}
			if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
				t.Fatal("rejected refresh changed approval or preview")
			}
			if err := s.ApplyArtistRefresh(j.ID, j.Revision, j.Refresh.Number, "New documented artist and same performance", true); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil || j.State != "published" || out.Value("TITLE") != importedTitle || out.Value("ARTIST") != "Refreshed artist" || j.ITunesArtist.Selection.Title != "" || j.ITunesTitle != nil {
				t.Fatal("publication lost title independence", err, j.Message)
			}
			if got, _ := fileHash(src); got != hash {
				t.Fatal("source changed")
			}
		})
	}
}

func artistCandidate(t *testing.T, s *Store, artist string) (Job, string) {
	t.Helper()
	src := source(t, s, "flac")
	if err := taglib.WriteTags(src, map[string][]string{"ARTIST": {"Imported artist"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := priorityCandidate(t, s, mustJob(t, s), "Store title")
	j.Selected.Artist = artist
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.Catalogue.Base, s.MusicBrainz.Base = "http://127.0.0.1:1", "http://127.0.0.1:1"
	return mustJob(t, s), src
}

func TestITunesArtistApprovalAndLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, artist, manual, want string
		review, atApproval         bool
	}{
		{"candidate differs", "Original artist", "", "imported", false, false},
		{"candidate equals input", "Imported artist", "", "imported", false, false},
		{"reviewed equals input", "Imported artist", "", "iTunes", true, false},
		{"reviewed differs", "Original artist", "", "iTunes", true, false},
		{"manual equals candidate", "Original artist", "Original artist", "manual", true, false},
		{"manual equals imported", "Original artist", "Imported artist", "manual", true, false},
		{"approval edit equals imported", "Original artist", "Imported artist", "manual", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src := artistCandidate(t, s, tc.artist)
			hash, _ := fileHash(src)
			if j.Shown("ARTIST") != j.Proposed.Value("ARTIST") {
				t.Fatal("candidate supplied artist")
			}
			// Title consent cannot authorize an artist; artist review needs no title decision.
			if !tc.review {
				j = reviewPriorityITunes(t, s, j)
			}
			if j.Shown("ARTIST") != j.Proposed.Value("ARTIST") {
				t.Fatal("title authorized artist")
			}
			if tc.manual != "" && !tc.atApproval {
				j.Draft = map[string]string{"ARTIST": tc.manual}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if tc.review {
				if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Booklet <artist> and same performance", true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			choice := j.DraftITunesArtist
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !reflect.DeepEqual(choice, j.DraftITunesArtist) {
				t.Fatal("restart lost artist review")
			}
			m := shownMetadata(j)
			if tc.atApproval {
				m.Tags["ARTIST"] = []string{tc.manual}
			}
			want := m.Value("ARTIST")
			if err := s.Approve(j.ID, j.Revision, m, "Identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || j.FieldSources["ARTIST"] != tc.want || j.Approved.Value("ARTIST") != want || !reflect.DeepEqual(choice, j.ITunesArtist) {
				t.Fatal("wrong artist provenance", j.FieldSources, j.Message)
			}
			out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil || out.Value("ARTIST") != want {
				t.Fatal("wrong published artist", err)
			}
			if err = s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if !reflect.DeepEqual(choice, j.ITunesArtist) {
				t.Fatal("rebuild lost decision")
			}
			if got, _ := fileHash(src); got != hash {
				t.Fatal("source changed")
			}
			// A confirmed same-identity upgrade keeps the exact earlier credit.
			if err = taglib.WriteTags(src, map[string][]string{"ARTIST": {"New source credit"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Same recording and edition", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if !reflect.DeepEqual(choice, j.ITunesArtist) || j.Approved.Value("ARTIST") != want || j.FieldSources["ARTIST"] != tc.want {
				t.Fatal("upgrade changed artist")
			}
			if err = taglib.WriteTags(src, map[string][]string{"ARTIST": {"Different performance"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Another recording"); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.DraftITunesArtist != nil || j.Shown("ARTIST") != "Different performance" {
				t.Fatal("different identity inherited artist")
			}
			if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Another recording", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			if j = mustJob(t, s); j.ITunesArtist != nil || j.FieldSources["ARTIST"] != "imported" {
				t.Fatal("old decision survived new approval")
			}
		})
	}
}

func TestITunesArtistIdentityBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Job)
		ok     bool
	}{
		{"no title or MusicBrainz", func(j *Job) { j.Selected.Title = "" }, true},
		{"invalid title", func(j *Job) { j.Selected.Title = "\x00" }, true},
		{"three seconds", func(j *Job) { j.Selected.Millis = 4000 }, true},
		{"over three seconds", func(j *Job) { j.Selected.Millis = 4001 }, false},
		{"unknown source length", func(j *Job) { j.Duration = 0 }, false},
		{"nonfinite length", func(j *Job) { j.Duration = math.NaN() }, false},
		{"unknown candidate length", func(j *Job) { j.Selected.Millis = 0 }, false},
		{"ambiguous", func(j *Job) { j.Selected.UniqueTrack = false }, false},
		{"source", func(j *Job) { j.Selected.SourceHash = "other" }, false},
		{"store", func(j *Job) { j.Selected.Store = "ZZ" }, false},
		{"collection", func(j *Job) { j.Selected.CollectionID = 0 }, false},
		{"track", func(j *Job) { j.Selected.TrackID = 0 }, false},
		{"blank", func(j *Job) { j.Selected.Artist = "" }, false},
		{"whitespace", func(j *Job) { j.Selected.Artist = " Original " }, false},
		{"control", func(j *Job) { j.Selected.Artist = "A\nB" }, false},
		{"imported position", func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"2/2"} }, false},
		{"reviewed position", func(j *Job) { j.Draft = map[string]string{"DISCNUMBER": "2/2"} }, false},
		{"known catalogue contradiction", func(j *Job) { j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now(), Listed: false} }, false},
		{"known contradiction", func(j *Job) {
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{mbOther}}}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := Job{SourceHash: "source", Duration: 1, Proposed: Metadata{Tags: titleTags()}, Selected: &Selection{Candidate: Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Artist: "Original", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 1000}, SourceHash: "source", At: time.Now(), UniqueTrack: true}}
			tc.change(&j)
			if p := j.ITunesArtistProblem(); (p == "") != tc.ok {
				t.Fatal(p)
			}
		})
	}
}

func TestITunesArtistRefusesStaleConsentAndIdentity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, src := artistCandidate(t, s, "Original artist")
	j.Selected.Title = "" // Artist review must not depend on a valid candidate title.
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	for _, tc := range []struct {
		rev     int
		note    string
		consent bool
	}{
		{j.Revision - 1, "Booklet", true}, {j.Revision, "", true}, {j.Revision, strings.Repeat("x", 2001), true}, {j.Revision, "Booklet", false},
	} {
		if s.ReviewITunesArtist(j.ID, tc.rev, artistForm(s, j), tc.note, tc.consent) == nil {
			t.Fatal("invalid review accepted")
		}
		if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
			t.Fatal("refusal saved state")
		}
	}
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Booklet", true); err != nil {
		t.Fatal(err)
	}
	if s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Booklet", true) == nil {
		t.Fatal("repeated review accepted")
	}
	j = mustJob(t, s)
	for _, change := range []func(*Selection){func(c *Selection) { c.Store = "HK" }, func(c *Selection) { c.CollectionID++ }, func(c *Selection) { c.TrackID++ }, func(c *Selection) { c.Artist = "Changed" }} {
		trial := j
		sel := *j.Selected
		trial.Selected = &sel
		change(&sel)
		if trial.artistChoiceProblem(trial.Shown) == "" {
			t.Fatal("different exact candidate inherited consent")
		}
	}
	bad := shownMetadata(j)
	bad.Tags["TRACKNUMBER"] = []string{"1/12"}
	if s.Approve(j.ID, j.Revision, bad, "Identity", false, false, false, true, j.Profile) == nil {
		t.Fatal("changed positions approved")
	}
	bad = shownMetadata(j)
	bad.Tags["ARTIST"] = nil
	if s.Approve(j.ID, j.Revision, bad, "Identity", false, false, false, true, j.Profile) == nil {
		t.Fatal("missing artist approved")
	}
	if s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, false, j.Profile) == nil {
		t.Fatal("missing completion approved")
	}
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Booklet", true) == nil || s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile) == nil {
		t.Fatal("changed source accepted")
	}
	if err = os.WriteFile(src, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err = taglib.WriteTags(src, map[string][]string{"ARTIST": {"New source"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if j = mustJob(t, s); j.DraftITunesArtist != nil || j.Shown("ARTIST") != "New source" {
		t.Fatal("source change retained unapproved artist")
	}
}

func TestITunesArtistIndependentHistoricRefresh(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "equal historic text", true: "changed text"}[changed], func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src := artistCandidate(t, s, "Original artist")
			hash, _ := fileHash(src)
			j = reviewPriorityITunes(t, s, j)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			// Model an untouched historic artist snapshot, without new credit consent.
			j.Approved.Tags["ARTIST"] = []string{"Original artist"}
			j.FieldSources["ARTIST"] = "iTunes"
			j.RefreshNote = "Earlier title evidence"
			sel := *j.Selected
			if changed {
				sel.Artist = "New original artist"
				sel.Title = ""
			}
			j.Refresh = &Refresh{Number: 1, Revision: j.Revision + 1, SourceHash: j.SourceHash, Provider: "iTunes", At: time.Now(), Fetched: &sel}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			title := j.ITunesTitle
			for _, change := range []func(*Selection){func(c *Selection) { c.Store = "HK" }, func(c *Selection) { c.CollectionID++ }, func(c *Selection) { c.TrackID++ }, func(c *Selection) { c.Tracks++ }, func(c *Selection) { c.Millis = 4001 }, func(c *Selection) { c.SourceHash = "other" }} {
				trial := j
				preview := *j.Refresh
				fetched := *preview.Fetched
				preview.Fetched = &fetched
				trial.Refresh = &preview
				change(&fetched)
				if trial.refreshITunesArtistProblem() == "" {
					t.Fatal("changed refresh identity or eligibility accepted")
				}
			}
			if s.ApplyRefresh(j.ID, j.Revision, 1, []string{"ARTIST"}, "Title consent") == nil {
				t.Fatal("title path authorized artist")
			}
			for _, tc := range []struct {
				rev, n int
				note   string
				yes    bool
			}{{j.Revision, 1, "", true}, {j.Revision, 1, "Booklet", false}, {j.Revision - 1, 1, "Booklet", true}, {j.Revision, 2, "Booklet", true}} {
				if s.ApplyArtistRefresh(j.ID, tc.rev, tc.n, tc.note, tc.yes) == nil {
					t.Fatal("invalid refresh accepted")
				}
			}
			if got := mustJob(t, s); !reflect.DeepEqual(j, got) {
				t.Fatal("refused refresh changed history")
			}
			if err := s.ApplyArtistRefresh(j.ID, j.Revision, 1, "New documented original track-artist and same performance", true); err != nil {
				t.Fatal(err)
			}
			if s.ApplyArtistRefresh(j.ID, j.Revision, 1, "Repeated", true) == nil {
				t.Fatal("repeated refresh accepted")
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "published" || j.ITunesArtist == nil || j.ITunesArtist.Selection.Artist != sel.Artist || j.Approved.Value("ARTIST") != sel.Artist || !reflect.DeepEqual(title, j.ITunesTitle) || j.RefreshNote != "Earlier title evidence" {
				t.Fatal("artist refresh changed title evidence or lost artist", j.Message)
			}
			if got, _ := fileHash(src); got != hash {
				t.Fatal("source changed")
			}
		})
	}
}
