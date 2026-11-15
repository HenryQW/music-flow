package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

type conditionalCreditTransport struct {
	base *recordingRelationshipWebTransport
}

func (p *conditionalCreditTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/ws/2/recording/"+mbRecording {
		return p.base.RoundTrip(r)
	}
	p.base.calls = append(p.base.calls, r.URL.Path)
	body := fmt.Sprintf(`{"id":"%s","title":"Observed <recording>","relations":[{"type":"performance","type-id":"a3005666-a872-32c3-ad06-98af558e99b0","direction":"forward","target-type":"work","attributes":[],"work":{"id":"44444444-4444-4444-8444-444444444444","title":"Exact <work>","relations":[{"type":"composer","type-id":"d59d99ea-23d4-4a80-b066-edca32ee158f","direction":"backward","target-type":"artist","attributes":[],"target-credit":"Exact <composer>","artist":{"id":"55555555-5555-4555-8555-555555555555","name":"Canonical composer"}}]}},{"type":"conductor","type-id":"234670ce-5f22-4fd0-921b-ef1662695c5d","direction":"backward","target-type":"artist","attributes":[],"target-credit":"Exact <conductor>","artist":{"id":"77777777-7777-4777-8777-777777777777","name":"Canonical conductor"}}]}`, mbRecording)
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func conditionalRelationshipWeb(t *testing.T) (*recordingIdentityWeb, *recordingRelationshipWebTransport) {
	t.Helper()
	f, provider := recordingRelationshipWeb(t)
	prior := http.DefaultTransport
	http.DefaultTransport = &conditionalCreditTransport{base: provider}
	t.Cleanup(func() { http.DefaultTransport = prior })
	v := recordingRelationshipForm(t, f)
	if w := f.request("POST", "/review/recordings/relationships", v.Encode(), ""); w.Code != 200 {
		t.Fatal("explicit observation", w.Code, w.Body.String())
	}
	f.job, _ = f.store.Get(1)
	return f, provider
}

func conditionalRelationshipForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	v := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("recording_relationship_select", f.job.RecordingRelationshipSelectionToken())
	v["conditional_relationship_field"] = []string{"COMPOSER", "CONDUCTOR", "WORK"}
	v.Set("conditional_relationship_note", "Independent original <credits> from actual booklet, not identity consent.")
	v.Set("conditional_relationship_accept", "yes")
	return v
}

