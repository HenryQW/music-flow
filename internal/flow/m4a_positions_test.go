package flow

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestZeroPaddedPositionsPublishM4A(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	tags := metadata().Tags
	tags["TRACKNUMBER"], tags["DISCNUMBER"] = []string{"03"}, []string{"01/02"}
	if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if j.Proposed.Value("TRACKNUMBER") != "03" || j.Proposed.Value("DISCNUMBER") != "01/02" || Profiles[j.Profile].Format != "m4a" {
		t.Fatalf("setup: track %q disc %q profile %v", j.Proposed.Value("TRACKNUMBER"), j.Proposed.Value("DISCNUMBER"), Profiles[j.Profile])
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatalf("approval refused: %v", err)
	}
	for range 4 {
		if j = runJob(t, s); j.State != "queued" {
			break
		}
	}
	if j.State != "published" {
		t.Fatalf("approved track %q disc %q: state %s attempt %d: %s", j.Approved.Value("TRACKNUMBER"), j.Approved.Value("DISCNUMBER"), j.State, j.Attempt, j.Message)
	}
	got := published(t, s, j)
	if !reflect.DeepEqual(got["TRACKNUMBER"], []string{"3"}) || !reflect.DeepEqual(got["DISCNUMBER"], []string{"1/2"}) {
		t.Fatalf("published M4A track %q disc %q", got["TRACKNUMBER"], got["DISCNUMBER"])
	}
	if j.Approved.Value("TRACKNUMBER") != "03" || j.Approved.Value("DISCNUMBER") != "01/02" {
		t.Fatalf("approval changed: track %q disc %q", j.Approved.Value("TRACKNUMBER"), j.Approved.Value("DISCNUMBER"))
	}
}

func renderM4AWith(t *testing.T, key, value string) error {
	t.Helper()
	src := filepath.Join(t.TempDir(), "source.flac")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", src); err != nil {
		t.Fatal(err)
	}
	m := metadata()
	m.Tags[key] = []string{value}
	_, _, err := renderAudio(t.Context(), src, t.TempDir(), m, Profiles[0])
	return err
}

func TestFractionalBPMOnM4AExplains(t *testing.T) {
	err := renderM4AWith(t, "BPM", "120.5")
	if err == nil || !strings.Contains(err.Error(), "tag validation failed for BPM") || !strings.Contains(err.Error(), "M4A stores BPM as a whole number") {
		t.Fatalf("fractional BPM on M4A: %v", err)
	}
}

func TestM4ANonNumericMovementStillFails(t *testing.T) {
	if err := renderM4AWith(t, "MOVEMENTNUMBER", "Allegro"); err == nil || !strings.Contains(err.Error(), "tag validation failed for MOVEMENTNUMBER") {
		t.Fatalf("MOVEMENTNUMBER Allegro on M4A: %v", err)
	}
}
