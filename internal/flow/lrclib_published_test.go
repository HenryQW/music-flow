package flow

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func publishedLRCLIBFixture(t *testing.T) (*Store, Job, *int, *[]byte) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(func() { s.Close() })
	j, _, _ := publishedTitle(t, s)
	title, artist, album := j.Approved.Value("TITLE"), j.Approved.Value("ARTIST"), j.Approved.Value("ALBUM")
	record := LRCLIBResult{ID: 4101, Title: title, Artist: words(artist), Album: album, Duration: j.Duration, HasPlainLyrics: true, HasSyncedLyrics: true}
	sel := LRCLIBLyricSelection{Source: j.Source, SourceHash: j.SourceHash, Record: record, SearchTitle: words(title), SearchArtist: words(artist), SearchAt: time.Now().UTC(), SearchRevision: 1}
	j.Approved.LRCLIBLyrics = &LRCLIBLyricEvidence{Selection: sel, Record: sel.Record, ResponseSHA256: strings.Repeat("a", 64), Basis: "Synthetic permission", IdentityNote: "Checked synthetic recording", Title: title, Artist: artist, Album: album, Duration: j.Duration, PermittedAt: time.Now().UTC(), ObservedAt: time.Now().UTC(), ChosenAt: time.Now().UTC()}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"id": 4101, "name": title, "trackName": title, "artistName": words(artist), "albumName": album, "duration": j.Duration, "instrumental": false, "hasWordSync": false, "plainLyrics": "New synthetic lyric", "syncedLyrics": "[00:00.10]New synthetic lyric", "lyricsfile": "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.LRCLIB.interval = 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/api/get/4101" {
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	return s, j, &calls, &body
}

func TestPublishedLRCLIBRefreshReplacement(t *testing.T) {
	s, j, calls, _ := publishedLRCLIBFixture(t)
	old, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if *calls != 1 || j.PublishedLRCLIB.Status != "observed" || j.PublishedLRCLIB.Outcome.Timed == "" || j.PublishedLRCLIB.Outcome.Plain == "" {
		t.Fatalf("preview: %+v", j.PublishedLRCLIB)
	}
	if err = s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".lrc", false); err == nil {
		t.Fatal("missing confirmation accepted")
	}
	if err = s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision-1, ".lrc", true); err == nil {
		t.Fatal("stale preview accepted")
	}
	if err = s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".lrc", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.State != "queued" || !j.Approved.TimedLyrics || j.Approved.Value("LYRICS") != "New synthetic lyric" || j.Approved.LRCLIBLyrics.Basis != "Synthetic permission" || j.Approved.LRCLIBLyrics.ResponseSHA256 == strings.Repeat("a", 64) {
		t.Fatalf("bad approval: %+v", j.Approved)
	}
	current, _ := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if !bytes.Equal(old, current) {
		t.Fatal("preview or approval modified output")
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if got := published(t, s, j)["LYRICS"]; len(got) != 1 || got[0] != "New synthetic lyric" {
		t.Fatalf("published lyrics: %v", got)
	}
}

func TestPublishedLRCLIBRefreshGuards(t *testing.T) {
	s, j, calls, body := publishedLRCLIBFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*Job)
	}{
		{"manual", func(j *Job) { j.Approved.LRCLIBLyrics = nil }},
		{"lock", func(j *Job) { j.FieldPolicies = map[string]FieldPolicy{"LYRICS": {Locked: true}} }},
		{"pending", func(j *Job) { j.Pending = &Journal{} }},
		{"queued", func(j *Job) { j.State = "queued" }},
		{"pending manual lyric preview", func(j *Job) { j.LyricRefresh = &LyricChoice{} }},
		{"recording", func(j *Job) { j.Approved.Tags["TITLE"] = []string{"Other recording"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := j
			m := *j.Approved
			m.Tags = map[string][]string{}
			for k, v := range j.Approved.Tags {
				m.Tags[k] = v
			}
			copy.Approved = &m
			tc.change(&copy)
			if copy.CanRefreshLRCLIBLyrics() == nil {
				t.Fatal("unsafe refresh allowed")
			}
		})
	}
	s.LRCLIB.disabled = true
	if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if *calls != 0 || j.PublishedLRCLIB.Status != "failed" {
		t.Fatal("cooldown bypassed")
	}
	s.LRCLIB.disabled = false
	*body = bytes.ReplaceAll(*body, []byte(`"trackName":"`), []byte(`"trackName":"Changed `))
	*body = bytes.ReplaceAll(*body, []byte(`"name":"`), []byte(`"name":"Changed `))
	if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.PublishedLRCLIB.Status != "conflict" {
		t.Fatalf("changed recording accepted: %+v", j.PublishedLRCLIB)
	}
	if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".txt", true); err == nil {
		t.Fatal("conflicting record applied")
	}
}

