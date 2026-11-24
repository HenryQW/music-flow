package flow

import "testing"

func TestInspectionMarkerTraversal(t *testing.T) {
	paths := [][]string{{"RecordingSearch", "Selected", "GenreObservation"}, {"AcceptedRecordingIdentity", "Inspection", "Preview", "Native"}}
	cases := []struct {
		name, raw string
		want      bool
	}{
		{"ordinary", `{"RecordingSearch":{"Selected":{"Other":1}},"Other":{"GenreObservation":{}}}`, false},
		{"case alias and null", `{"recordingsearch":{"sEleCTed":{"genreobservation":null}}}`, true},
		{"nested arrays", `[{"RecordingSearch":[[{"Selected":[null,{"GenreObservation":{}}]}]]}]`, true},
		{"duplicate parent then null", `{"RecordingSearch":{"Selected":{"GenreObservation":null}},"recordingsearch":null}`, true},
		{"duplicate parent after null", `{"RecordingSearch":null,"RecordingSearch":{"Selected":{"GenreObservation":{}}}}`, true},
		{"other protected path", `{"AcceptedRecordingIdentity":{"Inspection":{"Preview":{"Native":null}}}}`, true},
		{"unknown field", `{"Unknown":{"RecordingSearch":{"Selected":{"GenreObservation":null}}}}`, false},
		{"malformed after marker", `{"RecordingSearch":{"Selected":{"GenreObservation":null}},"broken":`, true},
		{"malformed before marker", `{"broken":,"RecordingSearch":{"Selected":{"GenreObservation":null}}}`, false},
		{"malformed within value", `{"RecordingSearch":{"Selected":{"GenreObservation":null},`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasInspectionNative([]byte(tc.raw), paths); got != tc.want {
				t.Fatalf("marker presence = %v, want %v", got, tc.want)
			}
		})
	}
}
