package web

import (
	"bytes"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestOptionalIdentifierForms(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	src := filepath.Join(input, "Song.flac")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", src).CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	rawKey := "LOCAL <REFERENCE>"
	tags := map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"},
		"URL": {"https://example.invalid/old"}, "COMMENT": {"Reference <123>"}, rawKey: {"Reference A", "Reference B"}, "LICENSE": {"Required rights text"}, "LYRICS": {"Synthetic lyrics"}, "USLT:ENG": {"Untimed content"}, "SYLT:ENG": {"Timed content"}}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	s, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	get := func() flow.Job {
		t.Helper()
		j, e := s.Get(1)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	for _, text := range []string{"Unrecognized fields may contain identifiers", "Outgoing snapshot values", html.EscapeString(rawKey), "Reference &lt;123&gt;", "required rights information", "lyric sidecar"} {
		if !strings.Contains(page, text) {
			t.Fatalf("review omitted %q", text)
		}
	}
	j := get()
	form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "note": {"Synthetic identity evidence"}, "complete": {"yes"}, "profile": {"1"}, "designation:URL": {"verify"}}
	for _, k := range flow.Core {
		form.Set(k, j.Proposed.Value(k))
	}
	// Both ordinary endpoints require exactly one completion value. A previous
	// client that sends the original complete=yes value remains valid below.
	for _, path := range []string{"/approve", "/approve/next"} {
		for _, values := range [][]string{nil, {"yes", "yes"}} {
			trial, _ := url.ParseQuery(form.Encode())
			trial.Set("identifier_note", "Exact address evidence")
			if values == nil {
				trial.Del("complete")
			} else {
				trial["complete"] = values
			}
			w := request("POST", path, trial)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Confirm that this source has completed importing") || !reflect.DeepEqual(get(), j) {
				t.Fatalf("%s accepted missing or repeated completion: %d", path, w.Code)
			}
		}
	}
	// The ordinary approval endpoint rejects evidence-free, forged and stale
	// decisions without saving any part of the requested approval.
	for _, change := range []struct{ key, value, want string }{
		{"identifier_note", "", "Record the identifier evidence"},
		{"complete", "", "Confirm that this source has completed importing"},
		{"designation:forged", "uncertain", "not offered"},
		{"identifier:forged", "omit", "not offered"},
		{"designation:LICENSE", "uncertain", "rights fields"},
		{"designation:LYRICS", "identifier", "lyrics"},
		{"designation:USLT:ENG", "identifier", "lyrics"},
		{"designation:SYLT:ENG", "uncertain", "lyrics"},
		{"designation:TITLE", "identifier", "required fields"},
		{"revision", strconv.Itoa(j.Revision - 1), "Review changed"},
	} {
		trial, _ := url.ParseQuery(form.Encode())
		trial.Set("identifier_note", "Exact address evidence")
		trial.Set(change.key, change.value)
		w := request("POST", "/approve", trial)
		if w.Code != 400 || !strings.Contains(w.Body.String(), change.want) {
			t.Fatalf("%s: %d, missing %q", change.key, w.Code, change.want)
		}
		if change.key == "complete" && !strings.Contains(w.Body.String(), `href="#complete"`) {
			t.Fatal("missing completed-import error link")
		}
		if !reflect.DeepEqual(get(), j) {
			t.Fatal("rejected request changed the job")
		}
	}
	form.Set("designation:URL", "uncertain")
	form.Set("designation:COMMENT", "identifier")
	form.Set("designation:"+rawKey, "verify")
	form.Set("identifier_note", "Synthetic release lists both exact references")
	if w := request("POST", "/approve", form); w.Code != 303 {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil || get().State != "published" {
		t.Fatal("publication failed:", e, get().Message)
	}
	j = get()
	page = request("GET", "/identifiers?id=1", nil).Body.String()
	if !strings.Contains(page, `name="designation:`+html.EscapeString(rawKey)+`"`) || !strings.Contains(page, "Synthetic release lists both exact references") {
		t.Fatal("raw key or saved verification missing")
	}
	old := j.Owned
	output, e := os.ReadFile(filepath.Join(s.OutputPath, old[0].Path))
	if e != nil {
		t.Fatal(e)
	}
	idForm := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "designation:URL": {"verify"}}
	if w := request("POST", "/identifiers", idForm); w.Code != 400 || !strings.Contains(w.Body.String(), "Record the identifier evidence") || !strings.Contains(w.Body.String(), `value="verify" selected`) {
		t.Fatal("missing evidence not refused with choices kept")
	}
	// Repeated choices and forged raw keys cannot be hidden among valid ones.
	idForm.Set("identifier_note", "Synthetic address evidence")
	idForm.Add("designation:URL", "uncertain")
	if w := request("POST", "/identifiers", idForm); w.Code != 400 {
		t.Fatal("duplicate choice accepted")
	}
	idForm.Set("designation:URL", "verify")
	idForm.Set("designation:forged", "identifier")
	if w := request("POST", "/identifiers", idForm); w.Code != 400 {
		t.Fatal("forged designation accepted")
	}
	idForm.Del("designation:forged")
	if !reflect.DeepEqual(get(), j) {
		t.Fatal("rejected identifier decisions changed the job")
	}
	if w := request("POST", "/identifiers", idForm); w.Code != 303 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if w := request("POST", "/identifiers", idForm); w.Code != 400 || !strings.Contains(w.Body.String(), "Track changed") {
		t.Fatal("stale decision accepted")
	}
	j = get()
	if j.Approved.Designated["URL"] != "identifier" || len(j.Approved.Verified) != 2 || !reflect.DeepEqual(j.Owned, old) || j.State != "published" {
		t.Fatal("identifier save lost decisions or queued output")
	}
	after, e := os.ReadFile(filepath.Join(s.OutputPath, old[0].Path))
	if e != nil || !bytes.Equal(after, output) {
		t.Fatal("decision changed published bytes:", e)
	}
	after, e = os.ReadFile(src)
	if e != nil || !bytes.Equal(after, before) {
		t.Fatal("source changed:", e)
	}
	// After a source change the form still offers the saved outgoing values,
	// not only the current source, and it names the contradiction.
	tags["URL"] = []string{"https://example.invalid/new"}
	tags["NEW ONLY"] = []string{"Fresh source only"}
	if e = taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	if !strings.Contains(page, "the saved approval, not the new source") || !strings.Contains(page, "https://example.invalid/old") || !strings.Contains(page, "https://example.invalid/new") || !strings.Contains(page, "Conflicting evidence") || strings.Contains(page, `name="designation:NEW ONLY"`) {
		t.Fatal("review did not distinguish the outgoing snapshot")
	}
}
