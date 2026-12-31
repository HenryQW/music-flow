package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.senan.xyz/taglib"
	"modernc.org/sqlite"
)

type dryRunFixture struct {
	s      *Store
	mb     *fakeMusicBrainz
	lidarr *atomic.Int32
	src    string
}

// newDryRunFixture makes one synthetic Review job whose tags name a one-track
// release that the fake MusicBrainz lists. Its fingerprint agrees.
func newDryRunFixture(t *testing.T) dryRunFixture {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(s.Close)
	f := dryRunFixture{s: s, mb: newFakeMusicBrainz(t), lidarr: &atomic.Int32{}}
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.mb.URL, 0
	f.serveRelease(1, 1000)
	f.useLidarr(t, []queueItem{{"Other", otherGroup}})
	f.src = source(t, s, "flac")
	tags := map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording},
		"MUSICBRAINZ_RELEASEGROUPID": {queueGroup}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"}}
	if e := taglib.WriteTags(f.src, tags, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if j.State != "review" {
		t.Fatalf("state %s", j.State)
	}
	j.AcoustID = &Fingerprint{Number: 1, SourceHash: j.SourceHash, At: time.Now().UTC(), Seconds: 1,
		Results: []Match{{ID: "synthetic", Score: 0.95, Recordings: []string{mbRecording}}}}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	return f
}

// serveRelease lists the one track at a position with a length.
func (f dryRunFixture) serveRelease(position int, length int64) {
	credit := []any{map[string]any{"name": "甲", "joinphrase": ""}}
	f.mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/ws/2/recording/") {
			return false
		}
		track := map[string]any{"id": mbTrack, "position": position, "title": "合成曲", "length": length, "artist-credit": credit,
			"recording": map[string]any{"id": mbRecording, "title": "合成曲", "artist-credit": credit}}
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "title": "测试专辑", "artist-credit": credit, "release-group": map[string]string{"id": queueGroup},
			"media": []any{map[string]any{"position": 1, "track-count": 1, "tracks": []any{track}}}})
		return true
	})
}

func (f dryRunFixture) useLidarr(t *testing.T, items []queueItem) {
	q, e := NewLidarrQueue(syntheticLidarr(t, items, f.lidarr).URL+"/lidarr/", lidarrKeyFile(t))
	if e != nil {
		t.Fatal(e)
	}
	f.s.LidarrQueue = q
}

func startDryRun(t *testing.T, s *Store) {
	t.Helper()
	p, e := s.AutomationPolicy()
	if e == nil {
		_, e = s.SetAutomationPolicy(AutomationDryRun, p.Revision, true)
	}
	if e != nil {
		t.Fatal(e)
	}
}

func evaluate(t *testing.T, s *Store, want int) AutomationDryRunReport {
	t.Helper()
	if n, e := s.EvaluateAutomation(context.Background()); e != nil || n != want {
		t.Fatalf("evaluated %d, want %d: %v", n, want, e)
	}
	r, e := s.AutomationDryRuns(nil)
	if e != nil {
		t.Fatal(e)
	}
	return r
}

// failedRules names the failed rules of one result with their reasons.
func failedRules(r AutomationResult) map[string]string {
	out := map[string]string{}
	for _, x := range r.Results {
		if !x.Pass {
			out[x.Rule] = x.Reason
		}
	}
	return out
}

func wantFailed(t *testing.T, r AutomationResult, want map[string]string) {
	t.Helper()
	got := failedRules(r)
	if len(got) != len(want) {
		t.Fatalf("failed rules %v, want %v", got, want)
	}
	for rule, reason := range want {
		if !strings.Contains(got[rule], reason) {
			t.Fatalf("rule %s: %q, want %q (all: %v)", rule, got[rule], reason, got)
		}
	}
}

// snapshot is every saved job, change and history row, the output tree and
// the source files.
func snapshot(t *testing.T, s *Store) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{"SELECT id||':'||body FROM jobs ORDER BY id", "SELECT count(*) FROM job_changes", "SELECT count(*) FROM history"} {
		rows, e := s.db.Query(q)
		if e != nil {
			t.Fatal(e)
		}
		for rows.Next() {
			var v string
			if e = rows.Scan(&v); e != nil {
				t.Fatal(e)
			}
			b.WriteString(v + "\n")
		}
		if e = rows.Close(); e != nil {
			t.Fatal(e)
		}
	}
	for _, root := range []string{s.InputPath, s.OutputPath} {
		e := filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			info, e := d.Info()
			if e != nil {
				return e
			}
			fmt.Fprintf(&b, "%s %v %d %d", p, info.Mode(), info.Size(), info.ModTime().UnixNano())
			if info.Mode().IsRegular() {
				data, e := os.ReadFile(p)
				if e != nil {
					return e
				}
				fmt.Fprintf(&b, " %x", sha256.Sum256(data))
			}
			b.WriteString("\n")
			return nil
		})
		if e != nil && !errors.Is(e, fs.ErrNotExist) {
			t.Fatal(e)
		}
	}
	return b.String()
}

