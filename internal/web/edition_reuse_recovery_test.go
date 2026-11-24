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
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func editionRecoveryState(t *testing.T, f *recordingIdentityWeb) []string {
	t.Helper()
	out := make([]string, 3)
	for i, q := range []string{"SELECT json_group_array(json_array(id,source,body)) FROM jobs", "SELECT json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)) FROM history", "SELECT json_group_array(json_array(id,body)) FROM initial_previews"} {
		if err := f.db.QueryRow(q).Scan(&out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func editionRecoveryFiles(t *testing.T, f *recordingIdentityWeb) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range []string{f.store.InputPath, filepath.Join(filepath.Dir(f.store.InputPath), "output")} {
		if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			b, err := os.ReadFile(path)
			out[path] = fmt.Sprintf("%x", sha256.Sum256(b))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func freshEditionDiscardForm(t *testing.T, page string) url.Values {
	t.Helper()
	form := regexp.MustCompile(`(?s)<form method="post" action="/review/edition".*?</form>`).FindString(page)
	if form == "" {
		t.Fatal("fresh protected discard form is absent")
	}
	v := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(form, -1) {
		v.Add(m[1], html.UnescapeString(m[2]))
	}
	if v.Get("action") != "discard" || v.Get("token") == "" || v.Get("csrf") == "" {
		t.Fatal("form is not separately protected discard-only recovery")
	}
	if regexp.MustCompile(`<input[^>]*\bchecked\b`).MatchString(form) || strings.Contains(form, `name="occurrence"`) || strings.Contains(form, `name="applicability"`) {
		t.Fatal("recovery restored consent or offered edition selection")
	}
	return v
}

func TestEditionReuseFreshDiscardRecovery(t *testing.T) {
	for _, kind := range []string{"malformed", "oversized", "history-failure"} {
		t.Run(kind, func(t *testing.T) {
			f, _, j := editionWebFixture(t)
			v := editionWebForm(t, f, j)
			if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			j, _ = f.store.Get(j.ID)
			old := url.Values{"csrf": v["csrf"], "id": {fmt.Sprint(j.ID)}, "revision": {fmt.Sprint(j.Revision)}, "source": {j.SourceHash}, "token": {j.EditionReuseDiscardToken()}, "action": {"discard"}, "consent": {"yes"}}
			draft := `{"Unknown":"changed <evidence>"}`
			if kind == "oversized" {
				draft = `{"Unknown":"` + strings.Repeat("changed evidence; ", 9000) + `"}`
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.DraftEditionReuse',json(?),'$.FutureEvidence',json(?)) WHERE id=?", draft, `{"Case":"retain","case":"retain separately"}`, j.ID); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw += strings.Repeat(" ", flow.MaxInitialRecordBytes+1-len(raw))
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			before, files := editionRecoveryState(t, f), editionRecoveryFiles(t, f)
			page := f.request("GET", "/review/edition?id=2", "", "")
			if page.Code != 200 || !strings.Contains(page.Body.String(), "Discard-only recovery") {
				t.Fatal("oversized recipient cannot obtain fresh discard-only recovery", page.Code, page.Body.String())
			}
			form := freshEditionDiscardForm(t, page.Body.String())
			for _, want := range []string{html.EscapeString(j.Source), j.SourceHash, "Evidence content is not displayed", "No preview, save or approval"} {
				if !strings.Contains(page.Body.String(), want) {
					t.Fatal("recovery provenance or scope is unclear", want)
				}
			}
			if strings.Contains(page.Body.String(), "changed <evidence>") || strings.Contains(page.Body.String(), "changed evidence; ") {
				t.Fatal("recovery displayed oversized/partial evidence")
			}
			if form.Get("token") == old.Get("token") {
				t.Fatal("fresh recovery token did not bind changed stored draft")
			}
			if !reflect.DeepEqual(before, editionRecoveryState(t, f)) {
				t.Fatal("fresh recovery GET wrote state")
			}
			for _, trial := range []string{"old-token", "raw-hash", "consent", "repeat", "origin", "csrf", "save", "approve"} {
				bad, _ := url.ParseQuery(form.Encode())
				bad.Set("consent", "yes")
				origin := ""
				code := 400
				path := "/review/edition"
				switch trial {
				case "old-token":
					bad.Set("token", old.Get("token"))
				case "raw-hash":
					bad.Set("token", fmt.Sprintf("%x", sha256.Sum256([]byte(draft))))
				case "consent":
					bad.Del("consent")
				case "repeat":
					bad.Add("consent", "yes")
				case "origin":
					origin = "https://untrusted.invalid"
					code = 403
				case "csrf":
					bad.Set("csrf", "forged")
					code = 403
				case "save":
					bad.Set("action", "save")
					bad.Set("occurrence", v.Get("occurrence"))
					bad.Set("applicability", "Not processing consent")
				case "approve":
					path = "/approve"
				}
				w := f.request("POST", path, bad.Encode(), origin)
				if w.Code != code || !reflect.DeepEqual(before, editionRecoveryState(t, f)) {
					t.Fatal("unsafe recovery submission changed state", trial, w.Code)
				}
			}
			if kind == "history-failure" {
				if _, err := f.db.Exec("CREATE TRIGGER refuse_fresh_discard BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'fresh discard History failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			var count, last int
			if err := f.db.QueryRow("SELECT count(*),coalesce(max(id),0) FROM history").Scan(&count, &last); err != nil {
				t.Fatal(err)
			}
			form.Set("consent", "yes")
			w := f.request("POST", "/review/edition", form.Encode(), "")
			if kind == "history-failure" {
				if w.Code != 400 || !reflect.DeepEqual(before, editionRecoveryState(t, f)) || !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) || f.provider.calls != 0 {
					t.Fatal("History failure did not roll back exact raw job", w.Code)
				}
				return
			}
			if w.Code != 303 {
				t.Fatal("fresh explicit recovery discard failed", w.Code, w.Body.String())
			}
			var after map[string]json.RawMessage
			var body string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(body), &after); err != nil {
				t.Fatal(err)
			}
			var original map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &original); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"DraftEditionReuse", "InitialReview", "Revision"} {
				delete(original, key)
				delete(after, key)
			}
			if !reflect.DeepEqual(original, after) {
				t.Fatal("discard changed unrelated or unknown fields")
			}
			var finalCount int
			if err := f.db.QueryRow("SELECT count(*) FROM history").Scan(&finalCount); err != nil || finalCount != count+1 {
				t.Fatal("discard History was not atomic", err)
			}
			var priorHistory string
			if err := f.db.QueryRow("SELECT json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)) FROM history WHERE id<=?", last).Scan(&priorHistory); err != nil || priorHistory != before[1] {
				t.Fatal("discard rewrote earlier History", err)
			}
			got, _ := f.store.Get(j.ID)
			if len(got.DraftEditionReuse) != 0 || got.Approved != nil || got.State != "review" || got.Revision != j.Revision+1 {
				t.Fatal("recovery approved or queued a source")
			}
			jobs, err := f.store.List()
			if err != nil {
				t.Fatal(err)
			}
			for _, job := range jobs {
				if job.State == "queued" || job.State == "active" {
					t.Fatal("discard added queue state")
				}
			}
			if !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) || f.provider.calls != 0 {
				t.Fatal("recovery changed files or contacted providers")
			}
		})
	}
}

func TestEditionReuseUnrecoverableDiscard(t *testing.T) {
	for _, kind := range []string{"draft-too-large", "remaining-too-large", "noncanonical-draft", "no-draft", "source", "owned", "minimal-too-large", "classical", "pending", "ambiguous-draft", "invalid-job", "revision-overflow"} {
		t.Run(kind, func(t *testing.T) {
			f, _, j := editionWebFixture(t)
			v := editionWebForm(t, f, j)
			if kind != "no-draft" {
				if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code)
				}
				j, _ = f.store.Get(j.ID)
			}
			switch kind {
			case "draft-too-large":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.DraftEditionReuse',json(?)) WHERE id=?", `{"Unknown":"`+strings.Repeat("x", flow.MaxInitialRecordBytes)+`"}`, j.ID); err != nil {
					t.Fatal(err)
				}
			case "remaining-too-large":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.FutureEvidence',?) WHERE id=?", strings.Repeat("x", flow.MaxInitialRecordBytes), j.ID); err != nil {
					t.Fatal(err)
				}
			case "revision-overflow":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Revision',?) WHERE id=?", int(^uint(0)>>1), j.ID); err != nil {
					t.Fatal(err)
				}
			case "source":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.SourceHash','changed saved source') WHERE id=?", j.ID); err != nil {
					t.Fatal(err)
				}
			case "owned":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Owned',json(?)) WHERE id=?", `[{"Path":"missing.m4a","Hash":"unchanged"}]`, j.ID); err != nil {
					t.Fatal(err)
				}
			case "minimal-too-large":
				owned, err := json.Marshal([]flow.OwnedFile{{Path: strings.Repeat("x", 131072), Hash: "hash"}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Owned',json(?)) WHERE id=?", string(owned), j.ID); err != nil {
					t.Fatal(err)
				}
			case "classical":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Classical',json('{}')) WHERE id=?", j.ID); err != nil {
					t.Fatal(err)
				}
			case "pending":
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Pending',json('{}')) WHERE id=?", j.ID); err != nil {
					t.Fatal(err)
				}
			}
			var raw string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if kind == "noncanonical-draft" {
				current, _ := f.store.Get(j.ID)
				raw = strings.Replace(raw, string(current.DraftEditionReuse), `{ "Unknown" : true }`, 1)
			}
			if kind == "ambiguous-draft" {
				raw = strings.Replace(raw, `"DraftEditionReuse":`, `"DraftEditionReuse":null,"DraftEditionReuſe":`, 1)
			}
			if kind == "invalid-job" {
				raw = `{"ID":2`
			}
			if len(raw) <= flow.MaxInitialRecordBytes {
				raw += strings.Repeat(" ", flow.MaxInitialRecordBytes+1-len(raw))
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			before, files := editionRecoveryState(t, f), editionRecoveryFiles(t, f)
			w := f.request("GET", "/review/edition?id=2", "", "")
			if w.Code != 400 || strings.Contains(w.Body.String(), `<form`) {
				t.Fatal("unrecoverable record offered unsafe recovery", w.Code, w.Body.String())
			}
			if !reflect.DeepEqual(before, editionRecoveryState(t, f)) || !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) || f.provider.calls != 0 {
				t.Fatal("refused recovery changed data")
			}
		})
	}
}

