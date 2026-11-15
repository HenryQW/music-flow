package web

import (
	"database/sql"
	"encoding/json"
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

// Continue the existing authenticated synthetic composer workflow. No live
// provider or new browser harness is needed.
func testClassicalMappingForms(t *testing.T, s *flow.Store, database string, j flow.Job, request func(string, string, url.Values, string) *httptest.ResponseRecorder, field func(string, string) string) {
	t.Helper()
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	path := fmt.Sprintf("/review/classical?id=%d", j.ID)
	form := func() url.Values {
		t.Helper()
		w := request("GET", path, nil, "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		page := w.Body.String()
		if regexp.MustCompile(`id="mapping-(performer|tag)-consent"[^>]*\bchecked\b`).MatchString(page) {
			t.Fatal("mapping consent preselected")
		}
		v := url.Values{"principals": {"ensemble | group:test | Ensemble <credit> | Exact original booklet\r\nperformer | person:test | Soloist | Separate original soloist evidence"}, "performer_consent": {"yes"}, "mapping_consent": {"yes"}}
		for _, key := range []string{"csrf", "id", "revision", "source", "authority"} {
			v.Set(key, field(page, key))
		}
		return v
	}
	before, _ := s.Get(j.ID)
	v := form()
	for _, trial := range []struct {
		key    string
		values []string
		status int
	}{
		{"performer_consent", nil, 400}, {"mapping_consent", nil, 400}, {"performer_consent", []string{"no"}, 400}, {"mapping_consent", []string{"yes", "yes"}, 400},
		{"csrf", []string{"bad"}, 403}, {"csrf", []string{v.Get("csrf"), v.Get("csrf")}, 400}, {"revision", []string{"-1"}, 400}, {"source", []string{"stale"}, 400}, {"authority", []string{"stale"}, 400},
		{"principals", []string{"composer | person:one | Name | Evidence"}, 400}, {"principals", []string{"performer | person:one | Name | Evidence", "again"}, 400},
		{"unknown", []string{"<script>rejected mapping</script>"}, 400}, {"principals", []string{strings.Repeat("x", 65537)}, 400},
	} {
		copy, _ := url.ParseQuery(v.Encode())
		if trial.values == nil {
			copy.Del(trial.key)
		} else {
			copy[trial.key] = trial.values
		}
		w := request("POST", "/review/classical", copy, "")
		if w.Code != trial.status {
			t.Fatal(trial.key, w.Code, w.Body.String())
		}
		if trial.key == "unknown" && (!strings.Contains(w.Body.String(), "&lt;script&gt;rejected mapping&lt;/script&gt;") || strings.Contains(w.Body.String(), "<script>rejected")) {
			t.Fatal("rejected input not retained safely")
		}
	}
	if w := request("POST", "/review/classical?mapping_consent=yes", v, ""); w.Code != 400 {
		t.Fatal("query supplied consent")
	}
	if w := request("POST", "/review/classical", v, "https://other.invalid"); w.Code != 403 {
		t.Fatal("cross-origin mapping accepted")
	}
	// This earlier composer fixture deliberately has equal names for distinct
	// identities. Acceptance preserves them; mapping must refuse the collision.
	if w := request("POST", "/review/classical", v, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "collision") {
		t.Fatal("unrepresentable shared names mapped", w.Code, w.Body.String())
	}
	if after, _ := s.Get(j.ID); !reflect.DeepEqual(before, after) {
		t.Fatal("rejected mapping changed job")
	}
	// Replace only this test's synthetic authority to cover representable names
	// and a stale integrity token. There is no application action for this.
	p, err := s.ReleaseComposerPreview(j.Release.ID, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range p.Record.Shared {
		p.Record.Shared[i].Name = fmt.Sprintf("Shared composer %d", i)
	}
	for i, pos := range p.Record.Positions {
		for k := range pos.Composers {
			pos.Composers[k].Name = fmt.Sprintf("Position composer %d", k)
		}
		p.Record.Positions[i] = pos
	}
	raw, err := json.Marshal(p.Record)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE release_composers SET body=? WHERE release=?", string(raw), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "/review/classical", v, ""); w.Code != 400 {
		t.Fatal("stale authority token accepted")
	}
	v = form()
	if w := request("POST", "/review/classical", v, ""); w.Code != 303 {
		t.Fatal("valid mapping refused", w.Code, w.Body.String())
	}
	after, _ := s.Get(j.ID)
	if after.DraftClassical == nil || after.Approved != nil || after.State != "review" || after.Classical != nil {
		t.Fatal("mapping form approved source")
	}
	if w := request("POST", "/review/classical", v, ""); w.Code != 400 {
		t.Fatal("mapping replay accepted")
	}
	page := request("GET", path, nil, "").Body.String()
	if !strings.Contains(page, "Ensemble &lt;credit&gt;") || !strings.Contains(page, "Saved mapping") || regexp.MustCompile(`id="mapping-(performer|tag)-consent"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("saved review or separate unchecked consent lost", page)
	}
	page = request("GET", fmt.Sprintf("/review?id=%d", j.ID), nil, "").Body.String()
	if !strings.Contains(page, "Shared composer 0") || !strings.Contains(page, "Ensemble &lt;credit&gt;") || strings.Count(page, ">Classical mapping — unapproved</span>") != 2 {
		t.Fatal("ordinary review did not show mapped core values and provenance")
	}

	testInitialClassicalForms(t, s, db, after, request, field)

	// Exercise both encoded request limits with supported exact non-ASCII names.
	// This remains a synthetic authority, never an application edit to acceptance.
	p.Record.Shared = nil
	for i := 0; i < 64; i++ {
		p.Record.Shared = append(p.Record.Shared, flow.ComposerCredit{Identity: fmt.Sprintf("person:%d", i), Name: strings.Repeat("曲", 169) + fmt.Sprintf("%05d", i), Evidence: "Exact synthetic booklet"})
	}
	for i, pos := range p.Record.Positions {
		pos.Composers = p.Record.Shared[(i%2)*32 : (i%2+1)*32]
		p.Record.Positions[i] = pos
	}
	raw, err = json.Marshal(p.Record)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE release_composers SET body=? WHERE release=?", string(raw), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for i := 0; i < 32; i++ {
		lines = append(lines, fmt.Sprintf("performer | solo:%02d | %s%05d | %s", i, strings.Repeat("奏", 169), i, strings.Repeat("据", 150)))
	}
	remaining := 32768 - len(strings.Join(lines, "\r\n"))
	lines[0] += strings.Repeat("据", remaining/3) + strings.Repeat("e", remaining%3)
	v = form()
	v.Set("principals", strings.Join(lines, "\r\n"))
	if len(v.Get("principals")) != 32768 || len(v.Encode()) <= 65536 {
		t.Fatal("long principal fixture did not reach decoded boundary and exceed old encoded cap")
	}
	before, _ = s.Get(j.ID)
	v.Set("principals", v.Get("principals")+"x")
	if w := request("POST", "/review/classical", v, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "principal credits exceed 32768 bytes") {
		t.Fatal("decoded boundary lost its specific refusal", w.Code)
	}
	// Both enlarged caps stay bounded; unrelated endpoints keep their old caps.
	for _, trial := range []struct {
		path string
		size int
	}{
		{"/review/classical", 3*32768 + 4096},
		{"/approve", (128 << 10) + 2*3*(64*512+2*63)},
		{"/release/composers", 64 << 10},
		{"/review/resolve-titles", (128 << 10) + 2*3*(64*512+2*63)},
		{"/review/identity", 128 << 10},
		{"/settings", 128 << 10},
	} {
		oversized := url.Values{"csrf": {v.Get("csrf")}, "principals": {strings.Repeat("x", trial.size)}}
		if w := request("POST", trial.path, oversized, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Form is too large or invalid.") {
			t.Fatal("encoded boundary was not enforced", trial.path, w.Code)
		}
	}
	if got, _ := s.Get(j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("boundary refusals changed the mapping or review")
	}
	v.Set("principals", strings.Join(lines, "\r\n"))
	if w := request("POST", "/review/classical", v, ""); w.Code != 303 {
		t.Fatal("supported long mapping refused", w.Code, w.Body.String())
	}
	after, _ = s.Get(j.ID)
	page = request("GET", fmt.Sprintf("/review?id=%d", j.ID), nil, "").Body.String()
	approval := classicalApprovalForm(t, page)
	approval.Set("note", "Independent synthetic identity, source and output approval")
	approval.Set("profile", "0")
	approval.Set("complete", "yes")
	approval.Set("accept", "yes")
	for _, id := range after.IdentifierTags() {
		approval.Set("identifier:"+id.Key, "omit")
	}
	if len(approval.Encode()) <= 131072 {
		t.Fatal("complete approval did not exceed old encoded cap")
	}
	// Each button sends the complete form, including the long mapped values.
	// A separate review action must reach its handler but never approve audio.
	if !strings.Contains(page, `formaction="/review/resolve-titles"`) {
		t.Fatal("title-priority action missing from the shared form")
	}
	csrf := approval.Get("csrf")
	approval.Set("csrf", "bad")
	if w := request("POST", "/review/resolve-titles", approval, ""); w.Code != 403 {
		t.Fatal("large shared-form action bypassed request-token protection", w.Code)
	}
	approval.Set("csrf", csrf)
	if w := request("POST", "/review/resolve-titles", approval, "https://other.invalid"); w.Code != 403 {
		t.Fatal("large shared-form action bypassed origin protection", w.Code)
	}
	if got, _ := s.Get(j.ID); !reflect.DeepEqual(got, after) {
		t.Fatal("rejected shared-form actions changed the review")
	}
	t.Logf("shared-form title resolution: %d encoded bytes", len(approval.Encode()))
	if w := request("POST", "/review/resolve-titles", approval, ""); w.Code != 303 {
		t.Fatal("complete long title-priority request refused", w.Code, w.Body.String())
	}
	resolved, err := s.Get(j.ID)
	if err != nil || resolved.DraftResolution == nil || resolved.DraftNote != approval.Get("note") || resolved.Approved != nil || resolved.State != "review" || !reflect.DeepEqual(resolved.DraftClassical, after.DraftClassical) || !reflect.DeepEqual(resolved.Proposed, after.Proposed) {
		t.Fatal("title resolution lost review data or granted approval", err)
	}
	page = request("GET", fmt.Sprintf("/review?id=%d", j.ID), nil, "").Body.String()
	approval.Set("revision", field(page, "revision"))
	reviewed := classicalApprovalForm(t, page)
	for _, key := range flow.Core {
		if got := reviewed.Get(key); got != approval.Get(key) {
			t.Fatal("shared-form action changed a displayed core field", key)
		}
	}
	if w := request("POST", "/approve", approval, ""); w.Code != 303 {
		t.Fatal("complete long ordinary approval refused", w.Code, w.Body.String())
	}
	approved, err := s.Get(j.ID)
	if err != nil || approved.Classical == nil || approved.Classical.AcceptedAt.IsZero() || approved.Approved == nil || approved.State != "queued" {
		t.Fatal("long mapping did not receive independent approval", err)
	}
	if !reflect.DeepEqual(after.Proposed, approved.Proposed) || !reflect.DeepEqual(after.DraftClassical.Performers, approved.Classical.Performers) || after.DraftClassical.PerformerConsent != approved.Classical.PerformerConsent || after.DraftClassical.MappingConsent != approved.Classical.MappingConsent {
		t.Fatal("approval changed imported data, exact credits or separate consents")
	}
	for key, names := range after.DraftClassical.Tags {
		if !reflect.DeepEqual(approved.Approved.Tags[key], names) || approved.FieldSources[key] != "classical mapping" {
			t.Fatal("approval lost exact names or mapped provenance", key)
		}
	}
}

// Read the rendered ordinary form's successful controls, not just core tags.
// This fixture has quoted attributes and no disabled controls. Line endings
// match native textarea submission. No browser acceptance is implied.
func classicalApprovalForm(t *testing.T, page string) url.Values {
	t.Helper()
	form := regexp.MustCompile(`(?s)<form method="post" action="/approve".*?</form>`).FindString(page)
	if form == "" {
		t.Fatal("ordinary approval form missing")
	}
	attrs := func(tag string) map[string]string {
		out := map[string]string{}
		for _, m := range regexp.MustCompile(` ([a-z]+)="([^"]*)"`).FindAllStringSubmatch(tag, -1) {
			out[m[1]] = html.UnescapeString(m[2])
		}
		return out
	}
	values := url.Values{}
	for _, tag := range regexp.MustCompile(`<input\b[^>]*>`).FindAllString(form, -1) {
		a := attrs(tag)
		if a["name"] == "" || ((a["type"] == "checkbox" || a["type"] == "radio") && !strings.Contains(tag, "checked")) {
			continue
		}
		values.Add(a["name"], a["value"])
	}
	for _, m := range regexp.MustCompile(`(?s)(<textarea\b[^>]*>)(.*?)</textarea>`).FindAllStringSubmatch(form, -1) {
		a, value := attrs(m[1]), html.UnescapeString(m[2])
		if maximum, err := strconv.Atoi(a["maxlength"]); err == nil && len([]rune(value)) > maximum {
			t.Fatal("shown value exceeds editable form limit", a["name"])
		}
		values.Add(a["name"], strings.ReplaceAll(value, "\n", "\r\n"))
	}
	for _, m := range regexp.MustCompile(`(?s)(<select\b[^>]*>)(.*?)</select>`).FindAllStringSubmatch(form, -1) {
		options := regexp.MustCompile(`<option\b[^>]*>`).FindAllString(m[2], -1)
		value := attrs(options[0])["value"]
		for _, option := range options {
			if strings.Contains(option, "selected") {
				value = attrs(option)["value"]
			}
		}
		values.Add(attrs(m[1])["name"], value)
	}
	return values
}

