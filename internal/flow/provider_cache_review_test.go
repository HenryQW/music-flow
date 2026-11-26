package flow

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// An empty LRCLIB result shows no observation time, so it is never reused.
// A failed cache write keeps the valid result instead of spending a request.
func TestLRCLIBCacheEmptyAndWriteFailure(t *testing.T) {
	for _, c := range []struct {
		name, body, trigger, status string
	}{
		{"empty", "[]", "", "empty"},
		{"write failure", lrclibSummary, `CREATE TRIGGER reject BEFORE INSERT ON lrclib_cache BEGIN SELECT RAISE(FAIL,'synthetic'); END`, "results"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			s.LRCLIB.interval = 0
			if c.trigger != "" {
				if _, err := s.db.Exec(c.trigger); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				return lrclibResponse(200, c.body), nil
			})}
			for want := 1; want <= 2; want++ {
				j = mustJob(t, s)
				if _, err := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
					t.Fatal(err)
				}
				if p := mustJob(t, s).LRCLIBSearch; calls != want || p.Status != c.status {
					t.Fatalf("search %d: calls=%d status=%q", want, calls, p.Status)
				}
			}
		})
	}
}

func TestCoverArtCacheWriteFailureKeepsListing(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	if _, err := s.db.Exec(`CREATE TRIGGER reject BEFORE INSERT ON cover_art_cache BEGIN SELECT RAISE(FAIL,'synthetic'); END`); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[]}`, mbReleaseID)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	j, _ = s.Get(j.ID)
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err != nil || calls != 1 {
		t.Fatalf("valid listing dropped after a failed cache write: calls=%d err=%v", calls, err)
	}
	j, _ = s.Get(j.ID)
	if o := j.RecordingObservation().CoverArt; o == nil || o.Status != "observed" {
		t.Fatalf("observation: %+v", o)
	}
}
