package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestMixedImportedCreditAndJournalDoesNotHideOtherErrors(t *testing.T) {
	for _, mutation := range []struct{ name, expression, suffix string }{
		{"identity", `json_set(body, '$.ID', 99999)`, ""},
		{"source", `json_set(body, '$.Source', 'wrong.m4a')`, ""},
		{"profile", `json_set(body, '$.Profile', 99999)`, ""},
		{"other-field", `json_set(body, '$.Attempt', 'bad')`, ""},
		{"source-alias", `body`, `,"ſource":"other.m4a"}`},
		{"unknown-root", `body`, `,"FutureField":true}`},
	} {
		for _, held := range []bool{false, true} {
			name := mutation.name
			if held {
				name += "/held"
			}
			t.Run(name, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
				raw := recoveryBody(t, s, j.ID)
				original := raw
				raw = strings.Replace(raw, `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`, `"OriginalEvidence":null`, 1)
				raw = strings.Replace(raw, `"Pending":null`, `"Pending":{"FutureField":true}`, 1)
				if raw == original || !strings.Contains(raw, `"OriginalEvidence":null`) || !strings.Contains(raw, `"FutureField":true`) {
					t.Fatal("mixed evidence fixture was not installed")
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=`+mutation.expression+` WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
				raw = recoveryBody(t, s, j.ID)
				if mutation.suffix != "" {
					raw = raw[:len(raw)-1] + mutation.suffix
					if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
						t.Fatal(err)
					}
				}
				files := recoveryFiles(t, s)
				if held {
					if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(?, ?)`, j.ID, editionBodyDigest(raw)); err != nil {
						t.Fatal(err)
					}
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err == nil {
					t.Errorf("mixed evidence concealed another error: ran=%v err=%v", ran, err)
				}
				if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) || s.checkOtherPublications(0) == nil {
					t.Fatal("mixed evidence changed or allowed publication")
				}
			})
		}
	}
}

func TestMixedImportedCreditAndJournalKeepsExactHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`, `"OriginalEvidence":null`, 1)
	raw = strings.Replace(raw, `"Pending":null`, `"Pending":{"FutureField":true}`, 1)
	if !strings.Contains(raw, `"OriginalEvidence":null`) || !strings.Contains(raw, `"FutureField":true`) {
		t.Fatal("mixed evidence fixture was not installed")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("mixed evidence was not safely held: %v %v", ran, err)
	}
	var hash string
	if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
		t.Fatalf("hold does not match original bytes: %q %v", hash, err)
	}
	if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) || s.checkOtherPublications(0) == nil {
		t.Fatal("mixed evidence changed or allowed publication")
	}
}

func TestHeldAmbiguousJournalDoesNotHideOtherErrors(t *testing.T) {
	for _, mutation := range []struct{ name, expression, suffix string }{
		{"identity", `json_set(body, '$.ID', 99999)`, ""},
		{"source", `json_set(body, '$.Source', 'wrong.m4a')`, ""},
		{"profile", `json_set(body, '$.Profile', 99999)`, ""},
		{"other-field", `json_set(body, '$.Attempt', 'bad')`, ""},
		{"source-alias", `body`, `,"ſource":"other.m4a"}`},
		{"unknown-root", `body`, `,"FutureField":true}`},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(`+mutation.expression+`, '$.State', 'held') WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			raw = strings.Replace(raw, `"Pending":{`, `"Pending":{"FutureEvidence":true,`, 1)
			if !strings.Contains(raw, `"FutureEvidence":true`) {
				t.Fatal("journal fixture was not installed")
			}
			raw = raw[:len(raw)-1] + `,"pending":null` + strings.TrimSuffix(mutation.suffix, "}") + `}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			files := recoveryFiles(t, s)
			if ran, err := s.ProcessOne(t.Context()); ran || err == nil {
				t.Errorf("ambiguous journal concealed another error: ran=%v err=%v", ran, err)
			}
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) || s.checkOtherPublications(0) == nil {
				t.Fatal("ambiguous evidence changed or allowed publication")
			}
		})
	}
}

func TestHeldIncompleteDuplicateJournalKeepsPublicationBlock(t *testing.T) {
	s, reopen, j := retryFixture(t, true)
	defer func() { s.Close() }()
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(json_remove(body, '$.Pending.New[0].Stage'), '$.State', 'held') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	raw = raw[:len(raw)-1] + `,"pending":null}`
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "independent.m4a"}
	other.queue()
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("independent work could not reach review: %v %v", ran, err)
	}
	got, err := s.Get(other.ID)
	if err != nil || got.State != "review" {
		t.Fatalf("independent work did not reach review: %s %v", got.State, err)
	}
	var hash string
	if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
		t.Fatalf("hold does not match original bytes: %q %v", hash, err)
	}
	if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) || s.checkOtherPublications(other.ID) == nil {
		t.Fatal("ambiguous journal changed or allowed publication")
	}
}
