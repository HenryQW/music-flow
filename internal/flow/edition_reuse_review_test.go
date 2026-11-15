package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
)

func editionReviewRaw(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var raw string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func editionReviewState(t *testing.T, s *Store) []string {
	t.Helper()
	out := make([]string, 3)
	for i, q := range []string{"SELECT json_group_array(json_array(id,source,body)) FROM jobs", "SELECT json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)) FROM history", "SELECT json_group_array(json_array(id,body)) FROM initial_previews"} {
		if err := s.db.QueryRow(q).Scan(&out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func editionReviewAlter(t *testing.T, s *Store, j Job, raw json.RawMessage, number int64, applicability string) {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(editionReviewRaw(t, s, j.ID)), &body); err != nil {
		t.Fatal(err)
	}
	body["DraftEditionReuse"] = raw
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
		t.Fatal(err)
	}
	if number != 0 {
		p, err := s.initialPreview()
		if err != nil {
			t.Fatal(err)
		}
		p.Members[0].Before.DraftEditionReuse = raw
		p.Members[0].After.AcceptedEditionReuse.Applicability = applicability
		b, err = json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.db.Exec("UPDATE initial_previews SET body=? WHERE id=?", string(b), number); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEditionReuseRawDecoderBoundary(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, kind := range []string{"folded-duplicate-consent", "duplicate-effective-member", "unpaired-high", "unpaired-low", "paired-surrogates", "literal-replacement", "escaped-backslash", "single-folded-consent", "single-noncanonical-member", "distinct-map-keys"} {
			t.Run(fmt.Sprintf("%t/%s", initial, kind), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				peer, j := editionFixture(t, s)
				if kind == "distinct-map-keys" {
					millis := peer.AcceptedRecordingIdentity.Inspection.Preview.Millis
					millis["Case"], millis["case"], millis["Caſe"] = 1, 2, 3
					bindArrivalPeer(t, &peer)
					if err := s.save(&peer); err != nil {
						t.Fatal(err)
					}
				}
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
				var d EditionReuse
				if err := json.Unmarshal(j.DraftEditionReuse, &d); err != nil {
					t.Fatal(err)
				}
				raw := string(j.DraftEditionReuse)
				applicability := d.Applicability
				valid := true
				switch kind {
				case "folded-duplicate-consent":
					raw = strings.Replace(raw, `"ConsentAt":`, `"ConsentAt":null,"Con\u017fentAt":`, 1)
					valid = false
				case "duplicate-effective-member":
					needle := fmt.Sprintf(`"Members":{"%d":`, peer.ID)
					replacement := fmt.Sprintf(`"Members":{"%d":null,"0%d":`, peer.ID, peer.ID)
					raw = strings.Replace(raw, needle, replacement, 1)
					valid = false
				case "unpaired-high", "unpaired-low", "paired-surrogates", "literal-replacement", "escaped-backslash":
					encoded, _ := json.Marshal(d.Applicability)
					suffix := `\ud800`
					decoded := "�"
					switch kind {
					case "unpaired-low":
						suffix = `\udc00`
					case "paired-surrogates":
						suffix = `\ud834\udd1e`
						decoded = "𝄞"
					case "literal-replacement":
						suffix = "�"
					case "escaped-backslash":
						suffix = `\\ud800`
						decoded = `\ud800`
					}
					raw = strings.Replace(raw, `"Applicability":`+string(encoded), `"Applicability":`+string(encoded[:len(encoded)-1])+suffix+`"`, 1)
					applicability += decoded
					valid = kind != "unpaired-high" && kind != "unpaired-low"
				case "single-folded-consent":
					raw = strings.Replace(raw, `"ConsentAt":`, `"Con\u017fentAt":`, 1)
				case "single-noncanonical-member":
					raw = strings.Replace(raw, fmt.Sprintf(`"Members":{"%d":`, peer.ID), fmt.Sprintf(`"Members":{"0%d":`, peer.ID), 1)
				}
				editionReviewAlter(t, s, j, json.RawMessage(raw), number, applicability)
				before, queue := editionReviewState(t, s), maps.Clone(s.queued)
				exact := append([]byte(nil), jobAt(t, s, j.Source).DraftEditionReuse...)
				var err error
				if initial {
					err = s.ApplyInitial(number, true)
				} else {
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile)
				}
				if valid {
					if err != nil {
						t.Fatal("valid control refused", err)
					}
					got := jobAt(t, s, j.Source)
					if got.AcceptedEditionReuse == nil || got.AcceptedEditionReuse.Applicability != applicability || got.AcceptedRecordingIdentity != nil {
						t.Fatal("valid control lost exact evidence")
					}
					return
				}
				if err == nil {
					t.Fatal("ambiguous raw draft accepted by real approval")
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(exact, []byte(jobAt(t, s, j.Source).DraftEditionReuse)) {
					t.Fatal("refusal changed exact raw draft, approval, History, preview or queue")
				}
			})
		}
	}
}

func TestEditionReuseStoredRecipientAdmission(t *testing.T) {
	for _, action := range []string{"save", "preview", "ordinary", "initial-prepare", "initial-preview", "initial-apply"} {
		for _, over := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/over=%t", action, over), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := editionFixture(t, s)
				p, err := s.EditionReuse(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if action != "save" && action != "preview" {
					j = chooseEdition(t, s, j)
				}
				if action == "initial-preview" || action == "initial-apply" {
					j = prepareInitial(t, s, j, initialInput(j))
				}
				var number int64
				if action == "initial-apply" {
					number, err = s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
				}
				raw := editionReviewRaw(t, s, j.ID)
				size := MaxInitialRecordBytes
				if over {
					size++
				}
				raw += strings.Repeat(" ", size-len(raw))
				if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
				var stored int
				if err = s.db.QueryRow("SELECT length(CAST(body AS BLOB)) FROM jobs WHERE id=?", j.ID).Scan(&stored); err != nil || stored != size {
					t.Fatal("fixture lacks actual padded SQL bytes", err, stored)
				}
				before, queue := editionReviewState(t, s), maps.Clone(s.queued)
				switch action {
				case "save":
					err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Independent source actual-edition applicability", true)
				case "preview":
					_, err = s.EditionReuse(j.ID)
				case "ordinary":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile)
				case "initial-prepare":
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				case "initial-preview":
					_, err = s.PreviewInitial(revisions(j))
				case "initial-apply":
					err = s.ApplyInitial(number, true)
				}
				if !over {
					if err != nil {
						t.Fatal("exact stored-byte boundary refused", err)
					}
					return
				}
				if err == nil {
					t.Fatal("over-limit stored recipient normalized through action")
				}
				if !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) || editionReviewRaw(t, s, j.ID) != raw {
					t.Fatal("admission refusal changed full stored record, History, preview or queue")
				}
			})
		}
	}
}