// A dry-run records which rules pass and changes no job, history, queue,
// output or source. The quiet period passes only for an unchanged source.
func TestAutomationDryRunRecordsWithoutChange(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	before := snapshot(t, s)
	r := evaluate(t, s, 1)
	if len(r.Runs) != 1 || r.Runs[0].Outcome != "review" || r.Runs[0].Stale != "" || r.Approve != 0 || r.Pending != 0 {
		t.Fatalf("report %+v", r)
	}
	wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "first sighting"})
	for _, c := range r.Waiting {
		if want := map[string]int{RuleQuietPeriod: 1}[c.Rule]; c.Count != want {
			t.Fatalf("waiting %+v", r.Waiting)
		}
	}
	if _, e := s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-9*time.Minute).Format(automationTime)); e != nil {
		t.Fatal(e)
	}
	r = evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "unchanged for 9m"})
	if _, e := s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); e != nil {
		t.Fatal(e)
	}
	r = evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{})
	if r.Runs[0].Outcome != "approve" || r.Approve != 1 {
		t.Fatalf("all rules passed but outcome %q, approve %d", r.Runs[0].Outcome, r.Approve)
	}
	if j := mustJob(t, s); j.Approved != nil || j.State != "review" {
		t.Fatalf("dry-run approved: %+v", j.State)
	}
	if after := snapshot(t, s); after != before {
		t.Fatalf("dry-run changed state:\n%s\n%s", before, after)
	}
	later := time.Now().Add(time.Minute)
	if e := os.Chtimes(f.src, later, later); e != nil {
		t.Fatal(e)
	}
	r = evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "source changed"})
}

func TestAutomationDryRunApprovalRefusal(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	j := mustJob(t, s)
	j.Owned = []OwnedFile{{Path: "missing.flac", Hash: digestText("owned")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	evaluate(t, s, 1)
	matureAutomationWitness(t, s)
	before := snapshot(t, s)
	r := evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleExclusions: "approval check: check file integrity missing.flac"})
	if r.Approve != 0 || snapshot(t, s) != before {
		t.Fatal("refused approval changed saved jobs or files")
	}
}

func TestAutomationDryRunSaveGuardRefusal(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	// Typed decoding accepts the duplicate, but the save guard must preserve
	// ambiguous saved edition evidence instead of allowing a rewrite.
	if _, err := s.db.Exec(`UPDATE jobs SET body=substr(body,1,length(body)-1)||',"DraftDate":null,"draftDate":null}'`); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	wantFailed(t, evaluate(t, s, 1).Runs[0], map[string]string{RuleQuietPeriod: "first sighting"})
	matureAutomationWitness(t, s)
	before := snapshot(t, s)
	r := evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleExclusions: "approval check: " + ErrEditionUnsupported.Error()})
	if r.Runs[0].Outcome != "review" || snapshot(t, s) != before {
		t.Fatal("save guard refusal changed saved jobs or files")
	}
}

func TestAutomationDryRunSourceChangesDuringPass(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	evaluate(t, s, 1)
	matureAutomationWitness(t, s)
	q := s.LidarrQueue
	transport := q.client.Transport
	var afterExternalChange string
	q.client.Transport = dispatchTransport(func(req *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(req)
		if err == nil {
			resp.Body = &coverArtChangeOnClose{ReadCloser: resp.Body, change: func() {
				later := time.Now().Add(time.Minute)
				if err := os.Chtimes(f.src, later, later); err != nil {
					t.Error(err)
				}
				afterExternalChange = snapshot(t, s)
			}}
		}
		return resp, err
	})
	r := evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleExclusions: "source changed during the dry-run pass"})
	if r.Approve != 0 || snapshot(t, s) != afterExternalChange {
		t.Fatal("changed source passed or dry-run changed saved jobs or files")
	}
	q.client.Transport = transport
	wantFailed(t, evaluate(t, s, 1).Runs[0], map[string]string{RuleQuietPeriod: "first sighting"})
}

func TestAutomationDryRunSourceChangesBeforeReportTransaction(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	evaluate(t, s, 1)
	matureAutomationWitness(t, s)

	const replacement = "replacement.flac"
	if err := copyDryRunSource(f.src, replacement); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	begins := 0
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		begins++
		// The save guards use the first transaction. The report uses the second.
		if begins == 2 {
			return os.Rename(filepath.Join(filepath.Dir(f.src), replacement), f.src)
		}
		return nil
	}})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	s.db = wrapped
	t.Cleanup(func() {
		wrapped.Close()
		s.db = original
	})

	r := evaluate(t, s, 1)
	if begins != 3 {
		t.Fatalf("expected guard, save and report read transactions, got %d", begins)
	}
	if r.Runs[0].Outcome != "review" {
		t.Fatalf("source replacement passed: %+v", r.Runs[0])
	}
	wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "source changed before the dry-run report was saved"})
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM automation_source_witness").Scan(&n); err != nil || n != 0 {
		t.Fatalf("kept an old quiet-period observation: %d, %v", n, err)
	}
	wantFailed(t, evaluate(t, s, 1).Runs[0], map[string]string{RuleQuietPeriod: "first sighting"})
}

func matureAutomationWitness(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
}

// Provider failures and disagreements fail their rules with a reason.
func TestAutomationDryRunProviderFailures(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	f.serveRelease(2, 10000)
	f.useLidarr(t, []queueItem{{"Wanted release", queueGroup}})
	r := evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "first sighting", RuleLidarrQueue: "still busy", RuleCatalogue: "Proposed track",
		RuleDuration: "more than 3 s apart", RuleEdition: "invalid release layout"})
	f.mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	if _, e := s.db.Exec("DELETE FROM musicbrainz_cache"); e != nil {
		t.Fatal(e)
	}
	s.LidarrQueue = nil
	r = evaluate(t, s, 1)
	got := failedRules(r.Runs[0])
	for _, rule := range []string{RuleCatalogue, RuleDuration, RuleEdition} {
		if !strings.Contains(got[rule], "no MusicBrainz") {
			t.Fatalf("rule %s passed or lacks the failure: %v", rule, got)
		}
	}
	if !strings.Contains(got[RuleLidarrQueue], "not set up") {
		t.Fatalf("missing queue check passed: %v", got)
	}
}

