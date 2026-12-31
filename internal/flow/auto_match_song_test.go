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
	one := func(title, more string) string {
		return `{"id":"` + mbRecording + `","title":"` + title + `","artist-credit":[{"name":"Alpha","joinphrase":""}]` + more + `}`
	}
	plain, instrumental, remark, inTitle := one("Song", ""), one("Song (Instrumental)", ""), one("Song", `,"disambiguation":"live, 2001"`), one("Song (feat. Beta)", "")
	const signs = `{"id":"` + mbRecording + `","title":"Don’t Stop… (It’s “Cafe”) – One","artist-credit":[{"name":"Vélanté","joinphrase":" & "},{"name":"QX/ZT","joinphrase":""}],"releases":[{"title":"Rock’n’Roll – Vol. 1"}]}`
	const pair = `{"id":"` + mbRecording + `","title":"Song","artist-credit":[{"name":"甲一","joinphrase":"、"},{"name":"乙二","joinphrase":""}]}`
	const wa = `{"id":"` + mbRecording + `","title":"Song","artist-credit":[{"name":"甲一","joinphrase":"、"},{"name":"和田","joinphrase":""}]}`
	const joinedPair = `{"id":"` + mbRecording + `","title":"Song","artist-credit":[{"name":"甲一和乙二","joinphrase":""}]}`
	const titleGuest = `{"id":"` + mbRecording + `","title":"Song","artist-credit":[{"name":"Alpha","joinphrase":" feat. "},{"name":"Beta","joinphrase":""}]}`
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
		{"live version", answer, []string{"測試樂章 (Live)"}, []string{"合成樂隊"}, "第一張專輯", "similar same same same", "kind of recording"},
		{"extra singer in the file", answer, []string{"測試樂章"}, []string{"合成樂隊", "另一位歌手"}, "", "same similar unknown same", "list of singers"},
		{"no tags", answer, nil, nil, "", "unknown unknown unknown same", ""},
		{"one text for all singers", duet, []string{"Song"}, []string{"One, Two feat. Three"}, "", "same same unknown unknown", ""},
		{"exact names", duet, []string{"Song"}, []string{"One & Two", "Three"}, "", "same same unknown unknown", ""},
		{"first singer only", duet, []string{"Song"}, []string{"One"}, "", "same similar unknown unknown", "list of singers"},
		{"guests in brackets", guests, []string{"Song (No. 1)"}, []string{"Alpha (feat. Beta & Gamma)"}, "", "same same unknown unknown", ""},
		{"guests in wide brackets", guests, []string{"Song (No.1)"}, []string{"Alpha（feat. Beta、Gamma）"}, "", "similar same unknown unknown", ""},
		{"no space after feat.", guests, []string{"Song (No. 1) [feat. Beta]"}, []string{"Alpha feat.Beta × Gamma"}, "", "similar same unknown unknown", ""},
		{"and for a sign", guests, []string{"Song (No. 1)"}, []string{"Alpha and Beta and Gamma"}, "", "same same unknown unknown", ""},
		{"another singer in the brackets", guests, []string{"Song (No. 2)"}, []string{"Delta (feat. Beta & Gamma)"}, "", "differs differs unknown unknown", "title and artist"},
		{"another number", guests, []string{"Song (No. 12)"}, []string{"Alpha"}, "", "differs similar unknown unknown", "title and list of singers"},
		{"brackets in a name", bracket, []string{"Song (Live 2001)"}, []string{"(G)Group feat. Beta"}, "", "similar same unknown unknown", ""},
		{"brackets in a name, two values", bracket, []string{"Song (Night)"}, []string{"(G)Group", "Beta"}, "", "differs same unknown unknown", "title and kind of recording"},
		{"one right and one wrong singer", duet, []string{"Song"}, []string{"Three", "Four"}, "", "same differs unknown unknown", "artist"},
		// Another way to write the same thing is no warning.
		{"typographic signs", signs, []string{"Don't Stop... (It's \"Café\") - One"}, []string{"Velante", "QX/ZT"}, "Rock'n'Roll - Vol. 1", "same same same unknown", ""},
		{"wide signs", signs, []string{"Ｄｏｎ＇ｔ　Ｓｔｏｐ… （It's ＂Cafe\u0301＂） — One"}, []string{"VÉLANTÉ", "ＱＸ／ＺＴ"}, "Rock’n’Roll — Vol. 1", "same same same unknown", ""},
		{"singers with _", pair, []string{"Song"}, []string{"甲一_乙二"}, "", "same same unknown unknown", ""},
		{"singers with |", pair, []string{"Song"}, []string{"甲一 | 乙二"}, "", "same same unknown unknown", ""},
		{"singers with \\", pair, []string{"Song"}, []string{"甲一\\乙二"}, "", "same same unknown unknown", ""},
		{"singers with a space", pair, []string{"Song"}, []string{"乙二 甲一"}, "", "same same unknown unknown", ""},
		{"singers with 和", pair, []string{"Song"}, []string{"甲一和乙二"}, "", "same same unknown unknown", ""},
		{"singers with spaces and 和", pair, []string{"Song"}, []string{"甲一 和 乙二"}, "", "same same unknown unknown", ""},
		{"singers with 和 in the match", joinedPair, []string{"Song"}, []string{"乙二", "甲一"}, "", "same same unknown unknown", ""},
		{"和 inside one name", pair, []string{"Song"}, []string{"甲一和丙三"}, "", "same differs unknown unknown", "artist"},
		{"guest in the title", titleGuest, []string{"Song feat. Beta"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"guest in the title of the match", inTitle, []string{"Song"}, []string{"Alpha", "Beta"}, "", "similar same unknown unknown", ""},
		{"another guest in the title", titleGuest, []string{"Song feat. Delta"}, []string{"Alpha"}, "", "similar differs unknown unknown", "artist"},
		// Another version is no clear match.
		{"instrumental match", instrumental, []string{"Song"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"伴奏 in the file", plain, []string{"Song (伴奏)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"伴奏 for instrumental", instrumental, []string{"Song（伴奏）"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"remark of the match", remark, []string{"Song"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"live album in the file", remark, []string{"Song"}, []string{"Alpha"}, "Alpha: Live 2001", "same same unknown unknown", ""},
		{"cover in the singer", plain, []string{"Song"}, []string{"Alpha (cover by Beta)"}, "", "same similar unknown unknown", "kind of recording"},
		{"live in the name of the song", one("Live Forever", `,"disambiguation":"live, 1996"`), []string{"Live Forever"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"live in the name of the album", remark, []string{"Song"}, []string{"Alpha"}, "Live Through It", "similar same unknown unknown", "kind of recording"},
		// The name confirms a kind also without brackets.
		{"live at the end of both titles", one("Song Live", `,"disambiguation":"live, 2001"`), []string{"Song Live"}, []string{"Alpha"}, "", "same same unknown unknown", ""},
		{"instrumental without brackets", instrumental, []string{"Song Instrumental"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"现场版 without brackets", one("合成曲（现场版）", ""), []string{"合成曲 现场版"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"伴奏 without brackets", one("合成曲 (伴奏)", ""), []string{"合成曲伴奏"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"live album with a sign", remark, []string{"Song"}, []string{"Alpha"}, "Alpha Live!", "same same unknown unknown", ""},
		{"live tour", remark, []string{"Song"}, []string{"Alpha"}, "Alpha Live Tour 2010", "same same unknown unknown", ""},
		{"unplugged album", one("Song", `,"disambiguation":"live, acoustic"`), []string{"Song"}, []string{"Alpha"}, "Alpha Unplugged", "same same unknown unknown", ""},
		{"concert album", remark, []string{"Song"}, []string{"Alpha"}, "The Concert in the Garden", "same same unknown unknown", ""},
		{"live as a verb", remark, []string{"Song"}, []string{"Alpha"}, "The Way We Live", "similar same unknown unknown", "kind of recording"},
		{"cover in the name of the song", one("Cover Me", `,"disambiguation":"cover"`), []string{"Cover Me"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"粤语 in the file", plain, []string{"Song (粤语)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"粵語版 for Cantonese", one("Song", `,"disambiguation":"Cantonese"`), []string{"Song (粵語版)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"language without the word version", one("Song (English version)", ""), []string{"Song (English)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"language in the name of the song", one("English Rain", ""), []string{"English Rain"}, []string{"Alpha"}, "", "same same unknown unknown", ""},
		{"other languages", one("Song (Japanese Ver.)", ""), []string{"Song (国语版)"}, []string{"Alpha"}, "", "differs same unknown unknown", "title and kind of recording"},
		{"DJ版", plain, []string{"Song (DJ版)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"DJ Mix for DJ版", one("Song (DJ Mix)", ""), []string{"Song (DJ版)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"钢琴版 for Piano Version", one("Song (Piano Version)", ""), []string{"Song（钢琴版）"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"sped up", one("Song (Sped Up)", ""), []string{"Song"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"slowed", one("Song - Slowed + Reverb", ""), []string{"Song"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"Korean in Japanese text", one("Song (Korean Ver.)", ""), []string{"Song (韓国語版)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"日本語バージョン", one("Song (Japanese Version)", ""), []string{"Song (日本語バージョン)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"中文 for Chinese Ver.", one("Song (Chinese Ver.)", ""), []string{"Song (中文)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"国 for Mandarin", one("Song (Mandarin Version)", ""), []string{"Song (国)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"language without brackets", one("Song (English)", ""), []string{"Song English"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"language at the end of the name", one("Speak English (Live)", ""), []string{"Speak English"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"DJ with a name", plain, []string{"Song (DJ阿某版)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"speed up", plain, []string{"Song (Speed Up Ver.)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"solo piano", plain, []string{"Song (Solo Piano)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"reprise", one("Song (Reprise)", ""), []string{"Song"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"guest in wide brackets", titleGuest, []string{"Song（feat. Beta）"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"guest in lenticular brackets", titleGuest, []string{"Song【feat. Beta】"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"guest named by with", titleGuest, []string{"Song (with Beta)"}, []string{"Alpha"}, "", "similar same unknown unknown", ""},
		{"guest before a dash", titleGuest, []string{"Song feat. Beta - Live"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"with is no guest", one("Song (With You)", ""), []string{"Song (With Me)"}, []string{"Alpha"}, "", "differs same unknown unknown", "title"},
		{"name that begins with 和", wa, []string{"Song"}, []string{"甲一 和田"}, "", "same same unknown unknown", ""},
		{"off-vocal", plain, []string{"Song (off-vocal)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
		{"live with a year", plain, []string{"Song (Live2001)"}, []string{"Alpha"}, "", "similar same unknown unknown", "kind of recording"},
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
		if list, err := s.AutoMatchChoices(t.Context(), mustJob(t, s), got); err != nil || len(list) != 0 {
			t.Fatalf("the match is a candidate without names too: %+v %v", list, err)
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

// A saved match from an earlier version has no comparison, so it runs again. One
// with an earlier comparison runs again too, but it stays until then.
func TestAutoMatchChecksOldMatchesAgain(t *testing.T) {
	s, reopen := testStore(t)
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	left := func() (jobs string) {
		t.Helper()
		if err := s.db.QueryRow("SELECT COALESCE(group_concat(job),'') FROM (SELECT job FROM auto_match_results ORDER BY job)").Scan(&jobs); err != nil {
			t.Fatal(err)
		}
		return jobs
	}
	policy := func(enabled bool) {
		t.Helper()
		_, revision, err := s.AutoMatchPolicy()
		if err == nil {
			err = s.SetAutoMatchEnabled(enabled, revision)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	policy(false)
	for id, body := range map[int64]string{j.ID: `{"Status":"matched"}`, 91: `{"Status":"matched","Song":{"ID":"x"}}`, 92: `{"Status":"exhausted"}`, 93: fmt.Sprintf(`{"Status":"matched","Song":{"ID":"x","Rules":%d}}`, songRules)} {
		status := "matched"
		if id == 92 {
			status = "exhausted"
		}
		if _, err := s.db.Exec("INSERT INTO auto_match_results VALUES(?,?,?,?,1,0,0,'')", id, "t", status, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	kept := func() (jobs string) {
		t.Helper()
		if err := s.db.QueryRow("SELECT COALESCE(group_concat(job),'') FROM (SELECT job FROM auto_match_results WHERE status='kept' AND json_extract(CAST(body AS TEXT),'$.Status')='kept' AND json_extract(CAST(body AS TEXT),'$.Song.ID')='x' ORDER BY job)").Scan(&jobs); err != nil {
			t.Fatal(err)
		}
		return jobs
	}
	// A match without names goes at once. One with an earlier comparison stays
	// readable until the matcher makes it again, which needs matching on.
	s.Close()
	s = reopen()
	if got := left(); got != "91,92,93" || kept() != "" {
		t.Fatalf("matching off, left %q, kept %q", got, kept())
	}
	policy(true)
	if got := left(); got != "91,92,93" || kept() != "91" {
		t.Fatalf("matching on, left %q, kept %q", got, kept())
	}
	if _, err := s.db.Exec(`INSERT INTO auto_match_results VALUES(94,'t','matched',CAST('{"Status":"matched","Song":{"ID":"x"}}' AS BLOB),1,0,0,'')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	defer s.Close()
	if got := left(); got != "91,92,93,94" || kept() != "91,94" {
		t.Fatalf("a start with matching on, left %q, kept %q", got, kept())
	}
	if k := mustJob(t, s); k.Revision != j.Revision || k.State != j.State {
		t.Fatal("the migration changed a job")
	}
}
