package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const releasePreviewWarning = "Existing previews may remain active; check them before approving."

func releasePreviewRequest(path string) bool {
	return path == "/release/correct" || path == "/release/correct-date" || path == "/release/convert-album" || path == "/release/convert-album-artist"
}

func albumConversionForm(r *http.Request, allowed map[string]bool) error {
	if r.URL.RawQuery != "" {
		return errors.New("conversion form must not include query fields")
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			return errors.New("conversion form contains an unexpected or repeated field")
		}
	}
	for _, key := range []string{"csrf", "release"} {
		if len(r.PostForm[key]) != 1 {
			return errors.New("conversion form is incomplete")
		}
	}
	return nil
}

func (s *Server) previewChineseAlbum(w http.ResponseWriter, r *http.Request, csrf string) {
	s.previewChineseRelease(w, r, csrf, false)
}

func (s *Server) previewChineseAlbumArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	s.previewChineseRelease(w, r, csrf, true)
}

func (s *Server) previewChineseRelease(w http.ResponseWriter, r *http.Request, csrf string, artist bool) {
	n, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose a release. "+releasePreviewWarning, http.StatusBadRequest)
		return
	}
	ambiguous := len(r.PostForm["release"]) != 1 || r.URL.RawQuery != ""
	allowed := map[string]bool{"csrf": true, "release": true, "evidence": true, "chinese": true}
	if artist {
		allowed["index"] = true
		allowed["displayed"] = true
	}
	if err = albumConversionForm(r, allowed); err == nil {
		if artist {
			index := -1
			value := r.PostForm.Get("index")
			if len(value) > 0 && len(value) <= 10 {
				if parsed, parseErr := strconv.ParseUint(value, 10, 31); parseErr == nil {
					index = int(parsed)
				}
			}
			err = s.store.PreviewChineseAlbumArtistConversion(r.Context(), n, index, r.PostForm.Get("displayed"), r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
		} else {
			err = s.store.PreviewChineseAlbumConversion(r.Context(), n, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
		}
	} else if len(r.PostForm["release"]) == 1 {
		// A uniquely identified replacement retires only its own old preview.
		postRelease, parseErr := strconv.ParseInt(r.PostForm.Get("release"), 10, 64)
		if parseErr == nil && postRelease == n {
			if retireErr := s.store.SupersedeCorrectionPreview(n); retireErr != nil {
				err = errors.Join(err, fmt.Errorf("cannot retire earlier preview; it may remain active: %w", retireErr))
			}
		}
	}
	if err != nil {
		p, e := s.correctionView(csrf, n, nil)
		if e != nil {
			http.Error(w, "Cannot read the release or confirm that the earlier preview was retired. An earlier preview may remain active; reload before approving.", http.StatusInternalServerError)
			return
		}
		p.Error = err.Error()
		if ambiguous || p.Correction.Preview != nil {
			p.Error += " " + releasePreviewWarning
		}
		// A rejected replacement request must not offer an older preview.
		p.Correction.Preview = nil
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/correct?release=%d#preview", n), http.StatusSeeOther)
}

func (s *Server) applyChineseAlbum(w http.ResponseWriter, r *http.Request, csrf string) {
	s.applyChineseRelease(w, r, csrf, false)
}

func (s *Server) applyChineseAlbumArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	s.applyChineseRelease(w, r, csrf, true)
}

func (s *Server) applyChineseRelease(w http.ResponseWriter, r *http.Request, csrf string, artist bool) {
	n, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose a release.", http.StatusBadRequest)
		return
	}
	if err = albumConversionForm(r, map[string]bool{"csrf": true, "release": true, "preview": true, "note": true, "credit": true, "accept": true}); err == nil {
		var preview int64
		preview, err = number(r, "preview")
		if err == nil {
			if artist {
				err = s.store.ApplyChineseAlbumArtistConversion(n, preview, r.PostForm.Get("note"), r.PostForm.Get("credit") == "yes", r.PostForm.Get("accept") == "yes")
			} else {
				err = s.store.ApplyChineseAlbumConversion(n, preview, r.PostForm.Get("note"), r.PostForm.Get("credit") == "yes", r.PostForm.Get("accept") == "yes")
			}
		}
	}
	if err != nil {
		p, e := s.correctionView(csrf, n, nil)
		if e != nil {
			releaseReadError(w, r, e)
			return
		}
		p.Error, p.Note = err.Error(), r.PostForm.Get("note")
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	message := "Release-wide album conversion approved. Published members are queued for validated replacement."
	if artist {
		message = "Release-wide album artist conversion approved. Published members are queued for validated replacement."
	}
	http.Redirect(w, r, "/releases?notice="+url.QueryEscape(message), http.StatusSeeOther)
}
