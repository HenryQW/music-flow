package web

import (
	"net/http"
	"slices"

	"github.com/HenryQW/music-flow/internal/flow"
)

var recordingTitleOrdinaryFields = []string{"recording_date_note", "recording_title_note", "recording_album_title_note", "recording_album_language_note", "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note"}

func recordingPendingTextFields() []string {
	return append(append(append([]string{}, recordingIdentityOrdinaryFields[:4]...), qqMusicSelectionFields...), "recording_date_note", "recording_title_note", "recording_album_title_note", "recording_album_language_note", "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note", "relationship_note", "conditional_relationship_note", "conditional_relationship_field", "track_artist_note", "track_artist_applicability_note")
}

// Apply the existing body-only singleton allowlist to ordinary buttons when
// they carry this new choice or its pending evidence. Never consume consent.
func recordingTitleReviewFields(r *http.Request, j flow.Job) error {
	if r.URL.Path == "/review/recordings" || recordingObservationRequest(r.URL.Path) {
		return nil
	}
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
	if !present && j.RecordingTitleChoice() == nil && !relationshipAction {
		return nil
	}
	action := map[string]string{
		"/review/lookup": "lookup", "/review/select": "candidate", "/review/candidate": "auto_candidate", "/review/match": "match_decision", "/review/musicbrainz": "musicbrainz",
		"/review/acoustid": "acoustid", "/review/lrclib": "lrclib_search", "/review/qqmusic": "qqmusic_search", "/review/qqmusic/select": "qqmusic_select",
		"/review/relationships": "relationship_action", "/review/release-values": "release_action",
		"/review/classification": "classification_action",
	}[r.URL.Path]
	return recordingObservationFields(r, action)
}

// Pending title evidence stays escaped read-only. No other button can consume
// its consent or attach repeated or stale text to current controls.
func recordingTitleInputs(r *http.Request, p *Page) {
	keys := append([]string{"recording_date_note", "recording_title_note", "recording_album_title_note", "recording_album_language_note", "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note", "relationship_note", "conditional_relationship_note", "conditional_relationship_field", "track_artist_note", "track_artist_applicability_note"}, qqMusicSelectionFields...)
	for _, key := range keys {
		if r.URL.Path == "/review/qqmusic/select" && p.Error == "" && slices.Contains(qqMusicSelectionFields, key) {
			continue
		}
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
