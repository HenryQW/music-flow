package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

const syntheticGroup = "11111111-2222-3333-4444-555555555555"

func lidarrDownload(paths ...string) string {
	files := make([]map[string]any, 0, len(paths))
	for i, p := range paths {
		files = append(files, map[string]any{"id": i + 1, "path": p, "quality": "FLAC", "qualityVersion": 1, "releaseGroup": "", "size": 1024, "dateAdded": "2026-10-30T00:00:00Z"})
	}
	b, _ := json.Marshal(map[string]any{"eventType": "Download", "instanceName": "Synthetic", "applicationUrl": "http://untrusted.invalid/never-fetch", "artist": map[string]any{"id": 1, "name": "Synthetic artist", "path": "/reported/Artist"}, "album": map[string]any{"id": 2, "mbId": syntheticGroup, "title": "Reported album"}, "tracks": []any{map[string]any{"id": 42, "title": "Independent track", "trackNumber": "1", "qualityVersion": 0}}, "trackFiles": files, "isUpgrade": true, "deletedFiles": []any{map[string]any{"id": 99, "path": "/old/not-a-link.flac"}}, "downloadClient": "Discard", "downloadId": "Do not store"})
	return string(b)
}
func recordReport(t *testing.T, s *Store, paths ...string) {
	t.Helper()
	report, e := ParseLidarr([]byte(lidarrDownload(paths...)))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RecordLidarr(report, "/reported"); e != nil {
		t.Fatal(e)
	}
}
func hintStatus(t *testing.T, s *Store) LidarrStatus {
	t.Helper()
	status, e := s.LidarrStatus()
	if e != nil {
		t.Fatal(e)
	}
	return status
}

func TestLidarrPayloadNativeAndBounds(t *testing.T) {
	test := `{"eventType":"Test","instanceName":"Synthetic","artist":{"id":1,"name":"Test Name","path":"C:\\testpath","mbId":"aaaaa-aaa-aaaa-aaaaaa","tags":["test-tag"]},"albums":[{"id":123,"title":"Test title"}]}`
	if report, e := ParseLidarr([]byte(test)); e != nil || report.Event != "Test" || len(report.Files) != 0 {
		t.Fatal(report, e)
	}
	good := lidarrDownload("/reported/one.flac", "/reported/two.wav")
	report, e := ParseLidarr([]byte(good))
	if e != nil || len(report.Files) != 2 || !report.Upgrade || report.ReleaseGroup != syntheticGroup {
		t.Fatal(report, e)
	}
	bad := []string{
		good + `{}`, `[]`, `null`, `{"eventType":"download"}`, `{"eventType":"Grab"}`,
		strings.Replace(good, `"eventType":"Download"`, `"eventType":"Download","eventType":"Test"`, 1),
		strings.Replace(good, `"eventType":"Download"`, `"eventType":"Download","EventType":"Test"`, 1),
		strings.Replace(good, `"id":2,"mbId"`, `"id":2,"ID":3,"mbId"`, 1),
		strings.Replace(good, `"id":2,"path"`, `"id":1,"path"`, 1),
		strings.Replace(good, "/reported/two.wav", "/reported/one.flac", 1),
		strings.Replace(good, syntheticGroup, "not-a-uuid", 1),
		strings.Replace(good, `"isUpgrade":true`, `"isUpgrade":"true"`, 1),
		strings.Replace(good, `"id":1,"path"`, `"id":1.5,"path"`, 1),
		strings.Replace(good, `"id":1,"path"`, `"id":2147483648,"path"`, 1),
		strings.Replace(good, `"id":1,"path"`, `"id":0,"path"`, 1),
		`{"eventType":"Test","data":` + strings.Repeat("[", 14) + "0" + strings.Repeat("]", 14) + "}",
		`{"eventType":"Test","data":[` + strings.Repeat("0,", 512) + "0]}",
		`{"eventType":"Test","data":"` + strings.Repeat("x", 8193) + `"}`,
		`{"eventType":"Test","data":"\ud800"}`,
		`{"eventType":"Test","data":[` + strings.Repeat("["+strings.Repeat("0,", 511)+"0],", 99) + "[]]}",
		`{"eventType":"Test","` + strings.Repeat("k", 65) + `":0}`,
		`{"eventType":"Test","data":{"key":1,"key":2}}`,
		`{"eventType":"Test","data":"\udc00"}`,
		`{"eventType":"Test","data":"\ud800\u0061"}`,
		strings.Repeat(" ", LidarrBodyLimit) + test,
		"{\"eventType\":\"Test\",\"data\":\"\xff\"}",
	}
	for _, p := range []string{"/reported/../x.flac", "/reported/./x.flac", "/reported//x.flac", "/reported/.hidden/x.flac", "/reported/.x.flac", "/reported/x.flac/", "/reported/ x.flac", "/reported/x\n.flac", "/reported/x\u202e.flac", "C:\\input\\x.flac", "/reported/C:x.flac", "relative.flac", "/"} {
		bad = append(bad, lidarrDownload(p))
	}
	paths := make([]string, 257)
	for i := range paths {
		paths[i] = fmt.Sprintf("/reported/%d.flac", i)
	}
	bad = append(bad, lidarrDownload(paths...))
	keys := `{"eventType":"Test"`
	for i := 0; i < 64; i++ {
		keys += fmt.Sprintf(",\"k%d\":0", i)
	}
	bad = append(bad, keys+"}")
	for i, raw := range bad {
		if _, e := ParseLidarr([]byte(raw)); e == nil {
			t.Errorf("invalid case %d accepted", i)
		}
	}
	if _, e := ParseLidarr([]byte(lidarrDownload("/reported/音乐😀.flac"))); e != nil {
		t.Fatal(e)
	}
	if _, e := ParseLidarr([]byte(`{"eventType":"Test","data":"\ud83d\ude00"}`)); e != nil {
		t.Fatal(e)
	}
}

