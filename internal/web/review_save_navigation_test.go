package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestSavePrimarySpecialistNavigation(t *testing.T) {
	for name, path := range map[string]string{
		"date": "/review/date", "genre": "/review/genre", "convert-genre": "/review/convert-genre",
		"recording-genres": "/review/recordings/genres", "recording-links": "/review/recordings/links",
		"recording-cover-art": "/review/recordings/cover-art", "recording-identifiers": "/review/recordings/identifiers",
		"tracklists": "/review/tracklists",
	} {
		t.Run(name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			v := primarySaveForm(t, f)
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			if name == "date" || name == "genre" || name == "convert-genre" || name == "recording-identifiers" || name == "recording-links" || name == "recording-cover-art" || name == "tracklists" {
				pattern := `<button[^>]*name="save_primary"[^>]*value="` + regexp.QuoteMeta(name) + `:[^"]+"[^>]*formaction="/review/save-primary"[^>]*formnovalidate`
				if !regexp.MustCompile(pattern).MatchString(page) {
					t.Fatalf("missing native save button for %s", name)
				}
			}
			v.Set("save_primary", name+":"+v.Get("save_primary"))
			v.Set("TITLE", "Edited title")
			w := f.request("POST", "/review/save-primary", v.Encode(), "")
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != path+"?id=1" {
				t.Fatalf("navigation: status %d location %q body %s", w.Code, w.Header().Get("Location"), w.Body.String())
			}
			j, err := f.store.Get(1)
			if err != nil || j.Draft["TITLE"] != "Edited title" || j.Approved != nil || j.Pending != nil {
				t.Fatalf("draft: %+v, %v", j, err)
			}
		})
	}
}

func TestSavePrimarySpecialistPendingAndRefusals(t *testing.T) {
	t.Run("cleared selection", func(t *testing.T) {
		f := recordingIdentityWebFixture(t)
		v := primarySaveForm(t, f)
		v.Set("save_primary", "genre:"+v.Get("save_primary"))
		v.Set("profile", "")
		w := f.request("POST", "/review/save-primary", v.Encode(), "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<dt class="path">profile</dt><dd class="value">Empty</dd>`) || !strings.Contains(w.Body.String(), `href="/review/genre?id=1"`) {
			t.Fatalf("cleared selection lost: status %d", w.Code)
		}
	})
	f := recordingIdentityWebFixture(t)
	v := primarySaveForm(t, f)
	source := v.Get("save_primary")
	v.Set("save_primary", "date:"+source)
	v.Set("TITLE", "Edited title")
	v.Set("initial_note", "Batch <note>")
	v.Set("note", "Individual <note>")
	v.Set("recording_identity_note", "Identity <choice>")
	w := f.request("POST", "/review/save-primary", v.Encode(), "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Batch &lt;note&gt;") || !strings.Contains(w.Body.String(), "Individual &lt;note&gt;") || !strings.Contains(w.Body.String(), "Identity &lt;choice&gt;") || !strings.Contains(w.Body.String(), `href="/review/date?id=1"`) {
		t.Fatalf("pending fields: %d %s", w.Code, w.Body.String())
	}
	j, err := f.store.Get(1)
	if err != nil || j.Draft["TITLE"] != "Edited title" || j.DraftNote != "Individual <note>" {
		t.Fatalf("batch note promoted: %+v %v", j, err)
	}

	for _, tc := range []struct {
		name string
		edit func(url.Values)
	}{
		{"stale revision", func(v url.Values) { v.Set("revision", "1") }},
		{"stale source", func(v url.Values) { v.Set("save_primary", "date:old") }},
		{"unknown destination", func(v url.Values) { v.Set("save_primary", "https://example.com:"+source) }},
		{"repeated destination", func(v url.Values) { v.Add("save_primary", "genre:"+source) }},
		{"redirect field", func(v url.Values) { v.Set("redirect", "https://example.com") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			tc.edit(bad)
			w := f.request("POST", "/review/save-primary", bad.Encode(), "")
			if w.Code != http.StatusBadRequest || w.Header().Get("Location") != "" {
				t.Fatalf("refusal: %d %q", w.Code, w.Header().Get("Location"))
			}
			after, err := f.store.Get(1)
			if err != nil || after.Revision != j.Revision || after.Draft["TITLE"] != j.Draft["TITLE"] {
				t.Fatalf("refusal changed draft: %+v %v", after, err)
			}
		})
	}
}
