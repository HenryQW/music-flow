package web

import (
	"database/sql"
	"fmt"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// Reuse the layout test's authenticated browser, synthetic sources and saved
// exact-edition observation. No extra provider or source fixture is needed.
func testReleaseComposerForms(t *testing.T, s *flow.Store, database string, j flow.Job, request func(string, string, url.Values, string) *httptest.ResponseRecorder, field func(string, string) string) {
	path := fmt.Sprintf("/release/composers?release=%d&track=%d", j.Release.ID, j.ID)
	before, _ := s.List()
	form := func(action string) url.Values {
		t.Helper()
		w := request("GET", path, nil, "")
		if w.Code != 200 {
			t.Fatal("composer page", w.Code, w.Body.String())
		}
		page := w.Body.String()
		if regexp.MustCompile(`id="composer-(classification-)?consent"[^>]*\bchecked\b`).MatchString(page) {
			t.Fatal("consent was preselected")
		}
		v := url.Values{"action": {action}}
		for _, key := range []string{"csrf", "release", "track", "revision", "binding"} {
			v.Set(key, field(page, key))
		}
		return v
	}
	post := func(v url.Values) {
		t.Helper()
		if w := request("POST", "/release/composers", v, ""); w.Code != 303 {
			t.Fatal("composer save", w.Code, w.Body.String())
		}
	}
	start := form("start")
	for _, tc := range []struct {
		key    string
		values []string
		code   int
	}{
		{"csrf", []string{"bad"}, 403}, {"csrf", []string{start.Get("csrf"), start.Get("csrf")}, 400},
		{"release", []string{start.Get("release"), start.Get("release")}, 400},
		{"binding", []string{strings.Repeat("x", 64)}, 400}, {"revision", []string{"-1"}, 400},
		{"action", []string{"unknown"}, 400}, {"unknown", []string{"<script>rejected</script>"}, 400},
		{"binding", []string{strings.Repeat("x", 65536)}, 400},
	} {
		v, _ := url.ParseQuery(start.Encode())
		v[tc.key] = tc.values
		if w := request("POST", "/release/composers", v, ""); w.Code != tc.code {
			t.Fatal(tc.key, w.Code, w.Body.String())
		}
	}
	if w := request("POST", "/release/composers?consent=yes", start, ""); w.Code != 400 {
		t.Fatal("mixed query/body accepted")
	}
	if w := request("POST", "/release/composers", start, "https://other.invalid"); w.Code != 403 {
		t.Fatal("cross-origin accepted")
	}
	post(start)
	if w := request("POST", "/release/composers", start, ""); w.Code != 400 {
		t.Fatal("replayed start accepted")
	}
	for i := 0; i < 3; i++ {
		v := form("position")
		v.Set("position", strconv.Itoa(i))
		v.Set("composers", "person:a | 同名 <credit> | Booklet person one\r\nperson:b | 同名 <credit> | Booklet person two")
		v.Set("material", "<script>material</script>\r\nExact booklet page")
		v.Set("assessment", "Complete credit list\r\nExact edition")
		post(v)
	}
	for rank, id := range []string{"person:b", "person:a"} {
		v := form("shared")
		v.Set("identity", id)
		v.Set("name", "同名 <credit>")
		v.Set("evidence", "Exact shared name reconciles every position")
		v.Set("rank", strconv.Itoa(rank+1))
		post(v)
	}
	v := form("assessment")
	for key, value := range map[string]string{"edition": "Exact edition <edition>\r\nBooklet catalogue number", "inventory": "One medium, all three positions from booklet", "coverage": "All composers at all positions, including the absent source", "classification": "Classical", "reason": "Classical performance, independently reviewed"} {
		v.Set(key, value)
	}
	post(v)
	accept := form("accept")
	accept.Set("classification", "Classical")
	accept.Set("classification_consent", "yes")
	accept.Set("consent", "yes")
	for _, key := range []string{"classification_consent", "consent"} {
		for _, value := range []string{"", "no", "yes,yes"} {
			trial, _ := url.ParseQuery(accept.Encode())
			if value == "" {
				trial.Del(key)
			} else if value == "yes,yes" {
				trial[key] = []string{"yes", "yes"}
			} else {
				trial.Set(key, value)
			}
			if w := request("POST", "/release/composers", trial, ""); w.Code != 400 {
				t.Fatal("missing, false or repeated independent consent accepted", key, value, w.Code)
			}
		}
	}
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var layout string
	if err = db.QueryRow("SELECT body FROM release_layouts WHERE release=?", j.Release.ID).Scan(&layout); err != nil {
		t.Fatal(err)
	}
	corrupt := func(body string) {
		t.Helper()
		if _, err := db.Exec("UPDATE release_layouts SET body=? WHERE release=?", body, j.Release.ID); err != nil {
			t.Fatal(err)
		}
	}
	// The rejected form's specific error and escaped text survive a read failure.
	corrupt("{unreadable")
	rejected, _ := url.ParseQuery(accept.Encode())
	rejected.Set("unknown", "<script>retain rejected evidence</script>")
	w := request("POST", "/release/composers", rejected, "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "composer fields must be known") || !strings.Contains(w.Body.String(), "Current layout cannot be read") || !strings.Contains(w.Body.String(), "&lt;script&gt;retain rejected evidence&lt;/script&gt;") || strings.Contains(w.Body.String(), "<script>retain") {
		t.Fatal("read failure lost specific error or escaped evidence", w.Code, w.Body.String())
	}
	corrupt(layout)
	post(accept)
	accepted, err := s.ReleaseComposerPreview(j.Release.ID, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Record.Shared[0].Identity != "person:b" || accepted.Record.Shared[1].Identity != "person:a" || accepted.Record.ClassificationAcceptedAt.IsZero() {
		t.Fatal("accepted form lost shared order or separate consent")
	}
	corrupt("{unreadable")
	page := request("GET", path, nil, "").Body.String()
	if !strings.Contains(page, "Accepted historical composer authority") || !strings.Contains(page, "Current layout cannot be read") || !strings.Contains(page, "&lt;script&gt;material&lt;/script&gt;") || strings.Contains(page, `action="/release/composers"`) {
		t.Fatal("unreadable layout hid accepted history or offered mutation", page)
	}
	corrupt(layout)
	after, _ := s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("composer forms changed jobs")
	}
}
