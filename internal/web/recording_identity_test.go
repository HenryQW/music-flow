package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

type recordingIdentityWeb struct {
	store    *flow.Store
	db       *sql.DB
	job      flow.Job
	handler  http.Handler
	cookies  []*http.Cookie
	provider *recordingRefusalTransport
	input    string
}

func recordingIdentityWebFixture(t *testing.T) *recordingIdentityWeb {
	return recordingIdentityWebFixtureWithTransport(t, true)
}

func recordingIdentityWebFixtureWithTransport(t *testing.T, replaceDefault bool) *recordingIdentityWeb {
	t.Helper()
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f := &recordingIdentityWeb{store: s, input: input, provider: &recordingRefusalTransport{}}
	if replaceDefault {
		previous := http.DefaultTransport
		http.DefaultTransport = f.provider
		t.Cleanup(func() { http.DefaultTransport = previous })
	}
	bytes := []byte("synthetic source, never media")
	j := flow.Job{ID: 1, Revision: 5, State: "review", Source: "Synthetic.flac", SourceHash: fmt.Sprintf("%x", sha256.Sum256(bytes)), Duration: 1, Profile: 1,
		Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Imported"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/3"}, "COMMENT": {"Unverified reference"}}}}
	if err := os.WriteFile(filepath.Join(input, j.Source), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	result := flow.RecordingSearchResult{ID: mbRecording, Title: "Saved <recording>"}
	j.RecordingSearch = &flow.RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, ResultAt: at, Results: []flow.RecordingSearchResult{result}}
	layout := flow.ReleaseLayout{Release: mbRelease, Media: 1}
	millis := map[string]int64{}
	for n := 1; n <= 3; n++ {
		recording := mbRecording
		if n == 2 {
			recording = "88888888-8888-4888-8888-888888888888"
		}
		id := fmt.Sprintf("%08x-0000-4000-8000-000000000000", n)
		layout.Positions = append(layout.Positions, flow.LayoutPosition{Disc: 1, Track: n, Tracks: 3, ReleaseTrack: id, Recording: recording, Title: fmt.Sprintf("Position <%d>", n)})
		millis[id] = 1000
	}
	j.RecordingSearch.Selected = &flow.RecordingObservation{Source: j.Source, SourceHash: j.SourceHash, ListToken: j.RecordingSearch.ResultToken(), Result: result, At: at,
		Inspection: flow.RecordingInspection{Number: 1, Release: mbRelease, Status: "observed", AttemptedAt: at, Preview: &flow.RecordingReleaseObservation{Number: 1, Title: "Edition <X>", Layout: layout, At: at, Millis: millis}}}
	f.job = j
	f.db, err = sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Close() })
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(raw)); err != nil {
		t.Fatal(err)
	}
	f.handler, err = New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/login", "", "").Body.String()
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)
	if len(token) != 2 {
		t.Fatal("no login token")
	}
	if w := f.request("POST", "/login", url.Values{"csrf": {token[1]}, "password": {"synthetic-password-for-tests"}}.Encode(), ""); w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	return f
}

func (f *recordingIdentityWeb) request(method, path, body, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	for _, cookie := range f.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if fresh := w.Result().Cookies(); len(fresh) > 0 {
		f.cookies = fresh
	}
	return w
}

func (f *recordingIdentityWeb) form(t *testing.T) url.Values {
	t.Helper()
	w := f.request("GET", "/review?id=1", "", "")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	v := classicalApprovalForm(t, w.Body.String())
	v.Set("recording_identity_save", f.job.RecordingIdentityToken())
	v.Set("recording_identity_track", f.job.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack)
	v.Set("recording_identity_note", `Source <performance> matches synthetic session A, take 7, and exact booklet position.`)
	v.Set("recording_edition_reference", `Actual booklet <edition X>, pressing code X-1, pages 2-4.`)
	v.Set("recording_inventory_note", `Actual tray and booklet: one medium, three positions, no hidden programme; every position agrees. <inventory>`)

	v.Set("TITLE", "Manual <edit>")
	v.Set("note", "Ordinary <identity>")
	v.Set("identifier_note", "Pending <identifier>")
	v.Set("designation:COMMENT", "uncertain")
	return v
}

