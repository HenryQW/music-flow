package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestPublishedLRCLIBRefreshForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(input, "Song.flac")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", src).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	data := filepath.Join(dir, "data")
	store, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, err := store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"}, "LYRICS": {"Old synthetic text"}}, Lyrics: "Old synthetic text"}
	if err = store.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, err = store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	now := time.Now().UTC()
	sel := flow.LRCLIBLyricSelection{Source: j.Source, SourceHash: j.SourceHash, Record: flow.LRCLIBResult{ID: 4101, Title: "Song", Artist: "Artist", Album: "Album", Duration: j.Duration}, SearchTitle: "Song", SearchArtist: "Artist", SearchAt: now, SearchRevision: 1}
	evidence := flow.LRCLIBLyricEvidence{Selection: sel, Record: sel.Record, ResponseSHA256: strings.Repeat("a", 64), Basis: "Synthetic rights", IdentityNote: "Synthetic identity", Title: "Song", Artist: "Artist", Album: "Album", Duration: j.Duration, PermittedAt: now, ObservedAt: now, ChosenAt: now}
	j.Approved.Lyrics = "Old synthetic text"
	j.Approved.Tags["LYRICS"] = []string{"Old synthetic text"}
	j.Approved.LRCLIBLyrics = &evidence
	epoch := store.Settings().PriorityEpoch
	j.PublishedLRCLIB = &flow.PublishedLRCLIBPreview{Revision: j.Revision, Evidence: evidence, Order: store.Settings().Priority, PriorityEpoch: &epoch, Winner: "LRCLIB", WinnerExt: ".lrc", WinnerText: "[00:00.10]New <plain> lyric", ObservedAt: now, Status: "observed", Outcome: flow.LRCLIBLyricOutcome{Selection: sel, Record: sel.Record, Status: "candidate", Plain: "New <plain> lyric", Timed: "[00:00.10]New <plain> lyric", ResponseSHA256: strings.Repeat("b", 64)}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	handler, err := NewWithAnonymousAccess(store, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	page := request("GET", "/lyrics?id=1", nil).Body.String()
	for _, want := range []string{"Fetch this LRCLIB record", "Old synthetic text", "New &lt;plain&gt; lyric", "name=\"confirm\"", "name=\"type\""} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %q", want)
		}
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)[1]
	form := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"apply"}, "type": {".lrc"}}
	if w := request("POST", "/lyrics/lrclib", form); w.Code != 400 {
		t.Fatalf("missing confirmation accepted: %d", w.Code)
	}
	form.Set("confirm", "yes")
	if w := request("POST", "/lyrics/lrclib", form); w.Code != http.StatusSeeOther {
		t.Fatalf("apply: %d %s", w.Code, w.Body.String())
	}
	j, err = store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "queued" || j.Approved.Value("LYRICS") != "New <plain> lyric" {
		t.Fatalf("not queued: %+v", j.Approved)
	}
}
