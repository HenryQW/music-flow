package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestAutoMatchIdentityEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, want, reason string
		change             func(*Job)
	}{
		{"tuple and audio", "matched", "edition remains unverified", func(*Job) {}},
		{"audio without identifiers", "matched", "edition remains unverified", func(j *Job) {
			delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_TRACKID")
		}},
		{"no audio configured", "matched", "edition remains unverified", func(j *Job) { j.AcoustID = nil }},
		{"contradictory audio", "exhausted", "contradicts", func(j *Job) { j.AcoustID.Results[0].Recordings = []string{mbTrack} }},
		{"empty audio answer", "matched", "no confident", func(j *Job) { j.AcoustID.Results = nil }},
		{"audio answer without recordings", "matched", "no confident", func(j *Job) { j.AcoustID.Results[0].Recordings = nil }},
		{"weak audio for another recording", "matched", "no confident recording match, only weaker ones: " + mbTrack + " (score 0.890)", func(j *Job) {
			j.AcoustID.Results[0].Score, j.AcoustID.Results[0].Recordings = 0.89, []string{mbTrack}
		}},
		{"empty audio answer without identifiers", "exhausted", "no confident", func(j *Job) {
			j.AcoustID.Results = nil
			delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_TRACKID")
		}},
		{"empty audio answer, wrong position", "exhausted", "Imported track conflicts", func(j *Job) {
			j.AcoustID.Results = nil
			j.Proposed.Tags["TRACKNUMBER"] = []string{"2"}
		}},
		{"several recordings, imported one included", "matched", "is one of them", func(j *Job) { j.AcoustID.Results[0].Recordings = []string{mbTrack, mbRecording} }},
		{"several recordings, imported one included, no release", "exhausted", "is one of them", func(j *Job) {
			j.AcoustID.Results[0].Recordings = []string{mbTrack, mbRecording}
			delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
		}},
		{"several recordings, imported one missing", "exhausted", "contradicts the imported recording identifier " + mbRecording + ": it has multiple confident recording matches: " + mbTrack + ", " + mbOther, func(j *Job) {
			j.AcoustID.Results[0].Recordings = []string{mbTrack, mbOther}
		}},
		{"several recordings, no identifiers", "exhausted", "multiple confident", func(j *Job) {
			j.AcoustID.Results[0].Recordings = []string{mbTrack, mbRecording}
			delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
			delete(j.Proposed.Tags, "MUSICBRAINZ_TRACKID")
		}},
		{"invalid audio score", "exhausted", "invalid score", func(j *Job) { j.AcoustID.Results[0].Score = 2 }},
		{"failed audio lookup", "exhausted", "lookup failed", func(j *Job) { j.AcoustID.Failure = "synthetic failure" }},
		{"stale audio", "exhausted", "different source version", func(j *Job) { j.AcoustID.SourceHash = "another source" }},
		{"conflicting aliases", "exhausted", "duplicate or ambiguous", func(j *Job) { j.Proposed.Tags["MUSICBRAINZ TRACK ID"] = []string{mbTrack} }},
		{"wrong position", "exhausted", "Imported track conflicts", func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"2"} }},
		{"unknown duration", "exhausted", "duration unknown", func(j *Job) { j.Duration = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDryRunFixture(t)
			j := mustJob(t, f.s)
			tc.change(&j)
			// Prevent network text search while exercising the identity result.
			j.Proposed.Tags["TITLE"] = nil
			before := snapshot(t, f.s)
			got, err := f.s.identifyAutoMatch(context.Background(), j)
			if err != nil || got.Status != tc.want || !strings.Contains(got.Summary+strings.Join(got.Attempts, " "), tc.reason) {
				t.Fatalf("result %+v, error %v; want %s / %s", got, err, tc.want, tc.reason)
			}
			if tc.want == "matched" && !reflect.DeepEqual(got.Candidates, []string{"MusicBrainz:" + mbRecording}) {
				t.Fatalf("matched another recording: %v", got.Candidates)
			}
			if snapshot(t, f.s) != before {
				t.Fatal("identity discovery changed jobs or files")
			}
		})
	}
}

