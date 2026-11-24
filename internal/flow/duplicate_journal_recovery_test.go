package flow

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDuplicateJournalSurvivesRestartAndReservation(t *testing.T) {
	for _, state := range []string{"active", "queued"} {
		t.Run(state, func(t *testing.T) {
			s, _ := testStore(t)
			j := Job{Source: "sample.flac", State: state, Pending: &Journal{Directory: ".staging/saved"}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			raw = raw[:len(raw)-1] + `,"Pending":null}`
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if state == "queued" {
				if _, err := s.ProcessOne(context.Background()); err != nil {
					t.Fatalf("reservation stopped service: %v", err)
				}
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("reservation changed ambiguous journal")
				}
			}
			data := filepath.Join(filepath.Dir(s.InputPath), "data")
			input, output := s.InputPath, s.OutputPath
			s.Close()
			reopened, err := Open(data, input, output)
			if err != nil {
				t.Fatalf("restart stopped service: %v", err)
			}
			defer reopened.Close()
			if recoveryBody(t, reopened, j.ID) != raw {
				t.Fatal("restart changed ambiguous journal")
			}
			assertCapacityHold(t, reopened, j.ID, true)
			var displayed Job
			if err := reopened.VisitJobs(func(v Job, _ string) {
				if v.ID == j.ID {
					displayed = v
				}
			}); err != nil || !displayed.CapacityHold {
				t.Fatalf("ambiguous journal not shown as held: %+v %v", displayed, err)
			}
			other := Job{Source: "independent.flac", State: "queued"}
			if err := reopened.save(&other); err != nil {
				t.Fatal(err)
			}
			if ran, err := reopened.ProcessOne(context.Background()); !ran || err != nil {
				t.Fatalf("unrelated job blocked: %v %v", ran, err)
			}
			if recoveryBody(t, reopened, j.ID) != raw {
				t.Fatal("unrelated job changed ambiguous journal")
			}
		})
	}
}
