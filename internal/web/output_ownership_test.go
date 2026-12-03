package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReleaseOutputsForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	data := []byte("external output")
	path := "library/synthetic.m4a"
	if err := os.WriteFile(filepath.Join(f.store.OutputPath, path), data, 0600); err != nil {
		t.Fatal(err)
	}
	j := f.job
	j.State = "published"
	j.Approved = &j.Proposed
	j.ApprovedSourceHash = j.SourceHash
	j.Owned = []flow.OwnedFile{{Path: path, Hash: fmt.Sprintf("%x", sha256.Sum256(data))}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/outputs?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), `action="/outputs/release"`) {
		t.Fatalf("form: %d %s", page.Code, page.Body.String())
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(token) != 2 {
		t.Fatal("missing csrf")
	}
	form := url.Values{"csrf": {token[1]}, "id": {"1"}, "revision": {"5"}, "seen": {j.Owned[0].Hash}}
	if w := f.request("POST", "/outputs/release", form.Encode(), ""); w.Code != 400 {
		t.Fatalf("missing consent: %d", w.Code)
	}
	form.Set("confirm", "yes")
	if w := f.request("POST", "/outputs/release", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("release: %d %s", w.Code, w.Body.String())
	}
	page = f.request("GET", "/outputs?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Released ownership") || !strings.Contains(page.Body.String(), j.Owned[0].Hash) {
		t.Fatalf("release evidence: %d %s", page.Code, page.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(f.store.OutputPath, path)); err != nil || string(got) != string(data) {
		t.Fatalf("file changed: %q %v", got, err)
	}
}
