package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) albumTitleFallbackView(w http.ResponseWriter, csrf string, release int64, message string, hidePreview bool, status int) {
	page, err := s.store.AlbumTitleFallback(release)
	if err != nil {
		log.Printf("read iTunes album fallback for release %d: %v", release, err)
		http.Error(w, "Cannot safely read the saved iTunes album fallback evidence. Check the server log for details.", http.StatusInternalServerError)
		return
	}
	if hidePreview {
		page.Preview = nil
	}
	s.render(w, Page{Title: "iTunes album fallback", CSRF: csrf, AlbumTitleFallback: page, Error: message}, status, "")
}

// albumTitleFallbackRefusal shows a request refusal. A storage failure is
// logged; the response names no database detail.
func (s *Server) albumTitleFallbackRefusal(w http.ResponseWriter, r *http.Request, csrf string, release int64, err error, suffix string, hidePreview bool) {
	if errors.Is(err, flow.ErrAlbumTitleFallbackOutcomeNotSaved) {
		log.Printf("iTunes album fallback outcome for release %d: %v", release, err)
		http.Error(w, flow.ErrAlbumTitleFallbackOutcomeNotSaved.Error()+". Reload to check saved evidence; the server log has the details.", http.StatusInternalServerError)
		return
	}
	if r.Context().Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		http.Error(w, "The request was canceled or timed out. Reload to review saved evidence.", http.StatusRequestTimeout)
		return
	}
	if errors.Is(err, flow.ErrAlbumTitleFallbackStorage) {
		log.Printf("iTunes album fallback for release %d: %v", release, err)
		s.albumTitleFallbackView(w, csrf, release, "A storage error stopped this iTunes album fallback action. Reload to check saved evidence before retrying; the server log has the details.", hidePreview, http.StatusInternalServerError)
		return
	}
	s.albumTitleFallbackView(w, csrf, release, err.Error()+suffix, hidePreview, http.StatusBadRequest)
}

func (s *Server) albumTitleFallback(w http.ResponseWriter, r *http.Request, csrf string) {
	if len(r.URL.Query()) != 1 || len(r.URL.Query()["release"]) != 1 {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	s.albumTitleFallbackView(w, csrf, release, "", false, http.StatusOK)
}

// Each consent is a separate affirmative checkbox. An unchecked box is absent
// from the form, so the store refuses the action without a write.
func (s *Server) observeAlbumTitleFallback(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "snapshot", "request_consent") || r.PostForm.Get("snapshot") == "" {
		http.Error(w, "Choose one release and request.", http.StatusBadRequest)
		return
	}
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", http.StatusBadRequest)
		return
	}
	err = s.store.ObserveAlbumTitleFallback(r.Context(), release, r.PostForm.Get("snapshot"), r.PostForm.Get("request_consent") == "yes")
	if err != nil {
		s.albumTitleFallbackRefusal(w, r, csrf, release, err, "", false)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/album-title-fallback?release=%d", release), http.StatusSeeOther)
}

func (s *Server) previewAlbumTitleFallback(w http.ResponseWriter, r *http.Request, csrf string) {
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
		form := r.PostForm
		_, err = s.store.PreviewAlbumTitleFallback(release, attempt, form.Get("title_note"), form.Get("nonmixed_note"), form.Get("title_consent") == "yes", form.Get("nonmixed_consent") == "yes")
	}
	if err != nil {
		s.albumTitleFallbackRefusal(w, r, csrf, release, err, " An earlier preview may remain active. Reload before applying.", true)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/album-title-fallback?release=%d#preview", release), http.StatusSeeOther)
}

func (s *Server) applyAlbumTitleFallback(w http.ResponseWriter, r *http.Request, csrf string) {
	if !validDateApplicationForm(r, "preview", "apply_consent") || len(r.PostForm["preview"]) != 1 {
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
		err = s.store.ApplyAlbumTitleFallback(release, preview, r.PostForm.Get("apply_consent") == "yes")
	}
	if err != nil {
		s.albumTitleFallbackRefusal(w, r, csrf, release, err, "", false)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/album-title-fallback?release=%d", release), http.StatusSeeOther)
}
