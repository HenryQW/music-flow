package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestDiscardITunesArtistProtectedForm(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprintf("different=%t", different), func(t *testing.T) {
			dir := t.TempDir()
			input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
			if err := os.Mkdir(input, 0700); err != nil {
				t.Fatal(err)
			}
			s, err := flow.Open(data, input, filepath.Join(dir, "output"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			src := []byte("synthetic source bytes, not media")
			j := flow.Job{ID: 1, Revision: 1, Source: "test.flac", SourceHash: fmt.Sprintf("%x", sha256.Sum256(src)), State: "review", Duration: 1,
				Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Imported title"}, "ARTIST": {"Imported artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Album artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"}, "COMMENT": {"Unverified reference"}}}}
			j.Selected = &flow.Selection{Candidate: flow.Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Artist: "Store <artist>", Title: "Store title", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 1000}, SourceHash: j.SourceHash, UniqueTrack: true, At: time.Now().UTC()}
			j.DraftITunesArtist = &flow.ITunesArtistChoice{Selection: *j.Selected, Note: "Unapproved <script>credit</script>", At: time.Now().UTC()}
			if different {
				m := j.Proposed
				j.Approved, j.ApprovedSourceHash, j.NewIdentity = &m, "earlier version", j.SourceHash
				j.ITunesArtist = &flow.ITunesArtistChoice{Note: "Earlier approved <artist>"}
			}
			if err = os.WriteFile(filepath.Join(input, j.Source), src, 0600); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			raw, _ := json.Marshal(j)
			if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(raw)); err != nil {
				t.Fatal(err)
			}
			handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
			}
			var cookies []*http.Cookie
			request := func(method, path string, form url.Values, origin string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", origin)
				for _, c := range cookies {
					r.AddCookie(c)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if fresh := w.Result().Cookies(); len(fresh) > 0 {
					cookies = fresh
				}
				return w
			}
			path := "/review/itunes-artist/discard"
			if w := request("POST", path, nil, ""); w.Code != 401 {
				t.Fatal("discard not authenticated", w.Code)
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			page := request("GET", "/login", nil, "").Body.String()
			if w := request("POST", "/login", url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
				t.Fatal("login failed", w.Code)
			}
			page = request("GET", "/review?id=1", nil, "").Body.String()
			ordinary := regexp.MustCompile(`(?s)<form method="post" action="/approve".*?</form>`).FindString(page)
			if strings.Count(ordinary, "<form") != 1 || !strings.Contains(ordinary, `formaction="`+path+`"`) || !strings.Contains(page, "Unapproved &lt;script&gt;credit&lt;/script&gt;") || regexp.MustCompile(`id="discard-itunes-artist"[^>]*\b(checked|required)\b`).MatchString(page) {
				t.Fatal("discard missing from ordinary form, evidence unsafe or consent preselected")
			}
			form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {"1"}, "itunes_artist_source": {j.SourceHash}, "discard_itunes_artist": {"yes"}, "note": {"Edited <identity>"}, "profile": {"1"}, "designation:COMMENT": {"uncertain"}, "identifier_note": {"Pending <reference>"}, "itunes_title_note": {"Pending <title> evidence"}, "itunes_artist_note": {"Pending <artist> evidence"}, "confirm_itunes_artist": {"yes"}, "accept": {"yes"}}
			for _, key := range flow.Core {
				form.Set(key, j.Shown(key))
			}
			form.Set("ALBUM", "Manual <album>")
			for _, trial := range []struct {
				key    string
				values []string
				status int
			}{
				{"discard_itunes_artist", nil, 400}, {"discard_itunes_artist", []string{"yes", "yes"}, 400}, {"discard_itunes_artist", []string{"no"}, 400},
				{"revision", []string{"0"}, 400}, {"revision", []string{"1", "1"}, 400}, {"itunes_artist_source", []string{"stale"}, 400}, {"itunes_artist_source", nil, 400},
				{"ARTIST", nil, 400}, {"ARTIST", []string{"a", "b"}, 400}, {"TITLE", []string{"Bad\x00title"}, 400}, {"note", nil, 400}, {"id", []string{"1", "2"}, 400}, {"csrf", []string{"bad"}, 403},
			} {
				bad, _ := url.ParseQuery(form.Encode())
				bad[trial.key] = trial.values
				w := request("POST", path, bad, "")
				if w.Code != trial.status {
					t.Fatal(trial.key, w.Code)
				}
				body := w.Body.String()
				if trial.key == "discard_itunes_artist" && (!strings.Contains(body, `href="#discard-itunes-artist"`) || !strings.Contains(body, "Edited &lt;identity&gt;") || !strings.Contains(body, "Manual &lt;album&gt;") || !strings.Contains(body, "Pending &lt;reference&gt;") || !strings.Contains(body, "Pending &lt;artist&gt; evidence")) {
					t.Fatal("consent error lost escaped pending edits or accessible link")
				}
				if trial.key == "itunes_artist_source" && (!strings.Contains(body, "Submitted tag choices — not restored") || strings.Contains(body, `value="uncertain" selected`)) {
					t.Fatal("stale inputs moved to current review")
				}
				if regexp.MustCompile(`id="discard-itunes-artist"[^>]*\bchecked\b`).MatchString(body) {
					t.Fatal("discard consent retained")
				}
				if got, _ := s.Get(j.ID); !reflect.DeepEqual(got, j) {
					t.Fatal("refusal changed review")
				}
			}
			if w := request("POST", path, form, "https://other.invalid"); w.Code != 403 {
				t.Fatal("cross-origin discard accepted")
			}
			if w := request("POST", path+"?discard_itunes_artist=yes", form, ""); w.Code != 400 {
				t.Fatal("query fields accepted")
			}
			w := request("POST", path, form, "")
			if w.Code != 200 {
				t.Fatal("discard failed", w.Code, w.Body.String())
			}
			page = w.Body.String()
			got, _ := s.Get(j.ID)
			if got.DraftITunesArtist != nil || got.Shown("ARTIST") != "Imported artist" || got.Draft["ALBUM"] != "Manual <album>" || !reflect.DeepEqual(j.ITunesArtist, got.ITunesArtist) || !reflect.DeepEqual(j.Selected, got.Selected) || !reflect.DeepEqual(j.Approved, got.Approved) {
				t.Fatal("discard changed wrong values")
			}
			if strings.Contains(page, `formaction="`+path+`"`) || !strings.Contains(page, `value="uncertain" selected`) || !strings.Contains(page, "Pending &lt;reference&gt;") || !strings.Contains(page, "Pending &lt;title&gt; evidence") || !strings.Contains(page, `value="1" selected`) || !strings.Contains(page, `>Imported artist</textarea>`) {
				t.Fatal("success lost pending inputs, retained discard, or showed old artist proposal")
			}
			if w = request("POST", path, form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted tag choices — not restored") {
				t.Fatal("stale replay restored inputs")
			}
			form.Set("revision", strconv.Itoa(got.Revision))
			if w = request("POST", path, form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "No unapproved iTunes artist decision") {
				t.Fatal("absent choice accepted", w.Code)
			}
			if err = s.Action(got.ID, got.Revision, "skip"); err != nil {
				t.Fatal(err)
			}
			if w = request("POST", path, form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Pending &lt;artist&gt; evidence") || strings.Contains(w.Body.String(), `formaction="`+path+`"`) {
				t.Fatal("stale skipped review lost pending evidence or offered discard")
			}
		})
	}
}
