package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestReleaseCorrectionConcurrentReviewSnapshot(t *testing.T) {
	for _, scenario := range []string{"preview", "member", "membership"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := testStore(t)
			defer func() { s.Close() }()
			_, target := linkPair(t, s)
			tags := map[string][]string{"ALBUM": {"Changed album"}, "ALBUMARTIST": {"Artist"}}
			n := preview(t, s, tags)
			original := recoveryBody(t, s, target.ID)
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			wrote := false
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				var err error
				switch scenario {
				case "preview":
					_, err = other.Exec("UPDATE release_previews SET body=body || ' ' WHERE id=?", n)
				case "member":
					_, err = other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", target.ID)
				case "membership":
					j := Job{ID: target.ID + 1000, Source: "concurrent.flac", State: "review", Release: &Membership{ID: 1}}
					var body []byte
					body, err = json.Marshal(j)
					if err == nil {
						_, err = other.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(body))
					}
				}
				wrote = err == nil
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			originalDB := s.db
			defer originalDB.Close()
			s.db = wrapped
			err = s.ApplyCorrection(1, n, tags, "New evidence")
			if !wrote || err == nil {
				t.Fatalf("concurrent %s accepted: %v", scenario, err)
			}
			if scenario == "membership" && !strings.Contains(err.Error(), "a track changed during review") {
				t.Fatalf("membership was not rejected by the review guard: %v", err)
			}
			want := original
			if scenario == "member" {
				want += " "
			}
			if got := recoveryBody(t, s, target.ID); got != want {
				t.Fatal("concurrent member was overwritten")
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM release_previews WHERE id=?", n).Scan(&count); err != nil || count != 1 {
				t.Fatalf("preview consumed: %d %v", count, err)
			}
		})
	}
}

func TestReleaseCorrectionLinkConcurrentWriter(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprint(cancel), func(t *testing.T) {
			s, _ := testStore(t)
			defer func() { s.Close() }()
			incoming, target := linkPair(t, s)
			if cancel {
				if err := s.Link(incoming.ID, incoming.Revision, target.ID, target.Revision, "Same recording"); err != nil {
					t.Fatal(err)
				}
				incoming, target = jobAt(t, s, incoming.Source), jobAt(t, s, target.Source)
			}
			beforeIncoming, beforeTarget := recoveryBody(t, s, incoming.ID), recoveryBody(t, s, target.ID)
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			wrote := false
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				_, err := other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", target.ID)
				wrote = err == nil
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			originalDB := s.db
			defer originalDB.Close()
			s.db = wrapped
			if cancel {
				err = s.CancelLink(incoming.ID, incoming.Revision, target.ID, target.Revision, true)
			} else {
				err = s.Link(incoming.ID, incoming.Revision, target.ID, target.Revision, "Same recording")
			}
			if !wrote || err == nil || recoveryBody(t, s, incoming.ID) != beforeIncoming || recoveryBody(t, s, target.ID) != beforeTarget+" " {
				t.Fatalf("concurrent link review overwritten: wrote=%v error=%v", wrote, err)
			}
		})
	}
}

