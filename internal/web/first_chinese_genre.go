package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

func (s *Server) firstChineseGenrePage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, "Choose a track.", http.StatusBadRequest)
		return
	}
	j, err := s.store.Get(n)
	if err != nil {
		jobReadError(w, r, err)
		return
	}
	p := Page{Title: "Convert first genre", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, action, e := firstChineseFields(r)
		if e == nil {
			for _, values := range r.PostForm {
				if !utf8.ValidString(values[0]) {
					e = errors.New("conversion form contains invalid text")
				}
			}
		}
		if e == nil && action == "preview" && (r.PostForm.Get("chinese") != "yes" || strings.TrimSpace(r.PostForm.Get("evidence")) == "" || len(r.PostForm.Get("evidence")) > 2000) {
			e = errors.New("confirm the exact genre language and provide written evidence")
		}
		if e == nil && (action == "save" || action == "discard") && r.PostForm.Get("accept") != "yes" {
			e = errors.New("give separate consent for this conversion decision")
		}
		if e == nil {
			switch action {
			case "preview":
				if len(r.PostForm["credit_evidence"]) != 0 || len(r.PostForm["credit_consent"]) != 0 {
					e = s.store.PreviewImportedChineseGenre(r.Context(), n, rev, r.PostForm.Get("evidence"), true, r.PostForm.Get("credit_evidence"), r.PostForm.Get("credit_consent") == "yes")
				} else {
					e = s.store.PreviewFirstChineseGenre(r.Context(), n, rev, r.PostForm.Get("evidence"), true)
				}
			case "save":
				e = s.store.SaveFirstChineseGenre(n, rev, true)
			case "discard":
				e = s.store.DiscardFirstChineseGenre(n, rev, true)
			}
			if e != nil {
				e = errors.New(firstChineseGenreError(e))
			}
		}
		if e == nil {
			target := "/review/convert-genre?id=" + strconv.FormatInt(n, 10)
			if action == "save" || action == "discard" {
				target = "/review?id=" + strconv.FormatInt(n, 10)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		p.Error, p.Note, p.GenreReviewNote, status = e.Error(), r.PostForm.Get("evidence"), r.PostForm.Get("credit_evidence"), http.StatusBadRequest
		current, readErr := s.store.Get(n)
		if readErr != nil {
			jobReadError(w, r, readErr)
			return
		}
		p.Job = current
	}
	s.render(w, p, status, "")
}

// Store errors can contain database or filesystem details. Expose only known,
// actionable converter failures; keep other errors generic.
func firstChineseGenreError(err error) string {
	message := err.Error()
	switch {
	case message == "imported genre needs exactly one complete reviewed value":
		return "Conversion requires exactly one complete imported genre. The imported values remain unchanged."
	case message == "original genre review cannot contain a null character", message == "language evidence cannot contain a null character":
		return message + "; remove it and enter the text again."
	case strings.HasPrefix(message, "Chinese text converter identity is unavailable:"):
		return "Chinese text converter identity is unavailable. No conversion was saved; check the converter before you retry."
	case message == "conversion did not change the genre":
		return "Conversion did not change the genre. No conversion was saved; keep the original genre unchanged."
	case message == "Chinese text conversion data does not match the supported dictionaries",
		message == "Chinese text conversion packages do not match the supported versions",
		message == "Chinese text converter reported an unsupported version",
		message == "metadata work is busy; try conversion again":
		return message + ". No conversion was saved; check the current review before you retry."
	default:
		return "Conversion could not be changed. The review may be stale or unavailable; reload and review the genre again."
	}
}
