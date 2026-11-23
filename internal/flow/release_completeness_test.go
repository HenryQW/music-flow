package flow

import (
	"strings"
	"testing"
)

func TestCompletenessAcceptedInventory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer, recipient := editionFixture(t, s)
	peer.Approved.Tags["DISCNUMBER"] = []string{"1"}
	peer.Approved.Tags["TRACKNUMBER"] = []string{"1"}
	got := Completeness([]Job{peer, recipient})
	if !strings.Contains(got, "1 of 3 positions on 1 disc(s)") || !strings.Contains(got, "missing disc 1 track 2, disc 1 track 3") {
		t.Fatal("accepted inventory did not supply coverage:", got)
	}
	if !strings.Contains(got, "accepted edition inventory") {
		t.Fatal("inventory basis not disclosed:", got)
	}
	second := recipient
	second.Approved = &Metadata{Tags: releaseTags("1", "2", "Second")}
	third := Job{ID: second.ID + 1, Source: "third.flac", Approved: &Metadata{Tags: releaseTags("1", "3", "Third")}, Release: peer.Release}
	// Membership and approval are independent; no recipient recording identity is needed.
	second.Approved.Tags["ALBUM"] = peer.Approved.Tags["ALBUM"]
	second.Approved.Tags["ALBUMARTIST"] = peer.Approved.Tags["ALBUMARTIST"]
	third.Approved.Tags["ALBUM"] = peer.Approved.Tags["ALBUM"]
	third.Approved.Tags["ALBUMARTIST"] = peer.Approved.Tags["ALBUMARTIST"]
	if got := Completeness([]Job{peer, second, third}); !strings.Contains(got, "All 3 positions on 1 disc(s)") {
		t.Fatal("independently approved members did not fill inventory:", got)
	}
	second.Approved.Tags["TRACKNUMBER"] = []string{"1"}
	if got := Completeness([]Job{peer, second}); !strings.Contains(got, "completeness of the release is unknown") {
		t.Fatal("duplicate approved positions implied coverage:", got)
	}
	for _, tc := range []struct {
		name string
		edit func(*Job)
	}{
		{"stale approval", func(j *Job) { j.ApprovedSourceHash = "old" }},
		{"replaced", func(j *Job) { j.State = "replaced" }},
		{"invalid identity", func(j *Job) { j.AcceptedRecordingIdentity.InventoryNote = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := cloneArrivalPeer(t, peer)
			tc.edit(&j)
			if got := Completeness([]Job{j, recipient}); !strings.Contains(got, "completeness of the release is unknown") {
				t.Fatal("invalid inventory implied coverage:", got)
			}
		})
	}
	other := extraEditionPeer(t, s, peer, recipient)
	other.Approved.Tags["DISCNUMBER"] = []string{"1"}
	other.Approved.Tags["TRACKNUMBER"] = []string{"3"}
	other.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[1].Title = "Different independent inventory title"
	bindArrivalPeer(t, &other)
	if editionSupplierProblem(other) != "" || releaseConflict([]Job{peer, other}) != nil {
		t.Fatal("test needs independently valid, otherwise compatible inventories")
	}
	if got := Completeness([]Job{peer, other}); !strings.Contains(got, "completeness of the release is unknown") {
		t.Fatal("conflicting independent inventories implied coverage:", got)
	}
}

func TestCompletenessBlockedAssociationConflictingTotals(t *testing.T) {
	jobs := []Job{
		{ID: 1, Source: "a.flac", State: "published", SourceHash: "v", ApprovedSourceHash: "v", Approved: &Metadata{Tags: releaseTags("1/1", "1/3", "First")}},
		{ID: 2, Source: "b.flac", State: "published", SourceHash: "v", ApprovedSourceHash: "v", Approved: &Metadata{Tags: releaseTags("1/1", "2/2", "Second")}},
	}
	association, err := associate(jobs, []int64{1, 2})
	if err != nil || association.Blocked == nil {
		t.Fatalf("conflicting association should be blocked: %+v, %v", association, err)
	}
	if got := Completeness(association.Tracks); !strings.Contains(got, "completeness of the release is unknown") || strings.Contains(got, "All 2 positions") {
		t.Fatalf("conflicting totals must not imply complete coverage: %s", got)
	}
}
