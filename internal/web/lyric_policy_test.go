package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestLyricPolicySourceReviewForms(t *testing.T) {
	for _, kind := range []string{"changed", "linked", "different", "withdraw-changed", "withdraw-linked", "withdraw-different"} {
		t.Run(kind, func(t *testing.T) {
			withdraw := strings.HasPrefix(kind, "withdraw-")
			kind = strings.TrimPrefix(kind, "withdraw-")
			dir := t.TempDir()
			input, output, data := filepath.Join(dir, "input"), filepath.Join(dir, "output"), filepath.Join(dir, "data")
			if e := os.Mkdir(input, 0700); e != nil {
				t.Fatal(e)
			}
			s, e := flow.Open(data, input, output)
			if e != nil {
				t.Fatal(e)
			}
			s.Close()
			bytes := []byte("synthetic current source")
			hash := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
			source := filepath.Join(input, "current <source>.flac")
			stage := filepath.Join(output, ".staging", "kept-stage")
			owned := filepath.Join(output, "library", "earlier.m4a")
			for path, b := range map[string][]byte{source: bytes, filepath.Join(input, "earlier.flac"): []byte("earlier"), stage: bytes, owned: []byte("owned external output")} {
				if e = os.WriteFile(path, b, 0600); e != nil {
					t.Fatal(e)
				}
			}
			m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Earlier <title>"}, "LYRICS": {"Canonical <text>"}, "USLT:<raw>": {"", "Saved <script>lyric</script>", "", "last"}, "MUSICBRAINZ_TRACKID": {"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}},
				Designated: map[string]string{"USLT:<raw>": "identifier"}, Verified: map[string]flow.Verification{
					"USLT:<raw>":          {Values: []string{"old value"}, Evidence: "Old <script>evidence</script>", Check: "Old <check>"},
					"SYLT:absent":         {Values: []string{"Decision-only <value>"}, Evidence: "Absent tag evidence"},
					"MUSICBRAINZ_TRACKID": {Values: []string{"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}, Evidence: "Synthetic identifier evidence"},
				}}
			j := flow.Job{ID: 1, Revision: 1, Source: "current <source>.flac", SourceHash: hash(bytes), ApprovedSourceHash: hash([]byte("earlier")), State: "review", Approved: &m,
				Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Current <import>"}, "USLT:<raw>": {"Current text, never merge"}}}, Draft: map[string]string{"TITLE": "Draft <title>"}, DraftNote: "Current <identity> evidence",
				Owned: []flow.OwnedFile{{Path: "library/earlier.m4a", Hash: hash([]byte("owned external output")), External: true}}}
			old := flow.Job{ID: 2, Revision: 1, Source: "earlier.flac", SourceHash: hash([]byte("earlier")), ApprovedSourceHash: hash([]byte("earlier")), State: "replaced", ReplacedBy: j.ID, Approved: &m}
			if kind == "linked" {
				j.ApprovedSourceHash, j.Replaces = "", old.ID
				j.LinkPrior = &flow.LinkPrior{Target: old.ID, Revision: j.Revision, TargetRevision: old.Revision, Review: flow.LinkReview{Draft: map[string]string{"TITLE": "Prior review"}}}
			}
			if kind == "different" {
				j.NewIdentity = j.SourceHash
			}
			if withdraw {
				j.Instrumental = &flow.InstrumentalDecision{Source: "Old <source>", SourceHash: "Old <version>", Note: "Private <script>instrumental evidence</script>"}
				j.LyricRefresh = &flow.LyricChoice{SourceHash: j.SourceHash}
			}
			db, e := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
			if e != nil {
				t.Fatal(e)
			}
			for _, job := range []flow.Job{j, old} {
				body, err := json.Marshal(job)
				if err != nil {
					t.Fatal(err)
				}
				if _, e = db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", job.ID, job.Source, string(body)); e != nil {
					t.Fatal(e)
				}
			}
			if e = db.Close(); e != nil {
				t.Fatal(e)
			}
			s, e = flow.Open(data, input, output)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if e != nil {
				t.Fatal(e)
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
				return w
			}
			if w := request("GET", "/lyrics/policy?id=1", nil); w.Code != 303 {
				t.Fatal("unprotected preview", w.Code)
			}
			if w := request("POST", "/lyrics/policy/withdraw-instrumental", nil); w.Code != 401 {
				t.Fatal("unprotected withdrawal", w.Code)
			}
			if w := request("POST", "/lyrics/policy", nil); w.Code != 401 {
				t.Fatal("unprotected policy action", w.Code)
			}
			w := request("GET", "/login", nil)
			cookies = w.Result().Cookies()
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
			if len(token) != 2 {
				t.Fatal("missing login token")
			}
			w = request("POST", "/login", url.Values{"csrf": {token[1]}, "password": {"synthetic-password-for-tests"}})
			if w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			cookies = w.Result().Cookies()
			page := request("GET", "/lyrics/policy?id=1", nil).Body.String()
			for _, text := range []string{"current &lt;source&gt;.flac", "Current &lt;import&gt;", "Earlier &lt;title&gt;", "does not decide source identity", "current source remains unapproved"} {
				if !strings.Contains(page, text) {
					t.Fatal("source scope or escaping missing", text)
				}
			}
			if kind == "linked" && !strings.Contains(page, "Not recorded. This is not permission to process.") {
				t.Fatal("empty approval hash treated as permission")
			}
			if kind == "different" && !strings.Contains(page, "existing different-identity review, proposals, drafts and evidence stay unchanged") {
				t.Fatal("different identity scope missing")
			}
			if withdraw {
				testInstrumentalWithdrawalForm(t, s, handler, cookies, request, j, source, bytes)
			} else {
				testLyricPolicyForm(t, s, handler, cookies, request, j, source, stage, bytes)
			}
			gotOld, e := s.Get(old.ID)
			if e != nil || !reflect.DeepEqual(gotOld, old) {
				t.Fatal("form changed replaced job", e)
			}
			b, e := os.ReadFile(owned)
			if e != nil || string(b) != "owned external output" {
				t.Fatal("form changed owned bytes", e)
			}
		})
	}
}
