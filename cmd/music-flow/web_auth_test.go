package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestWebSignInConfiguration(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"", "MUSIC_FLOW_PASSWORD_FILE"},
		{"false", "MUSIC_FLOW_PASSWORD_FILE"},
		{"TRUE", "MUSIC_FLOW_DISABLE_WEB_SIGN_IN"},
		{"1", "MUSIC_FLOW_DISABLE_WEB_SIGN_IN"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("MUSIC_FLOW_DISABLE_WEB_SIGN_IN", tc.value)
			t.Setenv("MUSIC_FLOW_PASSWORD_FILE", "")
			err := runContext(context.Background(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("configuration: %v", err)
			}
		})
	}
}

func TestWebSignInOptInStartsWithoutPassword(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("MUSIC_FLOW_DISABLE_WEB_SIGN_IN", "true")
	t.Setenv("MUSIC_FLOW_PASSWORD_FILE", "")
	t.Setenv("MUSIC_FLOW_LIDARR_PASSWORD_FILE", "")
	t.Setenv("MUSIC_FLOW_LIDARR_INPUT_PREFIX", "")
	t.Setenv("MUSIC_FLOW_LIDARR_URL", "")
	t.Setenv("MUSIC_FLOW_LIDARR_API_KEY_FILE", "")
	t.Setenv("MUSIC_FLOW_LISTEN", addr)
	t.Setenv("MUSIC_FLOW_ORIGIN", "http://"+addr)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runContext(ctx, func(string, string, string, func() error) (*flow.Store, error) { <-ctx.Done(); return nil, ctx.Err() })
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/jobs")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("hold: %d", resp.StatusCode)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("startup did not serve")
}
