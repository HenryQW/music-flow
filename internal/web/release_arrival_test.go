package web

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func saveArrivalWebJob(t *testing.T, f *recordingIdentityWeb, j flow.Job, insert bool) {
	t.Helper()
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	query, args := "UPDATE jobs SET body=? WHERE id=?", []any{string(body), j.ID}
	if insert {
		query, args = "INSERT INTO jobs(id,source,body) VALUES(?,?,?)", []any{j.ID, j.Source, string(body)}
	}
	if _, err = f.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseArrivalProtectedReadOnlyPage(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	// Promote a valid draft through real protected approval. The older fixture's
	// zero selection revision cannot supply valid accepted evidence.
	f.job.RecordingSearch.Selected.Revision = f.job.Revision
	saveArrivalWebJob(t, f, f.job, false)
	w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), "")
	if w.Code != 200 {
		t.Fatal("identity draft", w.Code, w.Body.String())
	}
	v := classicalApprovalForm(t, w.Body.String())
	v.Set("complete", "yes")
	v.Set("accept", "yes")
	if w = f.request("POST", "/approve", v.Encode(), ""); w.Code != 303 {
		t.Fatal("identity approval", w.Code, w.Body.String())
	}
	peer, err := f.store.Get(1)
	if err != nil || peer.AcceptedRecordingIdentity == nil || peer.Approved == nil {
		t.Fatal("missing accepted evidence", err)
	}
	peer.Release = &flow.Membership{ID: 7, Note: "Separate exact release membership"}
	saveArrivalWebJob(t, f, peer, false)
	p := peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[1]
	arrival := flow.Job{ID: 2, Revision: 1, State: "review", Source: "Arrival <script>.flac", SourceHash: "saved-arrival-hash", Duration: 1,
		Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Arrival <title>"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"2/3"}, "MUSICBRAINZ_ALBUMID": {mbRelease}, "MUSICBRAINZ_RELEASETRACKID": {p.ReleaseTrack}, "MUSICBRAINZ_TRACKID": {p.Recording}}}}
	saveArrivalWebJob(t, f, arrival, true)
	// Bytes deliberately differ from saved observations. GET must not read
	// them, approve them, or repair any saved source evidence.
	if err := os.WriteFile(filepath.Join(f.store.InputPath, arrival.Source), []byte("unscanned synthetic bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	files := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, root := range []string{f.store.InputPath, filepath.Join(filepath.Dir(f.store.InputPath), "output")} {
			if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return nil
				}
				b, err := os.ReadFile(path)
				out[path] = string(b)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	state := func() []string {
		t.Helper()
		var jobs, history, releases string
		for query, dest := range map[string]*string{
			"SELECT json_group_array(json_array(id,source,body)) FROM jobs":                                            &jobs,
			"SELECT json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)) FROM history": &history,
			"SELECT json_group_array(id) FROM releases":                                                                &releases,
		} {
			if err := f.db.QueryRow(query).Scan(dest); err != nil {
				t.Fatal(err)
			}
		}
		return []string{jobs, history, releases}
	}
	before, original := state(), files()
	path := "/release?track=1&track=2"
	cookies := f.cookies
	f.cookies = nil
	if w = f.request("GET", path, "", ""); w.Code != 303 || strings.Contains(w.Body.String(), "Saved arrival observations") {
		t.Fatal("comparison lacked authentication", w.Code)
	}
	f.cookies = cookies
	for _, path := range []string{"/releases", "/release?track=1", "/release"} {
		w = f.request("GET", path, "", "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "Saved arrival observations:") {
			t.Fatal("evidence before explicit arrival choice", path, w.Code)
		}
	}
	w = f.request("GET", path, "", "")
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatal(w.Code, body)
	}
	for _, want := range []string{"Arrival &lt;script&gt;.flac", "Saved arrival observations:", "1 eligible approved member(s)", "Imported release identifier", "Imported disc and total", "Imported track and total", "Imported release-track identifier", "Imported recording identifier", "Measured length at imported position", "Position occupied by another member", "read-only comparison uses saved observations", "does not verify current bytes", "no processing consent", "role=\"region\" tabindex=\"0\"", "scope=\"row\""} {
		if !strings.Contains(body, want) {
			t.Fatal("missing evidence or safeguard", want)
		}
	}
	if strings.Count(body, "<td>Agrees</td>") != 7 || strings.Contains(body, "Arrival <script>") || regexp.MustCompile(`<input[^>]*\schecked(?:\s|>)`).MatchString(body) {
		t.Fatal("invalid agreement, escaping or new consent")
	}
	unchanged := func() {
		t.Helper()
		if !reflect.DeepEqual(before, state()) || !reflect.DeepEqual(original, files()) || f.provider.calls != 0 {
			t.Fatal("GET/refusal changed jobs, revisions, History, queue, files or contacted provider")
		}
	}
	unchanged()
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if len(token) != 2 {
		t.Fatal("missing existing association request token")
	}
	form := url.Values{"csrf": {token[1]}, "track": {"1", "2"}, "seen": {fmt.Sprintf("1:%d", peer.Revision), "2:1"}, "note": {"Independent <membership> evidence"}, "accept": {"yes"}}
	for _, trial := range []string{"token", "origin", "consent", "identity", "stale"} {
		v, _ := url.ParseQuery(form.Encode())
		origin, code := "", 400
		switch trial {
		case "token":
			v.Set("csrf", "forged")
			code = 403
		case "origin":
			origin, code = "https://untrusted.invalid", 403
		case "consent":
			v.Del("accept")
		case "identity": // All-agree rows cannot supply identity consent.
		case "stale":
			v.Set("identity", "yes")
			v["seen"] = []string{"1:0", "2:1"}
		}
		w = f.request("POST", "/release", v.Encode(), origin)
		if w.Code != code {
			t.Fatal("existing Join refusal changed", trial, w.Code, w.Body.String())
		}
		if code == 400 && (!strings.Contains(w.Body.String(), "Independent &lt;membership&gt; evidence") || !strings.Contains(w.Body.String(), "Saved arrival observations:")) {
			t.Fatal("rejection hid escaped evidence or comparison")
		}
		unchanged()
	}
	arrival.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{`<script>alert("identifier")</script>`}
	saveArrivalWebJob(t, f, arrival, false)
	body = f.request("GET", path, "", "").Body.String()
	if !strings.Contains(body, "&lt;script&gt;alert") || strings.Contains(body, `<script>alert`) || !strings.Contains(body, "<td>Unknown</td>") {
		t.Fatal("untrusted identifier gained markup or agreement")
	}
	queued := peer
	queued.ID, queued.Source, queued.Release = 3, "queued.flac", nil
	saveArrivalWebJob(t, f, queued, true)
	body = f.request("GET", path+"&track=3", "", "").Body.String()
	if !strings.Contains(body, "queued, processing or pending publication work") || !strings.Contains(body, "Saved arrival observations:") || strings.Contains(body, `id="release-button"`) {
		t.Fatal("comparison hid an existing blocker")
	}
}
