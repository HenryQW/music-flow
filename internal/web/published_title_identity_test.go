package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

type titleIdentityWebTransport func(*http.Request) (*http.Response, error)

func (f titleIdentityWebTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublishedTitleIdentityDisplayAndConsent(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.RecordingSearch.Selected.Revision = 1
	body, _ := json.Marshal(f.job)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	v := f.form(t)
	if w := f.request("POST", "/review/recordings/identity", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	if err := f.store.Approve(j.ID, j.Revision, flow.Metadata{Tags: j.Proposed.Tags}, "Independent processing approval", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	// Saved-state form fixture only. Flow regressions publish synthetic audio.
	output := []byte("synthetic owned output")
	path := "library/Synthetic.m4a"
	if err := os.MkdirAll(filepath.Join(f.store.OutputPath, "library"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.store.OutputPath, path), output, 0600); err != nil {
		t.Fatal(err)
	}
	j.State, j.Owned = "published", []flow.OwnedFile{{Path: path, Hash: fmt.Sprintf("%x", sha256.Sum256(output))}}
	body, _ = json.Marshal(j)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/refresh?id=1", "", "")
	text := page.Body.String()
	if page.Code != 200 || !strings.Contains(text, `value="Title priority"`) || strings.Contains(text, `value="MusicBrainz"`) || j.Title != nil {
		t.Fatal("identity supplied named-title authority or hid scoped lookup permission")
	}
	for _, want := range []string{"lookup only", "no original-title evidence or consent", html.EscapeString(v.Get("recording_identity_note")), "Separate edition and inventory consent"} {
		if !strings.Contains(text, want) {
			t.Fatal("missing accessible permission boundary", want)
		}
	}
	calls := 0
	prior := http.DefaultTransport
	defer func() { http.DefaultTransport = prior }()
	http.DefaultTransport = titleIdentityWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/ws/2/release/"+mbRelease || r.URL.Query().Get("inc") != "recordings artist-credits" {
			t.Fatal("title preview requested another identity", r.URL)
		}
		tracks := []map[string]any{}
		for _, p := range j.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions {
			tracks = append(tracks, map[string]any{"id": p.ReleaseTrack, "position": p.Track, "title": "New <original title>", "length": 1000, "recording": map[string]any{"id": p.Recording, "title": "Recording"}})
		}
		wire, _ := json.Marshal(map[string]any{"id": mbRelease, "title": "Edition", "media": []any{map[string]any{"position": 1, "track-count": 3, "track-offset": 0, "tracks": tracks}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(wire)))}, nil
	})
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(text)[1]
	preview := url.Values{"csrf": {token}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "provider": {"Title priority"}, flow.TitleOrderField: {strings.Join(f.store.Settings().Priority, "|")}}
	if w := f.request("POST", "/refresh", preview.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if calls != 1 || j.Title != nil || j.Refresh.Resolution.Outcomes[1].MusicBrainz != nil {
		t.Fatal("lookup created original-title evidence")
	}
	page = f.request("GET", "/refresh?id=1", "", "")
	text = page.Body.String()
	for _, want := range []string{"New &lt;original title&gt;", "Exact lookup authority reference", "Lookup permission is not an original-title decision", `for="note"`, `for="accept"`, `for="apply-TITLE"`} {
		if !strings.Contains(text, want) {
			t.Fatal("missing escaped independent-title review", want)
		}
	}
	if strings.Contains(text, "New <original title>") || regexp.MustCompile(`id="(accept|apply-TITLE)"[^>]*\bchecked\b`).MatchString(text) {
		t.Fatal("identity restored title choice/consent or bypassed escaping")
	}
	apply := url.Values{"csrf": {token}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "preview": {strconv.Itoa(j.Refresh.Number)}, "provider": {"Title priority"}, "field": {"TITLE"}, "note": {"Independent <original-title> booklet"}, "accept": {"yes"}}
	for _, mode := range []string{"consent", "note", "token", "origin", "session", "duplicate", "revision", "named", "other-field"} {
		bad, _ := url.ParseQuery(apply.Encode())
		code, origin := 400, ""
		cookies := f.cookies
		switch mode {
		case "consent":
			bad.Del("accept")
		case "note":
			bad.Set("note", "")
		case "token":
			bad.Set("csrf", "forged")
			code = 403
		case "origin":
			origin, code = "https://untrusted.invalid", 403
		case "session":
			f.cookies = nil
			code = 401
		case "duplicate":
			bad.Add("accept", "yes")
		case "revision":
			bad.Set("revision", "1")
		case "named":
			bad.Set("provider", "MusicBrainz")
		case "other-field":
			bad.Set("field", "ARTIST")
		}
		w := f.request("POST", "/refresh/apply", bad.Encode(), origin)
		f.cookies = cookies
		if w.Code != code {
			t.Fatal(mode, w.Code, w.Body.String())
		}
		got, _ := f.store.Get(1)
		if !reflect.DeepEqual(got, j) || calls != 1 {
			t.Fatal("rejected title consent changed authority or called a provider", mode)
		}
		if strings.Contains(w.Body.String(), "Independent <original-title>") || regexp.MustCompile(`id="accept"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
			t.Fatal("rejected title evidence unescaped or consent restored")
		}
	}
	if w := f.request("POST", "/refresh/apply", apply.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, _ := f.store.Get(1)
	if got.Title == nil || got.Title.Note != apply.Get("note") || got.Title.Authority != j.AcceptedRecordingIdentity.Reference() || got.Roles != nil || got.Work != nil || got.ITunesArtist != nil || !reflect.DeepEqual(got.AcceptedRecordingIdentity, j.AcceptedRecordingIdentity) || len(got.Approved.Verified) != 0 || calls != 1 {
		t.Fatal("title approval merged identity consent or changed unrelated authority")
	}
	history := f.request("GET", "/history?id=1", "", "")
	for _, want := range []string{"Separately approved original title", "Independent &lt;original-title&gt; booklet", got.Title.Authority, "Separate edition and inventory consent"} {
		if history.Code != 200 || !strings.Contains(history.Body.String(), want) {
			t.Fatal("History omitted separate title evidence", want)
		}
	}
}
