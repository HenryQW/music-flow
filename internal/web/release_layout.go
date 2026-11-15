package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

func (s *Server) releaseLayout(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.Method == "POST" && r.URL.RawQuery != "" {
		http.Error(w, "Release layout submissions must contain body fields only, with no query.", http.StatusBadRequest)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	position := r.URL.Path == "/release/layout/position"
	if r.Method == "POST" {
		values = r.PostForm
	}
	allowed := map[string]bool{"release": true, "track": true}
	if r.Method == "POST" {
		for _, k := range []string{"csrf", "binding", "consent"} {
			allowed[k] = true
		}
		if position {
			allowed["position"] = true
		} else {
			allowed["number"] = true
		}
	}
	for key, v := range values {
		if !allowed[key] || len(v) != 1 {
			err = errors.New("release layout fields must be known and supplied once")
		}
	}
	release, e1 := strconv.ParseInt(values.Get("release"), 10, 64)
	anchor, e2 := strconv.ParseInt(values.Get("track"), 10, 64)
	if e1 != nil || e2 != nil || release < 1 || anchor < 1 {
		http.Error(w, "Choose a listed release member.", http.StatusBadRequest)
		return
	}
	if r.Method == "POST" && err == nil {
		for k := range allowed {
			if len(values[k]) != 1 {
				err = fmt.Errorf("release layout field %s is required once", k)
			}
		}
		field := "number"
		if position {
			field = "position"
		}
		number, e := strconv.Atoi(values.Get(field))
		if e != nil || number < 0 {
			err = errors.New("invalid release layout request number")
		}
		if err == nil {
			if position {
				err = s.store.ObservePositionRelationships(r.Context(), release, anchor, number, values.Get("binding"), values.Get("consent") == "yes")
			} else {
				err = s.store.CaptureReleaseLayout(r.Context(), release, anchor, number, values.Get("binding"), values.Get("consent") == "yes")
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/release/layout?release=%d&track=%d", release, anchor), http.StatusSeeOther)
			return
		}
	}
	p := Page{Title: "Release layout", CSRF: csrf}
	var readErr error
	p.ReleaseLayout, readErr = s.store.ReleaseLayoutPreview(release, anchor)
	if readErr != nil {
		http.Error(w, humanize(readErr.Error()), http.StatusBadRequest)
		return
	}
	status := http.StatusOK
	if err != nil {
		p.Error, status = err.Error(), http.StatusBadRequest
		if !position && p.ReleaseLayout.Problem == "" {
			p.ReleaseLayoutConsent = "layout-consent"
		} else if index, e := strconv.Atoi(values.Get("position")); position && e == nil && index >= 0 && index < len(p.ReleaseLayout.Positions) && p.ReleaseLayout.Positions[index].Token != "" {
			p.ReleaseLayoutConsent = fmt.Sprintf("position-consent-%d", index)
		}
	}
	s.render(w, p, status, "")
}