func TestAutoMatchIdentityFallbackComparesRecording(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	// Conflicting audio forces a fallback even though the embedded tuple agrees.
	j.AcoustID.Results[0].Recordings = []string{mbTrack}
	j.Proposed.Tags["TITLE"] = []string{"Song"}
	j.Proposed.Tags["ARTIST"] = []string{"Artist"}
	j.Proposed.Tags["ALBUM"] = []string{"Album"}
	j.Duration = 1
	f.s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"Song","artistName":"Artist","collectionName":"Album","discNumber":1,"trackNumber":1,"trackTimeMillis":1000}]}`), nil
	})
	f.mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/ws/2/recording/" {
			fmt.Fprintf(w, `{"count":1,"offset":0,"recordings":[{"id":%q,"title":"Song","length":1000,"artist-credit":[{"name":"Artist"}]}]}`, mbRecording)
			return true
		}
		if r.URL.Path == "/ws/2/release/"+mbReleaseID {
			fmt.Fprintf(w, `{"id":%q,"title":"Album","media":[{"position":1,"track-count":1,"tracks":[{"id":%q,"position":1,"title":"Song","length":1000,"recording":{"id":%q,"title":"Song"}}]}]}`, mbReleaseID, mbTrack, mbRecording)
			return true
		}
		return false
	})
	got, err := f.s.identifyAutoMatch(context.Background(), j)
	if err != nil || got.Status != "exhausted" || !strings.Contains(strings.Join(got.Attempts, " "), "do not include the independently supported recording") || !reflect.DeepEqual(got.Candidates, []string{"MusicBrainz:" + mbRecording, "iTunes:US:2:1"}) {
		t.Fatalf("result %+v, error %v", got, err)
	}
}

func TestAutoMatchIdentityFingerprintMissingIdentifiers(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=12", "-ac", "2", f.src); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(f.src, j.Proposed.Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, f.s)
	j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Failure: "previous provider interruption"}
	delete(j.Proposed.Tags, "MUSICBRAINZ_ALBUMID")
	delete(j.Proposed.Tags, "MUSICBRAINZ_RELEASETRACKID")
	delete(j.Proposed.Tags, "MUSICBRAINZ_TRACKID")
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.Form.Get("fingerprint") == "" || r.Form.Get("duration") != "12" {
			t.Error("invalid fingerprint request")
		}
		fmt.Fprintf(w, `{"status":"ok","results":[{"id":%q,"score":0.95,"recordings":[{"id":%q}]}]}`, mbReleaseID, mbRecording)
	}))
	defer provider.Close()
	f.s.AcoustID.Base = provider.URL
	if err := f.s.AcoustID.SetKey("test-key"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, f.s)
	got, err := f.s.identifyAutoMatch(t.Context(), j)
	if err != nil || got.Status != "matched" || calls != 1 || !reflect.DeepEqual(got.Candidates, []string{"MusicBrainz:" + mbRecording}) || snapshot(t, f.s) != before {
		t.Fatalf("result %+v, error %v, calls %d", got, err, calls)
	}
	refused := errors.New("request boundary refused")
	ctx := context.WithValue(t.Context(), providerRequestCheckKey{}, func() error { return refused })
	if _, err := f.s.identifyAutoMatch(ctx, j); !errors.Is(err, refused) || calls != 1 {
		t.Fatalf("request boundary: %v, calls %d", err, calls)
	}
}

func TestAutoMatchIdentityChangedSourceAndCancel(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.s.identifyAutoMatch(ctx, j); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err := os.WriteFile(f.src, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.identifyAutoMatch(context.Background(), j)
	if err != nil || got.Status != "retry" || !strings.Contains(got.Summary, "changed") {
		t.Fatalf("changed source: %+v, %v", got, err)
	}
}

// Exercise the real scheduler entry point, without substituting its search function.
func TestAutoMatchSchedulerUsesRecordingEvidence(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	j.Proposed.Tags["TITLE"] = nil
	if err := f.s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	if err := f.s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	result := autoQueueStatus(t, f.s, j.ID)
	if result.Status != "matched" || !strings.Contains(result.Summary, mbRecording) {
		t.Fatalf("identity-only match: %+v", result)
	}
	var state string
	_, _, err := f.s.VisitReviewPage(0, func(item ReviewListItem) {
		if item.ID == j.ID {
			state = item.MatchState
		}
	})
	if err != nil || state != "matched" {
		t.Fatalf("processing approval route: %q, %v", state, err)
	}
}