func TestEditionReuseFreshRecoveryBinding(t *testing.T) {
	for _, change := range []string{"revision", "source-path", "source-hash", "draft"} {
		t.Run(change, func(t *testing.T) {
			f, _, j := editionWebFixture(t)
			v := editionWebForm(t, f, j)
			if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code)
			}
			var raw string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw += strings.Repeat(" ", flow.MaxInitialRecordBytes+1-len(raw))
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			page := f.request("GET", "/review/edition?id=2", "", "")
			if page.Code != 200 {
				t.Fatal(page.Code, page.Body.String())
			}
			form := freshEditionDiscardForm(t, page.Body.String())
			form.Set("consent", "yes")
			path, value := "$.Revision", any(j.Revision+100)
			switch change {
			case "source-path":
				path, value = "$.Source", "another-source.flac"
			case "source-hash":
				path, value = "$.SourceHash", "another-source-hash"
			case "draft":
				path, value = "$.DraftEditionReuse", "a changed raw draft"
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,?,?) WHERE id=?", path, value, j.ID); err != nil {
				t.Fatal(err)
			}
			before, files := editionRecoveryState(t, f), editionRecoveryFiles(t, f)
			if w := f.request("POST", "/review/edition", form.Encode(), ""); w.Code != 400 || !reflect.DeepEqual(before, editionRecoveryState(t, f)) || !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) {
				t.Fatal("fresh recovery token rebound after current provenance changed", change, w.Code)
			}
		})
	}
}