func TestLidarrAtomicReportsDuplicateRestartAndCapacity(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	beforeDelivery := s.JobsProgress().Generation
	recordReport(t, s, "/reported/one.flac", "/reported/two.aiff", "/reported-other/no.flac")
	delivered := s.JobsProgress().Generation
	if delivered == beforeDelivery {
		t.Fatal("saved path reports did not signal a Jobs refresh")
	}
	before := hintStatus(t, s)
	if before.Counts["pending"] != 1 || before.Counts["unsupported"] != 1 || before.Counts["unmapped"] != 1 {
		t.Fatal(before)
	}
	for _, trigger := range []string{
		`CREATE TRIGGER reject_hint BEFORE INSERT ON lidarr_hints BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`,
		`CREATE TRIGGER reject_receipt BEFORE UPDATE ON lidarr_receipt BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`,
	} {
		if _, e := s.db.Exec(trigger); e != nil {
			t.Fatal(e)
		}
		report, _ := ParseLidarr([]byte(lidarrDownload("/reported/one.flac", "/reported/new.flac")))
		if e := s.RecordLidarr(report, "/reported"); e == nil {
			t.Fatal("failed transaction claimed receipt")
		}
		if !reflect.DeepEqual(before, hintStatus(t, s)) || s.JobsProgress().Generation != delivered {
			t.Fatal("receipt, earlier hint, or Jobs refresh escaped rollback")
		}
		if _, e := s.db.Exec("DROP TRIGGER IF EXISTS reject_hint; DROP TRIGGER IF EXISTS reject_receipt"); e != nil {
			t.Fatal(e)
		}
	}
	s.Close()
	s = reopen()
	if !reflect.DeepEqual(before, hintStatus(t, s)) {
		t.Fatal("pending reports lost on restart")
	}
	recordReport(t, s, "/reported/one.flac")
	h := hintStatus(t, s).Hints[0]
	if h.ID != before.Hints[0].ID || h.Revision != before.Hints[0].Revision+1 || h.State != "pending" {
		t.Fatal("duplicate did not request new observation", h)
	}
	if e := s.LidarrAction(h.ID, before.Hints[0].Revision, "dismiss"); e == nil {
		t.Fatal("stale dismiss accepted")
	}
	// Test replaces only the single receipt; it creates no source hints.
	if e := s.RecordLidarr(LidarrReport{Event: "Test"}, "/reported"); e != nil {
		t.Fatal(e)
	}
	if len(hintStatus(t, s).Hints) != 3 {
		t.Fatal("Test changed hints")
	}
	// Fill the bounded store with valid synthetic reports, then refuse the whole
	// next batch, including an update to an existing path.
	for start := 3; start < LidarrHintLimit; {
		var paths []string
		for len(paths) < 256 && start < LidarrHintLimit {
			paths = append(paths, fmt.Sprintf("/reported/cap-%d.wav", start))
			start++
		}
		recordReport(t, s, paths...)
	}
	full := hintStatus(t, s)
	report, _ := ParseLidarr([]byte(lidarrDownload("/reported/one.flac", "/reported/over-limit.flac")))
	if e := s.RecordLidarr(report, "/reported"); e == nil {
		t.Fatal("capacity limit ignored")
	}
	if !reflect.DeepEqual(full, hintStatus(t, s)) {
		t.Fatal("capacity failure changed state")
	}
	h = full.Hints[0]
	if e := s.LidarrAction(h.ID, h.Revision, "dismiss"); e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/one.flac")
	for _, next := range hintStatus(t, s).Hints {
		if next.ReportedPath == h.ReportedPath && next.ID == h.ID {
			t.Fatal("dismissed identifier reused")
		}
	}
}

