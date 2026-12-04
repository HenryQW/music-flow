package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

var qqMusicSelectionFields = []string{"qqmusic_candidate", "qqmusic_identity", "qqmusic_title_evidence", "qqmusic_artist_evidence", "qqmusic_lyric_ext", "qqmusic_lyric", "qqmusic_lyric_identity", "qqmusic_lyric_rights"}

func (s *Server) qqmusicSelect(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#qqmusic", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "qqmusic_select"); err != nil {
			return rev, err
		}
		discard := r.PostForm.Get("qqmusic_discard") == "yes"
		for _, key := range qqMusicSelectionFields {
			if discard {
				continue
			}
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("QQ Music review field %s is missing or repeated", key)
			}
		}
		candidateID, err := strconv.ParseInt(r.PostForm.Get("qqmusic_candidate"), 10, 64)
		if discard {
			candidateID, err = 0, nil
		}
		if err != nil || candidateID < 0 || (!discard && candidateID == 0) {
			return rev, errors.New("choose a valid QQ Music candidate ID")
		}
		j, err := s.store.QQMusicReviewJob(id)
		if err != nil {
			return rev, &qqMusicReviewReadError{err}
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely: %w", err)
		}
		return s.store.SelectQQMusic(id, rev, r.PostForm.Get("qqmusic_select"), draft, candidateID,
			r.PostForm.Get("qqmusic_identity"), r.PostForm.Get("qqmusic_title_evidence"), r.PostForm.Get("qqmusic_artist_evidence"),
			r.PostForm.Get("qqmusic_lyric_ext"), r.PostForm.Get("qqmusic_lyric"), r.PostForm.Get("qqmusic_lyric_identity"), r.PostForm.Get("qqmusic_lyric_rights"))
	})
}

func (s *Server) qqmusicSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#qqmusic", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "qqmusic_search"); err != nil {
			return rev, err
		}
		j, err := s.store.QQMusicReviewJob(id)
		if err != nil {
			return rev, &qqMusicReviewReadError{err}
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely: %w", err)
		}
		next, err := s.store.SearchQQMusic(r.Context(), id, rev, r.PostForm.Get("qqmusic_search"), draft, true, matchTerms(r))
		return next, qqMusicSearchError(err)
	})
}

type qqMusicReviewReadError struct{ err error }

func (e *qqMusicReviewReadError) Error() string { return e.err.Error() }
func (e *qqMusicReviewReadError) Unwrap() error { return e.err }

const qqMusicBoundedReadMessage = "Saved review exceeds the safe QQ Music read limit or cannot be checked safely; action refused."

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
