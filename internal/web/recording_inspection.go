package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

func recordingObservationRequest(path string) bool {
	return path == "/review/recordings/date" || path == "/review/recordings/album-artist" || path == "/review/recordings/artists" || path == "/review/artists/resolve" || path == "/review/recordings/track-credit" || path == "/review/recordings/select" || path == "/review/recordings/release" || path == "/review/recordings/identity" || path == "/review/recordings/title" || path == "/review/recordings/album-title" || path == "/review/recordings/relationships" || path == "/review/recordings/relationship-fields"
}

// Accept the ordinary Review controls without granting another button's consent.
// Only the selected action is permitted; mixed buttons and unknown text are refused.
func recordingObservationFields(r *http.Request, action string) error {
	if r.URL.RawQuery != "" {
		return errors.New("recording observation requires form fields only, with no query string")
	}
	required := append([]string{"csrf", "id", "revision", "note"}, flow.Core...)
	if action != "" {
		required = append(required, action)
	}
	if action == "recording_inspect" {
		required = append(required, "recording_release")
	}
	if action == "recording_identity_save" {
		required = append(required, "recording_identity_track", "recording_identity_note", "recording_edition_reference", "recording_inventory_note")
	}
	ordinary := []string{"initial_source", "initial_accept", "title_order", "profile", "identifier_note", "accept", "complete", "same_identity", "keep_musicbrainz", "keep_acoustid", "store", "by", "title_note", "confirm_title", "itunes_title_note", "confirm_itunes_title", "itunes_artist_note", "confirm_itunes_artist", "itunes_artist_source", "discard_itunes_artist", "instrumental_source", "instrumental_note", "instrumental_accept", "relationship_source", "relationship_preview", "relationship_note", "relationship_accept", "relationship_field", "release_source", "release_token", "release_field", "release_accept", "classification_source", "classification_result", "classification_reference", "classification_note", "classification_accept", "recording_release"}
	ordinary = append(ordinary, searchVariantOrdinaryFields...)
	ordinary = append(ordinary, recordingIdentityOrdinaryFields...)
	ordinary = append(ordinary, recordingTitleOrdinaryFields...)
	ordinary = append(ordinary, artistOrdinaryFields...)
	ordinary = append(ordinary, recordingRelationshipOrdinaryFields...)
	ordinary = append(ordinary, "lrclib_consent", "qqmusic_consent")
	if action == "recording_relationship_select" {
		required = append(required, "conditional_relationship_note", "conditional_relationship_accept")
	}
	if action == "recording_relationship_discard" {
		required = append(required, "conditional_relationship_discard_accept")
	}
	if action == "recording_title_save" {
		required = append(required, "recording_title_note", "recording_title_accept", "title_order")
	}
	if action == "recording_album_artist_save" {
		required = append(required, "recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note", "recording_album_artist_accept", "recording_album_artist_nonmixed_accept", "recording_album_artist_applicability_accept")
	}
	if action == "recording_date_save" {
		required = append(required, "recording_date_note", "recording_date_accept")
	}
	if action == "recording_album_title_save" {
		required = append(required, "recording_album_title_note", "recording_album_language_note", "recording_album_title_accept", "recording_album_nonmixed_accept")
	}
	if action == "track_artist_save" {
		required = append(required, "artist_order", "track_artist_note", "track_artist_accept", "track_artist_representation_accept", "track_artist_applicability_note", "track_artist_applicability_accept")
	}
	if action == "track_artist_discard" {
		required = append(required, "track_artist_discard_accept")
	}
	if action == "artist_resolve" {
		required = append(required, "artist_order")
	}
	for _, key := range required {
		if len(r.PostForm[key]) != 1 {
			if key == "track_artist_applicability_note" {
				return errors.New("MusicBrainz artist applicability evidence is missing or repeated")
			}
			if key == "track_artist_applicability_accept" {
				return errors.New("MusicBrainz artist applicability consent is missing or repeated")
			}
			if key == "conditional_relationship_note" {
				return errors.New("conditional relationship evidence is missing or repeated")
			}
			if key == "conditional_relationship_accept" || key == "conditional_relationship_discard_accept" {
				return errors.New("conditional relationship consent is missing or repeated")
			}
			if key == "recording_release" {
				return errors.New("recording release identifier is missing or repeated")
			}
			return fmt.Errorf("recording observation field %s is missing or repeated", key)
		}
	}
	for key, values := range r.PostForm {
		if !slices.Contains(required, key) && !slices.Contains(ordinary, key) && !strings.HasPrefix(key, "identifier:") && !strings.HasPrefix(key, "designation:") {
			return fmt.Errorf("recording observation field %s is unknown or belongs to another action", key)
		}
		if key != "relationship_field" && key != "release_field" && key != "conditional_relationship_field" && len(values) != 1 {
			switch key {
			case "itunes_artist_note":
				return errors.New("iTunes artist evidence is repeated")
			case "confirm_itunes_artist":
				return errors.New("iTunes artist confirmation is repeated")
			case "itunes_title_note":
				return errors.New("iTunes title evidence is repeated")
			case "confirm_itunes_title":
				return errors.New("iTunes title confirmation is repeated")
			}
			return fmt.Errorf("recording observation field %s is repeated", key)
		}
		for _, value := range values {
			if !utf8.ValidString(value) {
				return errors.New("recording observation fields must contain valid text")
			}
		}
	}
	return nil
}

