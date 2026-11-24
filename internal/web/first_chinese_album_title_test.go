package web

import (
	"database/sql"
	"encoding/json"
	"fmt"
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

func TestFirstChineseAlbumTitleFormRejectsAmbiguousControls(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		form       url.Values
	}{
		{"duplicate revision", "/review/convert-album-title", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2", "3"}, "action": {"save"}, "accept": {"yes"}}},
		{"query override", "/review/convert-album-title?id=2", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}}},
		{"unknown control", "/review/convert-album-title", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}, "other": {"yes"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if _, _, err := firstChineseFields(r); err == nil {
				t.Fatal("accepted ambiguous conversion decision")
			}
		})
	}
}

func TestFirstChineseAlbumTitlePageEscapesEvidenceAndRequiresConsent(t *testing.T) {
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
	j := flow.Job{ID: 1, Revision: 1, State: "review", Source: "sample.flac", Proposed: flow.Metadata{Tags: map[string][]string{"ARTIST": {"原始"}}}, FirstChineseAlbumTitlePreview: &flow.FirstChineseAlbumTitle{Choice: flow.AlbumTitleChoice{Title: "<Chinese title>"}, Preview: flow.ChineseTitlePreview{Revision: 1, Source: "source<preview>.flac", SourceHash: "preview-source-hash", ReportedVersion: "preview-version", ExecutableSHA256: "preview-executable-hash", Original: "<Chinese title>", Converted: "<converted>", LanguageEvidence: "<evidence>"}}}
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
	if w := request("GET", "/review/convert-album-title?id=1", nil); w.Code != 303 {
		t.Fatal("unprotected page", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	w = request("GET", "/review/convert-album-title?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;Chinese title&gt;") || !strings.Contains(w.Body.String(), "&lt;evidence&gt;") || !strings.Contains(w.Body.String(), "Original provider: MusicBrainz.") || !strings.Contains(w.Body.String(), "Save conversion decision") || !strings.Contains(w.Body.String(), "source&lt;preview&gt;.flac") || !strings.Contains(w.Body.String(), "preview-source-hash") || !strings.Contains(w.Body.String(), "preview-version") || !strings.Contains(w.Body.String(), "preview-executable-hash") {
		t.Fatal("conversion preview was not rendered safely", w.Code, w.Body.String())
	}
	w = request("POST", "/review/convert-album-title", url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {"1"}, "action": {"save"}})
	if w.Code != 400 {
		t.Fatal("conversion saved without consent", w.Code)
	}
	decision := &flow.FirstChineseAlbumTitle{Choice: flow.AlbumTitleChoice{Title: "<original>"}, Preview: flow.ChineseTitlePreview{Source: "source<historical>.flac", SourceHash: "historical-source-hash", ReportedVersion: "historical-version", ExecutableSHA256: "historical-executable-hash", ConfigSHA256: "historical-config-hash", PhraseSHA256: "historical-phrase-hash", CharacterSHA256: "historical-character-hash", LibrarySHA256: "historical-library-hash", MarisaSHA256: "historical-marisa-hash", Original: "<original>", Converted: "<converted>", LanguageEvidence: "<written evidence>"}, AcceptedAt: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	j.FirstChineseAlbumTitlePreview = nil
	j.FirstChineseAlbumTitle = decision
	j.AcceptedChineseAlbumTitle = decision
	j.HistoricalAlbumTitles = []flow.HistoricalAlbumTitleDecision{{Conversion: decision}}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/review?id=1", "/history?id=1", "/correct-track?id=1"} {
		w = request("GET", path, nil)
		for _, want := range []string{"&lt;original&gt;", "&lt;converted&gt;", "&lt;written evidence&gt;", "2026-02-03 04:05:06", "Historical album title evidence", "do not establish the current identity", "source&lt;historical&gt;.flac", "historical-source-hash", "historical-version", "historical-executable-hash", "historical-config-hash", "historical-phrase-hash", "historical-character-hash", "historical-library-hash", "historical-marisa-hash"} {
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Fatalf("%s missing %q: status %d", path, want, w.Code)
			}
		}
	}
	j.FirstChineseAlbumTitle = nil
	j.AcceptedChineseAlbumTitle = nil
	j.HistoricalAlbumTitles = nil
	j.Proposed.Tags["ALBUM"] = []string{"<imported>"}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/review/convert-album-title?id=1", nil)
	for _, want := range []string{"&lt;imported&gt;", `name="original_note"`, `name="nonmixed_note"`, `name="original_consent"`, `name="nonmixed_consent"`, `name="chinese"`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("imported review missing %q: %d", want, w.Code)
		}
	}
	w = request("POST", "/review/convert-album-title", url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {"1"}, "action": {"preview"}, "original_source": {"imported"}, "original_note": {"<original evidence>"}, "nonmixed_note": {"<release evidence>"}, "evidence": {"<language evidence>"}})
	for _, want := range []string{"&lt;original evidence&gt;", "&lt;release evidence&gt;", "&lt;language evidence&gt;"} {
		if w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("rejected evidence missing %q: %d", want, w.Code)
		}
	}
}