func TestAutomationDryRunSharesLidarrSnapshot(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	items := make([]queueItem, lidarrQueuePageSize+1)
	for i := range items {
		items[i] = queueItem{fmt.Sprintf("Import %d", i), otherGroup}
	}
	f.useLidarr(t, items)
	j := Job{Source: "Synthetic/other.flac", SourceHash: digestText("other"), State: "review",
		Proposed: Metadata{Tags: map[string][]string{"MUSICBRAINZ_RELEASEGROUPID": {otherGroup}}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	r := evaluate(t, s, 2)
	if clear, busy := failedRules(r.Runs[0])[RuleLidarrQueue], failedRules(r.Runs[1])[RuleLidarrQueue]; clear != "" || !strings.Contains(busy, "26 queue item(s)") || f.lidarr.Load() != 4 {
		t.Fatalf("clear group %q, busy group %q; %d queue requests", clear, busy, f.lidarr.Load())
	}
}

func TestAutomationLidarrSnapshotIgnoresCanceledJobRead(t *testing.T) {
	f := newDryRunFixture(t)
	q := f.s.LidarrQueue
	transport := q.client.Transport
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requests := 0
	q.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			cancel()
			return nil, r.Context().Err()
		}
		return transport.RoundTrip(r)
	})
	var queue automationQueue
	j := mustJob(t, f.s)
	if result := f.s.lidarrRule(ctx, j, &queue); result.Pass {
		t.Fatal("cancelled read passed the queue rule")
	}
	if result := f.s.lidarrRule(t.Context(), j, &queue); !result.Pass || requests != 2 {
		t.Fatalf("next job inherited the cancellation: %+v, %d attempts", result, requests)
	}
}

func TestAutomationDryRunStopsSendingAfterPolicyChanges(t *testing.T) {
	t.Run("MusicBrainz retry", func(t *testing.T) {
		f := newDryRunFixture(t)
		startDryRun(t, f.s)
		f.s.MusicBrainz.interval = 25 * time.Millisecond
		requests := 0
		f.s.MusicBrainz.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
			requests++
			return &http.Response{StatusCode: http.StatusBadGateway, Body: relationshipResponseBody{
				Reader: strings.NewReader(""), close: func() {
					if requests != 1 {
						return
					}
					// Restarting does not authorize the earlier pass.
					off, err := f.s.SetAutomationPolicy(AutomationOff, 1, false)
					if err == nil {
						_, err = f.s.SetAutomationPolicy(AutomationDryRun, off.Revision, true)
					}
					if err != nil {
						t.Errorf("switch dry-run policy: %v", err)
					}
				},
			}}, nil
		})
		if r := evaluate(t, f.s, 0); len(r.Runs) != 0 || requests != 1 || f.lidarr.Load() != 0 {
			t.Fatalf("results %d, MusicBrainz requests %d, Lidarr requests %d", len(r.Runs), requests, f.lidarr.Load())
		}
	})
	t.Run("song field excluded before retry", func(t *testing.T) {
		f := newDryRunFixture(t)
		startDryRun(t, f.s)
		j := mustJob(t, f.s)
		f.s.MusicBrainz.interval = 25 * time.Millisecond
		requests := 0
		f.s.MusicBrainz.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
			requests++
			return &http.Response{StatusCode: http.StatusBadGateway, Body: relationshipResponseBody{
				Reader: strings.NewReader(""), close: func() {
					if requests == 1 {
						if err := f.s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"MUSICBRAINZ_ALBUMID": {ExcludeMatch: true}}, nil); err != nil {
							t.Error(err)
						}
					}
				},
			}}, nil
		})
		if report := evaluate(t, f.s, 0); requests != 1 || len(report.Runs) != 0 || f.lidarr.Load() != 0 {
			t.Fatal("stale pass used excluded identifiers", requests, report.Runs, f.lidarr.Load())
		}
	})
	t.Run("Lidarr next page", func(t *testing.T) {
		f := newDryRunFixture(t)
		startDryRun(t, f.s)
		items := make([]queueItem, lidarrQueuePageSize+1)
		for i := range items {
			items[i] = queueItem{fmt.Sprintf("Import %d", i), otherGroup}
		}
		f.useLidarr(t, items)
		q := f.s.LidarrQueue
		transport := q.client.Transport
		q.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
			resp, err := transport.RoundTrip(r)
			if err == nil && f.lidarr.Load() == 1 {
				resp.Body = &coverArtChangeOnClose{ReadCloser: resp.Body, change: func() {
					if _, err := f.s.SetAutomationPolicy(AutomationOff, 1, false); err != nil {
						t.Errorf("stop dry-run: %v", err)
					}
				}}
			}
			return resp, err
		})
		if r := evaluate(t, f.s, 0); len(r.Runs) != 0 || f.lidarr.Load() != 1 {
			t.Fatalf("results %d, Lidarr requests %d", len(r.Runs), f.lidarr.Load())
		}
	})
}

