package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestGuidedSelectionShowsOriginalSearchEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	searched := flow.Candidate{TrackID: 101, CollectionID: 100, Store: "HK", Title: "Original search row", Artist: "Original artist", Album: "Original album", Disc: 1, Discs: 1, Track: 1, Tracks: 2, Millis: 1000}
	confirmed := searched
	confirmed.Title = "Later release title"
	j.Selected = &flow.Selection{Candidate: confirmed, SourceHash: j.SourceHash, SearchResult: &searched, SearchVariant: &flow.SearchVariantPreview{
		Direction: "s2t",
		Title:     flow.SearchVariantTerm{Original: "简体", Search: "簡體"},
		Other:     flow.SearchVariantTerm{Original: "艺术家", Search: "藝術家"},
		Fields:    map[string]flow.ChineseTitlePreview{"TITLE": {LanguageEvidence: "Evidence from booklet"}},
	}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body = ? WHERE id = ?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "")
	for _, expected := range []string{"Saved converted search and chosen result", "Original search row", "Original artist", "Original album", "Conversion direction: Simplified to Traditional.", "簡體", "藝術家", "Evidence from booklet", "Later release title"} {
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), expected) {
			t.Fatalf("saved search evidence not visible: missing %q, status %d", expected, page.Code)
		}
	}
}