func TestPublishedLRCLIBRefreshSourceChangesDuringRequest(t *testing.T) {
	s, j, calls, _ := publishedLRCLIBFixture(t)
	src := filepath.Join(s.InputPath, j.Source)
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	original := s.LRCLIB.client.Transport
	s.LRCLIB.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		response, e := original.RoundTrip(r)
		if e == nil {
			if e = os.WriteFile(src, []byte("changed synthetic source"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		return response, e
	})
	if err = s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err == nil {
		t.Fatal("changed source accepted")
	}
	if *calls != 1 {
		t.Fatal("fixture was not requested")
	}
	if err = os.WriteFile(src, before, 0600); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.PublishedLRCLIB.Status != "incomplete" {
		t.Fatal("late result was saved")
	}
	if err = s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".lrc", true); err == nil {
		t.Fatal("incomplete result applied")
	}
}

func TestPublishedLRCLIBRefreshChangedOutput(t *testing.T) {
	s, j, calls, _ := publishedLRCLIBFixture(t)
	if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	out := filepath.Join(s.OutputPath, j.Owned[0].Path)
	if err := os.WriteFile(out, []byte("external synthetic edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".lrc", true); err == nil {
		t.Fatal("changed output accepted")
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "external synthetic edit" {
		t.Fatal("external output was changed", err)
	}
	j = mustJob(t, s)
	if j.State != "held" || *calls != 1 {
		t.Fatal("changed output did not hold the job")
	}
}

func TestPublishedLRCLIBRefreshRechecksAfterCooldown(t *testing.T) {
	s, j, calls, _ := publishedLRCLIBFixture(t)
	s.LRCLIB.dispatch <- struct{}{}
	done := make(chan error, 1)
	go func() { done <- s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		current, err := s.Get(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.PublishedLRCLIB != nil {
			j = current
			break
		}
		if time.Now().After(deadline) {
			<-s.LRCLIB.dispatch
			t.Fatal("preview did not start")
		}
		time.Sleep(time.Millisecond)
	}
	s.mu.Lock()
	j.State = "queued"
	err := s.save(&j)
	s.mu.Unlock()
	<-s.LRCLIB.dispatch
	if err != nil {
		t.Fatal(err)
	}
	if err = <-done; err == nil {
		t.Fatal("changed job accepted after cooldown")
	}
	if *calls != 0 {
		t.Fatal("provider request sent after pending work")
	}
}

func TestPublishedLRCLIBRefreshFromFirstApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	j.Duration = 1
	j.Proposed.Tags["TITLE"] = []string{"Lanterns on Still Water"}
	j.Proposed.Tags["ARTIST"] = []string{"Fixture Ensemble"}
	j.Proposed.Tags["ALBUM"] = []string{"Offline Samples"}
	record := lanternResult
	record.Duration = 1
	j.LRCLIBSearch = &LRCLIBSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", Title: record.Title, Artist: record.Artist, Results: []LRCLIBResult{record}, ResultTitle: record.Title, ResultArtist: record.Artist, ResultAt: time.Now().UTC(), ResultRevision: j.Revision}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	lyric := "First synthetic lyric"
	s.LRCLIB.interval = 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		b, err := json.Marshal(map[string]any{"id": record.ID, "name": record.Title, "trackName": record.Title, "artistName": record.Artist, "albumName": record.Album, "duration": record.Duration, "instrumental": false, "hasWordSync": false, "plainLyrics": lyric, "syncedLyrics": "[00:00.10]" + lyric, "lyricsfile": "fixture"})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
	if _, err := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, record.ID, "Synthetic permission", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ChooseLRCLIBLyrics(j.ID, j.Revision, j.SourceHash, ".txt", "Synthetic identity", true, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	lyric = "Updated synthetic lyric"
	if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.PublishedLRCLIB.Status != "observed" {
		t.Fatalf("preview: %+v", j.PublishedLRCLIB)
	}
	if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".lrc", true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if j.Approved.Value("LYRICS") != lyric || j.Approved.LRCLIBLyrics.Basis != "Synthetic permission" {
		t.Fatal("refreshed lyric evidence missing")
	}
}

func TestPublishedLRCLIBRefreshRequiresConsentedEdition(t *testing.T) {
	s, j, _, _ := publishedLRCLIBFixture(t)
	j.Approved.LRCLIBLyrics.Record.Album = "Different consented edition"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.PublishedLRCLIB.Status != "conflict" {
		t.Fatal("accepted different edition", j.PublishedLRCLIB.Status)
	}
	if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, ".lrc", true); err == nil {
		t.Fatal("queued a different edition")
	}
}
