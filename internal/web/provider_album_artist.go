package web

import (
	"fmt"
	"net/http"
)

func (s *Server) providerAlbumArtistView(w http.ResponseWriter, csrf string, release int64, message string, hidePreview bool, status int) {
	page, err := s.store.ProviderAlbumArtist(release)
	if err != nil {
		http.Error(w, "Cannot safely read MusicBrainz ALBUMARTIST evidence: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if hidePreview {
		page.Preview = nil
	}
	s.render(w, Page{Title: "Refresh MusicBrainz album artist", CSRF: csrf, ProviderAlbumArtist: page, Error: message}, status, "")
}

func (s *Server) providerAlbumArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.URL.Query()) != 1 || len(r.URL.Query()["release"]) != 1 {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	s.providerAlbumArtistView(w, csrf, release, "", false, http.StatusOK)
}

func (s *Server) previewProviderAlbumArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "attempt", "credit_note", "nonmixed_note", "nonclassical_note", "credit_consent", "nonmixed_consent", "nonclassical_consent") || len(r.PostForm["attempt"]) != 1 || len(r.PostForm["credit_note"]) != 1 || len(r.PostForm["nonmixed_note"]) != 1 || len(r.PostForm["nonclassical_note"]) != 1 {
		http.Error(w, "Choose one observation and supply separate evidence.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	attempt, err := number(r, "attempt")
	if err == nil {
		_, err = s.store.PreviewProviderAlbumArtist(release, attempt, r.PostForm.Get("credit_note"), r.PostForm.Get("nonmixed_note"), r.PostForm.Get("nonclassical_note"), len(r.PostForm["credit_consent"]) == 1 && r.PostForm.Get("credit_consent") == "yes", len(r.PostForm["nonmixed_consent"]) == 1 && r.PostForm.Get("nonmixed_consent") == "yes", len(r.PostForm["nonclassical_consent"]) == 1 && r.PostForm.Get("nonclassical_consent") == "yes")
	}
	if err != nil {
		s.providerAlbumArtistView(w, csrf, release, err.Error()+" An earlier preview may remain active. Reload before applying.", true, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/album-artist-refresh?release=%d#artist-preview", release), http.StatusSeeOther)
}

func (s *Server) applyProviderAlbumArtist(w http.ResponseWriter, r *http.Request, csrf string) {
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
		err = s.store.ApplyProviderAlbumArtist(release, preview, len(r.PostForm["consent"]) == 1 && r.PostForm.Get("consent") == "yes")
	}
	if err != nil {
		s.providerAlbumArtistView(w, csrf, release, err.Error(), false, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/album-artist-refresh?release=%d", release), http.StatusSeeOther)
}
