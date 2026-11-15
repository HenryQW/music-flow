package flow

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"testing"
)

func TestEditionReuseUnsupportedRecipientWrites(t *testing.T) {
	for _, where := range []string{"root", "metadata", "membership"} {
		for _, action := range []string{"save", "ordinary", "after-discard", "skip", "leave", "initial-prepare", "initial-apply"} {
			t.Run(where+"/"+action, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				peer, j := editionFixture(t, s)
				if action != "save" {
					j = chooseEdition(t, s, j)
				}
				var number int64
				if action == "initial-apply" {
					j = prepareInitial(t, s, j, initialInput(j))
					var err error
					number, err = s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
				}
				path := map[string]string{"root": "$.FutureEvidence", "metadata": "$.Proposed.FutureAudioEvidence", "membership": "$.Release.FutureMembershipEvidence"}[where]
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,?,json(?)) WHERE id=?", path, `{"origin":"future source evidence","values":["A","B"]}`, j.ID); err != nil {
					t.Fatal(err)
				}
				if action == "after-discard" {
					current := jobAt(t, s, j.Source)
					if err := s.DiscardEditionReuse(j.ID, j.Revision, j.SourceHash, current.EditionReuseDiscardToken(), true); err != nil {
						t.Fatal("unknown-field recovery discard refused", err)
					}
					j = jobAt(t, s, j.Source)
				}
				p, err := s.EditionReuse(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				before, queue := editionReviewState(t, s), maps.Clone(s.queued)
				switch action {
				case "save", "after-discard":
					err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[1].ReleaseTrack, "Independent actual-edition applicability", true)
				case "ordinary":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile)
				case "skip":
					err = s.Action(j.ID, j.Revision, "skip")
				case "leave":
					err = s.Leave(j.ID, j.Revision)
				case "initial-prepare":
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				case "initial-apply":
					err = s.ApplyInitial(number, true)
				}
				if err == nil {
					t.Fatal("typed edition rewrite silently accepted unsupported recipient evidence")
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) {
					t.Fatal("unsupported recipient refusal changed exact records, History, preview or queue")
				}
			})
		}
	}
}

func TestEditionReuseSupportedMapValuesAndNoEdition(t *testing.T) {
	for _, edition := range []bool{false, true} {
		t.Run(fmt.Sprint(edition), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.FUTURE_TAG',json(?)) WHERE id=?", `["unknown tag value, supported map"]`, j.ID); err != nil {
				t.Fatal(err)
			}
			if edition {
				j = chooseEdition(t, s, jobAt(t, s, j.Source))
			} else {
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.FutureEvidence',json(?)) WHERE id=?", `{"legacy":"unchanged no-edition behavior"}`, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.State != "queued" || got.Approved.Value("FUTURE_TAG") != "unknown tag value, supported map" {
				b, _ := json.Marshal(got)
				t.Fatal("supported map or unrelated behavior changed", string(b))
			}
		})
	}
}