type forbidLidarrProvider struct{ calls atomic.Int32 }

func (p *forbidLidarrProvider) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls.Add(1)
	return nil, errors.New("provider must not be called")
}

func TestLidarrObservationReviewOnlyMappingAndPreservation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	original, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	rel := "Artist/Album/03 Track.flac"
	if e = os.WriteFile(filepath.Join(s.OutputPath, "library", "unrelated"), []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(src, filepath.Join(s.InputPath, "link.flac")); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(filepath.Dir(src), filepath.Join(s.InputPath, "linked")); e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/"+rel, "/reported/missing.flac", "/reported/link.flac", "/reported/linked/03 Track.flac", "/reported/audio.aiff", "/reported-other/out.flac")
	provider := &forbidLidarrProvider{}
	for _, client := range []*http.Client{s.Catalogue.client, s.MusicBrainz.client, s.AcoustID.client} {
		client.Transport = provider
	}
	// The public entry point shares the gate with directory traversal.
	_, _ = s.Scan(t.Context()) // The directory reports its synthetic symbolic links.
	state := hintStatus(t, s)
	if state.Counts["observed"] != 1 || state.Counts["error"] != 2 || state.Counts["deferred"] != 1 || state.Counts["unsupported"] != 1 || state.Counts["unmapped"] != 1 {
		t.Fatal(state.Counts)
	}
	j := mustJob(t, s)
	if j.State != "review" || j.Approved != nil || j.Release != nil || j.Lookup != nil || j.AcoustID != nil || j.MusicBrainz != nil || j.Replaces != 0 || provider.calls.Load() != 0 {
		t.Fatal("report inferred identity, queued or asked a provider", j)
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("report queued work", e)
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "synthetic", false, false, false, false, j.Profile); e == nil {
		t.Fatal("report replaced completion consent")
	}
	observed := state.Hints[0]
	if observed.SourceHash != j.SourceHash || observed.Prefix != "/reported" || observed.Relative != rel {
		t.Fatal(observed)
	}
	if b, e := os.ReadFile(src); e != nil || string(b) != string(original) {
		t.Fatal("source changed", e)
	}
	if b, e := os.ReadFile(filepath.Join(s.OutputPath, "library", "unrelated")); e != nil || string(b) != "keep" {
		t.Fatal("unrelated output changed", e)
	}
	// Duplicate reports invalidate observations; an unchanged skipped version
	// retains its decision, profile and revision through another observation.
	if e = s.Action(j.ID, j.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	skipped := mustJob(t, s)
	recordReport(t, s, "/reported/"+rel)
	s.Close()
	s = reopen()
	pending := hintStatus(t, s).Hints[0]
	if pending.State != "pending" || pending.SourceHash != "" {
		t.Fatal("duplicate retained observation", pending)
	}
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(skipped, mustJob(t, s)) {
		t.Fatal("unchanged skip or profile changed")
	}
	if e = s.LidarrAction(pending.ID, pending.Revision, "retry"); e == nil {
		t.Fatal("stale retry accepted")
	}
	// Changed source bytes return to Review without inherited completion.
	if e = taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed"}}, 0); e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/"+rel)
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	changed := mustJob(t, s)
	if changed.State != "review" || changed.SkippedSourceHash != "" || changed.Approved != nil || changed.Profile != skipped.Profile {
		t.Fatal(changed)
	}
}