func TestAutomationDryRunLidarrFallbackNeedsObservedSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "Synthetic/track.flac", SourceHash: digestText("observed bytes")}
	at := time.Now().UTC().Truncate(time.Second)
	hint := LidarrHint{Revision: 1, ReportedPath: "/reported/" + j.Source, Prefix: "/reported",
		Relative: j.Source, ReleaseGroup: queueGroup, State: "observed", Received: at, Observed: at, SourceHash: j.SourceHash}
	putHint := func(h LidarrHint) {
		if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) }); err != nil {
			t.Fatal(err)
		}
	}
	putHint(hint)
	olderPath := hint
	olderPath.ReportedPath, olderPath.Prefix = "/older/"+j.Source, "/older"
	putHint(olderPath)
	if group, reason := s.releaseGroup(t.Context(), j); group != queueGroup || reason != "" {
		t.Fatalf("observed source: group %q, reason %q", group, reason)
	}
	replacement := j
	replacement.SourceHash = digestText("replacement bytes")
	if group, reason := s.releaseGroup(t.Context(), replacement); group != "" || !strings.Contains(reason, "did not observe this source version") {
		t.Fatalf("replacement source: group %q, reason %q", group, reason)
	}
	// A new event can update the lower row ID under an earlier mapping.
	if err := s.RecordLidarr(LidarrReport{Files: []LidarrFile{{Path: hint.ReportedPath}}}, hint.Prefix); err != nil {
		t.Fatal(err)
	}
	if group, reason := s.releaseGroup(t.Context(), j); group != "" || !strings.Contains(reason, "did not observe this source version") {
		t.Fatalf("fresh pending report: group %q, reason %q", group, reason)
	}
}

// With the policy off a pass reads no job and sends no request. A dry-run
// pass evaluates at most 20 jobs, never-evaluated jobs first.
func TestAutomationDryRunOffAndBounded(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	for i := range AutomationDryRunLimit {
		j := Job{Source: fmt.Sprintf("Synthetic/%02d.flac", i), SourceHash: digestText(fmt.Sprint("synthetic ", i)), State: "review"}
		if e := s.save(&j); e != nil {
			t.Fatal(e)
		}
	}
	r := evaluate(t, s, 0)
	if len(r.Runs) != 0 || r.Pending != AutomationDryRunLimit+1 || f.mb.count() != 0 || f.lidarr.Load() != 0 {
		t.Fatalf("off policy evaluated: runs=%d pending=%d requests=%d/%d", len(r.Runs), r.Pending, f.mb.count(), f.lidarr.Load())
	}
	startDryRun(t, s)
	if r = evaluate(t, s, AutomationDryRunLimit); r.Pending != 1 {
		t.Fatalf("pending %d", r.Pending)
	}
	wantFailed(t, r.Runs[1], map[string]string{RuleQuietPeriod: "cannot read", RuleLidarrQueue: "no release group", RuleIdentifiers: "",
		RuleCatalogue: "no MusicBrainz", RuleDuration: "no MusicBrainz", RuleAudio: "no fingerprint result for this source",
		RuleEdition: "no MusicBrainz", RuleCore: "TITLE is required"})
	if r = evaluate(t, s, AutomationDryRunLimit); r.Pending != 0 {
		t.Fatalf("the last job waited: pending %d", r.Pending)
	}
	p, _ := s.AutomationPolicy()
	if _, e := s.SetAutomationPolicy(AutomationOff, p.Revision, false); e != nil {
		t.Fatal(e)
	}
	requests := f.mb.count()
	if evaluate(t, s, 0); f.mb.count() != requests {
		t.Fatal("off policy sent a request")
	}
}

// A result is stale after its job changes, and current after the next pass.
func TestAutomationDryRunStale(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	evaluate(t, s, 1)
	j := mustJob(t, s)
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	r, e := s.AutomationDryRuns(nil)
	if e != nil || r.Runs[0].Stale != "the review changed" || r.Stale != 1 || r.Waiting[0].Count != 0 {
		t.Fatalf("report %+v %v", r, e)
	}
	if r = evaluate(t, s, 1); r.Runs[0].Stale != "" || r.Stale != 0 {
		t.Fatalf("report %+v", r)
	}
	if _, err := s.SetAutomationPolicy(AutomationOff, r.Policy.Revision, false); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	r, e = s.AutomationDryRuns(nil)
	if e != nil || r.Runs[0].Stale != "the automation policy changed" || r.Stale != 1 || r.Approve != 0 || r.Waiting[0].Count != 0 {
		t.Fatalf("report after renewed consent %+v %v", r, e)
	}
	if r = evaluate(t, s, 1); r.Runs[0].Stale != "" || r.Stale != 0 {
		t.Fatalf("report after re-evaluation %+v", r)
	}
}