func TestRecordingIdentityProtectedForms(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(regexp.MustCompile(`(?s)<select[^>]*id="recording-identity-track".*?</select>`).FindString(page), "selected") || regexp.MustCompile(`id="recording-(identity|edition)-accept"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("initial occurrence or consent was selected")
	}
	v := f.form(t)
	clone := func() url.Values { copy, _ := url.ParseQuery(v.Encode()); return copy }
	before := f.job
	for _, trial := range []struct {
		key    string
		values []string
		status int
	}{
		{"csrf", []string{"forged"}, 403}, {"csrf", nil, 403},
		{"recording_identity_accept", []string{"wrong"}, 400}, {"recording_edition_accept", []string{"wrong"}, 400},
		{"recording_identity_note", []string{""}, 400}, {"recording_edition_reference", []string{""}, 400}, {"recording_inventory_note", []string{""}, 400},
		{"recording_identity_track", []string{""}, 400}, {"recording_identity_track", []string{f.job.RecordingObservation().Inspection.Preview.Layout.Positions[1].ReleaseTrack}, 400},
		{"recording_identity_track", []string{"Rejected <choice>"}, 400},
		{"recording_identity_note", []string{"Repeated <one>", "Repeated <two>"}, 400}, {"recording_inventory_note", []string{strings.Repeat("x", 2001)}, 400},
		{"revision", []string{"4"}, 400}, {"revision", []string{"5", "4"}, 400},
		{"recording_identity_save", []string{strings.Repeat("0", 64)}, 400}, {"recording_inspect", []string{"Mixed <action>"}, 400}, {"unknown", []string{"Unknown <field>"}, 400},
	} {
		t.Run(trial.key, func(t *testing.T) {
			bad := clone()
			bad[trial.key] = trial.values
			w := f.request("POST", "/review/recordings/identity", bad.Encode(), "")
			body := w.Body.String()
			if w.Code != trial.status {
				t.Fatal("unsafe form accepted", w.Code)
			}
			if trial.status == 400 {
				if !strings.Contains(body, "Source &lt;performance&gt;") && trial.key != "recording_identity_note" {
					t.Error("pending evidence was lost")
				}
				if !strings.Contains(body, "Pending &lt;identifier&gt;") {
					t.Error("unrelated pending choices lost")
				}
				if len(trial.values) > 1 || trial.key == "revision" || trial.key == "unknown" || trial.key == "recording_inspect" {
					if !strings.Contains(body, "Submitted tag choices") || strings.Contains(body, `value="uncertain" selected`) {
						t.Error("stale/repeated fields moved to controls")
					}
				}
				if trial.key == "recording_identity_track" && trial.values[0] == "Rejected <choice>" && !strings.Contains(body, "Rejected &lt;choice&gt;") {
					t.Error("invalid explicit choice was not retained")
				}
			}
			if strings.Contains(body, "Source <performance>") || strings.Contains(body, "Repeated <") || strings.Contains(body, "Unknown <field>") || regexp.MustCompile(`id="recording-(identity|edition)-accept"[^>]*\bchecked\b`).MatchString(body) {
				t.Error("unescaped values or restored consent")
			}
			got, _ := f.store.Get(1)
			if !reflect.DeepEqual(got, before) || f.provider.calls != 0 {
				t.Fatal("refusal changed job or called provider")
			}
		})
	}
	for _, query := range []string{"?id=1", "?bad=%zz"} {
		w := f.request("POST", "/review/recordings/identity"+query, v.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Source &lt;performance&gt;") || strings.Contains(w.Body.String(), `>Source &lt;performance&gt; matches synthetic session A, take 7, and exact booklet position.</textarea>`) {
			t.Fatal("query refusal lost readonly evidence", w.Code)
		}
		if query == "?bad=%zz" && strings.Contains(w.Body.String(), v.Get("csrf")) {
			t.Fatal("query refusal leaked token")
		}
	}
	for _, origin := range []string{"https://untrusted.invalid"} {
		if w := f.request("POST", "/review/recordings/identity", v.Encode(), origin); w.Code != 403 {
			t.Fatal("origin bypass", w.Code)
		}
	}
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("POST", "/review/recordings/identity", v.Encode(), ""); w.Code != 401 {
		t.Fatal("session bypass", w.Code)
	}
	f.cookies = cookies
	if w := f.request("POST", "/review/recordings/identity", v.Encode()+"&padding="+strings.Repeat("x", 330000), ""); w.Code != 400 || w.Body.String() != "Form is too large or invalid.\n" {
		t.Fatal("oversized request retention changed", w.Code)
	}
	w := f.request("POST", "/review/recordings/identity", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal("valid draft refused", w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	if j.RecordingIdentityDraft() == nil || j.Draft["TITLE"] != "Manual <edit>" || !reflect.DeepEqual(j.Proposed, before.Proposed) || j.Approved != nil || j.Release != nil || j.Pending != nil || f.provider.calls != 0 {
		t.Fatal("draft granted authority or lost edits")
	}
	body := w.Body.String()
	if !strings.Contains(body, "Both processing approval paths revalidate and promote a valid saved draft") || strings.Contains(body, "Both processing approval paths require explicit discard while a draft exists") {
		t.Fatal("saved draft notice does not describe approval and invalid-draft handling")
	}
	for _, text := range []string{"Source &lt;performance&gt;", "Actual booklet &lt;edition X&gt;", "&lt;inventory&gt;", "Pending &lt;identifier&gt;", "revalidates this exact draft"} {
		if !strings.Contains(body, text) {
			t.Fatal("saved or pending evidence missing", text)
		}
	}
	if regexp.MustCompile(`id="recording-identity-discard-accept"[^>]*\bchecked\b`).MatchString(body) {
		t.Fatal("discard preselected")
	}
	actual := classicalApprovalForm(t, body)

	actual.Set("complete", "yes")
	// Keep refusal and explicit-discard coverage with an actually stale draft.
	j.RecordingSearch.Selected.IdentityDraft.Binding.Observation = strings.Repeat("0", 64)
	raw, _ := json.Marshal(j)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/approve", "/review/initial"} {
		copy, _ := url.ParseQuery(actual.Encode())

		w := f.request("POST", path, copy.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "explicitly discard") {
			t.Fatal("draft did not block approval path", path, w.Code)
		}
	}
	actual.Set("recording_identity_discard", j.RecordingIdentityDiscardToken())

	w = f.request("POST", "/review/recordings/identity", actual.Encode(), "")
	if w.Code != 200 {
		t.Fatal("explicit discard refused", w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if j.RecordingIdentityDraft() != nil || f.provider.calls != 0 {
		t.Fatal("discard kept authority or sent request")
	}
	actual = classicalApprovalForm(t, w.Body.String())

	actual.Set("complete", "yes")
	if w := f.request("POST", "/approve", actual.Encode(), ""); w.Code != 303 {
		t.Fatal("no-draft prior manual flow changed", w.Code, w.Body.String())
	}
}

func TestRecordingIdentityUnsavedInputsAcrossActions(t *testing.T) {
	for _, action := range []string{"approval", "initial", "reselection", "lyrics", "source-bytes", "stale-inspection", "stale-tab"} {
		t.Run(action, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			v := f.form(t)
			v.Del("recording_identity_save")
			path := "/approve"
			switch action {
			case "initial":
				path = "/review/initial"
			case "reselection":
				path = "/review/recordings/select"
				v.Set("recording_pick", f.job.RecordingSearch.ResultToken()+":"+mbRecording)
			case "lyrics":
				path = "/review/lyrics"
			case "source-bytes":
				path = "/review/recordings/identity"
				v.Set("recording_identity_save", f.job.RecordingIdentityToken())
				if err := os.WriteFile(filepath.Join(f.store.InputPath, f.job.Source), []byte("unscanned synthetic bytes"), 0600); err != nil {
					t.Fatal(err)
				}
			case "stale-inspection":
				path = "/review/recordings/identity"
				v.Set("recording_identity_save", f.job.RecordingIdentityToken())
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.RecordingSearch.Selected.Inspection.Number',2,'$.RecordingSearch.Selected.Inspection.Status','incomplete') WHERE id=1"); err != nil {
					t.Fatal(err)
				}
			case "stale-tab":
				if err := f.store.Action(f.job.ID, f.job.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
			}
			w := f.request("POST", path, v.Encode(), "")
			body := w.Body.String()
			if action == "reselection" || action == "lyrics" {
				if w.Code != 200 {
					t.Fatal(w.Code)
				}
			} else if w.Code != 400 {
				t.Fatal(w.Code)
			}
			if !strings.Contains(body, "Source &lt;performance&gt;") || !strings.Contains(body, "&lt;inventory&gt;") {
				t.Fatal("other action lost unsaved identity evidence", body)
			}
			readonly := action != "approval" && action != "initial"
			if readonly {
				if strings.Contains(body, `>Source &lt;performance&gt; matches synthetic session A, take 7, and exact booklet position.</textarea>`) || !strings.Contains(body, "Submitted tag choices") {
					t.Fatal("stale choice attached to another inspection")
				}
			}
			j, _ := f.store.Get(1)
			if j.RecordingIdentityDraft() != nil || f.provider.calls != 0 {
				t.Fatal("another button consumed identity choices")
			}
		})
	}
}

func TestRecordingIdentityMalformedQueryAuthentication(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	v := f.form(t)
	csrf := v.Get("csrf")
	for _, token := range []string{"", "forged"} {
		v.Set("csrf", token)
		if w := f.request("POST", "/review/recordings/identity?bad=%zz&csrf="+csrf, v.Encode(), ""); w.Code != 403 {
			t.Fatal("query token bypassed body protection", w.Code)
		}
	}
	cookies := f.cookies
	f.cookies = nil
	v.Set("csrf", csrf)
	if w := f.request("POST", "/review/recordings/identity?bad=%zz", v.Encode(), ""); w.Code != 401 {
		t.Fatal("malformed query bypassed session", w.Code)
	}
	f.cookies = cookies
	before, _ := f.store.Get(1)
	for _, key := range []string{"id", "revision", "recording_identity_track"} {
		bad, _ := url.ParseQuery(v.Encode())
		bad.Set(key, "Rejected <value>")
		w := f.request("POST", "/review/recordings/identity?bad=%zz", bad.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Rejected &lt;value&gt;") || strings.Contains(w.Body.String(), csrf) {
			t.Fatal("malformed query lost bounded body or leaked token", key, w.Code)
		}
	}
	got, _ := f.store.Get(1)
	if !reflect.DeepEqual(before, got) || f.provider.calls != 0 {
		t.Fatal("query refusal changed state")
	}
}

func TestRecordingIdentityApprovalRetainsPending(t *testing.T) {
	assertInputs := func(t *testing.T, body string, submitted url.Values) {
		t.Helper()
		for _, key := range recordingIdentityOrdinaryFields[:4] {
			field := regexp.MustCompile(`(?s)<dt[^>]*>` + regexp.QuoteMeta(key) + `</dt>(.*?)(?:<dt|</dl>)`).FindStringSubmatch(body)
			if len(field) != 2 {
				t.Error("missing read-only identity field", key)
				continue
			}
			values := regexp.MustCompile(`(?s)<dd[^>]*>(.*?)</dd>`).FindAllStringSubmatch(field[1], -1)
			if len(values) != len(submitted[key]) {
				t.Error("lost repeated identity values", key)
				continue
			}
			for index, raw := range submitted[key] {
				want := raw
				if raw == "" {
					want = "Empty"
				}
				if html.UnescapeString(values[index][1]) != want {
					t.Error("identity value changed or moved to another field", key, index)
				}
				if raw != "" && !strings.Contains(values[index][1], html.EscapeString(raw)) {
					t.Error("identity value was not escaped", key, index)
				}
			}
		}
	}
	for _, trial := range []string{"current", "stale occurrence", "repeated", "no text", "empty text", "consents only", "stale review"} {
		t.Run(trial, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			v := f.form(t)
			v.Del("recording_identity_save")

			v.Set("complete", "yes")
			v.Set("recording_identity_note", "  Pending <performance> & \"quote\"\r\nExact second line  ")
			v.Set("recording_edition_reference", " Unsaved <edition> material ")
			v.Set("recording_inventory_note", "Unsaved <inventory> & exact positions")
			switch trial {
			case "stale occurrence":
				v.Set("recording_identity_track", "Older <occurrence>")
			case "repeated":
				for _, key := range recordingIdentityOrdinaryFields[:4] {
					v[key] = []string{v.Get(key), "", "Repeated <value> & \"quote\""}
				}
			case "no text", "empty text", "consents only":
				for _, key := range recordingIdentityOrdinaryFields[:4] {
					v.Del(key)
					if trial == "empty text" {
						v.Set(key, "")
					}
				}
				if trial != "consents only" {
				}
			case "stale review":
				v.Set("revision", "4")
			}
			before, err := f.store.Get(1)
			if err != nil {
				t.Fatal(err)
			}
			// Existing session, token and origin checks must still run first.
			cookies := f.cookies
			f.cookies = nil
			if w := f.request("POST", "/approve", v.Encode(), ""); w.Code != 401 {
				t.Fatal("approval session check changed", w.Code)
			}
			f.cookies = cookies
			bad, _ := url.ParseQuery(v.Encode())
			bad.Set("csrf", "forged")
			if w := f.request("POST", "/approve", bad.Encode(), ""); w.Code != 403 {
				t.Fatal("approval token check changed", w.Code)
			}
			if w := f.request("POST", "/approve", v.Encode(), "https://untrusted.invalid"); w.Code != 403 {
				t.Fatal("approval origin check changed", w.Code)
			}
			if got, _ := f.store.Get(1); !reflect.DeepEqual(got, before) {
				t.Fatal("unauthorized approval changed state")
			}
			path := "/approve"
			if trial == "current" {
				path = "/approve/next"
			}
			w := f.request("POST", path, v.Encode(), "")
			body := w.Body.String()
			if trial == "current" && !strings.Contains(body, "Continue after approval") {
				t.Fatal("pending identity inputs lost the requested continuation")
			}
			got, err := f.store.Get(1)
			if err != nil {
				t.Fatal(err)
			}
			if trial == "stale review" {
				if w.Code != 400 || !reflect.DeepEqual(got, before) || strings.Contains(body, "Processing approval succeeded") {
					t.Fatal("failed approval behavior changed", w.Code)
				}
				assertInputs(t, body, v)
			} else {
				if got.State != "queued" || got.Approved == nil || got.ApprovedSourceHash != before.SourceHash || got.Revision != before.Revision+1 || got.Approved.Value("TITLE") != "Manual <edit>" || got.ApprovalNote != v.Get("note") {
					t.Fatal("successful approval lost its existing queue/state effects", w.Code)
				}
				if !reflect.DeepEqual(got.Proposed, before.Proposed) || !reflect.DeepEqual(got.Owned, before.Owned) || got.Release != nil || got.Title != nil || got.ITunesArtist != nil || got.RecordingIdentityDraft() != nil || got.RecordingSearch != nil {
					t.Fatal("pending controls invented identity or changed unrelated state")
				}
				if trial == "no text" || trial == "empty text" || trial == "consents only" {
					location, err := w.Result().Location()
					notice := fmt.Sprintf("Approved and queued track %d.", before.ID)
					if w.Code != 303 || err != nil || location.Path != "/jobs" || location.Fragment != fmt.Sprintf("job-%d", before.ID) || location.Query().Get("around") != strconv.FormatInt(before.ID, 10) || location.Query().Get("notice") != notice {
						t.Fatal("missing successful approval redirect", w.Code, location)
					}
					jobs := f.request("GET", location.RequestURI(), "", "")
					if jobs.Code != 200 || strings.Count(jobs.Body.String(), notice) != 1 || !strings.Contains(jobs.Body.String(), `role="status">`+notice) {
						t.Fatal("missing approval notice at the track row", jobs.Code)
					}
				} else {
					if w.Code != 200 || !strings.Contains(body, "Processing approval succeeded") || !strings.Contains(body, "queued") || !strings.Contains(body, "not saved") || (trial != "current" && !strings.Contains(body, fmt.Sprintf(`href="/jobs?around=%d#job-%d"`, before.ID, before.ID))) || strings.Contains(body, "Action not completed") {
						t.Error("successful approval lost pending inputs or gave a false failure response", w.Code)
					}
					assertInputs(t, body, v)
					if !strings.Contains(body, `href="#main"`) || !strings.Contains(body, `aria-label="Main"`) || !strings.Contains(body, `<main id="main"`) {
						t.Error("approval receipt lost navigation or its main landmark")
					}
					if strings.Contains(body, "<form") || strings.Contains(body, "<input") || strings.Contains(body, "<textarea") || strings.Contains(body, "<select") || strings.Contains(body, v.Get("csrf")) {
						t.Error("successful retention restored editable controls, consent or request token")
					}
				}
			}
			if f.provider.calls != 0 {
				t.Fatal("approval retention called a provider")
			}
		})
	}
}
