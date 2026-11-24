package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// Genre uses its own ordinary form so title/artist evidence and consent can
// never authorize it. The existing direct-correction transaction owns writes.
func genreCorrectionInput(r *http.Request) (int, error) {
	if r.URL.RawQuery != "" {
		return 0, errors.New("genre correction form must not include query fields")
	}
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "GENRE": true, "genre": true, "note": true, "same_identity": true, "accept": true}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			return 0, fmt.Errorf("genre correction field %s is unexpected or repeated", key)
		}
	}
	for _, key := range []string{"csrf", "id", "revision", "GENRE", "note"} {
		if len(r.PostForm[key]) != 1 {
			return 0, fmt.Errorf("genre correction field %s is required once", key)
		}
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev < 1 {
		return 0, errors.New("invalid track revision; reload before genre correction")
	}
	if r.PostForm.Get("genre") != "yes" {
		return rev, errors.New("select GENRE explicitly to replace the complete canonical set")
	}
	return rev, nil
}

func (s *Server) genreCorrectionPage(w http.ResponseWriter, r *http.Request, csrf string) {
	p := Page{Title: "Correct genre", CSRF: csrf, Proposed: map[string]string{}}
	if r.Method == http.MethodPost {
		// Capture bounded parsed fields before loading the target. Failed
		// targets must not lose written rationale or expose request tokens.
		p.CorrectionInputs = map[string][]string{}
		for key, values := range r.PostForm {
			if key != "csrf" {
				p.CorrectionInputs[key] = values
			}
		}
	}
	n, err := id(r)
	if err != nil {
		if r.Method == http.MethodPost {
			p.Error = "Choose a track. The submitted genre correction was not saved."
			s.render(w, p, http.StatusBadRequest, "genre-refusal")
		} else {
			http.Error(w, "Choose a track.", http.StatusBadRequest)
		}
		return
	}
	j, err := s.store.Get(n)
	if err != nil {
		if r.Method == http.MethodPost {
			p.Error = "The track could not be loaded. The submitted genre correction was not saved."
			s.render(w, p, jobReadStatus(err), "genre-refusal")
		} else {
			jobReadError(w, r, err)
		}
		return
	}
	p.Job = j
	if j.Approved != nil && len(j.Approved.Tags["GENRE"]) == 1 {
		p.Proposed["GENRE"] = j.Approved.Tags["GENRE"][0]
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, e := genreCorrectionInput(r)
		if e == nil {
			e = s.store.CorrectTrack(n, rev, map[string][]string{"GENRE": {r.PostForm.Get("GENRE")}}, r.PostForm.Get("note"), r.PostForm.Get("same_identity") == "yes", r.PostForm.Get("accept") == "yes")
		}
		if e == nil {
			http.Redirect(w, r, "/jobs#job-"+strconv.FormatInt(n, 10), http.StatusSeeOther)
			return
		}
		p.Error, status = e.Error(), http.StatusBadRequest
		// Keep all rejected fields read-only. No old consent or ambiguous edit
		// becomes part of a fresh form, even when the revision still matches.
	}
	if err = j.CanCorrectGenre(); err != nil {
		p.Blocked = err.Error()
	}
	s.render(w, p, status, "")
}