func TestAutomationDryRunStalePriorityAndMembership(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	j := mustJob(t, s)
	order := s.Settings().Priority
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(json_remove(body,'$.State'),'$.state','review') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	evaluate(t, s, 1)
	if _, err := s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
	if r := evaluate(t, s, 1); r.Approve != 1 {
		t.Fatalf("initial evaluation did not pass: %+v", r.Runs)
	}
	checkStale := func(want string) {
		t.Helper()
		r, err := s.AutomationDryRuns(nil)
		if err != nil || r.Approve != 0 || r.Stale != 1 || len(r.Runs) != 1 || r.Runs[0].Outcome != "approve" || r.Runs[0].Stale != want {
			t.Fatalf("saved result after %q: %+v, %v", want, r, err)
		}
	}
	if _, err := s.db.Exec("DELETE FROM automation_run_basis"); err != nil {
		t.Fatal(err)
	}
	checkStale("this evaluation predates the saved priority and membership checks")
	evaluate(t, s, 1)
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	checkStale("metadata source priority changed")
	before := evaluate(t, s, 1)
	if before.Approve != 1 {
		t.Fatalf("new priority did not pass: %+v", before.Runs)
	}
	if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)`, j.ID, editionBodyDigest("synthetic hold")); err != nil {
		t.Fatal(err)
	}
	checkStale("saved library jobs, edition evidence or Lidarr reports changed")
	if _, err := s.db.Exec("DELETE FROM edition_capacity_holds WHERE job=?", j.ID); err != nil {
		t.Fatal(err)
	}
	before = evaluate(t, s, 1)
	if before.Approve != 1 {
		t.Fatalf("evaluation after removing the hold did not pass: %+v", before.Runs)
	}
	// The provider response arrives after a second track has entered the group.
	q := s.LidarrQueue
	transport := q.client.Transport
	q.client.Transport = dispatchTransport(func(req *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(req)
		if err == nil {
			resp.Body = &coverArtChangeOnClose{ReadCloser: resp.Body, change: func() {
				if err := copyDryRunSource(f.src, "Duplicate.flac"); err != nil {
					t.Error(err)
					return
				}
				if n, err := s.Scan(t.Context()); err != nil || n != 1 {
					t.Errorf("scan changes=%d: %v", n, err)
				}
			}}
		}
		return resp, err
	})
	after := evaluate(t, s, 0)
	if len(after.Runs) != 1 || !after.Runs[0].At.Equal(before.Runs[0].At) {
		t.Fatalf("changed membership replaced the last result: %+v", after.Runs)
	}
	checkStale("saved library jobs, edition evidence or Lidarr reports changed")
	q.client.Transport = transport
	for _, run := range evaluate(t, s, 2).Runs {
		if reason := failedRules(run)[RuleEdition]; !strings.Contains(reason, "2 jobs, need exactly one") {
			t.Fatalf("job %d did not detect its duplicate: %q", run.Job, reason)
		}
	}
}

func copyDryRunSource(source, name string) error {
	raw, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(source), name), raw, 0600)
}

// Jobs that cannot be evaluated record a failure and take their turn at the
// back, so they never keep the pass from reaching other Review jobs. A job
// larger than the read limit is counted, never parsed.
func TestAutomationDryRunUnreadableDoesNotBlock(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	for i := range AutomationDryRunLimit {
		// The body names another job, so decoding refuses it.
		if _, e := s.db.Exec("INSERT INTO jobs(source, body) VALUES(?, ?)", fmt.Sprintf("Synthetic/bad-%02d.flac", i), `{"ID":-7,"State":"review"}`); e != nil {
			t.Fatal(e)
		}
	}
	big := `{"State":"review","Pad":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"}`
	if _, e := s.db.Exec("INSERT INTO jobs(source, body) VALUES('Synthetic/big.flac', ?)", big); e != nil {
		t.Fatal(e)
	}
	startDryRun(t, s)
	for range 2 {
		if _, e := s.EvaluateAutomation(context.Background()); e == nil || !strings.Contains(e.Error(), "does not match row key") {
			t.Fatalf("pass error = %v", e)
		}
	}
	r, e := s.AutomationDryRuns(nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Pending != 0 || r.Unreadable != AutomationDryRunLimit || r.TooLarge != 1 || len(r.Runs) != AutomationDryRunLimit+1 {
		t.Fatalf("pending=%d unreadable=%d too large=%d runs=%d", r.Pending, r.Unreadable, r.TooLarge, len(r.Runs))
	}
	for _, run := range r.Runs {
		if run.JobRevision == automationUnreadable && (run.Outcome != "review" || run.Stale != "" || !strings.Contains(run.Results[0].Reason, "could not be evaluated")) {
			t.Fatalf("unreadable run %+v", run)
		}
	}
}

func TestAutomationDryRunRefusesMismatchedSource(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	j := mustJob(t, s)
	if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", "Other/source.flac", j.ID); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	if _, err := s.EvaluateAutomation(t.Context()); !errors.Is(err, errJobMembership) {
		t.Fatalf("evaluation error = %v, want membership refusal", err)
	}
	if f.mb.count() != 0 || f.lidarr.Load() != 0 {
		t.Fatal("a source mismatch sent provider requests")
	}
	r, err := s.AutomationDryRuns(nil)
	if err != nil || r.Unreadable != 1 || len(r.Runs) != 1 || r.Runs[0].Outcome != "review" {
		t.Fatalf("report = %+v, error = %v", r, err)
	}
}

// The audio rule needs a result for this source version with a score of at
// least 0.90 for the tagged recording.
func TestAutomationDryRunAudioEvidence(t *testing.T) {
	for name, c := range map[string]struct {
		score float64
		hash  bool
		want  string
	}{
		"below threshold": {0.89, true, "0.89"},
		"other source":    {0.95, false, "no fingerprint result for this source"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDryRunFixture(t)
			s := f.s
			j := mustJob(t, s)
			j.AcoustID.Results[0].Score = c.score
			if !c.hash {
				j.AcoustID.SourceHash = digestText("another version")
			}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			startDryRun(t, s)
			r := evaluate(t, s, 1)
			wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "first sighting", RuleAudio: c.want})
		})
	}
}

