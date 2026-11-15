package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEditionReuseHistoricalLinkAndScannedUpgrade(t *testing.T) {
	for _, event := range []string{"link-cancel", "linked-approval", "scanned-upgrade"} {
		t.Run(event, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = identityApprove(t, s, chooseEdition(t, s, j), false)
			accepted := j.AcceptedEditionReuse
			j.State = "published"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if event == "scanned-upgrade" {
				media, err := os.ReadFile(source(t, s, "flac"))
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(s.InputPath, j.Source), media, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				got := jobAt(t, s, j.Source)
				if got.State != "review" || got.SourceHash == accepted.Recipient.SourceHash || got.ApprovedSourceHash == got.SourceHash || !reflect.DeepEqual(got.AcceptedEditionReuse, accepted) || len(got.DraftEditionReuse) > 0 {
					t.Fatal("scan resealed historical edition evidence or approved another source")
				}
				return
			}
			new := identityApprovalReview(t, s, "replacement.flac", mbReleaseID, 2)
			if err := s.Link(new.ID, new.Revision, j.ID, j.Revision, "Independent same recording and exact edition"); err != nil {
				t.Fatal(err)
			}
			new = jobAt(t, s, new.Source)
			old := jobAt(t, s, j.Source)
			if !reflect.DeepEqual(new.AcceptedEditionReuse, accepted) || new.AcceptedRecordingIdentity != nil || new.ApprovedSourceHash == new.SourceHash || len(new.DraftEditionReuse) > 0 {
				t.Fatal("link rebound accepted evidence or manufactured source authority")
			}
			if event == "link-cancel" {
				if err := s.CancelLink(new.ID, new.Revision, old.ID, old.Revision, true); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(jobAt(t, s, j.Source).AcceptedEditionReuse, accepted) || jobAt(t, s, new.Source).AcceptedEditionReuse != nil {
					t.Fatal("cancellation corrupted historical edition provenance")
				}
			} else {
				if err := s.Approve(new.ID, new.Revision, shownMetadata(new), "Independent same recording/performance and edition for new source", true, false, false, true, new.Profile); err != nil {
					t.Fatal(err)
				}
				got := jobAt(t, s, new.Source)
				if !reflect.DeepEqual(got.AcceptedEditionReuse, accepted) || got.AcceptedRecordingIdentity != nil || got.AcceptedEditionReuse.Recipient.Source == got.Source {
					t.Fatal("linked approval resealed source attribution")
				}
			}
		})
	}
}
