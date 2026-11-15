package web

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

type trackCreditWebTransport struct {
	calls []string
	mode  string
}

func (p *trackCreditWebTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls = append(p.calls, r.URL.Path)
	body := ""
	switch r.URL.Path {
	case "/ws/2/release/" + mbRelease:
		var tracks []string
		for n := 1; n <= 3; n++ {
			recording := mbRecording
			if n == 2 {
				recording = "88888888-8888-4888-8888-888888888888"
			}
			credit := fmt.Sprintf(`[{"name":"Occurrence %d <credited>","joinphrase":" & ","artist":{"id":"77777777-7777-4777-8777-777777777777","name":"Canonical not credit"}},{"name":"Second exact","joinphrase":"","artist":{"id":"99999999-9999-4999-8999-999999999999"}}]`, n)
			tracks = append(tracks, fmt.Sprintf(`{"id":"%08x-0000-4000-8000-000000000000","position":%d,"title":"Fresh <position %d>","length":1000,"artist-credit":%s,"recording":{"id":"%s","title":"Recording","artist-credit":[{"name":"Recording only","joinphrase":"","artist":{"id":"77777777-7777-4777-8777-777777777777"}}]}}`, n, n, n, credit, recording))
		}
		body = fmt.Sprintf(`{"id":"%s","title":"Fresh <inventory>","artist-credit":[{"name":"Release only","joinphrase":"","artist":{"id":"77777777-7777-4777-8777-777777777777"}}],"media":[{"position":1,"track-count":3,"track-offset":0,"tracks":[%s]}]}`, mbRelease, strings.Join(tracks, ","))
	default:
		return nil, fmt.Errorf("unexpected provider path: %s", r.URL.Path)
	}
	status := 200
	if p.mode == "provider" {
		status = 404
	}
	if p.mode == "malformed" {
		body = `{}`
	}
	if p.mode == "missing" || p.mode == "null" || p.mode == "empty" {
		var release map[string]any
		if err := json.Unmarshal([]byte(body), &release); err != nil {
			return nil, err
		}
		track := release["media"].([]any)[0].(map[string]any)["tracks"].([]any)[0].(map[string]any)
		delete(track, "artist-credit")
		if p.mode == "null" {
			track["artist-credit"] = nil
		}
		if p.mode == "empty" {
			track["artist-credit"] = []any{}
		}
		b, err := json.Marshal(release)
		if err != nil {
			return nil, err
		}
		body = string(b)
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func trackCreditWeb(t *testing.T) (*recordingIdentityWeb, *trackCreditWebTransport) {
	t.Helper()
	f := conditionalTitleWeb(t)
	provider := &trackCreditWebTransport{}
	prior := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = prior })
	return f, provider
}

func trackCreditForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	v := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("recording_track_credit_observe", f.job.TrackCreditToken())
	return v
}

