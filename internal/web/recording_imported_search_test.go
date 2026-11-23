package web

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func importedRecordingButtonValue(t *testing.T, page string) string {
	t.Helper()
	_, tail, ok := strings.Cut(page, `id="recording-imported-button" name="recording_imported" value="`)
	if !ok {
		t.Fatal("imported recording action missing")
	}
	value, _, ok := strings.Cut(tail, `"`)
	if !ok || value == "" {
		t.Fatal("imported recording action value missing")
	}
	return html.UnescapeString(value)
}

func TestImportedRecordingSearchForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	calls := 0
	previous := http.DefaultTransport
	http.DefaultTransport = fingerprintSearchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("query") != `rid:"`+mbRecording+`"` || r.URL.Query().Get("limit") != "25" {
			t.Error("wrong query", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"count":1,"offset":0,"recordings":[{"id":"` + mbRecording + `","title":"Imported <match>"}]}`)), Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if calls != 0 || !strings.Contains(page, `name="recording_imported"`) || !strings.Contains(page, mbRecording) || !strings.Contains(page, "sends no title or artist") {
		t.Fatal("missing explicit identifier action")
	}
	v := classicalApprovalForm(t, page)
	v.Set("recording_imported", importedRecordingButtonValue(t, page))
	v.Set("TITLE", "")
	v.Set("ARTIST", "")
	v.Set("ALBUM", "Review <album>")
	v.Set("note", "Unapproved <note>")
	unauth := httptest.NewRequest("POST", "/review/recordings", strings.NewReader(v.Encode()))
	unauth.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, unauth)
	if w.Code != 401 || calls != 0 {
		t.Fatal("unauthenticated request", w.Code)
	}
	withoutConsent, _ := url.ParseQuery(v.Encode())
	withoutConsent.Del("recording_imported")
	if w := f.request("POST", "/review/recordings", withoutConsent.Encode(), ""); w.Code != 400 || calls != 0 {
		t.Fatal("missing search consent accepted", w.Code)
	}
	badConsent, _ := url.ParseQuery(v.Encode())
	badConsent.Set("recording_imported", j.SourceHash)
	if w := f.request("POST", "/review/recordings", badConsent.Encode(), ""); w.Code != 400 || calls != 0 {
		t.Fatal("consent without an identifier accepted", w.Code)
	}
	consentParts := strings.Split(importedRecordingButtonValue(t, page), ":")
	if len(consentParts) != 3 {
		t.Fatal("missing displayed tag snapshot")
	}
	consentParts[1] = "22222222-2222-4222-8222-222222222222"
	badConsent.Set("recording_imported", strings.Join(consentParts, ":"))
	if w := f.request("POST", "/review/recordings", badConsent.Encode(), ""); w.Code != 400 || calls != 0 {
		t.Fatal("consent for a different identifier accepted", w.Code)
	}
	bad, _ := url.ParseQuery(v.Encode())
	bad.Set("recording_fingerprint", j.SourceHash)
	if w := f.request("POST", "/review/recordings", bad.Encode(), ""); w.Code != 400 || calls != 0 {
		t.Fatal("mixed actions accepted", w.Code)
	}
	if w := f.request("POST", "/review/recordings", v.Encode(), "https://untrusted.invalid"); w.Code != 403 || calls != 0 {
		t.Fatal("untrusted origin accepted", w.Code)
	}
	badCSRF, _ := url.ParseQuery(v.Encode())
	badCSRF.Set("csrf", "wrong")
	if w := f.request("POST", "/review/recordings", badCSRF.Encode(), ""); w.Code != 403 || calls != 0 {
		t.Fatal("invalid request token accepted", w.Code)
	}
	w = f.request("POST", "/review/recordings", v.Encode(), "")
	if w.Code != 200 || calls != 1 || !strings.Contains(w.Body.String(), "Imported &lt;match&gt;") || !strings.Contains(w.Body.String(), "imported recording identifier") || !strings.Contains(w.Body.String(), "Review &lt;album&gt;") || !strings.Contains(w.Body.String(), "Unapproved &lt;note&gt;") {
		t.Fatal("search failed", w.Code, calls, w.Body.String())
	}
	got, err := f.store.Get(1)
	if err != nil || got.Approved != nil || got.Pending != nil || got.State != "review" || got.Shown("TITLE") != "" || got.Shown("ARTIST") != "" || got.Shown("ALBUM") != "Review <album>" || got.DraftNote != "Unapproved <note>" || got.RecordingSearch == nil || got.RecordingSearch.Selected != nil || got.RecordingSearch.ResultMethod != "imported recording identifier" {
		t.Fatal("unexpected state", got, err)
	}
}

func TestImportedRecordingSearchConsentBindsDisplayedIdentifier(t *testing.T) {
	const replacement = "22222222-2222-4222-8222-222222222222"
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	saveBody := func() {
		t.Helper()
		raw, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	saveBody()
	calls, query := 0, ""
	previous := http.DefaultTransport
	http.DefaultTransport = fingerprintSearchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		query = r.URL.Query().Get("query")
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"count":1,"offset":0,"recordings":[{"id":"` + replacement + `","title":"Replacement"}]}`)), Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, mbRecording) {
		t.Fatal("original identifier missing from page")
	}
	v := classicalApprovalForm(t, page)
	v.Set("recording_imported", importedRecordingButtonValue(t, page))
	v.Set("ALBUM", "Keep review edit")
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{replacement}
	saveBody() // A second writer changes tags without changing the source hash or revision.
	w := f.request("POST", "/review/recordings", v.Encode(), "")
	if calls != 0 {
		t.Fatalf("sent identifier without consent: calls=%d query=%q", calls, query)
	}
	if w.Code == 200 || !strings.Contains(w.Body.String(), "Keep review edit") {
		t.Fatalf("changed identifier was not rejected with edits retained: status=%d body=%s", w.Code, w.Body.String())
	}
	got, err := f.store.Get(1)
	if err != nil || got.Revision != j.Revision || got.SourceHash != j.SourceHash || !reflect.DeepEqual(got.RecordingSearch, j.RecordingSearch) {
		t.Fatal("rejected action changed saved review", got, err)
	}
}