// Unknown correction evidence from the isolated candidate must never be
// discarded by an older typed writer, even when hidden by duplicate fields.
func TestReleaseCorrectionStoredEvidenceBlocksTypedSaves(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		oversized   bool
	}{
		{"root", `"CorrectionHistory":[{"Note":"keep root"}]`, false},
		{"root mixed case", `"cOrReCtIoNhIsToRy":null`, false},
		{"root duplicate", `"CorrectionHistory":[],"correctionhistory":[{"Note":"keep duplicate"}]`, false},
		{"nested", `"LinkPrior":{"Review":{"CorrectionHistory":[{"Note":"keep nested"}]}}`, false},
		{"nested mixed case", `"linkprior":{"review":{"correctionhistory":[]}}`, false},
		{"nested correction", `"LinkPrior":{"Review":{"Correction":{"Note":"keep prior"}}}`, false},
		{"hidden link", `"LinkPrior":{"Review":{"CorrectionHistory":[{"Note":"keep hidden"}]}},"LinkPrior":null`, false},
		{"hidden review", `"LinkPrior":{"Review":{"CorrectionHistory":[]},"review":{}}`, false},
		{"oversized root", `"correctionhistory":[{"Note":"keep"}]`, true},
		{"oversized nested", `"LinkPrior":{"Review":{"CorrectionHistory":[{"Note":"keep"}]}}`, true},
		{"oversized hidden link", `"LinkPrior":{"Review":{"CorrectionHistory":[]}},"LinkPrior":null`, true},
		{"oversized nested correction", `"LinkPrior":{"Review":{"Correction":{"Note":"keep"}}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			raw := `{"ID":1,"Source":"synthetic.flac","State":"review",` + tc.extra
			if tc.oversized {
				raw += `,"DraftNote":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"`
			}
			raw += `}`
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", "synthetic.flac", raw); err != nil {
				t.Fatal(err)
			}
			j, err := s.get(1)
			if err != nil {
				t.Fatal(err)
			}
			j.Message = "Unrelated update"
			err = s.save(&j)
			if tc.oversized {
				if !errors.Is(err, ErrEditionRecipientCapacity) {
					t.Fatalf("expected capacity refusal, got %v", err)
				}
			} else if !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("expected unsupported evidence refusal, got %v", err)
			}
			if got := recoveryBody(t, s, 1); got != raw {
				t.Fatal("refused save changed stored bytes")
			}
		})
	}
}

func TestLegacyCorrectionEvidenceSaveBoundary(t *testing.T) {
	const valid = `{"Release":1,"Fields":["ALBUM"],"Note":"keep","At":"2025-01-01T00:00:00Z"}`
	cases := []struct {
		name, record string
	}{
		{"unknown", strings.Replace(valid, `"Note":"keep"`, `"Note":"keep","Future":"preserve"`, 1)},
		{"duplicate", strings.Replace(valid, `"Note":"keep"`, `"Note":"first","note":"keep"`, 1)},
		{"null note", strings.Replace(valid, `"Note":"keep"`, `"Note":null`, 1)},
		{"null release", strings.Replace(valid, `"Release":1`, `"Release":null`, 1)},
		{"null fields", strings.Replace(valid, `"Fields":["ALBUM"]`, `"Fields":null`, 1)},
		{"null field entry", strings.Replace(valid, `"Fields":["ALBUM"]`, `"Fields":[null]`, 1)},
		{"null time", strings.Replace(valid, `"At":"2025-01-01T00:00:00Z"`, `"At":null`, 1)},
		{"mixed case unknown", strings.Replace(valid, `"Note":"keep"`, `"nOtE":"keep","Future":"preserve"`, 1)},
	}
	locations := []struct {
		name, before, after string
	}{
		{"root correction", `"Correction":`, ``},
		{"root chinese history", `"ChineseAlbumHistory":[{"PriorCorrection":`, `}]`},
		{"linked chinese history", `"lInKpRiOr":{"rEvIeW":{"cHiNeSeAlBuMhIsToRy":[{"pRiOrCoRrEcTiOn":`, `}]}}`},
	}
	for _, location := range locations {
		for _, tc := range cases {
			for _, marked := range []bool{false, true} {
				name := fmt.Sprintf("%s/%s/other-marker-%t", location.name, tc.name, marked)
				t.Run(name, func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					raw := `{"ID":1,"Source":"synthetic.flac","State":"review",` + location.before + tc.record + location.after
					if marked {
						raw += `,"DateCorrectionHistory":[]`
					}
					raw += `}`
					if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", "synthetic.flac", raw); err != nil {
						t.Fatal(err)
					}
					j, err := s.get(1)
					if err != nil {
						t.Fatal(err)
					}
					j.Message = "Unrelated update"
					err = s.save(&j)
					if !errors.Is(err, ErrEditionUnsupported) {
						t.Errorf("expected unsupported evidence refusal, got %v", err)
					}
					if got := recoveryBody(t, s, 1); got != raw {
						t.Error("save changed stored evidence bytes")
					}
				})
			}
		}
		for _, large := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/valid/oversized-%t", location.name, large), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				raw := `{"ID":1,"Source":"synthetic.flac","State":"review",` + location.before + valid + location.after
				if large {
					raw += `,"DraftNote":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"`
				}
				raw += `}`
				if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", "synthetic.flac", raw); err != nil {
					t.Fatal(err)
				}
				j, err := s.get(1)
				if err != nil {
					t.Fatal(err)
				}
				j.Message = "Unrelated update"
				err = s.save(&j)
				if large {
					if !errors.Is(err, ErrEditionRecipientCapacity) || recoveryBody(t, s, 1) != raw {
						t.Fatalf("expected unchanged oversized evidence, got %v", err)
					}
				} else if err != nil {
					t.Fatalf("valid correction refused: %v", err)
				}
			})
		}
	}
}

