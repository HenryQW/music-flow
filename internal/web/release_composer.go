package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) releaseComposers(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if r.Method == "POST" {
		values = r.PostForm
		if r.URL.RawQuery != "" {
			err = errors.New("composer submissions require body fields only")
		}
	}
	allowed := []string{"release", "track"}
	action := values.Get("action")
	if r.Method == "POST" {
		allowed = append(allowed, "csrf", "revision", "binding", "action")
		switch action {
		case "start":
		case "position":
			allowed = append(allowed, "position", "composers", "material", "assessment")
		case "shared":
			allowed = append(allowed, "identity", "name", "evidence", "rank")
		case "remove":
			allowed = append(allowed, "identity")
		case "assessment":
			allowed = append(allowed, "edition", "inventory", "coverage", "classification", "reason")
		case "accept":
			allowed = append(allowed, "classification", "classification_consent", "consent")
		default:
			err = errors.New("unknown composer action")
		}
	}
	fields := map[string]bool{}
	for _, key := range allowed {
		fields[key] = true
		if len(values[key]) != 1 {
			err = fmt.Errorf("composer field %s is required exactly once", key)
		}
	}
	for key, entries := range values {
		if !fields[key] || len(entries) != 1 {
			err = errors.New("composer fields must be known and supplied exactly once")
		}
	}
	release, e1 := strconv.ParseInt(values.Get("release"), 10, 64)
	anchor, e2 := strconv.ParseInt(values.Get("track"), 10, 64)
	if e1 != nil || e2 != nil || release < 1 || anchor < 1 {
		http.Error(w, "Choose an exact release and anchor.", http.StatusBadRequest)
		return
	}
	if r.Method == "POST" && err == nil {
		var revision int
		revision, err = strconv.Atoi(values.Get("revision"))
		if err == nil && revision < 0 {
			err = errors.New("invalid composer revision")
		}
		edit := flow.ComposerEdit{Action: action}
		switch action {
		case "position":
			if err == nil {
				edit.Position, err = strconv.Atoi(values.Get("position"))
			}
			if err == nil {
				edit.Composers, err = flow.ParseComposerCredits(values.Get("composers"))
			}
			edit.Material, edit.Assessment = values.Get("material"), values.Get("assessment")
		case "shared", "remove":
			edit.Credit = flow.ComposerCredit{Identity: values.Get("identity"), Name: values.Get("name"), Evidence: values.Get("evidence")}
			if action == "shared" && err == nil {
				edit.Rank, err = strconv.Atoi(values.Get("rank"))
			}
		case "assessment":
			edit.ReleaseAssessment = flow.ComposerAssessment{Edition: values.Get("edition"), Inventory: values.Get("inventory"), Coverage: values.Get("coverage"), Classification: values.Get("classification"), Reason: values.Get("reason")}
		}
		if err == nil {
			if action == "accept" {
				err = s.store.AcceptReleaseComposers(release, anchor, revision, values.Get("binding"), values.Get("classification"), values.Get("classification_consent") == "yes", values.Get("consent") == "yes")
			} else {
				err = s.store.EditReleaseComposers(release, anchor, revision, values.Get("binding"), edit)
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/release/composers?release=%d&track=%d", release, anchor), http.StatusSeeOther)
			return
		}
	}
	p := Page{Title: "Release composers", CSRF: csrf}
	var readErr error
	p.ReleaseComposers, readErr = s.store.ReleaseComposerPreview(release, anchor)
	if readErr != nil {
		p.ReleaseComposers.Problem = readErr.Error()
		if err == nil {
			err = readErr
		}
	}
	status := http.StatusOK
	if err != nil {
		p.Error, status = err.Error(), http.StatusBadRequest
		// Keep rejected text separate and escaped. Never attach stale text or consent
		// to a newer revision's editable controls. Do not echo the session token.
		p.ComposerSubmitted = url.Values{}
		for key, entries := range values {
			if key != "csrf" {
				p.ComposerSubmitted[key] = entries
			}
		}
	}
	s.render(w, p, status, "")
}
