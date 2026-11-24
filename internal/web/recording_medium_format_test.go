package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRecordingMediumFormatReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	body := fmt.Sprintf(`{"id":"%s","title":"Release","media":[{"position":1,"format":"<script>bad</script>","format":"Unknown","format-id":null,"track-count":1,"track-offset":0,"tracks":[{"id":"11111111-0000-4000-8000-000000000000","position":1,"title":"Track","recording":{"id":"%s","title":"Recording"}}]}]}`, mbRelease, mbRecording)
	http.DefaultTransport = titleIdentityWebTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := f.store.InspectRecordingRelease(t.Context(), f.job.ID, f.job.Revision, f.job.RecordingObservation().RequestToken(), mbRelease, nil); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, want := range []string{"MusicBrainz medium format observation", "duplicate", "&lt;script&gt;bad&lt;/script&gt;", "Unknown", "null", "does not establish a digital edition"} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(page, "<script>bad</script>") {
		t.Fatal("provider format was not escaped")
	}
}
