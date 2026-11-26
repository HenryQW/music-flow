package flow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.senan.xyz/taglib"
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
		track := map[string]any{"id": mbTrack, "position": position, "title": "合成曲", "length": length, "artist-credit": credit,
			"recording": map[string]any{"id": mbRecording, "title": "合成曲", "artist-credit": credit}}
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "title": "测试专辑", "artist-credit": credit,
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
	r, e := s.AutomationDryRuns()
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

// Provider failures and disagreements fail their rules with a reason.
func TestAutomationDryRunProviderFailures(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	startDryRun(t, s)
	f.serveRelease(2, 10000)
	f.useLidarr(t, []queueItem{{"Wanted release", queueGroup}})
	r := evaluate(t, s, 1)
	wantFailed(t, r.Runs[0], map[string]string{RuleQuietPeriod: "first sighting", RuleLidarrQueue: "still busy", RuleCatalogue: "Proposed track",
		RuleDuration: "more than 3 s apart", RuleEdition: "disc 1 track 2"})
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
		RuleEdition: "no MusicBrainz", RuleCore: "TITLE is empty"})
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
	r, e := s.AutomationDryRuns()
	if e != nil || r.Runs[0].Stale != "the review changed" || r.Stale != 1 || r.Waiting[0].Count != 0 {
		t.Fatalf("report %+v %v", r, e)
	}
	if r = evaluate(t, s, 1); r.Runs[0].Stale != "" || r.Stale != 0 {
		t.Fatalf("report %+v", r)
	}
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
	r, e := s.AutomationDryRuns()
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

// Each saved or pending decision that needs a person fails Exclusions.
func TestAutomationDryRunExclusions(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	base := mustJob(t, s)
	if r := s.exclusionsRule(base); !r.Pass {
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
	} {
		j := base
		c.change(&j)
		if r := s.exclusionsRule(j); r.Pass || !strings.Contains(r.Reason, c.want) {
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
	if r, e := s.AutomationDryRuns(); e != nil || r.Runs[0].Stale != "the rules changed" {
		t.Fatalf("report %+v %v", r, e)
	}
	if _, e := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1000 UNION ALL SELECT i+1 FROM n WHERE i < 2001)
		INSERT INTO automation_dry_runs(job,job_revision,source_hash,policy_revision,rules_version,at,outcome,results)
		SELECT i, job_revision, source_hash, policy_revision, rules_version, at, outcome, results FROM n, automation_dry_runs WHERE job=1`); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() {
		r, e := s.AutomationDryRuns()
		if e == nil && !r.Truncated {
			e = errors.New("report not truncated")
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

// A track in no release fails Exclusions when an approved track in its
// folder has another album, as approval refuses it.
func TestAutomationDryRunFolderAlbum(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	j := mustJob(t, s)
	other := Job{Source: filepath.Join(filepath.Dir(j.Source), "approved.flac"), SourceHash: digestText("approved"), State: "done",
		Approved: &Metadata{Tags: map[string][]string{"ALBUM": {j.Shown("ALBUM") + " (Remastered)"}, "ALBUMARTIST": {j.Shown("ALBUMARTIST")}}}}
	other.ApprovedSourceHash = other.SourceHash
	if e := s.save(&other); e != nil {
		t.Fatal(e)
	}
	if r := s.exclusionsRule(j); r.Pass || !strings.Contains(r.Reason, "ALBUM must agree") {
		t.Fatalf("%+v", r)
	}
	other.Approved.Tags["ALBUM"] = []string{j.Shown("ALBUM")}
	if e := s.save(&other); e != nil {
		t.Fatal(e)
	}
	if r := s.exclusionsRule(j); !r.Pass {
		t.Fatalf("agreeing folder failed: %s", r.Reason)
	}
}
