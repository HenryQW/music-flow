package flow

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The record request uses the same provider lock and cooldown as summary search.
func TestLRCLIBSelectedRecordSharedCooldown(t *testing.T) {
	c := newLRCLIB(nil)
	c.interval = 0
	c.client = lrclibFixtureClient(lrclibFixtures)
	j := lrclibLyricJob()
	sel, err := selectLRCLIBRecord(j, 4101)
	if err != nil {
		t.Fatal(err)
	}
	r := &lrclibRecordRequest{job: j, selection: sel}
	if _, _, err = c.request(context.Background(), "", "", r); err != nil {
		t.Fatal(err)
	}
	if r.outcome.Status != "candidate" || r.outcome.ResponseSHA256 == "" {
		t.Fatalf("unexpected outcome: %+v", r.outcome)
	}
	c.disabled = true
	if _, _, err = c.request(context.Background(), "", "", r); err == nil {
		t.Fatal("record bypassed provider cooldown hold")
	}
	c.disabled = false
	c.next = time.Now().Add(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = c.request(ctx, "", "", r); err == nil {
		t.Fatal("record bypassed provider wait")
	}
}

func TestLRCLIBSelectedPermissionApprovalAndRebuild(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	j.Duration = 15.4
	j.Proposed.Tags["TITLE"] = []string{"Lanterns on Still Water"}
	j.Proposed.Tags["ARTIST"] = []string{"Fixture Ensemble"}
	j.Proposed.Tags["ALBUM"] = []string{"Offline Samples"}
	j.LRCLIBSearch = &LRCLIBSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", Title: "Lanterns on Still Water", Artist: "Fixture Ensemble", Results: []LRCLIBResult{lanternResult}, ResultTitle: "Lanterns on Still Water", ResultArtist: "Fixture Ensemble", ResultAt: time.Now().UTC(), ResultRevision: j.Revision}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := lrclibFixtureClient(lrclibFixtures)
	inner := client.Transport
	client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) { calls++; return inner.RoundTrip(r) })
	s.LRCLIB.client = client
	s.LRCLIB.interval = 0
	for _, tc := range []struct {
		basis   string
		consent bool
		id      int64
	}{{"", true, 4101}, {"rights", false, 4101}, {"rights", true, 999}} {
		if _, err := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, tc.id, tc.basis, tc.consent); err == nil || calls != 0 {
			t.Fatalf("unpermitted request: %v, %d", err, calls)
		}
	}
	if _, err := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, 4101, "Synthetic rights basis", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if calls != 1 || j.LRCLIBLyrics == nil || j.LRCLIBLyrics.Status != "observed" || j.Approved != nil {
		t.Fatalf("missing preview: %+v calls=%d", j.LRCLIBLyrics, calls)
	}
	if err := s.SaveDraft(j.ID, j.Revision, map[string]string{"TITLE": "Changed title"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ChooseLRCLIBLyrics(j.ID, j.Revision, j.SourceHash, ".lrc", "Compared the synthetic recording", true, true); err == nil {
		t.Fatal("changed review identity accepted")
	}
	if err := s.SaveDraft(j.ID, j.Revision, map[string]string{"TITLE": "Lanterns on Still Water"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ChooseLRCLIBLyrics(j.ID, j.Revision, j.SourceHash, ".lrc", "", true, true); err == nil {
		t.Fatal("identity evidence omitted")
	}
	if err := s.ChooseLRCLIBLyrics(j.ID, j.Revision, j.SourceHash, ".lrc", "Compared the synthetic recording", true, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ChosenLyrics == nil || j.ChosenLyrics.LRCLIB == nil || j.ChosenLyrics.LRCLIB.Basis != "Synthetic rights basis" {
		t.Fatal("missing draft evidence")
	}
	changed := j.Proposed
	changed.Tags = maps.Clone(changed.Tags)
	changed.Tags["TITLE"] = []string{"Different recording"}
	if err := s.Approve(j.ID, j.Revision, changed, "", false, false, false, true, j.Profile); err == nil {
		t.Fatal("approved changed identity")
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved == nil || j.Approved.LRCLIBLyrics == nil || j.Approved.LRCLIBLyrics.ResponseSHA256 == "" || j.Approved.Lyrics == "" {
		t.Fatal("approved provenance missing")
	}
	var saved string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Approved.LRCLIBLyrics.futureAuthority','preserve') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("unknown approved lyric provenance was discarded")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", saved, j.ID); err != nil {
		t.Fatal(err)
	}
	original := j.Approved.Lyrics
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if j.Approved.LRCLIBLyrics.Basis != "Synthetic rights basis" || j.Approved.Lyrics != original {
		t.Fatal("approval did not survive restart")
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatalf("publication failed: %s", j.Message)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Approved.Lyrics != original || j.Approved.LRCLIBLyrics == nil || calls != 1 {
		t.Fatalf("rebuild lost saved lyrics or provenance: %s", j.Message)
	}
	if len(j.Owned) != 2 {
		t.Fatalf("missing lyric sidecar: %+v", j.Owned)
	}
	sidecar, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[1].Path))
	if err != nil || string(sidecar) != original+"\n" {
		t.Fatalf("rebuild sidecar differs: %v", err)
	}
	output, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	_, plain, parseErr := parseLyrics(".lrc", original)
	if err != nil || parseErr != nil || output.Value("LYRICS") != plain {
		t.Fatalf("rebuild embedded lyrics differ: %v %v", err, parseErr)
	}
}

func TestLRCLIBSelectedRecordRateLimitAndChangedReview(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprint("stale=", stale), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			j.LRCLIBSearch = &LRCLIBSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", Title: "Synthetic", Artist: "Artist", Results: []LRCLIBResult{lanternResult}, ResultTitle: "Synthetic", ResultArtist: "Artist", ResultAt: time.Now().UTC(), ResultRevision: j.Revision}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			calls := 0
			s.LRCLIB.interval = 0
			s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
				calls++
				if stale {
					r := lrclibResponse(200, "")
					r.Body = &lrclibChangeOnRead{ReadCloser: r.Body, change: func() {
						if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Revision',json_extract(body,'$.Revision')+1) WHERE id=?`, j.ID); err != nil {
							t.Error(err)
						}
					}}
					return r, nil
				}
				r := lrclibResponse(429, "")
				r.Header.Set("Retry-After", "30")
				return r, nil
			})}
			_, err := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, 4101, "Synthetic rights", true)
			if calls != 1 {
				t.Fatal("missing request")
			}
			if stale {
				if err == nil {
					t.Fatal("stale response accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			after := mustJob(t, s)
			if after.LRCLIBLyrics.Status != "failed" {
				t.Fatal("rate limit not visible")
			}
			until, err := time.Parse(time.RFC3339Nano, savedCooldown(t, s, "lrclib_cooldown"))
			if err != nil || time.Until(until) < 20*time.Second {
				t.Fatal("cooldown not retained", until, err)
			}
		})
	}
}