func editionDiscardOwned(t *testing.T, f *recordingIdentityWeb, name string) flow.OwnedFile {
	t.Helper()
	b := []byte("synthetic retained output " + name)
	if err := os.WriteFile(filepath.Join(filepath.Dir(f.store.InputPath), "output", name), b, 0600); err != nil {
		t.Fatal(err)
	}
	return flow.OwnedFile{Path: name, Hash: fmt.Sprintf("%x", sha256.Sum256(b))}
}

func TestEditionReuseRecoveryOwnedAmbiguity(t *testing.T) {
	for _, kind := range []string{"path", "escaped-folded-path", "hash", "unicode-folded-hash", "valid", "valid-folded"} {
		t.Run(kind, func(t *testing.T) {
			f, _, j := editionWebFixture(t)
			v := editionWebForm(t, f, j)
			if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code)
			}
			owned := editionDiscardOwned(t, f, "owned.m4a")
			good, err := json.Marshal([]flow.OwnedFile{owned})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Owned',json(?),'$.FutureEvidence',json(?)) WHERE id=?", string(good), `{"Case":"one","case":"two","ſ":"three","s":"four"}`, j.ID); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw += strings.Repeat(" ", flow.MaxInitialRecordBytes+1-len(raw))
			if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			page := f.request("GET", "/review/edition?id=2", "", "")
			if page.Code != 200 {
				t.Fatal(page.Code, page.Body.String())
			}
			form := freshEditionDiscardForm(t, page.Body.String())
			form.Set("consent", "yes")
			value := string(good)
			valid := false
			switch kind {
			case "path":
				value = fmt.Sprintf(`[{"Path":"contradictory.m4a","Path":%q,"Hash":%q}]`, owned.Path, owned.Hash)
			case "escaped-folded-path":
				value = fmt.Sprintf(`[{"Path":"contradictory.m4a","pa\u0054H":%q,"Hash":%q}]`, owned.Path, owned.Hash)
			case "hash":
				value = fmt.Sprintf(`[{"Path":%q,"Hash":"contradictory hash","Hash":%q}]`, owned.Path, owned.Hash)
			case "unicode-folded-hash":
				value = fmt.Sprintf(`[{"Path":%q,"Hash":"contradictory hash","Haſh":%q}]`, owned.Path, owned.Hash)
			case "valid", "valid-folded":
				valid = true
				other := editionDiscardOwned(t, f, "Owned.m4a")
				output := filepath.Join(filepath.Dir(f.store.InputPath), "output")
				first, err := os.Stat(filepath.Join(output, owned.Path))
				if err != nil {
					t.Fatal(err)
				}
				second, err := os.Stat(filepath.Join(output, other.Path))
				if err != nil {
					t.Fatal(err)
				}
				if os.SameFile(first, second) {
					t.Skip("filesystem aliases case-distinct owned paths")
				}
				if owned.Hash == other.Hash {
					t.Fatal("case-distinct owned outputs must have different hashes")
				}
				value = fmt.Sprintf(`[{"Path":%q,"Hash":%q,"External":true},{"Path":%q,"Hash":%q}]`, owned.Path, owned.Hash, other.Path, other.Hash)
				if kind == "valid-folded" {
					value = strings.ReplaceAll(strings.ReplaceAll(value, `"Path"`, `"pa\u0054H"`), `"Hash"`, `"Haſh"`)
				}
			}
			if _, err = f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Owned',json(?)) WHERE id=?", value, j.ID); err != nil {
				t.Fatal(err)
			}
			if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw += strings.Repeat(" ", flow.MaxInitialRecordBytes+1-len(raw))
			if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			before, files := editionRecoveryState(t, f), editionRecoveryFiles(t, f)
			page = f.request("GET", "/review/edition?id=2", "", "")
			if valid {
				if page.Code != 200 {
					t.Fatal("valid distinct fields or map keys refused", page.Code, page.Body.String())
				}
				form = freshEditionDiscardForm(t, page.Body.String())
				form.Set("consent", "yes")
			} else if page.Code != 400 || strings.Contains(page.Body.String(), `<form`) {
				t.Error("ambiguous Owned provenance offered recovery", page.Code)
			}
			if !reflect.DeepEqual(before, editionRecoveryState(t, f)) || !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) {
				t.Fatal("GET changed exact records or files")
			}
			w := f.request("POST", "/review/edition", form.Encode(), "")
			if valid {
				if w.Code != 303 {
					t.Fatal("valid Owned discard refused", w.Code, w.Body.String())
				}
				var kept string
				if err = f.db.QueryRow("SELECT body -> '$.FutureEvidence' FROM jobs WHERE id=?", j.ID).Scan(&kept); err != nil || kept != `{"Case":"one","case":"two","ſ":"three","s":"four"}` {
					t.Fatal("true map keys changed", kept, err)
				}
			} else {
				if w.Code != 400 {
					t.Error("ambiguous Owned provenance was discarded", w.Code)
				}
				if !reflect.DeepEqual(before, editionRecoveryState(t, f)) {
					t.Error("ambiguous provenance changed jobs, History or queue")
				}
			}
			if !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) || f.provider.calls != 0 {
				t.Fatal("recovery changed files or contacted providers")
			}
		})
	}
}

