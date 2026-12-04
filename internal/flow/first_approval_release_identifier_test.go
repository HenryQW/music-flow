package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestFirstApprovalConflictingVerifiedReleaseIdentifiers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		values   map[string][]string
		verified []string
		conflict bool
	}{
		{"conflicting aliases", map[string][]string{"MUSICBRAINZ_ALBUMID": {idRelease}, "MusicBrainz Album Id": {idGroup}}, []string{"MUSICBRAINZ_ALBUMID", "MusicBrainz Album Id"}, true},
		{"multiple values", map[string][]string{"MUSICBRAINZ_ALBUMID": {idRelease, idGroup}}, []string{"MUSICBRAINZ_ALBUMID"}, true},
		{"matching aliases ignore case", map[string][]string{"MUSICBRAINZ_ALBUMID": {idRelease}, "MusicBrainz Album Id": {strings.ToUpper(idRelease)}}, []string{"MUSICBRAINZ_ALBUMID", "MusicBrainz Album Id"}, false},
		{"unverified conflict omitted", map[string][]string{"MUSICBRAINZ_ALBUMID": {idRelease}, "MusicBrainz Album Id": {idGroup}}, []string{"MUSICBRAINZ_ALBUMID"}, false},
	} {
		for _, path := range []string{"ordinary", "initial"} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				putSource(t, s, "Album/one.m4a", releaseTags("1", "1", "One"))
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j := jobAt(t, s, "Album/one.m4a")
				for key, values := range tc.values {
					j.Proposed.Tags[key] = values
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				before := j
				input := initialInput(j)
				input.Metadata.Verified = map[string]Verification{}
				for _, key := range tc.verified {
					input.Metadata.Verified[key] = Verification{Evidence: "Reviewed synthetic release evidence"}
				}
				var err error
				if path == "ordinary" {
					err = s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
				} else {
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true)
				}
				if tc.conflict {
					if err == nil || !strings.Contains(err.Error(), "release identifiers conflict") {
						t.Fatalf("conflicting approval: %v", err)
					}
					if got := jobAt(t, s, j.Source); !reflect.DeepEqual(before, got) {
						t.Fatal("refusal changed the job")
					}
				} else if err != nil {
					t.Fatalf("valid approval: %v", err)
				} else {
					if path == "initial" {
						prepared := jobAt(t, s, j.Source)
						preview, err := s.PreviewInitial(revisions(prepared))
						if err != nil {
							t.Fatal(err)
						}
						if err = s.ApplyInitial(preview, true); err != nil {
							t.Fatal(err)
						}
					}
					got := jobAt(t, s, j.Source)
					if got.Approved == nil || got.State != "queued" || len(got.Approved.Verified) != len(tc.verified) {
						t.Fatal("valid approval did not queue the chosen identifiers")
					}
				}
			})
		}
	}
}

func TestFirstApprovalArtworkConflictsWithReleaseMember(t *testing.T) {
	membership := &Membership{ID: 1}
	first := Job{ID: 1, Source: "a", Release: membership, Approved: &Metadata{Tags: releaseTags("1", "1", "a", "MUSICBRAINZ_ALBUMID", idRelease), Verified: map[string]Verification{"MUSICBRAINZ_ALBUMID": {Values: []string{idRelease}}}}}
	second := Job{ID: 2, Source: "b", Release: membership}
	base := Metadata{Tags: releaseTags("1", "2", "b"), CoverArt: &SelectedCoverArt{Release: idGroup}}
	if err := checkApprovalGroup([]Job{first, second}, second, base); err == nil {
		t.Fatal("approved artwork contradicting member release")
	}
	base.CoverArt.Release = idRelease
	if err := checkApprovalGroup([]Job{first, second}, second, base); err != nil {
		t.Fatal(err)
	}
}
