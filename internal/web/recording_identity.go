package web

import (
	"net/http"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

var recordingIdentityOrdinaryFields = []string{
	"recording_identity_track", "recording_identity_note", "recording_edition_reference", "recording_inventory_note",
	"recording_identity_accept", "recording_edition_accept", "recording_identity_discard_accept",
}

func recordingIdentityPending(r *http.Request, j flow.Job) bool {
	for _, key := range recordingPendingTextFields() {
		if key == "relationship_note" && j.RecordingIdentityDraft() == nil && j.RecordingRelationshipObservation() == nil {
			continue
		}
		for _, value := range r.PostForm[key] {
			if value != "" {
				return true
			}
		}
	}
	return false
}

// These are unsaved response values only. Consents never return checked.
// A stale source, repeated field or newer review keeps exact values read-only.
func (s *Server) recordingIdentityInputs(r *http.Request, before flow.Job, p *Page, expected int) {
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	bound := err == nil && len(r.PostForm["revision"]) == 1 && len(r.PostForm["id"]) == 1 &&
		rev == before.Revision && p.Job.Revision == expected && before.Source == p.Job.Source && before.SourceHash == p.Job.SourceHash
	present := false
	for _, key := range recordingIdentityOrdinaryFields {
		if values, ok := r.PostForm[key]; ok {
			present = true
			if len(values) != 1 {
				bound = false
			}
		}
	}
	if !present {
		return
	}
	checkReview := s.store.CheckRelationshipDraftReview
	if r.URL.Path == "/review/qqmusic" {
		checkReview = s.store.CheckQQMusicRelationshipDraftReview
	}
	bound = bound && before.RecordingIdentityToken() != "" && before.RecordingIdentityToken() == p.Job.RecordingIdentityToken() &&
		p.Job.RecordingIdentityDraft() == nil && checkReview(p.Job.ID, expected, before.SourceHash) == nil
	fields := map[string]*string{"recording_identity_track": &p.RecordingTrack, "recording_identity_note": &p.RecordingIdentityNote,
		"recording_edition_reference": &p.RecordingEditionReference, "recording_inventory_note": &p.RecordingInventoryNote}
	for key, target := range fields {
		values, ok := r.PostForm[key]
		if !ok {
			continue
		}
		if bound {
			*target = values[0]
		} else {
			if p.RelationshipInputs == nil {
				p.RelationshipInputs = map[string][]string{}
			}
			p.RelationshipInputs[key] = values
		}
	}
}
