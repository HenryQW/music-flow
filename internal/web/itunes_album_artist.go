package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) itunesAlbumArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if r.Method == http.MethodPost {
		values = r.PostForm
		if r.URL.RawQuery != "" {
			err = errors.New("submit only body fields")
		}
	}
	allowed := map[string]bool{"id": true}
	if r.Method == http.MethodPost {
		allowed = map[string]bool{"csrf": true, "id": true, "revision": true, "action": true, "binding": true, "order": true, "note": true, "language_note": true, "applicability_note": true, "credit_consent": true, "language_consent": true, "applicability_consent": true, "discard_consent": true}
	}
	for k, v := range values {
		if !allowed[k] || len(v) != 1 || !utf8.ValidString(v[0]) {
			err = errors.New("unknown, repeated or invalid album artist review field")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "Review iTunes album artist", CSRF: csrf, AlbumNote: values.Get("note"), AlbumLanguageNote: values.Get("language_note"), AlbumApplicabilityNote: values.Get("applicability_note")}
	if err == nil && r.Method == http.MethodPost {
		rev, e := strconv.Atoi(values.Get("revision"))
		if e != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision") {
			err = errors.New("choose a current revision")
		}
		if err == nil {
			switch values.Get("action") {
			case "save":
				err = s.store.ReviewITunesAlbumArtist(id, rev, values.Get("binding"), values.Get("order"), values.Get("note"), values.Get("language_note"), values.Get("applicability_note"), values.Get("credit_consent") == "yes", values.Get("language_consent") == "yes", values.Get("applicability_consent") == "yes")
			case "resolve":
				err = s.store.ResolveITunesAlbumArtist(id, rev, values.Get("order"))
			case "discard":
				err = s.store.DiscardITunesAlbumArtist(id, rev, values.Get("discard_consent") == "yes")
			default:
				err = errors.New("choose an album artist review action")
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/itunes-album-artist?id=%d", id), http.StatusSeeOther)
			return
		}
	}
	var evidenceErr error
	if idErr == nil {
		p.Job, idErr = s.store.Get(id)
		if idErr != nil {
			jobReadError(w, r, idErr)
			return
		}
		_, binding, artist, order, checkErr := s.store.ITunesAlbumArtistPage(id)
		p.ITunesEditionToken, p.AlbumArtist, p.AlbumOrder = binding, artist, strings.Join(order, "|")
		p.Settings.Priority = order
		evidenceErr = checkErr
		if checkErr != nil && err == nil {
			err = checkErr
		}
	}
	status := http.StatusOK
	switch {
	case errors.Is(evidenceErr, flow.ErrITunesAlbumRead):
		p.Error, status = "Cannot read saved jobs for iTunes album artist review.", http.StatusInternalServerError
	case errors.Is(evidenceErr, flow.ErrITunesAlbumSource):
		p.Error, status = "Cannot verify the current source or owned output. Check them before reviewing the album artist.", http.StatusConflict
	case err != nil:
		p.Error, status = err.Error(), http.StatusBadRequest
	}
	s.render(w, p, status, "")
}
