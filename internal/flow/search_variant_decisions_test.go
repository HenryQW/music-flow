package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A search preview and lookup must not replace independently accepted field
// conversions or grant processing authority.
func TestSearchVariantKeepsSavedFirstConversions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	wire := strings.Replace(trackCreditWire(), "Selected <occurrence>", "繁體中文", 1)
	wire = strings.Replace(wire, "Composer <credited>", "繁體藝人", 1)
	j := identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 3)
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbReleaseID}
	j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"00000003-0000-4000-8000-000000000000"}
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	var release mbRelease
	if err := json.Unmarshal([]byte(wire), &release); err != nil {
		t.Fatal(err)
	}
	observed := evidence(release, j.Proposed.Identifiers())
	observed.At, observed.SourceHash = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), j.SourceHash
	j.MusicBrainz = &observed
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = saveApprovalIdentity(t, s, jobAt(t, s, j.Source))
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Synthetic exact edition title", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil); err != nil {
		t.Fatal(err)
	}
	j = reviewedTrackArtists(t, s, jobAt(t, s, j.Source))
	if err := s.PreviewFirstChineseTitle(t.Context(), j.ID, j.Revision, "Synthetic Chinese title", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseArtist(t.Context(), j.ID, j.Revision, 0, "Synthetic Chinese artist", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	title, artist := *j.FirstChineseTitle, *j.FirstChineseArtist
	q := Query{Store: "HK", By: "artist", Fresh: true}
	req := SearchVariantRequest{Store: q.Store, By: q.By, Direction: "t2s", Fields: map[string]SearchVariantField{"TITLE": {Chinese: true, Evidence: "Synthetic Chinese title"}}}
	if err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, form(j), req); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseTitle, &title) || !reflect.DeepEqual(j.FirstChineseArtist, &artist) || j.Approved != nil || j.Pending != nil {
		t.Fatal("preview changed saved conversions or approved processing")
	}
	collectionProvider(t, s, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"results":[{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Test title","artistName":"Test artist","collectionName":"Test album","discNumber":1,"trackNumber":1,"trackTimeMillis":1000}]}`)
	})
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, form(j), q, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseTitle, &title) || !reflect.DeepEqual(j.FirstChineseArtist, &artist) || j.Approved != nil || j.Pending != nil {
		t.Fatal("lookup changed saved conversions or approved processing")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "original title evidence or order changed") {
		t.Fatalf("changed search evidence must require an explicit new priority review: %v", err)
	}
	j = jobAt(t, s, j.Source)
	if j.Approved != nil || j.Pending != nil || !reflect.DeepEqual(j.FirstChineseTitle, &title) || !reflect.DeepEqual(j.FirstChineseArtist, &artist) {
		t.Fatal("refused approval changed saved decisions")
	}
	if err := s.DiscardFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DiscardFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), order); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), order); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseTitle(t.Context(), j.ID, j.Revision, "Synthetic Chinese title", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseArtist(t.Context(), j.ID, j.Revision, 0, "Synthetic Chinese artist", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, jobAt(t, s, j.Source), false)
	if j.Approved == nil || j.Approved.Value("TITLE") != "繁体中文" || j.Approved.Value("ARTIST") != "繁体艺人\nSecond exact" || len(j.ChineseTitleHistory) != 1 || len(j.ChineseArtistHistory) != 1 {
		t.Fatal("approval lost the renewed conversions or their history")
	}
}
