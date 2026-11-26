package web

import (
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

var recordingTitleOrdinaryFields = []string{"recording_date_note", "recording_date_accept", "recording_title_note", "recording_title_accept", "recording_album_title_note", "recording_album_language_note", "recording_album_title_accept", "recording_album_nonmixed_accept", "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note", "recording_album_artist_accept", "recording_album_artist_nonmixed_accept", "recording_album_artist_applicability_accept"}

func recordingPendingTextFields() []string {
	return append(append([]string{}, recordingIdentityOrdinaryFields[:4]...), "recording_date_note", "recording_title_note", "recording_album_title_note", "recording_album_language_note", "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note", "relationship_note", "conditional_relationship_note", "conditional_relationship_field", "track_artist_note", "track_artist_applicability_note")
}

// Apply the existing body-only singleton allowlist to ordinary buttons when
// they carry this new choice or its pending evidence. Never consume consent.
func recordingTitleReviewFields(r *http.Request, j flow.Job) error {
	_, present := r.PostForm["recording_title_note"]
	_, datePresent := r.PostForm["recording_date_note"]
	present = present || datePresent || j.RecordingDateChoice() != nil
	_, albumPresent := r.PostForm["recording_album_title_note"]
	_, artistPresent := r.PostForm["recording_album_artist_note"]
	_, applicabilityPresent := r.PostForm["recording_album_artist_applicability_note"]
	present = present || albumPresent || artistPresent || applicabilityPresent || j.RecordingAlbumTitleChoice() != nil || j.RecordingAlbumArtistChoice() != nil
	_, relationshipAction := r.PostForm["recording_relationship_observe"]
	_, creditAction := r.PostForm["recording_track_credit_observe"]
	relationshipAction = relationshipAction || creditAction || recordingRelationshipRequestPresent(r) || artistRequestPresent(r) || j.DraftArtistResolution != nil
	if !present && j.RecordingTitleChoice() == nil && !relationshipAction || recordingObservationRequest(r.URL.Path) {
		return nil
	}
	action := map[string]string{
		"/review/lookup": "lookup", "/review/select": "candidate", "/review/musicbrainz": "musicbrainz",
		"/review/acoustid": "acoustid", "/review/recordings": "recording_search", "/review/lrclib": "lrclib_search", "/review/qqmusic": "qqmusic_search",
		"/review/relationships": "relationship_action", "/review/release-values": "release_action",
		"/review/classification": "classification_action", "/review/instrumental": "instrumental_action",
	}[r.URL.Path]
	if r.URL.Path == "/review/recordings" && len(r.PostForm["recording_imported"]) > 0 {
		action = "recording_imported"
	}
	return recordingObservationFields(r, action)
}

// Pending title evidence stays escaped read-only. No other button can consume
// its consent or attach repeated or stale text to current controls.
func recordingTitleInputs(r *http.Request, p *Page) {
	for _, key := range []string{"recording_date_note", "recording_title_note", "recording_album_title_note", "recording_album_language_note", "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note", "relationship_note", "conditional_relationship_note", "conditional_relationship_field", "track_artist_note", "track_artist_applicability_note"} {
		if key == "relationship_note" && p.Job.RecordingIdentityDraft() == nil && p.Job.RecordingRelationshipObservation() == nil {
			continue // Keep the independent legacy relationship form unchanged.
		}
		if r.URL.Path == "/review/recordings/relationship-fields" && p.Error == "" && p.Job.RecordingRelationshipChoice() != nil && r.PostForm.Get("recording_relationship_select") != "" && (key == "conditional_relationship_note" || key == "conditional_relationship_field") {
			continue
		}
		for _, v := range r.PostForm[key] {
			if v != "" {
				if p.RelationshipInputs == nil {
					p.RelationshipInputs = map[string][]string{}
				}
				p.RelationshipInputs[key] = r.PostForm[key]
				break
			}
		}
	}
}
