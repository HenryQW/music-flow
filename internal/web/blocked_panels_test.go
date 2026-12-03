package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestBlockedReviewPanelsKeepRejectedInputs(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	page := f.request("GET", "/review?id=1", "", "")
	if page.Code != http.StatusOK {
		t.Fatal(page.Code)
	}
	panel := func(body, id string) string {
		t.Helper()
		start := strings.Index(body, `id="`+id+`"`)
		if start < 0 {
			t.Fatal("missing panel", id)
		}
		end := strings.Index(body[start:], "</section>")
		if end < 0 {
			t.Fatal("unterminated panel", id)
		}
		return body[start : start+end]
	}
	body := page.Body.String()
	classification := panel(body, "classification-draft")
	relationship := panel(body, "relationship-draft")
	artist := panel(body, "track-artist-review")
	if !strings.Contains(artist, `href="#recording-identity"`) || strings.Contains(artist, "discard the artist choice") || !strings.Contains(body, `id="recording-identity"`) {
		t.Fatal("fresh artist review must point to the identity prerequisite", artist)
	}
	for _, check := range []struct{ got, missing string }{
		{classification, `id="classification-reference"`},
		{relationship, `id="relationship-note"`},
		{artist, "Catalogue names can credit composers"},
		{classification, `href="#title-review"`},
	} {
		if strings.Contains(check.got, check.missing) {
			t.Fatal("blocked panel contains unavailable control or remedy", check.missing)
		}
	}
	v := classicalApprovalForm(t, body)
	v.Set("classification_source", f.job.SourceHash)
	v.Set("classification_action", "save")
	v.Set("classification_result", "Uncertain")
	v.Set("classification_reference", "Reference <one>")
	v.Set("classification_note", "Reason <two>")
	v.Set("relationship_note", "Credit <three>")
	response := f.request("POST", "/review/classification", v.Encode(), "")
	if response.Code != http.StatusBadRequest {
		t.Fatal("blocked save accepted", response.Code)
	}
	body = response.Body.String()
	for _, want := range []string{"Reference &lt;one&gt;", "Reason &lt;two&gt;", "Credit &lt;three&gt;"} {
		if !strings.Contains(body, want) {
			t.Fatal("lost escaped submitted input", want)
		}
	}
	for _, unsafe := range []string{"Reference <one>", "Reason <two>", "Credit <three>"} {
		if strings.Contains(body, unsafe) {
			t.Fatal("unescaped submitted input", unsafe)
		}
	}
}

func TestBlockedPanelsKeepSavedEvidenceAndActions(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.DraftClassification = &flow.ClassificationDraft{Result: "Uncertain", Reference: "Saved <reference>", Note: "Saved <reason>"}
	f.job.DraftRelationships = &flow.RelationshipDraft{Note: "Saved <credit>"}
	f.job.RelationshipPreview = &flow.RelationshipPreview{Failure: "Provider <failed>"}
	f.job.RecordingSearch.Selected.TrackArtistChoice = &flow.TrackArtistChoice{Values: []string{"Saved <artist>"}, Note: "Artist <evidence>"}
	raw, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), f.job.ID); err != nil {
		t.Fatal(err)
	}
	response := f.request("GET", "/review?id=1", "", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Code)
	}
	body := response.Body.String()
	for _, want := range []string{
		"Saved &lt;reference&gt;", "Saved &lt;reason&gt;", `value="discard" formaction="/review/classification"`,
		"Saved &lt;credit&gt;", "Provider &lt;failed&gt;", `value="discard" formaction="/review/relationships"`,
		"Saved &lt;artist&gt;", "Applicability consent is missing", `name="track_artist_discard"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatal("lost saved evidence, warning or action", want)
		}
	}
}
