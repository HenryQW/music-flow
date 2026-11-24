package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) itunesEdition(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if r.Method == http.MethodPost {
		values = r.PostForm
		if r.URL.RawQuery != "" {
			err = errors.New("submit only body fields")
		}
	}
	allowed := map[string]bool{"id": true}
	if r.Method == http.MethodPost {
		allowed = map[string]bool{"csrf": true, "id": true, "revision": true, "action": true, "consent": true, "binding": true, "reference": true, "note": true}
	}
	for k, v := range values {
		if !allowed[k] || len(v) != 1 || !utf8.ValidString(v[0]) {
			err = errors.New("unknown, repeated or invalid eligibility field")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "iTunes edition eligibility", CSRF: csrf}
	if err == nil && r.Method == http.MethodPost {
		for _, k := range []string{"csrf", "id", "revision", "action", "consent"} {
			if len(values[k]) != 1 {
				err = errors.New("eligibility submission is incomplete")
			}
		}
		rev, parseErr := strconv.Atoi(values.Get("revision"))
		if parseErr != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision") || values.Get("consent") != "yes" {
			err = errors.New("choose a current review and give separate consent")
		}
		if err == nil {
			switch values.Get("action") {
			case "save":
				if len(values["binding"]) != 1 || len(values["reference"]) != 1 || len(values["note"]) != 1 {
					err = errors.New("independent written tracklist evidence is required")
				} else {
					err = s.store.SetITunesEditionDraft(id, rev, values.Get("binding"), values.Get("reference"), values.Get("note"), true)
				}
			case "discard":
				if len(values["binding"]) != 0 || len(values["reference"]) != 0 || len(values["note"]) != 0 {
					err = errors.New("discard cannot contain a replacement")
				} else {
					err = s.store.DiscardITunesEditionDraft(id, rev, true)
				}
			default:
				err = errors.New("choose save or discard")
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/itunes-edition?id=%d", id), http.StatusSeeOther)
			return
		}
	}
	if idErr == nil {
		p.Job, idErr = s.store.Get(id)
		if idErr != nil {
			jobReadError(w, r, idErr)
			return
		}
	}
	if err == nil && p.Job.ITunesEditionDraft() == nil {
		_, p.ITunesEditionToken, err = s.store.ITunesEditionReview(id)
	}
	status := http.StatusOK
	if err != nil {
		p.Error = err.Error()
		status = http.StatusBadRequest
	}
	s.render(w, p, status, "")
}