func TestImportedRecordingSearchRetainsOrdinaryControls(t *testing.T) {
	for _, withDate := range []bool{false, true} {
		t.Run(fmt.Sprintf("date-controls-%t", withDate), func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			j := f.job
			j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
			raw, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
				t.Fatal(err)
			}
			calls := 0
			previous := http.DefaultTransport
			http.DefaultTransport = fingerprintSearchTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"count":0,"offset":0,"recordings":[]}`)), Request: r}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = previous })
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			v := classicalApprovalForm(t, page)
			v.Set("recording_imported", importedRecordingButtonValue(t, page))
			v.Set("designation:COMMENT", "uncertain")
			v.Set("identifier:MUSICBRAINZ_TRACKID", "verify")
			if withDate {
				v.Set("recording_date_note", "Pending <date>")
				v.Add("conditional_relationship_field", "WORK")
				v.Add("conditional_relationship_field", "COMPOSER")
				mixed, _ := url.ParseQuery(v.Encode())
				mixed.Set("recording_search", j.SourceHash)
				if w := f.request("POST", "/review/recordings", mixed.Encode(), ""); w.Code != 400 || calls != 0 {
					t.Fatal("mixed actions with conditional controls accepted", w.Code)
				}
			}
			w := f.request("POST", "/review/recordings", v.Encode(), "")
			if w.Code != 200 || calls != 1 {
				t.Fatalf("search with ordinary controls: status=%d calls=%d body=%s", w.Code, calls, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), `<option value="uncertain" selected>`) {
				t.Fatal("unsaved designation was not restored to its control")
			}
			verify := regexp.MustCompile(`<input[^>]*name="identifier:MUSICBRAINZ_TRACKID"[^>]*value="verify"[^>]*>`).FindString(w.Body.String())
			if !strings.Contains(verify, "checked") {
				t.Fatal("unchanged identifier decision was not restored")
			}
			if withDate && (!strings.Contains(w.Body.String(), "Pending &lt;date&gt;") || !strings.Contains(w.Body.String(), "COMPOSER")) {
				t.Fatal("conditional review inputs were lost")
			}
			if !strings.Contains(w.Body.String(), "Identifier: "+mbRecording) {
				t.Fatal("attempt identifier not shown")
			}
		})
	}
}

func TestImportedRecordingSearchShowsRetainedResultIdentifier(t *testing.T) {
	const currentID = "22222222-2222-4222-8222-222222222222"
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{currentID}
	j.RecordingSearch.ResultMethod = "imported recording identifier"
	j.RecordingSearch.ResultImportedID = mbRecording
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	http.DefaultTransport = fingerprintSearchTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"count":0,"offset":0,"recordings":[]}`)), Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	v := classicalApprovalForm(t, page)
	v.Set("recording_imported", importedRecordingButtonValue(t, page))
	w := f.request("POST", "/review/recordings", v.Encode(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Identifier: "+currentID) || !strings.Contains(w.Body.String(), "for imported identifier "+mbRecording) || !strings.Contains(w.Body.String(), "Retained older results") {
		t.Fatal("attempt and retained result identifiers are not visible", w.Code)
	}
}

func TestImportedRecordingSearchDoesNotRestoreChoiceForChangedTag(t *testing.T) {
	const oldAlbum = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	const newAlbum = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{oldAlbum}
	save := func() {
		t.Helper()
		raw, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	save()
	calls := 0
	previous := http.DefaultTransport
	http.DefaultTransport = fingerprintSearchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"count":0,"offset":0,"recordings":[]}`)), Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, oldAlbum) {
		t.Fatal("original album identifier missing")
	}
	v := classicalApprovalForm(t, page)
	v.Set("recording_imported", importedRecordingButtonValue(t, page))
	v.Set("identifier:MUSICBRAINZ_ALBUMID", "verify")
	v.Set("identifier:MUSICBRAINZ_TRACKID", "omit")
	v.Set("identifier_note", "Evidence for the displayed album")
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{newAlbum}
	save() // A second writer changes a different tag without changing revision or source hash.
	w := f.request("POST", "/review/recordings", v.Encode(), "")
	body := w.Body.String()
	verify := regexp.MustCompile(`<input[^>]*name="identifier:MUSICBRAINZ_ALBUMID"[^>]*value="verify"[^>]*>`).FindString(body)
	readOnlyChoice := regexp.MustCompile(`<dt class="path">identifier:MUSICBRAINZ_ALBUMID</dt>\s*<dd class="value">verify</dd>`).MatchString(body)
	if w.Code != 200 || calls != 1 || !strings.Contains(body, newAlbum) || verify == "" || strings.Contains(verify, "checked") || !strings.Contains(body, "Submitted tag choices — not restored") || !readOnlyChoice || !strings.Contains(body, "Evidence for the displayed album") {
		t.Fatalf("changed tag received a stale verification or lost submitted evidence: status=%d calls=%d verify=%q", w.Code, calls, verify)
	}
}
