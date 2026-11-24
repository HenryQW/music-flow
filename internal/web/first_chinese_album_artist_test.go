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
	"time"
)

func TestFirstChineseAlbumArtistFormRejectsAmbiguousControls(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		form       url.Values
	}{
		{"duplicate revision", "/review/convert-album-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2", "3"}, "action": {"save"}, "accept": {"yes"}}},
		{"query override", "/review/convert-album-artist?id=2", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}}},
		{"unknown control", "/review/convert-album-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}, "other": {"yes"}}},
		{"repeated credit evidence", "/review/convert-album-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"preview"}, "index": {"0"}, "credit_evidence": {"first", "second"}}},
		{"unexpected credit on save", "/review/convert-album-artist", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}, "credit_consent": {"yes"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if _, _, err := firstAlbumArtistConversionFields(r); err == nil {
				t.Fatal("accepted ambiguous conversion decision")
			}
		})
	}
}

func TestFirstChineseAlbumArtistPageEscapesEvidenceAndRequiresConsent(t *testing.T) {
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
	j := flow.Job{ID: 1, Revision: 1, State: "review", Source: "sample.flac", Proposed: flow.Metadata{Tags: map[string][]string{"ARTIST": {"原始"}}}, FirstChineseAlbumArtistPreview: &flow.FirstChineseAlbumArtist{Choice: flow.ReleaseArtistChoice{Values: []string{"<Chinese artist>"}}, Preview: flow.ChineseArtistPreview{ChineseTitlePreview: flow.ChineseTitlePreview{Revision: 1, Source: "source<preview>.flac", SourceHash: "preview-source-hash", ReportedVersion: "preview-version", ExecutableSHA256: "preview-executable-hash", Original: "<Chinese artist>", Converted: "<converted>", LanguageEvidence: "<evidence>"}, Index: 0, Originals: []string{"<Chinese artist>"}}}}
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
	if w := request("GET", "/review/convert-album-artist?id=1", nil); w.Code != 303 {
		t.Fatal("unprotected page", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	w = request("GET", "/review/convert-album-artist?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;Chinese artist&gt;") || !strings.Contains(w.Body.String(), "&lt;evidence&gt;") || !strings.Contains(w.Body.String(), "Original provider: MusicBrainz.") || !strings.Contains(w.Body.String(), "Save conversion decision") || !strings.Contains(w.Body.String(), "source&lt;preview&gt;.flac") || !strings.Contains(w.Body.String(), "preview-source-hash") || !strings.Contains(w.Body.String(), "preview-version") || !strings.Contains(w.Body.String(), "preview-executable-hash") {
		t.Fatal("conversion preview was not rendered safely", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `for="imported-non-mixed-consent">I confirm this release is not mixed-language.`) {
		t.Fatal("imported credit consent does not confirm mixed-language eligibility")
	}
	w = request("POST", "/review/convert-album-artist", url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {"1"}, "action": {"save"}})
	if w.Code != 400 {
		t.Fatal("conversion saved without consent", w.Code)
	}
	decision := &flow.FirstChineseAlbumArtist{Preview: flow.ChineseArtistPreview{ChineseTitlePreview: flow.ChineseTitlePreview{Source: "source<historical>.flac", SourceHash: "historical-source-hash", ReportedVersion: "historical-version", ExecutableSHA256: "historical-executable-hash", ConfigSHA256: "historical-config-hash", PhraseSHA256: "historical-phrase-hash", CharacterSHA256: "historical-character-hash", LibrarySHA256: "historical-library-hash", MarisaSHA256: "historical-marisa-hash", Original: "<original>", Converted: "<converted>", LanguageEvidence: "<written evidence>"}, Originals: []string{"<original>", "Second"}}, AcceptedAt: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	j.FirstChineseAlbumArtistPreview = nil
	j.FirstChineseAlbumArtist = decision
	j.AcceptedChineseAlbumArtist = decision
	j.HistoricalAlbumArtists = []flow.HistoricalAlbumArtistDecision{{Conversion: decision}}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/review?id=1", "/history?id=1", "/correct-track?id=1"} {
		w = request("GET", path, nil)
		for _, want := range []string{"&lt;original&gt;", "&lt;converted&gt;", "&lt;written evidence&gt;", "2026-02-03 04:05:06", "Historical album artist evidence", "do not approve another identity", "source&lt;historical&gt;.flac", "historical-source-hash", "historical-version", "historical-executable-hash", "historical-config-hash", "historical-phrase-hash", "historical-character-hash", "historical-library-hash", "historical-marisa-hash"} {
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Fatalf("%s missing %q: status %d", path, want, w.Code)
			}
		}
	}
	j.FirstChineseAlbumArtist = nil
	j.AcceptedChineseAlbumArtist = nil
	j.HistoricalAlbumArtists = nil
	j.Proposed.Tags["ALBUMARTIST"] = []string{"First", "<original>"}
	j.FirstChineseAlbumArtistPreview = &flow.FirstChineseAlbumArtist{
		Imported: &flow.ImportedAlbumArtistCredit{Order: []string{"MusicBrainz", "iTunes"}, OriginalEvidence: "<original credit>", NonMixedEvidence: "<not mixed>", ApplicabilityEvidence: "<not classical>"},
		Preview:  flow.ChineseArtistPreview{ChineseTitlePreview: flow.ChineseTitlePreview{Original: "<original>", Converted: "<converted>", LanguageEvidence: "<Chinese>"}, Index: 1, Originals: []string{"First", "<original>"}},
	}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/review/convert-album-artist?id=1", nil)
	for _, want := range []string{"Original source: imported credit", "&lt;original credit&gt;", "&lt;not mixed&gt;", "&lt;not classical&gt;", "&lt;Chinese&gt;", "Save conversion decision"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("imported preview missing %q: status %d", want, w.Code)
		}
	}
	j.HistoricalAlbumArtists = []flow.HistoricalAlbumArtistDecision{{Conversion: j.FirstChineseAlbumArtistPreview}}
	j.FirstChineseAlbumArtistPreview = nil
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/history?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Original imported album artist") || !strings.Contains(w.Body.String(), "Conversion consent was not recorded") || strings.Contains(w.Body.String(), "Conversion consent recorded at 0001") {
		t.Fatal("history misrepresents imported consent", w.Code)
	}
}
