package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

// The dedicated ordinary form has no editable supplier/provider values and
// cannot consume recording, membership, import or processing consent.
func (s *Server) editionReuse(w http.ResponseWriter, r *http.Request, csrf string) {
	refuse := func(err error) {
		s.render(w, Page{Error: err.Error(), InitialInputs: initialSubmitted(r)}, http.StatusBadRequest, "edition-reuse-error")
	}
	if r.Method == http.MethodGet {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 {
			http.Error(w, "Choose one explicit edition recipient.", 400)
			return
		}
		id, err := initialNumber(query, "id", 1)
		if err != nil {
			http.Error(w, "Choose one explicit edition recipient.", 400)
			return
		}
		p, err := s.store.EditionReuse(id)
		if err != nil {
			if errors.Is(err, flow.ErrEditionRecipientCapacity) {
				recovery, recoveryErr := s.store.EditionDiscardRecovery(id)
				if recoveryErr != nil {
					refuse(recoveryErr)
					return
				}
				s.render(w, Page{Title: "Edition-only discard recovery", CSRF: csrf, Job: recovery.Job, EditionRecovery: recovery}, 200, "edition-discard-recovery")
				return
			}
			http.Error(w, "Cannot read edition reuse evidence.", 400)
			return
		}
		s.render(w, Page{Title: "Edition-only reuse", CSRF: csrf, Job: p.Job, EditionReuse: p}, 200, "edition-reuse")
		return
	}
	if r.URL.RawQuery != "" {
		refuse(errors.New("edition reuse requires body-only form fields"))
		return
	}
	required := []string{"csrf", "id", "revision", "source", "token", "action"}
	allowed := map[string]bool{"occurrence": true, "applicability": true, "consent": true}
	for _, key := range required {
		allowed[key] = true
		if len(r.PostForm[key]) != 1 {
			refuse(errors.New("edition reuse fields are missing or repeated"))
			return
		}
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 || !utf8.ValidString(values[0]) {
			refuse(errors.New("edition reuse fields are unknown, repeated or invalid"))
			return
		}
	}
	id, err := initialNumber(r.PostForm, "id", 1)
	if err != nil {
		refuse(err)
		return
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev < 1 {
		refuse(errors.New("invalid edition review revision"))
		return
	}
	if r.PostForm.Get("consent") != "yes" {
		refuse(errors.New("edition reuse requires its separate explicit consent"))
		return
	}
	switch r.PostForm.Get("action") {
	case "save":
		if len(r.PostForm["occurrence"]) != 1 || len(r.PostForm["applicability"]) != 1 {
			refuse(errors.New("choose one explicit occurrence and record actual-edition applicability"))
			return
		}
		err = s.store.SaveEditionReuse(id, rev, r.PostForm.Get("source"), r.PostForm.Get("token"), r.PostForm.Get("occurrence"), r.PostForm.Get("applicability"), true)
	case "discard":
		if len(r.PostForm["occurrence"]) != 0 || len(r.PostForm["applicability"]) != 0 {
			refuse(errors.New("discard cannot also submit an edition selection"))
			return
		}
		err = s.store.DiscardEditionReuse(id, rev, r.PostForm.Get("source"), r.PostForm.Get("token"), true)
	default:
		err = errors.New("choose exactly one edition reuse save or discard action")
	}
	if err != nil {
		refuse(err)
		return
	}
	http.Redirect(w, r, "/review/edition?id="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}