func TestConditionalRelationshipProtectedForms(t *testing.T) {
	f, provider := conditionalRelationshipWeb(t)
	v := conditionalRelationshipForm(t, f)
	v.Set("recording_title_note", "Pending <title>")
	v.Set("recording_identity_note", "Pending <identity>")
	v.Set("relationship_note", "Pending <legacy credits>")
	before, _ := f.store.Get(1)
	for _, trial := range []struct {
		key    string
		values []string
		status int
	}{
		{"csrf", []string{"forged"}, 403}, {"conditional_relationship_accept", nil, 400}, {"conditional_relationship_accept", []string{"forged"}, 400}, {"conditional_relationship_accept", []string{"yes", "yes"}, 400},
		{"conditional_relationship_note", []string{""}, 400}, {"conditional_relationship_note", []string{"bad\x00note"}, 400}, {"conditional_relationship_note", []string{"Repeated <one>", "Repeated <two>"}, 400},
		{"conditional_relationship_field", nil, 400}, {"conditional_relationship_field", []string{"WORK", "WORK"}, 400}, {"conditional_relationship_field", []string{"ARTIST"}, 400}, {"conditional_relationship_field", []string{"MUSICBRAINZ_WORKID"}, 400},
		{"COMPOSER", []string{"Client <value>"}, 400}, {"recording_relationship_select", []string{strings.Repeat("0", 64)}, 400}, {"revision", []string{"0"}, 400},
		{"recording_relationship_observe", []string{"mixed"}, 400}, {"recording_relationship_discard", []string{"mixed"}, 400}, {"relationship_action", []string{"select"}, 400},
	} {
		t.Run(trial.key+fmt.Sprint(trial.values), func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			bad[trial.key] = trial.values
			w := f.request("POST", "/review/recordings/relationship-fields", bad.Encode(), "")
			if w.Code != trial.status {
				t.Fatal("unsafe conditional action accepted", w.Code, w.Body.String())
			}
			after, _ := f.store.Get(1)
			if len(provider.calls) != 2 || !reflect.DeepEqual(before, after) {
				t.Fatal("refusal saved or requested")
			}
			if trial.status == 400 {
				body := w.Body.String()
				for _, text := range []string{"Pending &lt;title&gt;", "Pending &lt;identity&gt;", "Pending &lt;legacy credits&gt;"} {
					if !strings.Contains(body, text) {
						t.Fatal("pending text lost", text)
					}
				}
				if strings.Contains(body, "Repeated <one>") || strings.Contains(body, "Client <value>") || regexp.MustCompile(`id="conditional-relationship-accept"[^>]*\bchecked\b`).MatchString(body) {
					t.Fatal("unescaped input or restored consent")
				}
			}
		})
	}
	for _, query := range []string{"?id=1", "?bad=%zz"} {
		if w := f.request("POST", "/review/recordings/relationship-fields"+query, v.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Independent original &lt;credits&gt;") {
			t.Fatal("query/body mixing or lost safe body", w.Code)
		}
	}
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("origin bypass")
	}
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), ""); w.Code != 401 {
		t.Fatal("session bypass")
	}
	f.cookies = cookies
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode()+"&padding="+strings.Repeat("x", 330000), ""); w.Code != 400 || w.Body.String() != "Form is too large or invalid.\n" {
		t.Fatal("body size limit changed")
	}
	w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal("valid selection refused", w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	if j.RecordingRelationshipChoice() == nil || j.RecordingRelationshipChoice().Note != v.Get("conditional_relationship_note") || j.Approved != nil || j.Roles != nil || j.Work != nil || len(provider.calls) != 2 || !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.RecordingIdentityDraft(), before.RecordingIdentityDraft()) {
		t.Fatal("selection consumed identity or processing consent")
	}
	for _, text := range []string{"Saved conditional choices, not approved field provenance", "Independent original &lt;credits&gt;", "Exact &lt;composer&gt;", "Exact &lt;work&gt;"} {
		if !strings.Contains(w.Body.String(), text) {
			t.Fatal("selected evidence missing or unescaped", text)
		}
	}
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), ""); w.Code != 400 || len(provider.calls) != 2 {
		t.Fatal("repeated selection accepted or requested")
	}
	// Approval consumes the saved selection, not new pending field controls.
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("accept", "yes")
	v.Set("complete", "yes")
	v.Set("note", "Separate processing identity evidence")
	v.Set("conditional_relationship_note", "Pending <new credits>")
	v.Set("conditional_relationship_accept", "yes")
	v["conditional_relationship_field"] = []string{"WORK"}
	selected, _ := f.store.Get(1)
	for _, missing := range []string{"accept", "complete", "profile"} {
		bad, _ := url.ParseQuery(v.Encode())
		bad.Del(missing)
		if refusal := f.request("POST", "/approve", bad.Encode(), ""); refusal.Code != 400 {
			t.Fatal("field consent bypassed independent processing/import/profile gate", missing, refusal.Code)
		}
		current, _ := f.store.Get(1)
		if !reflect.DeepEqual(selected, current) {
			t.Fatal("refused processing changed saved choices")
		}
	}
	w = f.request("POST", "/approve", v.Encode(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Pending &lt;new credits&gt;") {
		t.Fatal("ordinary approval lost pending conditional input", w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if j.State != "queued" || j.AcceptedRecordingRelationships == nil || j.AcceptedRecordingRelationships.Choice.Note == v.Get("conditional_relationship_note") || len(j.Roles) != 2 || j.Work == nil || len(provider.calls) != 2 {
		t.Fatal("approval borrowed pending consent or lost selected fields")
	}
	history := f.request("GET", "/history?id=1", "", "").Body.String()
	if !strings.Contains(history, "Approved first-approval relationship field provenance") || !strings.Contains(history, "Independent original &lt;credits&gt;") || strings.Contains(history, "Independent original <credits>") {
		t.Fatal("approved provenance not separately visible")
	}
}

func TestConditionalRelationshipOtherButtonsAndInitial(t *testing.T) {
	for _, path := range []string{"/review/lookup", "/review/select", "/review/musicbrainz", "/review/recordings", "/review/recordings/select", "/review/recordings/release", "/review/recordings/identity", "/review/recordings/title", "/review/recordings/relationships", "/review/title", "/review/itunes-title", "/review/itunes-artist", "/review/itunes-artist/discard", "/review/resolve-titles", "/review/acoustid", "/review/lyrics", "/review/release-values", "/review/relationships", "/review/classification", "/review/instrumental", "/review/initial", "/approve"} {
		t.Run(path, func(t *testing.T) {
			f, provider := conditionalRelationshipWeb(t)
			v := conditionalRelationshipForm(t, f)
			if path == "/review/lookup" {
				v.Set("lookup", "find")
				v.Set("store", "JP")
				v.Set("by", "artist")
			}
			if path == "/review/select" {
				v.Set("candidate", "1")
			}
			before, _ := f.store.Get(1)
			w := f.request("POST", path, v.Encode(), "")
			after, _ := f.store.Get(1)
			if w.Code != 400 || !reflect.DeepEqual(before, after) || len(provider.calls) != 2 || !strings.Contains(w.Body.String(), "Independent original &lt;credits&gt;") {
				t.Fatal("mixed ordinary action consumed selection or lost evidence", path, w.Code)
			}
		})
	}
	for _, path := range []string{"/review/resolve-titles", "/review/lyrics", "/review/initial"} {
		t.Run("pending"+path, func(t *testing.T) {
			f, provider := conditionalRelationshipWeb(t)
			v := conditionalRelationshipForm(t, f)
			v.Del("recording_relationship_select")
			v.Set("initial_accept", "yes")
			v.Set("complete", "yes")
			v.Set("note", "Independent initial identity")
			w := f.request("POST", path, v.Encode(), "")
			j, _ := f.store.Get(1)
			if w.Code != 200 || j.RecordingRelationshipChoice() != nil || len(provider.calls) != 2 || !strings.Contains(w.Body.String(), "Independent original &lt;credits&gt;") || regexp.MustCompile(`id="conditional-relationship-accept"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
				t.Fatal("unrelated action consumed or lost pending conditional note", w.Code)
			}
		})
	}
	f, provider := conditionalRelationshipWeb(t)
	v := conditionalRelationshipForm(t, f)
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	j, _ := f.store.Get(1)
	choice := j.RecordingRelationshipChoice()
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("initial_accept", "yes")
	v.Set("complete", "yes")
	v.Set("note", "Independent initial processing identity")
	v.Set("conditional_relationship_note", "Initial pending <credits>")
	v.Set("conditional_relationship_accept", "yes")
	if w := f.request("POST", "/review/initial", v.Encode(), ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Initial pending &lt;credits&gt;") {
		t.Fatal("initial preparation lost pending note", w.Code)
	}
	j, _ = f.store.Get(1)
	n, err := f.store.PreviewInitial(map[int64]int{j.ID: j.Revision})
	if err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", fmt.Sprintf("/initial/member?preview=%d&member=0", n), "", "").Body.String()
	if !strings.Contains(page, "Frozen proposed conditional relationship fields, not approved for processing") || !strings.Contains(page, "Independent original &lt;credits&gt;") {
		t.Fatal("initial detail hid exact proposed provenance")
	}
	apply := url.Values{"csrf": {v.Get("csrf")}, "preview": {fmt.Sprint(n)}, "consent": {"yes"}}
	if w := f.request("POST", "/initial/apply", apply.Encode(), ""); w.Code != 303 {
		t.Fatal("initial apply", w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if j.AcceptedRecordingRelationships == nil || !reflect.DeepEqual(*choice, j.AcceptedRecordingRelationships.Choice) || len(provider.calls) != 2 || j.State != "queued" {
		t.Fatal("initial promotion changed original consent or requested provider")
	}
}

func TestConditionalRelationshipStaleDiscardForm(t *testing.T) {
	f, provider := conditionalRelationshipWeb(t)
	v := conditionalRelationshipForm(t, f)
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	j, _ := f.store.Get(1)
	j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[1].Title += " changed without revision"
	body, _ := json.Marshal(j)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Conditional relationship choice is stale or conflicting") {
		t.Fatal("stale choice hidden")
	}
	v = classicalApprovalForm(t, page)
	v.Set("recording_relationship_discard", j.RecordingRelationshipDiscardToken())
	if w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), ""); w.Code != 400 {
		t.Fatal("discard consumed another consent")
	}
	v.Set("conditional_relationship_discard_accept", "yes")
	w := f.request("POST", "/review/recordings/relationship-fields", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal("stale discard refused", w.Code, w.Body.String())
	}
	got, _ := f.store.Get(1)
	if got.RecordingRelationshipChoice() != nil || !reflect.DeepEqual(got.RecordingIdentityDraft(), j.RecordingIdentityDraft()) || !reflect.DeepEqual(got.RecordingRelationshipObservation(), j.RecordingRelationshipObservation()) || len(provider.calls) != 2 {
		t.Fatal("stale discard changed unrelated evidence")
	}
}
