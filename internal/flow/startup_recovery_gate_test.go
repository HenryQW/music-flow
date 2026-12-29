package flow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartupRecoveryGate(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "complete"
		if fail {
			name = "failed"
		}
		t.Run(name, func(t *testing.T) {
			old, _ := testStore(t)
			source(t, old, "flac")
			if _, err := old.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			var before string
			if err := old.db.QueryRow("SELECT body FROM jobs LIMIT 1").Scan(&before); err != nil {
				t.Fatal(err)
			}
			base := filepath.Dir(old.OutputPath)
			old.Close()
			entered, release := make(chan struct{}), make(chan struct{})
			s, err := openStore(filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output"), true, func() error {
				close(entered)
				<-release
				if fail {
					return errors.New("synthetic startup validation failure")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("validation did not start")
			}
			if s.StartupValidationError() == nil {
				t.Fatal("pending validation was admitted")
			}
			if _, err := s.Scan(t.Context()); err == nil {
				t.Fatal("scan admitted during startup validation")
			}
			if ran, err := s.ProcessOne(context.Background()); ran || err == nil {
				t.Fatalf("worker admitted: %v %v", ran, err)
			}
			if _, err := s.ScanRecovery(); err != nil {
				t.Fatalf("recovery blocked: %v", err)
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM jobs LIMIT 1").Scan(&after); err != nil || before != after {
				t.Fatalf("job changed before validation: %v", err)
			}
			close(release)
			select {
			case <-s.startupDone:
			case <-time.After(5 * time.Second):
				t.Fatal("validation did not finish")
			}
			err = s.StartupValidationError()
			if fail {
				if err == nil || !strings.Contains(err.Error(), "synthetic startup validation failure") {
					t.Fatalf("failure lost: %v", err)
				}
				if _, err := s.Scan(t.Context()); err == nil {
					t.Fatal("scan admitted after failed validation")
				}
				if ran, err := s.ProcessOne(context.Background()); ran || err == nil {
					t.Fatalf("worker admitted after failed validation: %v %v", ran, err)
				}
				if err := s.db.QueryRow("SELECT body FROM jobs LIMIT 1").Scan(&after); err != nil || before != after {
					t.Fatalf("job changed after failed validation: %v", err)
				}
			} else if err != nil {
				t.Fatalf("valid startup refused: %v", err)
			}
		})
	}
}

func TestStartupRecoveryAvailableWhenStagingInvalid(t *testing.T) {
	s, _ := testStore(t)
	base := filepath.Dir(s.OutputPath)
	s.Close()
	staging := filepath.Join(base, "output", ".staging")
	if err := os.Remove(staging); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging, []byte("synthetic unexpected entry"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenForRecovery(filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output"))
	if err != nil {
		t.Fatalf("recovery startup refused: %v", err)
	}
	defer s.Close()
	select {
	case <-s.startupDone:
	case <-time.After(5 * time.Second):
		t.Fatal("validation did not finish")
	}
	if s.StartupValidationError() == nil {
		t.Fatal("invalid staging accepted")
	}
	if _, err := s.ScanRecovery(); err != nil {
		t.Fatalf("recovery unavailable: %v", err)
	}
	if _, err := s.Scan(t.Context()); err == nil {
		t.Fatal("scan admitted after staging validation failed")
	}
	if got, err := os.ReadFile(staging); err != nil || string(got) != "synthetic unexpected entry" {
		t.Fatalf("unexpected staging changed: %q %v", got, err)
	}
}

func TestStartupRecoveryKeepsMismatchedHeldJob(t *testing.T) {
	s, _ := testStore(t)
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, strings.Repeat("a", 64), "synthetic hold"); err != nil {
		t.Fatal(err)
	}
	body := recoveryBody(t, s, j.ID)
	base := filepath.Dir(s.OutputPath)
	s.Close()
	s, err := OpenForRecovery(filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-s.startupDone:
	case <-time.After(5 * time.Second):
		t.Fatal("validation did not finish")
	}
	if err := s.StartupValidationError(); err != nil {
		t.Fatalf("a changed held job stopped startup: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, body, strings.Repeat("a", 64), "synthetic hold")
}
