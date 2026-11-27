package web

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestPublishedJobsShowSavedOptionalGaps(t *testing.T) {
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	complete := `{"Tags":{"TITLE":["Complete"],"GENRE":["Rock"],"DATE":["2020"],"LYRICS":["Words"]},"ArtworkSHA256":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","ArtworkBytes":1}`
	missing := `{"Tags":{"TITLE":["Missing"],"MUSICBRAINZ_TRACKID":["unverified"]}}`
	partial := `{"Tags":{"TITLE":["Partial"],"GENRE":["  "],"LYRICS":["Words"]}}`
	bodies := []string{
		`"State":"published","Approved":` + missing + `,"Proposed":` + complete,
		`"State":"published","Approved":` + complete + `,"Proposed":` + missing,
		`"State":"published","Approved":` + partial,
		`"State":"review","Approved":` + missing,
		`"State":"failed","Approved":` + missing,
		`"State":"published","Proposed":` + missing,
	}
	for i, body := range bodies {
		id := i + 1
		source := fmt.Sprintf("synthetic-%d.flac", id)
		body = fmt.Sprintf(`{"ID":%d,"Source":%q,%s}`, id, source, body)
		if _, err := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", id, source, body); err != nil {
			t.Fatal(err)
		}
	}
	handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, partial bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	if w := request("GET", "/jobs", nil, false); w.Code != http.StatusSeeOther {
		t.Fatalf("unauthenticated Jobs status: %d", w.Code)
	}
	login := request("GET", "/login", nil, false)
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(login.Body.String())
	if len(token) != 2 {
		t.Fatal("missing sign-in token")
	}
	if w := request("POST", "/login", url.Values{"csrf": {token[1]}, "password": {"synthetic-password-for-tests"}}, false); w.Code != http.StatusSeeOther {
		t.Fatalf("sign-in status: %d", w.Code)
	}
	rowPattern := regexp.MustCompile(`(?s)<li[^>]*id="job-(\d+)"[^>]*>(.*?)</li>`)
	for _, partialResponse := range []bool{false, true} {
		w := request("GET", "/jobs", nil, partialResponse)
		if w.Code != http.StatusOK {
			t.Fatalf("Jobs status: %d", w.Code)
		}
		rows := map[string]string{}
		for _, row := range rowPattern.FindAllStringSubmatch(w.Body.String(), -1) {
			rows[row[1]] = row[2]
		}
		if len(rows) != len(bodies) {
			t.Fatalf("got %d rows, want %d", len(rows), len(bodies))
		}
		for id, want := range map[string]string{
			"1": "Missing from saved approval: genre, date, lyrics, artwork. This does not verify the published output.",
			"3": "Missing from saved approval: genre, date, artwork. This does not verify the published output.",
		} {
			if !strings.Contains(rows[id], want) {
				t.Errorf("job %s missing %q", id, want)
			}
		}
		for _, id := range []string{"2", "4", "5", "6"} {
			if strings.Contains(rows[id], "Missing from saved approval:") {
				t.Errorf("job %s unexpectedly shows optional gaps", id)
			}
		}
	}
}
