package main

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

var csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func startupFixture(t *testing.T, open storeOpener, release chan struct{}) (string, *http.Client, context.CancelFunc, <-chan error, string) {
	t.Helper()
	base := t.TempDir()
	password := filepath.Join(base, "password")
	if err := os.WriteFile(password, []byte("synthetic-password-123"), 0600); err != nil {
		t.Fatal(err)
	}
	sourceDir := filepath.Join(base, "missing", "input-away")
	if err := os.MkdirAll(sourceDir, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sourceDir, "source.flac")
	if err := os.WriteFile(source, []byte("synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("MUSIC_FLOW_DISABLE_WEB_SIGN_IN", "")
	t.Setenv("MUSIC_FLOW_PASSWORD_FILE", password)
	t.Setenv("MUSIC_FLOW_DATA", filepath.Join(base, "data"))
	t.Setenv("MUSIC_FLOW_INPUT", filepath.Join(base, "missing", "input"))
	t.Setenv("MUSIC_FLOW_OUTPUT", filepath.Join(base, "output"))
	t.Setenv("MUSIC_FLOW_LISTEN", addr)
	t.Setenv("MUSIC_FLOW_ORIGIN", "http://"+addr)
	t.Setenv("MUSIC_FLOW_LIDARR_PASSWORD_FILE", "")
	t.Setenv("MUSIC_FLOW_LIDARR_INPUT_PREFIX", "")
	t.Setenv("MUSIC_FLOW_ACOUSTID_KEY_FILE", "")
	t.Setenv("MUSIC_FLOW_LIDARR_URL", "")
	t.Setenv("MUSIC_FLOW_LIDARR_API_KEY_FILE", "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(func() {
		client.CloseIdleConnections()
		cancel()
		if release != nil {
			select {
			case <-release:
			default:
				close(release)
			}
		}
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			stacks := make([]byte, 1<<20)
			n := runtime.Stack(stacks, true)
			t.Errorf("server cleanup stalled:\n%s", stacks[:n])
		}
	})
	go func() { defer close(done); done <- runContext(ctx, open) }()
	root := "http://" + addr
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			cancel()
			t.Fatalf("server exited before status: %v", err)
		default:
		}
		resp, err := client.Get(root + "/login")
		if err == nil {
			resp.Body.Close()
			return root, client, cancel, done, source
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	t.Fatal("startup status did not respond")
	return "", nil, nil, nil, ""
}

func signInAndCheckHold(t *testing.T, root string, client *http.Client) string {
	t.Helper()
	resp, err := client.Get(root + "/jobs")
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("unauthenticated status: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, err = client.Get(root + "/login")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("security headers missing")
	}
	match := csrfField.FindSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("missing login token: %s", body)
	}
	resp, err = client.PostForm(root+"/login", url.Values{"csrf": {string(match[1])}, "password": {"synthetic-password-123"}})
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, err = client.Get(root + "/scan-recovery")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), "Startup hold") || !strings.Contains(string(body), "cannot be acknowledged") {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	match = csrfField.FindSubmatch(body)
	if len(match) != 2 {
		t.Fatal("missing logout token")
	}
	for _, path := range []string{"/scan", "/scan-recovery", "/notifications/lidarr", "/settings"} {
		resp, err = client.PostForm(root+path, url.Values{"csrf": {string(match[1])}})
		if err != nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("mutation %s: %v %v", path, resp, err)
		}
		resp.Body.Close()
	}
	return string(match[1])
}

func finishStartup(t *testing.T, client *http.Client, cancel context.CancelFunc, done <-chan error, source string) {
	t.Helper()
	client.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		stacks := make([]byte, 1<<20)
		n := runtime.Stack(stacks, true)
		t.Fatalf("shutdown stalled:\n%s", stacks[:n])
	}
	body, err := os.ReadFile(source)
	if err != nil || string(body) != "synthetic source" {
		t.Fatalf("source changed: %q %v", body, err)
	}
}

