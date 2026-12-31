package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

// LidarrConfig can only be enabled by a validated, mounted secret. The zero
// value disables the receiver. Its secret is never part of page data.
type LidarrConfig struct {
	prefix   string
	password [32]byte
}

func LoadLidarrConfig(passwordFile, prefix string) (LidarrConfig, error) {
	var config LidarrConfig
	if passwordFile == "" && prefix == "" {
		return config, nil
	}
	if passwordFile == "" || prefix == "" {
		return config, errors.New("Lidarr notification password file and input prefix must both be configured")
	}
	if e := flow.LidarrPrefix(prefix); e != nil {
		return config, errors.New("Lidarr input prefix must be a clean absolute non-root path without hidden or unsafe components")
	}
	file, e := os.Open(passwordFile)
	if e != nil {
		return config, errors.New("cannot read Lidarr notification password file")
	}
	defer file.Close()
	raw, e := io.ReadAll(io.LimitReader(file, 1025))
	defer clear(raw)
	if e != nil || len(raw) > 1024 {
		return config, errors.New("Lidarr notification password file cannot be read or exceeds 1024 bytes")
	}
	password := strings.TrimSpace(string(raw))
	if len(password) < 16 || len(password) > 256 {
		return config, errors.New("Lidarr notification password must have 16 to 256 visible ASCII characters")
	}
	for _, r := range password {
		if r < 33 || r > 126 {
			return config, errors.New("Lidarr notification password must have 16 to 256 visible ASCII characters")
		}
	}
	config.prefix, config.password = prefix, sha256.Sum256([]byte(password))
	return config, nil
}

func (s *Server) lidarrNotification(w http.ResponseWriter, r *http.Request) {
	if s.lidarr.prefix == "" {
		http.NotFound(w, r)
		return
	}
	username, password, ok := r.BasicAuth()
	u, p := sha256.Sum256([]byte(username)), sha256.Sum256([]byte(password))
	expectedUser := sha256.Sum256([]byte("lidarr"))
	match := subtle.ConstantTimeCompare(u[:], expectedUser[:]) & subtle.ConstantTimeCompare(p[:], s.lidarr.password[:])
	if !ok || match != 1 || len(r.Header.Values("Authorization")) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="Lidarr notifications"`)
		http.Error(w, "Notification credentials are required.", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Use POST.", http.StatusMethodNotAllowed)
		return
	}
	// A native webhook has no browser origin or fetch metadata. Refuse both,
	// including same-origin browser requests with cached Basic credentials.
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || r.URL.RawQuery != "" {
		http.Error(w, "Browser requests and query parameters are not allowed.", http.StatusForbidden)
		return
	}
	contentType, parameters, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || len(r.Header.Values("Content-Type")) != 1 || contentType != "application/json" || len(parameters) > 1 || (len(parameters) == 1 && !strings.EqualFold(parameters["charset"], "utf-8")) || r.Header.Get("Content-Encoding") != "" {
		http.Error(w, "Use uncompressed application/json with UTF-8 text.", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, flow.LidarrBodyLimit)
	body, e := io.ReadAll(r.Body)
	if e != nil {
		http.Error(w, "Notification body is too large or cannot be read.", http.StatusRequestEntityTooLarge)
		return
	}
	report, e := flow.ParseLidarr(body)
	if e != nil {
		http.Error(w, e.Error(), http.StatusBadRequest)
		return
	}
	if e = s.store.RecordLidarr(report, s.lidarr.prefix); e != nil {
		// Do not echo database text or request data. Jobs exposes capacity and
		// protected dismiss controls; the sender must retry a failed delivery.
		http.Error(w, "Notification was not saved. Check storage and the path report limit in Songs before retrying.", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) lidarrAction(w http.ResponseWriter, r *http.Request, csrf string) {
	at, err := jobsCursor(r.PostForm)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	n, e := id(r)
	revision, revErr := strconv.Atoi(r.PostForm.Get("revision"))
	if e == nil && revErr != nil {
		e = errors.New("invalid report revision")
	}
	if e == nil {
		e = s.store.LidarrAction(n, revision, r.PostForm.Get("action"))
	}
	if e != nil {
		p, readErr := s.jobPage(csrf, at)
		if readErr != nil {
			s.jobPageError(w, r, p, "Cannot read path reports.")
			return
		}
		p.Error = e.Error()
		s.render(w, p, http.StatusConflict, "")
		return
	}
	target := url.URL{Path: "/jobs", Fragment: "lidarr-reports"}
	if at != 0 {
		target.RawQuery = "at=" + strconv.FormatInt(at, 10)
	}
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
}
