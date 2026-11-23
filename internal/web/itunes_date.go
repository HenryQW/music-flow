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

func (s *Server) itunesDate(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if r.Method == http.MethodPost {
		values = r.PostForm
		if r.URL.RawQuery != "" {
			err = errors.New("submit only body fields")
		}
	}
	allowed := map[string]bool{"id": true}
	if r.Method == http.MethodPost {
		allowed = map[string]bool{"csrf": true, "id": true, "revision": true, "action": true, "binding": true, "order": true, "note": true, "consent": true}
	}
	for k, v := range values {
		if !allowed[k] || len(v) != 1 || !utf8.ValidString(v[0]) {
			err = errors.New("unknown, repeated or invalid date review field")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "Review iTunes date", CSRF: csrf, ITunesDateNote: values.Get("note")}
	if err == nil && r.Method == http.MethodPost {
		rev, e := strconv.Atoi(values.Get("revision"))
		if e != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision") {
			err = errors.New("choose a current revision")
		}
		if err == nil {
			switch values.Get("action") {
			case "save":
				err = s.store.ReviewITunesDate(id, rev, values.Get("binding"), values.Get("note"), values.Get("consent") == "yes")
			case "resolve":
				err = s.store.ResolveITunesDates(id, rev, values.Get("order"), values.Get("consent") == "yes")
			case "discard":
				err = s.store.DiscardITunesDate(id, rev, values.Get("consent") == "yes")
			default:
				err = errors.New("choose a date review action")
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/itunes-date?id=%d", id), http.StatusSeeOther)
			return
		}
	}
	if idErr == nil {
		p.Job, idErr = s.store.Get(id)
		if idErr != nil {
			jobReadError(w, r, idErr)
			return
		}
		_, binding, timestamp, day, order, checkErr := s.store.ITunesDatePage(id)
		p.ITunesEditionToken, p.ITunesDateTimestamp, p.ITunesDateDay = binding, timestamp, day
		p.ITunesDateOrder, p.Settings.Priority = strings.Join(order, "|"), order
		if checkErr != nil && err == nil {
			err = checkErr
		}
	}
	status := http.StatusOK
	if err != nil {
		p.Error, status = err.Error(), http.StatusBadRequest
	}
	s.render(w, p, status, "")
}
