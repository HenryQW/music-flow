package web

import (
	"database/sql"
	"fmt"
	"html"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// Extend the existing authenticated composer/mapping workflow before its
// ordinary approval. No new provider fixture or browser claim is needed.
func testInitialClassicalForms(t *testing.T, s *flow.Store, db *sql.DB, j flow.Job, request func(string, string, url.Values, string) *httptest.ResponseRecorder, field func(string, string) string) {
	t.Helper()
	page := request("GET", fmt.Sprintf("/review?id=%d", j.ID), nil, "").Body.String()
	v := classicalApprovalForm(t, page)
	v.Set("note", "Separate synthetic source identity and completed import")
	v.Set("profile", "0")
	v.Set("complete", "yes")
	v.Set("initial_accept", "yes")
	for _, tag := range j.IdentifierTags() {
		v.Set("identifier:"+tag.Key, "omit")
	}
	if w := request("POST", "/review/initial", v, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Complete review saved UNAPPROVED") {
		t.Fatal("mapped preparation refused", w.Code, w.Body.String())
	}
	j, _ = s.Get(j.ID)
	v = url.Values{"csrf": {v.Get("csrf")}, "member": {fmt.Sprintf("%d:%d", j.ID, j.Revision)}}
	if w := request("POST", "/initial/preview", v, ""); w.Code != 303 {
		t.Fatal("mapped preview refused", w.Code, w.Body.String())
	}
	page = request("GET", "/initial", nil, "").Body.String()
	v = url.Values{"csrf": {v.Get("csrf")}, "preview": {field(page, "preview")}, "consent": {"yes"}}
	if !strings.Contains(page, "whole selection, not only details I opened") || regexp.MustCompile(`id="initial-consent"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("missing whole-selection consent or preselected consent")
	}
	page = request("GET", "/initial/member?preview="+v.Get("preview")+"&member=0", nil, "").Body.String()
	frozen, err := s.Initial()
	if err != nil || !strings.Contains(page, html.EscapeString(frozen.Preview.Members[0].Evidence())) {
		t.Fatal("mapped detail lost exact saved evidence", err)
	}
	for _, values := range frozen.Preview.Members[0].After.Approved.Published() {
		for _, value := range values {
			if !strings.Contains(page, html.EscapeString(value)) {
				t.Fatal("mapped detail lost outgoing value", value)
			}
		}
	}
	for _, text := range []string{"proposed, not approved for processing", "ensemble", "performer", "Principal-credit consent:", "Separate mapping consent:", "Frozen release composer record:", "accepted edition authority", "whole-second"} {
		if !strings.Contains(page, text) {
			t.Fatal("frozen mapping evidence missing", text)
		}
	}
	for _, c := range j.DraftClassical.Performers {
		for _, text := range []string{c.Name, c.Identity, c.Evidence} {
			if !strings.Contains(page, html.EscapeString(text)) {
				t.Fatal("exact frozen credit missing", text)
			}
		}
	}
	if strings.Contains(page, "Ensemble <credit>") || regexp.MustCompile(`id="initial-consent"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("unsafe credit or preselected processing consent")
	}
	for _, trial := range []struct {
		key    string
		values []string
		code   int
	}{
		{"csrf", []string{"wrong"}, 403}, {"consent", nil, 400}, {"consent", []string{"yes", "yes"}, 400}, {"preview", []string{"-1"}, 400}, {"mapping_consent", []string{"yes"}, 400},
	} {
		bad, _ := url.ParseQuery(v.Encode())
		if trial.values == nil {
			bad.Del(trial.key)
		} else {
			bad[trial.key] = trial.values
		}
		if w := request("POST", "/initial/apply", bad, ""); w.Code != trial.code {
			t.Fatal("protected mapped apply", trial.key, w.Code)
		}
	}
	if w := request("POST", "/initial/apply", v, "https://other.invalid"); w.Code != 403 {
		t.Fatal("cross-origin mapped apply accepted")
	}
	if w := request("POST", "/initial/apply?consent=yes", v, ""); w.Code != 400 {
		t.Fatal("query consent accepted")
	}
	var raw string
	if err := db.QueryRow("SELECT body FROM release_composers WHERE release=?", j.Release.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE release_composers SET body=json_set(body,'$.Assessment.Reason','<changed authority>') WHERE release=?", j.Release.ID); err != nil {
		t.Fatal(err)
	}
	page = request("GET", "/initial", nil, "").Body.String()
	if !strings.Contains(page, "Processing is blocked") || strings.Contains(page, `action="/initial/apply"`) || strings.Contains(page, `id="initial-consent"`) {
		t.Fatal("stale authority retained apply controls")
	}
	if w := request("POST", "/initial/apply", v, ""); w.Code != 400 {
		t.Fatal("forged stale mapped consent applied", w.Code)
	}
	got, _ := s.Get(j.ID)
	preview, err := s.Initial()
	if err != nil || !reflect.DeepEqual(j, got) || preview.Preview == nil || strconv.FormatInt(preview.Preview.Number, 10) != v.Get("preview") {
		t.Fatal("stale form changed selection or review", err)
	}
	// Restore only this synthetic fixture's exact record. The later existing
	// mapping save invalidates this complete review and keeps its own consents.
	if _, err = db.Exec("UPDATE release_composers SET body=? WHERE release=?", raw, j.Release.ID); err != nil {
		t.Fatal(err)
	}
}
