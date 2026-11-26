package web

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

// identifierSnapshot binds restored choices to the tag values and evidence
// displayed in the form, including the imported side of optional tags.
func identifierSnapshot(j flow.Job) (string, error) {
	data, err := json.Marshal(struct {
		Identifiers []flow.IdentifierTag
		Optional    []flow.OptionalTag
	}{j.IdentifierTags(), j.OptionalTags()})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (p Page) IdentifierSnapshot() (string, error) { return identifierSnapshot(p.Job) }

// relationshipInputs keeps valid inputs only in the returned form, never in
// saved metadata. Only the exact revision returned by this action can retain
// them. A changed review, failed source check or malformed tag input is shown
// read-only, rather than attached to a newer review.
func (s *Server) relationshipInputs(r *http.Request, before flow.Job, p *Page, expected int, success bool) {
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	inputs := Page{}
	_, _, tagErr := decisions(r, p.Job, &inputs)
	sourceKey := "relationship_source"
	checkReview := s.store.CheckRelationshipDraftReview
	if r.URL.Path == "/review/recordings/artists" {
		sourceKey = "track_artist_save"
		if _, ok := r.PostForm["track_artist_discard"]; ok {
			sourceKey = "track_artist_discard"
		}
	} else if r.URL.Path == "/review/artists/resolve" {
		sourceKey = "artist_resolve"
	} else if r.URL.Path == "/review/recordings/relationship-fields" {
		sourceKey = "recording_relationship_select"
		if _, ok := r.PostForm["recording_relationship_discard"]; ok {
			sourceKey = "recording_relationship_discard"
		}
	} else if r.URL.Path == "/review/recordings/track-credit" {
		sourceKey = "recording_track_credit_observe"
	} else if r.URL.Path == "/review/recordings/relationships" {
		sourceKey = "recording_relationship_observe"
	} else if r.URL.Path == "/review/recordings/title" {
		sourceKey = "recording_title_save"
	} else if r.URL.Path == "/review/recordings/identity" {
		sourceKey = "recording_identity_save"
		if _, ok := r.PostForm["recording_identity_discard"]; ok {
			sourceKey = "recording_identity_discard"
		}
	} else if r.URL.Path == "/review/recordings/select" {
		sourceKey = "recording_pick"
	} else if r.URL.Path == "/review/recordings/release" {
		sourceKey = "recording_inspect"
	} else if r.URL.Path == "/review/qqmusic" {
		sourceKey = "qqmusic_search"
		checkReview = s.store.CheckQQMusicRelationshipDraftReview
	} else if r.URL.Path == "/review/lrclib" {
		sourceKey = "lrclib_search"
	} else if r.URL.Path == "/review/recordings" {
		sourceKey = "recording_search"
		if len(r.PostForm["recording_imported"]) > 0 {
			sourceKey = "recording_imported"
		}
	} else if r.URL.Path == "/review/release-values" {
		sourceKey = "release_source"
		checkReview = s.store.CheckRelationshipReview
	} else if r.URL.Path == "/review/instrumental" {
		sourceKey = "instrumental_source"
	} else if r.URL.Path == "/review/classification" {
		sourceKey = "classification_source"
	} else if r.URL.Path == "/review/itunes-artist/discard" {
		sourceKey = "itunes_artist_source"
	}
	recording := strings.HasPrefix(sourceKey, "recording_") || (sourceKey == "lrclib_search" || sourceKey == "qqmusic_search") || recordingObservationRequest(r.URL.Path)
	sourceBound := before.SourceHash == r.PostForm.Get(sourceKey)
	if sourceKey == "recording_imported" {
		parts := strings.Split(r.PostForm.Get(sourceKey), ":")
		id := before.ImportedRecordingID()
		beforeTags, beforeErr := identifierSnapshot(before)
		currentTags, currentErr := identifierSnapshot(p.Job)
		sourceBound = len(parts) == 3 && id != "" && id == p.Job.ImportedRecordingID() &&
			parts[0] == before.SourceHash && parts[1] == id && beforeErr == nil && currentErr == nil &&
			parts[2] == beforeTags && parts[2] == currentTags
	}
	if sourceKey == "track_artist_save" {
		sourceBound = before.TrackArtistToken() != "" && before.TrackArtistToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "track_artist_discard" {
		sourceBound = before.TrackArtistDiscardToken() != "" && before.TrackArtistDiscardToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "artist_resolve" {
		sourceBound = r.PostForm.Get(sourceKey) == "yes" && len(r.PostForm[flow.ArtistOrderField]) == 1 && r.PostForm.Get(flow.ArtistOrderField) == strings.Join(p.Settings.Priority, "|")
	}
	if sourceKey == "recording_pick" {
		sourceBound = before.RecordingPickCurrent(r.PostForm.Get(sourceKey))
	}
	if sourceKey == "recording_inspect" {
		selected := before.RecordingObservation()
		sourceBound = selected != nil && selected.RequestToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_relationship_select" {
		sourceBound = before.RecordingRelationshipSelectionToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_relationship_discard" {
		sourceBound = before.RecordingRelationshipDiscardToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_track_credit_observe" {
		sourceBound = before.TrackCreditToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_relationship_observe" {
		sourceBound = before.RecordingRelationshipToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_title_save" {
		sourceBound = before.RecordingTitleToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_identity_save" {
		sourceBound = before.RecordingIdentityToken() == r.PostForm.Get(sourceKey)
	}
	if sourceKey == "recording_identity_discard" {
		sourceBound = before.RecordingIdentityDiscardToken() == r.PostForm.Get(sourceKey)
	}
	bound := err == nil && len(r.PostForm["revision"]) == 1 && len(r.PostForm[sourceKey]) == 1 &&
		before.Revision == rev && sourceBound && p.Job.Revision == expected &&
		checkReview(p.Job.ID, expected, before.SourceHash) == nil
	if sourceKey == "classification_source" {
		for _, key := range append([]string{"id", "note", "classification_action", "classification_result", "classification_reference", "classification_note"}, flow.Core...) {
			bound = bound && len(r.PostForm[key]) == 1
		}
	}
	if sourceKey == "itunes_artist_source" || recording {
		bound = bound && len(r.URL.Query()) == 0 && (!recording || r.URL.RawQuery == "")
		for _, key := range append([]string{"id", "note"}, flow.Core...) {
			bound = bound && len(r.PostForm[key]) == 1
		}
	}
	if sourceKey == "classification_source" || sourceKey == "itunes_artist_source" || recording {
		for key, values := range r.PostForm {
			if key != "relationship_field" && key != "release_field" && key != "conditional_relationship_field" && len(values) > 1 {
				bound = false
			}
		}
	}
	if recordingObservationRequest(r.URL.Path) {
		bound = bound && recordingObservationFields(r, sourceKey) == nil
	}
	if bound && tagErr == nil && len(r.PostForm["identifier_note"]) <= 1 && len(r.PostForm["keep_musicbrainz"]) <= 1 && len(r.PostForm["keep_acoustid"]) <= 1 {
		p.Designations, p.Decisions, p.EvidenceNote = inputs.Designations, inputs.Decisions, inputs.EvidenceNote
		p.KeepEvidence, p.KeepFingerprint = r.PostForm.Get("keep_musicbrainz") == "yes", r.PostForm.Get("keep_acoustid") == "yes"
		if !success && r.PostForm.Get("relationship_action") == "select" && p.Job.RelationshipPreview != nil &&
			p.Job.RelationshipPreview.Revision == rev && r.PostForm.Get("relationship_preview") == strconv.Itoa(rev) {
			p.Chosen = r.PostForm["relationship_field"]
		}
		if !success && sourceKey == "release_source" && r.PostForm.Get("release_token") == p.ReleaseValues.Token {
			p.Chosen = r.PostForm["release_field"]
		}
		if sourceKey == "classification_source" || sourceKey == "itunes_artist_source" || recording {
			p.ImportComplete, p.SameIdentity = r.PostForm.Get("complete") == "yes", r.PostForm.Get("same_identity") == "yes"
			p.Chosen = append(append([]string{}, r.PostForm["relationship_field"]...), r.PostForm["release_field"]...)
			if len(r.PostForm["relationship_field"]) > 0 && len(p.Job.RelationshipDraftFields()) == 0 {
				p.RelationshipInputs = map[string][]string{"relationship_field": r.PostForm["relationship_field"]}
			}
		}
		return
	}
	p.RelationshipInputs = map[string][]string{}
	for key, values := range r.PostForm {
		if key == "identifier_note" || key == "keep_musicbrainz" || key == "keep_acoustid" || strings.HasPrefix(key, "designation:") || strings.HasPrefix(key, "identifier:") {
			p.RelationshipInputs[key] = values
		}
	}
	if !bound {
		if recording {
			for key, values := range r.PostForm {
				if key != "csrf" {
					p.RelationshipInputs[key] = values
				}
			}
		}
		for _, key := range append([]string{"note", "title_note", "itunes_title_note", "itunes_artist_note", "instrumental_note", "relationship_note", "relationship_field", "release_field", "profile", "classification_result", "classification_reference", "classification_note", "recording_release", "recording_identity_track", "recording_identity_note", "recording_edition_reference", "recording_inventory_note"}, flow.Core...) {
			if values, ok := r.PostForm[key]; ok {
				p.RelationshipInputs[key] = values
			}
		}
		p.Fields = fields(p.Job, nil)
		p.Missing = nil
		for _, field := range p.Fields {
			if field.Proposed == "" {
				p.Missing = append(p.Missing, field.Label)
			}
		}
		p.Note = p.Job.DraftNote
		if p.Note == "" && !p.Job.Fresh() {
			p.Note = p.Job.ApprovalNote
		}
		p.TitleNote, p.ITunesTitleNote, p.ITunesArtistNote, p.InstrumentalNote, p.RelationshipNote = "", "", "", "", ""
		if recording {
			p.RecordingRelease = ""
		}
		p.ClassificationResult, p.ClassificationReference, p.ClassificationNote = "", "", ""
		p.RecordingTrack, p.RecordingIdentityNote, p.RecordingEditionReference, p.RecordingInventoryNote = "", "", "", ""
		profile := p.Settings.Profile
		if p.Job.Approved != nil {
			profile = p.Job.Profile
		}
		p.ApprovalProfile = strconv.Itoa(profile)
	}
}

func (s *Server) relationshipDraft(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#relationship-draft", func(n int64, rev int, draft map[string]string) (int, error) {
		for _, key := range append([]string{"csrf", "id", "revision", "relationship_source", "relationship_action", "note"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("relationship review field %s is missing or repeated; reload the review", key)
			}
		}
		source := r.PostForm.Get("relationship_source")
		if err := s.store.CheckRelationshipDraftReview(n, rev, source); err != nil {
			return rev, err
		}
		j, err := s.store.Get(n)
		if err != nil {
			return rev, err
		}
		if len(r.PostForm["identifier_note"]) > 1 {
			return rev, errors.New("identifier evidence is repeated; enter it once before the relationship action")
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely; correct them before the relationship action: %w", err)
		}
		if r.PostForm.Get("relationship_action") == "preview" {
			return s.store.PreviewRelationshipDraft(r.Context(), n, rev, source, draft)
		}
		if len(r.PostForm["relationship_accept"]) != 1 || r.PostForm.Get("relationship_accept") != "yes" {
			return rev, errors.New("relationship consent is required once for this separate action")
		}
		switch r.PostForm.Get("relationship_action") {
		case "select":
			for _, key := range r.PostForm["relationship_field"] {
				values := r.PostForm["designation:"+key]
				if len(values) > 1 || (len(values) == 1 && values[0] != "" && values[0] != "keep") {
					return rev, fmt.Errorf("%s has an identifier or uncertain decision in this form; do not select it as a relationship field", key)
				}
			}
			if len(r.PostForm["relationship_note"]) != 1 {
				return rev, errors.New("relationship evidence is missing or repeated")
			}
			preview, previewErr := strconv.Atoi(r.PostForm.Get("relationship_preview"))
			if previewErr != nil || len(r.PostForm["relationship_preview"]) != 1 {
				return rev, errors.New("relationship preview is missing or repeated; preview again")
			}
			err = s.store.SelectRelationshipDraft(n, rev, preview, source, draft, r.PostForm["relationship_field"], r.PostForm.Get("relationship_note"), true)
		case "discard":
			err = s.store.DiscardRelationshipDraft(n, rev, source, draft, true)
		default:
			return rev, errors.New("choose preview, select or discard for the relationship draft")
		}
		if err == nil {
			rev++
		}
		return rev, err
	})
}
