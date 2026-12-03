package web

import (
	"fmt"
	"net/http"
	"strconv"
)

func (s *Server) publishedLRCLIBLyrics(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.URL.RawQuery != "" {
		http.Error(w, "Unexpected query string.", http.StatusBadRequest)
		return
	}
	for k, values := range r.PostForm {
		if (k != "csrf" && k != "id" && k != "revision" && k != "action" && k != "type" && k != "confirm") || len(values) != 1 {
			http.Error(w, "Invalid lyric refresh form.", http.StatusBadRequest)
			return
		}
	}
	n, err := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
	if err != nil || n <= 0 {
		http.Error(w, "Invalid track.", 400)
		return
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil {
		http.Error(w, "Invalid track version.", 400)
		return
	}
	switch r.PostForm.Get("action") {
	case "preview":
		if len(r.PostForm["type"]) != 0 || len(r.PostForm["confirm"]) != 0 {
			err = fmt.Errorf("invalid preview fields")
		} else {
			err = s.store.PreviewPublishedLRCLIBLyrics(r.Context(), n, rev)
		}
	case "apply":
		err = s.store.ApplyPublishedLRCLIBLyrics(n, rev, r.PostForm.Get("type"), r.PostForm.Get("confirm") == "yes")
	default:
		err = fmt.Errorf("choose a lyric refresh action")
	}
	if err != nil {
		p, e := s.lyricsView(csrf, n)
		if e != nil {
			jobReadError(w, r, e)
			return
		}
		p.Error = err.Error()
		s.render(w, p, 400, "")
		return
	}
	if r.PostForm.Get("action") == "apply" {
		http.Redirect(w, r, jobURLWithNotice(n, "Lyric refresh approved. A changed copy is queued for validation."), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lyrics?id=%d#lrclib-refresh", n), http.StatusSeeOther)
}

func (s *Server) lrclibLyrics(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.URL.RawQuery != "" {
		http.Error(w, "Unexpected query string.", 400)
		return
	}
	action := r.PostForm.Get("action")
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "source": true, "action": true}
	switch action {
	case "retrieve":
		for _, k := range []string{"record", "basis", "rights"} {
			allowed[k] = true
		}
	case "choose":
		for _, k := range []string{"type", "identity", "matches", "replace"} {
			allowed[k] = true
		}
	default:
		http.Error(w, "Choose one lyric action.", 400)
		return
	}
	for k, values := range r.PostForm {
		if !allowed[k] || len(values) != 1 {
			http.Error(w, "Invalid lyric form.", 400)
			return
		}
	}
	n, err := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
	if err != nil || n <= 0 {
		http.Error(w, "Invalid track.", 400)
		return
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil {
		http.Error(w, "Invalid review version.", 400)
		return
	}
	if action == "retrieve" {
		record, e := strconv.ParseInt(r.PostForm.Get("record"), 10, 64)
		if e != nil || record <= 0 {
			http.Error(w, "Invalid record.", 400)
			return
		}
		_, err = s.store.RetrieveLRCLIBLyrics(r.Context(), n, rev, r.PostForm.Get("source"), record, r.PostForm.Get("basis"), r.PostForm.Get("rights") == "yes")
	} else {
		err = s.store.ChooseLRCLIBLyrics(n, rev, r.PostForm.Get("source"), r.PostForm.Get("type"), r.PostForm.Get("identity"), r.PostForm.Get("matches") == "yes", r.PostForm.Get("replace") == "yes")
	}
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d#lrclib-lyrics", n), http.StatusSeeOther)
}
func (s *Server) lrclibSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#lrclib", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "lrclib_search"); err != nil {
			return rev, err
		}
		j, err := s.store.Get(id)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely: %w", err)
		}
		return s.store.SearchLRCLIB(r.Context(), id, rev, r.PostForm.Get("lrclib_search"), draft, true, matchTerms(r))
	})
}