func TestLidarrBusyStaleAndObservationRollback(t *testing.T) {
	for _, decision := range []string{"delivery", "dismiss", "skip", "source", "queued", "active", "journal", "rollback", "job-rollback"} {
		t.Run(decision, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"New bytes"}}, 0); e != nil {
				t.Fatal(e)
			}
			recordReport(t, s, "/reported/"+j.Source)
			h := hintStatus(t, s).Hints[0]
			if decision == "queued" || decision == "active" || decision == "journal" {
				if decision == "journal" {
					j.Pending = &Journal{}
				} else {
					j.State = decision
				}
				if e := s.save(&j); e != nil {
					t.Fatal(e)
				}
				before := mustJob(t, s)
				if e := s.drainLidarrHints(t.Context()); e != nil {
					t.Fatal(e)
				}
				after := hintStatus(t, s).Hints[0]
				if after.State != "deferred" || after.SourceHash != "" || !after.Observed.IsZero() || !reflect.DeepEqual(before, mustJob(t, s)) {
					t.Fatal("busy job reported inspected or changed", after)
				}
				return
			}
			if decision == "rollback" || decision == "job-rollback" {
				trigger := `CREATE TRIGGER reject_observed BEFORE UPDATE ON lidarr_hints WHEN json_extract(NEW.body,'$.State')='observed' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`
				if decision == "job-rollback" {
					trigger = `CREATE TRIGGER reject_job BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`
				}
				if _, e := s.db.Exec(trigger); e != nil {
					t.Fatal(e)
				}
				if e := s.drainLidarrHints(t.Context()); e != nil {
					t.Fatal(e)
				}
				if !reflect.DeepEqual(j, mustJob(t, s)) || hintStatus(t, s).Hints[0].State != "error" {
					t.Fatal("observation failure saved job or claimed inspection")
				}
				return
			}
			entered, release := holdScanInspection(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.drainLidarrHints(ctx) }()
			defer func() { release(); <-done }()
			waitFor(t, entered)
			switch decision {
			case "delivery":
				recordReport(t, s, "/reported/"+j.Source)
			case "dismiss":
				if e := s.LidarrAction(h.ID, h.Revision, "dismiss"); e == nil {
					t.Fatal("active report dismissal succeeded")
				}
			case "skip":
				if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
					t.Fatal(e)
				}
			case "source":
				if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"Another change"}}, 0); e != nil {
					t.Fatal(e)
				}
			}
			release()
			if e := <-done; e != nil {
				t.Fatal(e)
			}
			done <- nil // keep the deferred join safe
			if decision == "dismiss" {
				observed := hintStatus(t, s).Hints[0]
				if observed.State != "observed" {
					t.Fatal("inspection did not finish", observed)
				}
				if e := s.LidarrAction(observed.ID, observed.Revision, "dismiss"); e != nil {
					t.Fatal(e)
				}
				return
			}
			after := mustJob(t, s)
			if after.SourceHash != j.SourceHash || after.Approved != nil || after.State == "queued" {
				t.Fatal("stale observation saved", after)
			}
			for _, h := range hintStatus(t, s).Hints {
				if h.State == "observed" {
					t.Fatal("stale hint claimed observation", h)
				}
			}
		})
	}
}

