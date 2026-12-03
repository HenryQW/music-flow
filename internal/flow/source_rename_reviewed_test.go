package flow

import (
	"os"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"
)

func reviewedRenameEvidence(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	j = inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording))
	return saveRecordingIdentity(t, s, j)
}

func TestDiscoveryReviewedSourceRename(t *testing.T) {
	for _, mode := range []string{"rename", "two reviews", "two owners", "old present", "old changed", "hardlink", "no incoming evidence", "stale incoming identity", "stale owner identity"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			oldPath := source(t, s, "flac")
			if err := taglib.WriteTags(oldPath, map[string][]string{"TRACKNUMBER": {"1/3"}, "DISCNUMBER": {"1/1"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			old := reviewedRenameEvidence(t, s, mustJob(t, s))
			m := artistMetadata(old, old.Shown)
			m.Tags["TITLE"] = []string{"Saved correction"}
			if err := s.Approve(old.ID, old.Revision, m, "Reviewed synthetic recording and edition", false, false, false, true, old.Profile); err != nil {
				t.Fatal(err)
			}
			old = runJob(t, s)
			if old.State != "published" || old.AcceptedRecordingIdentity == nil {
				t.Fatal("owner did not publish with accepted identity", old.Message)
			}
			output, err := s.output.ReadFile(old.Owned[0].Path)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "two owners" {
				data, err := os.ReadFile(oldPath)
				if err != nil {
					t.Fatal(err)
				}
				otherPath := filepath.Join(filepath.Dir(oldPath), "owner.flac")
				if err = os.WriteFile(otherPath, data, 0600); err != nil {
					t.Fatal(err)
				}
				if err = taglib.WriteTags(otherPath, map[string][]string{"COMMENT": {"other owner"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				other := reviewedRenameEvidence(t, s, jobAt(t, s, filepath.ToSlash(filepath.Join("Artist", "Album", "owner.flac"))))
				m := artistMetadata(other, other.Shown)
				m.Tags["TITLE"] = []string{"Second published title"}
				if err = s.Approve(other.ID, other.Revision, m, "Reviewed second owner", false, false, false, true, other.Profile); err != nil {
					t.Fatal(err)
				}
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal("second owner", err)
				}
				other, err = s.Get(other.ID)
				if err != nil || other.State != "published" {
					t.Fatal("second owner not published", err, other.Message)
				}
				if err = os.Remove(otherPath); err != nil {
					t.Fatal(err)
				}
			}
			newPath := filepath.Join(filepath.Dir(oldPath), "new.flac")
			if mode == "old present" {
				data, err := os.ReadFile(oldPath)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(newPath, data, 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Rename(oldPath, newPath); err != nil {
				t.Fatal(err)
			}
			if err := taglib.WriteTags(newPath, map[string][]string{"COMMENT": {"new encoding metadata"}}, 0); err != nil {
				t.Fatal(err)
			}
			if mode == "old changed" {
				data, err := os.ReadFile(newPath)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(oldPath, data, 0600); err != nil {
					t.Fatal(err)
				}
				if err = taglib.WriteTags(oldPath, map[string][]string{"COMMENT": {"old path changed"}}, 0); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "hardlink" {
				if err := os.Link(newPath, filepath.Join(filepath.Dir(newPath), ".hidden.flac")); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "two reviews" {
				data, err := os.ReadFile(newPath)
				if err != nil {
					t.Fatal(err)
				}
				other := filepath.Join(filepath.Dir(newPath), "other.flac")
				if err = os.WriteFile(other, data, 0600); err != nil {
					t.Fatal(err)
				}
				if err = taglib.WriteTags(other, map[string][]string{"COMMENT": {"another version"}}, 0); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			incoming := jobAt(t, s, filepath.ToSlash(filepath.Join("Artist", "Album", "new.flac")))
			if mode != "no incoming evidence" {
				incoming = reviewedRenameEvidence(t, s, incoming)
			}
			if mode == "two reviews" {
				reviewedRenameEvidence(t, s, jobAt(t, s, filepath.ToSlash(filepath.Join("Artist", "Album", "other.flac"))))
			}
			if mode == "stale incoming identity" {
				incoming.RecordingSearch.Selected.IdentityDraft.Binding.ReleaseTrack = mbOther
				if err := s.save(&incoming); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "stale owner identity" {
				old, err = s.Get(old.ID)
				if err != nil {
					t.Fatal(err)
				}
				old.AcceptedRecordingIdentity.Binding.ReleaseTrack = mbOther
				if err = s.save(&old); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			incoming, err = s.Get(incoming.ID)
			if err != nil {
				t.Fatal(err)
			}
			old, err = s.Get(old.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "rename" {
				if incoming.Replaces != old.ID || incoming.State != "review" || incoming.Approved == nil || incoming.Approved.Value("TITLE") != "Saved correction" || old.State != "replaced" || incoming.ApprovedSourceHash == incoming.SourceHash || incoming.LinkPrior == nil || incoming.LinkPrior.Review.RecordingSearch == nil || incoming.LinkPrior.Review.RecordingSearch.Selected.IdentityDraft == nil {
					t.Fatal("reviewed rename did not retain approval and separate source consent", incoming.Message, old.Message)
				}
				got, err := s.output.ReadFile(incoming.Owned[0].Path)
				if err != nil || string(got) != string(output) {
					t.Fatal("output changed", err)
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatal("linked source was queued", err)
				}
				if err := s.Approve(incoming.ID, incoming.Revision, *incoming.Approved, "Separate approval of the linked source", true, false, false, true, incoming.Profile); err != nil {
					t.Fatal(err)
				}
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal("approved replacement did not run", err)
				}
				incoming, err = s.Get(incoming.ID)
				if err != nil || incoming.State != "published" || incoming.ApprovedSourceHash != incoming.SourceHash || incoming.Approved.Value("TITLE") != "Saved correction" {
					t.Fatal("replacement did not publish", err, incoming.Message)
				}
				incoming, old, checks, err := s.UnlinkPreview(incoming.ID)
				if err != nil {
					t.Fatal("reviewed rename unlink preview failed", err)
				}
				var seen []string
				for _, check := range checks {
					seen = append(seen, check.Current)
				}
				if err := s.UnlinkSource(incoming.ID, incoming.Revision, old.ID, old.Revision, seen, true); err != nil {
					t.Fatal("reviewed rename unlink failed", err)
				}
				old, err = s.Get(old.ID)
				if err != nil || old.State != "skipped" || old.ReplacedBy != 0 {
					t.Fatal("reviewed rename predecessor was not skipped", err)
				}
			} else if incoming.Replaces != 0 || old.State == "replaced" {
				t.Fatal("unsafe rename linked", incoming.Message, old.Message)
			}
		})
	}
}
