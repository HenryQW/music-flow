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

func priorityCandidate(t *testing.T, s *Store, j Job, title string) Job {
	t.Helper()
	disc, discs, _ := position(j.Proposed.Value("DISCNUMBER"))
	track, tracks, _ := position(j.Proposed.Value("TRACKNUMBER"))
	c := Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Title: title,
		Artist: j.Proposed.Value("ARTIST"), Album: j.Proposed.Value("ALBUM"), Disc: disc, Discs: discs, Track: track, Tracks: tracks, Millis: 1000}
	sel, err := confirm(c, Release{Title: c.Album, Artist: j.Proposed.Value("ALBUMARTIST"), Songs: []Candidate{c}})
	if err != nil {
		t.Fatal(err)
	}
	sel.SourceHash, sel.At = j.SourceHash, time.Now().UTC()
	j.Selected = &sel
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func reviewPriorityITunes(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.ReviewITunesTitle(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|"), "Release booklet <credit> and listening establish the same performance and original title; instrumental title matches the imported edition", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestTitlePriorityOrdersManualAndPublication(t *testing.T) {
	for _, tc := range []struct {
		name, manual, want  string
		mbFirst, atApproval bool
	}{
		{"iTunes first", "", "iTunes", false, false}, {"MusicBrainz first", "", "MusicBrainz", true, false},
		{"manual differs", "Manual title", "manual", false, false}, {"manual equals iTunes", "Store <title>", "manual", false, false},
		{"manual equals MusicBrainz", "Original <title>", "manual", true, false},
		{"approval edit equals lower provider", "Original <title>", "manual", false, true},
		{"approval edit equals input", "Imported title", "manual", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src, f := checkedTitle(t, s)
			original, _ := fileHash(src)
			order := s.Settings().Priority
			if tc.mbFirst {
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			j = priorityCandidate(t, s, j, "Store <title>")
			draft := form(j)
			if tc.manual != "" && !tc.atApproval {
				draft["TITLE"] = tc.manual
			}
			if err := s.ReviewTitle(j.ID, j.Revision, draft, "Booklet and listening", true); err != nil {
				t.Fatal(err)
			}
			j = reviewPriorityITunes(t, s, mustJob(t, s))
			resolution := j.DraftResolution
			for _, o := range resolution.Outcomes[:2] {
				if o.Eligibility != "eligible" {
					t.Fatal(o)
				}
			}
			if j.Approved != nil {
				t.Fatal("review approved early")
			}
			proposed := j.Shown("TITLE")
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !reflect.DeepEqual(resolution, j.DraftResolution) || j.Shown("TITLE") != proposed {
				t.Fatal("restart lost proposal")
			}
			s.Catalogue.Base, s.MusicBrainz.Base = "http://127.0.0.1:1", "http://127.0.0.1:1"
			bad := shownMetadata(j)
			bad.Tags["TRACKNUMBER"] = []string{"2/2"}
			if s.Approve(j.ID, j.Revision, bad, "Booklet", false, false, false, true, j.Profile) == nil {
				t.Fatal("position contradiction approved")
			}
			approved := shownMetadata(j)
			if tc.atApproval {
				proposed = tc.manual
				approved.Tags["TITLE"] = []string{tc.manual}
			}
			if err := s.Approve(j.ID, j.Revision, approved, "Booklet and listening", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.FieldSources["TITLE"] != tc.want || j.TitleResolution.Provider != tc.want || j.TitleResolution.Value != proposed || j.DraftResolution != nil {
				t.Fatal("wrong title provenance", j.FieldSources, j.TitleResolution)
			}
			if tc.want == "iTunes" && (j.ITunesTitle == nil || j.Title != nil) {
				t.Fatal("iTunes decision not saved separately")
			}
			if tc.want == "manual" && (j.ITunesTitle != nil || j.Title != nil) {
				t.Fatal("equal text acquired provider provenance")
			}
			for k, v := range j.Proposed.Tags {
				if k != "TITLE" && !reflect.DeepEqual(j.Approved.Tags[k], v) {
					t.Fatal("title changed other metadata", k)
				}
			}
			if tc.manual != "" {
				return
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			out := filepath.Join(s.OutputPath, j.Owned[0].Path)
			got, err := readMetadata(out)
			if err != nil || got.Value("TITLE") != proposed || got.Value("MUSICBRAINZ_TRACKID") != "" {
				t.Fatal("publication title or identifier gate", got, err)
			}
			saved := j.TitleResolution
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(saved, j.TitleResolution) || f.count() != 1 {
				t.Fatal("rebuild changed snapshot or asked provider", j.Message)
			}
			if hash, _ := fileHash(src); hash != original {
				t.Fatal("source changed")
			}
			// A same-identity source upgrade keeps the first-approval order and both decisions.
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"New input title"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Same performance and exact edition", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(saved, j.TitleResolution) || j.Approved.Value("TITLE") != proposed {
				t.Fatal("upgrade lost snapshot")
			}
			if tc.want == "iTunes" && !j.ITunesRefreshable() {
				t.Fatal("same identity lost iTunes refresh identity")
			}
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Other performance"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different performance"); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.DraftResolution != nil || j.DraftITunesTitle != nil {
				t.Fatal("different review retained choices")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Different performance", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.TitleResolution == nil || j.TitleResolution.Provider != "imported" || j.TitleResolution.Value != "Other performance" || j.ITunesTitle != nil || j.Title != nil {
				t.Fatal("different approval retained earlier provenance or lost its new snapshot")
			}
			for _, outcome := range j.TitleResolution.Outcomes {
				if outcome.Attempt != "unqueried" || outcome.ITunes != nil || outcome.MusicBrainz != nil {
					t.Fatal("different identity inherited provider evidence", outcome)
				}
			}
		})
	}
}

func TestTitlePriorityDirectApprovalKeepsOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, attempt, from string
		failedMusicBrainz   bool
	}{
		{"failed imported", "failed", "imported", false},
		{"failed manual", "failed", "manual", false},
		{"empty imported", "succeeded", "imported", false},
		{"unqueried manual", "unqueried", "manual", false},
		{"empty and failed MusicBrainz", "succeeded", "imported", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			if err := taglib.WriteTags(src, titleTags(), 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			f := newFakeITunes(t)
			f.reply = func(w http.ResponseWriter, _ *http.Request) bool {
				if tc.attempt == "failed" {
					w.WriteHeader(http.StatusForbidden)
				} else {
					w.Write([]byte(`{"resultCount":0,"results":[]}`))
				}
				return true
			}
			mb := newFakeMusicBrainz(t)
			mb.respond(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusNotFound); return true })
			s.Catalogue.Base, s.MusicBrainz.Base = f.URL, mb.URL
			j := mustJob(t, s)
			if tc.attempt != "unqueried" {
				if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "JP", By: "artist"}); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			if tc.failedMusicBrainz {
				if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			if j.DraftResolution != nil {
				t.Fatal("lookup resolved a title")
			}
			failure, mbFailure := "", ""
			if j.Lookup != nil {
				failure = j.Lookup.Failure
			}
			if j.MusicBrainz != nil {
				mbFailure = j.MusicBrainz.Failure
			}
			if (failure != "") != (tc.attempt == "failed") || (mbFailure != "") != tc.failedMusicBrainz {
				t.Fatal("provider failure was not recorded")
			}
			m := shownMetadata(j)
			if tc.from == "manual" {
				m.Tags["TITLE"] = []string{"Manual <original credit>"}
			}
			itunesCalls, mbCalls := f.count(), mb.count()
			if err := s.Approve(j.ID, j.Revision, m, "Booklet and listening establish identity and original credits", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			snapshot := j.TitleResolution
			if snapshot == nil || snapshot.Provider != tc.from || snapshot.Value != m.Value("TITLE") || j.FieldSources["TITLE"] != tc.from {
				t.Fatal("direct approval lost title provenance", snapshot, j.FieldSources)
			}
			for _, k := range Core {
				if j.Approved.Value(k) != m.Value(k) {
					t.Fatal("outcome snapshot changed submitted metadata", k)
				}
			}
			if j.Lookup != nil || j.MusicBrainz != nil || j.ITunesTitle != nil || j.Title != nil {
				t.Fatal("direct approval retained live evidence or invented title consent")
			}
			i, b := snapshot.Outcomes[0], snapshot.Outcomes[1]
			wantMB := "unqueried"
			if tc.failedMusicBrainz {
				wantMB = "failed"
			}
			if i.Source != "iTunes" || i.Attempt != tc.attempt || i.Failure != failure || i.Eligibility != "ineligible" || i.Reason == "" || b.Source != "MusicBrainz" || b.Attempt != wantMB || b.Failure != mbFailure || b.Eligibility != "ineligible" {
				t.Fatal("failed, empty or unqueried outcomes were lost", snapshot.Outcomes)
			}
			s.Close()
			s = reopen()
			s.Catalogue.Base, s.MusicBrainz.Base = f.URL, mb.URL
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.TitleResolution, snapshot) || j.FieldSources["TITLE"] != tc.from || j.Approved.Value("TITLE") != m.Value("TITLE") {
				t.Fatal("restart lost direct-approval provenance")
			}
			if tc.name == "failed imported" {
				j = runJob(t, s)
				if j.State != "published" {
					t.Fatal(j.Message)
				}
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
				if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed source title"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Same recording and exact edition", true, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if !reflect.DeepEqual(j.TitleResolution, snapshot) || j.FieldSources["TITLE"] != tc.from {
					t.Fatal("same-identity approval replaced the earlier outcome snapshot")
				}
			}
			if f.count() != itunesCalls || mb.count() != mbCalls {
				t.Fatal("approval, restart or publication asked a provider")
			}
		})
	}
}

