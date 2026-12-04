package flow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func qqSelectedJob() Job {
	return Job{Source: "synthetic.flac", SourceHash: "source-1", QQMusicSearch: &QQMusicSearch{
		Source: "synthetic.flac", SourceHash: "source-1", Status: "results", ResultAt: time.Unix(1, 0), ResultRevision: 2,
		Results: []QQMusicResult{{ID: 42, MID: "synthetic", Title: "Sample", Artist: "Synthetic Artist", Duration: 15}},
	}}
}

func TestQQMusicSelectedCandidateEligibility(t *testing.T) {
	j := qqSelectedJob()
	out, err := reviewQQMusicCandidate(j, 42, "Independent recording evidence", "Original title evidence", "Original artist evidence", ".lrc", "[00:01.00] Synthetic line", "Recording evidence for text", "Licensed for retention and embedding")
	if err != nil || out.Candidate.ID != 42 || out.Title != "Sample" || out.Artist != "Synthetic Artist" || strings.TrimSpace(out.PlainLyric) != "Synthetic line" {
		t.Fatalf("reviewed proposal: %+v, %v", out, err)
	}
	for name, change := range map[string]func(*Job){
		"different source":     func(j *Job) { j.SourceHash = "other" },
		"earlier results":      func(j *Job) { j.QQMusicSearch.Status = "failed" },
		"already approved":     func(j *Job) { j.Approved = &Metadata{} },
		"duplicate identifier": func(j *Job) { j.QQMusicSearch.Results = append(j.QQMusicSearch.Results, j.QQMusicSearch.Results[0]) },
		"locked title":         func(j *Job) { j.FieldPolicies = map[string]FieldPolicy{"TITLE": {Locked: true}} },
	} {
		t.Run(name, func(t *testing.T) {
			j := qqSelectedJob()
			change(&j)
			if _, err := reviewQQMusicCandidate(j, 42, "Independent identity", "Original title", "", "", "", "", ""); err == nil {
				t.Fatal("accepted ineligible candidate")
			}
		})
	}
	if _, err := reviewQQMusicCandidate(qqSelectedJob(), 42, "", "Original title", "", "", "", "", ""); err == nil {
		t.Fatal("field evidence replaced independent identity evidence")
	}
	if _, err := reviewQQMusicCandidate(qqSelectedJob(), 43, "Independent identity", "Original title", "", "", "", "", ""); err == nil {
		t.Fatal("selected an unlisted song")
	}
	for name, change := range map[string]func(*Job){
		"locked artist": func(j *Job) { j.FieldPolicies = map[string]FieldPolicy{"ARTIST": {Locked: true}} },
	} {
		t.Run(name, func(t *testing.T) {
			j := qqSelectedJob()
			change(&j)
			if _, err := reviewQQMusicCandidate(j, 42, "Independent identity", "", "Original artist", "", "", "", ""); err == nil {
				t.Fatal("accepted a protected artist")
			}
		})
	}
}

func TestQQMusicSelectedLicensedLyrics(t *testing.T) {
	for name, c := range map[string]struct{ ext, lyric, identity, rights string }{
		"missing rights":         {".txt", "Synthetic line", "Recording evidence", ""},
		"missing lyric identity": {".txt", "Synthetic line", "", "Licensed"},
		"oversize":               {".txt", strings.Repeat("x", maxLyricFile+1), "Recording evidence", "Licensed"},
		"wrong format":           {".lrc", "Synthetic line", "Recording evidence", "Licensed"},
		"invalid encoding":       {".txt", "\xff", "Recording evidence", "Licensed"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := reviewQQMusicCandidate(qqSelectedJob(), 42, "Independent identity", "Original title", "", c.ext, c.lyric, c.identity, c.rights)
			if err == nil || out.Lyric != "" || out.Title != "" {
				t.Fatalf("invalid lyric yielded a partial proposal: %+v, %v", out, err)
			}
		})
	}
	j := qqSelectedJob()
	j.FieldPolicies = map[string]FieldPolicy{"LYRICS": {Locked: true}}
	if _, err := reviewQQMusicCandidate(j, 42, "Independent identity", "", "", ".txt", "Synthetic line", "Recording evidence", "Licensed"); err == nil {
		t.Fatal("accepted lyrics over a lock")
	}
}

func TestQQMusicSelectionPriorityAndConflicts(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := artistPriorityReview(t, s, true)
	j = reviewPriorityITunes(t, s, j)
	j.QQMusicSearch = &QQMusicSearch{Source: j.Source, SourceHash: j.SourceHash, Status: "results", ResultAt: time.Now().UTC(), ResultRevision: j.Revision, Results: []QQMusicResult{{ID: 42, MID: "synthetic", Title: "QQ title", Artist: "QQ artist"}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	draft := form(j)
	draft["TITLE"], draft["ARTIST"] = "Manual title", "Manual artist"
	if _, err := s.SelectQQMusic(j.ID, j.Revision, j.SourceHash, draft, 42, "Independent identity", "Original title", "Original artist", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftResolution.Provider != "iTunes" || j.DraftArtistResolution.Provider != "iTunes" {
		t.Fatalf("higher eligible source lost priority: %s, %s", j.DraftResolution.Provider, j.DraftArtistResolution.Provider)
	}
	order := s.Settings().Priority
	order[0], order[2] = order[2], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftResolution.Provider != "QQ Music" || j.DraftArtistResolution.Provider != "QQ Music" {
		t.Fatal("QQ did not follow changed priority")
	}
	j.Draft = map[string]string{"TITLE": "Manual title", "ARTIST": "Manual artist"}
	if j.Shown("TITLE") != "Manual title" || j.Shown("ARTIST") != "Manual artist" {
		t.Fatal("manual edits lost priority")
	}
}

func TestQQMusicSelectionRejectsChangedEvidence(t *testing.T) {
	j := qqSelectedJob()
	j.QQMusicSearch.Selected = &QQMusicSelection{Source: j.Source, SourceHash: j.SourceHash, ResultRevision: 2, Candidate: j.QQMusicSearch.Results[0], Identity: "Independent identity", TitleEvidence: "Original title", At: time.Now().UTC()}
	if _, err := j.checkedQQMusicSelection(); err != nil {
		t.Fatal(err)
	}
	j.QQMusicSearch.Results[0].Title = "Changed"
	if _, err := j.checkedQQMusicSelection(); err == nil {
		t.Fatal("changed candidate accepted")
	}
}

func TestQQMusicSelectionRejectsLyricConflicts(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, _ := checkedTitle(t, s)
	j.QQMusicSearch = &QQMusicSearch{Source: j.Source, SourceHash: j.SourceHash, Status: "results", ResultAt: time.Now().UTC(), ResultRevision: j.Revision, Results: []QQMusicResult{{ID: 42, MID: "synthetic", Title: "QQ title", Artist: "QQ artist"}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	selectLyrics := func(j Job, rights string) error {
		_, err := s.SelectQQMusic(j.ID, j.Revision, j.SourceHash, form(j), 42, "Independent identity", "", "", ".txt", "Synthetic words", "Same performance", rights)
		return err
	}
	if err := selectLyrics(j, ""); err == nil {
		t.Fatal("missing rights accepted")
	}
	name := strings.TrimSuffix(j.Source, filepath.Ext(j.Source)) + ".lrc"
	f, err := s.input.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("[00:01.00] Existing timed lyrics"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := selectLyrics(j, "Licensed for retention and embedding"); err == nil {
		t.Fatal("plain lyric replaced a timed sidecar")
	}
}
