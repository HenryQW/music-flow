package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

// Typed fixtures omit zero offsets. Layout replies add the explicit native
// field without changing the shared cache/title model or its encoder.
func encodeLayoutRelease(t *testing.T, w io.Writer, r mbRelease) {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]any
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	for _, entry := range response["Media"].([]any) {
		medium := entry.(map[string]any)
		if _, present := medium["track-offset"]; !present {
			medium["track-offset"] = 0
		}
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(response); err != nil {
		t.Error(err)
	}
}

func layoutRelease(t *testing.T) mbRelease {
	r := titleRelease(t)
	r.Media[0].TrackCount = 3
	for n := 2; n <= 3; n++ {
		track := r.Media[0].Tracks[0]
		track.ID, track.Position = fmt.Sprintf("%08d-0000-4000-8000-000000000000", n), n
		r.Media[0].Tracks = append(r.Media[0].Tracks, track)
	}
	return r
}

func layoutReview(t *testing.T, s *Store) (Job, Job, *fakeMusicBrainz) {
	t.Helper()
	j, src, f := checkedTitle(t, s)
	if err := taglib.WriteTags(src, map[string][]string{"TRACKNUMBER": {"1/3"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := layoutRelease(t)
	f.respond(func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/ws/2/release/"+mbReleaseID || req.URL.Query().Get("fmt") != "json" || req.URL.Query().Get("inc") != "recordings artist-credits" || req.Header.Get("User-Agent") != userAgent {
			t.Error("unexpected documented lookup interface", req.URL, req.Header)
		}
		encodeLayoutRelease(t, w, r)
		return true
	})
	j = mustJob(t, s)
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewTitle(j.ID, j.Revision, form(j), "Separate <identity> and original title", true); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, "other/third.m4a", releaseTags("1/1", "3/3", "Local third"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, other := jobAt(t, s, j.Source), jobAt(t, s, "other/third.m4a")
	if err := s.Join([]int64{j.ID, other.ID}, revisions(j, other), true, "Exact synthetic release membership"); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source), jobAt(t, s, other.Source), f
}
func layoutPage(t *testing.T, s *Store, j Job) ReleaseLayoutPage {
	t.Helper()
	p, err := s.ReleaseLayoutPreview(j.Release.ID, j.ID)
	if err != nil || p.Problem != "" {
		t.Fatal(p.Problem, err)
	}
	return p
}
func captureLayout(s *Store, p ReleaseLayoutPage) error {
	return s.CaptureReleaseLayout(context.Background(), p.Release, p.Anchor, p.Record.Number, p.Token, true)
}

func TestReleaseLayoutNativeShapeAndRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*mbRelease)
	}{
		{"missing media", func(r *mbRelease) { r.Media = nil }},
		{"missing track", func(r *mbRelease) { r.Media[0].Tracks = r.Media[0].Tracks[:2] }},
		{"duplicate position", func(r *mbRelease) { r.Media[0].Tracks[1].Position = 1 }},
		{"duplicate identifier", func(r *mbRelease) { r.Media[0].Tracks[1].ID = mbTrack }},
		{"duplicate medium", func(r *mbRelease) { r.Media = append(r.Media, r.Media[0]) }},
		{"invalid recording", func(r *mbRelease) { r.Media[0].Tracks[1].Recording.ID = "group-not-recording" }},
		{"other release", func(r *mbRelease) { r.ID = mbOther }},
		{"pregap", func(r *mbRelease) { r.Media[0].Pregap = json.RawMessage(`{"position":0}`) }},
		{"data tracks", func(r *mbRelease) { r.Media[0].DataTracks = []json.RawMessage{json.RawMessage(`{"position":4}`)} }},
		{"data count", func(r *mbRelease) { r.Media[0].DataTrackCount = 1 }},
		{"offset", func(r *mbRelease) { r.Media[0].TrackOffset = 1 }},
		{"data offset", func(r *mbRelease) { r.Media[0].DataTrackOffset = 1 }},
		{"negative offset", func(r *mbRelease) { r.Media[0].TrackOffset = -1 }},
		{"media bound", func(r *mbRelease) {
			for len(r.Media) <= maxLayoutMedia {
				r.Media = append(r.Media, r.Media[0])
			}
		}},
		{"track bound", func(r *mbRelease) { r.Media[0].TrackCount = maxLayoutTracks + 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := layoutRelease(t)
			tc.change(&r)
			if _, err := r.fullLayout(mbReleaseID); err == nil {
				t.Fatal("accepted unsupported layout")
			}
		})
	}
	r := layoutRelease(t)
	layout, err := r.fullLayout(mbReleaseID)
	if err != nil || len(layout.Positions) != 3 || layout.Positions[0].Recording != layout.Positions[1].Recording || layout.Positions[0].ReleaseTrack == layout.Positions[1].ReleaseTrack {
		t.Fatal("collapsed repeated recording", layout, err)
	}
	second := r.Media[0]
	second.Position, second.TrackCount = 2, 1
	second.Tracks = append(second.Tracks[:0:0], r.Media[0].Tracks[0])
	second.Tracks[0].ID = mbOther
	r.Media = append(r.Media, second)
	r.Media[0], r.Media[1] = r.Media[1], r.Media[0]
	layout, err = r.fullLayout(mbReleaseID)
	if err != nil || layout.Media != 2 || len(layout.Positions) != 4 || layout.Positions[0].Disc != 1 || layout.Positions[3].Disc != 2 {
		t.Fatal("lost or misordered a medium", layout, err)
	}
}

