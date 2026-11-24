package web

import (
	"fmt"
	"net/http"
	"strconv"
)

func (s *Server) lyricPolicyPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, "Choose a track.", 400)
		return
	}
	p := Page{Title: "Lyric content policy", CSRF: csrf, Notice: r.URL.Query().Get("notice")}
	withdraw := r.URL.Path == "/lyrics/policy/withdraw-instrumental"
	status := 200
	if r.Method == http.MethodPost {
		for _, key := range []string{"csrf", "id", "revision", "preview"} {
			if len(r.PostForm[key]) != 1 {
				p.Error = fmt.Sprintf("Field %s is missing or repeated; reload the lyric policy preview.", key)
				break
			}
		}
		rev, err := strconv.Atoi(r.PostForm.Get("revision"))
		if p.Error == "" && err != nil {
			p.Error = "Invalid track version. Reload the lyric policy preview."
		}
		if p.Error == "" {
			if withdraw {
				consent := len(r.PostForm["withdraw_accept"]) == 1 && r.PostForm.Get("withdraw_accept") == "yes"
				e = s.store.WithdrawConflictingInstrumental(n, rev, r.PostForm.Get("preview"), consent)
			} else {
				consent := len(r.PostForm["accept"]) == 1 && r.PostForm.Get("accept") == "yes"
				e = s.store.ConfirmLyricPolicy(n, rev, r.PostForm.Get("preview"), consent)
			}
			if e != nil {
				p.Error = e.Error()
			}
		}
		if p.Error == "" {
			if withdraw {
				http.Redirect(w, r, fmt.Sprintf("/lyrics/policy?id=%d&notice=Conflicting+instrumental+decision+withdrawn.+Old+evidence+retained.+Lyric+refresh+cleared.+Policy+and+source+approval+remain+separate.+No+files+changed+or+work+queued.", n), 303)
				return
			}
			http.Redirect(w, r, "/jobs?notice=Earlier+saved+lyric+policy+confirmed.+Current-source+approval+and+identity+stay+unchanged.+No+files+changed+or+work+queued.+Source+approval+and+retry+remain+separate.", 303)
			return
		}
		status = 400
	}
	preview, e := s.store.PreviewLyricPolicy(n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	p.Job, p.LyricPolicy, p.Blocked = preview.Job, preview, preview.Blocked
	s.render(w, p, status, "")
}
