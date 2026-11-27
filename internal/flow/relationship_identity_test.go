package flow

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestDifferentRelationshipDraftUnreviewed(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := differentRelationshipReview(t, s, false)
	for _, checked := range []bool{false, true} {
		if checked {
			if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
		}
		calls := f.count()
		if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
			t.Fatal("old approval, role evidence or current unreviewed check supplied new authority")
		}
		if !reflect.DeepEqual(j, mustJob(t, s)) || calls != f.count() {
			t.Fatal("unreviewed source changed state or requested relationships")
		}
	}
}

func TestDifferentRelationshipDraftPublication(t *testing.T) {
	for _, keys := range [][]string{{"COMPOSER", "CONDUCTOR", "WORK"}, {"COMPOSER"}, {"CONDUCTOR"}, {"WORK"}} {
		t.Run(strings.Join(keys, "+"), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src, f := differentRelationshipReview(t, s, true)
			prior := j
			assertFiles := func() {
				t.Helper()
				if err := checkOwned(s.output, prior.Owned); err != nil {
					t.Fatal("earlier output changed before replacement", err)
				}
				if h, err := fileHash(src); err != nil || h != prior.SourceHash {
					t.Fatal("new source changed", err)
				}
			}
			j = previewDraftRelationships(t, s, j)
			for _, field := range j.RelationshipDraftFields() {
				if !field.Offered {
					t.Fatal("old field-source label suppressed new choice", field)
				}
			}
			preview := j.RelationshipPreview
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.RelationshipPreview, preview) || len(j.RelationshipDraftFields()) != 3 {
				t.Fatal("restart lost different-identity preview")
			}
			j = selectDraftRelationships(t, s, j, keys...)
			draft := *j.DraftRelationships
			if !reflect.DeepEqual(j.Approved, prior.Approved) || !reflect.DeepEqual(j.Roles, prior.Roles) || !reflect.DeepEqual(j.Work, prior.Work) || !reflect.DeepEqual(j.TitleResolution, prior.TitleResolution) || !reflect.DeepEqual(j.Proposed, prior.Proposed) || j.State != "review" || j.Pending != nil {
				t.Fatal("draft changed earlier approval or current source metadata")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("draft queued work", err)
			}
			assertFiles()
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !reflect.DeepEqual(*j.DraftRelationships, draft) {
				t.Fatal("restart lost different-identity selections")
			}
			if err := s.CheckRelationshipReview(j.ID, j.Revision, j.SourceHash); err == nil {
				t.Fatal("shared release reuse check accepted different identity")
			}
			m := shownMetadata(j)
			m.Tags["COMPOSER"], m.Tags["WORK"] = []string{"Injected composer"}, []string{"Injected work"}
			if slices.Equal(keys, []string{"WORK"}) {
				// A saved summary alone cannot approve a work for the new source.
				saved := j.DraftRelationships.Evidence.Works
				j.DraftRelationships.Evidence.Works = nil
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				if err := s.Approve(j.ID, j.Revision, m, "New recording and exact edition", false, false, false, true, j.Profile); err == nil {
					t.Fatal("accepted a summary without the direct relationship")
				}
				j = mustJob(t, s)
				assertFiles()
				j.DraftRelationships.Evidence.Works = saved
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Approve(j.ID, j.Revision, m, "New recording and exact edition", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			assertFiles()
			if j.DraftRelationships != nil || j.RelationshipPreview != nil || j.NewIdentity != "" || j.FieldSources["TITLE"] != "manual" || j.ApprovedSourceHash != prior.SourceHash {
				t.Fatal("approval did not replace the identity")
			}
			want := map[string][]string{"COMPOSER": {"New composer <credit>", "Second composer"}, "CONDUCTOR": {"New conductor <credit>"}, "WORK": {"New work <title>"}}
			for key := range want {
				selected := slices.Contains(keys, key)
				if key == "WORK" {
					if selected != (j.Work != nil) || (selected && (j.Work.Note != draft.Note || j.Work.At != draft.At || !reflect.DeepEqual(j.Work.Evidence, draft.Evidence))) {
						t.Fatal("old work authority survived or new consent changed")
					}
				} else if role, ok := j.Roles[key]; selected != ok || (selected && (role.Note != draft.Note || role.At != draft.At || !reflect.DeepEqual(role.Evidence, draft.Evidence))) {
					t.Fatal("old role authority survived or new consent changed", key)
				}
				if !selected {
					want[key] = prior.Proposed.Tags[key]
				}
				if !reflect.DeepEqual(j.Approved.Tags[key], want[key]) || j.FieldSources[key] != "" {
					t.Fatal("approval used old labels or unselected values", key)
				}
			}
			// A failed replacement cannot remove the earlier published bytes.
			path := os.Getenv("PATH")
			t.Setenv("PATH", t.TempDir())
			j = runJob(t, s)
			if j.State != "failed" {
				t.Fatal("missing audio tool did not stop replacement", j.State, j.Message)
			}
			assertFiles()
			t.Setenv("PATH", path)
			if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
				t.Fatal(err)
			}
			if slices.Equal(keys, []string{"WORK"}) {
				inspect := inspectStaged
				t.Cleanup(func() { inspectStaged = inspect })
				inspectStaged = func(path string) (Metadata, error) {
					got, err := inspect(path)
					if err == nil {
						got.Tags["WORK"] = []string{prior.Work.Evidence.Work.Title}
					}
					return got, err
				}
				for attempt := 0; attempt < 2; attempt++ {
					j = runJob(t, s)
					if j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, "staged WORK") {
						t.Fatal("different work reached publication", j.State, j.Message)
					}
					assertFiles()
					s.Close()
					s = reopen()
					j = mustJob(t, s)
					if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
						t.Fatal(err)
					}
				}
				inspectStaged = inspect
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			for key, values := range want {
				if !reflect.DeepEqual(m.Tags[key], values) {
					t.Fatal("replacement read-back differs", key, m.Tags[key], values)
				}
			}
			if m.Value("MUSICBRAINZ_WORKID") != "" || m.Value("MUSICBRAINZ_TRACKID") != "" || f.count() != 6 {
				t.Fatal("approval verified identifiers or requested a provider", f.count())
			}
			if h, err := fileHash(src); err != nil || h != prior.SourceHash {
				t.Fatal("publication changed source", err)
			}
		})
	}
}