func TestAutomationDryRunFingerprintLookup(t *testing.T) {
	match := fmt.Sprintf(`{"id":%q}`, mbRecording)
	for _, tc := range []struct {
		name, recordings, rule, refusal string
		status                          int
		selection                       *RecordingObservation
	}{
		{name: "match", recordings: match},
		{name: "mismatch", recordings: fmt.Sprintf(`{"id":%q}`, mbTrack), rule: RuleAudio, refusal: "best fingerprint score"},
		{name: "ambiguous", recordings: fmt.Sprintf(`{"id":%q},{"id":%q}`, mbRecording, mbTrack), rule: RuleAudio, refusal: "also matches a different recording"},
		{name: "provider failure", status: http.StatusBadRequest, rule: RuleAudio, refusal: "fingerprint lookup: AcoustID returned an unexpected response (HTTP 400)"},
		{name: "version 3 consent", recordings: match},
		{name: "conditional relationship choice", recordings: match, rule: RuleExclusions, refusal: "started relationship choice",
			selection: &RecordingObservation{RelationshipChoice: &RecordingRelationshipChoice{}}},
		{name: "conditional relationship preview", recordings: match, rule: RuleExclusions, refusal: "started relationship choice",
			selection: &RecordingObservation{RelationshipObservation: &RecordingRelationshipObservation{Status: "observed"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDryRunFixture(t)
			s := f.s
			j := mustJob(t, s)
			if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=12", "-ac", "2", f.src); err != nil {
				t.Fatal(err)
			}
			if err := taglib.WriteTags(f.src, j.Proposed.Tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.serveRelease(1, 12000)
			if tc.selection != nil {
				j := mustJob(t, s)
				j.RecordingSearch = &RecordingSearch{Selected: tc.selection}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.URL.Path != "/v2/lookup" ||
					r.Form.Get("fingerprint") == "" || r.Form.Get("duration") != "12" || r.Form.Get("client") != "synthetic-key" {
					t.Error("invalid fingerprint request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					return
				}
				fmt.Fprintf(w, `{"status":"ok","results":[{"id":%q,"score":0.95,"recordings":[%s]}]}`, mbReleaseID, tc.recordings)
			}))
			defer provider.Close()
			s.AcoustID.Base = provider.URL
			if err := s.AcoustID.SetKey("synthetic-key"); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, s)
			evaluate(t, s, 0)
			startDryRun(t, s)
			evaluate(t, s, 1)
			if calls.Load() != 0 {
				t.Fatal("sent a fingerprint before the quiet period")
			}
			matureAutomationWitness(t, s)
			if tc.name == "version 3 consent" {
				if _, err := s.db.Exec("UPDATE automation_policy SET rules=3"); err != nil {
					t.Fatal(err)
				}
				evaluate(t, s, 0)
				if calls.Load() != 0 {
					t.Fatal("sent a fingerprint under version 3 consent")
				}
				startDryRun(t, s)
			}
			if tc.selection != nil {
				r := evaluate(t, s, 1)
				if calls.Load() != 0 || r.Runs[0].Outcome != "review" || mustJob(t, s).State != "review" || snapshot(t, s) != before {
					t.Fatalf("pending choice: %d fingerprint requests, dry-run outcome %q", calls.Load(), r.Runs[0].Outcome)
				}
				wantFailed(t, r.Runs[0], map[string]string{RuleAudio: "no fingerprint result for this source", tc.rule: tc.refusal})
				return
			}
			passes := 2
			if tc.status != 0 {
				passes = 1
			}
			for range passes {
				r := evaluate(t, s, 1)
				if tc.refusal == "" {
					wantFailed(t, r.Runs[0], nil)
				} else {
					wantFailed(t, r.Runs[0], map[string]string{tc.rule: tc.refusal})
					if r.Runs[0].Outcome != "review" {
						t.Fatalf("unexpected dry-run outcome %q", r.Runs[0].Outcome)
					}
				}
				if (r.Approve == 1) != (tc.refusal == "") {
					t.Fatalf("unexpected approval count %d", r.Approve)
				}
			}
			if calls.Load() != 1 || snapshot(t, s) != before {
				t.Fatalf("dry-run made %d requests or changed saved jobs or files", calls.Load())
			}
		})
	}
}

// A file that changed after its last scan starts no quiet period: its tags,
// duration and fingerprint describe the old bytes.
func TestAutomationDryRunFileChangedAfterScan(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	if e := taglib.WriteTags(f.src, map[string][]string{"COMMENT": {"changed after scan"}}, 0); e != nil {
		t.Fatal(e)
	}
	startDryRun(t, s)
	r := evaluate(t, s, 1)
	if got := failedRules(r.Runs[0])[RuleQuietPeriod]; !strings.Contains(got, "changed after the last scan") {
		t.Fatalf("quiet period %q", got)
	}
	var n int
	if e := s.db.QueryRow("SELECT count(*) FROM automation_source_witness").Scan(&n); e != nil || n != 0 {
		t.Fatalf("witness saved for unscanned bytes: %d %v", n, e)
	}
}

