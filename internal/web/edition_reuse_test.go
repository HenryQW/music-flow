package web

import (
	"crypto/sha256"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func editionWebFixture(t *testing.T, withNative ...bool) (*recordingIdentityWeb, flow.Job, flow.Job) {
	t.Helper()
	f := recordingIdentityWebFixture(t)
	f.job.RecordingSearch.Selected.Revision = f.job.Revision
	saveArrivalWebJob(t, f, f.job, false)
	if len(withNative) > 0 && withNative[0] {
		seedNativeIdentityInspection(t, f)
	}
	w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	v := classicalApprovalForm(t, w.Body.String())
	v.Set("complete", "yes")
	v.Set("accept", "yes")
	if w = f.request("POST", "/approve", v.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	peer, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	peer.State = "published"
	saveArrivalWebJob(t, f, peer, false)
	bytes := []byte("distinct synthetic recipient source")
	j := flow.Job{ID: 2, Revision: 1, Source: "Recipient <source>.flac", SourceHash: fmt.Sprintf("%x", sha256.Sum256(bytes)), Duration: 1, State: "review", Proposed: flow.Metadata{Tags: map[string][]string{}}}
	for k, v := range peer.Proposed.Tags {
		j.Proposed.Tags[k] = v
	}
	j.Proposed.Tags["TITLE"] = []string{"Recipient <title>"}
	j.Proposed.Tags["TRACKNUMBER"] = []string{"2/3"}
	if err = os.WriteFile(filepath.Join(f.store.InputPath, j.Source), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	saveArrivalWebJob(t, f, j, true)
	if err = f.store.Join([]int64{peer.ID, j.ID}, map[int64]int{peer.ID: peer.Revision, j.ID: j.Revision}, true, "Separate exact release membership evidence"); err != nil {
		t.Fatal(err)
	}
	peer, _ = f.store.Get(1)
	j, _ = f.store.Get(2)
	return f, peer, j
}

func editionWebForm(t *testing.T, f *recordingIdentityWeb, j flow.Job) url.Values {
	t.Helper()
	w := f.request("GET", fmt.Sprintf("/review/edition?id=%d", j.ID), "", "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
	if len(match) != 2 {
		t.Fatal("missing edition form token")
	}
	p, err := f.store.EditionReuse(j.ID)
	if err != nil || p.Problem != "" {
		t.Fatal(err, p.Problem)
	}
	return url.Values{"csrf": {match[1]}, "id": {fmt.Sprint(j.ID)}, "revision": {fmt.Sprint(j.Revision)}, "source": {j.SourceHash}, "token": {p.Token}, "action": {"save"}, "occurrence": {p.Positions[1].ReleaseTrack}, "applicability": {"Independent actual-edition <recipient> source applicability"}, "consent": {"yes"}}
}

func editionWebState(t *testing.T, f *recordingIdentityWeb) []string {
	t.Helper()
	var jobs, history, previews string
	for q, dest := range map[string]*string{"SELECT json_group_array(body) FROM jobs": &jobs, "SELECT json_group_array(json_array(id,job,at,state,message)) FROM history": &history, "SELECT json_group_array(body) FROM initial_previews": &previews} {
		if err := f.db.QueryRow(q).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	return []string{jobs, history, previews}
}

func TestEditionReuseProtectedForms(t *testing.T) {
	f, _, j := editionWebFixture(t)
	v := editionWebForm(t, f, j)
	body := f.request("GET", "/review/edition?id=2", "", "").Body.String()
	for _, want := range []string{"Original supplier evidence", "Complete original accepted supplier identity and provider observation", "Recipient &lt;source&gt;", j.SourceHash, "Complete edition inventory", "tabindex=\"0\"", "scope=\"row\"", "Choose an occurrence"} {
		if !strings.Contains(body, want) {
			t.Fatal("missing complete accessible evidence", want)
		}
	}
	if regexp.MustCompile(`<input[^>]*\schecked\b|<option[^>]*\sselected\b`).MatchString(body) {
		t.Fatal("preselected occurrence or consent")
	}
	before := editionWebState(t, f)
	for _, trial := range []string{"session", "token", "origin", "query", "malformed-query", "duplicate", "repeat-consent", "mixed", "provider-values", "stale", "source", "occurrence", "consent", "empty-note", "large-note", "invalid-utf8"} {
		t.Run(trial, func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			path := "/review/edition"
			origin := ""
			code := 400
			cookies := f.cookies
			switch trial {
			case "session":
				f.cookies = nil
				code = 401
			case "token":
				bad.Set("csrf", "forged")
				code = 403
			case "origin":
				origin = "https://untrusted.invalid"
				code = 403
			case "query":
				path += "?id=2"
			case "malformed-query":
				path += "?id=%zz"
			case "duplicate":
				bad.Add("occurrence", bad.Get("occurrence"))
			case "repeat-consent":
				bad.Add("consent", "yes")
			case "mixed":
				bad.Add("action", "discard")
			case "provider-values":
				bad.Set("provider_title", "Malicious <provider>")
			case "stale":
				bad.Set("revision", "1")
			case "source":
				bad.Set("source", "old")
			case "occurrence":
				bad.Set("occurrence", "Unknown <occurrence>")
			case "consent":
				bad.Del("consent")
			case "empty-note":
				bad.Set("applicability", "")
			case "large-note":
				bad.Set("applicability", strings.Repeat("x", 2001))
			case "invalid-utf8":
				bad.Set("applicability", string([]byte{255}))
			}
			w := f.request("POST", path, bad.Encode(), origin)
			f.cookies = cookies
			if w.Code != code {
				t.Fatal("unsafe form accepted", w.Code, w.Body.String())
			}
			if !reflect.DeepEqual(before, editionWebState(t, f)) || f.provider.calls != 0 {
				t.Fatal("rejected form changed state or contacted provider")
			}
			if strings.Contains(w.Body.String(), "<recipient>") || strings.Contains(w.Body.String(), "<occurrence>") || strings.Contains(w.Body.String(), "<provider>") || regexp.MustCompile(`<input|<textarea|<select`).MatchString(w.Body.String()) {
				t.Fatal("rejected fields were unescaped or editable")
			}
			if code == 400 && trial != "malformed-query" && trial != "invalid-utf8" && trial != "empty-note" && trial != "large-note" && !strings.Contains(w.Body.String(), html.EscapeString(v.Get("applicability"))) {
				t.Fatal("rejected applicability was lost")
			}
		})
	}
	if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, _ := f.store.Get(j.ID)
	if len(got.DraftEditionReuse) == 0 || got.Approved != nil || got.AcceptedRecordingIdentity != nil || got.RecordingSearch != nil || f.provider.calls != 0 {
		t.Fatal("save created unrelated authority")
	}
	// Explicit replacement is refused, preserving the original complete decision.
	newer, _ := url.ParseQuery(v.Encode())
	newer.Set("revision", fmt.Sprint(got.Revision))
	newer.Set("applicability", "Replacement <attempt>")
	saved := editionWebState(t, f)
	if w := f.request("POST", "/review/edition", newer.Encode(), ""); w.Code != 400 || !reflect.DeepEqual(saved, editionWebState(t, f)) {
		t.Fatal("failed replacement destroyed earlier decision")
	}
	page := f.request("GET", "/review/edition?id=2", "", "").Body.String()
	if !strings.Contains(page, "Saved edition-only reuse: UNAPPROVED") || !strings.Contains(page, "edition-discard") || regexp.MustCompile(`id="edition-discard"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("missing separate unchecked discard")
	}
	discard := url.Values{"csrf": v["csrf"], "id": {"2"}, "revision": {fmt.Sprint(got.Revision)}, "source": {got.SourceHash}, "token": {got.EditionReuseDiscardToken()}, "action": {"discard"}, "consent": {"yes"}}
	if w := f.request("POST", "/review/edition", discard.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if got, _ = f.store.Get(2); len(got.DraftEditionReuse) > 0 {
		t.Fatal("explicit discard did not remove draft")
	}
}

func TestEditionReuseRealApprovalForms(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			f, peer, j := editionWebFixture(t, true)
			v := editionWebForm(t, f, j)
			if !initial {
				body := f.request("GET", "/review/edition?id=2", "", "").Body.String()
				if !strings.Contains(body, "Original MusicBrainz release response") || !strings.Contains(body, "&lt;script&gt;bad&lt;/script&gt;") || strings.Contains(body, "<script>bad</script>") {
					t.Fatal("supplier response was not safely readable in edition review")
				}
			}
			files := func() map[string]string {
				t.Helper()
				out := map[string]string{}
				for _, root := range []string{f.store.InputPath, filepath.Join(filepath.Dir(f.store.InputPath), "output")} {
					if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
						if err != nil {
							return err
						}
						if !d.IsDir() {
							b, e := os.ReadFile(path)
							out[path] = string(b)
							return e
						}
						return nil
					}); err != nil {
						t.Fatal(err)
					}
				}
				return out
			}
			originalFiles := files()
			if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			before, _ := f.store.Get(2)
			state := editionWebState(t, f)
			page := f.request("GET", "/review?id=2", "", "").Body.String()
			form := classicalApprovalForm(t, page)
			form.Set("complete", "yes")
			form.Set("accept", "yes")
			form.Set("note", "Independent recording/performance <approval>")
			path := "/approve"
			if initial {
				path = "/review/initial"
				form.Set("initial_accept", "yes")
			}
			for _, gate := range []string{"note", "complete", "accept", "profile", "duplicate", "query", "unknown"} {
				bad, _ := url.ParseQuery(form.Encode())
				requestPath := path
				switch gate {
				case "note":
					bad.Set("note", "")
				case "complete":
					bad.Del("complete")
				case "accept":
					if initial {
						bad.Del("initial_accept")
					} else {
						bad.Del("accept")
					}
				case "profile":
					bad.Set("profile", "999")
				case "duplicate":
					bad.Add("revision", bad.Get("revision"))
				case "query":
					requestPath += "?id=2"
				case "unknown":
					bad.Set("edition_provider", "Not an observation <field>")
				}
				if w := f.request("POST", requestPath, bad.Encode(), ""); w.Code != 400 || !reflect.DeepEqual(state, editionWebState(t, f)) {
					t.Fatal("edition bypassed independent approval gate", gate, w.Code)
				}
			}
			w := f.request("POST", path, form.Encode(), "")
			want := 303
			if initial {
				want = 200
			}
			if w.Code != want {
				t.Fatal(w.Code, w.Body.String())
			}
			if initial {
				current, _ := f.store.Get(2)
				n, err := f.store.PreviewInitial(map[int64]int{current.ID: current.Revision})
				if err != nil {
					t.Fatal(err)
				}
				detail := f.request("GET", fmt.Sprintf("/initial/member?preview=%d&member=0", n), "", "").Body.String()
				for _, want := range []string{"Frozen proposed edition-only reuse, not approved for processing", "Original MusicBrainz release response", "&lt;script&gt;bad&lt;/script&gt;", "Complete frozen original supplier and recipient edition-only evidence", peer.SourceHash, j.SourceHash, "RecordingNote", "ConsentAt"} {
					if !strings.Contains(detail, want) {
						t.Fatal("frozen detail lost provenance", want)
					}
				}
				if err = f.store.ApplyInitial(n, false); err == nil {
					t.Fatal("edition consent became final processing consent")
				}
				if w = f.request("POST", "/initial/apply", url.Values{"csrf": form["csrf"], "preview": {fmt.Sprint(n)}, "consent": {"yes"}}.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			for _, path := range []string{"/review?id=2", "/history?id=2"} {
				body := f.request("GET", path, "", "").Body.String()
				if !strings.Contains(body, "Original MusicBrainz release response") || !strings.Contains(body, "&lt;script&gt;bad&lt;/script&gt;") || strings.Contains(body, "<script>bad</script>") {
					t.Fatal("accepted supplier response was not safely readable", path)
				}
			}
			got, _ := f.store.Get(2)
			if got.AcceptedEditionReuse == nil || got.AcceptedRecordingIdentity != nil || got.RecordingSearch != nil || got.Title != nil || got.ITunesArtist != nil || got.Roles != nil || got.Work != nil || len(got.Approved.Verified) != 0 || got.State != "queued" || got.AcceptedEditionReuse.Recipient.SourceHash != before.SourceHash || !reflect.DeepEqual(got.AcceptedEditionReuse.Authority.Suppliers[0].Identity, *peer.AcceptedRecordingIdentity) || f.provider.calls != 0 || !reflect.DeepEqual(originalFiles, files()) {
				t.Fatal("approval lost provenance or changed files/authority")
			}
			for _, path := range []string{"/review?id=2", "/history?id=2"} {
				body := f.request("GET", path, "", "").Body.String()
				for _, want := range []string{"Accepted historical edition-only reuse", "Complete original supplier and recipient evidence with separate consent times", html.EscapeString(v.Get("applicability")), peer.SourceHash, before.SourceHash} {
					if !strings.Contains(body, want) {
						t.Fatal("approved evidence hidden", path, want)
					}
				}
			}
		})
	}
}
