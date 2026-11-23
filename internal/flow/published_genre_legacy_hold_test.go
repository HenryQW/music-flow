package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyDiagnosticRefusesUnclassifiableGenreEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, genre, extra, want string
	}{
		{"unicode", `"PublishedChineseGenrePrevi\u0065w":{"Index":"bad"},`, `"TrackCorrections":{"GENRE":{"Note":"\ud800"}},`, "invalid JSON Unicode"},
		{"oversized", `"PublishedChineseGenrePrevi\u0065w":{"Index":"bad"},`, `"Padding":"` + strings.Repeat("x", MaxInitialRecordBytes) + `",`, "too large"},
		{"hidden linked correction", `"LinkPrior":{"Review":{"DateCorrection":{"GenreConver\u0073ion":{}}}},"LinkPrior":null,`, `"TrackCorrections":{"GENRE":{"Note":"\ud800"}},`, "invalid JSON Unicode"},
		{"hidden linked corrections", `"LinkPrior":{"Review":{"TrackCorrections":{"GENRE":{"GenreConver\u0073ion":{}}}}},"LinkPrior":null,`, `"TrackCorrections":{"GENRE":{"Note":"\ud800"}},`, "invalid JSON Unicode"},
		{"hidden linked history", `"LinkPrior":{"Review":{"DateCorrectionHistory":[{"GenreConver\u0073ion":{}}]}},"LinkPrior":null,`, `"TrackCorrections":{"GENRE":{"Note":"\ud800"}},`, "invalid JSON Unicode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			delete(body, "Message")
			rest, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			message := `42`
			if tc.name == "hidden linked corrections" {
				message = `"ordinary message"`
			}
			raw := `{` + tc.genre + `"Message":` + message + `,` + tc.extra + string(rest)[1:]
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			root := filepath.Dir(s.InputPath)
			s.Close()
			reopened, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if err == nil {
				reopened.Close()
				t.Fatal("unclassifiable genre evidence concealed an unrelated error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected error: %v", err)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var got string
			if err := db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&got); err != nil || got != raw {
				t.Fatalf("failed restart changed saved evidence: %v", err)
			}
		})
	}
}

func TestLegacySearchOversizeHoldWithNoPublishedGenre(t *testing.T) {
	for _, size := range []int{MaxInitialRecordBytes, 2*MaxInitialRecordBytes + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			_, j := linkPair(t, s)
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			body["Lookup"] = json.RawMessage(`{"At":"bad","Variant":{"Revision":1}}`)
			body["DraftNote"] = json.RawMessage(`"PublishedChineseGenrePreview"`)
			var proposed map[string]json.RawMessage
			if err := json.Unmarshal(body["Proposed"], &proposed); err != nil {
				t.Fatal(err)
			}
			var tags map[string][]string
			if err := json.Unmarshal(proposed["Tags"], &tags); err != nil {
				t.Fatal(err)
			}
			tags["GenreConversion"] = []string{"ordinary imported tag"}
			proposed["Tags"], _ = json.Marshal(tags)
			body["Proposed"], _ = json.Marshal(proposed)
			message, _ := json.Marshal(strings.Repeat("x", size))
			body["Message"] = message
			changed, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(changed), j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if recoveryBody(t, s, j.ID) != string(changed) {
				t.Fatal("restart changed oversized legacy evidence")
			}
		})
	}
}

func TestLegacyCorrectionUnicodeHoldWithNoPublishedGenre(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	_, j := linkPair(t, s)
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
		t.Fatal(err)
	}
	body["TrackCorrections"] = json.RawMessage(`{"GENRE":{"Before":null,"Values":["Rock"],"Source":"manual","SourceHash":"source","Note":"\ud800","At":"2020-01-01T00:00:00Z"}}`)
	changed, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE jobs SET body=? WHERE id=?", string(changed), j.ID); err != nil {
			return err
		}
		return holdEditionCapacity(tx, j, string(changed), nil)
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != string(changed) {
		t.Fatal("restart changed legacy correction evidence")
	}
}

func TestLegacyCorrectionUnicodeUnheldWithNoPublishedGenre(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	_, j := linkPair(t, s)
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
		t.Fatal(err)
	}
	body["TrackCorrections"] = json.RawMessage(`{"GENRE":{"Before":null,"Values":["Rock"],"Source":"manual","SourceHash":"source","Note":"\ud800","At":"2020-01-01T00:00:00Z"}}`)
	changed, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(changed), j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != string(changed) {
		t.Fatal("restart changed legacy correction evidence")
	}
}

func TestPublishedGenreHeldRecordMustVerifyIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, preview, lookup string
	}{
		{"malformed genre", `{"Index":"bad"}`, ""},
		{"independent lookup time", `{"Index":0}`, `{"At":"bad","Variant":{"Revision":1}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			body["ID"], _ = json.Marshal(j.ID + 1)
			body["PublishedChineseGenrePreview"] = json.RawMessage(tc.preview)
			if tc.lookup != "" {
				body["Lookup"] = json.RawMessage(tc.lookup)
			}
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, editionBodyDigest(string(raw))); err != nil {
				t.Fatal(err)
			}
			root := filepath.Dir(s.InputPath)
			s.Close()
			reopened, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if err == nil {
				reopened.Close()
				t.Fatal("mismatched held job identifier was accepted")
			}
			if !strings.Contains(err.Error(), "stored job identifier") {
				t.Fatalf("identifier mismatch was not reported: %v", err)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var saved string
			if err := db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&saved); err != nil || saved != string(raw) {
				t.Fatalf("failed restart changed saved evidence: %v", err)
			}
		})
	}
}