func TestReleaseLayoutCaptureRestartAndApprovalIsolation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, other, f := layoutReview(t, s)
	// A complete initial review remains exactly as saved: layout is not an input.
	j = prepareInitial(t, s, j, initialInput(j))
	before, _ := s.List()
	output := filepath.Join(s.OutputPath, "external.txt")
	if err := os.WriteFile(output, []byte("unrelated output"), 0600); err != nil {
		t.Fatal(err)
	}
	var cacheBefore string
	if err := s.db.QueryRow("SELECT body FROM musicbrainz_cache LIMIT 1").Scan(&cacheBefore); err != nil {
		t.Fatal(err)
	}
	p := layoutPage(t, s, j)
	calls := f.count()
	if err := captureLayout(s, p); err != nil {
		t.Fatal(err)
	}
	p = layoutPage(t, s, j)
	if f.count() != calls+1 || p.Record.Preview == nil || p.Record.Failure != "" {
		t.Fatal("fresh release lookup not retained", p.Record)
	}
	positions := p.Record.Preview.Layout.Positions
	if positions[0].Local != j.ID || positions[1].Local != 0 || positions[2].Local != other.ID {
		t.Fatal("missing local position was invented", positions)
	}
	after, _ := s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("layout changed a job or initial review")
	}
	if raw, err := os.ReadFile(output); err != nil || string(raw) != "unrelated output" {
		t.Fatal("capture changed output", err)
	}
	var cacheAfter string
	if err := s.db.QueryRow("SELECT body FROM musicbrainz_cache LIMIT 1").Scan(&cacheAfter); err != nil || cacheAfter != cacheBefore {
		t.Fatal("capture changed the title cache", err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("capture queued work", err)
	}
	for _, member := range p.Binding.Members {
		h, err := fileHash(filepath.Join(s.InputPath, member.Source))
		if err != nil || h != member.SourceHash {
			t.Fatal("source changed", err)
		}
	}
	s.Close()
	s = reopen()
	kept := layoutPage(t, s, j)
	if !reflect.DeepEqual(kept.Record.Preview, p.Record.Preview) {
		t.Fatal("restart lost layout")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err == nil {
		t.Fatal("layout replaced identity consent")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, false, j.Profile); err == nil {
		t.Fatal("layout inferred completed import")
	}
	if err := s.SetClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true, "Classical", "Catalogue", "Not full credits", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("layout accepted classification")
	}
	if page, err := s.ReleaseLayoutPreview(j.Release.ID, j.ID); err != nil || page.Stale == "" {
		t.Fatal("changed review not marked stale", err)
	}
}