func TestLidarrDrainBoundAndFrozenMapping(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac") // Unreported files must still reach ordinary discovery.
	var paths []string
	for i := range 17 {
		paths = append(paths, fmt.Sprintf("/reported/missing-%02d.flac", i))
	}
	recordReport(t, s, paths...)
	if n, e := s.Scan(t.Context()); e != nil || n != 1 {
		t.Fatal("hints starved directory discovery", n, e)
	}
	state := hintStatus(t, s)
	if state.Counts["deferred"] != 16 || state.Counts["pending"] != 1 {
		t.Fatal("hint drain was not bounded", state.Counts)
	}
	s.scanMu.Lock()
	if _, e := s.Scan(t.Context()); e == nil {
		t.Fatal("scan gate admitted concurrent work")
	}
	s.scanMu.Unlock()
	s.Close()
	s = reopen()
	if e := s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	if hintStatus(t, s).Counts["deferred"] != 17 {
		t.Fatal("pending hint lost on restart")
	}
	h := hintStatus(t, s).Hints[0]
	if e := s.LidarrAction(h.ID, h.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	// A later configured prefix applies only to later deliveries, never retry.
	report, e := ParseLidarr([]byte(lidarrDownload("/new/music/new.wav")))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RecordLidarr(report, "/new/music"); e != nil {
		t.Fatal(e)
	}
	h = hintStatus(t, s).Hints[0]
	if h.Prefix != "/reported" || h.Relative != "missing-00.flac" || h.State != "pending" {
		t.Fatal("retry remapped prior evidence", h)
	}
}

func TestLidarrChangedApprovedSourceKeepsOutputAndHold(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	output, e := s.output.ReadFile(j.Owned[0].Path)
	if e != nil {
		t.Fatal(e)
	}
	if e = taglib.WriteTags(src, map[string][]string{"TITLE": {"New source"}}, 0); e != nil {
		t.Fatal(e)
	}
	sourceBytes, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/"+j.Source)
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	got := mustJob(t, s)
	if got.State != "review" || got.ApprovedSourceHash != j.ApprovedSourceHash || !reflect.DeepEqual(got.Approved, j.Approved) || !reflect.DeepEqual(got.Owned, j.Owned) || got.Profile != j.Profile {
		t.Fatal("reported upgrade changed approved output or queued work", got)
	}
	if b, e := s.output.ReadFile(j.Owned[0].Path); e != nil || string(b) != string(output) {
		t.Fatal("published bytes changed", e)
	}
	if b, e := os.ReadFile(src); e != nil || string(b) != string(sourceBytes) {
		t.Fatal("source bytes changed", e)
	}
	if e = s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/"+j.Source)
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	got = mustJob(t, s)
	if got.State != "held" || !reflect.DeepEqual(got.Owned, j.Owned) || !reflect.DeepEqual(got.Approved, j.Approved) {
		t.Fatal("external output edit not held", got)
	}
	if e = os.Remove(src); e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/"+j.Source)
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(got, mustJob(t, s)) || hintStatus(t, s).Hints[0].State != "deferred" {
		t.Fatal("reported missing source changed job or output")
	}
	if b, e := s.output.ReadFile(j.Owned[0].Path); e != nil || string(b) != "external edit" {
		t.Fatal("external edit changed", e)
	}
}

func TestLidarrChildCancellationKeepsPendingAcrossRestart(t *testing.T) {
	for _, mode := range []string{"cancel", "deadline", "new-delivery"} {
		t.Run(mode, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			source(t, s, "flac")
			reported := "/reported/Artist/Album/03 Track.flac"
			recordReport(t, s, reported)
			entered, release := holdScanInspection(t)
			ctx, cancel := context.WithCancel(t.Context())
			if mode == "deadline" {
				cancel()
				ctx, cancel = context.WithTimeout(t.Context(), 2*time.Second)
			}
			done := make(chan struct{})
			var drainErr error
			go func() { defer close(done); drainErr = s.drainLidarrHints(ctx) }()
			defer func() { cancel(); release(); <-done }()
			waitFor(t, entered)
			var newer LidarrHint
			if mode == "new-delivery" {
				recordReport(t, s, reported)
				newer = hintStatus(t, s).Hints[0]
			}
			if mode != "deadline" {
				cancel()
			}
			<-done
			if drainErr != nil {
				t.Fatal(drainErr)
			}
			h := hintStatus(t, s).Hints[0]
			if mode == "new-delivery" {
				if newer.MissingRetryDue.IsZero() || !h.MissingRetryDue.IsZero() {
					t.Fatal("cancelled initial open did not release its reservation", h)
				}
				newer.MissingRetryDue = time.Time{}
				if !reflect.DeepEqual(h, newer) {
					t.Fatal("cancelled inspection overwrote a newer delivery", h)
				}
			} else if h.State != "deferred" || h.Attempted.IsZero() || !strings.Contains(h.Problem, "ffprobe failed") || !strings.Contains(h.Problem, "signal: killed") {
				t.Fatal("killed child did not remain deferred", h)
			}
			if h.SourceHash != "" || !h.Observed.IsZero() {
				t.Fatal("cancelled child claimed observation", h)
			}
			if jobs, e := s.List(); e != nil || len(jobs) != 0 {
				t.Fatal("cancelled inspection saved a job", e)
			}
			release()
			s.Close()
			s = reopen()
			if got := hintStatus(t, s).Hints[0]; !reflect.DeepEqual(got, h) {
				t.Fatal("restart lost pending work", got)
			}
			if e := s.drainLidarrHints(t.Context()); e != nil {
				t.Fatal(e)
			}
			if got := hintStatus(t, s).Hints[0]; got.State != "observed" {
				t.Fatal("restart did not resume observation", got)
			}
			if j := mustJob(t, s); j.State != "review" || j.Approved != nil {
				t.Fatal("resumed inspection approved work", j)
			}
		})
	}
}

