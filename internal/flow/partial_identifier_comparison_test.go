package flow

import (
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestPartialIdentifierComparisonOccurrences(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.Proposed.Tags = map[string][]string{
		"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_TRACKID": {mbRecording},
		"DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/3"},
	}
	j.Duration = 4
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Get(j.ID)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		body := recordingInspectionLayout(3, "Position")
		body = strings.Replace(body, `"length":1000`, `"length":7001`, 3)
		body = strings.Replace(body, `"length":7001`, `"length":1000`, 1)
		return recordingSearchResponse(body), nil
	})
	result, err := s.ReviewPartialIdentifiers(t.Context(), j.ID, j.Revision, j.SourceHash, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Positions) != 2 {
		t.Fatalf("got %d positions", len(result.Positions))
	}
	for i, want := range []struct {
		track                    int
		disc, position, duration string
	}{
		{1, "agrees", "agrees", "agrees"},
		{3, "agrees", "conflicts", "conflicts"},
	} {
		p := result.Positions[i]
		if p.Track != want.track || len(p.Checks) != 3 || p.Checks[0].Result != want.disc || p.Checks[1].Result != want.position || p.Checks[2].Result != want.duration {
			t.Fatalf("candidate %d: %+v", i, p)
		}
	}
	after, _ := s.Get(j.ID)
	if !reflect.DeepEqual(before, after) || after.Approved != nil || len(s.queued) != 0 {
		t.Fatal("candidate comparison changed saved state")
	}
}

func TestPartialIdentifierComparisonUnknown(t *testing.T) {
	p := LayoutPosition{Disc: 1, Track: 1, Tracks: 2}
	var release mbRelease
	for _, tc := range []struct {
		name               string
		tags               map[string][]string
		seconds            float64
		millis             int64
		position, duration string
	}{
		{"missing", nil, 0, 0, "unknown", "unknown"},
		{"malformed", map[string][]string{"TRACKNUMBER": {"1/0"}}, 1, 1000, "unknown", "agrees"},
		{"out of range", map[string][]string{"TRACKNUMBER": {"10000"}}, 1, 1000, "unknown", "agrees"},
		{"ambiguous values", map[string][]string{"TRACKNUMBER": {"1", "1"}}, 1, 1000, "unknown", "agrees"},
		{"ambiguous aliases", map[string][]string{"TRACKNUMBER": {"1"}, "Track Number": {"1"}}, 1, 1000, "unknown", "agrees"},
		{"punctuation alias", map[string][]string{"TRACK!NUMBER": {"1"}}, 1, 1000, "unknown", "agrees"},
		{"unicode alias", map[string][]string{"TRACKNUMBER": {"1"}}, 1, 1000, "unknown", "agrees"},
		{"missing provider duration", map[string][]string{"TRACKNUMBER": {"1"}}, 1, 0, "agrees", "unknown"},
		{"invalid provider duration", map[string][]string{"TRACKNUMBER": {"1"}}, 1, -1, "agrees", "unknown"},
		{"invalid source duration", map[string][]string{"TRACKNUMBER": {"1"}}, math.Inf(1), 1000, "agrees", "unknown"},
		{"nan source duration", map[string][]string{"TRACKNUMBER": {"1"}}, math.NaN(), 1000, "agrees", "unknown"},
		{"beyond boundary", map[string][]string{"TRACKNUMBER": {"1"}}, 4.001, 1000, "agrees", "conflicts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := partialIdentifierChecks(Job{Proposed: Metadata{Tags: tc.tags}, Duration: tc.seconds}, release, p, tc.millis)
			if checks[1].Result != tc.position || checks[2].Result != tc.duration {
				t.Fatalf("checks: %+v", checks)
			}
		})
	}
}