func TestReleaseLayoutFailureAndRollbackKeepPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := layoutReview(t, s)
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	original := layoutPage(t, s, j).Record.Preview
	before, _ := s.List()
	for _, failure := range []string{"provider", "unsupported", "body bound", "history rollback", "record rollback"} {
		t.Run(failure, func(t *testing.T) {
			f.respond(func(w http.ResponseWriter, r *http.Request) bool {
				switch failure {
				case "provider":
					w.WriteHeader(403)
				case "body bound":
					w.Write([]byte(strings.Repeat("x", (4<<20)+1)))
				default:
					release := layoutRelease(t)
					if failure == "unsupported" {
						release.Media[0].TrackOffset = 1
					}
					encodeLayoutRelease(t, w, release)
				}
				return true
			})
			if failure == "history rollback" {
				if _, err := s.db.Exec(`CREATE TRIGGER layout_fail BEFORE INSERT ON history WHEN NEW.message LIKE '%saved UNAPPROVED layout%' BEGIN SELECT RAISE(FAIL,'layout history failure'); END`); err != nil {
					t.Fatal(err)
				}
				defer s.db.Exec("DROP TRIGGER layout_fail")
			}
			if failure == "record rollback" {
				if _, err := s.db.Exec(`CREATE TRIGGER layout_fail BEFORE UPDATE ON release_layouts BEGIN SELECT RAISE(FAIL,'layout record failure'); END`); err != nil {
					t.Fatal(err)
				}
				defer s.db.Exec("DROP TRIGGER layout_fail")
			}
			p := layoutPage(t, s, j)
			if err := captureLayout(s, p); err == nil {
				t.Fatal("failed request succeeded")
			}
			p = layoutPage(t, s, j)
			if !reflect.DeepEqual(p.Record.Preview, original) || (failure != "record rollback" && p.Record.Failure == "") {
				t.Fatal("failure erased preview or error", p.Record)
			}
			after, _ := s.List()
			if !reflect.DeepEqual(before, after) {
				t.Fatal("failure changed jobs")
			}
		})
	}
}

func TestReleaseLayoutStaleRequestsAndResults(t *testing.T) {
	for _, when := range []string{"before", "during", "paced", "slot"} {
		for _, change := range []string{"source", "membership", "identity"} {
			t.Run(when+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, other, f := layoutReview(t, s)
				if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
					t.Fatal(err)
				}
				p := layoutPage(t, s, j)
				old := p.Record.Preview
				calls := f.count()
				mutate := func() {
					switch change {
					case "source":
						if err := os.WriteFile(filepath.Join(s.InputPath, other.Source), []byte("changed synthetic source"), 0600); err != nil {
							t.Fatal(err)
						}
					case "membership":
						if err := s.Leave(other.ID, other.Revision); err != nil {
							t.Fatal(err)
						}
					case "identity":
						if err := s.ReviewTitle(j.ID, j.Revision, form(j), "New identity consent", true); err != nil {
							t.Fatal(err)
						}
					}
				}
				switch when {
				case "before":
					mutate()
					if err := captureLayout(s, p); err == nil {
						t.Fatal("stale form accepted")
					}
				case "during":
					f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
						mutate()
						encodeLayoutRelease(t, w, layoutRelease(t))
						return true
					})
					if err := captureLayout(s, p); err == nil {
						t.Fatal("stale result accepted")
					}
				default:
					if when == "slot" {
						s.slots <- struct{}{}
						s.slots <- struct{}{}
					} else {
						s.MusicBrainz.mu.Lock()
						s.MusicBrainz.next = time.Now().Add(250 * time.Millisecond)
						s.MusicBrainz.mu.Unlock()
					}
					done := make(chan error, 1)
					go func() { done <- captureLayout(s, p) }()
					// Wait for the durable start, not for an assumed scheduler delay.
					deadline := time.Now().Add(2 * time.Second)
					for {
						s.mu.Lock()
						record, err := s.layoutRecord(p.Release)
						s.mu.Unlock()
						if err != nil {
							t.Fatal(err)
						}
						if record.Number > p.Record.Number {
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("request did not start")
						}
						time.Sleep(time.Millisecond)
					}
					mutate()
					if when == "slot" {
						<-s.slots
						<-s.slots
					}
					if err := <-done; err == nil {
						t.Fatal("stale waiting request accepted")
					}
				}
				after, err := s.ReleaseLayoutPreview(p.Release, j.ID)
				if err != nil || !reflect.DeepEqual(after.Record.Preview, old) {
					t.Fatal("stale result replaced preview", err)
				}
				expected := calls
				if when == "during" {
					expected++
				}
				if f.count() != expected {
					t.Fatal("stale request sent after wait", f.count(), expected)
				}
			})
		}
	}
}

