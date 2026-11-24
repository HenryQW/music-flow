package web

import (
	"net/http"
	"net/url"
	"strconv"
)

func (s *Server) journalRecoveryView(csrf string, n int64) (Page, error) {
	j, tags, blocked, e := s.store.JournalRecovery(n)
	p := Page{Title: "Archive held journal", CSRF: csrf, Job: j, RecoveryTags: tags}
	if blocked != nil {
		p.Blocked = humanize(blocked.Error())
	}
	return p, e
}

func (s *Server) journalRecoveryPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, "Choose a held track.", 400)
		return
	}
	p, e := s.journalRecoveryView(csrf, n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	s.render(w, p, 200, "")
}

func (s *Server) archiveJournal(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	rev, revErr := strconv.Atoi(r.FormValue("revision"))
	if e != nil || revErr != nil {
		http.Error(w, "Invalid track or version. Reload the confirmation page.", 400)
		return
	}
	if e = s.store.ArchiveJournal(n, rev, r.FormValue("accept") == "yes"); e != nil {
		p, err := s.journalRecoveryView(csrf, n)
		if err != nil {
			jobReadError(w, r, err)
			return
		}
		p.Error = e.Error()
		s.render(w, p, 400, "")
		return
	}
	http.Redirect(w, r, "/jobs?notice="+url.QueryEscape("Journal archived. All files are kept; the track stays held. Nothing was queued. Check and retry is a separate action."), 303)
}
