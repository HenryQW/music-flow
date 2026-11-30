package flow

import (
	"encoding/json"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// Measure initial candidate construction and transaction guards, not isolated
// hash helpers. A second independently reviewed position must not allocate
// another encoded copy of the large shared edition record in either path.
func TestInitialClassicalSharedAuthorityCost(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, b, _ := initialMappedPair(t, s)
	p, err := s.composerRecord(a.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	attributes := make([]string, 750)
	for i := range attributes {
		attributes[i] = strings.Repeat("synthetic qualifier ", 50)
	}
	p.Layout.Positions = map[int]PositionRelationshipRecord{0: {Number: 1, Observation: &PositionRelationshipObservation{
		At: p.AcceptedAt, Evidence: RelationshipEvidence{Identity: a.DraftTitle.Evidence, Roles: []RoleEvidence{{
			Key: "CONDUCTOR", Status: "unsupported", Reason: "Retained qualified observation, not selected",
			Relations: []MBRelation{{Type: "conductor", TypeID: conductorRelation, Direction: "backward", TargetType: "artist", Attributes: attributes, Artist: &struct{ ID, Name string }{mbOther, "Synthetic conductor"}}},
		}}},
	}}}
	raw, err := json.Marshal(p)
	if err != nil || len(raw) < 700000 || len(raw) > maxComposerBytes {
		t.Fatal("large authority fixture", len(raw), err)
	}
	if _, err = s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", string(raw), a.Release.ID); err != nil {
		t.Fatal(err)
	}
	// Re-review both jobs against this exact synthetic authority.
	a, b = saveMapping(t, s, a), saveMapping(t, s, b)
	a, b = prepareInitial(t, s, a, initialInput(a)), prepareInitial(t, s, b, initialInput(b))
	measure := func(run func() error) int64 {
		t.Helper()
		// Keep JSON encoder buffers warm on one processor. A collection or
		// processor switch between samples can charge only one case for a
		// fresh edition-sized buffer. Limit the window to three operations.
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
		runtime.GC()
		defer debug.SetGCPercent(debug.SetGCPercent(-1))
		if err := run(); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		const samples = 3
		for range samples {
			if err := run(); err != nil {
				t.Fatal(err)
			}
		}
		runtime.ReadMemStats(&after)
		return int64((after.TotalAlloc - before.TotalAlloc) / samples)
	}
	candidateBytes := func(selected ...Job) int64 {
		s.mu.Lock()
		defer s.mu.Unlock()
		jobs, err := s.initialJobs()
		if err != nil {
			t.Fatal(err)
		}
		seen := revisions(selected...)
		composers, err := s.initialComposers(jobs, seen)
		if err != nil {
			t.Fatal(err)
		}
		return measure(func() error { _, err := s.initialCandidates(jobs, seen, composers); return err })
	}
	oneCandidate, twoCandidate := candidateBytes(a), candidateBytes(a, b)
	if _, err = s.PreviewInitial(revisions(a, b)); err != nil {
		t.Fatal(err)
	}
	page, err := s.Initial()
	if err != nil || page.Problem != "" {
		t.Fatal(err, page.Problem)
	}
	approved := initialApprovals(page.Preview.Members, page.Preview.Number)
	guard := func(jobs ...*Job) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		return guardClassicalSave(tx, jobs...)
	}
	oneSave := measure(func() error { return guard(approved[0]) })
	twoSave := measure(func() error { return guard(approved...) })
	t.Logf("authority=%d bytes; candidate allocations one=%d two=%d; transaction-guard allocations one=%d two=%d bytes/op", len(raw), oneCandidate, twoCandidate, oneSave, twoSave)
	// Job snapshots and per-track checks are small here. Half an authority
	// leaves ample headroom but rejects even one extra full-record encoding.
	for name, growth := range map[string]int64{"candidates": twoCandidate - oneCandidate, "transaction guard": twoSave - oneSave} {
		if growth >= int64(len(raw)/2) {
			t.Fatalf("%s repeated full-edition work for a second track: %d added bytes", name, growth)
		}
	}
	before := initialRawState(t, s)
	mapping := *approved[1].Classical
	mapping.MappingConsent = time.Time{}
	bad := *approved[1]
	bad.Classical = &mapping
	if err = guard(approved[0], &bad); err == nil {
		t.Fatal("second track inherited the first track's consent")
	}
	// Full-edition validation must still cover the unselected third position.
	position := p.Positions[2]
	position.Material = ""
	p.Positions[2] = position
	raw, _ = json.Marshal(p)
	if _, err = s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", string(raw), a.Release.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PreviewInitial(revisions(a, b)); err == nil || !strings.Contains(err.Error(), "position 3") {
		t.Fatal("unselected edition position escaped validation", err)
	}
	if err = guard(approved...); err == nil || !strings.Contains(err.Error(), "position 3") {
		t.Fatal("transaction reused authority from an earlier request", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("failed checks changed jobs, History or preview")
	}
}
