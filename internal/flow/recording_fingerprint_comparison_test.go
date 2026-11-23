package flow

import (
	"strings"
	"testing"
	"time"
)

func TestRecordingFingerprintComparison(t *testing.T) {
	job := Job{
		State: "review", Source: "/synthetic/track.flac", SourceHash: "current",
		AcoustID:        &Fingerprint{SourceHash: "current", At: time.Unix(1, 0), Results: []Match{{Recordings: []string{"first", "second"}}}},
		RecordingSearch: &RecordingSearch{Source: "/synthetic/track.flac", SourceHash: "current"},
	}
	tests := []struct {
		name string
		job  Job
		id   string
		want string
	}{
		{"matching identifier", job, "second", "lists this recording identifier"},
		{"saved version limit", job, "second", "last scanned source version; the file may have changed"},
		{"matching ambiguous evidence", job, "second", "lists 2 recordings and does not choose"},
		{"unmatched evidence", job, "third", "does not rule out this recording"},
		{"retained after failure", func() Job { j := job; f := *j.AcoustID; f.Failure = "failed"; j.AcoustID = &f; return j }(), "second", "earlier saved result"},
		{"stale fingerprint", func() Job { j := job; f := *j.AcoustID; f.SourceHash = "old"; j.AcoustID = &f; return j }(), "second", "No saved fingerprint"},
		{"stale search", func() Job { j := job; p := *j.RecordingSearch; p.SourceHash = "old"; j.RecordingSearch = &p; return j }(), "second", "No saved fingerprint"},
		{"no linked identifiers", func() Job { j := job; f := *j.AcoustID; f.Results = []Match{{}}; j.AcoustID = &f; return j }(), "second", "No saved fingerprint"},
		{"job no longer in review", func() Job { j := job; j.State = "published"; return j }(), "second", "No saved fingerprint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.job.RecordingFingerprintComparison(tt.id); !strings.Contains(got, tt.want) {
				t.Fatalf("comparison = %q, want %q", got, tt.want)
			}
		})
	}
}
