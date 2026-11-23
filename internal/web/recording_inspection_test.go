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
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestRecordingInspectionProtectedOrdinaryForms(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprint("different=", different), func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input")
			if err := os.Mkdir(input, 0700); err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(input, "Synthetic.flac")
			if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", src).CombinedOutput(); err != nil {
				t.Fatal(string(b), err)
			}
			tags := map[string][]string{"TITLE": {"Imported"}, "ARTIST": {"甲"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"}, "COMMENT": {"<unverified>"}}
			if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err = s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j, _ := s.Get(1)
			if different {
				if err = s.Approve(j.ID, j.Revision, j.Proposed, "Earlier manual identity", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal(err)
				}
				tags["TITLE"] = []string{"New synthetic source"}
				if err = taglib.WriteTags(src, tags, taglib.Clear); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
				if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Explicit different recording"); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
			}
			sourceBytes, _ := os.ReadFile(src)
			before := j
			outputBytes := map[string][]byte{}
			for _, owned := range j.Owned {
				p := filepath.Join(s.OutputPath, owned.Path)
				b, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				outputBytes[p] = b
			}
			var searches, inspections, searchMode, releaseMode atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/ws/2/recording/" {
					searches.Add(1)
					switch searchMode.Load() {
					case 1:
						fmt.Fprint(w, `{"count":0,"offset":0,"recordings":[]}`)
					case 2:
						w.WriteHeader(403)
					default:
						fmt.Fprintf(w, `{"count":2,"offset":0,"recordings":[{"id":"%s","title":"Saved <recording>","artist-credit":[{"name":"Saved <credit>"}]},{"id":"88888888-8888-4888-8888-888888888888","title":"Other recording"}]}`, mbRecording)
					}
					return
				}
				inspections.Add(1)
				if r.URL.Path != "/ws/2/release/"+mbRelease || r.URL.Query().Get("fmt") != "json" || r.URL.Query().Get("inc") != "recordings artist-credits" {
					t.Error("unexpected inspection address", r.URL)
				}
				if releaseMode.Load() == 1 {
					w.WriteHeader(403)
					return
				}
				fmt.Fprintf(w, `{"id":"%s","title":"Observed <release>","media":[{"position":1,"track-count":3,"track-offset":0,"tracks":[{"id":"11111111-0000-4000-8000-000000000000","position":1,"title":"First <position>","length":0,"recording":{"id":"%s","title":"Recording"}},{"id":"22222222-0000-4000-8000-000000000000","position":2,"title":"Another position","recording":{"id":"88888888-8888-4888-8888-888888888888","title":"Other"}},{"id":"33333333-0000-4000-8000-000000000000","position":3,"title":"Repeated recording position","recording":{"id":"%s","title":"Recording"}}]},{"position":2,"track-count":1,"track-offset":0,"tracks":[{"id":"44444444-0000-4000-8000-000000000000","position":1,"title":"Second disc repeated recording","recording":{"id":"%s","title":"Recording"}}]}]}`, mbRelease, mbRecording, mbRecording, mbRecording)
			}))
			defer provider.Close()
			s.MusicBrainz.Base = provider.URL
			if _, err = s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
				t.Fatal(err)
			}
			j, _ = s.Get(1)
			handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
			}
			var cookies []*http.Cookie
			request := func(method, path string, values url.Values, origin string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if origin != "" {
					r.Header.Set("Origin", origin)
				}
				for _, c := range cookies {
					r.AddCookie(c)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				cookies = append(cookies, w.Result().Cookies()...)
				return w
			}
			for _, path := range []string{"/review/recordings/select", "/review/recordings/release"} {
				if w := request("POST", path, nil, ""); w.Code != 401 {
					t.Fatal("unprotected observation action", path, w.Code)
				}
			}
			csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			page := request("GET", "/login", nil, "").Body.String()
			if w := request("POST", "/login", url.Values{"csrf": {csrf.FindStringSubmatch(page)[1]}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			page = request("GET", "/review?id=1", nil, "").Body.String()
			form := classicalApprovalForm(t, page)
			form.Set("recording_pick", j.RecordingSearch.ResultToken()+":"+mbRecording)
			form.Set("TITLE", "Manual <edit>")
			form.Set("note", "Unsaved <identity>")
			form.Set("profile", "1")
			form.Set("designation:COMMENT", "uncertain")
			form.Set("identifier_note", "Unsaved <identifier>")
			form.Set("instrumental_note", "Unsaved <instrumental>")
			form.Set("relationship_note", "Unsaved <relationship>")
			form.Set("classification_result", "Uncertain")
			form.Set("classification_reference", "Unsaved <reference>")
			form.Set("classification_note", "Unsaved <reason>")
			clone := func() url.Values { v, _ := url.ParseQuery(form.Encode()); return v }
			for _, trial := range []struct {
				key   string
				value []string
			}{
				{"recording_pick", []string{strings.Repeat("0", 64) + ":" + mbRecording}}, {"recording_pick", []string{j.RecordingSearch.ResultToken() + ":" + mbRelease}},
				{"recording_pick", []string{form.Get("recording_pick"), "Forged <selection>"}}, {"revision", []string{"0"}}, {"revision", []string{strconv.Itoa(j.Revision), "0"}},
				{"TITLE", []string{"first", "Forged <title>"}}, {"recording_title", []string{"Forged <provider text>"}}, {"recording_inspect", []string{"Mixed <action>"}}, {"profile", []string{"1", "2"}},
			} {
				v := clone()
				v[trial.key] = trial.value
				w := request("POST", "/review/recordings/select", v, "")
				if w.Code != 400 || inspections.Load() != 0 {
					t.Fatal("forged or repeated selection accepted", trial.key, w.Code)
				}
				if strings.Contains(w.Body.String(), "Forged <") || strings.Contains(w.Body.String(), "Mixed <") {
					t.Fatal("rejected values were not escaped")
				}
				if (trial.key == "recording_title" || len(trial.value) > 1) && !strings.Contains(w.Body.String(), "Submitted tag choices") {
					t.Fatal("rejected fields not retained read-only", trial.key)
				}
				got, _ := s.Get(1)
				if !reflect.DeepEqual(got, j) {
					t.Fatal("rejected selection changed state")
				}
			}
			for _, invalid := range []struct {
				id     string
				status int
			}{{"invalid <track>", 400}, {"999999", 404}} {
				v := clone()
				v.Set("id", invalid.id)
				w := request("POST", "/review/recordings/select", v, "")
				if w.Code != invalid.status || !strings.Contains(w.Body.String(), "Unsaved &lt;identifier&gt;") || strings.Contains(w.Body.String(), "invalid <track>") || inspections.Load() != 0 {
					t.Fatal("unreadable track lost rejected inputs or ran inspection", w.Code)
				}
			}
			for _, path := range []string{"/review/recordings/select?id=1", "/review/recordings/select?bad=%zz"} {
				if w := request("POST", path, clone(), ""); w.Code != 400 || inspections.Load() != 0 {
					t.Fatal("mixed selection request accepted", w.Code)
				}
			}
			for _, path := range []string{"/review/recordings/select", "/review/recordings/release"} {
				v := clone()
				v.Set("csrf", "forged")
				if w := request("POST", path, v, ""); w.Code != 403 {
					t.Fatal("request token protection", w.Code)
				}
				if w := request("POST", path, clone(), "https://untrusted.invalid"); w.Code != 403 {
					t.Fatal("origin protection", w.Code)
				}
			}
			selected := request("POST", "/review/recordings/select", clone(), "")
			if selected.Code != 200 || inspections.Load() != 0 {
				t.Fatal("selection queried or failed", selected.Code, selected.Body.String())
			}
			j, _ = s.Get(1)
			if j.RecordingObservation() == nil || j.RecordingObservation().Result.Title != "Saved <recording>" || j.RecordingObservation().Inspection.Number != 0 || j.Draft["TITLE"] != "Manual <edit>" {
				t.Fatal("selection trusted submitted provider text or failed to save core edits")
			}
			form = classicalApprovalForm(t, selected.Body.String())
			form.Set("recording_inspect", j.RecordingObservation().RequestToken())
			form.Set("recording_release", strings.ToUpper(mbRelease))
			for _, trial := range []struct {
				key   string
				value []string
			}{
				{"recording_release", nil}, {"recording_release", []string{""}}, {"recording_release", []string{"https://musicbrainz.org/release/" + mbRelease + "<bad>"}},
				{"recording_release", []string{mbRelease, mbRelease}}, {"recording_release", []string{" " + mbRelease}}, {"recording_inspect", []string{strings.Repeat("0", 64)}},
				{"recording_inspect", []string{form.Get("recording_inspect"), "Forged <request>"}}, {"recording_pick", []string{j.RecordingSearch.ResultToken() + ":" + mbRecording}},
			} {
				v := clone()
				v[trial.key] = trial.value
				w := request("POST", "/review/recordings/release", v, "")
				if w.Code != 400 || inspections.Load() != 0 {
					t.Fatal("invalid inspection reached provider", trial.key, w.Code)
				}
				if trial.key == "recording_release" && !strings.Contains(w.Body.String(), `href="#recording-release"`) {
					t.Fatal("release refusal has no field link")
				}
				if strings.Contains(w.Body.String(), "<bad>") || strings.Contains(w.Body.String(), "Forged <") {
					t.Fatal("unescaped release refusal")
				}
				got, _ := s.Get(1)
				if !reflect.DeepEqual(got, j) {
					t.Fatal("refused inspection changed state")
				}
			}
			for _, query := range []string{"?id=1", "?bad=%zz", "?;"} {
				if w := request("POST", "/review/recordings/release"+query, clone(), ""); w.Code != 400 || inspections.Load() != 0 {
					t.Fatal("mixed inspection request accepted", w.Code)
				}
			}
			result := request("POST", "/review/recordings/release", clone(), "")
			body := result.Body.String()
			if result.Code != 200 || inspections.Load() != 1 {
				t.Fatal("inspection failed", result.Code, body)
			}
			for _, text := range []string{"Observed &lt;release&gt;", "First &lt;position&gt;", "Repeated recording position", "3 positions reference the selected recording", "Second disc repeated recording", "Disc 2, track 1/1", `role="region" aria-labelledby="recording-layout-title" tabindex="0"`} {
				if !strings.Contains(body, text) {
					t.Fatal("incomplete or unsafe layout display", text)
				}
			}
			for _, row := range []struct{ id, duration string }{
				{"11111111-0000-4000-8000-000000000000", ">0 milliseconds</td>"},
				{"33333333-0000-4000-8000-000000000000", ">Unknown</td>"},
			} {
				start := strings.Index(body, `<td class="path">`+row.id+`</td>`)
				if start < 0 {
					t.Fatal("release track missing", row.id)
				}
				end := strings.Index(body[start:], "</tr>")
				if end < 0 || !strings.Contains(body[start:start+end], row.duration) {
					t.Fatal("supplied and absent durations were not distinguished", row.id)
				}
			}
			for _, option := range []struct{ id, duration string }{
				{"11111111-0000-4000-8000-000000000000", "; 0 milliseconds</option>"},
				{"33333333-0000-4000-8000-000000000000", "; unknown duration</option>"},
			} {
				start := strings.Index(body, `<option value="`+option.id+`"`)
				if start < 0 {
					t.Fatal("identity position missing", option.id)
				}
				end := strings.Index(body[start:], "</option>")
				if end < 0 || !strings.Contains(body[start:start+end+len("</option>")], option.duration) {
					t.Fatal("identity position duration was not distinguished", option.id)
				}
			}
			if strings.Count(body, "References selected recording</strong>") != 3 {
				t.Fatal("did not highlight every matching position")
			}
			for _, text := range []string{`value="uncertain" selected`, "Unsaved &lt;identifier&gt;", "Unsaved &lt;instrumental&gt;", "Unsaved &lt;relationship&gt;", "Unsaved &lt;reason&gt;"} {
				if !strings.Contains(body, text) {
					t.Fatal("pending input lost", text)
				}
			}
			form = classicalApprovalForm(t, body)
			j, _ = s.Get(1)
			old := j.RecordingObservation().Inspection.Preview
			form.Set("recording_inspect", j.RecordingObservation().RequestToken())
			form.Set("recording_release", mbRelease)
			oldRequest := form.Get("recording_inspect")
			releaseMode.Store(1)
			result = request("POST", "/review/recordings/release", clone(), "")
			body = result.Body.String()
			if result.Code != 400 || inspections.Load() != 2 || !strings.Contains(body, "Retained earlier observation, not a fresh result") || !strings.Contains(body, "Inspection failed") || !strings.Contains(body, "Observed &lt;release&gt;") {
				t.Fatal("failure lost old observation or claimed freshness", result.Code)
			}
			j, _ = s.Get(1)
			if !reflect.DeepEqual(j.RecordingObservation().Inspection.Preview, old) {
				t.Fatal("failed attempt replaced observation")
			}
			stale := clone()
			stale.Set("revision", strconv.Itoa(j.Revision))
			stale.Set("recording_inspect", oldRequest)
			if w := request("POST", "/review/recordings/release", stale, ""); w.Code != 400 || inspections.Load() != 2 {
				t.Fatal("old same-state attempt token accepted")
			}
			for _, mode := range []int32{1, 2} {
				searchMode.Store(mode)
				if _, err = s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
				body = request("GET", "/review?id=1", nil, "").Body.String()
				if !strings.Contains(body, "Retained older results, not results of this attempt") || !strings.Contains(body, "Observed &lt;release&gt;") || j.RecordingObservation() == nil {
					t.Fatal("retained search result or selected observation disappeared")
				}
			}
			form = classicalApprovalForm(t, body)
			form.Set("recording_pick", j.RecordingSearch.ResultToken()+":88888888-8888-4888-8888-888888888888")
			selected = request("POST", "/review/recordings/select", clone(), "")
			if selected.Code != 200 || inspections.Load() != 2 {
				t.Fatal("retained list was not selectable without a request", selected.Code)
			}
			j, _ = s.Get(1)
			if j.RecordingObservation().Inspection.Preview != nil || j.RecordingObservation().Inspection.Number != 0 {
				t.Fatal("reselection retained another recording's layout")
			}
			if !different {
				actual := classicalApprovalForm(t, selected.Body.String())
				actual.Set("initial_accept", "yes")
				actual.Set("complete", "yes")
				if w := request("POST", "/review/initial", actual, ""); w.Code != 200 {
					t.Fatal("new release input broke ordinary initial-review saving", w.Code, w.Body.String())
				}
				j, _ = s.Get(1)
				if j.InitialReview == nil {
					t.Fatal("complete review not saved separately")
				}
			}
			if !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.Approved, before.Approved) || !reflect.DeepEqual(j.FieldSources, before.FieldSources) || !reflect.DeepEqual(j.Owned, before.Owned) || j.MusicBrainz != nil || j.DraftTitle != nil || j.DraftITunesArtist != nil || j.DraftRelationships != nil || j.Release != nil || j.State != "review" || j.Pending != nil {
				t.Fatal("observation granted authority or changed metadata")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("observation queued publication", err)
			}
			if b, _ := os.ReadFile(src); !reflect.DeepEqual(b, sourceBytes) {
				t.Fatal("source changed")
			}
			for p, before := range outputBytes {
				if got, _ := os.ReadFile(p); !reflect.DeepEqual(got, before) {
					t.Fatal("old output changed")
				}
			}
			staleForm := classicalApprovalForm(t, selected.Body.String())
			staleForm.Set("recording_inspect", j.RecordingObservation().RequestToken())
			staleForm.Set("recording_release", "Rejected <release>")
			if err = s.Action(j.ID, j.Revision, "skip"); err != nil {
				t.Fatal(err)
			}
			if w := request("POST", "/review/recordings/release", staleForm, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Rejected &lt;release&gt;") || strings.Contains(w.Body.String(), `id="recording-inspect-button"`) {
				t.Fatal("stale tab lost rejected text or offered unsafe inspection", w.Code)
			}
			j, _ = s.Get(1)
			if j.RecordingSearch != nil || inspections.Load() != 2 {
				t.Fatal("Skip did not clear observation or stale form sent request")
			}
		})
	}
}

