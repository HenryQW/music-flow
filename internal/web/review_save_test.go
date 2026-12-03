package web

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func primarySaveForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	button := regexp.MustCompile(`<button[^>]*name="save_primary"[^>]*>`).FindString(page)
	if !strings.Contains(button, `formaction="/review/save-primary"`) || !strings.Contains(button, "formnovalidate") {
		t.Fatal("primary save button missing or does not bypass unrelated validation")
	}
	v := classicalApprovalForm(t, page)
	v.Set("save_primary", html.UnescapeString(regexp.MustCompile(`value="([^"]*)"`).FindStringSubmatch(button)[1]))
	return v
}

func TestSavePrimaryReviewForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	v := primarySaveForm(t, f)
	v.Set("TITLE", "Saved <title>")
	v.Set("ARTIST", "First\nSecond")
	v.Set("note", "Review <note>")
	v.Set("identifier_note", "Pending <identifier>")
	v.Set("designation:COMMENT", "uncertain")
	v.Set("recording_identity_note", "Pending <identity>")
	v.Set("relationship_field", "COMPOSER")
	w := f.request("POST", "/review/save-primary", v.Encode(), "")
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	for _, text := range []string{"Primary fields and any submitted identity note saved unapproved", "Review &lt;note&gt;", "Pending &lt;identifier&gt;", "Pending &lt;identity&gt;", "COMPOSER", "uncertain"} {
		if !strings.Contains(w.Body.String(), text) {
			t.Errorf("response lost %q", text)
		}
	}
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if j.Draft["TITLE"] != "Saved <title>" || j.Draft["ARTIST"] != "First\nSecond" || j.DraftNote != "Review <note>" || j.State != "review" || j.Approved != nil || j.Pending != nil || f.provider.calls != 0 {
		t.Fatalf("unexpected saved state: %+v, provider calls %d", j, f.provider.calls)
	}
	// A partial submission must not delete a previously saved field.
	partial := primarySaveForm(t, f)
	partial.Set("ALBUM", "New album")
	delete(partial, "TITLE")
	delete(partial, "note")
	w = f.request("POST", "/review/save-primary", partial.Encode(), "")
	j, err = f.store.Get(1)
	if err != nil || w.Code != 200 || j.Draft["TITLE"] != "Saved <title>" || j.DraftNote != "Review <note>" || j.Draft["ALBUM"] != "New album" {
		t.Fatalf("partial save lost a draft: status %d job %+v error %v", w.Code, j, err)
	}
}

func TestSavePrimarySecondaryInputs(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "unchanged defaults", true: "edits and clear"}[pending], func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			v := primarySaveForm(t, f)
			v.Set("initial_source", "internal-source-token")
			v.Set("relationship_preview", "internal-preview-token")
			if pending {
				v.Set("profile", "")
				v.Set("identifier_note", "Pending <evidence>")
				v.Set("relationship_field", "COMPOSER")
			}
			w := f.request("POST", "/review/save-primary", v.Encode(), "")
			if w.Code != http.StatusOK {
				t.Fatalf("save: %d %s", w.Code, w.Body.String())
			}
			body := w.Body.String()
			block := regexp.MustCompile(`(?s)<section class="panel" aria-labelledby="submitted-tag-inputs">.*?</section>`).FindString(body)
			if strings.Contains(block, "internal-source-token") || strings.Contains(block, "internal-preview-token") {
				t.Fatal("internal tokens appeared in submitted choices")
			}
			if !pending {
				if block != "" || strings.Contains(body, "Other submitted choices are not saved") {
					t.Fatal("unchanged defaults shown as pending")
				}
				return
			}
			for _, want := range []string{`<dt class="path">profile</dt><dd class="value">Empty</dd>`, "Pending &lt;evidence&gt;", "COMPOSER", "Other submitted choices are not saved"} {
				if !strings.Contains(body, want) {
					t.Errorf("pending response lost %q", want)
				}
			}
			for _, key := range []string{"store", "by", "title_order", "initial_source", "relationship_preview"} {
				if strings.Contains(block, `<dt class="path">`+key+`</dt>`) {
					t.Errorf("unchanged default or internal token %q shown as pending", key)
				}
			}
		})
	}
}

func TestSavePrimaryRejectsStaleAndRepeated(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	v := primarySaveForm(t, f)
	v.Set("TITLE", "Rejected <draft>")
	v.Set("recording_identity_note", "Pending <specialist>")
	for _, tc := range []struct {
		key    string
		values []string
	}{
		{"revision", []string{"4"}},
		{"save_primary", []string{"old-source"}},
		{"save_primary", []string{v.Get("save_primary"), v.Get("save_primary")}},
		{"TITLE", []string{"Repeated <one>", "Repeated <two>"}},
		{"revision", []string{"5", "5"}},
		{"csrf", []string{v.Get("csrf"), v.Get("csrf")}},
		{"recording_identity_note", []string{"First <note>", "Second <note>"}},
	} {
		t.Run(tc.key+strings.Join(tc.values, ""), func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			bad[tc.key] = tc.values
			w := f.request("POST", "/review/save-primary", bad.Encode(), "")
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "&lt;") {
				t.Fatalf("stale/repeated request: %d", w.Code)
			}
			j, err := f.store.Get(1)
			if err != nil || j.Revision != f.job.Revision || len(j.Draft) != 0 || j.Approved != nil || j.Pending != nil {
				t.Fatalf("rejected request changed job: %+v %v", j, err)
			}
			if regexp.MustCompile(`(?s)<textarea[^>]*name="TITLE"[^>]*>Rejected &lt;draft&gt;</textarea>`).MatchString(w.Body.String()) {
				t.Fatal("rejected draft was attached to current review")
			}
		})
	}
	badToken, _ := url.ParseQuery(v.Encode())
	badToken.Set("csrf", "forged")
	if w := f.request("POST", "/review/save-primary", badToken.Encode(), ""); w.Code != http.StatusForbidden {
		t.Fatalf("forged form token accepted: %d", w.Code)
	}
	if w := f.request("POST", "/review/save-primary?revision=5", v.Encode(), ""); w.Code != http.StatusBadRequest {
		t.Fatalf("query fields accepted: %d", w.Code)
	}
	if err := os.WriteFile(filepath.Join(f.store.InputPath, f.job.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := f.request("POST", "/review/save-primary", v.Encode(), ""); w.Code != http.StatusBadRequest {
		t.Fatalf("changed source accepted: %d", w.Code)
	}
	j, err := f.store.Get(1)
	if err != nil || j.Revision != f.job.Revision || len(j.Draft) != 0 {
		t.Fatalf("changed source saved draft: %+v %v", j, err)
	}
}