func TestLidarrRepeatedBusyReportsKeepSchedulingHistory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	var paths []string
	for i := range 16 {
		rel := fmt.Sprintf("busy-%02d.flac", i)
		if e := s.save(&Job{Source: rel, State: "queued"}); e != nil {
			t.Fatal(e)
		}
		paths = append(paths, "/reported/"+rel)
	}
	src := source(t, s, "flac")
	rel, e := filepath.Rel(s.InputPath, src)
	if e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, append(paths, "/reported/"+rel)...)
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	before := hintStatus(t, s)
	if before.Counts["deferred"] != 16 || before.Counts["pending"] != 1 {
		t.Fatal(before.Counts)
	}
	// Repeat deliveries while the same sixteen jobs remain busy. The final
	// path must get an attempt on the first drain after these deliveries.
	for repeat := range 3 {
		recordReport(t, s, paths...)
		for i, h := range hintStatus(t, s).Hints[:16] {
			if h.Attempted != before.Hints[i].Attempted || h.Revision != before.Hints[i].Revision+repeat+1 || h.State != "pending" {
				t.Fatal("delivery reset scheduling history", h)
			}
		}
	}
	if e = s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	current := hintStatus(t, s)
	last := current.Hints[16]
	if last.State != "observed" {
		t.Fatal("repeated busy reports starved the later path", last)
	}
	for _, h := range []LidarrHint{current.Hints[0], last} {
		if e = s.LidarrAction(h.ID, h.Revision, "retry"); e != nil {
			t.Fatal(e)
		}
		for _, retry := range hintStatus(t, s).Hints {
			if retry.ID == h.ID && (retry.Attempted != h.Attempted || retry.Revision != h.Revision+1 || retry.State != "pending" || retry.SourceHash != "" || !retry.Observed.IsZero()) {
				t.Fatal("retry reset history or kept observation", retry)
			}
		}
	}
	// Delivery also clears an earlier successful observation, without erasing
	// the scheduling timestamp retained by retry.
	recordReport(t, s, "/reported/"+rel)
	if h := hintStatus(t, s).Hints[16]; h.Attempted != last.Attempted || h.SourceHash != "" || !h.Observed.IsZero() {
		t.Fatal("delivery reset history or kept observation", h)
	}
}

