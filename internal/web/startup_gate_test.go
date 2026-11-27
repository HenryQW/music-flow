package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStartupStatusHealthDuringHold(t *testing.T) {
	h, err := NewStartupStatus("synthetic-password-for-tests", "http://localhost:8080")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		state   string
		failure error
	}{
		{"opening storage", nil},
		{"startup failed", errors.New("synthetic startup failure")},
	} {
		h.Fail(tc.failure)
		t.Run(tc.state, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			if w.Code != http.StatusOK || w.Body.String() != "ok\n" || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected process health during hold: %d %q", w.Code, w.Body.String())
			}
			w = httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/scan", nil))
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("startup hold admitted scan: %d", w.Code)
			}
		})
	}
}

func TestStartupGateProtectsServiceRoutes(t *testing.T) {
	for _, reason := range []string{"still running", "synthetic validation failed"} {
		t.Run(reason, func(t *testing.T) {
			mutations := 0
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path != "/scan-recovery" && r.URL.Path != "/login" {
					mutations++
				}
				w.WriteHeader(http.StatusNoContent)
			})
			h := startupGate(next, func() error { return errors.New(reason) })
			for _, path := range []string{"/scan", "/approve", "/notifications/lidarr", "/review/lookup", "/journal/archive", "/settings", "/release/date-application/apply"} {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
				if w.Code != http.StatusServiceUnavailable {
					t.Errorf("%s admitted: %d", path, w.Code)
				}
				if strings.Contains(w.Body.String(), reason) || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
					t.Errorf("%s exposed startup details or omitted security headers", path)
				}
			}
			for _, path := range []string{"/login", "/scan-recovery", "/static/app.css", "/healthz"} {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				if w.Code != http.StatusNoContent {
					t.Errorf("%s blocked: %d", path, w.Code)
				}
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/scan-recovery", nil))
			if w.Code != http.StatusNoContent || mutations != 0 {
				t.Fatalf("recovery or mutations: %d %d", w.Code, mutations)
			}
		})
	}
}
