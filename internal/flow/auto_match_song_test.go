package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func songAnswer(t *testing.T, raw string) mbSong {
	t.Helper()
	var r mbSong
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// A person must see another singer or another song at once, and must not get a
// warning for another way to write the same name.
func TestAutoMatchSongComparesTheTags(t *testing.T) {
	const answer = `{"id":"` + mbRecording + `","title":"測試樂章","length":200000,"artist-credit":[{"name":"合成樂隊","joinphrase":"","artist":{"name":"合成樂隊","aliases":[{"name":"Synthetic Band"}]}}],"releases":[{"title":"第一張專輯"},{"title":"第二張專輯"}]}`
	const duet = `{"id":"` + mbRecording + `","title":"Song","artist-credit":[{"name":"One & Two","joinphrase":" feat. ","artist":{"name":"One & Two"}},{"name":"Three","joinphrase":"","artist":{"name":"Three"}}]}`
	const guests = `{"id":"` + mbRecording + `","title":"Song (No. 1)","artist-credit":[{"name":"Alpha","joinphrase":" feat. ","artist":{"name":"Alpha"}},{"name":"Beta","joinphrase":" & ","artist":{"name":"Beta"}},{"name":"Gamma","joinphrase":"","artist":{"name":"Gamma"}}]}`
	const bracket = `{"id":"` + mbRecording + `","title":"Song (Live)","artist-credit":[{"name":"(G)Group","joinphrase":" feat. ","artist":{"name":"(G)Group"}},{"name":"Beta","joinphrase":"","artist":{"name":"Beta"}}]}`
	for _, tc := range []struct {
		name, answer  string
		title, artist []string
		album         string
		states, warn  string
	}{
		{"same text", answer, []string{"測試樂章"}, []string{"合成樂隊"}, "第一張專輯", "same same same same", ""},
		{"Simplified text", answer, []string{"测试乐章"}, []string{"合成乐队"}, "第二张专辑", "same same same same", ""},
		{"alias of the singer", answer, []string{"測試樂章"}, []string{"synthetic band"}, "第一張專輯", "same same same same", ""},
		{"cover singer", answer, []string{"測試樂章"}, []string{"另一位歌手"}, "虚构合辑", "same differs differs same", "artist"},
		{"another song", answer, []string{"另一首歌"}, []string{"合成樂隊"}, "", "differs same unknown same", "title"},
		{"another song and singer", answer, []string{"另一首歌"}, []string{"另一位歌手"}, "", "differs differs unknown same", "title and artist"},
		{"live version", answer, []string{"測試樂章 (Live)"}, []string{"合成樂隊"}, "第一張專輯", "similar same same same", ""},
		{"extra singer in the file", answer, []string{"測試樂章"}, []string{"合成樂隊", "另一位歌手"}, "", "same similar unknown same", ""},
		{"no tags", answer, nil, nil, "", "unknown unknown unknown same", ""},
		{"one text for all singers", duet, []string{"Song"}, []string{"One, Two feat. Three"}, "", "same similar unknown unknown", ""},
		{"exact names", duet, []string{"Song"}, []string{"One & Two", "Three"}, "", "same similar unknown unknown", ""},
		{"first singer only", duet, []string{"Song"}, []string{"One"}, "", "same similar unknown unknown", ""},
		{"guests in brackets", guests, []string{"Song (No. 1)"}, []string{"Alpha (feat. Beta & Gamma)"}, "", "same same unknown unknown", ""},
		{"guests in wide brackets", guests, []string{"Song (No.1)"}, []string{"Alpha（feat. Beta、Gamma）"}, "", "similar same unknown unknown", ""},
		{"no space after feat.", guests, []string{"Song (No. 1) [feat. Beta]"}, []string{"Alpha feat.Beta × Gamma"}, "", "similar same unknown unknown", ""},
		{"and for a sign", guests, []string{"Song"}, []string{"Alpha and Beta and Gamma"}, "", "similar same unknown unknown", ""},
		{"another singer in the brackets", guests, []string{"Song (No. 2)"}, []string{"Delta (feat. Beta & Gamma)"}, "", "differs differs unknown unknown", "title and artist"},
		{"another number", guests, []string{"Song (No. 12)"}, []string{"Alpha"}, "", "differs similar unknown unknown", "title"},
		{"brackets in a name", bracket, []string{"Song (Live 2001)"}, []string{"(G)Group feat. Beta"}, "", "similar same unknown unknown", ""},
		{"brackets in a name, two values", bracket, []string{"Song (Night)"}, []string{"(G)Group", "Beta"}, "", "differs same unknown unknown", "title"},
		{"one right and one wrong singer", duet, []string{"Song"}, []string{"Three", "Four"}, "", "same differs unknown unknown", "artist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := Job{Duration: 201, Proposed: Metadata{Tags: map[string][]string{"TITLE": tc.title, "ARTIST": tc.artist, "ALBUM": {tc.album}}}}
			song, err := compareSong(t.Context(), j, mbRecording, songAnswer(t, tc.answer), nil)
			if err != nil {
				t.Fatal(err)
			}
			var states []string
			for _, f := range song.Fields {
				states = append(states, f.State)
			}
			if got := strings.Join(states, " "); got != tc.states || strings.Join(song.Warnings(), " and ") != tc.warn {
				t.Fatalf("states %q, warnings %v; want %q, %q\n%+v", got, song.Warnings(), tc.states, tc.warn, song.Fields)
			}
		})
	}
}

