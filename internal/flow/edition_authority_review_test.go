package flow

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"
)

func editionRawStore(t *testing.T, s *Store, j Job, raw string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEditionReuseRawOuterAliases(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, alias := range []string{"DraftEditionReuse", "DraftEditionReuſe"} {
			for _, bad := range []string{`{"UnsupportedEvidence":"retain exactly"}`, `{}`} {
				t.Run(fmt.Sprintf("%t/%s/%s", initial, alias, bad), func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					_, j := editionFixture(t, s)
					j = chooseEdition(t, s, j)
					var number int64
					if initial {
						j = prepareInitial(t, s, j, initialInput(j))
						var err error
						number, err = s.PreviewInitial(revisions(j))
						if err != nil {
							t.Fatal(err)
						}
					}
					raw := editionReviewRaw(t, s, j.ID)
					needle := `"DraftEditionReuse":` + string(j.DraftEditionReuse)
					if strings.Count(raw, needle) != 1 {
						t.Fatal("fixture lacks unique draft")
					}
					raw = strings.Replace(raw, needle, fmt.Sprintf("%q:%s,", alias, bad)+needle, 1)
					editionRawStore(t, s, j, raw)
					before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
					var err error
					if initial {
						err = s.ApplyInitial(number, true)
					} else {
						err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance evidence", false, false, false, true, j.Profile)
					}
					if err == nil {
						t.Error("approval erased an earlier effective edition field")
					}
					if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
						t.Error("raw alias refusal changed exact records, History, preview, files or queue")
					}
				})
			}
		}
	}
}

func TestEditionReuseRawHiddenLinkAndNullMarkers(t *testing.T) {
	for _, kind := range []string{"link", "folded-link", "review", "folded-review", "accepted-null", "retired-null"} {
		for _, oversized := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", kind, oversized), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := editionFixture(t, s)
				fragment := `"LinkPrior":{"Review":{"DraftEditionReuse":{"UnsupportedEvidence":"retain"}}},"LinkPrior":null`
				switch kind {
				case "folded-link":
					fragment = strings.Replace(fragment, `,"LinkPrior":null`, `,"LinKPrior":null`, 1)
				case "review":
					fragment = `"LinkPrior":{"Review":{"DraftEditionReuse":{"UnsupportedEvidence":"retain"}},"Review":{"DraftEditionReuse":null}}`
				case "folded-review":
					fragment = `"LinkPrior":{"Review":{"DraftEditionReuse":{"UnsupportedEvidence":"retain"}},"re\u0056IEW":{"DraftEditionReuse":null}}`
				case "accepted-null":
					fragment = `"AcceptedEditionReuse":null,"AcceptedEditionReuſe":null`
				case "retired-null":
					fragment = `"RetiredEditionReuse":null,"RetiredEditionReuſe":null`
				}
				raw := editionReviewRaw(t, s, j.ID)
				raw = strings.TrimSuffix(raw, "}") + "," + fragment + "}"
				if oversized {
					raw += strings.Repeat(" ", MaxInitialRecordBytes+1-len(raw))
				}
				editionRawStore(t, s, j, raw)
				before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
				err := s.Action(j.ID, j.Revision, "skip")
				if err == nil {
					t.Error("typed save erased hidden edition state")
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Error("hidden edition refusal changed complete state")
				}
			})
		}
	}
}

func TestEditionReuseRawMapAndNoEditionControls(t *testing.T) {
	for _, kind := range []string{"no-edition", "oversized-no-edition", "edition"} {
		t.Run(kind, func(t *testing.T) {
			edition := kind == "edition"
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			if edition {
				j = chooseEdition(t, s, j)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Proposed.Tags',json(?)) WHERE id=?", mustEditionTags(t, j.Proposed.Tags), j.ID); err != nil {
				t.Fatal(err)
			}
			raw := editionReviewRaw(t, s, j.ID)
			// These keys belong to a genuine map, not the linked-review struct path.
			fragment := `"LinkPrior":{"Review":{"Draft":{"DraftEditionReuse":"map only","Case":"one","case":"two","Caſe":"three"}}}`
			if !edition {
				fragment += `,"LinKPrior":null`
			}
			raw = strings.TrimSuffix(raw, "}") + "," + fragment + "}"
			if kind == "oversized-no-edition" {
				raw += strings.Repeat(" ", MaxInitialRecordBytes+1-len(raw))
			}
			editionRawStore(t, s, j, raw)
			if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
				t.Fatal("legitimate map or unrelated duplicate ancestor was blocked", err)
			}
			got := jobAt(t, s, j.Source)
			for _, key := range []string{"Case", "case", "Caſe", "DraftEditionReuse"} {
				if got.Proposed.Value(key) != key {
					t.Fatal("free-form tag map changed", key)
				}
			}
			if edition && (got.LinkPrior == nil || got.LinkPrior.Review.Draft["Case"] != "one" || got.LinkPrior.Review.Draft["case"] != "two" || got.LinkPrior.Review.Draft["Caſe"] != "three") {
				t.Fatal("distinct linked-review map keys were folded")
			}
		})
	}
}

