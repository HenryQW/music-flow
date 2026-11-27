package flow

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func writeTestArtwork(t *testing.T, path string, size int, seed uint64) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	rng := rand.New(rand.NewPCG(seed, 0))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Uint32())
	}
	var cover bytes.Buffer
	if err := png.Encode(&cover, img); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteImage(path, cover.Bytes()); err != nil {
		t.Fatal(err)
	}
	return cover.Bytes()
}

func TestArtworkReferenceKeepsJobSmallAndPublishesExactBytes(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	art := writeTestArtwork(t, src, 512, 1)
	if len(art) < MaxInitialRecordBytes || len(art) > 2<<20 {
		t.Fatalf("fixture artwork is %d bytes", len(art))
	}
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatalf("scan = %d, %v", n, err)
	}
	j := mustJob(t, s)
	checkBody := func(stage string) {
		t.Helper()
		var size int
		if err := s.db.QueryRow("SELECT octet_length(body) FROM jobs WHERE id=?", j.ID).Scan(&size); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s job body: %d bytes for %d bytes of artwork", stage, size, len(art))
		if size > 8<<10 {
			t.Errorf("%s job body exceeds 8 KiB: %d bytes", stage, size)
		}
	}
	checkBody("scanned")
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release and listening evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	checkBody("approved")
	j = runJob(t, s)
	if j.State != "published" || len(j.Owned) == 0 {
		t.Fatalf("publication: %s: %s", j.State, j.Message)
	}
	got, err := taglib.ReadImage(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !bytes.Equal(got, art) {
		t.Fatalf("published artwork differs: read %d bytes, want %d: %v", len(got), len(art), err)
	}
	checkBody("published")
}

func TestArtworkChangedAfterApprovalHoldsPublication(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	writeTestArtwork(t, src, 8, 1)
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatalf("scan = %d, %v", n, err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release and listening evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	writeTestArtwork(t, src, 8, 2)
	assertHeld := func(message string) {
		t.Helper()
		j = runJob(t, s)
		if j.State != "held" || j.Pending != nil || len(j.Owned) != 0 || !strings.Contains(j.Message, message) {
			t.Errorf("expected hold without publication for %q, got %s: %s", message, j.State, j.Message)
		}
		dest := filepath.Join(s.OutputPath, "library", strings.TrimSuffix(j.Source, ".flac")+".m4a")
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Errorf("listening copy should be absent: %v", err)
		}
	}
	assertHeld("approved source changed")

	// Approving the new source as the same edition keeps the saved artwork.
	// The file hash now matches, so only the artwork check can hold publication.
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !j.SourceChanged() {
		t.Fatalf("expected changed-source review, got %s: %s", j.State, j.Message)
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same synthetic recording and edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	assertHeld("source artwork differs from the approved artwork")
}
