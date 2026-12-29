package web

import (
	"crypto/sha256"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sync"
)

// StartupStatus serves authentication and a read-only status until a complete
// service handler is installed. It does not access storage.
type StartupStatus struct {
	mu      sync.RWMutex
	server  *Server
	next    http.Handler
	failure string
}

func NewStartupStatus(password, origin string) (*StartupStatus, error) {
	return NewStartupStatusWithAnonymousAccess(password, origin, false)
}

func NewStartupStatusWithAnonymousAccess(password, origin string, noSignIn bool) (*StartupStatus, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("origin must be an exact http or https origin without a trailing slash")
	}
	if !noSignIn && len(password) < 16 {
		return nil, fmt.Errorf("administrator password must have at least 16 characters")
	}
	t, err := template.New("page").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Music Flow</title></head><body><main><h1>Sign in to Music Flow</h1>{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}<form method="post" action="/login"><input type="hidden" name="csrf" value="{{.CSRF}}"><label>Password <input type="password" name="password" autocomplete="current-password" required></label><button>Sign in</button></form></main></body></html>`)
	if err != nil {
		return nil, err
	}
	s := &Server{templates: t, password: sha256.Sum256([]byte(password)), origin: origin, secure: u.Scheme == "https"}
	s.noSignIn = noSignIn
	if noSignIn {
		s.session.CSRF = token()
	}
	return &StartupStatus{server: s}, nil
}

// StartupFailureAction follows the reason on the page and in the log.
const StartupFailureAction = "The service does no work and does not try again. Repair the problem in the reason, then restart the service."

func (s *StartupStatus) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.failure = err.Error()
	}
}

// Activate is called only after startup and worker admission have succeeded.
func (s *StartupStatus) Activate(next http.Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next = next
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	if s.store != nil && !s.store.Healthy() {
		http.Error(w, "the database failed in the latest scan; read the log for the reason", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok\n"))
}

func (s *StartupStatus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	next, failure := s.next, s.failure
	s.mu.RUnlock()
	if next != nil {
		next.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.server.origin) {
			http.Error(w, "Request origin is not allowed.", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Form is too large or invalid.", http.StatusBadRequest)
			return
		}
	}
	switch {
	case r.URL.EscapedPath() == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		// 200 while starting, so that no monitor restarts a long check. The reason
		// can name files, so only the log and the page after sign-in show it.
		if failure != "" {
			http.Error(w, "startup failed; sign in or read the log for the reason", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("starting\n"))
	case r.URL.EscapedPath() == "/login" && r.Method == http.MethodGet:
		s.server.loginPage(w, r)
	case r.URL.EscapedPath() == "/login" && r.Method == http.MethodPost:
		s.server.login(w, r)
	case r.URL.EscapedPath() == "/logout" && r.Method == http.MethodPost:
		s.server.auth(s.server.logout)(w, r)
	case r.Method == http.MethodGet:
		s.server.auth(func(w http.ResponseWriter, r *http.Request, csrf string) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			msg, action := "Startup is in progress. All service operations are held.", "Wait until startup is complete, then load this page again."
			if failure != "" {
				msg, action = "Startup failed. All service operations are held. Reason: "+failure, StartupFailureAction
			}
			signout := ""
			if !s.server.noSignIn {
				signout = fmt.Sprintf(`<form method="post" action="/logout"><input type="hidden" name="csrf" value="%s"><button>Sign out</button></form>`, template.HTMLEscapeString(csrf))
			}
			fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Startup hold · Music Flow</title></head><body><main><h1>Startup hold</h1><p>%s</p><p>%s</p><p>Scan evidence cannot be acknowledged until startup succeeds.</p>%s</main></body></html>`, template.HTMLEscapeString(msg), action, signout)
		})(w, r)
	default:
		http.Error(w, "Startup is held; service operations are unavailable.", http.StatusServiceUnavailable)
	}
}
