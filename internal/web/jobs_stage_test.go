package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestJobsLiveProcessingStage(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	// The same synthetic source and approval path as the job-action tests.
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2",
		"-metadata", "title=Synthetic <track>", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist",
		"-metadata", "disc=1", "-metadata", "track=1", filepath.Join(input, "Song.flac")).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, partial bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	statusURL := fmt.Sprintf("/jobs/status?generation=%d&reports=2", s.JobsProgress().Generation)
	login := request("GET", "/login", nil, false)
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(login.Body.String())[1]
	if w := request("POST", "/login", url.Values{"csrf": {token}, "password": {"synthetic-password-for-tests"}}, false); w.Code != 303 {
		t.Fatal("sign-in failed", w.Code)
	}
	// Hold the actual native inspection, as holdScanInspection does in flow.
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	entered, resume := filepath.Join(bin, "entered"), filepath.Join(bin, "resume")
	script := fmt.Sprintf("#!/bin/sh\n: > %q\nwhile [ ! -f %q ]; do sleep 0.01; done\nexec %q \"$@\"\n", entered, resume, probe)
	if err = os.WriteFile(filepath.Join(bin, "ffprobe"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.ProcessOne(ctx); done <- err }()
	defer func() {
		if err := os.WriteFile(resume, nil, 0600); err != nil {
			t.Error(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
			saved, err := s.Get(j.ID)
			if err != nil || saved.State != "published" || saved.Pending != nil {
				t.Error("paused active worker did not finish normally", err, saved.Message)
			}
			w := request("GET", statusURL, nil, true)
			if w.Code != 200 || !strings.Contains(w.Body.String(), `hx-get="/jobs?reports=2" hx-trigger="load"`) || strings.Contains(w.Body.String(), "Worker processing") {
				t.Error("completed worker did not request one track refresh", w.Code)
			}
			for _, partial := range []bool{false, true} {
				if w := request("GET", "/jobs", nil, partial); w.Code != 200 || strings.Contains(w.Body.String(), "Audio preparation") {
					t.Error("completed worker kept its live stage", partial, w.Code)
				}
			}
		case <-time.After(10 * time.Second):
			cancel()
			t.Error("worker did not finish")
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(entered); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker never entered audio preparation")
		}
		time.Sleep(time.Millisecond)
	}
	w := request("GET", statusURL, nil, true)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "Worker processing 1") || !strings.Contains(body, "Audio preparation") || strings.Contains(body, "Synthetic &lt;track&gt;") || strings.Contains(body, `hx-trigger="load"`) {
		t.Fatalf("active poll should show progress only: %d %s", w.Code, body)
	}
	active, err := s.Get(j.ID)
	if err != nil || active.State != "active" {
		t.Fatal("worker did not reserve the job", err)
	}
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, paused := range []bool{false, true} {
		if err = s.SetSettings(0, paused); err != nil {
			t.Fatal(err)
		}
		for _, partial := range []bool{false, true} {
			w := request("GET", "/jobs", nil, partial)
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, "Audio preparation") || strings.Contains(body, active.Message) || !strings.Contains(body, "Synthetic &lt;track&gt;") {
				t.Fatalf("paused=%t partial=%t: missing actual stage or escaping, status %d", paused, partial, w.Code)
			}
		}
	}
	got, err := s.Get(j.ID)
	events, historyErr := s.History(j.ID)
	if err != nil || historyErr != nil || !reflect.DeepEqual(active, got) || !reflect.DeepEqual(history, events) {
		t.Fatal("stage display or pause changed the saved job or History", err, historyErr)
	}
}
