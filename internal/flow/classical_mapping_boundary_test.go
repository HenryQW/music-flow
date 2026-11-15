package flow

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestClassicalMappingConflictingDecisions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	acceptMappingAuthority(t, s, j)
	p, _ := s.ClassicalMappingPreview(j.ID)
	mapped := saveMapping(t, s, j)
	tags := mapped.DraftClassical.Tags
	original, _ := json.Marshal(j)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(original), j.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Job)
	}{
		{"manual artist", func(j *Job) { j.Draft = map[string]string{"ARTIST": "Manual principal"} }},
		{"manual album artist", func(j *Job) { j.Draft = map[string]string{"ALBUMARTIST": "Manual album credit"} }},
		{"provider artist", func(j *Job) {
			j.DraftITunesArtist = &ITunesArtistChoice{Selection: Selection{Candidate: Candidate{Artist: "Provider principal"}}}
		}},
		{"equal manual artist", func(j *Job) { j.Draft = map[string]string{"ARTIST": strings.Join(tags["ARTIST"], "\n")} }},
		{"equal manual album artist", func(j *Job) { j.Draft = map[string]string{"ALBUMARTIST": strings.Join(tags["ALBUMARTIST"], "\n")} }},
		{"equal provider artist", func(j *Job) {
			j.DraftITunesArtist = &ITunesArtistChoice{Selection: Selection{Candidate: Candidate{Artist: strings.Join(tags["ARTIST"], "\n")}}, Note: "Separate original provider credit", At: j.DraftTitle.At}
		}},
		{"equal release artist", func(j *Job) {
			j.DraftRelease = &ReleaseReuse{Keys: []string{"ALBUMARTIST"}, Authority: ReleaseAuthority{Suppliers: []ReleaseSupplier{{Tags: tags, Sources: map[string]string{"ALBUMARTIST": "manual"}}}}, At: j.DraftTitle.At}
		}},
		{"equal relationship composer", func(j *Job) {
			j.DraftRelationships = &RelationshipDraft{Source: j.Source, SourceHash: j.SourceHash, Identity: *j.DraftTitle, Keys: []string{"COMPOSER"}, Note: "Separate original relationship credit", At: j.DraftTitle.At, Evidence: RelationshipEvidence{Identity: j.DraftTitle.Evidence, Roles: []RoleEvidence{{Key: "COMPOSER", Status: "available", Names: tags["COMPOSER"]}}}}
		}},
		{"different release artist", func(j *Job) {
			j.DraftRelease = &ReleaseReuse{Keys: []string{"ALBUMARTIST"}, Authority: ReleaseAuthority{Suppliers: []ReleaseSupplier{{Tags: map[string][]string{"ALBUMARTIST": {"Another release credit"}}}}}}
		}},
		{"different relationship composer", func(j *Job) {
			j.DraftRelationships = &RelationshipDraft{Keys: []string{"COMPOSER"}, Evidence: RelationshipEvidence{Roles: []RoleEvidence{{Key: "COMPOSER", Status: "available", Names: []string{"Another composer"}}}}}
		}},
		{"optional composer", func(j *Job) { j.Proposed.Designated = map[string]string{"COMPOSER": "uncertain"} }},
		{"tag alias", func(j *Job) { j.Proposed.Tags["Composer"] = []string{"Separate raw value"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var candidate Job
			json.Unmarshal(original, &candidate)
			tc.change(&candidate)
			if err := s.save(&candidate); err != nil {
				t.Fatal(err)
			}
			before, _ := s.Get(j.ID)
			if err := s.SaveClassicalMapping(j.ID, candidate.Revision, j.SourceHash, p.Hash, principalCredits(), true, true); err == nil || (strings.HasPrefix(tc.name, "equal ") && !strings.Contains(err.Error(), "even with equal text")) {
				t.Fatal("mapping did not refuse the competing decision", err)
			}
			after, _ := s.Get(j.ID)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("mapping refusal changed decision")
			}
			// A later equal-text decision must also block an older mapping
			// at final approval, without losing either set of evidence.
			candidate.DraftClassical = mapped.DraftClassical
			if err := s.save(&candidate); err != nil {
				t.Fatal(err)
			}
			before, _ = s.Get(j.ID)
			if err := s.Approve(j.ID, candidate.Revision, shownMetadata(candidate), "Independent final identity", false, false, false, true, 0); err == nil || (strings.HasPrefix(tc.name, "equal ") && !strings.Contains(err.Error(), "even with equal text")) {
				t.Fatal("final approval did not refuse the competing decision", err)
			}
			after, _ = s.Get(j.ID)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("approval refusal changed decision")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(original), j.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
	j = saveMapping(t, s, j)
	m := shownMetadata(j)
	m.Designated = map[string]string{"COMPOSER": "uncertain"}
	if err := s.Approve(j.ID, j.Revision, m, "Independent final identity", false, false, false, true, 0); err == nil {
		t.Fatal("final optional decision bypassed mapping")
	}
	m = shownMetadata(j)
	m.Tags["ALBUMARTIST"] = []string{"Manual final credit"}
	if err := s.Approve(j.ID, j.Revision, m, "Independent final identity", false, false, false, true, 0); err == nil {
		t.Fatal("final manual decision bypassed mapping")
	}
}

func TestClassicalMappingSharedValueBoundary(t *testing.T) {
	for _, count := range []int{64, 65} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			credits := make([]ComposerCredit, count)
			for i := range credits {
				credits[i] = ComposerCredit{fmt.Sprintf("composer:%d", i), fmt.Sprintf("Exact composer %d", i), "Exact original-credit identity evidence"}
			}
			for pos := 0; pos < 3; pos++ {
				var selected []ComposerCredit
				for i, c := range credits {
					if i%3 == pos {
						selected = append(selected, c)
					}
				}
				composerEdit(t, s, j, ComposerEdit{Action: "position", Position: pos, Composers: selected, Material: "Exact edition material", Assessment: "Every original credit checked"})
			}
			for i, c := range credits {
				composerEdit(t, s, j, ComposerEdit{Action: "shared", Rank: i + 1, Credit: c})
			}
			p := composerEdit(t, s, j, ComposerEdit{Action: "assessment", ReleaseAssessment: composerAssessment()})
			if err := acceptComposer(s, p); err != nil {
				t.Fatal(err)
			}
			page, _ := s.ClassicalMappingPreview(j.ID)
			err := s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, page.Hash, principalCredits(), true, true)
			if count == 65 {
				if err == nil || !strings.Contains(err.Error(), "64") {
					t.Fatal("shared credit was truncated or mapped", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if len(j.DraftClassical.Tags["ALBUMARTIST"]) != 64 {
				t.Fatal("shared order lost")
			}
		})
	}
}

func TestClassicalMappingRelationshipRefreshKeepsOtherRoles(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := layoutReview(t, s)
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	composerEdit(t, s, j, ComposerEdit{Action: "start"})
	acceptMappingAuthority(t, s, j)
	relations := syntheticRelationships(t)
	f.respond(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/recording/") {
			json.NewEncoder(w).Encode(relations)
		} else {
			encodeLayoutRelease(t, w, layoutRelease(t))
		}
		return true
	})
	// A separately selected provider composer cannot override edition mapping.
	if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SelectRelationshipDraft(j.ID, j.Revision, j.RelationshipPreview.Revision, j.SourceHash, form(j), []string{"COMPOSER"}, "Independent relationship credit", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	page, _ := s.ClassicalMappingPreview(j.ID)
	if err := s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, page.Hash, principalCredits(), true, true); err == nil {
		t.Fatal("provider composer overrode edition authority")
	}
	if err := s.DiscardRelationshipDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, approveMapping(t, s, saveMapping(t, s, jobAt(t, s, j.Source))))
	mapping := j.Classical
	if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"COMPOSER"}, "Provider composer", true); err == nil {
		t.Fatal("relationship refresh bypassed accepted composer")
	}
	if err := s.ApplyRelationshipRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"CONDUCTOR", "WORK"}, "Original conductor and work credit", true); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, j)
	if j.Approved.Value("CONDUCTOR") != "指揮 <credit>" || j.Approved.Value("WORK") != "Work <title>" || !reflect.DeepEqual(j.Classical, mapping) {
		t.Fatal("unrelated relationships lost or mapping changed")
	}
	// An ordinary iTunes preview cannot offer or apply the protected artist,
	// even if an old candidate remains useful for a title review.
	candidate := j
	candidate.Refresh = &Refresh{Number: 1, Revision: j.Revision + 1, Provider: "iTunes", Fetched: &Selection{Candidate: Candidate{Artist: "Provider artist", Title: j.Approved.Value("TITLE")}}}
	candidate.Selected = &Selection{Candidate: Candidate{Artist: "Provider artist"}}
	candidate.FieldSources = maps.Clone(j.FieldSources)
	if err := s.save(&candidate); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"ARTIST"}, "Provider original credit"); err == nil {
		t.Fatal("iTunes refresh bypassed principal mapping")
	}
}
