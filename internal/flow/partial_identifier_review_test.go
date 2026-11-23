package flow

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPartialIdentifierCandidates(t *testing.T) {
	for _, tc := range []struct {
		name string
		tags map[string][]string
		want []int
		bad  bool
	}{
		{"recording repeated", map[string][]string{"MUSICBRAINZ_ALBUMID": {strings.ToUpper(mbReleaseID)}, "MusicBrainz Track Id": {mbRecording}}, []int{1, 3}, false},
		{"release track", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {"00000002-0000-4000-8000-000000000000"}}, []int{2}, false},
		{"both disagree", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {"00000002-0000-4000-8000-000000000000"}, "MUSICBRAINZ_TRACKID": {mbRecording}}, nil, false},
		{"invalid", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_TRACKID": {"bad"}}, nil, true},
		{"duplicate values", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_TRACKID": {mbRecording, mbRecording}}, nil, true},
		{"duplicate aliases", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_TRACKID": {mbRecording}, "MusicBrainz Track Id": {mbRecording}}, nil, true},
		{"ambiguous unicode alias", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_录音_TRACKID": {mbRecording}}, nil, true},
		{"unicode case-fold alias", map[string][]string{"MUſICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_TRACKID": {mbRecording}}, nil, true},
		{"ambiguous punctuation alias", map[string][]string{"MUSICBRAINZ!ALBUMID": {mbReleaseID}, "MUSICBRAINZ_TRACKID": {mbRecording}}, nil, true},
		{"missing partial", map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			j.Proposed.Tags = tc.tags
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before, _ := s.Get(j.ID)
			calls := 0
			recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/ws/2/release/"+mbReleaseID {
					t.Error(r.URL)
				}
				return recordingSearchResponse(recordingInspectionLayout(3, "Synthetic <position>")), nil
			})
			result, err := s.ReviewPartialIdentifiers(t.Context(), j.ID, j.Revision, j.SourceHash, true)
			if (err != nil) != tc.bad {
				t.Fatalf("unexpected error: %v", err)
			}
			var positions []int
			for _, p := range result.Positions {
				positions = append(positions, p.Track)
			}
			if !reflect.DeepEqual(positions, tc.want) {
				t.Fatalf("positions %v, want %v", positions, tc.want)
			}
			if calls != map[bool]int{true: 0, false: 1}[tc.bad] {
				t.Fatal("wrong provider calls", calls)
			}
			after, _ := s.Get(j.ID)
			if !reflect.DeepEqual(before, after) || after.Approved != nil || len(s.queued) != 0 {
				t.Fatal("observation changed review or approval")
			}
		})
	}
}

func TestPartialIdentifierRefusesStaleAndIncomplete(t *testing.T) {
	for _, mode := range []string{"consent", "revision", "hash", "source", "changed revision during request", "changed source during request", "incomplete", "duplicate track"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbReleaseID}
			j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before, _ := s.Get(j.ID)
			source := filepath.Join(s.InputPath, j.Source)
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if mode == "changed revision during request" {
					other, err := s.Get(j.ID)
					if err != nil {
						t.Fatal(err)
					}
					if err = s.save(&other); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "changed source during request" {
					if err := os.WriteFile(source, []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				body := recordingInspectionLayout(3, "Position")
				if mode == "incomplete" {
					body = strings.Replace(body, `"track-count":3`, `"track-count":4`, 1)
				}
				if mode == "duplicate track" {
					body = strings.Replace(body, "00000002-0000-4000-8000-000000000000", "00000001-0000-4000-8000-000000000000", 1)
				}
				return recordingSearchResponse(body), nil
			})
			rev, hash, consent := j.Revision, j.SourceHash, true
			switch mode {
			case "consent":
				consent = false
			case "revision":
				rev--
			case "hash":
				hash = strings.Repeat("0", 64)
			case "source":
				if err := os.WriteFile(source, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := s.ReviewPartialIdentifiers(t.Context(), j.ID, rev, hash, consent)
			if err == nil || len(result.Positions) != 0 {
				t.Fatal("unsafe observation accepted", fmt.Sprint(result))
			}
			if (mode == "consent" || mode == "revision" || mode == "hash" || mode == "source") && calls != 0 {
				t.Fatal("refusal sent a request")
			}
			if mode != "changed revision during request" {
				after, _ := s.Get(j.ID)
				if !reflect.DeepEqual(before, after) {
					t.Fatal("request changed saved review")
				}
			}
		})
	}
}