func mustEditionTags(t *testing.T, tags map[string][]string) string {
	t.Helper()
	tags = maps.Clone(tags)
	for _, key := range []string{"Case", "case", "Caſe", "DraftEditionReuse"} {
		tags[key] = []string{key}
	}
	b, err := json.Marshal(tags)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEditionReuseSavedFingerprintBoundary(t *testing.T) {
	for _, stage := range []string{"save", "ordinary", "initial"} {
		for _, kind := range []string{"mismatch", "retained-failure", "match", "matching-set", "missing", "empty", "unlinked", "stale", "zero-time"} {
			t.Run(stage+"/"+kind, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := editionFixture(t, s)
				p, err := s.EditionReuse(j.ID)
				if err != nil || len(p.Positions) < 2 {
					t.Fatal(err)
				}
				chosen := p.Positions[1]
				different := p.Positions[0].Recording
				if different == chosen.Recording {
					t.Fatal("fingerprint fixture needs two distinct recordings")
				}
				var number int64
				if stage != "save" {
					j = chooseEdition(t, s, j)
				}
				if stage == "initial" {
					j = prepareInitial(t, s, j, initialInput(j))
					number, err = s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
				}
				f := &Fingerprint{Number: 1, SourceHash: j.SourceHash, At: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Results: []Match{{ID: different, Score: 0.99, Recordings: []string{different}}}}
				reject := false
				switch kind {
				case "mismatch":
					reject = true
				case "retained-failure":
					reject = true
					f.Failure = "Synthetic later lookup failure"
				case "match":
					f.Results[0].Recordings = []string{chosen.Recording}
				case "matching-set":
					f.Results = append(f.Results, Match{ID: chosen.Recording, Score: 0.01, Recordings: []string{chosen.Recording}})
				case "missing":
					f = nil
				case "empty":
					f.Results = nil
				case "unlinked":
					f.Results[0].Recordings = nil
				case "stale":
					f.SourceHash = "different source version"
				case "zero-time":
					f.At = time.Time{}
				}
				b, err := json.Marshal(f)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.AcoustID',json(?)) WHERE id=?", string(b), j.ID); err != nil {
					t.Fatal(err)
				}
				if stage == "initial" {
					// Simulate a saved preview from the earlier consumer, not a stale-member refusal.
					frozen, err := s.initialPreview()
					if err != nil {
						t.Fatal(err)
					}
					frozen.Members[0].Before.AcoustID = f
					b, err = json.Marshal(frozen)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = s.db.Exec("UPDATE initial_previews SET body=? WHERE id=?", string(b), number); err != nil {
						t.Fatal(err)
					}
				}
				before, queue, files := editionReviewState(t, s), maps.Clone(s.queued), recoveryFiles(t, s)
				switch stage {
				case "save":
					err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, chosen.ReleaseTrack, "Independent actual-edition applicability", true)
				case "ordinary":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance evidence", false, false, false, true, j.Profile)
				case "initial":
					err = s.ApplyInitial(number, true)
				}
				if reject {
					if err == nil || !strings.Contains(err.Error(), "fingerprint") {
						t.Error("current fingerprint contradiction did not refuse at the recipient boundary", err)
					}
					if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) {
						t.Error("fingerprint refusal changed complete draft, approvals, History, preview or queue")
					}
				} else {
					if err != nil {
						t.Fatal("noncontradictory fingerprint evidence blocked edition reuse", err)
					}
					got := jobAt(t, s, j.Source)
					if stage == "save" {
						if len(got.DraftEditionReuse) == 0 || got.Approved != nil || got.State != "review" {
							t.Fatal("fingerprint supplied processing authority")
						}
					} else if got.AcceptedEditionReuse == nil || got.AcceptedRecordingIdentity != nil || got.Approved == nil || got.State != "queued" {
						t.Fatal("edition approval gained recording authority or failed promotion")
					}
				}
				if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("fingerprint boundary changed files")
				}
			})
		}
	}
}
