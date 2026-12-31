package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

// savePrimary saves only submitted core fields and the optional review note.
// Other controls remain visible as unsaved text, never as fresh consent.
func (s *Server) savePrimary(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.URL.RawQuery != "" {
		s.recordingObservationRefusal(w, r, "Save primary fields requires body-only form fields.", http.StatusBadRequest)
		return
	}
	required := []string{"csrf", "id", "revision", "save_primary"}
	for _, key := range required {
		if len(r.PostForm[key]) != 1 {
			s.recordingObservationRefusal(w, r, "A required save field is missing or repeated.", http.StatusBadRequest)
			return
		}
	}
	allowed := append(slices.Clone(required), flow.Core...)
	allowed = append(allowed, flow.NoteField, "initial_note")
	shapeErr := checkOrdinaryReviewFields(r.PostForm, allowed, false)
	source := r.PostForm.Get("save_primary")
	var destination string
	if name, hash, ok := strings.Cut(source, ":"); ok {
		destinations := map[string]string{
			"date": "/review/date", "genre": "/review/genre", "convert-genre": "/review/convert-genre",
			"recording-genres": "/review/recordings/genres", "recording-links": "/review/recordings/links",
			"recording-cover-art": "/review/recordings/cover-art", "recording-identifiers": "/review/recordings/identifiers",
			"tracklists": "/review/tracklists",
		}
		destination = destinations[name]
		if destination == "" {
			shapeErr = errors.New("invalid review destination")
		}
		source = hash
	}
	n, err := id(r)
	if err != nil {
		s.recordingObservationRefusal(w, r, "Choose one current track. Submitted fields remain read-only.", http.StatusBadRequest)
		return
	}
	before, err := s.store.ReviewJob(n)
	if err != nil {
		s.recordingObservationRefusal(w, r, "Cannot read this review. Submitted fields remain read-only.", jobReadStatus(err))
		return
	}
	rev, revErr := strconv.Atoi(r.PostForm.Get("revision"))
	if shapeErr != nil {
		err = shapeErr
	} else if revErr != nil || rev < 1 {
		err = errors.New("invalid review version")
	} else {
		err = s.store.SavePrimaryDraft(n, rev, source, submitted(r))
	}
	current, readErr := s.store.ReviewJob(n)
	if readErr != nil {
		s.recordingObservationRefusal(w, r, "Cannot read the review response. The primary fields may have been saved; reload before retrying.", jobReadStatus(readErr))
		return
	}
	p := s.reviewPage(Page{Title: "Review", CSRF: csrf, Job: current}, nil)
	p.Note = currentReviewNote(current)
	p.RelationshipInputs = map[string][]string{}
	for key, values := range r.PostForm {
		if key == "csrf" || key == "id" || key == "revision" || key == "save_primary" {
			continue
		}
		if slices.Contains(flow.Core, key) || key == flow.NoteField {
			if err == nil {
				continue
			}
		}
		for _, value := range values {
			if value != "" || err != nil {
				p.RelationshipInputs[key] = values
				break
			}
		}
	}
	if err == nil {
		baseline := s.reviewPage(Page{Job: before}, nil)
		if before.CanLookup() && before.SearchVariantPreview == nil {
			prefillReviewEvidence(&baseline)
		}
		defaults := map[string]string{
			"profile": baseline.ApprovalProfile, "store": baseline.Store, "by": baseline.By, "recording_release": baseline.RecordingRelease,
			"title_note": baseline.TitleNote, "itunes_title_note": baseline.ITunesTitleNote, "itunes_artist_note": baseline.ITunesArtistNote,
			"relationship_note": baseline.RelationshipNote, "classification_note": baseline.ClassificationNote,
			"classification_reference": baseline.ClassificationReference, "classification_result": baseline.ClassificationResult,
		}
		for _, field := range baseline.Fields {
			if slices.Contains([]string{"TITLE", "ARTIST", "ALBUM"}, field.Key) && len(field.SearchValue) <= 1024 {
				defaults["match_"+strings.ToLower(field.Key)] = field.SearchValue
			}
		}
		for _, tag := range before.OptionalTags() {
			if tag.Blocked != "" {
				continue
			}
			choice := "keep"
			if tag.Conflict != "" {
				choice = ""
			} else if tag.Verified != nil {
				choice = "verify"
			} else if tag.Designated != "" {
				choice = tag.Designated
			}
			defaults["designation:"+tag.Key] = choice
		}
		for _, tag := range before.IdentifierTags() {
			if tag.Designated != "" {
				continue
			}
			choice := ""
			if tag.Conflict == "" {
				choice = "omit"
				if tag.Verified != nil {
					choice = "verify"
				}
			}
			defaults["identifier:"+tag.Key] = choice
		}
		for key, values := range p.RelationshipInputs {
			if slices.Contains([]string{"initial_source", "title_order", "artist_order", "relationship_source", "relationship_preview", "release_source", "release_token", "classification_source", "itunes_artist_source"}, key) {
				delete(p.RelationshipInputs, key)
				continue
			}
			if value, ok := defaults[key]; ok && len(values) == 1 && strings.ReplaceAll(values[0], "\r\n", "\n") == value {
				delete(p.RelationshipInputs, key)
			}
		}
		// Empty changed controls can also contain an unsaved decision.
		for key, value := range defaults {
			if values, ok := r.PostForm[key]; ok && len(values) == 1 && strings.ReplaceAll(values[0], "\r\n", "\n") != value {
				p.RelationshipInputs[key] = values
			}
		}
		if destination != "" {
			path := fmt.Sprintf("%s?id=%d", destination, n)
			if len(p.RelationshipInputs) == 0 {
				http.Redirect(w, r, path, http.StatusSeeOther)
				return
			}
			p.ReviewNext = path
		}
	}
	status := http.StatusOK
	if err != nil {
		p.UnsavedEdits = true
		p.Error, status = err.Error(), http.StatusBadRequest
	} else {
		p.Notice = "Primary fields and any submitted identity note saved unapproved."
		if len(p.RelationshipInputs) > 0 {
			p.Notice += " Other submitted choices are not saved and are shown below for reference."
		}
	}
	s.render(w, p, status, "")
}