func TestTitlePrioritySelectRejectsUnreadableDuplicate(t *testing.T) {
	for _, field := range []string{"title", "kind"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			f := newFakeITunes(t)
			s.Catalogue.Base = f.URL
			song := itunesResult{WrapperType: "track", Kind: "song", TrackID: 30, CollectionID: 20, TrackName: "Store title", ArtistName: "Artist", CollectionName: "Album", DiscNumber: 2, DiscCount: 3, TrackNumber: 3, TrackCount: 12, TrackTimeMillis: 1000}
			respond := func(duplicate bool) {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.reply = func(w http.ResponseWriter, r *http.Request) bool {
					results := []itunesResult{song}
					if r.URL.Path == "/lookup" {
						results = append(results, itunesResult{WrapperType: "collection", CollectionID: 20, ArtistName: "Artist", CollectionName: "Album", TrackCount: 12})
						if duplicate {
							bad := song
							if field == "title" {
								bad.TrackName = ""
							} else {
								bad.Kind = "unreadable"
							}
							results = append(results, bad)
						}
					}
					json.NewEncoder(w).Encode(map[string]any{"resultCount": len(results), "results": results})
					return true
				}
			}
			respond(true)
			j := mustJob(t, s)
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "JP", By: "artist"}); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, song.TrackID); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Selected != nil || j.Approved != nil || !strings.Contains(j.Lookup.Failure, "repeats a track identifier") || f.count() != 2 {
				t.Fatal("unreadable raw duplicate acquired unique identity", j.Selected, j.Lookup.Failure)
			}
			if s.ReviewITunesTitle(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|"), "Booklet and listening", true) == nil {
				t.Fatal("duplicate became eligible through title consent")
			}
			// The refused release must not stay cached after its data is corrected.
			respond(false)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, song.TrackID); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Selected == nil || !j.Selected.UniqueTrack || f.count() != 3 {
				t.Fatal("corrected unique selection could not replace refused response")
			}
		})
	}
}

