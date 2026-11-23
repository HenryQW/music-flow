package web

import (
	"fmt"
	"net/http"
	"net/url"
)

func (s *Server) previewDateCorrection(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.PostForm["release"]) != 1 || r.URL.Query().Has("release") || len(r.PostForm["date"]) != 1 {
		http.Error(w, "Choose one release and date. "+releasePreviewWarning, http.StatusBadRequest)
		return
	}
	n, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose a release. "+releasePreviewWarning, 400)
		return
	}
	if err = s.store.PreviewDateCorrection(n, r.PostForm.Get("date")); err != nil {
		p, e := s.correctionView(csrf, n, nil)
		if e != nil {
			http.Error(w, "Cannot read the release.", 500)
			return
		}
		p.Error = err.Error() + " An earlier preview may remain active; reload before approving."
		p.Correction.Preview = nil
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/correct?release=%d#preview", n), 303)
}

func (s *Server) applyDateCorrection(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.PostForm["release"]) != 1 || len(r.PostForm["preview"]) != 1 || len(r.PostForm["date"]) != 1 || len(r.PostForm["note"]) != 1 || r.URL.Query().Has("release") || r.URL.Query().Has("preview") {
		http.Error(w, "Invalid date correction request.", 400)
		return
	}
	n, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose a release.", 400)
		return
	}
	preview, err := number(r, "preview")
	if err == nil {
		err = s.store.ApplyDateCorrection(n, preview, r.PostForm.Get("date"), r.PostForm.Get("note"), len(r.PostForm["edition"]) == 1 && r.PostForm.Get("edition") == "yes", len(r.PostForm["accept"]) == 1 && r.PostForm.Get("accept") == "yes")
	}
	if err != nil {
		p, e := s.correctionView(csrf, n, nil)
		if e != nil {
			http.Error(w, "Cannot read the release.", 500)
			return
		}
		p.Error, p.Note = err.Error(), r.PostForm.Get("note")
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/releases?notice="+url.QueryEscape("Release-wide DATE correction approved. Published members are queued for validated replacement."), 303)
}
