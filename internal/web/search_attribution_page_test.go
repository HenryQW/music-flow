package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestSearchVariantDoesNotLabelAnOlderAttemptAsLatest(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash, Store: "HK", By: "artist", At: now, Number: 999,
		Candidates: []flow.Candidate{{TrackID: 30, CollectionID: 20, Store: "HK", Title: "Retained candidate", Artist: "Artist", Album: "Album"}}}
	j.SearchAttempt = &flow.TextSearchAttempt{Store: "HK", By: "artist", Status: "failed", Separate: true,
		Title: "OLD-SEARCH-TERMS", Other: "Artist", At: now.Add(-time.Minute)}
	oldFailure := "Lookup 987 in the iTunes HK storefront by title and artist failed: HTTP 403."
	j.Message, j.Lookup.Failure, j.SearchAttempt.Failure = oldFailure, oldFailure, oldFailure
	j.DraftResolution = &flow.TitleResolution{Order: []string{"iTunes"}, Provider: "imported", Value: "Reviewed title", Outcomes: []flow.TitleOutcome{{Source: "iTunes", Attempt: "failed", Failure: "Lookup 654 in the iTunes HK storefront by title and album failed: HTTP 503."}}}
	j.DraftArtistResolution = &flow.ArtistResolution{Order: []string{"iTunes"}, Provider: "imported", Values: []string{"Artist"}, Outcomes: []flow.ArtistOutcome{{Source: "iTunes", Attempt: "failed", Failure: "Lookup 321 in the iTunes HK storefront by title and artist failed: HTTP 429."}}}
	save := func() {
		t.Helper()
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec("UPDATE jobs SET body = ? WHERE id = ?", string(body), j.ID); err != nil {
			t.Fatal(err)
		}
	}
	save()
	page := f.request("GET", "/review?id=1", "", "")
	for _, expected := range []string{"OLD-SEARCH-TERMS", "Other searches may have happened after this record.", "These are the saved search candidates.", "This saved lookup or selection message is not verified against the retained candidates.", "Original saved lookup failure", "Lookup in the iTunes HK storefront by title and artist failed: HTTP 403.", "Lookup in the iTunes HK storefront by title and album failed: HTTP 503."} {
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), expected) {
			t.Fatalf("saved search evidence or its qualification missing: %q, status %d", expected, page.Code)
		}
	}
	if strings.Contains(page.Body.String(), "Latest recorded text search") || strings.Contains(page.Body.String(), "result 999") {
		t.Fatal("saved attempt or candidate number was presented as authoritative")
	}
	j.SearchAttempt.Title = "NEW-SEARCH-TERMS"
	j.SearchAttempt.At = now.Add(time.Minute)
	j.Lookup.Failure = "Choosing the candidate failed."
	j.Lookup.FailedAt = now.Add(2 * time.Minute)
	save()
	page = f.request("GET", "/review?id=1", "", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Recorded text search") || !strings.Contains(page.Body.String(), "NEW-SEARCH-TERMS") || !strings.Contains(page.Body.String(), "Other searches may have happened after this record.") || !strings.Contains(page.Body.String(), "Choosing the candidate failed.") {
		t.Fatalf("saved attempt or its uncertain order was hidden: %d", page.Code)
	}
}
