package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) itunesReleaseArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	const path = "/release/itunes-album-artist-refresh"
	release, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose one release.", 400)
		return
	}
	if r.Method == http.MethodGet {
		if len(r.URL.Query()) != 1 || len(r.URL.Query()["release"]) != 1 {
			http.Error(w, "Choose one release.", 400)
			return
		}
	} else {
		form := r.PostForm
		valid := false
		switch r.URL.Path {
		case path + "/observe":
			valid = validDateApplicationForm(r, "snapshot", "request_consent") && form.Get("snapshot") != ""
			if valid {
				err = s.store.ObserveITunesAlbumArtistRefresh(r.Context(), release, form.Get("snapshot"), form.Get("request_consent") == "yes")
			}
		case path + "/preview":
			valid = validDateApplicationForm(r, "attempt", "credit", "language", "applicability", "credit_consent", "language_consent", "applicability_consent")
			if valid {
				var attempt int64
				attempt, err = number(r, "attempt")
				if err == nil {
					_, err = s.store.PreviewITunesAlbumArtistRefresh(release, attempt, form.Get("credit"), form.Get("language"), form.Get("applicability"), form.Get("credit_consent") == "yes", form.Get("language_consent") == "yes", form.Get("applicability_consent") == "yes")
				}
			}
		case path + "/apply":
			valid = validDateApplicationForm(r, "preview", "token", "apply_consent")
			if valid {
				var preview int64
				preview, err = number(r, "preview")
				if err == nil {
					err = s.store.ApplyITunesAlbumArtistRefresh(release, preview, form.Get("token"), form.Get("apply_consent") == "yes")
				}
			}
		}
		if !valid {
			http.Error(w, "Invalid album artist form.", 400)
			return
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("%s?release=%d", path, release), http.StatusSeeOther)
			return
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, "The request was canceled or timed out. Reload to review saved evidence.", http.StatusRequestTimeout)
			return
		}
		if errors.Is(err, flow.ErrITunesAlbumOutcomeNotSaved) {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	p, readErr := s.store.ITunesAlbumArtistRefresh(release)
	if readErr != nil {
		log.Printf("read iTunes album artist review for release %d: %v (request error: %v)", release, readErr, err)
		http.Error(w, "Cannot read the saved iTunes album artist review. Check the server log for details.", http.StatusInternalServerError)
		return
	}
	page := Page{Title: "Refresh iTunes album artist", CSRF: csrf, ITunesReleaseArtist: p}
	status := http.StatusOK
	if err != nil {
		status, page.Error = http.StatusBadRequest, err.Error()
		if errors.Is(err, flow.ErrITunesReleaseArtistStorage) {
			log.Printf("iTunes album artist for release %d: %v", release, err)
			status, page.Error = http.StatusInternalServerError, "A storage error stopped this album artist request. Reload to check saved evidence before retrying; the server log has the details."
		}
		p.Preview = nil
		page.ITunesReleaseArtist = p
		// Keep typed evidence for the same displayed observation. Consent is never kept.
		if r.URL.Path == path+"/preview" && p.Latest != nil && r.PostForm.Get("attempt") == fmt.Sprint(p.Latest.Number) {
			page.CorrectionInputs = map[string][]string{}
			for _, key := range []string{"credit", "language", "applicability"} {
				page.CorrectionInputs[key] = r.PostForm[key]
			}
		}
	}
	s.render(w, page, status, "")
}