func TestReleaseLayoutLateRequestAndAdmission(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := layoutReview(t, s)
	p := layoutPage(t, s, j)
	before := f.count()
	if err := s.CaptureReleaseLayout(t.Context(), p.Release, p.Anchor, p.Record.Number, p.Token, false); err == nil {
		t.Fatal("missing consent")
	}
	if err := s.CaptureReleaseLayout(t.Context(), p.Release, p.Anchor, p.Record.Number, strings.Repeat("0", 64), true); err == nil {
		t.Fatal("wrong binding")
	}
	if f.count() != before {
		t.Fatal("invalid request reached provider")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		close(entered)
		<-release
		encodeLayoutRelease(t, w, layoutRelease(t))
		return true
	})
	done := make(chan error, 1)
	go func() { done <- captureLayout(s, p) }()
	<-entered
	// A newer explicit request can stop while waiting without authorizing the old result.
	newer := layoutPage(t, s, j)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.CaptureReleaseLayout(ctx, newer.Release, newer.Anchor, newer.Record.Number, newer.Token, true); err == nil {
		t.Fatal("cancelled request succeeded")
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("late request accepted")
	}
	final := layoutPage(t, s, j)
	if final.Record.Preview != nil || final.Record.Failure == "" {
		t.Fatal("late result revived preview")
	}
	if err := captureLayout(s, p); err == nil {
		t.Fatal("repeated old form accepted")
	}
	// Bound member input before decoding an oversized record.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?`, strings.Repeat("x", (512<<10)+1), j.ID); err != nil {
		t.Fatal(err)
	}
	if page, err := s.ReleaseLayoutPreview(p.Release, p.Anchor); err != nil || page.Problem == "" {
		t.Fatal("oversized member accepted", err)
	}
}

func TestReleaseLayoutRetainedByteBound(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, other, f := layoutReview(t, s)
	// Prepare a genuinely reviewed 1000-position release, not a forged binding.
	r := layoutRelease(t)
	for n := 4; n <= maxLayoutTracks; n++ {
		track := r.Media[0].Tracks[0]
		track.ID, track.Position = fmt.Sprintf("%08d-0000-4000-8000-000000000000", n), n
		r.Media[0].Tracks = append(r.Media[0].Tracks, track)
	}
	r.Media[0].TrackCount = maxLayoutTracks
	for _, member := range []Job{j, other} {
		number := "1/1000"
		if member.ID == other.ID {
			number = "3/1000"
		}
		if err := taglib.WriteTags(filepath.Join(s.InputPath, member.Source), map[string][]string{"TRACKNUMBER": {number}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, other = jobAt(t, s, j.Source), jobAt(t, s, other.Source)
	if err := s.Join([]int64{j.ID, other.ID}, revisions(j, other), true, "Same synthetic release with full list"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		encodeLayoutRelease(t, w, r)
		return true
	})
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Full synthetic identity", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	old := layoutPage(t, s, j).Record.Preview
	for n := 1; n < len(r.Media[0].Tracks); n++ {
		r.Media[0].Tracks[n].Title = strings.Repeat("<", 1024)
	}
	if err := captureLayout(s, layoutPage(t, s, j)); err == nil || !strings.Contains(err.Error(), "1048576") {
		t.Fatal("retained encoded byte limit not enforced", err)
	}
	p := layoutPage(t, s, j)
	if !reflect.DeepEqual(old, p.Record.Preview) || !strings.Contains(p.Record.Failure, "1048576") {
		t.Fatal("byte refusal erased old preview or error")
	}
}