func TestLegacyCorrectionEvidenceHiddenDuplicate(t *testing.T) {
	const correction = `{"Release":1,"Fields":["ALBUM"],"Note":"preserve","At":"2025-01-01T00:00:00Z"}`
	for _, tc := range []struct{ name, fields string }{
		{"root correction", `"Correction":` + correction + `,"correction":null`},
		{"root chinese history", `"ChineseAlbumHistory":[{"PriorCorrection":` + correction + `}],"chinesealbumhistory":null`},
		{"linked review", `"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":` + correction + `}]},"review":{}}`},
		{"linked prior", `"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":` + correction + `}]}},"linkprior":null`},
	} {
		for _, large := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/oversized-%t", tc.name, large), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				raw := `{"ID":1,"Source":"synthetic.flac",` + tc.fields
				if large {
					raw += `,"DraftNote":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"`
				}
				raw += `}`
				if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", "synthetic.flac", raw); err != nil {
					t.Fatal(err)
				}
				j, err := s.get(1)
				if err != nil {
					t.Fatal(err)
				}
				err = s.save(&j)
				want := ErrEditionUnsupported
				if large {
					want = ErrEditionRecipientCapacity
				}
				if !errors.Is(err, want) || recoveryBody(t, s, 1) != raw {
					t.Fatalf("expected unchanged evidence and %v, got %v", want, err)
				}
			})
		}
	}
}

func TestLegacyChineseHistoryWithoutPriorCorrection(t *testing.T) {
	for _, fields := range []string{
		`"ChineseAlbumHistory":[{"PriorCorrection":null}]`,
		`"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":null}]}}`,
	} {
		t.Run(fields, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			raw := `{"ID":1,"Source":"synthetic.flac",` + fields + `}`
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", "synthetic.flac", raw); err != nil {
				t.Fatal(err)
			}
			j, err := s.get(1)
			if err != nil {
				t.Fatal(err)
			}
			j.Message = "Unrelated update"
			if err := s.save(&j); err != nil {
				t.Fatalf("valid null prior correction refused: %v", err)
			}
		})
	}
}

// Recreating a job with identical bytes does not give a preview authority over
// the new lifetime, even when it happens just before the writer lock.
func TestReleaseCorrectionRejectsIdenticalJobReplacement(t *testing.T) {
	s, _ := testStore(t)
	defer func() { s.Close() }()
	_, target := linkPair(t, s)
	tags := map[string][]string{"ALBUM": {"Changed album"}, "ALBUMARTIST": {"Artist"}}
	n := preview(t, s, tags)
	body := recoveryBody(t, s, target.ID)
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	wrote := false
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		_, err := other.Exec("INSERT OR REPLACE INTO jobs(id,source,body) VALUES(?,?,?)", target.ID, target.Source, body)
		wrote = err == nil
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	originalDB := s.db
	defer originalDB.Close()
	s.db = wrapped
	err = s.ApplyCorrection(1, n, tags, "New evidence")
	if !wrote || err == nil {
		t.Fatalf("identical replacement accepted: wrote=%t, error=%v", wrote, err)
	}
	if got := recoveryBody(t, s, target.ID); got != body {
		t.Fatal("replacement was overwritten")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM release_previews WHERE id=?", n).Scan(&count); err != nil || count != 1 {
		t.Fatalf("preview consumed: %d %v", count, err)
	}
}
