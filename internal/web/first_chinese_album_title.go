package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// firstChineseAlbumFields adds imported-title controls only to a preview.
func firstChineseAlbumFields(r *http.Request) (int, string, bool, error) {
	values := url.Values{}
	for key, value := range r.PostForm {
		values[key] = value
	}
	imported := values.Get("original_source") == "imported"
	for _, key := range []string{"original_source", "original_note", "nonmixed_note", "original_consent", "nonmixed_consent"} {
		if len(values[key]) > 1 || (!imported && len(values[key]) != 0) {
			return 0, "", false, errors.New("invalid imported album review fields")
		}
		delete(values, key)
	}
	copy := *r
	copy.PostForm = values
	rev, action, err := firstChineseFields(&copy)
	if err == nil && imported && (action != "preview" || len(r.PostForm["original_note"]) != 1 || len(r.PostForm["nonmixed_note"]) != 1) {
		err = errors.New("invalid imported album preview fields")
	}
	return rev, action, imported, err
}

func (s *Server) firstChineseAlbumTitlePage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Convert first album title", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, action, imported, e := firstChineseAlbumFields(r)
		if e == nil {
			switch action {
			case "preview":
				if imported {
					e = s.store.PreviewImportedChineseAlbumTitle(r.Context(), n, rev, r.PostForm.Get("original_note"), r.PostForm.Get("nonmixed_note"), r.PostForm.Get("original_consent") == "yes", r.PostForm.Get("nonmixed_consent") == "yes", r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
				} else {
					e = s.store.PreviewFirstChineseAlbumTitle(r.Context(), n, rev, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
				}
			case "save":
				e = s.store.SaveFirstChineseAlbumTitle(n, rev, r.PostForm.Get("accept") == "yes")
			case "discard":
				e = s.store.DiscardFirstChineseAlbumTitle(n, rev, r.PostForm.Get("accept") == "yes")
			}
		}
		if e == nil {
			target := "/review/convert-album-title?id=" + strconv.FormatInt(n, 10)
			if action == "save" || action == "discard" {
				target = "/review?id=" + strconv.FormatInt(n, 10)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		p.Error, p.Note, status = e.Error(), r.PostForm.Get("evidence"), http.StatusBadRequest
		p.AlbumNote, p.AlbumLanguageNote = r.PostForm.Get("original_note"), r.PostForm.Get("nonmixed_note")
		if current, e := s.store.Get(n); e == nil {
			p.Job = current
		}
	}
	p.Settings = s.store.Settings()
	s.render(w, p, status, "")
}
