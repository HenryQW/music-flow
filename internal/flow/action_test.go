package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"go.senan.xyz/taglib"
)

func TestSkipSurvivesOutputHold(t *testing.T) {
	for _, decision := range []string{"cancel", "skip-unapproved-source"} {
		for _, resolve := range []string{"retain", "retry"} {
			t.Run(decision+"/"+resolve, func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				src := source(t, s, "flac")
				if _, e := s.Scan(t.Context()); e != nil {
					t.Fatal(e)
				}
				j := mustJob(t, s)
				if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release", false, false, false, true, j.Profile); e != nil {
					t.Fatal(e)
				}
				j = runJob(t, s)
				if j.State != "published" {
					t.Fatal(j.Message)
				}
				if decision == "cancel" {
					if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
						t.Fatal(e)
					}
					j = mustJob(t, s)
					if e := s.Action(j.ID, j.Revision, "cancel"); e != nil {
						t.Fatal(e)
					}
				} else {
					if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"Unapproved source"}}, 0); e != nil {
						t.Fatal(e)
					}
					if _, e := s.Scan(t.Context()); e != nil {
						t.Fatal(e)
					}
					j = mustJob(t, s)
					if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
						t.Fatal(e)
					}
				}
				j = mustJob(t, s)
				before := j
				audio := j.Owned[0].Path
				original, e := s.output.ReadFile(audio)
				if e != nil {
					t.Fatal(e)
				}
				if e = s.output.WriteFile(audio, []byte("external edit"), 0600); e != nil {
					t.Fatal(e)
				}
				if _, e = s.Scan(t.Context()); e != nil {
					t.Fatal(e)
				}
				s.Close()
				s = reopen()
				j = mustJob(t, s)
				if j.State != "held" || j.SkippedSourceHash != before.SourceHash || !slices.Equal(j.Owned, before.Owned) {
					t.Fatalf("skip or ownership lost during hold: %+v", j)
				}
				if resolve == "retry" {
					if e = s.Action(j.ID, j.Revision, "retry"); e == nil {
						t.Fatal("retry accepted the external edit")
					}
					if e = s.output.WriteFile(audio, original, 0600); e != nil {
						t.Fatal(e)
					}
				}
				j = mustJob(t, s)
				restore := func() error {
					if resolve == "retry" {
						return s.Action(j.ID, j.Revision, "retry")
					}
					return s.Retain(j.ID, j.Revision, []string{digestText("external edit"), j.Owned[1].Hash})
				}
				// Neither restoration can apply the saved skip to unscanned bytes.
				sourceBytes, e := os.ReadFile(src)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(src, []byte("unscanned source"), 0600); e != nil {
					t.Fatal(e)
				}
				history, e := s.History(j.ID)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.Scan(t.Context()); e == nil {
					t.Fatal("invalid source was scanned successfully")
				}
				if e = restore(); e == nil {
					t.Fatal("restored a skip for different source bytes")
				}
				after, e := s.History(j.ID)
				if e != nil || !reflect.DeepEqual(j, mustJob(t, s)) || !reflect.DeepEqual(history, after) {
					t.Fatal("refused restoration changed the job or history", e)
				}
				if e = os.WriteFile(src, sourceBytes, 0600); e != nil {
					t.Fatal(e)
				}
				if e = restore(); e != nil {
					t.Fatal(e)
				}
				s.Close()
				s = reopen()
				j = mustJob(t, s)
				if j.State != "skipped" || j.SkippedSourceHash != before.SourceHash || j.ApprovedSourceHash != before.ApprovedSourceHash || !reflect.DeepEqual(j.Approved, before.Approved) {
					t.Fatal("restoration lost the skip or changed approval")
				}
				if resolve == "retain" {
					if j.Owned[0] != (OwnedFile{Path: audio, Hash: digestText("external edit"), External: true}) {
						t.Fatal("external ownership not retained")
					}
					if b, e := s.output.ReadFile(audio); e != nil || string(b) != "external edit" {
						t.Fatal("external edit changed", e)
					}
				} else if !slices.Equal(j.Owned, before.Owned) {
					t.Fatal("retry changed ownership")
				}
				if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
					t.Fatal("skipped work ran", e)
				}
				if e := s.Action(j.ID, j.Revision, "review"); e != nil {
					t.Fatal(e)
				}
				j = mustJob(t, s)
				if j.SkippedSourceHash != "" {
					t.Fatal("return to review kept the skip")
				}
				if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
					t.Fatal(e)
				}
				if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"Next source"}}, 0); e != nil {
					t.Fatal(e)
				}
				if n, e := s.Scan(t.Context()); e != nil || n != 1 {
					t.Fatal("new source scan:", n, e)
				}
				if j = mustJob(t, s); j.State != "review" || j.SkippedSourceHash != "" {
					t.Fatal("new scanned source kept the skip")
				}
			})
		}
	}
}

