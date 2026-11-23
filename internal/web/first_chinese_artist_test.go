package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"github.com/HenryQW/music-flow/internal/flow"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestFirstChineseConversionReviewOrigins(t *testing.T) {
	j := flow.Job{
		State:                 "review",
		Proposed:              flow.Metadata{Tags: map[string][]string{"TITLE": {"Original title"}, "ARTIST": {"Original artist"}}},
		DraftResolution:       &flow.TitleResolution{Provider: "MusicBrainz", Value: "原始標題"},
		DraftArtistResolution: &flow.ArtistResolution{Provider: "iTunes", Values: []string{"原始歌手"}},
		FirstChineseTitle:     &flow.FirstChineseTitle{Preview: flow.ChineseTitlePreview{Converted: "原始标题"}},
		FirstChineseArtist:    &flow.FirstChineseArtist{Preview: flow.ChineseArtistPreview{ChineseTitlePreview: flow.ChineseTitlePreview{Converted: "原始歌手"}, Index: 0, Originals: []string{"原始歌手"}}},
	}
	for _, field := range fields(j, nil) {
		if (field.Key == "TITLE" || field.Key == "ARTIST") && field.Origin != "Chinese conversion — unapproved" {
			t.Errorf("%s conversion is attributed to %q", field.Key, field.Origin)
		}
	}
}

func TestFirstChineseArtistFormRejectsAmbiguousControls(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		form       url.Values
	}{
		{"duplicate revision", "/review/convert-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2", "3"}, "action": {"save"}, "accept": {"yes"}}},
		{"query override", "/review/convert-artist?id=2", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}}},
		{"duplicate imported credit consent", "/review/convert-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"preview"}, "index": {"0"}, "evidence": {"language"}, "credit_evidence": {"credit"}, "credit_consent": {"yes", "yes"}}},
		{"unknown control", "/review/convert-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}, "other": {"yes"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if _, _, err := firstArtistConversionFields(r); err == nil {
				t.Fatal("accepted ambiguous conversion decision")
			}
		})
	}
}

func TestFirstChineseArtistPageEscapesEvidenceAndRequiresConsent(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	j := flow.Job{ID: 1, Revision: 1, State: "review", Source: "sample.flac", Proposed: flow.Metadata{Tags: map[string][]string{"ARTIST": {"原始"}}}, DraftArtistResolution: &flow.ArtistResolution{Provider: "iTunes", Values: []string{"<Chinese artist>"}}, FirstChineseArtistPreview: &flow.FirstChineseArtist{Resolution: flow.ArtistResolution{Provider: "iTunes"}, Preview: flow.ChineseArtistPreview{ChineseTitlePreview: flow.ChineseTitlePreview{Revision: 1, Original: "<Chinese artist>", Converted: "<converted>", LanguageEvidence: "<evidence>"}, Index: 0, Originals: []string{"<Chinese artist>"}}}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	h, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	token := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		m := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatal("missing token")
		}
		return m[1]
	}
	if w := request("GET", "/review/convert-artist?id=1", nil); w.Code != 303 {
		t.Fatal("unprotected page", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	w = request("GET", "/review/convert-artist?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;Chinese artist&gt;") || !strings.Contains(w.Body.String(), "&lt;evidence&gt;") || !strings.Contains(w.Body.String(), "Original provider: iTunes.") || !strings.Contains(w.Body.String(), "Save conversion decision") {
		t.Fatal("conversion preview was not rendered safely", w.Code, w.Body.String())
	}
	w = request("POST", "/review/convert-artist", url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {"1"}, "action": {"save"}})
	if w.Code != 400 {
		t.Fatal("conversion saved without consent", w.Code)
	}
	j.DraftArtistResolution.Provider = "imported"
	j.FirstChineseArtistPreview = nil
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/review/convert-artist?id=1", nil)
	for _, text := range []string{"name=\"credit_evidence\"", "name=\"credit_consent\"", "name=\"evidence\"", "name=\"chinese\"", "&lt;Chinese artist&gt;"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), text) {
			t.Fatal("missing imported credit or language control", text, w.Code)
		}
	}
}