func TestImportedAlbumFormRejectsAmbiguousControls(t *testing.T) {
	base := url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"preview"}, "original_source": {"imported"}, "original_note": {"title"}, "nonmixed_note": {"release"}, "original_consent": {"yes"}, "nonmixed_consent": {"yes"}, "evidence": {"language"}, "chinese": {"yes"}}
	for _, tc := range []struct {
		name   string
		change func(url.Values)
	}{
		{"valid", func(url.Values) {}},
		{"duplicate note", func(v url.Values) { v.Add("original_note", "other") }},
		{"duplicate source", func(v url.Values) { v.Add("original_source", "imported") }},
		{"save with preview evidence", func(v url.Values) { v.Set("action", "save") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{}
			for k, v := range base {
				form[k] = append([]string(nil), v...)
			}
			tc.change(form)
			r := httptest.NewRequest("POST", "/review/convert-album-title", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			_, _, imported, err := firstChineseAlbumFields(r)
			if tc.name == "valid" && (err != nil || !imported) {
				t.Fatal("valid imported controls rejected", err)
			}
			if tc.name != "valid" && err == nil {
				t.Fatal("ambiguous imported controls accepted")
			}
		})
	}
}

func TestImportedAlbumPriorityWarning(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(fmt.Sprint(saved), func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			f.job.Proposed.Tags["ALBUM"] = []string{"繁體標題"}
			raw, err := json.Marshal(f.job)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), f.job.ID); err != nil {
				t.Fatal(err)
			}
			if err := f.store.PreviewImportedChineseAlbumTitle(t.Context(), f.job.ID, f.job.Revision, "Synthetic booklet original title", "Synthetic release inventory is not mixed", true, true, "Synthetic language guide says Traditional Chinese", true); err != nil {
				t.Fatal(err)
			}
			j, err := f.store.Get(f.job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if saved {
				if err := f.store.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
					t.Fatal(err)
				}
			}
			var before string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", f.job.ID).Scan(&before); err != nil {
				t.Fatal(err)
			}
			w := f.request("GET", "/review/convert-album-title?id=1", "", "")
			if w.Code != 200 || strings.Contains(w.Body.String(), "Source priority changed") {
				t.Fatal("current review shown stale", w.Code)
			}
			order := append([]string(nil), f.store.Settings().Priority...)
			changed := append([]string(nil), order...)
			changed[0], changed[1] = changed[1], changed[0]
			if err := f.store.SetPriority(changed); err != nil {
				t.Fatal(err)
			}
			if err := f.store.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			w = f.request("GET", "/review/convert-album-title?id=1", "", "")
			if w.Code != 200 || !strings.Contains(w.Body.String(), "Source priority changed") || strings.Contains(w.Body.String(), "Return to Review to approve identity and processing separately") || strings.Contains(w.Body.String(), "Save conversion decision") {
				t.Fatal("restored priority has no warning or still offers stale approval", w.Code)
			}
			var after string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", f.job.ID).Scan(&after); err != nil || after != before {
				t.Fatal("priority warning silently changed the saved review", err)
			}
			j, err = f.store.Get(f.job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.store.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			w = f.request("GET", "/history?id=1", "", "")
			if w.Code != 200 || !strings.Contains(w.Body.String(), "This unapproved imported review is retained as history only") {
				t.Fatal("unapproved history was not identified", w.Code)
			}
			if !saved && !strings.Contains(w.Body.String(), "Conversion was previewed but not accepted") {
				t.Fatal("preview history implied conversion consent")
			}
		})
	}
}