func TestAutomationDryRunRefusesInvalidCoreMetadata(t *testing.T) {
	f := newDryRunFixture(t)
	startDryRun(t, f.s)
	for _, tc := range []struct{ field, value, reason string }{
		{"DISCNUMBER", "1/10000", "DISCNUMBER total"},
		{"ALBUMARTIST", "Artist\tEnsemble", "unsupported control character or length in ALBUMARTIST"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			j := mustJob(t, f.s)
			original := j.Proposed.Tags[tc.field]
			j.Proposed.Tags[tc.field] = []string{tc.value}
			if err := f.s.save(&j); err != nil {
				t.Fatal(err)
			}
			r := evaluate(t, f.s, 1)
			if got := failedRules(r.Runs[0])[RuleCore]; !strings.Contains(got, tc.reason) {
				t.Errorf("core refusal = %q, want %q", got, tc.reason)
			}
			j.Proposed.Tags[tc.field] = original
			if err := f.s.save(&j); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Each saved or pending decision that needs a person fails Exclusions.
func TestAutomationDryRunExclusions(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	base := mustJob(t, s)
	if r := s.exclusionsRule(t.Context(), base, nil, nil); !r.Pass {
		t.Fatalf("clean job failed: %s", r.Reason)
	}
	for name, c := range map[string]struct {
		change func(*Job)
		want   string
	}{
		"classification draft": {func(j *Job) { j.DraftClassification = &ClassificationDraft{} }, "classification draft"},
		"Chinese request":      {func(j *Job) { j.FirstChineseAlbumArtistRequest = &ChineseTitleRequest{} }, "Chinese conversion choice"},
		"skipped source":       {func(j *Job) { j.SkippedSourceHash = j.SourceHash }, "skipped"},
		"pending journal":      {func(j *Job) { j.Pending = &Journal{} }, "journal is pending"},
		"started date":         {func(j *Job) { j.DraftDate = &FirstDate{} }, "started date choice"},
		"refused match":        {func(j *Job) { j.RefusedMatch = &RefusedMatch{Recording: mbRecording, SourceHash: j.SourceHash} }, "refusal of the match"},
		"relationship draft":   {func(j *Job) { j.DraftRelationships = &RelationshipDraft{} }, "started relationship choice"},
	} {
		j := base
		c.change(&j)
		if r := s.exclusionsRule(t.Context(), j, nil, nil); r.Pass || !strings.Contains(r.Reason, c.want) {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

// A result row is stale after the rules change. The report reads more than
// 1000 rows without holding the only database connection.
func TestAutomationDryRunReportLimits(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	evaluate(t, s, 1)
	if _, e := s.db.Exec("UPDATE automation_dry_runs SET rules_version=0"); e != nil {
		t.Fatal(e)
	}
	if r, e := s.AutomationDryRuns(nil); e != nil || r.Runs[0].Stale != "the rules changed" {
		t.Fatalf("report %+v %v", r, e)
	}
	if _, e := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1000 UNION ALL SELECT i+1 FROM n WHERE i < 2001)
		INSERT INTO automation_dry_runs(job,job_revision,source_hash,policy_revision,rules_version,at,outcome,results)
		SELECT i, job_revision, source_hash, policy_revision, rules_version, at, outcome, results FROM n, automation_dry_runs WHERE job=1`); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() {
		r, e := s.AutomationDryRuns(nil)
		if e != nil {
			done <- e
			return
		}
		if len(r.Runs) != automationReportLimit || r.Runs[0].Job != 1 || r.NextAfter == nil || *r.NextAfter != 1998 {
			done <- fmt.Errorf("first page has %d results and cursor %v", len(r.Runs), r.NextAfter)
			return
		}
		next, e := s.AutomationDryRuns(r.NextAfter)
		if e == nil && (len(next.Runs) != 3 || next.Runs[0].Job != 1999 || next.Runs[2].Job != 2001 || next.NextAfter != nil) {
			e = fmt.Errorf("unexpected final page: %+v", next)
		}
		done <- e
	}()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("report waited for the database connection")
	}
}

func TestAutomationDryRunRefusesAmbiguousCatalogueLayout(t *testing.T) {
	f := newDryRunFixture(t)
	f.mb.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		credit := []any{map[string]any{"name": "Artist"}}
		track := map[string]any{"id": mbTrack, "position": 1, "title": "Track", "length": 1000, "artist-credit": credit,
			"recording": map[string]any{"id": mbRecording, "title": "Track", "artist-credit": credit}}
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "title": "Album", "artist-credit": credit,
			"media": []any{map[string]any{"position": 1, "track-count": 2, "tracks": []any{track, track}}}})
		return true
	})
	startDryRun(t, f.s)
	if reason := failedRules(evaluate(t, f.s, 1).Runs[0])[RuleEdition]; !strings.Contains(reason, "invalid release layout") {
		t.Fatalf("edition refusal = %q", reason)
	}
}

// A saved release membership can use a legacy JSON key spelling. A second
// job for the same release-track must still block the edition rule.
func TestAutomationDryRunCountsLegacyEditionMember(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	j := mustJob(t, s)
	j.Release = &Membership{ID: 1}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE unrelated(id) AS (VALUES(3) UNION ALL SELECT id+1 FROM unrelated WHERE id<1102)
		INSERT INTO jobs(id,source,body) SELECT id, printf('Unrelated/%d.flac',id),
		json_object('ID',id,'Source',printf('Unrelated/%d.flac',id),'State','skipped',
		'Release',CASE WHEN id<=203 THEN json_object('ID',1) END) FROM unrelated`); err != nil {
		t.Fatal(err)
	}
	startDryRun(t, s)
	if reason := failedRules(evaluate(t, s, 1).Runs[0])[RuleEdition]; reason != "" {
		t.Fatalf("complete edition failed: %s", reason)
	}
	const peerSource = "Another folder/duplicate.flac"
	if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body)
		SELECT 2, ?, json_set(json_remove(body,'$.Release'), '$.release', json_object('id',1), '$.ID',2, '$.Source',?,
			'$.State','published', '$.Approved',json_extract(body,'$.Proposed'), '$.ApprovedSourceHash',json_extract(body,'$.SourceHash'))
		FROM jobs WHERE id=?`, peerSource, peerSource, j.ID); err != nil {
		t.Fatal(err)
	}
	if reason := failedRules(evaluate(t, s, 1).Runs[0])[RuleEdition]; !strings.Contains(reason, "2 jobs, need exactly one") {
		t.Fatalf("edition refusal = %q", reason)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.state','skipped') WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	if reason := failedRules(evaluate(t, s, 1).Runs[0])[RuleEdition]; !strings.Contains(reason, "repeated State field") {
		t.Fatalf("ambiguous edition member refusal = %q", reason)
	}
	peer := Job{ID: 2, Source: peerSource, State: "published", Release: &Membership{ID: 1}, Approved: &j.Proposed}
	if _, err := s.db.Exec("UPDATE jobs SET body=body||? WHERE id=1102", strings.Repeat(" ", MaxInitialRecordBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM jobs WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if reason := failedRules(evaluate(t, s, 1).Runs[0])[RuleEdition]; reason != "" {
		t.Fatalf("unrelated oversized job blocked edition: %q", reason)
	}
	raw, err := json.Marshal(peer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", peer.ID, peer.Source, string(raw)+strings.Repeat(" ", MaxInitialRecordBytes)); err != nil {
		t.Fatal(err)
	}
	if reason := failedRules(evaluate(t, s, 1).Runs[0])[RuleEdition]; !strings.Contains(reason, "2 jobs, need exactly one") {
		t.Fatalf("oversized edition member refusal = %q", reason)
	}
}

// An item without album data blocks each release, but the text must not say
// that the item belongs to the release of this track.
func TestAutomationLidarrRuleNamesTheUnknownItem(t *testing.T) {
	f := newDryRunFixture(t)
	startDryRun(t, f.s)
	for want, items := range map[string][]queueItem{
		"1 queue item(s) without album data, so nobody can know if they belong to release group " + queueGroup + ": Unrelated download": {{"Unrelated download", ""}},
		"Lidarr is still busy with release group " + queueGroup + ": 1 queue item(s): Wanted release":                                   {{"Wanted release", queueGroup}, {"Unrelated download", ""}},
	} {
		f.useLidarr(t, items)
		got := failedRules(evaluate(t, f.s, 1).Runs[0])[RuleLidarrQueue]
		if !strings.Contains(got, want) {
			t.Errorf("reason %q, want %q", got, want)
		}
		if len(items) == 1 && strings.Contains(got, "still busy") {
			t.Errorf("the text blames the release of the track: %q", got)
		}
	}
}

// A track in no release must agree with the approved album and ordered
// album-artist values of tracks in its folder.
func TestAutomationDryRunFolderAlbum(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	j := mustJob(t, s)
	j.Proposed.Tags["ALBUMARTIST"] = []string{"Artist", "Ensemble"}
	check := func() AutomationRuleResult {
		group := &automationGroup{}
		err := s.readAutomationGroups(t.Context(), map[automationGroupKey]*automationGroup{automationGroupOf(j): group})
		members, err := group.forJob(j, err)
		return s.exclusionsRule(t.Context(), j, members, err)
	}
	other := Job{Source: filepath.Join(filepath.Dir(j.Source), "approved.flac"), SourceHash: digestText("approved"), State: "failed",
		Approved: &Metadata{Tags: map[string][]string{"ALBUM": {j.Shown("ALBUM") + " (Remastered)"}, "ALBUMARTIST": {"Artist", "Ensemble"}}}}
	other.ApprovedSourceHash = other.SourceHash
	if e := s.save(&other); e != nil {
		t.Fatal(e)
	}
	if r := check(); r.Pass || !strings.Contains(r.Reason, "ALBUM must agree") {
		t.Fatalf("%+v", r)
	}
	other.Approved.Tags["ALBUM"] = []string{j.Shown("ALBUM")}
	if e := s.save(&other); e != nil {
		t.Fatal(e)
	}
	if r := check(); !r.Pass {
		t.Fatalf("agreeing folder failed: %s", r.Reason)
	}
	other.Approved.Tags["ALBUMARTIST"] = []string{"Ensemble", "Artist"}
	if e := s.save(&other); e != nil {
		t.Fatal(e)
	}
	if r := check(); r.Pass || !strings.Contains(r.Reason, "ALBUMARTIST must agree") {
		t.Fatalf("reordered album artists: %+v", r)
	}
	if err := s.Action(other.ID, other.Revision, "skip"); err != nil {
		t.Fatal(err)
	}
	if r := check(); r.Pass || !strings.Contains(r.Reason, "ALBUMARTIST must agree") {
		t.Fatalf("skipped peer with a saved approval: %+v", r)
	}
	j.Approved = &Metadata{Tags: map[string][]string{"ALBUM": {j.Shown("ALBUM")}, "ALBUMARTIST": {"Artist", "Ensemble"}}}
	j.ApprovedSourceHash = j.SourceHash
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if r := check(); !r.Pass {
		t.Fatalf("unchanged approval failed: %s", r.Reason)
	}
}
