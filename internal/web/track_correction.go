package web

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// trackCorrectionInput accepts one ordinary value per control. Artists use
// one line per value; only browser line endings are normalized, never credits.
func trackCorrectionInput(r *http.Request) (int, map[string][]string, error) {
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "TITLE": true, "ARTIST": true, "note": true, "title": true, "artists": true}
	if r.URL.RawQuery != "" {
		return 0, nil, errors.New("correction form must not include query fields")
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			return 0, nil, fmt.Errorf("correction field %s is unexpected or repeated", key)
		}
	}
	for _, key := range []string{"csrf", "id", "revision", "TITLE", "ARTIST", "note"} {
		if len(r.PostForm[key]) != 1 {
			return 0, nil, fmt.Errorf("correction field %s is required once", key)
		}
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev < 1 {
		return 0, nil, errors.New("invalid track revision; reload before correction")
	}
	tags := map[string][]string{}
	for _, field := range []struct{ control, key string }{{"title", "TITLE"}, {"artists", "ARTIST"}} {
		if values, present := r.PostForm[field.control]; present {
			if values[0] != "yes" {
				return rev, nil, errors.New("select Title or Artists with the correction controls")
			}
			value := strings.ReplaceAll(r.PostForm.Get(field.key), "\r\n", "\n")
			tags[field.key] = strings.Split(value, "\n")
		}
	}
	return rev, tags, nil
}

func (s *Server) trackCorrectionPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, "Choose a track.", 400)
		return
	}
	j, err := s.store.Get(n)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Cannot read track or album conversion history.", http.StatusInternalServerError)
		}
		return
	}
	p := Page{Title: "Correct title and artists", CSRF: csrf, Job: j, Proposed: map[string]string{}}
	if j.Approved != nil {
		for _, key := range []string{"TITLE", "ARTIST"} {
			p.Proposed[key] = j.Approved.Value(key)
		}
	}
	if r.Method == http.MethodGet && r.URL.Query().Has("version") {
		version, err := number(r, "version")
		if err != nil || len(r.URL.Query()["version"]) != 1 {
			http.Error(w, "Invalid song version.", 400)
			return
		}
		v, err := s.store.TrackVersionByID(r.Context(), n, version)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		if !v.Approved {
			http.Error(w, "Choose a version with approved credits.", 400)
			return
		}
		for _, key := range []string{"TITLE", "ARTIST"} {
			p.Proposed[key] = strings.Join(v.Tags[key], "\n")
		}
		p.Notice = fmt.Sprintf("Proposed credits come from revision %d. Check them against the current recording and edition.", v.Revision)
	}
	status := 200
	if r.Method == http.MethodPost {
		rev, tags, e := trackCorrectionInput(r)
		if e == nil {
			e = s.store.CorrectTrack(n, rev, tags, r.PostForm.Get("note"), true, true)
		}
		if e == nil {
			http.Redirect(w, r, jobURL(n), http.StatusSeeOther)
			return
		}
		p.Error, status = e.Error(), 400
		// Keep every submitted edit visible and escaped, even for repeated or
		// stale fields. Never attach stale edits to a newer approval's controls.
		p.CorrectionInputs = map[string][]string{}
		for key, values := range r.PostForm {
			if key != "csrf" {
				p.CorrectionInputs[key] = values
			}
		}
		if rev == j.Revision {
			for _, key := range []string{"TITLE", "ARTIST"} {
				p.Proposed[key] = r.PostForm.Get(key)
				if _, selected := tags[key]; selected {
					p.Chosen = append(p.Chosen, key)
				}
			}
			p.Note = r.PostForm.Get("note")
		}
	}
	if err = j.CanCorrectTrack(); err != nil {
		p.Blocked = err.Error()
	}
	s.render(w, p, status, "")
}
