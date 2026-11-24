package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func seedNativeIdentityInspection(t *testing.T, f *recordingIdentityWeb, format ...string) {
	t.Helper()
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	p := j.RecordingObservation().Inspection.Preview
	tracks := make([]map[string]any, 0, len(p.Layout.Positions))
	for _, pos := range p.Layout.Positions {
		tracks = append(tracks, map[string]any{"id": pos.ReleaseTrack, "position": pos.Track, "title": pos.Title, "length": p.Millis[pos.ReleaseTrack], "recording": map[string]any{"id": pos.Recording, "title": pos.Title}})
	}
	medium := map[string]any{"position": 1, "track-count": len(tracks), "track-offset": 0, "tracks": tracks}
	if len(format) > 0 {
		medium["format"] = format[0]
	}
	body, err := json.Marshal(map[string]any{"id": p.Layout.Release, "title": p.Title, "comment": "<script>bad</script>", "media": []any{medium}})
	if err != nil {
		t.Fatal(err)
	}
	wire := strings.ReplaceAll(strings.ReplaceAll(string(body), `\u003c`, "<"), `\u003e`, ">")
	http.DefaultTransport = titleIdentityWebTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(wire))}, nil
	})
	defer func() { http.DefaultTransport = f.provider }()
	draft := map[string]string{}
	for _, key := range flow.Core {
		draft[key] = j.Shown(key)
	}
	if _, err = f.store.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), p.Layout.Release, draft); err != nil {
		t.Fatal(fmt.Errorf("synthetic native inspection: %w", err))
	}
	f.job, err = f.store.Get(1)
	if err != nil || f.job.RecordingObservation().Inspection.Preview.Native == nil {
		t.Fatal("missing native response", err)
	}
}