func TestTrackCreditProtectedOrdinaryForm(t *testing.T) {
	f, provider := trackCreditWeb(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if len(provider.calls) != 0 || !strings.Contains(page, "Request UNAPPROVED exact track-credit observation only") || !strings.Contains(page, "MusicBrainz classical track credits may name composers") {
		t.Fatal("page requested provider or missed scope")
	}
	v := trackCreditForm(t, f)
	v.Set("recording_title_note", "Pending <title>, not consent")
	v.Set("recording_identity_note", "Pending <identity>, not consent")
	v.Set("relationship_note", "Pending <relationship>, not consent")
	for _, trial := range []struct {
		key    string
		values []string
		status int
	}{
		{"csrf", []string{"forged"}, 403}, {"recording_track_credit_observe", nil, 400}, {"recording_track_credit_observe", []string{v.Get("recording_track_credit_observe"), v.Get("recording_track_credit_observe")}, 400},
		{"recording_track_credit_observe", []string{strings.Repeat("0", 64) + ":0"}, 400}, {"revision", []string{"0"}, 400}, {"id", []string{"1", "1"}, 400},
		{"relationship_action", []string{"preview"}, 400}, {"recording_title_save", []string{"mixed"}, 400}, {"recording_inspect", []string{"mixed"}, 400},
		{"relationship_note", []string{"Repeated <one>", "Repeated <two>"}, 400}, {"unknown", []string{"<unknown>"}, 400}, {"TITLE", []string{"Repeated <title>", "Other"}, 400},
	} {
		t.Run(trial.key+fmt.Sprint(trial.values), func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			bad[trial.key] = trial.values
			before, _ := f.store.Get(1)
			w := f.request("POST", "/review/recordings/track-credit", bad.Encode(), "")
			if w.Code != trial.status {
				t.Fatal("unsafe request accepted", w.Code, w.Body.String())
			}
			after, _ := f.store.Get(1)
			if len(provider.calls) != 0 || !reflect.DeepEqual(before, after) {
				t.Fatal("refusal saved or sent")
			}
			if trial.status == 400 {
				body := w.Body.String()
				for _, pending := range []string{"Pending &lt;title&gt;", "Pending &lt;identity&gt;"} {
					if !strings.Contains(body, pending) {
						t.Fatal("lost pending input", pending)
					}
				}
				if strings.Contains(body, "Pending <title>") || strings.Contains(body, "Repeated <one>") || regexp.MustCompile(`id="recording-title-accept"[^>]*\bchecked\b`).MatchString(body) {
					t.Fatal("unescaped or rebound consent")
				}
			}
		})
	}
	for _, query := range []string{"?id=1", "?bad=%zz"} {
		w := f.request("POST", "/review/recordings/track-credit"+query, v.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Pending &lt;relationship&gt;") {
			t.Fatal("query/body mixing or lost body", w.Code)
		}
	}
	if w := f.request("POST", "/review/recordings/track-credit", v.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("origin bypass")
	}
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("POST", "/review/recordings/track-credit", v.Encode(), ""); w.Code != 401 {
		t.Fatal("authentication bypass")
	}
	f.cookies = cookies
	if w := f.request("POST", "/review/recordings/track-credit", v.Encode()+"&padding="+strings.Repeat("x", 330000), ""); w.Code != 400 || w.Body.String() != "Form is too large or invalid.\n" {
		t.Fatal("body limit changed")
	}
	if w := f.request("POST", "/review/recordings/track-credit", "csrf=%zz", ""); w.Code != 400 || w.Body.String() != "Form is too large or invalid.\n" {
		t.Fatal("malformed body retained")
	}
	before, _ := f.store.Get(1)
	w := f.request("POST", "/review/recordings/track-credit", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal("explicit request refused", w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	p := j.TrackCreditObservation()
	if len(provider.calls) != 1 || p == nil || p.Status != "observed" || j.Approved != nil || j.Roles != nil || j.Work != nil || j.DraftRelationships != nil || j.TitleResolution != nil || j.DraftResolution != nil || j.Pending != nil || !reflect.DeepEqual(before.RecordingIdentityDraft(), j.RecordingIdentityDraft()) || j.RecordingTitleChoice() != nil || !reflect.DeepEqual(before.Proposed, j.Proposed) {
		t.Fatal("observation consumed decisions or changed metadata")
	}
	for _, text := range []string{"Exact release-track artist-credit observation: UNAPPROVED", "Fresh &lt;position 2&gt;", "Occurrence 1 &lt;credited&gt;", mbRecording, "Second exact", " &amp; ", "Pending &lt;identity&gt;", "Pending &lt;title&gt;", "Pending &lt;relationship&gt;"} {
		if !strings.Contains(w.Body.String(), text) {
			t.Fatal("missing full escaped evidence", text)
		}
	}
	if strings.Contains(w.Body.String(), "Occurrence 1 <credited>") || strings.Contains(w.Body.String(), "Fresh <position") {
		t.Fatal("provider text unescaped")
	}
	// Repeated action and stale generation remain read-only without a send.
	if w := f.request("POST", "/review/recordings/track-credit", v.Encode(), ""); w.Code != 400 || len(provider.calls) != 1 {
		t.Fatal("repeated action sent")
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if len(provider.calls) != 1 || !strings.Contains(page, "Exact selected occurrence: UNAPPROVED") {
		t.Fatal("read-only view sent or lost observation")
	}
}

func TestTrackCreditOtherButtonsAndInitialCompatibility(t *testing.T) {
	for _, path := range []string{"/review/lookup", "/review/select", "/review/musicbrainz", "/review/recordings", "/review/recordings/select", "/review/recordings/release", "/review/recordings/identity", "/review/recordings/title", "/review/recordings/relationships", "/review/recordings/relationship-fields", "/review/title", "/review/itunes-title", "/review/itunes-artist", "/review/itunes-artist/discard", "/review/resolve-titles", "/review/acoustid", "/review/lyrics", "/review/release-values", "/review/relationships", "/review/classification", "/review/instrumental", "/review/initial", "/approve"} {
		t.Run(path, func(t *testing.T) {
			f, provider := trackCreditWeb(t)
			v := trackCreditForm(t, f)
			if path == "/review/lookup" {
				v.Set("lookup", "find")
				v.Set("store", "JP")
				v.Set("by", "artist")
			}
			if path == "/review/select" {
				v.Set("candidate", "1")
			}
			v.Set("recording_title_note", "Pending <title>")
			v.Set("relationship_note", "Pending <relationship>")
			before, _ := f.store.Get(1)
			w := f.request("POST", path, v.Encode(), "")
			if w.Code != 400 || len(provider.calls) != 0 {
				t.Fatal("other button consumed new action", w.Code, path)
			}
			after, _ := f.store.Get(1)
			if !reflect.DeepEqual(before, after) || !strings.Contains(w.Body.String(), "Pending &lt;title&gt;") || !strings.Contains(w.Body.String(), "Pending &lt;relationship&gt;") {
				t.Fatal("mixed action saved or lost pending text")
			}
		})
	}
	for _, path := range []string{"/review/resolve-titles", "/review/lyrics", "/review/initial", "/approve"} {
		t.Run("ordinary"+path, func(t *testing.T) {
			f, provider := trackCreditWeb(t)
			v := trackCreditForm(t, f)
			if w := f.request("POST", "/review/recordings/track-credit", v.Encode(), ""); w.Code != 200 {
				t.Fatal(w.Code)
			}
			before, _ := f.store.Get(1)
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			v = classicalApprovalForm(t, page)
			v.Set("relationship_note", "Unsaved <relationship> original-credit note")
			v.Set("relationship_accept", "yes")
			v.Set("recording_title_note", "Unsaved <title>")
			v.Set("recording_title_accept", "yes")
			v.Set("complete", "yes")
			v.Set("note", "Independent processing identity")
			v.Set("initial_accept", "yes")
			if path == "/approve" {
				v.Set("accept", "yes")
			}
			w := f.request("POST", path, v.Encode(), "")
			if w.Code != 200 || !strings.Contains(w.Body.String(), "Unsaved &lt;relationship&gt;") || !strings.Contains(w.Body.String(), "Unsaved &lt;title&gt;") {
				t.Fatal("ordinary action lost pending text", path, w.Code, w.Body.String())
			}
			j, _ := f.store.Get(1)
			if len(provider.calls) != 1 || j.Roles != nil || j.Work != nil || j.DraftRelationships != nil || j.Title != nil || j.RecordingTitleChoice() != nil {
				t.Fatal("ordinary action consumed relationship/title consent")
			}
			if path == "/approve" {
				if j.State != "queued" || j.RecordingSearch != nil || j.AcceptedRecordingIdentity == nil {
					t.Fatal("independent approval broken")
				}
			} else if !reflect.DeepEqual(before.TrackCreditObservation(), j.TrackCreditObservation()) {
				t.Fatal("ordinary action changed observation")
			}
			if path == "/review/initial" {
				if j.InitialReview == nil || j.Approved != nil {
					t.Fatal("initial preparation broken")
				}
				n, err := f.store.PreviewInitial(map[int64]int{j.ID: j.Revision})
				if err != nil {
					t.Fatal(err)
				}
				if err := f.store.ApplyInitial(n, true); err != nil {
					t.Fatal(err)
				}
				j, _ = f.store.Get(1)
				if j.Roles != nil || j.Work != nil || j.Title != nil || j.RecordingSearch != nil {
					t.Fatal("initial approval promoted observation")
				}
			}
		})
	}
}

func TestTrackCreditStaleScopeDisplay(t *testing.T) {
	f, provider := trackCreditWeb(t)
	v := trackCreditForm(t, f)
	j := f.job
	j.Approved, j.NewIdentity = &j.Proposed, j.SourceHash
	body, _ := json.Marshal(j)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(page, `name="recording_track_credit_observe"`) {
		t.Fatal("different identity offered first-only request")
	}
	v.Set("relationship_note", "Stale <credit> must remain read-only")
	w := f.request("POST", "/review/recordings/track-credit", v.Encode(), "")
	if w.Code != 400 || len(provider.calls) != 0 || !strings.Contains(w.Body.String(), html.EscapeString("Stale <credit>")) {
		t.Fatal("stale scope sent or lost escaped note")
	}
}

func TestTrackCreditAbsenceAndProviderFailureDisplay(t *testing.T) {
	for _, mode := range []string{"missing", "null", "empty", "provider", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			f, provider := trackCreditWeb(t)
			provider.mode = mode
			v := trackCreditForm(t, f)
			v.Set("recording_title_note", "Pending <title>")
			w := f.request("POST", "/review/recordings/track-credit", v.Encode(), "")
			j, _ := f.store.Get(1)
			p := j.TrackCreditObservation()
			failed := mode == "provider" || mode == "malformed"
			if p == nil || len(provider.calls) != 1 || failed != (w.Code == 400) || failed != (p.Status == "failed") || !strings.Contains(w.Body.String(), "Pending &lt;title&gt;") {
				t.Fatal("failure/absence or pending text lost", w.Code, p)
			}
			if failed {
				if p.Credit != nil || p.Inventory != nil || !strings.Contains(w.Body.String(), "Observation failed:") {
					t.Fatal("partial failed evidence displayed")
				}
			} else if p.Credit.Status != mode || !strings.Contains(w.Body.String(), "Credit state: "+mode) {
				t.Fatal("absence was collapsed or substituted")
			}
		})
	}
}
