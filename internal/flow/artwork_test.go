package flow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

func TestCoverWithDamagedExifStaysReadableInOutput(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	var cover bytes.Buffer
	if err := jpeg.Encode(&cover, img, nil); err != nil {
		t.Fatal(err)
	}
	const exif = "Exif\x00\x00XX*\x00damaged"
	art := slices.Concat(cover.Bytes()[:2], []byte{0xff, 0xe1, 0, byte(len(exif) + 2)}, []byte(exif), cover.Bytes()[2:])
	for _, format := range []string{"flac", "mp3"} {
		for profile, ext := range []string{".m4a", ".mp3"} {
			t.Run(format+ext, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				if err := taglib.WriteImage(source(t, s, format), art); err != nil {
					t.Fatal(err)
				}
				if n, err := s.Scan(t.Context()); err != nil || n != 1 {
					t.Fatalf("scan = %d, %v", n, err)
				}
				j := mustJob(t, s)
				if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release and listening evidence", false, false, false, true, profile); err != nil {
					t.Fatal(err)
				}
				if j = runJob(t, s); j.State != "published" {
					t.Fatalf("publication: %s: %s", j.State, j.Message)
				}
				path := filepath.Join(s.OutputPath, j.Owned[0].Path)
				got, err := taglib.ReadImage(path)
				if err != nil || !bytes.Equal(got, art) {
					t.Fatalf("published artwork differs: %d bytes: %v", len(got), err)
				}
				if _, _, err = image.Decode(bytes.NewReader(got)); err != nil {
					t.Fatalf("a player cannot decode the cover: %v", err)
				}
				// FFmpeg must find the cover in the container and decode its pixels.
				if _, err = tool(t.Context(), "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-i", path, "-map", "0:v:0", "-frames:v", "1", "-f", "null", "-"); err != nil {
					t.Fatalf("FFmpeg cannot decode the cover: %v", err)
				}
			})
		}
	}
}

func TestLargeCoverLimits(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "mp3")
	// About 3.8 MB, as covers in real collections.
	art := writeTestArtwork(t, src, 980, 1)
	before, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatalf("scan = %d, %v", n, err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release and listening evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatalf("publication: %s: %s", j.State, j.Message)
	}
	got, err := taglib.ReadImage(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !bytes.Equal(got, art) {
		t.Fatalf("published artwork differs: read %d bytes, want %d: %v", len(got), len(art), err)
	}
	if after, err := fileHash(src); err != nil || after != before {
		t.Fatalf("the source changed: %v", err)
	}
	if err := taglib.WriteImage(src, append(slices.Clone(art), make([]byte, maxSourceArtworkBytes-len(art))...)); err != nil {
		t.Fatal(err)
	}
	if m, err := readMetadata(src); err != nil || m.ArtworkBytes != 16<<20 {
		t.Fatalf("a cover of 16 MiB: %d bytes: %v", m.ArtworkBytes, err)
	}

	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 8000, 6251))); err != nil {
		t.Fatal(err)
	}
	for reason, cover := range map[string][]byte{
		"the cover has 8000 x 6251 pixels": wide.Bytes(),
		"the cover has 17 MiB":             append(slices.Clone(art), make([]byte, 17<<20-len(art))...),
	} {
		if err := taglib.WriteImage(src, cover); err != nil {
			t.Fatal(err)
		}
		if _, err := readMetadata(src); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("want %q, got %v", reason, err)
		}
	}
}

// Go reads no header of these formats, so their size must come from FFmpeg.
func TestCoverSizeOfOtherFormats(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	dir := t.TempDir()
	for _, format := range []string{"webp", "tiff", "gif"} {
		for size, accepted := range map[string]bool{"64x48": true, "8000x6252": false} {
			path := filepath.Join(dir, size+"."+format)
			args := []string{"-v", "error", "-f", "lavfi", "-i", "color=c=red:s=" + size, "-frames:v", "1"}
			if format == "tiff" {
				args = append(args, "-compression_algo", "deflate")
			}
			if _, err := tool(t.Context(), "ffmpeg", append(args, path)...); err != nil {
				t.Fatal(err)
			}
			art, err := os.ReadFile(path)
			if err == nil {
				err = taglib.WriteImage(src, art)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, err := taglib.ReadImage(src); err != nil || !bytes.Equal(got, art) {
				t.Fatalf("the %s cover is not in the source: %v", format, err)
			}
			if _, err = readMetadata(src); (err == nil) != accepted || !accepted && !strings.Contains(err.Error(), "50 million pixels") {
				t.Errorf("%s cover of %s: %v", format, size, err)
			}
		}
	}
	if err := taglib.WriteImage(src, []byte("no picture")); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 0 || err == nil || !strings.Contains(err.Error(), "cannot read the embedded cover") {
		t.Fatalf("a cover without a known size: %d %v", n, err)
	}
}

func TestCoverSizeCheckStopsWithItsCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkSourceArtwork(ctx, []byte("no picture")); !errors.Is(err, context.Canceled) {
		t.Fatalf("a stopped check: %v", err)
	}
}

// FFmpeg decodes covers when it opens a file. Without the limit in one call,
// a small crafted cover can take all memory, and nothing else shows it.
func TestEveryToolCallLimitsCoverPixels(t *testing.T) {
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/bin/sh\necho %s \"$@\" >>'%s'\nexec '%s' \"$@\"\n", name, calls, real)
		if err = os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	writeTestArtwork(t, src, 8, 1)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatalf("scan = %d, %v", n, err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release and listening evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatalf("publication: %s: %s", j.State, j.Message)
	}
	chromaprint(t.Context(), src) // The short fixture has no fingerprint, but the call opens the file.
	body, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"ffprobe ", "-c:a aac", "-f hash", "-f chromaprint", "-f null"} {
		if !strings.Contains(string(body), kind) {
			t.Errorf("no call with %q", kind)
		}
	}
	for line := range strings.Lines(string(body)) {
		if options, _, _ := strings.Cut(line, " -i "); !strings.Contains(options+" ", " -max_pixels 50000000 ") {
			t.Errorf("a call has no pixel limit for its input: %s", line)
		}
	}
}
