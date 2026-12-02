package web

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestCapacityHoldReleaseRequiresProtectedConsent(t *testing.T) {
	dir := t.TempDir()
	input, data, output := filepath.Join(dir, "input"), filepath.Join(dir, "data"), filepath.Join(dir, "output")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const source, staged = "synthetic.flac", ".staging/private-test-stage/audio.m4a"
	const contents = "synthetic file contents"
	const jobID = int64(math.MaxInt64)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
	if err := os.WriteFile(filepath.Join(input, source), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	job := flow.Job{ID: jobID, Revision: 1, Source: source, SourceHash: hash, ApprovedSourceHash: hash, State: "queued", Approved: &flow.Metadata{},
		Pending: &flow.Journal{Directory: filepath.Dir(staged), New: []flow.NewFile{{Path: "library/test.m4a", Stage: staged, Hash: hash}}}}
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", jobID, source, string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", jobID, fmt.Sprintf("%x", sha256.Sum256(raw)), "prior <sample> update failed"); err != nil {
		t.Fatal(err)
	}
	const secret = "synthetic-password-for-tests"
	handler, err := New(s, secret, "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, partial bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if partial {
			r.Header.Set("HX-Request", "true")
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	field := func(w *httptest.ResponseRecorder, name string) string {
		t.Helper()
		m := regexp.MustCompile(`name="` + name + `" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing %s field at status %d", name, w.Code)
		}
		return m[1]
	}
	const path = "/jobs/capacity-hold"
	jobNumber := strconv.FormatInt(jobID, 10)
	review, err := s.CapacityHoldReview(jobID)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"id": {jobNumber}, "token": {review.Token}, "rationale": {"Reviewed synthetic evidence."}, "confirm": {"yes"}, "action": {"release"}}
	if w := request("POST", path, form, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated release returned %d", w.Code)
	}
	w := request("GET", "/login", nil, false)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {field(w, "csrf")}, "password": {secret}}, false)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("sign-in returned %d", w.Code)
	}
	cookies = w.Result().Cookies()
	if w := request("POST", path, form, false); w.Code != http.StatusForbidden {
		t.Fatalf("release without request token returned %d", w.Code)
	}
	w = request("GET", path+"?id="+jobNumber, nil, false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "prior &lt;sample&gt; update failed") {
		t.Fatalf("review did not show escaped evidence: %d", w.Code)
	}
	form.Set("csrf", field(w, "csrf"))
	form.Set("token", field(w, "token"))
	if !strings.Contains(w.Body.String(), `<button class="btn btn-primary" name="action" value="release">`) || !strings.Contains(w.Body.String(), `name="confirm"`) {
		t.Fatal("hold form must contain its release submitter and independent acknowledgement")
	}
	for _, action := range [][]string{nil, {"wrong"}, {"release", "release"}} {
		if action == nil {
			form.Del("action")
		} else {
			form["action"] = action
		}
		if w := request("POST", path, form, true); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid release submitter accepted: %v, status %d", action, w.Code)
		}
		if got, err := s.CapacityHoldReview(jobID); err != nil || got != review {
			t.Fatalf("invalid submitter changed the hold: %v", err)
		}
	}
	form.Set("action", "release")
	form.Del("confirm")
	if w := request("POST", path, form, true); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Release refused.") || strings.Contains(w.Body.String(), "<!doctype html>") {
		t.Fatalf("missing consent did not return a refusal fragment: %d", w.Code)
	}
	if got, err := s.CapacityHoldReview(jobID); err != nil || got != review {
		t.Fatalf("refusal changed the hold: %v", err)
	}
	form.Set("confirm", "yes")
	t.Run("private refusal details", func(t *testing.T) {
		var logs bytes.Buffer
		defer log.SetOutput(log.Writer())
		log.SetOutput(&logs)
		w := request("POST", path, form, true)
		if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), staged) {
			t.Fatalf("stage refusal must keep the path private: %d, path shown=%t", w.Code, strings.Contains(w.Body.String(), staged))
		}
		if !strings.Contains(w.Body.String(), "saved journal still needs review") || !strings.Contains(logs.String(), staged) {
			t.Fatal("refusal must show a path-free reason and log the full diagnostic")
		}
	})
	stagePath := filepath.Join(output, staged)
	if err := os.MkdirAll(filepath.Dir(stagePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagePath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if !t.Run("out of range job number", func(t *testing.T) {
		form.Set("id", strconv.FormatUint(uint64(jobID)+1, 10))
		defer form.Set("id", jobNumber)
		if w := request("POST", path, form, true); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Invalid capacity hold form") {
			t.Fatalf("overflow must be rejected before release: %d", w.Code)
		}
		if got, err := s.CapacityHoldReview(jobID); err != nil || got != review {
			t.Fatalf("overflow changed the held job: %v", err)
		}
	}) {
		return
	}
	w = request("POST", path, form, true)
	if w.Code != http.StatusNoContent || !strings.HasPrefix(w.Header().Get("HX-Redirect"), "/jobs?notice=") {
		t.Fatalf("release did not return a Jobs redirect: %d %s", w.Code, w.Body.String())
	}
	j, err := s.Get(jobID)
	if err != nil || j.CapacityHold {
		t.Fatalf("hold remained after signed-in consent: %v", err)
	}
}
