package web

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) classificationDraft(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#classification-draft", func(n int64, rev int, draft map[string]string) (int, error) {
		for _, key := range append([]string{"csrf", "id", "revision", "classification_source", "classification_action", "note"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("classification review field %s is missing or repeated; reload the review", key)
			}
		}
		for _, field := range []struct{ key, label string }{
			{"classification_result", "result"}, {"classification_reference", "reference"}, {"classification_note", "reasoning"},
		} {
			if len(r.PostForm[field.key]) != 1 {
				return rev, fmt.Errorf("classification %s is missing or repeated", field.label)
			}
		}
		action := r.PostForm.Get("classification_action")
		if action != "save" && action != "discard" {
			return rev, errors.New("choose save or discard for the classification draft")
		}
		if len(r.PostForm["classification_accept"]) != 1 || r.PostForm.Get("classification_accept") != "yes" {
			return rev, errors.New("classification consent is required once for this separate draft action")
		}
		for key, values := range r.PostForm {
			if key != "relationship_field" && key != "release_field" && len(values) != 1 {
				return rev, fmt.Errorf("classification review field %s is repeated; submit each field once", key)
			}
		}
		j, err := s.store.Get(n)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely; correct them before the classification action: %w", err)
		}
		err = s.store.SetClassificationDraft(n, rev, r.PostForm.Get("classification_source"), draft, action == "save",
			r.PostForm.Get("classification_result"), r.PostForm.Get("classification_reference"), r.PostForm.Get("classification_note"), true)
		if err == nil {
			rev++
		}
		return rev, err
	})
}