func TestEditionReuseOrdinaryWhitespaceDiscard(t *testing.T) {
	for _, kind := range []string{"key-gap", "inner-space", "both", "history-failure"} {
		t.Run(kind, func(t *testing.T) {
			f, _, j := editionWebFixture(t)
			v := editionWebForm(t, f, j)
			if w := f.request("POST", "/review/edition", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code)
			}
			owned := editionDiscardOwned(t, f, "retained.m4a")
			good, err := json.Marshal([]flow.OwnedFile{owned})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Owned',json(?),'$.FutureEvidence',json(?)) WHERE id=?", string(good), `{"Case":"retain","case":"retain separately"}`, j.ID); err != nil {
				t.Fatal(err)
			}
			page := f.request("GET", "/review/edition?id=2", "", "")
			if page.Code != 200 {
				t.Fatal(page.Code)
			}
			old := freshEditionDiscardForm(t, page.Body.String())
			j, err = f.store.Get(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			var raw string
			if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			draft, gap := `{"Unknown":"invalid stored draft"}`, ":"
			if kind != "key-gap" {
				draft = "{\n  \"Unknown\" : \"invalid stored draft\"\n}"
			}
			if kind != "inner-space" {
				gap = " \n : \t "
			}
			needle := `"DraftEditionReuse":` + string(j.DraftEditionReuse)
			if strings.Count(raw, needle) != 1 {
				t.Fatal("fixture draft span is not unique")
			}
			raw = strings.Replace(raw, needle, `"DraftEditionReuse"`+gap+draft, 1)
			if len(raw) > flow.MaxInitialRecordBytes {
				t.Fatal("ordinary fixture exceeds bound")
			}
			if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			before, files := editionRecoveryState(t, f), editionRecoveryFiles(t, f)
			page = f.request("GET", "/review/edition?id=2", "", "")
			if page.Code != 200 || strings.Contains(page.Body.String(), "Discard-only recovery") {
				t.Fatal("ordinary fresh form missing", page.Code)
			}
			form := freshEditionDiscardForm(t, page.Body.String())
			if form.Get("token") == old.Get("token") {
				t.Fatal("new draft retained stale token")
			}
			current, err := f.store.Get(j.ID)
			if err != nil || string(current.DraftEditionReuse) != draft {
				t.Fatal("form lost exact raw draft binding", err)
			}
			if kind == "both" {
				// Whitespace alone changes the exact draft binding, not its meaning.
				old = form
				changed := "{ \n" + draft[1:]
				raw = strings.Replace(raw, `"DraftEditionReuse"`+gap+draft, `"DraftEditionReuse"`+gap+changed, 1)
				draft = changed
				if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
				before = editionRecoveryState(t, f)
				page = f.request("GET", "/review/edition?id=2", "", "")
				if page.Code != 200 {
					t.Fatal(page.Code)
				}
				form = freshEditionDiscardForm(t, page.Body.String())
				if form.Get("token") == old.Get("token") {
					t.Fatal("whitespace-only draft change reused a token")
				}
			}
			old.Set("consent", "yes")
			if w := f.request("POST", "/review/edition", old.Encode(), ""); w.Code != 400 {
				t.Fatal("stale form was accepted", w.Code)
			}
			if !reflect.DeepEqual(before, editionRecoveryState(t, f)) {
				t.Fatal("fresh GET or stale POST changed exact records")
			}
			if kind == "history-failure" {
				if _, err = f.db.Exec("CREATE TRIGGER refuse_whitespace_discard BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'whitespace discard History failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			var count, last int
			if err = f.db.QueryRow("SELECT count(*),coalesce(max(id),0) FROM history").Scan(&count, &last); err != nil {
				t.Fatal(err)
			}
			form.Set("consent", "yes")
			w := f.request("POST", "/review/edition", form.Encode(), "")
			if kind == "history-failure" {
				if w.Code != 400 || !strings.Contains(w.Body.String(), "whitespace discard History failure") || !reflect.DeepEqual(before, editionRecoveryState(t, f)) {
					t.Fatal("History failure did not reach transactional rollback", w.Code, w.Body.String())
				}
			} else {
				if w.Code != 303 {
					t.Fatal("actual fresh ordinary discard form failed", w.Code, w.Body.String())
				}
				var after string
				if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil {
					t.Fatal(err)
				}
				a, b := map[string]json.RawMessage{}, map[string]json.RawMessage{}
				if err = json.Unmarshal([]byte(raw), &a); err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal([]byte(after), &b); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"DraftEditionReuse", "InitialReview", "Revision"} {
					delete(a, key)
					delete(b, key)
				}
				if !reflect.DeepEqual(a, b) {
					t.Fatal("discard changed unrelated or unknown fields")
				}
				got, err := f.store.Get(j.ID)
				if err != nil || len(got.DraftEditionReuse) != 0 || got.Revision != j.Revision+1 || got.Approved != nil || got.State != "review" {
					t.Fatal("discard granted approval or changed lifecycle", err)
				}
				var total int
				var earlier string
				if err = f.db.QueryRow("SELECT count(*) FROM history").Scan(&total); err != nil || total != count+1 {
					t.Fatal("discard History count changed", err)
				}
				if err = f.db.QueryRow("SELECT json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)) FROM history WHERE id<=?", last).Scan(&earlier); err != nil || earlier != before[1] {
					t.Fatal("earlier History changed", err)
				}
			}
			if !reflect.DeepEqual(files, editionRecoveryFiles(t, f)) || f.provider.calls != 0 {
				t.Fatal("ordinary discard changed files or contacted providers")
			}
		})
	}
}
