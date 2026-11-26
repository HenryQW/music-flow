package web

import (
	"context"
	"errors"
	"fmt"
	"github.com/HenryQW/music-flow/internal/flow"
	"net/http"
)

func (s *Server) qqmusicSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#qqmusic", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "qqmusic_search"); err != nil {
			return rev, err
		}
		for _, key := range append([]string{"csrf", "id", "revision", "note", "qqmusic_search", "qqmusic_consent"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("QQ Music field %s is missing or repeated", key)
			}
		}
		for key, values := range r.PostForm {
			if key != "relationship_field" && key != "release_field" && key != "conditional_relationship_field" && len(values) != 1 {
				return rev, fmt.Errorf("QQ Music field %s is repeated", key)
			}
		}
		if r.PostForm.Get("qqmusic_consent") != "yes" {
			return rev, errors.New("confirm the QQ Music search before sending title and artist")
		}
		j, err := s.store.QQMusicReviewJob(id)
		if err != nil {
			return rev, &qqMusicReviewReadError{err}
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely: %w", err)
		}
		next, err := s.store.SearchQQMusic(r.Context(), id, rev, r.PostForm.Get("qqmusic_search"), draft, true)
		return next, qqMusicSearchError(err)
	})
}

type qqMusicReviewReadError struct{ err error }

func (e *qqMusicReviewReadError) Error() string { return e.err.Error() }
func (e *qqMusicReviewReadError) Unwrap() error { return e.err }

const qqMusicBoundedReadMessage = "Saved review exceeds the safe QQ Music read limit or cannot be checked safely; search refused."

func (s *Server) qqMusicBoundedReadRefusal(w http.ResponseWriter, r *http.Request, err error) bool {
	if !flow.IsQQMusicBoundedRead(err) {
		return false
	}
	s.qqMusicReadRefusal(w, r, qqMusicBoundedReadMessage, http.StatusBadRequest)
	return true
}

func (s *Server) qqMusicReadRefusal(w http.ResponseWriter, r *http.Request, message string, status int) {
	inputs := map[string][]string{}
	for key, values := range r.PostForm {
		if key != "csrf" {
			inputs[key] = values
		}
	}
	s.render(w, Page{Error: message, Notice: "The saved request state could not be checked. These inputs remain read-only and grant no identity or processing permission.", RelationshipInputs: inputs}, status, "recording-refusal")
}

type qqMusicSafeError struct {
	message string
	cause   error
}

func (e *qqMusicSafeError) Error() string { return e.message }
func (e *qqMusicSafeError) Unwrap() error { return e.cause }

func qqMusicSearchError(err error) error {
	var recovery *flow.QQMusicRecoveryError
	if errors.As(err, &recovery) {
		message := "QQ Music search did not complete. Reload the review"
		var refusal *flow.QQMusicDispatchRefusal
		if errors.As(err, &refusal) {
			message = "QQ Music search stopped before sending. The saved attempt remains incomplete; check the service before retrying"
		}
		if errors.Is(err, context.Canceled) {
			message = "context canceled. " + message
		} else if errors.Is(err, context.DeadlineExceeded) {
			message = "context deadline exceeded. " + message
		}
		return &qqMusicSafeError{message + "; check the service for any read or save failure: " + recovery.Error(), err}
	}
	var refusal *flow.QQMusicDispatchRefusal
	if !errors.As(err, &refusal) {
		return err
	}
	message := "QQ Music search stopped before sending. The saved attempt remains incomplete; check the service before retrying."
	var provider *flow.ProviderError
	if errors.As(err, &provider) {
		message += " " + provider.Message
	}
	return &qqMusicSafeError{message, err}
}
