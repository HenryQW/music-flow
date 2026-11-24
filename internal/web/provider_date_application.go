package web

import (
	"fmt"
	"net/http"
)

func (s *Server) providerDateApplicationView(w http.ResponseWriter, csrf string, release int64, message string, hidePreview bool, status int) {
	application, err := s.store.ProviderDateApplication(release)
	if err != nil {
		http.Error(w, "Cannot safely read MusicBrainz DATE application evidence: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if hidePreview {
		application.Preview = nil
	}
	s.render(w, Page{Title: "Apply MusicBrainz date", CSRF: csrf, ProviderDateApplication: application, Error: message}, status, "")
}

func (s *Server) providerDateApplication(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.URL.Query()) != 1 || len(r.URL.Query()["release"]) != 1 {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	s.providerDateApplicationView(w, csrf, release, "", false, http.StatusOK)
}

func validDateApplicationForm(r *http.Request, keys ...string) bool {
	if r.URL.RawQuery != "" {
		return false
	}
	allowed := map[string]bool{"csrf": true, "release": true}
	for _, key := range keys {
		allowed[key] = true
	}
	for k, v := range r.PostForm {
		if !allowed[k] || len(v) != 1 {
			return false
		}
	}
	return len(r.PostForm["csrf"]) == 1 && len(r.PostForm["release"]) == 1
}

func (s *Server) previewProviderDate(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "generation") || len(r.PostForm["generation"]) != 1 {
		http.Error(w, "Choose one retained observation.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	generation, err := number(r, "generation")
	if err == nil {
		_, err = s.store.PreviewProviderDate(release, generation)
	}
	if err != nil {
		s.providerDateApplicationView(w, csrf, release, err.Error()+" An earlier preview may remain active. Reload before approving.", true, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/date-application?release=%d#preview", release), http.StatusSeeOther)
}

func (s *Server) applyProviderDate(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "preview", "consent") || len(r.PostForm["preview"]) != 1 {
		http.Error(w, "Choose one preview and consent.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	preview, err := number(r, "preview")
	if err == nil {
		err = s.store.ApplyProviderDate(release, preview, len(r.PostForm["consent"]) == 1 && r.PostForm.Get("consent") == "yes")
	}
	if err != nil {
		s.providerDateApplicationView(w, csrf, release, err.Error(), false, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/date-application?release=%d", release), http.StatusSeeOther)
}
