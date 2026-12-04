package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestAdoptAndUnlinkForms(t *testing.T) {
	for _, action := range []string{"adopt", "unlink-source"} {
		t.Run(action, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			j := f.job
			j.Approved, j.ApprovedSourceHash = &j.Proposed, j.SourceHash
			path := "library/Synthetic.m4a"
			data := []byte("synthetic output")
			if err := os.WriteFile(filepath.Join(f.store.OutputPath, path), data, 0600); err != nil {
				t.Fatal(err)
			}
			hash := fmt.Sprintf("%x", sha256.Sum256(data))
			var target flow.Job
			if action == "adopt" {
				j.State, j.Message = "held", "Publication check: unrelated output collision: "+path
				approval, err := json.Marshal(j.Approved)
				if err != nil {
					t.Fatal(err)
				}
				j.CollisionEvidence = &flow.CollisionEvidence{Path: path, Hash: hash, Source: j.Source, SourceHash: j.SourceHash, ApprovalHash: fmt.Sprintf("%x", sha256.Sum256(approval)), Revision: j.Revision, Profile: j.Profile}
			} else {
				j.State, j.Replaces = "published", 2
				j.Owned = []flow.OwnedFile{{Path: path, Hash: hash}}
				oldData := []byte("old synthetic source")
				if err := os.WriteFile(filepath.Join(f.store.InputPath, "old.flac"), oldData, 0600); err != nil {
					t.Fatal(err)
				}
				target = flow.Job{ID: 2, Revision: 3, State: "replaced", Source: "old.flac", SourceHash: fmt.Sprintf("%x", sha256.Sum256(oldData)), ReplacedBy: j.ID, Approved: &j.Proposed}
				raw, err := json.Marshal(target)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", target.ID, target.Source, string(raw)); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
				t.Fatal(err)
			}
			page := f.request("GET", "/outputs?id=1", "", "")
			if page.Code != 200 || !strings.Contains(page.Body.String(), `action="/outputs/`+action+`"`) {
				t.Fatalf("form: %d %s", page.Code, page.Body.String())
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
			if len(token) != 2 {
				t.Fatal("missing csrf")
			}
			form := url.Values{"csrf": {token[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "path": {path}, "seen": {hash}, "target": {strconv.FormatInt(target.ID, 10)}, "target_revision": {strconv.Itoa(target.Revision)}}
			if action == "adopt" {
				if err := os.WriteFile(filepath.Join(f.store.OutputPath, path), []byte("different output"), 0600); err != nil {
					t.Fatal(err)
				}
				page = f.request("GET", "/outputs?id=1", "", "")
				if strings.Contains(page.Body.String(), `action="/outputs/adopt"`) || !strings.Contains(page.Body.String(), "differs from validated output") {
					t.Fatalf("different file offered for adoption: %s", page.Body.String())
				}
				form.Set("confirm", "yes")
				if w := f.request("POST", "/outputs/adopt", form.Encode(), ""); w.Code != 400 {
					t.Fatalf("changed file accepted: %d", w.Code)
				}
				form.Del("confirm")
				if err := os.WriteFile(filepath.Join(f.store.OutputPath, path), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if w := f.request("POST", "/outputs/"+action, form.Encode(), ""); w.Code != 400 {
				t.Fatalf("missing consent: %d", w.Code)
			}
			form.Set("confirm", "yes")
			if w := f.request("POST", "/outputs/"+action, form.Encode(), ""); w.Code != 303 {
				t.Fatalf("submit: %d %s", w.Code, w.Body.String())
			}
			if got, err := os.ReadFile(filepath.Join(f.store.OutputPath, path)); err != nil || string(got) != string(data) {
				t.Fatalf("file changed: %q %v", got, err)
			}
		})
	}
}
