package flow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func nestedArtistDecision(t *testing.T, j Job, replacement string) string {
	t.Helper()
	b, err := json.Marshal(j.FirstChineseArtist)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`"Outcomes":\[\{"Source":"[^"]*"`)
	if !re.Match(b) {
		t.Fatalf("missing first outcome: %s", b)
	}
	return re.ReplaceAllString(string(b), `"Outcomes":[{"Source":`+replacement)
}

func TestNestedArtistEvidenceLoss(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedArtist(t, s)
	for _, replacement := range []string{`null`, `"provider","future":true`, `"provider","Source":"other"`} {
		decision := nestedArtistDecision(t, j, replacement)
		for _, field := range []string{"FirstChineseArtist", "FirstChineseArtistPreview"} {
			t.Run(field+replacement, func(t *testing.T) {
				raw := fmt.Sprintf(`{"ID":%d,%q:%s}`, j.ID, field, decision)
				var got Job
				if err := unmarshalJob([]byte(raw), &got); err == nil {
					t.Fatal("unsupported nested evidence accepted")
				}
				linked := fmt.Sprintf(`{"ID":%d,"LinkPrior":{"Review":{%q:%s}}}`, j.ID, field, decision)
				if err := unmarshalJob([]byte(linked), &got); err == nil {
					t.Fatal("linked unsupported evidence accepted")
				}
				for _, frozen := range []string{
					fmt.Sprintf(`{"Members":[{"Before":%s,"After":{"ID":%d}}]}`, raw, j.ID),
					fmt.Sprintf(`{"Members":[{"Before":{"ID":%d},"After":%s}]}`, j.ID, linked),
				} {
					if err := checkInitialInspectionWires([]byte(frozen)); err == nil {
						t.Fatal("frozen unsupported evidence accepted")
					}
				}
			})
		}
	}
	decision, err := json.Marshal(j.FirstChineseArtist)
	if err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(string(decision), `"Outcomes":[{`, `"Outcomes":[{"ITunes":{"future":null},`, 1)
	if bad == string(decision) {
		t.Fatal("missing outcome")
	}
	var got Job
	if err := unmarshalJob([]byte(fmt.Sprintf(`{"ID":%d,"FirstChineseArtist":%s}`, j.ID, bad)), &got); err == nil {
		t.Fatal("nested unsupported artist evidence accepted")
	}
	if err := unmarshalJob([]byte(`{"ID":1,"FirstChineseArtist":{}}`), &got); err != nil {
		t.Fatalf("legacy decision rejected: %v", err)
	}
}

func TestNestedArtistRecoveryIsolation(t *testing.T) {
	for _, field := range []string{"FirstChineseArtist", "FirstChineseArtistPreview", "linked"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := savedImportedArtist(t, s)
			j.State = "active"
			j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: "synthetic", Stage: ".staging/synthetic/file"}}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			decision := nestedArtistDecision(t, j, `"provider"`)
			decision = strings.Replace(decision, `"Outcomes":[{`, `"Outcomes":[null,{`, 1)
			raw := recoveryBody(t, s, j.ID)
			// Put the malformed decision first to exercise partial decoding before ID.
			var prefix string
			if field == "linked" {
				prefix = `"LinkPrior":{"Review":{"FirstChineseArtist":` + decision + `}},`
			} else {
				prefix = fmt.Sprintf(`%q:%s,`, field, decision)
			}
			raw = `{` + prefix + strings.TrimPrefix(raw, `{`)
			// Remove the original valid decision so this is not a duplicate-field test.
			var job map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &job); err != nil {
				t.Fatal(err)
			}
			delete(job, "FirstChineseArtist")
			body, _ := json.Marshal(job)
			raw = string(body)
			if field == "FirstChineseArtist" {
				raw = `{` + prefix + strings.TrimPrefix(raw, `{`)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if err := s.checkOtherPublications(0); err == nil || !strings.Contains(err.Error(), "interrupted publication journal") {
				t.Fatalf("journal safety: %v", err)
			}
			if got := recoveryBody(t, s, j.ID); got != raw {
				t.Fatal("startup rewrote raw evidence")
			}
			other := Job{Source: "independent.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("unrelated queue: %v %v", ran, err)
			}
			if got := recoveryBody(t, s, j.ID); got != raw {
				t.Fatal("queue rewrote raw evidence")
			}
		})
	}
}

func TestNestedArtistRecoveryDoesNotHideOtherErrors(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedArtist(t, s)
	decision := nestedArtistDecision(t, j, `null`)
	cases := map[string]string{
		"invalid unrelated field": fmt.Sprintf(`{"FirstChineseArtist":%s,"ID":%d,"Revision":"invalid"}`, decision, j.ID),
		"invalid pending":         fmt.Sprintf(`{"FirstChineseArtist":%s,"ID":%d,"Pending":"invalid"}`, decision, j.ID),
		"duplicate pending":       fmt.Sprintf(`{"FirstChineseArtist":%s,"ID":%d,"Pending":null,"pending":null}`, decision, j.ID),
		"duplicate identifier":    fmt.Sprintf(`{"FirstChineseArtist":%s,"ID":%d,"id":%d}`, decision, j.ID, j.ID),
		"wrong identifier":        fmt.Sprintf(`{"FirstChineseArtist":%s,"ID":%d}`, decision, j.ID+1),
	}
	before := recoveryBody(t, s, j.ID)
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := decodeJob(j.ID, raw)
			if err == nil {
				t.Fatal("unsafe job accepted")
			}
			if name != "wrong identifier" && incompatibleProtectedType(err) {
				t.Fatalf("unrelated error was classified as safe: %v", err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.initializeQueue(); err == nil {
				t.Fatal("queue accepted unsafe job")
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("queue rewrote unsafe job")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", before, j.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
