package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) releaseValues(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#release-values", func(n int64, rev int, draft map[string]string) (int, error) {
		required := append([]string{"csrf", "id", "revision", "release_source", "release_action", "note"}, flow.Core...)
		for _, key := range required {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("release review field %s is missing or repeated; reload the review", key)
			}
		}
		// Other controls belong to the same ordinary Review form. They are
		// retained, not interpreted as approval or release consent here.
		for key, values := range r.PostForm {
			if strings.HasPrefix(key, "release_") {
				switch key {
				case "release_field":
					if len(values) > 2 {
						return rev, errors.New("choose at most two release fields")
					}
				case "release_source", "release_action", "release_token":
					if len(values) != 1 {
						return rev, errors.New("release fields must not repeat")
					}
				default:
					return rev, errors.New("unknown release field")
				}
			} else {
				if !slices.Contains(required, key) && !slices.Contains(ordinaryReviewFields, key) && !strings.HasPrefix(key, "identifier:") && !strings.HasPrefix(key, "designation:") {
					return rev, errors.New("unknown review field")
				}
				if key != "relationship_field" && key != "conditional_relationship_field" && len(values) != 1 {
					return rev, errors.New("review fields must not repeat")
				}
			}
		}
		source := r.PostForm.Get("release_source")
		if err := s.store.CheckRelationshipReview(n, rev, source); err != nil {
			return rev, err
		}
		j, err := s.store.Get(n)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely; correct them before the release action: %w", err)
		}
		switch r.PostForm.Get("release_action") {
		case "select":
			if len(r.PostForm["release_token"]) != 1 {
				return rev, errors.New("release comparison is missing; reload the review")
			}
			err = s.store.SelectReleaseValues(n, rev, source, r.PostForm.Get("release_token"), draft, r.PostForm["release_field"], true)
		case "discard":
			err = s.store.DiscardReleaseValues(n, rev, source, draft, true)
		default:
			return rev, errors.New("choose select or discard for release values")
		}
		if err == nil {
			rev++
		}
		return rev, err
	})
}
