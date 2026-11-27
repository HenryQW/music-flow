package flow

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestWAVIntakeReviewAndPublication(t *testing.T) {
	for _, tc := range []struct {
		codec, intake string
		profile       int
		artwork       bool
	}{
		{"pcm_s16le", "scan", 0, false},
		{"pcm_s16le", "lidarr", 1, false},
		{"pcm_s24le", "scan", 0, true},
		{"pcm_s24le", "lidarr", 1, true},
	} {
		t.Run(tc.codec+"/"+tc.intake, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := filepath.Join(s.InputPath, "tone.wav")
			args := []string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=15", "-ac", "2", "-c:a", tc.codec}
			if !tc.artwork {
				args = append(args, "-metadata", "title=RIFF title", "-metadata", "artist=RIFF artist")
			}
			args = append(args, src)
			if _, err := tool(t.Context(), "ffmpeg", args...); err != nil {
				t.Fatal(err)
			}
			var art []byte
			if tc.artwork {
				tags := metadata().Tags
				tags["COMPOSER"] = []string{"Synthetic composer"}
				if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
					t.Fatal(err)
				}
				cover := filepath.Join(t.TempDir(), "cover.png")
				if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=8x8", "-frames:v", "1", cover); err != nil {
					t.Fatal(err)
				}
				var err error
				art, err = os.ReadFile(cover)
				if err != nil {
					t.Fatal(err)
				}
				if err = taglib.WriteImage(src, art); err != nil {
					t.Fatal(err)
				}
			}
			before, err := fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			if tc.intake == "lidarr" {
				recordReport(t, s, "/reported/tone.wav")
				if got := hintStatus(t, s).Counts["pending"]; got != 1 {
					t.Fatalf("pending: %d", got)
				}
				if err = s.drainLidarrHints(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := hintStatus(t, s).Counts["observed"]; got != 1 {
					t.Fatalf("observed: %d", got)
				}
			} else if n, err := s.Scan(t.Context()); err != nil || n != 1 {
				t.Fatalf("scan %d: %v", n, err)
			}
			j := mustJob(t, s)
			if j.State != "review" || j.Approved != nil || j.Lookup != nil || j.AcoustID != nil {
				t.Fatal("intake bypassed review", j.State)
			}
			if tc.artwork {
				if j.Proposed.Value("TITLE") != metadata().Value("TITLE") || j.Proposed.Value("COMPOSER") != "Synthetic composer" || j.Proposed.ArtworkSHA256 != artworkHash(art) || j.Proposed.ArtworkBytes != len(art) {
					t.Fatal("ID3 metadata or artwork lost")
				}
			} else if j.Proposed.Value("TITLE") != "RIFF title" || j.Proposed.Value("ARTIST") != "RIFF artist" {
				t.Fatal("RIFF metadata lost", j.Proposed.Tags)
			}
			if ran, err := s.ProcessOne(context.Background()); ran || err != nil {
				t.Fatal("unapproved job ran", err)
			}
			if err := s.AcoustID.SetKey("synthetic-test-key"); err != nil {
				t.Fatal(err)
			}
			s.AcoustID.interval = 0
			called := false
			s.AcoustID.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
				called = true
				if err := r.ParseForm(); err != nil || r.Form.Get("fingerprint") == "" {
					t.Error("fingerprint was not submitted", err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"ok","results":[]}`))}, nil
			})}
			if err := s.CheckFingerprint(t.Context(), j.ID, j.Revision, nil); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if !called || j.AcoustID == nil || j.State != "review" || j.Approved != nil {
				t.Fatal("fingerprint did not remain review evidence")
			}
			m := j.Proposed
			for key, value := range metadata().Tags {
				if len(m.Tags[key]) == 0 {
					m.Tags[key] = value
				}
			}
			if err = s.Approve(j.ID, j.Revision, m, "Synthetic release and listening evidence", false, false, false, false, tc.profile); err == nil {
				t.Fatal("missing import confirmation accepted")
			}
			if err = s.Approve(j.ID, j.Revision, m, "Synthetic release and listening evidence", false, false, false, true, tc.profile); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatalf("%s: %s", j.State, j.Message)
			}
			dest := filepath.Join(s.OutputPath, j.Owned[0].Path)
			if !strings.HasSuffix(dest, "."+Profiles[tc.profile].Format) {
				t.Fatal(dest)
			}
			output, err := readMetadata(dest)
			if err != nil || output.Value("TITLE") != m.Value("TITLE") || (tc.artwork && output.Value("COMPOSER") != "Synthetic composer") || output.ArtworkSHA256 != artworkHash(art) || output.ArtworkBytes != len(art) {
				t.Fatal("published metadata", err)
			}
			after, err := fileHash(src)
			if err != nil || before != after {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestWAVUntaggedRequiresReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := filepath.Join(s.InputPath, "untagged.wav")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "pcm_s16le", "-map_metadata", "-1", src); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("scan %d: %v", n, err)
	}
	j := mustJob(t, s)
	if j.State != "review" || j.Approved != nil || j.Proposed.Value("TITLE") != "" || j.Proposed.Value("ARTIST") != "" {
		t.Fatal("untagged source gained metadata or approval")
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("missing required metadata accepted")
	}
}

func TestWAVUnsupportedCodecAndConfinedPath(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	outside := filepath.Join(t.TempDir(), "outside.wav")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "adpcm_ima_wav", outside); err != nil {
		t.Fatal(err)
	}
	before, err := fileHash(outside)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.InputPath, "bad.wav"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(s.InputPath, "link.wav")); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/bad.wav", "/reported/link.wav")
	_, _ = s.Scan(t.Context())
	status := hintStatus(t, s)
	if status.Counts["error"] != 2 {
		t.Fatal(status)
	}
	found := false
	for _, h := range status.Hints {
		if h.Relative == "bad.wav" && strings.Contains(h.Problem, "adpcm_ima_wav") {
			found = true
		}
	}
	if !found {
		t.Fatal("unsupported codec not visible", status.Hints)
	}
	if jobs, err := s.List(); err != nil || len(jobs) != 0 {
		t.Fatal("unsafe or unsupported source admitted", err)
	}
	after, err := fileHash(outside)
	if err != nil || before != after {
		t.Fatal("outside file changed", err)
	}
}
