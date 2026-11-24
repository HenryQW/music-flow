package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"
)

func firstAlbumArtistConversionFields(r *http.Request) (int, string, error) {
	extra := map[string]bool{"credit_evidence": true, "non_mixed_evidence": true, "applicability_evidence": true, "credit_consent": true, "non_mixed_consent": true, "applicability_consent": true}
	copyRequest := *r
	copyRequest.PostForm = make(url.Values, len(r.PostForm))
	for key, values := range r.PostForm {
		if extra[key] {
			if len(values) != 1 || !utf8.ValidString(values[0]) {
				return 0, "", errors.New("repeated imported credit field")
			}
			continue
		}
		copyRequest.PostForm[key] = values
	}
	rev, action, err := firstArtistConversionFields(&copyRequest)
	if err != nil {
		return rev, action, err
	}
	if action != "preview" {
		for key := range extra {
			if len(r.PostForm[key]) != 0 {
				return 0, "", errors.New("unexpected imported credit field")
			}
		}
	}
	return rev, action, nil
}

func (s *Server) firstChineseAlbumArtistPage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Convert first album artist", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, action, e := firstAlbumArtistConversionFields(r)
		if e == nil {
			switch action {
			case "preview":
				index, parseErr := strconv.Atoi(r.PostForm.Get("index"))
				if parseErr != nil {
					index = -1
				}
				if j.RecordingAlbumArtistChoice() == nil && j.ITunesAlbumArtistReview() == nil {
					e = s.store.PreviewImportedFirstChineseAlbumArtist(r.Context(), n, rev, index, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes", r.PostForm.Get("credit_evidence"), r.PostForm.Get("non_mixed_evidence"), r.PostForm.Get("applicability_evidence"), r.PostForm.Get("credit_consent") == "yes", r.PostForm.Get("non_mixed_consent") == "yes", r.PostForm.Get("applicability_consent") == "yes")
				} else {
					for _, key := range []string{"credit_evidence", "non_mixed_evidence", "applicability_evidence", "credit_consent", "non_mixed_consent", "applicability_consent"} {
						if _, present := r.PostForm[key]; present {
							e = errors.New("imported credit review fields do not apply to this provider")
						}
					}
					if e == nil {
						e = s.store.PreviewFirstChineseAlbumArtist(r.Context(), n, rev, index, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
					}
				}
			case "save":
				e = s.store.SaveFirstChineseAlbumArtist(n, rev, r.PostForm.Get("accept") == "yes")
			case "discard":
				e = s.store.DiscardFirstChineseAlbumArtist(n, rev, r.PostForm.Get("accept") == "yes")
			}
		}
		if e == nil {
			target := "/review/convert-album-artist?id=" + strconv.FormatInt(n, 10)
			if action == "save" || action == "discard" {
				target = "/review?id=" + strconv.FormatInt(n, 10)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		p.Error, status = e.Error(), http.StatusBadRequest
		if action == "preview" {
			p.Note = r.PostForm.Get("evidence")
		}
		if current, getErr := s.store.Get(n); getErr == nil {
			j = current
			p.Job = current
		}
	}
	s.render(w, p, status, "")
}