func TestEditionReuseDiscardPreservesUnknownRecord(t *testing.T) {
	for _, kind := range []string{"malformed", "oversized", "folded-outer-field", "history-failure"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(editionReviewRaw(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			body["FutureEvidence"] = json.RawMessage(`{"Case":"kept","case":"also kept","note":"literal � and \\ud800"}`)
			body["DraftEditionReuse"] = json.RawMessage(`{"Unknown":true}`)
			if kind == "oversized" {
				body["DraftEditionReuse"] = json.RawMessage(`{"Unknown":"` + strings.Repeat("x", maxRecordingObservationBytes+1) + `"}`)
			}
			if kind == "folded-outer-field" {
				body["DraftEditionReuſe"] = body["DraftEditionReuse"]
				delete(body, "DraftEditionReuse")
			}
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw := string(b) + strings.Repeat(" ", 1000)
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			current := jobAt(t, s, j.Source)
			if kind == "history-failure" {
				if _, err = s.db.Exec("CREATE TRIGGER refuse_edition_discard BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'discard history failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			before, queue := editionReviewState(t, s), maps.Clone(s.queued)
			err = s.DiscardEditionReuse(j.ID, j.Revision, j.SourceHash, current.EditionReuseDiscardToken(), true)
			if kind == "history-failure" {
				if err == nil || !reflect.DeepEqual(before, editionReviewState(t, s)) || !reflect.DeepEqual(queue, s.queued) {
					t.Fatal("failed discard changed raw record or History", err)
				}
				return
			}
			if err != nil {
				t.Fatal("explicit recovery discard failed", err)
			}
			var after map[string]json.RawMessage
			if err = json.Unmarshal([]byte(editionReviewRaw(t, s, j.ID)), &after); err != nil {
				t.Fatal(err)
			}
			delete(body, "DraftEditionReuse")
			delete(body, "DraftEditionReuſe")
			delete(body, "InitialReview")
			delete(after, "InitialReview")
			delete(body, "Revision")
			delete(after, "Revision")
			if !reflect.DeepEqual(body, after) || !reflect.DeepEqual(queue, s.queued) {
				t.Fatal("discard did not remove the exact draft or preserve unrelated/unknown job fields")
			}
		})
	}
}

func TestEditionReuseStoredAdmissionFieldAliases(t *testing.T) {
	for _, field := range []string{"DraftEditionReuſe", "AcceptedEditionReuſe", "RetiredEditionReuſe", ""} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(editionReviewRaw(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			if field != "" {
				body[field] = json.RawMessage("null")
			}
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw := string(b) + strings.Repeat(" ", MaxInitialRecordBytes+1-len(b))
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			before := editionReviewState(t, s)
			admitted, err := s.ApprovalJob(j.ID)
			if field == "" {
				if err != nil || admitted.ID != j.ID {
					t.Fatal("unrelated no-edition approval gained a new current-body restriction", err)
				}
				if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile); err != nil {
					t.Fatal("legacy no-edition approval changed", err)
				}
				return
			}
			if !errors.Is(err, ErrEditionRecipientCapacity) || admitted.ID != 0 {
				t.Fatal("folded field alias bypassed pre-decode admission", err)
			}
			err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile)
			if !errors.Is(err, ErrEditionRecipientCapacity) || !reflect.DeepEqual(before, editionReviewState(t, s)) {
				t.Fatal("oversized folded edition field bypassed actual approval", err)
			}
		})
	}
}
