package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// The saved record of song 2 is a copy of song 1, with its ID. No address of song 2
// may offer a form or a link for song 1, or write one of the two records.
func TestNoRouteActsOnTheSongInsideAnotherRecord(t *testing.T) {
	code, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`mux\.HandleFunc\("(GET|POST) ([^"]+)"`).FindAllStringSubmatch(string(code), -1)
	if len(routes) < 150 {
		t.Fatalf("found only %d routes", len(routes))
	}
	// These pages list all songs, and song 1 is one of them.
	lists := map[string]bool{"/{$}": true, "/jobs": true, "/scan": true, "/action": true, "/review/next": true, "/notifications/lidarr/action": true}
	first := regexp.MustCompile(`name="(id|job)" value="1"|[?&](id|job)=1\b`)
	f := recordingIdentityWebFixture(t)
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.input, "Folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.input, "Folder/Broken.flac"), []byte("other bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	form := initialArtistForm(t, f)
	if _, err := f.db.Exec("INSERT INTO jobs(id,source,body) SELECT 2,'Folder/Broken.flac',json_set(body,'$.Proposed.Tags.TITLE[0]','Broken title') FROM jobs WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"id": "2", "job": "2", "consent": "yes", "confirm": "yes", "save_primary": f.job.SourceHash, "field": "TITLE", "flag": "lock", "enabled": "true"} {
		form.Set(key, value)
	}
	records := func() (bodies [2]string) {
		for i := range bodies {
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", i+1).Scan(&bodies[i]); err != nil {
				t.Fatal(err)
			}
		}
		return bodies
	}
	before := records()
	for _, route := range routes {
		method, path := route[1], route[2]
		if path == "/login" || path == "/logout" {
			continue
		}
		actions := []string{""}
		if path == "/action" {
			actions = []string{"skip", "review", "rebuild", "retry", "refresh", "cancel", "approve"}
		}
		for _, action := range actions {
			address, body := strings.TrimSuffix(path, "{$}"), ""
			if form.Set("action", action); method == "POST" {
				body = form.Encode()
			} else {
				address += "?id=2&job=2"
			}
			w := f.request(method, address, body, "")
			if found := first.FindString(w.Body.String() + w.Header().Get("Location")); found != "" && !lists[path] {
				t.Errorf("%s %s answers %d with %s", method, path, w.Code, found)
			}
			if path == "/action" && (w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), flow.DamagedMessage)) {
				t.Errorf("the action %s: status %d, in plain words %t", action, w.Code, strings.Contains(w.Body.String(), flow.DamagedMessage))
			}
			if after := records(); after != before {
				t.Fatalf("%s %s %s changed song 1: %t, song 2: %t", method, path, action, after[0] != before[0], after[1] != before[1])
			}
		}
	}
}
