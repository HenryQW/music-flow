package web

import (
	"bytes"
	"mime"
	"net/http"
	"net/url"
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
	s.render(w, Page{Title: "Request not completed", CSRF: csrf, Error: message, Back: backLink(r), Submitted: r.Method == http.MethodPost}, held.status, "")
}

// backLink is the page of this app that sent the request.
func backLink(r *http.Request) string {
	from, err := url.Parse(r.Referer())
	if err != nil || from.Host != r.Host || !strings.HasPrefix(from.Path, "/") || strings.HasPrefix(from.Path, "//") || from.Path == "/login" ||
		(r.Method == http.MethodGet && from.RequestURI() == r.URL.RequestURI()) {
		return "/jobs"
	}
	return from.RequestURI()
}
