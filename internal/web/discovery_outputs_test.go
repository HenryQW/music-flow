package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestDiscoveryOutputDiagnosticsOnManualScan(t *testing.T) {
	for _, sourceState := range []string{"symlink", "permission"} {
		t.Run(sourceState, func(t *testing.T) {
			dir := t.TempDir()
			input, output, data := filepath.Join(dir, "input"), filepath.Join(dir, "output"), filepath.Join(dir, "data")
			if err := os.MkdirAll(filepath.Join(input, ".absent"), 0700); err != nil {
				t.Fatal(err)
			}
			store, err := flow.Open(data, input, output)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			// Insert a synthetic saved owner after startup, without reopening.
			db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'.absent/bad<script>.flac','{"ID":1,"Revision":1,"Source":".absent/bad<script>.flac","SourceHash":"saved","State":"published","Owned":[{"Path":"library/missing.m4a","Hash":"0000000000000000000000000000000000000000000000000000000000000000"}]}')`); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(input, ".absent", "bad<script>.flac")
			if sourceState == "symlink" {
				if err = os.Symlink("missing", source); err != nil {
					t.Fatal(err)
				}
			} else {
				if os.Geteuid() == 0 {
					t.Fatal("permission regression requires a non-root runtime")
				}
				if err = os.WriteFile(source, []byte("synthetic unreadable source"), 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(source, 0600) })
				if f, err := os.Open(source); err == nil {
					f.Close()
					t.Fatal("source is not genuinely unreadable")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatal(err)
				}
			}
			handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
			}
			var cookies []*http.Cookie
			request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				for _, c := range cookies {
					r.AddCookie(c)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				cookies = append(cookies, w.Result().Cookies()...)
				return w
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			login := request("GET", "/login", nil).Body.String()
			csrf := token.FindStringSubmatch(login)[1]
			if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrf}}); w.Code != 303 {
				t.Fatal("synthetic sign-in failed", w.Code)
			}
			page := request("GET", "/jobs", nil).Body.String()
			csrf = token.FindStringSubmatch(page)[1]
			w := request("POST", "/scan", url.Values{"csrf": {csrf}})
			diagnostic := "cannot establish source absence"
			if sourceState == "permission" {
				diagnostic = "SOURCE"
			}
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Independent owned output check: error") || !strings.Contains(w.Body.String(), diagnostic) || !strings.Contains(w.Body.String(), "bad&lt;script&gt;.flac") || strings.Contains(w.Body.String(), "bad<script>.flac") {
				t.Fatal("manual scan hid or failed to escape output evidence errors", w.Code, w.Body.String())
			}
			if sourceState == "permission" {
				j, err := store.Get(1)
				if err != nil || j.State != "held" || !strings.Contains(j.Message, "missing.m4a") || strings.Contains(j.Message, "permission") {
					t.Fatal("manual source error hid independent output hold", j.State, j.Message, err)
				}
				if !strings.Contains(w.Body.String(), "permission denied") || !strings.Contains(w.Body.String(), "Check outputs") {
					t.Fatal("manual scan lost separate source failure or output recovery action")
				}
			}
			if err = os.Remove(source); err != nil {
				t.Fatal(err)
			}
			if w = request("POST", "/scan", url.Values{"csrf": {csrf}}); w.Code != 303 {
				t.Fatal("manual scan could not hold missing owned output", w.Code, w.Body.String())
			}
			if page = request("GET", "/jobs", nil).Body.String(); !strings.Contains(page, "Independent owned output check: complete") || !strings.Contains(page, "Check outputs") {
				t.Fatal("manual scan hold or audit completion not visible")
			}
		})
	}
}

func TestDiscoveryOutputLongPermissionDiagnosticsOnManualScan(t *testing.T) {
	for _, failure := range []string{"permission-only", "output", "history", "output-and-history"} {
		t.Run(failure, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Fatal("permission regression requires a non-root runtime")
			}
			dir := t.TempDir()
			input, output, data := filepath.Join(dir, "input"), filepath.Join(dir, "output"), filepath.Join(dir, "data")
			parts := []string{".source<script>&" + strings.Repeat("s", 180)}
			for range 5 {
				parts = append(parts, strings.Repeat("p", 200))
			}
			parts = append(parts, "source.flac")
			rel := filepath.Join(parts...)
			source := filepath.Join(input, rel)
			if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source, []byte("synthetic unreadable source"), 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(source, 0600) })
			if f, err := os.Open(source); err == nil {
				f.Close()
				t.Fatal("source must genuinely deny reads")
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatal(err)
			}
			store, err := flow.Open(data, input, output)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := os.MkdirAll(filepath.Join(output, "library"), 0700); err != nil {
				t.Fatal(err)
			}
			j := flow.Job{ID: 1, Revision: 1, Source: rel, State: "published"}
			bytes := map[string]string{"library/audio<b>.m4a": "synthetic saved audio", "library/audio<b>.txt": "synthetic saved lyric"}
			for _, path := range []string{"library/audio<b>.m4a", "library/audio<b>.txt"} {
				if err := os.WriteFile(filepath.Join(output, path), []byte(bytes[path]), 0600); err != nil {
					t.Fatal(err)
				}
				j.Owned = append(j.Owned, flow.OwnedFile{Path: path, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(bytes[path])))})
			}
			raw, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(raw)); err != nil {
				t.Fatal(err)
			}
			outputFailure := failure == "output" || failure == "output-and-history"
			historyFailure := failure == "history" || failure == "output-and-history"
			audio := filepath.Join(output, j.Owned[0].Path)
			if outputFailure {
				if err := os.Chmod(audio, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(audio, 0600) })
				if f, err := os.Open(audio); err == nil {
					f.Close()
					t.Fatal("output must genuinely deny reads")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatal(err)
				}
			}
			if historyFailure {
				if err := os.Remove(filepath.Join(output, j.Owned[1].Path)); err != nil {
					t.Fatal(err)
				}
				delete(bytes, j.Owned[1].Path)
				if _, err := db.Exec("CREATE TRIGGER refuse_long_web_history BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic distinct History save failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
			}
			var cookies []*http.Cookie
			request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				for _, c := range cookies {
					r.AddCookie(c)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				cookies = append(cookies, w.Result().Cookies()...)
				return w
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			login := request("GET", "/login", nil).Body.String()
			csrf := token.FindStringSubmatch(login)[1]
			if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrf}}); w.Code != 303 {
				t.Fatal("synthetic sign-in failed", w.Code)
			}
			page := request("GET", "/jobs", nil).Body.String()
			csrf = token.FindStringSubmatch(page)[1]
			wantStatus := http.StatusBadRequest
			if historyFailure {
				wantStatus = http.StatusInternalServerError
			}
			for range 2 {
				w := request("POST", "/scan", url.Values{"csrf": {csrf}})
				if w.Code != wantStatus {
					t.Fatalf("scan status %d, want %d", w.Code, wantStatus)
				}
				var persisted string
				if err := db.QueryRow("SELECT json_extract(body,'$.Outputs.Problem') FROM discovery WHERE id=1").Scan(&persisted); err != nil {
					t.Fatal(err)
				}
				for _, message := range []string{w.Body.String(), persisted} {
					if !strings.Contains(message, "SOURCE") || !strings.Contains(message, "permission denied") {
						t.Error("SOURCE cause lost", failure)
					}
					if outputFailure && (!strings.Contains(message, "OUTPUT") || !strings.Contains(message, "cannot assess owned output")) {
						t.Error("independent OUTPUT cause lost", failure)
					}
					if historyFailure && (!strings.Contains(message, "SAVE") || !strings.Contains(message, "synthetic distinct History save failure")) {
						t.Error("independent History SAVE cause lost", failure)
					}
				}
				if strings.Contains(w.Body.String(), ".source<script>") || !strings.Contains(w.Body.String(), ".source&lt;script&gt;&amp;") || strings.Contains(w.Body.String(), "audio<b>") {
					t.Error("long untrusted diagnostic was not safely escaped")
				}
				if outputFailure && !strings.Contains(w.Body.String(), "audio&lt;b&gt;") {
					t.Error("escaped output path missing")
				}
				if len(persisted) > 1024 {
					t.Error("persisted combined diagnostic exceeds bound", len(persisted))
				}
				var after string
				var history int
				if err := db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&after); err != nil {
					t.Fatal(err)
				}
				if err := db.QueryRow("SELECT count(*) FROM history").Scan(&history); err != nil {
					t.Fatal(err)
				}
				if after != string(raw) || history != 0 {
					t.Fatal("read/save failure changed exact job or History")
				}
			}
			if outputFailure {
				if err := os.Chmod(audio, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, file := range j.Owned {
				got, err := os.ReadFile(filepath.Join(output, file.Path))
				want, present := bytes[file.Path]
				if present && (err != nil || string(got) != want) || !present && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("scan modified output or recreated missing lyric", err)
				}
			}
			if err := os.Chmod(source, 0600); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(source); err != nil || string(got) != "synthetic unreadable source" {
				t.Fatal("scan changed source bytes", err)
			}
		})
	}
}