// Older skipped records identify their skipped version, but an older held
// record is not evidence of a lost skip. No approval is needed to keep a skip.
func TestLegacySkipAndUnapprovedRetention(t *testing.T) {
	for _, tc := range []struct{ state, resolve string }{{"skipped", "retain"}, {"skipped", "retry"}, {"held", "retain"}} {
		t.Run(tc.state+"/"+tc.resolve, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			if e := os.WriteFile(filepath.Join(s.InputPath, "source.m4a"), []byte("synthetic source"), 0600); e != nil {
				t.Fatal(e)
			}
			if e := s.output.WriteFile("library/copy.m4a", []byte("external edit"), 0600); e != nil {
				t.Fatal(e)
			}
			j := Job{Source: "source.m4a", SourceHash: digestText("synthetic source"), State: tc.state,
				Owned: []OwnedFile{{Path: "library/copy.m4a", Hash: digestText("previous output")}}}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.State != "held" {
				t.Fatal("restart did not hold changed output")
			}
			if tc.resolve == "retry" {
				if e := s.output.WriteFile(j.Owned[0].Path, []byte("previous output"), 0600); e != nil {
					t.Fatal(e)
				}
				if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
					t.Fatal(e)
				}
			} else if e := s.Retain(j.ID, j.Revision, []string{digestText("external edit")}); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if tc.state == "skipped" && (j.State != "skipped" || j.SkippedSourceHash != j.SourceHash) {
				t.Fatal("legacy skip without approval was lost")
			}
			if tc.state == "held" && (j.State != "review" || j.SkippedSourceHash != "") {
				t.Fatal("invented a skip for a legacy hold")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("unapproved work ran", e)
			}
		})
	}
}

func TestRetainedSkipReleaseCorrection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "A/01.m4a", releaseTags("1", "1/2", "One"))
	putSource(t, s, "B/02.m4a", releaseTags("1", "2/2", "Two"))
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := approveAndPublish(t, s, "A/01.m4a")
	joinAll(t, s, j.Source, "B/02.m4a")
	j = jobAt(t, s, j.Source)
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e := s.Action(j.ID, j.Revision, "cancel"); e != nil {
		t.Fatal(e)
	}
	if e := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e := s.Retain(j.ID, j.Revision, []string{digestText("external edit")}); e != nil {
		t.Fatal(e)
	}
	before := jobAt(t, s, j.Source)
	number := preview(t, s, deluxe)
	if e := s.ApplyCorrection(1, number, deluxe, "Synthetic corrected credits"); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "skipped" || j.SkippedSourceHash != j.SourceHash || j.Approved.Value("ALBUM") != "Album (deluxe)" || !slices.Equal(j.Owned, before.Owned) {
		t.Fatal("release correction lost the skip or ownership")
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("release correction queued a retained skipped member", e)
	}
	if b, e := s.output.ReadFile(j.Owned[0].Path); e != nil || string(b) != "external edit" {
		t.Fatal("release correction changed the external edit", e)
	}
}
