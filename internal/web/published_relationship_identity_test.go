package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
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

func TestPublishedRelationshipIdentityDisplayAndConsent(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	// Give the saved synthetic selection its real nonzero selection revision.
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
	if err := f.store.Approve(j.ID, j.Revision, flow.Metadata{Tags: j.Proposed.Tags}, "Separate processing review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	// This is a saved-state display fixture, not an audio publication claim.
	output := []byte("synthetic owned output")
	path := "library/Synthetic.m4a"
	if err := os.MkdirAll(filepath.Join(f.store.OutputPath, "library"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.store.OutputPath, path), output, 0600); err != nil {
		t.Fatal(err)
	}
	j.State, j.Owned = "published", []flow.OwnedFile{{Path: path, Hash: fmt.Sprintf("%x", sha256.Sum256(output))}}
	a, err := j.PublishedRelationshipIdentity()
	if err != nil {
		t.Fatal(err)
	}
	b := a.Accepted.Binding
	at := time.Now().UTC()
	identity := flow.Evidence{Identifiers: a.IDs, SourceHash: j.SourceHash, At: at, ReleaseID: b.Release, RecordingID: b.Recording, Disc: b.Disc, Media: b.Media, Track: b.Track, Tracks: b.Tracks, Millis: b.TrackMillis, Listed: true, TitleStructure: true, TrackTitle: "Observed <track>"}
	j.Refresh = &flow.Refresh{Number: 1, Revision: j.Revision, Provider: "MusicBrainz relationships", SourceHash: j.SourceHash, At: at,
		Relationships: &flow.RelationshipEvidence{Authority: a.Token, Identity: identity, Roles: []flow.RoleEvidence{{Key: "COMPOSER", Status: "available", Names: []string{"Composer <credit>"}}, {Key: "CONDUCTOR", Status: "missing", Reason: "Not supplied"}}, Work: flow.WorkEvidence{Status: "available", Title: "Work <title>", ID: "44444444-4444-4444-8444-444444444444"}}}
	// Retain the native performance relationship that supports the displayed work.
	const performance = `[{"type":"performance","type-id":"a3005666-a872-32c3-ad06-98af558e99b0","direction":"forward","target-type":"work","work":{"id":"44444444-4444-4444-8444-444444444444","title":"Work <title>"}}]`
	if err := json.Unmarshal([]byte(performance), &j.Refresh.Relationships.Works); err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(j)
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/refresh?id=1", "", "")
	if page.Code != 200 {
		t.Fatal(page.Code, page.Body.String())
	}
	text := page.Body.String()
	for _, wanted := range []string{"Accepted recording identity for this exact source", "Complete retained identity evidence", "Separate recording consent", "Separate edition and inventory consent", "Independent source recording", html.EscapeString(v.Get("recording_identity_note")), html.EscapeString(v.Get("recording_inventory_note")), "Composer &lt;credit&gt;", "Work &lt;title&gt;", a.Token, `value="COMPOSER"`, `value="WORK"`} {
		if !strings.Contains(text, wanted) {
			t.Fatal("missing identity/field separation", wanted)
		}
	}
	if !strings.Contains(text, `value="Title priority"`) || strings.Contains(text, `value="MusicBrainz"`) || strings.Contains(text, "Composer <credit>") {
		t.Fatal("identity granted title authority or evidence was unescaped")
	}
	if regexp.MustCompile(`id="(accept|apply-COMPOSER|apply-WORK)"[^>]*\bchecked\b`).MatchString(text) {
		t.Fatal("identity restored field consent or selections")
	}
	history := f.request("GET", "/history?id=1", "", "")
	if history.Code != 200 || !strings.Contains(history.Body.String(), "Saved approved recording and edition identity") || !strings.Contains(history.Body.String(), html.EscapeString(v.Get("recording_inventory_note"))) {
		t.Fatal("History omitted retained identity")
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(text)
	if len(token) != 2 {
		t.Fatal("no request token")
	}
	form := url.Values{"csrf": {token[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "preview": {"1"}, "provider": {"MusicBrainz relationships"}, "field": {"WORK"}, "note": {"Independent <work> credits"}}
	for _, problem := range []string{"note", "token", "duplicate", "title"} {
		bad, _ := url.ParseQuery(form.Encode())
		code := 400
		switch problem {
		case "note":
			bad.Set("note", "")
		case "token":
			bad.Set("csrf", "forged")
			code = 403
		case "duplicate":
			bad.Add("preview", "1")
		case "title":
			bad.Set("field", "TITLE")
		}
		w := f.request("POST", "/refresh/apply", bad.Encode(), "")
		if w.Code != code {
			t.Fatal(problem, w.Code)
		}
		got, _ := f.store.Get(1)
		if !reflect.DeepEqual(got, j) {
			t.Fatal("refused independent approval changed metadata", problem)
		}
		if strings.Contains(w.Body.String(), "Independent <work> credits") || regexp.MustCompile(`id="accept"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
			t.Fatal("rejected evidence unsafe or consent restored")
		}
	}
	w := f.request("POST", "/refresh/apply", form.Encode(), "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, _ := f.store.Get(1)
	if got.State != "queued" || got.Work == nil || got.Work.Note != "Independent <work> credits" || got.Work.Evidence.Authority != a.Token || got.Title != nil || got.Roles != nil || !reflect.DeepEqual(got.AcceptedRecordingIdentity, j.AcceptedRecordingIdentity) || len(got.Approved.Verified) != 0 {
		t.Fatal("independent field approval crossed identity boundary")
	}
	history = f.request("GET", "/history?id=1", "", "")
	if history.Code != 200 || !strings.Contains(history.Body.String(), "Independent &lt;work&gt; credits") || !strings.Contains(history.Body.String(), a.Token) || !strings.Contains(history.Body.String(), "Separate edition and inventory consent") {
		t.Fatal("History merged or omitted independent identity and field evidence")
	}
	if f.provider.calls != 0 {
		t.Fatal("display or application called provider", f.provider.calls)
	}
}