func TestClassicalMappingProposalProvenance(t *testing.T) {
	for _, evidence := range []string{"Mapped credit", "Different credit"} {
		t.Run(evidence, func(t *testing.T) {
			selection := flow.Selection{Candidate: flow.Candidate{Artist: evidence}, AlbumArtist: evidence, SourceHash: "current"}
			j := flow.Job{Source: "synthetic.flac", SourceHash: "current", Proposed: flow.Metadata{Tags: map[string][]string{"ARTIST": {evidence}, "ALBUMARTIST": {evidence}}},
				Selected:          &selection,
				DraftITunesArtist: &flow.ITunesArtistChoice{Selection: selection},
				DraftClassical:    &flow.ClassicalMapping{Source: "synthetic.flac", SourceHash: "current", Tags: map[string][]string{"ARTIST": {"Mapped credit"}, "ALBUMARTIST": {"Mapped credit"}}}}
			for _, f := range fields(j, nil) {
				if (f.Key == "ARTIST" || f.Key == "ALBUMARTIST") && (f.Proposed != "Mapped credit" || f.Origin != "Classical mapping — unapproved") {
					t.Fatal("equal or different imported/provider text replaced mapping provenance", f.Key, f.Origin)
				}
			}
			// An actual submitted edit is not presented as mapped authority.
			for _, f := range fields(j, map[string]string{"ARTIST": "Manual edit"}) {
				if f.Key == "ARTIST" && f.Origin != "Your edit" {
					t.Fatal("submitted edit incorrectly labelled as mapping")
				}
			}
		})
	}
}
