package flow

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPendingMixedEvidenceRejectsUnrelatedErrors(t *testing.T) {
	const collection = `{"Source":"synthetic","SourceHash":"hash","Number":1,"Store":"CN","ID":1,"At":"2025-01-01T00:00:00Z","Fresh":true,"Status":"empty","Failure":"","Listed":0,"Reported":0,"Plan":[{"Store":"CN","Status":"empty","Future":"preserve"},{"Store":"HK","Status":"empty"},{"Store":"TW","Status":"empty"}]}`
	for _, tc := range []struct {
		name, evidence, extra, suffix string
		wantHold                      bool
	}{
		{"genre", `"PublishedChineseGenrePreview":{"At":"bad"}`, "", "", true},
		{"duplicate-journal-genre", `"PublishedChineseGenrePreview":{"At":"bad"}`, "", `,"pending":null`, true},
		{"collection", `"Lookup":{"Collection":` + collection + `}`, "", "", true},
		{"genre-identity", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"ID":99999`, "", false},
		{"genre-source", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"Source":"wrong.flac"`, "", false},
		{"genre-profile", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"Profile":99999`, "", false},
		{"genre-state", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"State":"unknown"`, "", false},
		{"genre-unrelated", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"Message":42`, "", false},
		{"duplicate-journal-unrelated", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"Message":42`, `,"pending":null`, false},
		{"duplicate-journal-identity-alias", `"PublishedChineseGenrePreview":{"At":"bad"}`, "", `,"pending":null,"source":"wrong.flac"`, false},
		{"duplicate-journal-unknown", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"UnknownFuture":42`, `,"pending":null`, false},
		{"genre-unrelated-time", `"PublishedChineseGenrePreview":{"At":"bad"}`, `,"Lookup":{"At":"bad"}`, "", false},
		{"collection-unrelated", `"Lookup":{"Collection":` + collection + `}`, `,"Message":42`, "", false},
		{"collection-parent", `"Lookup":{"Collection":` + strings.Replace(collection, `"Fresh":true`, `"Fresh":"bad"`, 1) + `}`, "", "", false},
		{"collection-parent-time", `"Lookup":{"Collection":` + strings.Replace(collection, `2025-01-01T00:00:00Z`, `bad`, 1) + `}`, "", "", false},
		{"collection-parent-unknown", `"Lookup":{"Collection":` + strings.Replace(collection, `"Fresh":true`, `"Fresh":true,"Future":1`, 1) + `}`, "", "", false},
		{"collection-parent-alias", `"Lookup":{"Collection":` + strings.Replace(collection, `"Fresh":true`, `"Fresh":true,"fresh":false`, 1) + `}`, "", "", false},
		{"duplicate-journal-alone", `"DraftNote":"synthetic"`, "", `,"pending":null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			// Remove fields before injecting them so only the intended alias is duplicated.
			var raw string
			if err := s.db.QueryRow(`SELECT json_remove(body, '$.Pending', '$.Lookup', '$.PublishedChineseGenrePreview', '$.DraftNote'`+func() string {
				if strings.Contains(tc.extra, `"ID"`) {
					return `, '$.ID'`
				}
				if strings.Contains(tc.extra, `"Source"`) {
					return `, '$.Source'`
				}
				if strings.Contains(tc.extra, `"Profile"`) {
					return `, '$.Profile'`
				}
				if strings.Contains(tc.extra, `"State"`) {
					return `, '$.State'`
				}
				if strings.Contains(tc.extra, `"Message"`) {
					return `, '$.Message'`
				}
				return ""
			}()+`) FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Directory":".staging/synthetic"},` + tc.evidence + tc.extra + tc.suffix + `}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			_, err := checkRawPendingJournal(s.db, j.ID, raw)
			if tc.wantHold && !errors.Is(err, errUnsupportedPendingJournal) || !tc.wantHold && (err == nil || errors.Is(err, errUnsupportedPendingJournal)) {
				t.Fatalf("unexpected diagnostic: %v", err)
			}
			if recoveryBody(t, s, j.ID) != raw || s.checkOtherPublications(0) == nil {
				t.Fatal("diagnostic changed evidence or allowed publication")
			}
		})
	}
}

func TestPendingMixedGenreHistoryStartup(t *testing.T) {
	const correction = `{"Before":null,"Values":["synthetic"],"Source":"manual","SourceHash":"hash","Note":"note","At":"2025-01-01T00:00:00Z"}`
	for _, tc := range []struct {
		name, prior, field, suffix string
		linked, reject             bool
	}{
		{"valid-correction", correction, `"manual"`, "", false, false},
		{"invalid-correction", strings.Replace(correction, `["synthetic"]`, `42`, 1), `"manual"`, "", false, true},
		{"invalid-later-correction", strings.Replace(correction, `["synthetic"]`, `42`, 1), `"manual"`, "", false, true},
		{"preheld-invalid-correction", strings.Replace(correction, `["synthetic"]`, `42`, 1), `"manual"`, "", false, true},
		{"invalid-correction-and-genre", strings.TrimSuffix(strings.Replace(correction, `["synthetic"]`, `42`, 1), "}") + `,"GenreConversion":{"At":"bad"}}`, `"manual"`, "", false, true},
		{"linked-invalid-correction", strings.Replace(correction, `["synthetic"]`, `42`, 1), `"manual"`, "", true, true},
		{"linked-valid-correction", correction, `"manual"`, "", true, false},
		{"duplicate-journal-invalid-correction", strings.Replace(correction, `["synthetic"]`, `42`, 1), `"manual"`, `,"pending":null`, false, true},
		{"duplicate-journal-valid-correction", correction, `"manual"`, `,"pending":null`, false, false},
		{"invalid-field-source", correction, `42`, "", false, true},
		{"null-field-source", correction, `null`, "", false, true},
		{"null-accepted-at", correction, `"manual"`, "", false, true},
		{"invalid-nested-genre", strings.TrimSuffix(correction, "}") + `,"GenreConversion":{"At":"bad"}}`, `"manual"`, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			root := filepath.Dir(s.InputPath)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := s.db.QueryRow(`SELECT json_remove(body, '$.Pending', '$.PublishedChineseGenreHistory', '$.LinkPrior') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			history := `[{"Preview":{"At":"bad"},"PriorCorrection":` + tc.prior + `,"PriorFieldSource":` + tc.field + `,"AcceptedAt":"2025-01-01T00:00:00Z"}]`
			if tc.name == "invalid-later-correction" {
				history = `[{"Preview":{"At":"bad"}},{"Preview":{},"PriorCorrection":` + tc.prior + `}]`
			}
			if tc.name == "null-accepted-at" {
				history = strings.Replace(history, `"AcceptedAt":"2025-01-01T00:00:00Z"`, `"AcceptedAt":null`, 1)
			}
			entry := `"PublishedChineseGenreHistory":` + history
			if tc.linked {
				entry = `"LinkPrior":{"Review":{` + entry + `}}`
			}
			raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Directory":".staging/synthetic"},` + entry + tc.suffix + `}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.name, "preheld-") {
				if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(?, ?)`, j.ID, editionBodyDigest(raw)); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			open := func() (*Store, error) {
				return Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			}
			s, err := open()
			if tc.reject {
				if err == nil {
					s.Close()
					t.Fatal("startup hid unrelated correction evidence")
				}
				db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var saved string
				var hash sql.NullString
				if err := db.QueryRow(`SELECT body, (SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id=?`, j.ID).Scan(&saved, &hash); err != nil || saved != raw {
					t.Fatalf("rejected startup changed body: %v", err)
				}
				if hash.Valid != strings.HasPrefix(tc.name, "preheld-") || hash.Valid && hash.String != editionBodyDigest(raw) {
					t.Fatalf("rejected startup changed hold: %v", hash)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for restart := 0; restart < 2; restart++ {
				var hash string
				if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
					t.Fatalf("wrong hold digest %q: %v", hash, err)
				}
				if recoveryBody(t, s, j.ID) != raw || s.checkOtherPublications(0) == nil {
					t.Fatal("startup changed evidence or allowed publication")
				}
				s.Close()
				if restart == 0 {
					s, err = open()
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestPendingMalformedRootStartup(t *testing.T) {
	s, _ := testStore(t)
	root := filepath.Dir(s.InputPath)
	j := Job{Source: "synthetic.flac", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	const raw = `[1,2]`
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("startup panicked on non-object job: %v", p)
		}
	}()
	s, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err == nil {
		s.Close()
		t.Fatal("startup accepted a non-object job")
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var saved string
	if err := db.QueryRow(`SELECT body FROM jobs WHERE id=?`, j.ID).Scan(&saved); err != nil || saved != raw {
		t.Fatalf("startup changed non-object job: %v", err)
	}
}

func TestPendingGenreHistoryShapeStartup(t *testing.T) {
	for _, tc := range []struct {
		name, history, extra string
		linked, reject       bool
	}{
		{"number", `42`, "", false, false},
		{"duplicate-journal-number", `42`, `,"pending":null`, false, false},
		{"linked-number", `42`, "", true, false},
		{"null", `null`, "", false, false},
		{"string", `"future"`, "", false, false},
		{"boolean", `true`, "", false, false},
		{"scalar-unrelated", `42`, `,"Message":42`, false, true},
		{"scalar-imported-credit-alias", `42`, `,"FirstChineseAlbumArtist":{"Imported":{"Source":"a","source":"b"}}`, false, true},
		{"object-preview", `{"Preview":{"At":"bad"}}`, "", false, false},
		{"linked-object-preview", `{"Preview":{"At":"bad"}}`, "", true, false},
		{"scalar-entries", `[42,null,"future",true]`, "", false, false},
		{"linked-scalar-entries", `[42,null]`, "", true, false},
		{"scalar-then-invalid-correction", `[42,{"PriorCorrection":{"Values":42}}]`, "", false, true},
		{"nested-array-correction", `[[{"PriorCorrection":{"Values":42}}]]`, "", false, true},
		{"object-alias", `{"Preview":{"At":"bad"},"PriorFieldSource":"manual","priorfieldsource":"manual"}`, "", false, true},
		{"object-correction", `{"PriorCorrection":{"Values":42}}`, "", false, true},
		{"object-unknown", `{"Future":1}`, "", false, true},
		{"unknown-object-entry", `[{"Preview":{"At":"bad"},"Future":1}]`, "", false, true},
		{"hidden-correction", `[{"Preview":{"At":"bad"},"PriorCorrection":{"Values":42}}]`, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			root := filepath.Dir(s.InputPath)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := s.db.QueryRow(`SELECT json_remove(body, '$.Pending', '$.PublishedChineseGenreHistory', '$.LinkPrior', '$.Message') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			entry := `"PublishedChineseGenreHistory":` + tc.history
			if tc.linked {
				entry = `"LinkPrior":{"Review":{` + entry + `}}`
			}
			raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Directory":".staging/synthetic"},` + entry + tc.extra + `}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			open := func() (*Store, error) {
				return Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			}
			s, err := open()
			if tc.reject {
				if err == nil {
					s.Close()
					t.Fatal("startup hid unrelated evidence")
				}
				db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var saved string
				var hold sql.NullString
				if err := db.QueryRow(`SELECT body,(SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id=?`, j.ID).Scan(&saved, &hold); err != nil || saved != raw || hold.Valid {
					t.Fatalf("rejected startup changed evidence or hold: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for restart := 0; restart < 2; restart++ {
				var hash string
				if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
					t.Fatalf("wrong hold digest %q: %v", hash, err)
				}
				if recoveryBody(t, s, j.ID) != raw || s.checkOtherPublications(0) == nil {
					t.Fatal("startup changed evidence or allowed publication")
				}
				s.Close()
				if restart == 0 {
					s, err = open()
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestPendingMixedCollectionPathsStartup(t *testing.T) {
	const collection = `{"Source":"synthetic","SourceHash":"hash","Number":1,"Store":"CN","ID":1,"At":"2025-01-01T00:00:00Z","Fresh":true,"Status":"empty","Failure":"","Listed":0,"Reported":0,"Plan":[{"Store":"CN","Status":"empty","Future":"preserve"},{"Store":"HK","Status":"empty"},{"Store":"TW","Status":"empty"}]}`
	paths := []string{"Lookup", "DraftResolution", "TitleResolution", "RefreshedTitleResolution", "LinkPrior.Review.Lookup", "LinkPrior.Review.DraftResolution"}
	type collectionCase struct {
		name, attempt, extra string
		reject               bool
	}
	for _, path := range paths {
		cases := []collectionCase{
			{"unsupported-plan", collection, ``, false},
			{"plan-alias", strings.Replace(collection, `"Plan":`, `"plan":`, 1), ``, false},
			{"invalid-parent", strings.Replace(collection, `"Fresh":true`, `"Fresh":"bad"`, 1), ``, true},
			{"invalid-time", strings.Replace(collection, `2025-01-01T00:00:00Z`, `bad`, 1), ``, true},
			{"unknown-parent", strings.Replace(collection, `"Fresh":true`, `"Fresh":true,"Future":1`, 1), ``, true},
			{"duplicate-parent", strings.Replace(collection, `"Fresh":true`, `"Fresh":true,"fresh":false`, 1), ``, true},
			{"duplicate-plan", strings.Replace(collection, `"Plan":`, `"plan":[],"Plan":`, 1), ``, true},
			{"object-plan-alias", strings.Replace(collection, `[{"Store":"CN","Status":"empty","Future":"preserve"},{"Store":"HK","Status":"empty"},{"Store":"TW","Status":"empty"}]`, `{"Store":"CN","store":"HK"}`, 1), ``, true},
			{"nested-plan-alias", strings.Replace(collection, `[{"Store":"CN","Status":"empty","Future":"preserve"},{"Store":"HK","Status":"empty"},{"Store":"TW","Status":"empty"}]`, `[[{"Store":"CN","store":"HK"}]]`, 1), ``, true},
			{"unrelated-field", collection, `,"Message":42`, true},
		}
		if path == "Lookup" {
			cases = append(cases,
				collectionCase{"multiple-plans", collection, `,"TitleResolution":{"Collection":` + collection + `}`, false},
				collectionCase{"other-parent-invalid", collection, `,"TitleResolution":{"Collection":` + strings.Replace(collection, `"Fresh":true`, `"Fresh":"bad"`, 1) + `}`, true},
				collectionCase{"unknown-resolution-field", collection, `,"TitleResolution":{"Future":42}`, true},
			)
		}
		for _, tc := range cases {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				s, _ := testStore(t)
				root := filepath.Dir(s.InputPath)
				j := Job{Source: "synthetic.flac", State: "queued"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				var raw string
				if err := s.db.QueryRow(`SELECT json_remove(body, '$.Pending', '$.Lookup', '$.DraftResolution', '$.TitleResolution', '$.RefreshedTitleResolution', '$.LinkPrior', '$.Message') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				entry := `{"Collection":` + tc.attempt + `}`
				parts := strings.Split(path, ".")
				for i := len(parts) - 1; i >= 0; i-- {
					entry = `{"` + parts[i] + `":` + entry + `}`
				}
				raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Directory":".staging/synthetic"},` + entry[1:len(entry)-1] + tc.extra + `}`
				if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
					t.Fatal(err)
				}
				s.Close()
				open := func() (*Store, error) {
					return Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
				}
				s, err := open()
				if tc.reject {
					if err == nil {
						s.Close()
						t.Fatal("startup hid unrelated evidence")
					}
					db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					var saved string
					var hash sql.NullString
					if err := db.QueryRow(`SELECT body,(SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id=?`, j.ID).Scan(&saved, &hash); err != nil || saved != raw || hash.Valid {
						t.Fatalf("rejected startup changed evidence or hold: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				for restart := 0; restart < 2; restart++ {
					var hash string
					if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
						t.Fatalf("wrong hold digest %q: %v", hash, err)
					}
					if recoveryBody(t, s, j.ID) != raw || s.checkOtherPublications(0) == nil {
						t.Fatal("startup changed evidence or allowed publication")
					}
					s.Close()
					if restart == 0 {
						s, err = open()
						if err != nil {
							t.Fatal(err)
						}
					}
				}
			})
		}
	}
}

func TestPendingChangedHeldBodyKeepsDigest(t *testing.T) {
	s, _ := testStore(t)
	root := filepath.Dir(s.InputPath)
	j := Job{Source: "synthetic.flac", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT json_remove(body, '$.Pending') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Directory":".staging/synthetic"}}`
	oldDigest := editionBodyDigest(raw)
	changed := strings.Replace(raw, `"Directory":".staging/synthetic"`, `"Directory":".staging/changed"`, 1)
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, changed, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)`, j.ID, oldDigest); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatalf("a changed hold stopped startup: %v", err)
	}
	ran, err := s.ProcessOne(t.Context())
	s.Close()
	if ran || err != nil {
		t.Fatalf("a changed hold was processed or stopped the worker: ran=%v err=%v", ran, err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var saved, digest string
	if err := db.QueryRow(`SELECT body,(SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id=?`, j.ID).Scan(&saved, &digest); err != nil || saved != changed || digest != oldDigest {
		t.Fatalf("startup changed held evidence: %v", err)
	}
}

func TestPendingSupportedDuplicateRejectsAmbiguousIdentityStartup(t *testing.T) {
	for _, tc := range []struct{ name, identity string }{
		{"source-mismatch", `,"Source":"wrong.flac"`},
		{"duplicate-id", `,"ID":99999`},
		{"duplicate-source", `,"Source":"wrong.flac"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			root := filepath.Dir(s.InputPath)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := s.db.QueryRow(`SELECT json_remove(body,'$.Pending') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if tc.name == "source-mismatch" {
				raw = strings.Replace(raw, `"Source":"synthetic.flac"`, `"Source":"wrong.flac"`, 1)
			} else {
				if tc.name == "duplicate-id" {
					raw = strings.Replace(raw, `"ID":`, `"id":`, 1)
				} else {
					raw = strings.Replace(raw, `"Source":`, `"source":`, 1)
				}
				raw = `{` + strings.TrimPrefix(tc.identity, ",") + `,` + strings.TrimPrefix(raw, `{`)
			}
			raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Old":null,"New":null,"Directory":".staging/x"},"pending":null}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if err == nil {
				s.Close()
				t.Fatal("startup accepted a duplicate journal with unsafe identity")
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var saved string
			var hash sql.NullString
			if err := db.QueryRow(`SELECT body,(SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id=?`, j.ID).Scan(&saved, &hash); err != nil || saved != raw || hash.Valid {
				t.Fatalf("startup changed unsafe evidence or hold: %v", err)
			}
		})
	}
}

func TestPendingChangedHoldBeforeSupportedEarlyReturnStartup(t *testing.T) {
	for _, tc := range []struct{ name, pending string }{
		{"supported", `,"Pending":{"Old":null,"New":null,"Directory":".staging/x"}`},
		{"null", `,"Pending":null`},
		{"absent", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			root := filepath.Dir(s.InputPath)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var base string
			if err := s.db.QueryRow(`SELECT json_remove(body,'$.Pending') FROM jobs WHERE id=?`, j.ID).Scan(&base); err != nil {
				t.Fatal(err)
			}
			base = strings.TrimSuffix(base, "}")
			old := base + `,"Pending":{"Directory":".staging/x"}}`
			changed := base + tc.pending + `}`
			hash := editionBodyDigest(old)
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, changed, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)`, j.ID, hash); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if err != nil {
				t.Fatalf("a changed hold stopped startup: %v", err)
			}
			ran, err := s.ProcessOne(t.Context())
			s.Close()
			if ran || err != nil {
				t.Fatalf("a changed hold was processed or stopped the worker: ran=%v err=%v", ran, err)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var saved, savedHash string
			if err := db.QueryRow(`SELECT body,(SELECT body_hash FROM edition_capacity_holds WHERE job=jobs.id) FROM jobs WHERE id=?`, j.ID).Scan(&saved, &savedHash); err != nil || saved != changed || savedHash != hash {
				t.Fatalf("startup changed held evidence or digest: %v", err)
			}
		})
	}
}

func TestPendingSupportedUnchangedHoldStartup(t *testing.T) {
	for _, tc := range []struct{ name, pending string }{
		{"supported", `,"Pending":{"Old":null,"New":null,"Directory":".staging/x"}`},
		{"null", `,"Pending":null`},
		{"absent", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			root := filepath.Dir(s.InputPath)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := s.db.QueryRow(`SELECT json_remove(body,'$.Pending') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw = strings.TrimSuffix(raw, "}") + tc.pending + `}`
			hash := editionBodyDigest(raw)
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)`, j.ID, hash); err != nil {
				t.Fatal(err)
			}
			s.Close()
			for restart := 0; restart < 2; restart++ {
				s, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
				if err != nil {
					t.Fatal(err)
				}
				var savedHash string
				if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&savedHash); err != nil || savedHash != hash || recoveryBody(t, s, j.ID) != raw {
					s.Close()
					t.Fatalf("startup changed unchanged held evidence: %v", err)
				}
				s.Close()
			}
		})
	}
}

func TestPendingSupportedDuplicateMatchingIdentityStartup(t *testing.T) {
	s, _ := testStore(t)
	root := filepath.Dir(s.InputPath)
	j := Job{Source: "synthetic.flac", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT json_remove(body,'$.Pending') FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	raw = strings.TrimSuffix(raw, "}") + `,"Pending":{"Old":null,"New":null,"Directory":".staging/x"},"pending":null}`
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for restart := 0; restart < 2; restart++ {
		s, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
		if err != nil {
			t.Fatal(err)
		}
		var hash string
		if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) || recoveryBody(t, s, j.ID) != raw {
			s.Close()
			t.Fatalf("startup changed duplicate journal evidence: %v", err)
		}
		if s.checkOtherPublications(0) == nil {
			s.Close()
			t.Fatal("duplicate journal allowed publication")
		}
		s.Close()
	}
}
