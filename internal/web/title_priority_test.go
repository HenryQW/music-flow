package web

import (
	"encoding/json"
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
	"sync/atomic"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestTitlePriorityProtectedOrdinaryForms(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(input, "Song.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", "-metadata", "title=Imported title", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist", "-metadata", "disc=1/1", "-metadata", "track=1/1", src).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var artistRefresh atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		track := map[string]any{"wrapperType": "track", "kind": "song", "trackId": 30, "collectionId": 20, "trackName": "Store <title>", "artistName": "Store <artist>", "collectionName": "Album", "discNumber": 1, "discCount": 1, "trackNumber": 1, "trackCount": 1, "trackTimeMillis": 1000}
		if artistRefresh.Load() {
			track["artistName"] = "Refreshed <artist>"
			track["trackName"] = "Unsafe\x00title"
		}
		results := []any{track}
		if r.URL.Path == "/lookup" {
			results = append(results, map[string]any{"wrapperType": "collection", "collectionId": 20, "artistName": "Artist", "collectionName": "Album", "trackCount": 1})
		}
		json.NewEncoder(w).Encode(map[string]any{"resultCount": len(results), "results": results})
	}))
	defer provider.Close()
	s.Catalogue.Base = provider.URL
	j, _ := s.Get(1)
	if err = s.Lookup(t.Context(), j.ID, j.Revision, nil, flow.Query{Store: "JP", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	if err = s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	for _, path := range []string{"/review/itunes-title", "/review/resolve-titles", "/review/itunes-artist", "/refresh/artist"} {
		if w := request("POST", path, nil, ""); w.Code != 401 {
			t.Fatal("unprotected title action", path, w.Code)
		}
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil, "").Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}, ""); w.Code != 303 {
		t.Fatal("sign in failed")
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	for _, want := range []string{"Store &lt;title&gt;", "Storefront JP, collection 20, track 30", `for="itunes-title-note"`, `for="confirm-itunes-title"`, "imported-edition title", `formaction="/review/resolve-titles"`} {
		if !strings.Contains(page, want) {
			t.Fatal("missing review control", want)
		}
	}
	form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, flow.TitleOrderField: {html.UnescapeString(regexp.MustCompile(`name="title_order" value="([^"]+)"`).FindStringSubmatch(page)[1])}, "itunes_title_note": {"Booklet <original> and same performance; instrumental title of imported edition"}, "confirm_itunes_title": {"yes"}, "note": {"Identity evidence"}, "accept": {"yes"}, "complete": {"yes"}, "profile": {"0"}}
	for _, k := range flow.Core {
		form.Set(k, j.Shown(k))
	}
	for _, tc := range []struct {
		key    string
		values []string
		status int
		target string
	}{
		{"itunes_title_note", nil, 400, "itunes-title-note"}, {"confirm_itunes_title", nil, 400, "confirm-itunes-title"},
		{"confirm_itunes_title", []string{"yes", "yes"}, 400, "confirm-itunes-title"}, {"revision", []string{"1"}, 400, ""},
		{flow.TitleOrderField, nil, 400, ""}, {flow.TitleOrderField, []string{form.Get(flow.TitleOrderField), form.Get(flow.TitleOrderField)}, 400, ""},
		{"csrf", []string{"forged"}, 403, ""},
	} {
		bad, _ := url.ParseQuery(form.Encode())
		bad[tc.key] = tc.values
		w := request("POST", "/review/itunes-title", bad, "")
		if w.Code != tc.status {
			t.Fatal(tc.key, w.Code, w.Body.String())
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("refused action changed review")
		}
		if tc.status == 400 {
			body := w.Body.String()
			if !strings.Contains(body, ">"+html.EscapeString(bad.Get("itunes_title_note"))+"</textarea>") {
				t.Fatal("rejected evidence lost or not escaped")
			}
			if tc.target != "" && (!strings.Contains(body, `href="#`+tc.target+`"`) || !strings.Contains(body, `id="error-`+tc.target+`"`)) {
				t.Fatal("error lacks accessible link", tc.key)
			}
			if strings.Contains(body, `name="confirm_itunes_title" value="yes" checked`) {
				t.Fatal("consent retained after refusal")
			}
		}
	}
	for _, path := range []string{"/review/itunes-title", "/review/resolve-titles", "/review/itunes-artist", "/refresh/artist"} {
		if w := request("POST", path, form, "https://untrusted.invalid"); w.Code != 403 {
			t.Fatal("cross-origin action accepted")
		}
		bad, _ := url.ParseQuery(form.Encode())
		bad.Set("csrf", "forged")
		if w := request("POST", path, bad, ""); w.Code != 403 {
			t.Fatal("forged token accepted")
		}
	}
	if w := request("POST", "/review/itunes-title", form, ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/review/itunes-title", form, ""); w.Code != 400 {
		t.Fatal("repeated review accepted")
	}
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("TITLE", j.Shown("TITLE"))
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Booklet &lt;original&gt;") || !strings.Contains(page, "MusicBrainz: unqueried; ineligible") {
		t.Fatal("saved escaped evidence or unqueried outcome missing")
	}
	if j.Shown("ARTIST") != "Artist" || j.DraftITunesArtist != nil {
		t.Fatal("candidate or title consent authorized artist")
	}
	form.Set(flow.ArtistOrderField, strings.Join(s.Settings().Priority, "|"))
	form.Set("itunes_artist_note", "Booklet <artist> and same performance")
	form.Set("confirm_itunes_artist", "yes")
	for _, tc := range []struct {
		key    string
		values []string
		target string
	}{
		{"itunes_artist_note", nil, "itunes-artist-note"}, {"itunes_artist_note", []string{"A", "B"}, "itunes-artist-note"},
		{"confirm_itunes_artist", nil, "confirm-itunes-artist"}, {"confirm_itunes_artist", []string{"yes", "yes"}, "confirm-itunes-artist"},
		{"revision", []string{"1"}, ""},
	} {
		bad, _ := url.ParseQuery(form.Encode())
		bad[tc.key] = tc.values
		w := request("POST", "/review/itunes-artist", bad, "")
		if w.Code != 400 {
			t.Fatal("invalid artist review accepted", tc.key, w.Code)
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("artist refusal changed state")
		}
		body := w.Body.String()
		if !strings.Contains(body, ">"+html.EscapeString(bad.Get("itunes_artist_note"))+"</textarea>") || (tc.target != "" && !strings.Contains(body, `href="#`+tc.target+`"`)) {
			t.Fatal("artist evidence or error link lost")
		}
		if strings.Contains(body, `name="confirm_itunes_artist" value="yes" checked`) {
			t.Fatal("artist consent preselected")
		}
	}
	if w := request("POST", "/review/itunes-artist", form, ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/review/itunes-artist", form, ""); w.Code != 400 {
		t.Fatal("repeated artist review accepted")
	}
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("ARTIST", j.Shown("ARTIST"))
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Store &lt;artist&gt;") || !strings.Contains(page, "Booklet &lt;artist&gt;") {
		t.Fatal("exact artist or evidence not escaped")
	}
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err = s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/approve", "/review/resolve-titles", "/review/itunes-title"} {
		if w := request("POST", path, form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Source order changed") {
			t.Fatal("stale order accepted or not explained", path, w.Code, w.Body.String())
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("stale order converted submission into manual edit")
		}
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, ">Store &lt;title&gt;</textarea>") {
		t.Fatal("Settings changed displayed proposal")
	}
	form.Set(flow.TitleOrderField, html.UnescapeString(regexp.MustCompile(`name="title_order" value="([^"]+)"`).FindStringSubmatch(page)[1]))
	if w := request("POST", "/approve", form, ""); w.Code != 400 {
		t.Fatal("new order silently approved old snapshot")
	}
	if w := request("POST", "/review/resolve-titles", form, ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/review/resolve-titles", form, ""); w.Code != 400 {
		t.Fatal("repeated resolve accepted")
	}
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	if _, manual := j.Draft["TITLE"]; manual {
		t.Fatal("resolve changed unchanged text into manual title")
	}
	form.Set(flow.ArtistOrderField, strings.Join(s.Settings().Priority, "|"))
	form.Set("artist_resolve", "yes")
	if w := request("POST", "/review/artists/resolve", form, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	form.Del("artist_resolve")
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/approve", form, ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	if j.FieldSources["ARTIST"] != "iTunes" || j.ITunesArtist == nil || j.FieldSources["TITLE"] != "iTunes" || j.ITunesTitle == nil || j.TitleResolution.Provider != "iTunes" || calls.Load() != 2 {
		t.Fatal("approval lost explicit source or made provider request")
	}
	if _, err = s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	title := j.ITunesTitle
	artistRefresh.Store(true)
	if err = s.PreviewRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	page = request("GET", "/refresh?id=1", nil, "").Body.String()
	if !strings.Contains(page, `action="/refresh/artist"`) || !strings.Contains(page, "Refreshed &lt;artist&gt;") || strings.Contains(page, `id="apply-ARTIST"`) {
		t.Fatal("artist not separated from title form")
	}
	if strings.Contains(page, "Unsafe") || strings.Contains(page, `id="apply-TITLE"`) || j.Refresh.Fetched.Title != "" {
		t.Fatal("invalid provider title was saved or displayed as an offered value")
	}
	refresh := url.Values{"csrf": {form.Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "preview": {strconv.Itoa(j.Refresh.Number)}, "provider": {"iTunes"}, "field": {"ARTIST"}, "note": {"Title consent"}, "accept": {"yes"}, "itunes_artist_note": {"New <artist> credit and same performance"}, "confirm_itunes_artist": {"yes"}}
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 400 {
		t.Fatal("title form authorized artist")
	}
	for _, key := range []string{"itunes_artist_note", "confirm_itunes_artist"} {
		bad, _ := url.ParseQuery(refresh.Encode())
		bad.Del(key)
		w := request("POST", "/refresh/artist", bad, "")
		if w.Code != 400 {
			t.Fatal("artist refresh accepted missing evidence or consent")
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(j, got) {
			t.Fatal("refused refresh changed state")
		}
	}
	if w := request("POST", "/refresh/artist", refresh, ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/refresh/artist", refresh, ""); w.Code != 400 {
		t.Fatal("repeated artist refresh accepted")
	}
	j, _ = s.Get(1)
	if !reflect.DeepEqual(title, j.ITunesTitle) || j.ITunesArtist.Note != refresh.Get("itunes_artist_note") || j.Approved.Value("ARTIST") != "Refreshed <artist>" {
		t.Fatal("artist refresh lost independent provenance")
	}
	if _, err = s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
}
