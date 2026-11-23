package web

import (
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func conditionalTitleWeb(t *testing.T) *recordingIdentityWeb {
	t.Helper()
	f := recordingIdentityWebFixture(t)
	v := f.form(t)
	v.Set("TITLE", "Imported")
	if w := f.request("POST", "/review/recordings/identity", v.Encode(), ""); w.Code != 200 {
		t.Fatal("identity save", w.Code)
	}
	f.job, _ = f.store.Get(1)
	return f
}

func recordingTitleForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	v := classicalApprovalForm(t, page)
	v.Set("recording_title_save", f.job.RecordingTitleToken())
	v.Set("recording_title_note", "Independent original <title> evidence, not identity consent.")
	v.Set("recording_title_accept", "yes")
	return v
}

func TestRecordingTitleProtectedForms(t *testing.T) {
	f := conditionalTitleWeb(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Conditional original title: UNAPPROVED") || regexp.MustCompile(`id="recording-title-accept"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("missing separate unchecked title action")
	}
	v := recordingTitleForm(t, f)
	before := f.job
	for _, trial := range []struct {
		key    string
		values []string
		status int
	}{
		{"csrf", []string{"forged"}, 403}, {"recording_title_accept", nil, 400}, {"recording_title_accept", []string{"yes", "yes"}, 400},
		{"recording_title_note", []string{""}, 400}, {"recording_title_note", []string{"  evidence  "}, 400},
		{"recording_title_note", []string{"Repeated <one>", "Repeated <two>"}, 400},
		{"revision", []string{"0"}, 400}, {"recording_title_save", []string{strings.Repeat("0", 64)}, 400},
		{"recording_inspect", []string{"mixed-action"}, 400}, {"unknown", []string{"unknown"}, 400},
	} {
		t.Run(trial.key, func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			bad[trial.key] = trial.values
			w := f.request("POST", "/review/recordings/title", bad.Encode(), "")
			if w.Code != trial.status {
				t.Fatal("unsafe request", w.Code)
			}
			body := w.Body.String()
			if trial.status == 400 && trial.key != "recording_title_note" && !strings.Contains(body, "Independent original &lt;title&gt;") {
				t.Fatal("pending text lost")
			}
			if strings.Contains(body, "Repeated <one>") || strings.Contains(body, "Independent original <title>") || regexp.MustCompile(`id="recording-title-accept"[^>]*\bchecked\b`).MatchString(body) {
				t.Fatal("evidence unescaped or consent restored")
			}
			after, _ := f.store.Get(1)
			if !reflect.DeepEqual(before, after) || f.provider.calls != 0 {
				t.Fatal("refusal mutated state or called provider")
			}
		})
	}
	for _, query := range []string{"?id=1", "?bad=%zz"} {
		w := f.request("POST", "/review/recordings/title"+query, v.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Independent original &lt;title&gt;") {
			t.Fatal("query refusal lost inputs", w.Code)
		}
	}
	if w := f.request("POST", "/review/recordings/title", v.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("origin bypass")
	}
	if w := f.request("POST", "/review/recordings/title", v.Encode()+"&padding="+strings.Repeat("x", 330000), ""); w.Code != 400 || w.Body.String() != "Form is too large or invalid.\n" {
		t.Fatal("body limit changed")
	}
	w := f.request("POST", "/review/recordings/title", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal("save failed", w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	c := j.RecordingTitleChoice()
	if c == nil || c.Note != v.Get("recording_title_note") || c.At.IsZero() || j.DraftTitle != nil || j.Approved != nil || j.Pending != nil || f.provider.calls != 0 {
		t.Fatal("conditional consent missing or granted processing")
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Independent original &lt;title&gt;") || strings.Contains(page, "Independent original <title>") || strings.Contains(page, `name="recording_title_save"`) {
		t.Fatal("saved evidence/controls wrong")
	}
	approval := classicalApprovalForm(t, page)
	approval.Set("accept", "yes")
	approval.Set("complete", "yes")
	approval.Set("note", "Separate processing identity note")
	approval.Set("recording_title_note", "Unsaved <pending>")
	approval.Set("recording_title_accept", "yes")
	w = f.request("POST", "/approve", approval.Encode(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Processing approval succeeded") || !strings.Contains(w.Body.String(), "Unsaved &lt;pending&gt;") {
		t.Fatal("approval lost pending text", w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if j.Title == nil || !reflect.DeepEqual(j.Title, c) || j.Approved.Value("TITLE") != "Position <1>" || j.State != "queued" || f.provider.calls != 0 {
		t.Fatal("ordinary approval failed exact promotion")
	}
	history := f.request("GET", "/history?id=1", "", "").Body.String()
	if !strings.Contains(history, "Separately approved original title") || !strings.Contains(history, "Independent original &lt;title&gt;") {
		t.Fatal("approved evidence not separately visible")
	}
}

func TestRecordingTitleOtherActionsRetainPending(t *testing.T) {
	for _, path := range []string{"/review/resolve-titles", "/review/lyrics", "/review/relationships", "/review/release-values", "/review/initial"} {
		t.Run(path, func(t *testing.T) {
			f := conditionalTitleWeb(t)
			v := recordingTitleForm(t, f)
			v.Del("recording_title_save")
			v.Set("recording_title_note", "Pending <other-action> evidence")
			switch path {
			case "/review/relationships":
				v.Set("relationship_action", "preview")
			case "/review/release-values":
				v.Set("release_action", "select")
				v.Set("release_accept", "yes")
			case "/review/initial":
				v.Set("initial_accept", "yes")
				v.Set("complete", "yes")
				v.Set("note", "Independent processing identity")
			}
			w := f.request("POST", path, v.Encode(), "")
			if w.Code != 200 && w.Code != 400 {
				t.Fatal("unexpected redirect or refusal", w.Code)
			}
			if !strings.Contains(w.Body.String(), "Pending &lt;other-action&gt;") || strings.Contains(w.Body.String(), "Pending <other-action>") || regexp.MustCompile(`id="recording-title-accept"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
				t.Fatal("other button lost or consumed title evidence", w.Code)
			}
			j, _ := f.store.Get(1)
			if j.RecordingTitleChoice() != nil || j.Approved != nil || f.provider.calls != 0 {
				t.Fatal("other action consumed title consent", fmt.Sprint(path))
			}
		})
	}
}

func TestRecordingTitleInitialSelection(t *testing.T) {
	f := conditionalTitleWeb(t)
	v := recordingTitleForm(t, f)
	if w := f.request("POST", "/review/recordings/title", v.Encode(), ""); w.Code != 200 {
		t.Fatal("conditional save", w.Code)
	}
	j, _ := f.store.Get(1)
	choice := j.RecordingTitleChoice()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	v = classicalApprovalForm(t, page)
	v.Set("initial_accept", "yes")
	v.Set("complete", "yes")
	v.Set("note", "Separate initial processing identity")
	v.Set("recording_title_note", "Unsaved initial <pending>")
	v.Set("recording_title_accept", "yes")
	w := f.request("POST", "/review/initial", v.Encode(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Unsaved initial &lt;pending&gt;") {
		t.Fatal("complete review lost pending evidence", w.Code)
	}
	j, _ = f.store.Get(1)
	if j.InitialReview == nil || j.Approved != nil || !reflect.DeepEqual(choice, j.RecordingTitleChoice()) {
		t.Fatal("complete review consumed another title consent")
	}
	selection := url.Values{"csrf": {v.Get("csrf")}, "member": {fmt.Sprintf("1:%d", j.Revision)}}
	if w := f.request("POST", "/initial/preview", selection.Encode(), ""); w.Code != 303 {
		t.Fatal("preview", w.Code, w.Body.String())
	}
	initial, err := f.store.Initial()
	if err != nil {
		t.Fatal(err)
	}
	n := initial.Preview.Number
	page = f.request("GET", fmt.Sprintf("/initial/member?preview=%d&member=0", n), "", "").Body.String()
	if !strings.Contains(page, "Frozen proposed conditional title, not approved for processing") || !strings.Contains(page, "Independent original &lt;title&gt;") || strings.Contains(page, "Independent original <title>") {
		t.Fatal("frozen detail hid or approved evidence")
	}
	apply := url.Values{"csrf": {v.Get("csrf")}, "preview": {fmt.Sprint(n)}}
	if w := f.request("POST", "/initial/apply", apply.Encode(), ""); w.Code != 400 {
		t.Fatal("missing processing consent accepted")
	}
	apply.Set("consent", "yes")
	if w := f.request("POST", "/initial/apply", apply.Encode(), ""); w.Code != 303 {
		t.Fatal("initial application", w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if j.State != "queued" || !reflect.DeepEqual(choice, j.Title) || j.Approved.Value("TITLE") != "Position <1>" || f.provider.calls != 0 {
		t.Fatal("initial processing lost exact conditional title and original consent")
	}
}

func TestConditionalTitleConversionShowsCredit(t *testing.T) {
	f := conditionalTitleWeb(t)
	v := recordingTitleForm(t, f)
	if w := f.request("POST", "/review/recordings/title", v.Encode(), ""); w.Code != 200 {
		t.Fatal("save", w.Code)
	}
	w := f.request("GET", "/review/convert-title?id=1", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Independent original &lt;title&gt; evidence") || strings.Contains(w.Body.String(), "Independent original <title>") {
		t.Fatal("conditional original credit is missing or unescaped", w.Code)
	}
}
