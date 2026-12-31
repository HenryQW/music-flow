package web

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

type matchHistoryPage struct {
	Title    string
	Job      flow.Job
	Entries  []flow.AutoMatchHistoryEntry
	Before   int64
	Next     int64
	CSRF     string
	NoSignIn bool
	// The navigation shows the number of songs that wait in Review.
	HasCounts bool
	Counts    flow.SongCounts
}

func (s *Server) reuseMatchHistory(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.URL.RawQuery != "" || len(r.PostForm) != 5 {
		http.Error(w, "Invalid saved search request.", http.StatusBadRequest)
		return
	}
	for _, key := range []string{"csrf", "id", "revision", "history", "search"} {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, "Invalid saved search request.", http.StatusBadRequest)
			return
		}
	}
	job, e1 := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
	revision, e2 := strconv.Atoi(r.PostForm.Get("revision"))
	history, e3 := strconv.ParseInt(r.PostForm.Get("history"), 10, 64)
	index, e4 := strconv.Atoi(r.PostForm.Get("search"))
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || job <= 0 || revision < 1 || history <= 0 || index < 0 {
		http.Error(w, "Invalid saved search request.", http.StatusBadRequest)
		return
	}
	if err := s.store.ReuseAutoMatchSearch(job, revision, history, index); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d#manual-match", job), http.StatusSeeOther)
}

func (s *Server) matchHistory(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["id"]) != 1 || len(query) > 2 {
		http.Error(w, "Invalid match history query.", http.StatusBadRequest)
		return
	}
	jobID, err := strconv.ParseInt(query.Get("id"), 10, 64)
	if err != nil || jobID <= 0 {
		http.Error(w, "Invalid job number.", http.StatusBadRequest)
		return
	}
	var before int64
	if values, ok := query["before"]; ok {
		if len(values) != 1 {
			http.Error(w, "Invalid match history cursor.", http.StatusBadRequest)
			return
		}
		before, err = strconv.ParseInt(values[0], 10, 64)
		if err != nil || before <= 0 {
			http.Error(w, "Invalid match history cursor.", http.StatusBadRequest)
			return
		}
	} else if len(query) != 1 {
		http.Error(w, "Invalid match history query.", http.StatusBadRequest)
		return
	}
	job, entries, older, err := s.store.AutoMatchHistory(jobID, before)
	if err != nil {
		if jobReadStatus(err) == http.StatusNotFound {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Cannot read match history.", http.StatusInternalServerError)
		}
		return
	}
	page := matchHistoryPage{Title: "History", Job: job, Entries: entries, Before: before, CSRF: csrf, NoSignIn: s.noSignIn}
	page.Counts, page.HasCounts = s.navigationCounts()
	if older && len(entries) > 0 {
		page.Next = entries[len(entries)-1].ID
	}
	var output bytes.Buffer
	if err := s.templates.ExecuteTemplate(&output, "match-history-page", page); err != nil {
		http.Error(w, "Cannot render match history.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Vary", "HX-Request, HX-Request-Type")
	_, _ = w.Write(output.Bytes())
}