// MusicBrainz cuts the list of releases, so a missing album proves nothing then.
func TestAutoMatchSongWithACutReleaseList(t *testing.T) {
	r := songAnswer(t, `{"id":"`+mbRecording+`","title":"Song","artist-credit":[{"name":"Alpha","joinphrase":""}]}`)
	r.Releases = append(r.Releases, struct{ Title string }{"First"})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"ALBUM": {"Other"}}}}
	for _, want := range []string{matchFieldDiffers, matchFieldUnknown} {
		song, err := compareSong(t.Context(), j, mbRecording, r, nil)
		if err != nil || song.Fields[2].State != want {
			t.Fatalf("%d releases: %+v %v", len(r.Releases), song, err)
		}
		for len(r.Releases) < 25 {
			r.Releases = append(r.Releases, struct{ Title string }{fmt.Sprintf("Release %d", len(r.Releases))})
		}
	}
}

// The warning goes from the matcher into the saved result and the Review list.
func TestAutoMatchWarnsOfAnotherSinger(t *testing.T) {
	for _, withRelease := range []bool{true, false} {
		f := newDryRunFixture(t)
		s := f.s
		j := mustJob(t, s)
		j.Proposed.Tags["ARTIST"] = []string{"Cover singer"}
		if !withRelease {
			delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_TRACKID")
		}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if err := s.autoMatchOne(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := autoQueueStatus(t, s, j.ID)
		if got.Status != "matched" || got.Song == nil || got.Song.Fields[0].Match != "合成曲" || got.Song.Fields[1].File != "Cover singer" || got.Song.Fields[1].Match != "甲" || strings.Join(got.Song.Warnings(), "") != "artist" {
			t.Fatalf("release %t: %+v, song %+v", withRelease, got, got.Song)
		}
		var listed string
		if _, _, err := s.VisitReviewPage(0, func(item ReviewListItem) { listed = item.MatchDiffers }); err != nil || listed != "artist" {
			t.Fatalf("Review list says %q: %v", listed, err)
		}
	}
}

// The release of the file tags can name the song when the recording lookup
// fails. A person must see that failure and what was not compared.
func TestAutoMatchShowsAFailedRecordingLookup(t *testing.T) {
	f := newDryRunFixture(t)
	release := f.mb.reply
	f.mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.Contains(r.URL.Path, "/recording/") {
			return release(w, r)
		}
		w.WriteHeader(500)
		return true
	})
	// Read what Review reads: the saved result.
	if err := f.s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.AutoMatchStatus(mustJob(t, f.s).ID)
	if err != nil || got.Status != "matched" || got.Song == nil || got.Song.Partial == "" || !strings.Contains(strings.Join(got.Attempts, "\n"), "MusicBrainz recording: "+got.Song.Partial) {
		t.Fatalf("%+v %+v %v", got, got.Song, err)
	}
}

// Without its names, a match is no result: nobody could see a wrong singer.
func TestAutoMatchNeedsTheNamesOfTheMatch(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
	delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
	delete(j.Proposed.Tags, "MUSICBRAINZ_TRACKID")
	f.mb.respond(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(500); return true })
	got, err := f.s.identifyAutoMatch(t.Context(), j)
	if err != nil || got.Status != "retry" || got.Song != nil || !strings.Contains(got.Summary, "title and artist could not be read") {
		t.Fatalf("%+v %v", got, err)
	}
}

// A saved match from an earlier version has no comparison, so it runs again.
func TestAutoMatchChecksOldMatchesAgain(t *testing.T) {
	s, reopen := testStore(t)
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	for id, body := range map[int64]string{j.ID: `{"Status":"matched"}`, 91: `{"Status":"matched","Song":{"ID":"x"}}`, 92: `{"Status":"exhausted"}`} {
		status := "matched"
		if id == 92 {
			status = "exhausted"
		}
		if _, err := s.db.Exec("INSERT INTO auto_match_results VALUES(?,?,?,?,1,0,0,'')", id, "t", status, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s = reopen()
	defer s.Close()
	var left string
	if err := s.db.QueryRow("SELECT group_concat(job) FROM (SELECT job FROM auto_match_results ORDER BY job)").Scan(&left); err != nil || left != "91,92" {
		t.Fatalf("left %q: %v", left, err)
	}
	if k := mustJob(t, s); k.Revision != j.Revision || k.State != j.State {
		t.Fatal("the migration changed a job")
	}
}