func TestTitlePriorityStaleOrderAndIndependentOutcomes(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := priorityCandidate(t, s, mustJob(t, s), "Store title")
	order := strings.Join(s.Settings().Priority, "|")
	for _, tc := range []struct {
		note    string
		consent bool
		rev     int
		order   string
	}{
		{"", true, j.Revision, order}, {"Evidence", false, j.Revision, order}, {"Evidence", true, j.Revision - 1, order}, {"Evidence", true, j.Revision, "other"},
	} {
		if s.ReviewITunesTitle(j.ID, tc.rev, form(j), tc.order, tc.note, tc.consent) == nil {
			t.Fatal("invalid decision accepted")
		}
		if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
			t.Fatal("rejected decision saved changes")
		}
	}
	j = reviewPriorityITunes(t, s, j)
	if j.DraftResolution.Provider != "iTunes" || j.DraftResolution.Outcomes[1].Attempt != "unqueried" {
		t.Fatal("MusicBrainz became a dependency")
	}
	// A failed attempt stays visible even when earlier reviewed iTunes evidence is eligible.
	j.Lookup = &Lookup{SourceHash: j.SourceHash, Failure: "Synthetic service failure", FailedAt: time.Now().UTC()}
	j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, Failure: "Synthetic unavailable service", FailedAt: time.Now().UTC()}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), order); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.DraftResolution.Provider != "iTunes" || j.DraftResolution.Outcomes[0].Attempt != "failed" || j.DraftResolution.Outcomes[0].Eligibility != "eligible" || j.DraftResolution.Outcomes[1].Attempt != "failed" {
		t.Fatal("failure hidden by fallback", j.DraftResolution)
	}
	before := j.DraftResolution
	newOrder := s.Settings().Priority
	newOrder[0], newOrder[1] = newOrder[1], newOrder[0]
	if err := s.SetPriority(newOrder); err != nil {
		t.Fatal(err)
	}
	if j.Shown("TITLE") != "Store title" {
		t.Fatal("Settings replaced proposal")
	}
	if s.Approve(j.ID, j.Revision, shownMetadata(j), "Evidence", false, false, false, true, j.Profile) == nil {
		t.Fatal("stale order approved")
	}
	if s.ResolveTitles(j.ID, j.Revision, form(j), order) == nil {
		t.Fatal("stale resolve accepted")
	}
	if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
		t.Fatal("stale order changed draft")
	}
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(newOrder, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, manual := j.Draft["TITLE"]; manual || reflect.DeepEqual(before, j.DraftResolution) {
		t.Fatal("unchanged submission became manual or order not saved")
	}
	// Invalid core metadata and absent import or identity confirmation cannot publish.
	bad := shownMetadata(j)
	bad.Tags["ARTIST"] = nil
	if s.Approve(j.ID, j.Revision, bad, "Evidence", false, false, false, true, j.Profile) == nil || s.Approve(j.ID, j.Revision, shownMetadata(j), "Evidence", false, false, false, false, j.Profile) == nil || s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile) == nil {
		t.Fatal("existing approval gate bypassed")
	}
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed unapproved source"}}, 0); err != nil {
		t.Fatal(err)
	}
	if s.ReviewITunesTitle(j.ID, j.Revision, form(j), strings.Join(newOrder, "|"), "Evidence", true) == nil || s.Approve(j.ID, j.Revision, shownMetadata(j), "Evidence", false, false, false, true, j.Profile) == nil {
		t.Fatal("changed source accepted")
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.DraftITunesTitle != nil || j.DraftResolution != nil || j.Shown("TITLE") != "Changed unapproved source" {
		t.Fatal("source change kept unapproved title choices")
	}
}

func TestTitlePriorityITunesEligibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Job)
		ok     bool
	}{
		{"exact", func(*Job) {}, true}, {"three seconds", func(j *Job) { j.Duration = 4 }, true},
		{"over boundary", func(j *Job) { j.Duration = 4.001 }, false}, {"unknown source", func(j *Job) { j.Duration = 0 }, false},
		{"unknown candidate", func(j *Job) { j.Selected.Millis = 0 }, false}, {"not unique", func(j *Job) { j.Selected.UniqueTrack = false }, false},
		{"invalid store", func(j *Job) { j.Selected.Store = "XX" }, false}, {"empty", func(j *Job) { j.Selected.Title = "" }, false},
		{"whitespace", func(j *Job) { j.Selected.Title = " Title " }, false}, {"control", func(j *Job) { j.Selected.Title = "Title\nOther" }, false},
		{"invalid Unicode", func(j *Job) { j.Selected.Title = "Title\xff" }, false}, {"imported position", func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"2/2"} }, false},
		{"reviewed position", func(j *Job) { j.Draft = map[string]string{"TRACKNUMBER": "2/2"} }, false},
		{"recording contradiction", func(j *Job) {
			e := evidence(titleRelease(t), j.Proposed.Identifiers())
			e.RecordingID = mbOther
			e.At = time.Now()
			e.SourceHash = j.SourceHash
			j.MusicBrainz = &e
		}, false},
		{"fingerprint contradiction without release tags", func(j *Job) {
			delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{mbOther}}}}
		}, false},
		{"fingerprint contradiction", func(j *Job) {
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{mbOther}}}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := Job{SourceHash: "source", Duration: 1, Proposed: Metadata{Tags: titleTags()}, Selected: &Selection{Candidate: Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Title: "Title", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 1000}, SourceHash: "source", At: time.Now(), UniqueTrack: true}}
			tc.change(&j)
			if p := j.ITunesTitleProblem(); (p == "") != tc.ok {
				t.Fatal(p)
			}
		})
	}
	c := Candidate{TrackID: 30, CollectionID: 20, Store: "JP", Disc: 1, Track: 1}
	if _, err := confirm(c, Release{Songs: []Candidate{c, c}}); err == nil {
		t.Fatal("duplicate selected track accepted")
	}
	other := c
	other.CollectionID++
	if _, err := confirm(c, Release{Songs: []Candidate{other}}); err == nil {
		t.Fatal("other collection accepted")
	}
}

func TestTitlePriorityRefreshOwnEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := reviewPriorityITunes(t, s, priorityCandidate(t, s, mustJob(t, s), "Store title"))
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Booklet", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	saved := j.ITunesTitle
	resolution := j.TitleResolution
	// Synthetic completed previews exercise the same apply/publication boundary.
	preview := func(title, artist string) {
		t.Helper()
		sel := saved.Selection
		sel.Title, sel.Artist = title, artist
		sel.At = time.Now().UTC()
		j.Refresh = &Refresh{Number: 1, Revision: j.Revision + 1, SourceHash: j.SourceHash, At: time.Now().UTC(), Fetched: &sel, Provider: "iTunes"}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	preview("Changed store title", "Changed artist")
	j.Refresh.Fetched.Millis = 4001
	j.Refresh.Revision = j.Revision + 1
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyRefresh(j.ID, j.Revision, 1, []string{"TITLE"}, "Title credits"); err == nil {
		t.Fatal("refresh bypassed the reviewed title duration gate")
	}
	// Title consent cannot grant artist provenance or bypass its duration gate.
	if err := s.ApplyRefresh(j.ID, j.Revision, 1, []string{"ARTIST"}, "Artist credits"); err == nil {
		t.Fatal("title refresh authorized artist")
	}
	j.FieldSources["ARTIST"] = "iTunes" // Existing historic approval, no new consent.
	j.Refresh.Revision = j.Revision + 1
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyArtistRefresh(j.ID, j.Revision, 1, "Artist credits", true); err == nil {
		t.Fatal("artist refresh bypassed duration gate")
	}
	preview("Changed store title", "Changed artist")
	if err := s.ApplyArtistRefresh(j.ID, j.Revision, 1, "Artist credits and same performance", true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if !reflect.DeepEqual(saved, j.ITunesTitle) {
		t.Fatal("artist-only refresh changed title evidence")
	}
	preview("Changed store title", "Changed artist")
	if err := s.ApplyRefresh(j.ID, j.Revision, 1, []string{"TITLE"}, "New title credits; instrumental matches imported edition"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || j.ITunesTitle.Selection.Title != "Changed store title" || j.ITunesTitle.Note != "New title credits; instrumental matches imported edition" || j.Approved.Value("ARTIST") != "Changed artist" || !reflect.DeepEqual(resolution, j.TitleResolution) {
		t.Fatal("title refresh lost own evidence or changed first-approval snapshot")
	}
}

func TestTitlePriorityExplicitReresolutionAndLink(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, src, _ := checkedTitle(t, s)
	j = priorityCandidate(t, s, j, "Store title")
	j.Selected.Artist = "Original artist"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ReviewTitle(j.ID, j.Revision, form(j), "Booklet", true); err != nil {
		t.Fatal(err)
	}
	j = reviewPriorityITunes(t, s, mustJob(t, s))
	old := j.DraftResolution
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDraft(j.ID, j.Revision, form(j)); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Shown("TITLE") != "Store title" || !reflect.DeepEqual(old, j.DraftResolution) {
		t.Fatal("draft save applied new priority")
	}
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, manual := j.Draft["TITLE"]; manual || j.Shown("TITLE") != "Original <title>" {
		t.Fatal("new order did not resolve reviewed titles explicitly")
	}
	// Artist review is separate; carry its exact evidence through the same link.
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Original track-artist and same performance", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	artist := j.DraftITunesArtist
	// Restore iTunes first, approve it, then carry its exact snapshot to a new path.
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Booklet", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	titleITunesResponse(t, s, "Refreshed before source link")
	j = previewPriority(t, s, j)
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Fresh original title credit", true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	snapshot, choice := j.TitleResolution, j.ITunesTitle
	refreshSnapshot := j.RefreshedTitleResolution
	if !j.RelationshipRefreshable() || j.TitleRefreshable() {
		t.Fatal("independent approved identity unavailable")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(s.InputPath, "Upgrade.flac")
	if err = os.WriteFile(newPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := jobAt(t, s, "Upgrade.flac")
	if err = s.Link(next.ID, next.Revision, j.ID, j.Revision, "Same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	next = jobAt(t, s, "Upgrade.flac")
	if !reflect.DeepEqual(next.RefreshedTitleResolution, refreshSnapshot) || !reflect.DeepEqual(next.ITunesArtist, artist) || !reflect.DeepEqual(next.TitleResolution, snapshot) || !reflect.DeepEqual(next.ITunesTitle, choice) || next.RelationshipRefreshable() {
		t.Fatal("link lost reviewed snapshot or approved its source")
	}
	j = jobAt(t, s, j.Source)
	if err = s.CancelLink(next.ID, next.Revision, j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	next, j = jobAt(t, s, "Upgrade.flac"), jobAt(t, s, j.Source)
	if next.RefreshedTitleResolution != nil || !reflect.DeepEqual(j.RefreshedTitleResolution, refreshSnapshot) || next.TitleResolution != nil || next.RelationshipRefreshable() || !j.RelationshipRefreshable() || !reflect.DeepEqual(j.TitleResolution, snapshot) {
		t.Fatal("link cancellation transferred or erased relationship authority")
	}
	if err = s.Link(next.ID, next.Revision, j.ID, j.Revision, "Same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, "Upgrade.flac")
	if err = s.Approve(next.ID, next.Revision, shownMetadata(next), "Same recording and exact edition", true, false, false, true, next.Profile); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("linked publication", ran, err)
	}
	next = jobAt(t, s, "Upgrade.flac")
	if !reflect.DeepEqual(next.RefreshedTitleResolution, refreshSnapshot) || next.State != "published" || !next.ITunesRefreshable() || !next.RelationshipRefreshable() || next.TitleRefreshable() || !reflect.DeepEqual(next.ITunesArtist, artist) || !reflect.DeepEqual(next.TitleResolution, snapshot) || !reflect.DeepEqual(next.ITunesTitle, choice) {
		t.Fatal("linked approval or publication lost snapshot", next.Message)
	}
}