func TestStartupMissingInputServesStatus(t *testing.T) {
	root, client, cancel, done, source := startupFixture(t, flow.OpenWhenReady, nil)
	csrf := signInAndCheckHold(t, root, client)
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := client.Get(root + "/scan-recovery")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "Startup failed") && strings.Contains(string(body), "no such file or directory") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing input failure not visible: %s", body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, err := client.Get(root + "/healthz")
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("health after a failed startup: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, err = client.PostForm(root+"/logout", url.Values{"csrf": {"wrong"}})
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("logout accepted invalid token: %v %v", resp, err)
	}
	resp.Body.Close()
	request, err := http.NewRequest(http.MethodPost, root+"/logout", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "https://outside.invalid")
	resp, err = client.Do(request)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("logout accepted cross-origin request: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, err = client.PostForm(root+"/logout", url.Values{"csrf": {csrf}})
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, err = client.Get(root + "/scan-recovery")
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout did not end session: %v %v", resp, err)
	}
	resp.Body.Close()
	finishStartup(t, client, cancel, done, source)
	for _, name := range []string{"data", "output"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(source))), name)); !os.IsNotExist(err) {
			t.Fatalf("storage created before validation: %s %v", name, err)
		}
	}
}

func TestStartupStalledRootCannotWriteAfterShutdown(t *testing.T) {
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	open := func(_, _, _ string, admit func() error) (*flow.Store, error) {
		close(entered)
		<-release
		err := admit()
		finished <- err
		return nil, err
	}
	root, client, cancel, done, source := startupFixture(t, open, release)
	<-entered
	signInAndCheckHold(t, root, client)
	finishStartup(t, client, cancel, done, source)
	close(release)
	select {
	case err := <-finished:
		if err != context.Canceled {
			t.Fatalf("late write admitted: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("delayed startup did not finish")
	}
}

func TestStartupShutdownWaitsForAdmittedWrites(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	open := func(_, _, _ string, admit func() error) (*flow.Store, error) {
		if err := admit(); err != nil {
			return nil, err
		}
		close(entered)
		<-release
		return nil, context.Canceled
	}
	root, client, cancel, done, source := startupFixture(t, open, release)
	<-entered
	signInAndCheckHold(t, root, client)
	cancel()
	select {
	case err := <-done:
		t.Fatalf("shutdown returned while startup owned writes: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	finishStartup(t, client, cancel, done, source)
}

type stalledInventoryLog struct {
	writer           io.Writer
	entered, release chan struct{}
}

func (w *stalledInventoryLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "private staging check:") {
		close(w.entered)
		<-w.release
	}
	return w.writer.Write(p)
}

func TestStartupInventoryStallServesStatusAndWaitsOnShutdown(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	old := log.Writer()
	log.SetOutput(&stalledInventoryLog{writer: old, entered: entered, release: release})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		log.SetOutput(old)
	}()
	open := func(data, input, output string, admit func() error) (*flow.Store, error) {
		return flow.OpenWhenReady(data, filepath.Join(filepath.Dir(input), "input-away"), output, admit)
	}
	root, client, cancel, done, source := startupFixture(t, open, release)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("inventory did not reach the log")
	}
	signInAndCheckHold(t, root, client)
	cancel()
	select {
	case err := <-done:
		t.Fatalf("shutdown returned while inventory owned storage: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	finishStartup(t, client, cancel, done, source)
}

func TestStartupOverlappingRootsNeverWritesSource(t *testing.T) {
	open := func(_, input, output string, admit func() error) (*flow.Store, error) {
		input = filepath.Join(filepath.Dir(input), "input-away")
		return flow.OpenWhenReady(input, input, output, admit)
	}
	root, client, cancel, done, source := startupFixture(t, open, nil)
	signInAndCheckHold(t, root, client)
	finishStartup(t, client, cancel, done, source)
	entries, err := os.ReadDir(filepath.Dir(source))
	if err != nil || len(entries) != 1 || entries[0].Name() != "source.flac" {
		t.Fatalf("overlapping source changed: %v %v", entries, err)
	}
}

func TestStartupPromotesOnlyAfterValidation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	open := func(data, input, output string, admit func() error) (*flow.Store, error) {
		close(entered)
		<-release
		return flow.OpenWhenReady(data, filepath.Join(filepath.Dir(input), "input-away"), output, admit)
	}
	root, client, cancel, done, source := startupFixture(t, open, release)
	<-entered
	signInAndCheckHold(t, root, client)
	close(release)
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(root + "/jobs")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusSeeOther && resp.Header.Get("Location") == "/login" {
				break
			}
		}
		select {
		case err := <-done:
			t.Fatalf("startup exited: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("service did not complete startup")
		}
		time.Sleep(20 * time.Millisecond)
	}
	finishStartup(t, client, cancel, done, source)
}
