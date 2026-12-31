package web

import (
	"bytes"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// problemPage shows a plain refusal of a handler as a page with the menu and a
// way back. Scripts, probes and page fragments still get the plain text.
type problemPage struct {
	http.ResponseWriter
	status int
	text   *bytes.Buffer // set while a plain refusal is held back
}

func (p *problemPage) WriteHeader(status int) {
	if p.status != 0 {
		return
	}
	p.status = status
	if kind, _, _ := mime.ParseMediaType(p.Header().Get("Content-Type")); status >= 400 && kind == "text/plain" {
		p.text = new(bytes.Buffer)
		return
	}
	p.ResponseWriter.WriteHeader(status)
}

func (p *problemPage) Write(b []byte) (int, error) {
	if p.status == 0 {
		p.WriteHeader(http.StatusOK)
	}
	if p.text != nil {
		return p.text.Write(b)
	}
	return p.ResponseWriter.Write(b)
}

func (p *problemPage) Unwrap() http.ResponseWriter { return p.ResponseWriter }

// withProblemPage runs next and renders its plain refusal, if any.
func (s *Server) withProblemPage(w http.ResponseWriter, r *http.Request, csrf string, next func(http.ResponseWriter, *http.Request, string)) {
	if r.Header.Get("HX-Request") != "" || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		next(w, r, csrf)
		return
	}
	held := &problemPage{ResponseWriter: w}
	next(held, r, csrf)
	if held.text == nil {
		return
	}
	message := strings.TrimSpace(held.text.String())
	if held.status == http.StatusNotFound && message == "404 page not found" {
		message = "This page or track does not exist."
	}
	w.Header().Del("Content-Length")
	s.render(w, Page{Title: "Request not completed", CSRF: csrf, Error: message, Back: s.backLink(r), Submitted: r.Method == http.MethodPost}, held.status, "")
}

// unknownPage is the pattern of each address that no page has.
const unknownPage = "GET /"

// unknown answers an address without a page. A browser gets the menu, a script
// the plain answer.
func (s *Server) unknown(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.NotFound(w, r)
		return
	}
	s.auth(func(w http.ResponseWriter, r *http.Request, _ string) { http.NotFound(w, r) })(w, r)
}

// backLink is the page of this app that sent the request. Some forms answer at
// their own address, which has no page to go back to; the track is the next best.
func (s *Server) backLink(r *http.Request) string {
	from, err := url.Parse(r.Referer())
	if chosen := r.URL.Query()["track"]; r.Method == http.MethodGet && r.URL.Path == "/release" && len(chosen) > 0 {
		// The list does not have the ticks in its address, so give them back.
		if _, invalid := trackIDs(chosen); invalid == nil {
			back := url.Values{}
			if err == nil && from.Host == r.Host && from.Path == "/releases" {
				back = from.Query()
				back.Del("notice")
			}
			slices.Sort(chosen)
			back["track"] = slices.Compact(chosen) // The list refuses a repeated track.
			return "/releases?" + back.Encode()
		}
	}
	if err != nil || from.Host != r.Host || !strings.HasPrefix(from.Path, "/") || strings.HasPrefix(from.Path, "//") || from.Path == "/login" ||
		(r.Method == http.MethodGet && from.RequestURI() == r.URL.RequestURI()) {
		return "/jobs"
	}
	if _, page := s.routes.Handler(&http.Request{Method: http.MethodGet, Host: r.Host, URL: from}); page != "" && page != unknownPage {
		return from.RequestURI()
	}
	if id, err := strconv.ParseInt(r.FormValue("id"), 10, 64); err == nil && id > 0 && strings.HasPrefix(from.Path, "/review/") {
		return "/review?id=" + strconv.FormatInt(id, 10)
	}
	return "/jobs"
}
