package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// A real peer journal inserted after identifier checking must still stop the
// final guard and keep the existing journal and staged files for recovery.
func TestFinalPublicationGuardKeepsConflictingJournal(t *testing.T) {
	s, _, first := retryFixture(t, false)
	defer s.Close()
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	entered, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	inspectStaged = func(path string) (Metadata, error) { m, e := inspect(path); close(entered); <-gate; return m, e }
	done := make(chan error, 1)
	go func() { _, e := s.ProcessOne(t.Context()); done <- e }()
	stopped := false
	defer func() {
		release()
		if !stopped {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("worker did not stop")
			}
		}
	}()
	select {
	case <-entered:
	case e := <-done:
		stopped = true
		t.Fatalf("worker stopped before final guard: %v", e)
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not reach identifier check")
	}
	peer := first
	peer.ID = 0
	peer.Source = "other.m4a"
	peer.State = "held"
	s.mu.Lock()
	err := s.save(&peer)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var peerBefore string
	if err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", peer.ID).Scan(&peerBefore); err != nil {
		t.Fatal(err)
	}
	files, err := stageSnapshot(s.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err = <-done:
		stopped = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not stop after conflict")
	}
	got, err := s.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	var peerAfter string
	if err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", peer.ID).Scan(&peerAfter); err != nil {
		t.Fatal(err)
	}
	after, err := stageSnapshot(s.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	for path := range files {
		if !strings.HasPrefix(path, first.Pending.Directory+string(filepath.Separator)) {
			delete(files, path)
		}
	}
	for path := range after {
		if !strings.HasPrefix(path, first.Pending.Directory+string(filepath.Separator)) {
			delete(after, path)
		}
	}
	if got.State != "held" || !strings.Contains(got.Message, "interrupted publication journal") || !reflect.DeepEqual(got.Pending, first.Pending) || peerBefore != peerAfter || !reflect.DeepEqual(files, after) {
		t.Fatalf("final conflict did not preserve journals and stage: state=%s pendingSame=%v peerSame=%v before=%v after=%v", got.State, reflect.DeepEqual(got.Pending, first.Pending), peerBefore == peerAfter, files, after)
	}
	if _, err = os.Stat(filepath.Join(s.OutputPath, "library", "track.m4a")); !os.IsNotExist(err) {
		t.Fatalf("conflicting publication changed output: %v", err)
	}
}