func TestLidarrAbsentReleaseGroupIsUnverified(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	good := lidarrDownload("/reported/Artist/Album/03 Track.flac")
	field := `"mbId":"` + syntheticGroup + `",`
	for _, replacement := range []string{"", `"mbId":null,`, `"mbId":"",`, `"mbId":"00000000-0000-0000-0000-000000000000",`} {
		report, e := ParseLidarr([]byte(strings.Replace(good, field, replacement, 1)))
		if e != nil || report.ReleaseGroup != "" {
			t.Fatal("absent identifier was rejected or invented", report, e)
		}
		if e = s.RecordLidarr(report, "/reported"); e != nil {
			t.Fatal(e)
		}
		if h := hintStatus(t, s).Hints[0]; h.ReleaseGroup != "" || h.State != "pending" {
			t.Fatal(h)
		}
	}
	for _, value := range []string{`0`, `false`, `{}`, `[]`, `" "`, `"not-an-identifier"`} {
		if _, e := ParseLidarr([]byte(strings.Replace(good, field, `"mbId":`+value+`,`, 1))); e == nil {
			t.Fatal("malformed identifier accepted", value)
		}
	}
	s.Close()
	s = reopen()
	if e := s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if j.State != "review" || j.Approved != nil || j.Release != nil || j.MusicBrainz != nil {
		t.Fatal("absent group established identity", j)
	}
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, false, j.Profile); e == nil {
		t.Fatal("absent group bypassed completion consent")
	}
}

func TestLidarrChildFailureStillNeedsRetry(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte("#!/bin/sh\nexit 42\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if e := os.WriteFile(filepath.Join(s.InputPath, "bad.flac"), []byte("synthetic invalid audio"), 0600); e != nil {
		t.Fatal(e)
	}
	recordReport(t, s, "/reported/bad.flac")
	if e := s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	h := hintStatus(t, s).Hints[0]
	if h.State != "error" || !strings.Contains(h.Problem, "exit status 42") {
		t.Fatal("genuine child failure was deferred", h)
	}
	if e := s.drainLidarrHints(t.Context()); e != nil {
		t.Fatal(e)
	}
	if got := hintStatus(t, s).Hints[0]; !reflect.DeepEqual(got, h) {
		t.Fatal("genuine error retried without a decision", got)
	}
}

