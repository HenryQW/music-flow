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

func (s *Server) itunesAlbum(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if r.Method == http.MethodPost {
		values = r.PostForm
		if r.URL.RawQuery != "" {
			err = errors.New("submit only body fields")
		}
	}
	allowed := map[string]bool{"id": true}
	if r.Method == http.MethodPost {
		allowed = map[string]bool{"csrf": true, "id": true, "revision": true, "action": true, "binding": true, "order": true, "note": true, "language_note": true, "title_consent": true, "language_consent": true, "discard_consent": true}
	}
	for k, v := range values {
		if !allowed[k] || len(v) != 1 || !utf8.ValidString(v[0]) {
			err = errors.New("unknown, repeated or invalid album review field")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "Review iTunes album", CSRF: csrf, AlbumNote: values.Get("note"), AlbumLanguageNote: values.Get("language_note")}
	if err == nil && r.Method == http.MethodPost {
		rev, e := strconv.Atoi(values.Get("revision"))
		if e != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision") {
			err = errors.New("choose a current revision")
		}
		if err == nil {
			switch values.Get("action") {
			case "save":
				err = s.store.ReviewITunesAlbum(id, rev, values.Get("binding"), values.Get("order"), values.Get("note"), values.Get("language_note"), values.Get("title_consent") == "yes", values.Get("language_consent") == "yes")
			case "resolve":
				err = s.store.ResolveITunesAlbum(id, rev, values.Get("order"))
			case "discard":
				err = s.store.DiscardITunesAlbum(id, rev, values.Get("discard_consent") == "yes")
			default:
				err = errors.New("choose an album review action")
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/itunes-album?id=%d", id), http.StatusSeeOther)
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
		_, binding, title, order, checkErr := s.store.ITunesAlbumPage(id)
		p.ITunesEditionToken, p.AlbumTitle, p.AlbumOrder = binding, title, strings.Join(order, "|")
		p.Settings.Priority = order
		evidenceErr = checkErr
		if checkErr != nil && err == nil {
			err = checkErr
		}
	}
	status := http.StatusOK
	switch {
	case errors.Is(evidenceErr, flow.ErrITunesAlbumRead):
		p.Error, status = "Cannot read saved jobs for iTunes album review.", http.StatusInternalServerError
	case errors.Is(evidenceErr, flow.ErrITunesAlbumSource):
		p.Error, status = "Cannot verify the current source. Check the source and scan it again before reviewing the album.", http.StatusConflict
	case err != nil:
		p.Error, status = err.Error(), http.StatusBadRequest
	}
	s.render(w, p, status, "")
}