func (s *Server) recordingObservation(w http.ResponseWriter, r *http.Request, csrf string) {
	action := "recording_pick"
	if r.URL.Path == "/review/recordings/artists" {
		action = "track_artist_save"
		if _, ok := r.PostForm["track_artist_discard"]; ok {
			action = "track_artist_discard"
		}
	} else if r.URL.Path == "/review/artists/resolve" {
		action = "artist_resolve"
	} else if r.URL.Path == "/review/recordings/relationship-fields" {
		action = "recording_relationship_select"
		if _, ok := r.PostForm["recording_relationship_discard"]; ok {
			action = "recording_relationship_discard"
		}
	} else if r.URL.Path == "/review/recordings/track-credit" {
		action = "recording_track_credit_observe"
	} else if r.URL.Path == "/review/recordings/relationships" {
		action = "recording_relationship_observe"
	} else if r.URL.Path == "/review/recordings/album-artist" {
		action = "recording_album_artist_save"
	} else if r.URL.Path == "/review/recordings/date" {
		action = "recording_date_save"
	} else if r.URL.Path == "/review/recordings/album-title" {
		action = "recording_album_title_save"
	} else if r.URL.Path == "/review/recordings/title" {
		action = "recording_title_save"
	} else if r.URL.Path == "/review/recordings/release" {
		action = "recording_inspect"
	} else if r.URL.Path == "/review/recordings/identity" {
		action = "recording_identity_save"
		if _, ok := r.PostForm["recording_identity_discard"]; ok {
			action = "recording_identity_discard"
		}
	}
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#recording-observation", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, action); err != nil {
			return rev, err
		}
		j, err := s.store.Get(id)
		if err != nil {
			return rev, err
		}
		_, designated, err := decisions(r, j, &Page{})
		if err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely before recording observation: %w", err)
		}
		if action == "track_artist_save" {
			draft[flow.ArtistOrderField] = r.PostForm.Get(flow.ArtistOrderField)
			return s.store.ReviewTrackArtists(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("track_artist_note"), r.PostForm.Get("track_artist_applicability_note"), r.PostForm.Get("track_artist_accept") == "yes", r.PostForm.Get("track_artist_representation_accept") == "yes", r.PostForm.Get("track_artist_applicability_accept") == "yes")
		}
		if action == "track_artist_discard" {
			return s.store.DiscardTrackArtists(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("track_artist_discard_accept") == "yes")
		}
		if action == "artist_resolve" {
			if r.PostForm.Get(action) != "yes" {
				return rev, errors.New("choose the explicit artist resolution action")
			}
			return s.store.ResolveArtists(id, rev, draft, r.PostForm.Get(flow.ArtistOrderField))
		}
		if action == "recording_relationship_select" {
			return s.store.SelectRecordingRelationships(id, rev, r.PostForm.Get(action), draft, r.PostForm["conditional_relationship_field"], r.PostForm.Get("conditional_relationship_note"), r.PostForm.Get("conditional_relationship_accept") == "yes", designated)
		}
		if action == "recording_relationship_discard" {
			return s.store.DiscardRecordingRelationships(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("conditional_relationship_discard_accept") == "yes")
		}
		if action == "recording_track_credit_observe" {
			return s.store.ObserveTrackCredit(r.Context(), id, rev, r.PostForm.Get(action), draft)
		}
		if action == "recording_relationship_observe" {
			return s.store.ObserveRecordingRelationships(r.Context(), id, rev, r.PostForm.Get(action), draft)
		}
		if action == "recording_album_artist_save" {
			return s.store.ReviewRecordingAlbumArtist(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("recording_album_artist_note"), r.PostForm.Get("recording_album_artist_language_note"), r.PostForm.Get("recording_album_artist_applicability_note"), r.PostForm.Get("recording_album_artist_accept") == "yes", r.PostForm.Get("recording_album_artist_nonmixed_accept") == "yes", r.PostForm.Get("recording_album_artist_applicability_accept") == "yes")
		}
		if action == "recording_date_save" {
			return s.store.ReviewRecordingDate(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("recording_date_note"), r.PostForm.Get("recording_date_accept") == "yes")
		}
		if action == "recording_album_title_save" {
			return s.store.ReviewRecordingAlbumTitle(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("recording_album_title_note"), r.PostForm.Get("recording_album_language_note"), r.PostForm.Get("recording_album_title_accept") == "yes", r.PostForm.Get("recording_album_nonmixed_accept") == "yes")
		}
		if action == "recording_title_save" {
			draft[flow.TitleOrderField] = r.PostForm.Get(flow.TitleOrderField)
			return s.store.ReviewRecordingTitle(id, rev, r.PostForm.Get(action), draft, r.PostForm.Get("recording_title_note"), r.PostForm.Get("recording_title_accept") == "yes")
		}
		if action == "recording_pick" {
			return s.store.SelectRecordingResult(id, rev, r.PostForm.Get(action), draft)
		}
		if action == "recording_identity_save" || action == "recording_identity_discard" {
			return s.store.SetRecordingIdentityDraft(id, rev, r.PostForm.Get(action), r.PostForm.Get("recording_identity_track"), draft, action == "recording_identity_save",
				r.PostForm.Get("recording_identity_note"), r.PostForm.Get("recording_edition_reference"), r.PostForm.Get("recording_inventory_note"),
				r.PostForm.Get("recording_identity_accept") == "yes", r.PostForm.Get("recording_edition_accept") == "yes", r.PostForm.Get("recording_identity_discard_accept") == "yes")
		}
		return s.store.InspectRecordingRelease(r.Context(), id, rev, r.PostForm.Get(action), r.PostForm.Get("recording_release"), draft)
	})
}

// No job is available for a normal Review response. Retain bounded parsed
// inputs without attaching them to any other job or exposing request protection.
func (s *Server) recordingObservationRefusal(w http.ResponseWriter, r *http.Request, message string, status int) {
	inputs := map[string][]string{}
	for key, values := range r.PostForm {
		if key != "csrf" {
			inputs[key] = values
		}
	}
	s.render(w, Page{Error: message, RelationshipInputs: inputs}, status, "recording-refusal")
}
