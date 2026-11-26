package flow

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestMP3ReleaseTrackOmittedAliases(t *testing.T) {
	const spaced = "MUSICBRAINZ RELEASE TRACK ID"
	const mapped = "MUSICBRAINZ_RELEASETRACKID"
	for _, tc := range []struct {
		name, verified string
	}{
		{name: "neither"},
		{name: "mapped", verified: mapped},
		{name: "spaced", verified: spaced},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			tags := metadata().Tags
			tags[spaced] = []string{idTrack}
			tags[mapped] = []string{idRecording}
			if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			before, err := fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetSettings(1, false); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if !slices.Equal(j.Proposed.Tags[spaced], tags[spaced]) || !slices.Equal(j.Proposed.Tags[mapped], tags[mapped]) {
				t.Fatalf("raw aliases lost: %v", j.Proposed.Tags)
			}
			m := j.Proposed
			if tc.verified != "" {
				m.Verified = map[string]Verification{tc.verified: {Evidence: "Synthetic written conflict resolution"}}
			}
			if err := s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			approved := mustJob(t, s)
			if !reflect.DeepEqual(approved.Approved.Tags, m.Tags) {
				t.Fatalf("approval changed raw tags: %v", approved.Approved.Tags)
			}
			if len(approved.Approved.Verified) != len(m.Verified) {
				t.Fatalf("decisions: %v", approved.Approved.Verified)
			}
			if tc.verified != "" {
				v := approved.Approved.Verified[tc.verified]
				if !slices.Equal(v.Values, tags[tc.verified]) || v.Evidence != "Synthetic written conflict resolution" || !strings.Contains(v.Check, "Conflicting evidence resolved by the administrator") {
					t.Fatalf("decision changed: %+v", v)
				}
			}
			warning := approved.Warning
			for _, key := range []string{spaced, mapped} {
				if key != tc.verified && !strings.Contains(warning, key) {
					t.Fatalf("missing omission warning: %s", warning)
				}
			}
			wantHistory := fmt.Sprintf("Identifiers: %d verified, %d omitted", len(m.Verified), 2-len(m.Verified))
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatalf("publication: %s %s", j.State, j.Message)
			}
			if !reflect.DeepEqual(j.Approved, approved.Approved) || j.Warning != warning {
				t.Fatalf("approval or warning changed: %+v", j)
			}
			events, err := s.History(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, event := range events {
				if strings.Contains(event.Message, wantHistory) {
					found = true
				}
			}
			if !found {
				t.Fatalf("approval history missing %q: %+v", wantHistory, events)
			}
			got := published(t, s, j)
			for key, values := range got {
				if normalized(key) == normalized(spaced) {
					if tc.verified == "" || key != mapped || !slices.Equal(values, tags[tc.verified]) {
						t.Fatalf("unexpected output identifier: %s %v", key, values)
					}
				}
			}
			if tc.verified != "" && !slices.Equal(got[mapped], tags[tc.verified]) {
				t.Fatalf("verified identifier missing: %v", got)
			}
			after, err := fileHash(src)
			if err != nil || before != after {
				t.Fatal("source changed", err)
			}
		})
	}
}
