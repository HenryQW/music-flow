package flow

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestManualProviderMatchExclusions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	excluded := FieldPolicy{ExcludeMatch: true}
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": excluded}, nil); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	terms := map[string]string{"TITLE": "excluded override", "ARTIST": "Allowed"}
	var queries []string
	respond := func(key, body string) dispatchTransport {
		return func(r *http.Request) (*http.Response, error) {
			queries = append(queries, r.URL.Query().Get(key))
			return recordingSearchResponse(body), nil
		}
	}
	s.Catalogue.client.Transport = respond("term", `{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"合成曲","artistName":"甲, 乙","collectionName":"Album"}]}`)
	s.MusicBrainz.client.Transport = respond("query", recordingSearchBody)
	s.QQMusic.Transport = respond("w", qqSample)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "US", By: "artist"}, terms); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if len(j.Lookup.Candidates) != 1 || j.Lookup.Candidates[0].TitleMatch || !j.Lookup.Candidates[0].ArtistMatch {
		t.Fatalf("unexpected comparison %+v", j.Lookup)
	}
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil, terms); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true, terms); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true, terms); err == nil || !strings.Contains(err.Error(), "excluded") {
		t.Fatalf("required excluded field: %v", err)
	}
	if !slices.Equal(queries, []string{"Allowed", `artist:"Allowed"`, "Allowed"}) || j.RecordingSearch.ResultTitle != "" || j.QQMusicSearch.ResultTitle != "" || j.Approved != nil {
		t.Fatalf("queries %q, saved recording %q, saved song %q", queries, j.RecordingSearch.ResultTitle, j.QQMusicSearch.ResultTitle)
	}
}

func TestAutoProviderMatchExclusions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	var queries []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		queries = append(queries, r.URL.Query().Get("term"))
		return recordingSearchResponse(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"Song","artistName":"Different","collectionName":"Album"}]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		queries = append(queries, r.URL.Query().Get("query"))
		return recordingSearchResponse(`{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"Song","artist-credit":[{"name":"Different"}]}]}`), nil
	})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Excluded"}}}, FieldPolicies: map[string]FieldPolicy{"ARTIST": {ExcludeMatch: true}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || got.Status != "exhausted" || len(got.Candidates) != 2 || !slices.Equal(queries, []string{"Song", `recording:"Song"`}) {
		t.Fatalf("queries %q, result %+v, error %v", queries, got, err)
	}
	j.FieldPolicies["TITLE"] = FieldPolicy{ExcludeMatch: true}
	got, err = s.searchAutoMatch(t.Context(), j)
	if err != nil || got.Status != "exhausted" || len(queries) != 2 || len(got.Candidates) != 0 {
		t.Fatalf("all fields excluded: queries %q, result %+v, error %v", queries, got, err)
	}
}

func TestProviderMatchExcludedIdentifiersAndPosition(t *testing.T) {
	j := Job{State: "review", SourceHash: "source", Duration: 1, Proposed: metadata()}
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbReleaseID}
	j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{mbRecording}}}}
	if j.ImportedRecordingID() != mbRecording || j.PartialIdentifierInput().Recording != mbRecording || len(j.FingerprintRecordingIDs()) != 1 {
		t.Fatal("missing positive identifier evidence")
	}
	j.FieldPolicies = map[string]FieldPolicy{"MUSICBRAINZ_TRACKID": {ExcludeMatch: true}, "TRACKNUMBER": {ExcludeMatch: true}, "DURATION": {ExcludeMatch: true}}
	if j.ImportedRecordingID() != "" || j.PartialIdentifierInput().Problem == "" || len(j.FingerprintRecordingIDs()) != 0 {
		t.Fatal("excluded identifier or saved fingerprint still available for a provider request")
	}
	p := LayoutPosition{Disc: 1, Track: 1, Tracks: 2}
	checks := partialIdentifierChecks(j, mbRelease{}, p, 1000)
	if checks[0].Result != "conflicts" || checks[1].Result != "unknown" || checks[2].Result != "unknown" {
		t.Fatalf("position and duration comparisons %+v", checks)
	}
}

func TestMatchExclusionKeepsRecordingIdentityDurationCheck(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1)
	track := j.RecordingIdentityPositions()[0].ReleaseTrack
	j.RecordingSearch.Selected.Inspection.Preview.Millis[track] = 4001
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"DURATION": {ExcludeMatch: true}}, nil); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, nil, true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false)
	if err == nil || !strings.Contains(err.Error(), "within 3 seconds") {
		t.Fatalf("duration exclusion bypassed identity check: %v", err)
	}
}
