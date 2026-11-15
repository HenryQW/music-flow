package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestPublishedRelationshipRetainedLegacyAfterSourceChange(t *testing.T) {
	for _, change := range []string{"upgrade", "link"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := identityMedia(t, s)
			// Add imported identifiers to the synthetic media so the real,
			// independent title-review action can run before first approval.
			search := j.RecordingSearch
			if err := taglib.WriteTags(src, map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {search.Selected.IdentityDraft.Binding.ReleaseTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			search.SourceHash, search.Selected.SourceHash = j.SourceHash, j.SourceHash
			search.Selected.ListToken = search.ResultToken()
			search.Selected.IdentityDraft = nil
			j.RecordingSearch = search
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = saveApprovalIdentity(t, s, j)
			acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.ReviewTitle(j.ID, j.Revision, form(j), "Independent original title and exact recording/edition review", true); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), false)
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			accepted, title := j.AcceptedRecordingIdentity, j.Title
			if j.State != "published" || title == nil || accepted == nil {
				t.Fatal("fixture did not publish independently reviewed authorities", j.Message)
			}

			if change == "upgrade" {
				if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Explicit same-identity synthetic upgrade"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				bytes, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				path := "linked.flac"
				if err := os.WriteFile(filepath.Join(s.InputPath, path), bytes, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				linked := jobAt(t, s, path)
				if err := s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Independent same recording and exact edition link review"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, path)
				src = filepath.Join(s.InputPath, path)
			}
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Explicit same-identity current-source approval", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || j.ApprovedSourceHash != j.SourceHash || !reflect.DeepEqual(accepted, j.AcceptedRecordingIdentity) || !reflect.DeepEqual(title, j.Title) {
				t.Fatal("source change lost original evidence or current-source approval", j.Message)
			}
			if legacy, err := j.RelationshipIdentity(); err != nil || !reflect.DeepEqual(legacy, title) {
				t.Fatal("fixture lost independent legacy eligibility", err)
			}

			// Old-source accepted evidence cannot grant authority without legacy review.
			noLegacy := j
			noLegacy.Title, noLegacy.TitleResolution = nil, nil
			noLegacy.FieldSources = map[string]string{"TITLE": "imported"}
			if _, err := noLegacy.PublishedRelationshipIdentity(); err == nil {
				t.Fatal("old-source accepted identity alone authorized lookup")
			}

			// A malformed or genuinely conflicting retained snapshot is not merely unavailable.
			other := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "conflicting-observation.flac", mbOther, 1))
			conflict, err := other.prospectiveRecordingIdentity(shownMetadata(other))
			if err != nil {
				t.Fatal(err)
			}
			for _, problem := range []string{"consent", "binding", "conflict", "broken-title"} {
				body, err := json.Marshal(j)
				if err != nil {
					t.Fatal(err)
				}
				var candidate Job
				if err = json.Unmarshal(body, &candidate); err != nil {
					t.Fatal(err)
				}
				switch problem {
				case "consent":
					candidate.AcceptedRecordingIdentity.EditionAt = time.Time{}
				case "binding":
					candidate.AcceptedRecordingIdentity.Binding.Observation = strings.Repeat("0", 64)
				case "conflict":
					candidate.AcceptedRecordingIdentity = conflict
				case "broken-title":
					candidate.Title.Note = ""
				}
				if _, err := candidate.PublishedRelationshipIdentity(); err == nil {
					t.Fatal("invalid authority gained fallback", problem)
				}
			}

			calls := acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal("valid legacy refresh blocked by unavailable old-source snapshot", err)
			}
			j = jobAt(t, s, j.Source)
			if len(*calls) != 2 || len(j.RefreshFields()) != 3 {
				t.Fatal("legacy lookup did not offer relationships", *calls, j.Message)
			}
			authority, err := j.PublishedRelationshipIdentity()
			if err != nil || authority.Legacy == nil || authority.Accepted != nil {
				t.Fatal("old snapshot became accepted-source lookup authority", err)
			}
			if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"WORK"}, "Separate current original work credit", true); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || j.Approved.Value("WORK") != "Work <title>" || j.Work == nil || !reflect.DeepEqual(accepted, j.AcceptedRecordingIdentity) || !reflect.DeepEqual(title, j.Title) {
				t.Fatal("legacy refresh failed publication or rewrote historical consents", j.Message)
			}
			if hash, err := fileHash(src); err != nil || hash != j.SourceHash {
				t.Fatal("relationship refresh changed synthetic source", err)
			}
		})
	}
}

func TestPublishedRelationshipFreshZeroDuration(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "nonselected"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := identityMedia(t, s)
			// Configure the synthetic observation before its independent review.
			// Six seconds makes zero exceed the tolerance, exposing the old bug.
			p := j.RecordingSearch.Selected
			p.IdentityDraft = nil
			p.Inspection.Preview.Millis[p.Inspection.Preview.Layout.Positions[1].ReleaseTrack] = 6000
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, saveApprovalIdentity(t, s, j), false)
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
			before := j
			wire := acceptedRelationshipWire()
			if selected {
				wire = strings.Replace(wire, `"position":2,"title":"Observed <position>","length":1000`, `"position":2,"title":"Observed <position>","length":6000`, 1)
				wire = strings.Replace(wire, `"length":1000`, `"length":0`, 1)
			} else {
				wire = strings.Replace(wire, `"position":2,"title":"Observed <position>","length":1000`, `"position":2,"title":"Observed <position>","length":0`, 1)
			}
			if wire == acceptedRelationshipWire() {
				t.Fatal("fixture did not set zero duration")
			}
			calls := acceptedRelationshipTransport(t, s, wire, nil)
			if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if selected {
				if len(*calls) != 1 || len(j.RefreshFields()) != 0 || j.Refresh.Relationships != nil || j.Refresh.Conflict == "" {
					t.Fatal("selected zero duration authorized lookup", *calls, j.Message)
				}
			} else if len(*calls) != 2 || len(j.RefreshFields()) != 3 || j.Refresh.Relationships == nil || j.Refresh.Conflict != "" {
				t.Fatal("unknown nonselected duration blocked exact recording lookup", *calls, j.Message)
			}
			if !reflect.DeepEqual(before.Approved, j.Approved) || !reflect.DeepEqual(before.AcceptedRecordingIdentity, j.AcceptedRecordingIdentity) || j.Roles != nil || j.Work != nil {
				t.Fatal("duration observation mutated approved fields or evidence")
			}
		})
	}
}
