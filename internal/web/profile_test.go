package web

import (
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

func TestApprovalProfileOrdinaryForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	src := filepath.Join(input, "Song.flac")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2",
		"-metadata", "title=Song", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist",
		"-metadata", "disc=1", "-metadata", "track=1", src).CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	s, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j, e := s.Get(1)
	if e != nil {
		t.Fatal(e)
	}
	history, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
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
	page = request("GET", "/settings", nil).Body.String()
	csrf := token.FindStringSubmatch(page)[1]
	settings := func(profile string) {
		t.Helper()
		settingsPage := request("GET", "/settings", nil).Body.String()
		version := regexp.MustCompile(`name="settings_version" value="([^"]+)"`).FindStringSubmatch(settingsPage)
		if len(version) != 2 {
			t.Fatal("settings version missing")
		}
		if w := request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {profile}, "settings_version": {version[1]}}); w.Code != 303 {
			t.Fatal("settings refused", w.Code)
		}
	}
	unchanged := func() {
		t.Helper()
		got, e := s.Get(j.ID)
		events, historyErr := s.History(j.ID)
		if e != nil || historyErr != nil || !reflect.DeepEqual(j, got) || !reflect.DeepEqual(history, events) {
			t.Fatal("profile display, settings or refusal changed the job", e, historyErr)
		}
	}
	if !strings.Contains(page, `value="0" selected`) || !strings.Contains(page, "stereo") || !strings.Contains(page, "mono") || !strings.Contains(page, "loses stereo separation") || !strings.Contains(page, "original channels, even with mono selected") {
		t.Fatal("settings did not show the stereo default and channel-policy limits")
	}
	settings("7")
	jobs := request("GET", "/jobs", nil).Body.String()
	if !strings.Contains(jobs, "Default output <span>"+flow.Profiles[7].Summary()+"</span>") {
		t.Fatal("Jobs did not show the selected mono profile accurately")
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	selector := regexp.MustCompile(`(?s)<select[^>]*id="approval-profile".*?</select>`)
	choice := selector.FindString(page)
	if !regexp.MustCompile(`<label[^>]*for="approval-profile"[^>]*>Output profile for this approval</label>`).MatchString(page) || !strings.Contains(choice, `name="profile"`) || !strings.Contains(choice, "required") || !strings.Contains(choice, `value="7" selected`) {
		t.Fatal("first approval did not show the current default as an ordinary labelled selection", choice)
	}
	if !strings.Contains(page, "loses stereo separation") || !strings.Contains(page, "original channels, even with mono selected") {
		t.Fatal("approval did not explain mono mixdown and compatible audio")
	}
	unchanged()
	// A later Settings change must not replace the choice submitted from Review.
	settings("3")
	unchanged()
	form := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "profile": {"7"}, "note": {"Synthetic <identity>"}, "complete": {"yes"}}
	for _, key := range flow.Core {
		form.Set(key, j.Proposed.Value(key))
	}
	for _, test := range []struct {
		key          string
		values       []string
		profileError bool
	}{
		{"profile", nil, true}, {"profile", []string{""}, true}, {"profile", []string{"-1"}, true},
		{"profile", []string{strconv.Itoa(len(flow.Profiles))}, true}, {"profile", []string{"<forged>"}, true},
		{"profile", []string{"999999999999999999999"}, true}, {"profile", []string{"1", "2"}, true},
		{"revision", []string{strconv.Itoa(j.Revision - 1)}, false}, {"complete", nil, false},
	} {
		trial, _ := url.ParseQuery(form.Encode())
		trial[test.key] = test.values
		w := request("POST", "/approve", trial)
		if w.Code != 400 {
			t.Fatalf("%s=%v: %d", test.key, test.values, w.Code)
		}
		if test.profileError && !strings.Contains(w.Body.String(), `href="#approval-profile"`) {
			t.Fatal("profile error did not link to the choice")
		}
		if !test.profileError && !strings.Contains(selector.FindString(w.Body.String()), `value="7" selected`) {
			t.Fatal("rejected approval replaced the selected profile with Settings")
		}
		if !strings.Contains(w.Body.String(), "Synthetic &lt;identity&gt;") {
			t.Fatal("refusal lost escaped evidence")
		}
		unchanged()
	}
	// A query value cannot stand in for the missing displayed form selection.
	missing, _ := url.ParseQuery(form.Encode())
	missing.Del("profile")
	if w := request("POST", "/approve?profile=1", missing); w.Code != 400 {
		t.Fatal("query profile replaced missing form choice")
	}
	unchanged()
	if w := request("POST", "/approve", form); w.Code != 303 {
		t.Fatal("explicit profile refused", w.Code, w.Body.String())
	}
	approved, e := s.Get(j.ID)
	if e != nil || approved.Profile != 7 || approved.State != "queued" || approved.ApprovedSourceHash != j.SourceHash {
		t.Fatal("approval did not save the explicit protected profile", e, approved)
	}
	if w := request("POST", "/approve", form); w.Code != 400 {
		t.Fatal("repeated approval accepted")
	}
	if got, e := s.Get(j.ID); e != nil || !reflect.DeepEqual(got, approved) {
		t.Fatal("repeated approval changed saved profile", e)
	}
	if ran, e := s.ProcessOne(t.Context()); e != nil || !ran {
		t.Fatal("publication failed", e)
	}
	if e = taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed source"}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	if choice = selector.FindString(page); !strings.Contains(choice, `value="7" selected>`+flow.Profiles[7].Summary()+` (saved override)</option>`) || !strings.Contains(page, "Saved approval profile:") {
		t.Fatal("changed-source review substituted Settings for the saved approval", choice)
	}
}