func TestLidarrConcurrentRedeliveryDoesNotStarveLaterHint(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	audio, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	first, e := filepath.Rel(s.InputPath, src)
	if e != nil {
		t.Fatal(e)
	}
	paths := []string{"/reported/" + first}
	for i := 1; i < 17; i++ {
		rel := fmt.Sprintf("later-%02d.flac", i)
		if e = os.WriteFile(filepath.Join(s.InputPath, rel), audio, 0600); e != nil {
			t.Fatal(e)
		}
		paths = append(paths, "/reported/"+rel)
	}
	recordReport(t, s, paths...)
	before := hintStatus(t, s)
	// A failed admission must roll back even the earlier scheduling updates.
	if _, e = s.db.Exec(`CREATE TRIGGER reject_admission BEFORE UPDATE ON lidarr_hints WHEN OLD.id=2 BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); e != nil {
		t.Fatal(e)
	}
	if e = s.drainLidarrHints(t.Context()); e == nil {
		t.Fatal("failed admission was ignored")
	}
	if !reflect.DeepEqual(before, hintStatus(t, s)) {
		t.Fatal("failed admission changed hints or receipt")
	}
	if jobs, e := s.List(); e != nil || len(jobs) != 0 {
		t.Fatal("failed admission inspected a source", e)
	}
	if _, e = s.db.Exec("DROP TRIGGER reject_admission"); e != nil {
		t.Fatal(e)
	}
	for cycle := range 2 {
		entered, release := holdScanInspection(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var drainErr error
		go func() { defer close(done); drainErr = s.drainLidarrHints(ctx) }()
		defer func() { cancel(); release(); <-done }()
		waitFor(t, entered)
		admitted := hintStatus(t, s)
		if cycle == 0 {
			for i, h := range admitted.Hints[:16] {
				if h.Attempted.IsZero() {
					t.Fatal("selected batch has no durable admission", h)
				}
				h.Attempted = before.Hints[i].Attempted
				if i == 0 {
					if h.MissingRetryDue.IsZero() {
						t.Fatal("first input open has no durable reservation")
					}
					h.MissingRetryDue = before.Hints[i].MissingRetryDue
				}
				if !reflect.DeepEqual(h, before.Hints[i]) {
					t.Fatal("admission changed report evidence, state or revision", h)
				}
			}
		}
		report, e := ParseLidarr([]byte(lidarrDownload(paths[:16]...)))
		if e != nil {
			t.Fatal(e)
		}
		report.Album = fmt.Sprintf("Newer report %d", cycle)
		report.ReleaseGroup = fmt.Sprintf("aaaaaaaa-bbbb-cccc-dddd-00000000000%d", cycle)
		if e = s.RecordLidarr(report, "/reported"); e != nil {
			t.Fatal(e)
		}
		newer := hintStatus(t, s)
		release()
		<-done
		if drainErr != nil {
			t.Fatal(drainErr)
		}
		got := hintStatus(t, s)
		// A stale completed open can release its own scheduling reservation.
		if cycle == 0 {
			if !got.Hints[0].MissingRetryDue.IsZero() {
				t.Fatal("stale open kept its reservation", got.Hints[0])
			}
			newer.Hints[0].MissingRetryDue = time.Time{}
		}
		if !reflect.DeepEqual(got.Hints[:16], newer.Hints[:16]) || !reflect.DeepEqual(got.Receipt, newer.Receipt) {
			t.Fatal("stale attempts overwrote newer reports or receipt")
		}
		for _, h := range got.Hints[:16] {
			if h.State != "pending" || h.SourceHash != "" || !h.Observed.IsZero() {
				t.Fatal("new evidence was reported inspected", h)
			}
		}
		if cycle == 0 {
			if got.Hints[16].State != "pending" {
				t.Fatal("first pass exceeded its batch", got.Hints[16])
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(got, hintStatus(t, s)) {
				t.Fatal("restart lost admission progress")
			}
		} else {
			if got.Hints[16].State != "observed" {
				t.Fatal("concurrent redelivery starved the seventeenth hint", got.Hints[16])
			}
			j := mustJob(t, s)
			if j.Source != "later-16.flac" || j.State != "review" || j.Approved != nil {
				t.Fatal("stale report saved a job or intake approved work", j)
			}
		}
	}
}
