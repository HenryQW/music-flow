package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) itunesAlbumRefreshView(w http.ResponseWriter, csrf string, release int64, message string, hidePreview bool, status int) {
	page, err := s.store.ITunesAlbumRefresh(release)
	if err != nil {
		http.Error(w, "Cannot safely read iTunes ALBUM evidence: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if hidePreview {
		page.Preview = nil
	}
	s.render(w, Page{Title: "Refresh iTunes album", CSRF: csrf, ITunesAlbumRefresh: page, Error: message}, status, "")
}

func (s *Server) itunesAlbumRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.URL.Query()) != 1 || len(r.URL.Query()["release"]) != 1 {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	s.itunesAlbumRefreshView(w, csrf, release, "", false, http.StatusOK)
}

func (s *Server) observeITunesAlbumRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "snapshot", "consent") || len(r.PostForm["snapshot"]) != 1 {
		http.Error(w, "Choose one release and request.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	err = s.store.ObserveITunesAlbumRefresh(r.Context(), release, r.PostForm.Get("snapshot"), len(r.PostForm["consent"]) == 1 && r.PostForm.Get("consent") == "yes")
	if err == nil {
		http.Redirect(w, r, fmt.Sprintf("/release/itunes-album-refresh?release=%d", release), http.StatusSeeOther)
		return
	}
	if errors.Is(err, flow.ErrITunesAlbumOutcomeNotSaved) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Context().Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		http.Error(w, "The request was canceled or timed out. Reload to review saved evidence.", http.StatusRequestTimeout)
		return
	}
	s.itunesAlbumRefreshView(w, csrf, release, err.Error(), false, http.StatusBadRequest)
}

func (s *Server) previewITunesAlbumRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "attempt", "title_note", "nonmixed_note", "title_consent", "nonmixed_consent") || len(r.PostForm["attempt"]) != 1 || len(r.PostForm["title_note"]) != 1 || len(r.PostForm["nonmixed_note"]) != 1 {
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
		_, err = s.store.PreviewITunesAlbumRefresh(release, attempt, r.PostForm.Get("title_note"), r.PostForm.Get("nonmixed_note"), len(r.PostForm["title_consent"]) == 1 && r.PostForm.Get("title_consent") == "yes", len(r.PostForm["nonmixed_consent"]) == 1 && r.PostForm.Get("nonmixed_consent") == "yes")
	}
	if err != nil {
		s.itunesAlbumRefreshView(w, csrf, release, err.Error()+" An earlier preview may remain active. Reload before applying.", true, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/itunes-album-refresh?release=%d#preview", release), http.StatusSeeOther)
}

func (s *Server) applyITunesAlbumRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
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
		err = s.store.ApplyITunesAlbumRefresh(release, preview, len(r.PostForm["consent"]) == 1 && r.PostForm.Get("consent") == "yes")
	}
	if err != nil {
		s.itunesAlbumRefreshView(w, csrf, release, err.Error(), false, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/itunes-album-refresh?release=%d", release), http.StatusSeeOther)
}