func TestDifferentRelationshipDraftAbandonedIdentity(t *testing.T) {
	for _, change := range []string{"same", "title", "skip", "source", "discard"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src, _ := differentRelationshipReview(t, s, true)
			j = selectDraftRelationships(t, s, previewDraftRelationships(t, s, j), "WORK")
			before := j
			var err error
			switch change {
			case "same":
				err = s.DecideIdentity(j.ID, j.Revision, false, nil, "")
			case "title":
				err = s.ReviewTitle(j.ID, j.Revision, form(j), "New independent identity consent", true)
			case "skip":
				err = s.Action(j.ID, j.Revision, "skip")
			case "source":
				if err = taglib.WriteTags(src, map[string][]string{"COMMENT": {"Another source change"}}, 0); err == nil {
					_, err = s.Scan(t.Context())
				}
			case "discard":
				err = s.DiscardRelationshipDraft(j.ID, j.Revision, j.SourceHash, nil, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.RelationshipPreview != nil || j.DraftRelationships != nil || !reflect.DeepEqual(j.Approved, before.Approved) || !reflect.DeepEqual(j.Roles, before.Roles) || !reflect.DeepEqual(j.Work, before.Work) {
				t.Fatal("abandoned review kept new choices or changed old authority")
			}
			if err := checkOwned(s.output, before.Owned); err != nil {
				t.Fatal(err)
			}
			if err := s.SelectRelationshipDraft(j.ID, before.Revision, before.RelationshipPreview.Revision, before.SourceHash, nil, []string{"WORK"}, "Stale credits", true); err == nil {
				t.Fatal("stale identity selection succeeded")
			}
			if change == "same" {
				if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
					t.Fatal("same identity allowed draft enrichment")
				}
				if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different again"); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
					t.Fatal("new identity reused old title or historical outcome")
				}
			}
		})
	}
}

func TestDifferentRelationshipDraftLateIdentity(t *testing.T) {
	for _, phase := range []string{"release", "recording"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _, f := differentRelationshipReview(t, s, true)
			j = selectDraftRelationships(t, s, previewDraftRelationships(t, s, j), "WORK")
			calls := f.count()
			f.respond(func(w http.ResponseWriter, req *http.Request) bool {
				if strings.Contains(req.URL.Path, "/"+phase+"/") {
					current := mustJob(t, s)
					if err := s.DecideIdentity(current.ID, current.Revision, false, nil, ""); err != nil {
						t.Error(err)
					}
				}
				if strings.Contains(req.URL.Path, "/release/") {
					r := titleRelease(t)
					r.Media[0].Tracks[0].Recording.ID = secondRecordingID
					json.NewEncoder(w).Encode(r)
				} else {
					r := syntheticRelationships(t)
					r.ID = secondRecordingID
					json.NewEncoder(w).Encode(r)
				}
				return true
			})
			if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
				t.Fatal("late result survived identity change")
			}
			j = mustJob(t, s)
			if j.Fresh() || j.RelationshipPreview != nil || j.DraftRelationships != nil || (phase == "release" && f.count() != calls+1) {
				t.Fatal("late result restored different-identity review or requested recording")
			}
		})
	}
}
