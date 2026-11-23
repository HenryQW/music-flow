package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func genreHardeningImported(t *testing.T) (*recordingIdentityWeb, url.Values) {
	t.Helper()
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["GENRE"] = []string{"Rock"}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review/convert-genre?id=1", "", "")
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing csrf")
	}
	return f, url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"preview"}, "evidence": {"Independent written language review"}, "chinese": {"yes"}, "credit_evidence": {"Independent original genre review"}}
}

func TestGenreHardeningImportedRejectedFormPreservesNotes(t *testing.T) {
	f, form := genreHardeningImported(t)
	w := f.request("POST", "/review/convert-genre", form.Encode(), "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Independent written language review") || !strings.Contains(w.Body.String(), "Independent original genre review") {
		t.Fatal("rejected form lost notes", w.Code)
	}
}

func TestGenreHardeningImportedRejectsNUL(t *testing.T) {
	for _, field := range []string{"evidence", "credit_evidence"} {
		t.Run(field, func(t *testing.T) {
			f, form := genreHardeningImported(t)
			form.Set("credit_consent", "yes")
			form.Set(field, "Review\x00text")
			w := f.request("POST", "/review/convert-genre", form.Encode(), "")
			j, err := f.store.Get(1)
			if err != nil {
				t.Fatal(err)
			}
			if w.Code != 400 || j.FirstChineseGenre != nil {
				t.Fatal("NUL accepted into saved reservation", field, w.Code)
			}
		})
	}
}

func TestGenreHardeningProviderFailedRetryKeepsEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code)
	}
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ws/2/recording/"+mbRecording {
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		body := fmt.Sprintf(`{"id":%q,"genres":[{"id":"12345678-1234-4234-8234-123456789abc","name":"Rock"}]}`, mbRecording)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	defer func() { http.DefaultTransport = previous }()
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.ObserveRecordingGenres(t.Context(), 1, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	if err = f.store.ReviewRecordingGenre(1, j.Revision, j.RecordingGenreToken(), 0, "Independent genre evidence", true); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	if err = f.store.ResolveRecordingGenres(1, j.Revision, strings.Join(f.store.Settings().Priority, "|"), true); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	page := f.request("GET", "/review/convert-genre?id=1", "", "")
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing csrf")
	}
	form := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"preview"}, "evidence": {"Provider language note kept across retry"}, "chinese": {"yes"}}
	w := f.request("POST", "/review/convert-genre", form.Encode(), "")
	if w.Code != 400 {
		t.Fatal("expected unchanged conversion", w.Code)
	}
	page = f.request("GET", "/review/convert-genre?id=1", "", "")
	if !strings.Contains(w.Body.String(), "Provider language note kept across retry") || !strings.Contains(page.Body.String(), "Provider language note kept across retry") {
		t.Fatal("failed provider preview lost language evidence")
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=json_remove(body, '$.FirstChineseGenre.LanguageInput') WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	j, err = f.store.Get(1)
	if err != nil {
		t.Fatal("legacy reservation was refused", err)
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	w = f.request("POST", "/review/convert-genre", form.Encode(), "")
	page = f.request("GET", "/review/convert-genre?id=1", "", "")
	if w.Code != 400 || !strings.Contains(page.Body.String(), "Provider language note kept across retry") {
		t.Fatal("legacy reservation could not retain retry evidence", w.Code)
	}
}