// Refusal regressions seed only synthetic saved evidence. Any outbound request
// fails in memory, so these checks need neither media tools nor a provider.
type recordingRefusalTransport struct{ calls int }

func (p *recordingRefusalTransport) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls++
	return nil, fmt.Errorf("unexpected provider request during refusal")
}

func TestRecordingInspectionRefusals(t *testing.T) {
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	provider := &recordingRefusalTransport{}
	previousTransport := http.DefaultTransport
	http.DefaultTransport = provider
	defer func() { http.DefaultTransport = previousTransport }()
	source := []byte("synthetic source, not media")
	j := flow.Job{ID: 1, Revision: 5, Source: "Synthetic.flac", SourceHash: fmt.Sprintf("%x", sha256.Sum256(source)), State: "review",
		Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Imported"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"}}}}
	if err := os.WriteFile(filepath.Join(input, j.Source), source, 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	result := flow.RecordingSearchResult{ID: mbRecording, Title: "Saved recording"}
	j.RecordingSearch = &flow.RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, ResultAt: at, Results: []flow.RecordingSearchResult{result}}
	j.RecordingSearch.Selected = &flow.RecordingObservation{Source: j.Source, SourceHash: j.SourceHash, ListToken: j.RecordingSearch.ResultToken(), Result: result, At: at,
		Inspection: flow.RecordingInspection{Number: 1, Release: mbRelease, Status: "observed", AttemptedAt: at,
			Preview: &flow.RecordingReleaseObservation{Number: 1, Title: "Saved release", At: at, Layout: flow.ReleaseLayout{Release: mbRelease}}}}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(raw)); err != nil {
		t.Fatal(err)
	}
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if fresh := w.Result().Cookies(); len(fresh) > 0 {
			cookies = fresh
		}
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", "", "").Body.String()
	login := url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "password": {"synthetic-password-for-tests"}}
	if w := request("POST", "/login", login.Encode(), ""); w.Code != 303 {
		t.Fatal("login failed", w.Code)
	}
	page = request("GET", "/review?id=1", "", "").Body.String()
	form := classicalApprovalForm(t, page)
	form.Del("accept") // Deliberately reject approval without saving any edit.
	csrf := form.Get("csrf")
	clone := func() url.Values { v, _ := url.ParseQuery(form.Encode()); return v }
	assertUnchanged := func(t *testing.T) {
		t.Helper()
		got, err := s.Get(j.ID)
		if err != nil || !reflect.DeepEqual(got, j) || provider.calls != 0 {
			t.Fatal("refusal changed state or called a provider", err, provider.calls)
		}
	}
	t.Run("approval", func(t *testing.T) {
		for _, trial := range []struct {
			name                string
			releases, revisions []string
			editable            bool
		}{
			{"unsaved", []string{"88888888-8888-4888-8888-888888888888"}, []string{"5"}, true},
			{"invalid exact text", []string{`  Unsaved <release> & "quoted"  `}, []string{"5"}, true},
			{"empty", []string{""}, []string{"5"}, true},
			{"stale", []string{"Stale <release>"}, []string{"4"}, false},
			{"repeated revision", []string{"Stale <release>"}, []string{"5", "4"}, false},
			{"repeated release", []string{"First <release>", "Second <release>"}, []string{"5"}, false},
		} {
			t.Run(trial.name, func(t *testing.T) {
				v := clone()
				v["recording_release"], v["revision"] = trial.releases, trial.revisions
				w := request("POST", "/approve", v.Encode(), "")
				body := w.Body.String()
				if w.Code != 400 || !strings.Contains(body, "Confirm the identity, original credits and output profile") {
					t.Fatal("approval did not reach deliberate rejection", w.Code, regexp.MustCompile(`(?s)<div[^>]*role="alert".*?</div>`).FindString(body))
				}
				input := regexp.MustCompile(`<input[^>]*id="recording-release"[^>]*>`).FindString(body)
				want := mbRelease
				if trial.editable {
					want = trial.releases[0]
				}
				if !strings.Contains(input, `value="`+html.EscapeString(want)+`"`) {
					t.Errorf("release input did not retain the correct exact value: %s", input)
				}
				if !trial.editable {
					panel := regexp.MustCompile(`(?s)<section[^>]*aria-labelledby="submitted-tag-inputs".*?</section>`).FindString(body)
					for _, release := range trial.releases {
						if !strings.Contains(panel, html.EscapeString(release)) {
							t.Error("stale or repeated release was not retained read-only")
						}
					}
				}
				if strings.Contains(body, "<release>") {
					t.Error("release text was not escaped")
				}
				assertUnchanged(t)
			})
		}
	})
	t.Run("malformed query", func(t *testing.T) {
		for _, path := range []string{"/review/recordings/select", "/review/recordings/release"} {
			t.Run(path, func(t *testing.T) {
				v := clone()
				v.Set("recording_release", `Unsaved <release> & "quoted"`)
				v.Set("note", "Unsaved <identity>")
				v.Set("recording_pick", j.RecordingSearch.ResultToken()+":"+mbRecording)
				if strings.HasSuffix(path, "/release") {
					v.Del("recording_pick")
					v.Set("recording_inspect", j.RecordingObservation().RequestToken())
				}
				for _, query := range []string{"?bad=%zz", "?;"} {
					w := request("POST", path+query, v.Encode(), "")
					body := w.Body.String()
					if w.Code != 400 || !strings.Contains(body, "Recording observation refused") || !strings.Contains(body, html.EscapeString(v.Get("recording_release"))) || !strings.Contains(body, "Unsaved &lt;identity&gt;") {
						t.Error("malformed query lost bounded escaped body fields", query, w.Code)
					}
					if strings.Contains(body, csrf) || strings.Contains(body, "<form") || strings.Contains(body, "<release>") {
						t.Error("refusal leaked a token, offered controls or failed escaping")
					}
					assertUnchanged(t)
				}
				// A query token must never replace a missing or invalid body token.
				for _, bodyToken := range []string{"", "forged-token"} {
					bad := clone()
					bad.Set("csrf", bodyToken)
					w := request("POST", path+"?bad=%zz&csrf="+csrf, bad.Encode(), "")
					if w.Code != 403 || strings.Contains(w.Body.String(), "Recording observation refused") {
						t.Error("malformed query bypassed body token check", w.Code)
					}
				}
				savedCookies := cookies
				cookies = nil
				w := request("POST", path+"?bad=%zz", v.Encode(), "")
				cookies = savedCookies
				if w.Code != 401 {
					t.Error("malformed query bypassed authentication", w.Code)
				}
				w = request("POST", path+"?bad=%zz", v.Encode(), "https://untrusted.invalid")
				if w.Code != 403 || strings.Contains(w.Body.String(), "Unsaved") {
					t.Error("origin check did not run first", w.Code)
				}
				for _, trial := range []struct{ path, body string }{
					{path + "?bad=%zz", v.Encode() + "&broken=%zz"},
					{path, v.Encode() + "&broken=%zz"},
					{path + "?bad=%zz", v.Encode() + "&padding=" + strings.Repeat("x", 330000)},
					{path, v.Encode() + "&padding=" + strings.Repeat("x", 330000)},
					{"/review/recordings?bad=%zz", v.Encode()},
				} {
					w := request("POST", trial.path, trial.body, "")
					if w.Code != 400 || w.Body.String() != "Form is too large or invalid.\n" {
						t.Error("unrelated malformed or oversized refusal changed", trial.path, w.Code)
					}
				}
				assertUnchanged(t)
			})
		}
	})
}
