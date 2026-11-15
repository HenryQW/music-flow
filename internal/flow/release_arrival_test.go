package flow

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func arrivalFixture(t *testing.T, s *Store) (Job, Job) {
	t.Helper()
	peer := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "peer.flac", mbReleaseID, 1)), false)
	peer.Release = &Membership{ID: 7, Note: "Synthetic exact edition"}
	if err := peer.checkPublishedAcceptedEvidence(); err != nil {
		t.Fatal("fixture lacks valid accepted identity", err)
	}
	p := peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[1]
	arrival := Job{ID: peer.ID + 1, Source: "arrival.flac", SourceHash: "arrival version", State: "review", Duration: 1,
		Proposed: Metadata{Tags: releaseTags("1/1", "2/3", "Arrival", "MUSICBRAINZ_ALBUMID", mbReleaseID, "MUSICBRAINZ_RELEASETRACKID", p.ReleaseTrack, "MUSICBRAINZ_TRACKID", p.Recording)}}
	return peer, arrival
}

func cloneArrivalPeer(t *testing.T, peer Job) Job {
	t.Helper()
	b, err := json.Marshal(peer)
	if err != nil {
		t.Fatal(err)
	}
	var out Job
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Construct independent synthetic accepted evidence, not a stale hash. Tests
// must exercise contradictory complete inventories after both validators pass.
func bindArrivalPeer(t *testing.T, j *Job) {
	t.Helper()
	a := j.AcceptedRecordingIdentity
	b := &a.Binding
	b.Source, b.SourceHash, b.SourceSeconds = j.Source, j.SourceHash, j.Duration
	p := RecordingObservation{Source: b.Source, SourceHash: b.SourceHash, ListToken: b.ListToken, Result: a.Result, Revision: a.Revision, At: b.SelectedAt, Inspection: a.Inspection}
	b.Observation = recordingIdentityObservationToken(p, b.SourceSeconds)
	if err := j.checkPublishedAcceptedEvidence(); err != nil {
		t.Fatal("invalid independent synthetic authority", err)
	}
}

func arrivalChecks(t *testing.T, a Association) []ArrivalCheck {
	t.Helper()
	out := a.ArrivalComparisons()
	if len(out) != 1 || len(out[0].Checks) != 7 {
		t.Fatalf("missing chosen arrival or rows: %+v", out)
	}
	return out[0].Checks
}

func TestReleaseArrivalAgreementsAndMismatches(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, arrival := arrivalFixture(t, s)
	for _, tc := range []struct {
		name string
		row  int
		edit func(*Job)
	}{
		{"all agree", -1, func(*Job) {}},
		{"release", 0, func(j *Job) { j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbOther} }},
		{"disc total", 1, func(j *Job) { j.Proposed.Tags["DISCNUMBER"] = []string{"1/2"} }},
		{"disc outside", 1, func(j *Job) { j.Proposed.Tags["DISCNUMBER"] = []string{"2/2"} }},
		{"track total", 2, func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"2/4"} }},
		{"track outside", 2, func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"4/4"} }},
		{"release track", 3, func(j *Job) { j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{mbOther} }},
		{"recording", 4, func(j *Job) {
			j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{"ffffffff-ffff-4fff-8fff-ffffffffffff"}
		}},
		{"length", 5, func(j *Job) { j.Duration = 4.001 }},
		{"occupied", 6, func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"1/3"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := cloneArrivalPeer(t, arrival)
			tc.edit(&j)
			checks := arrivalChecks(t, Association{Release: 7, Tracks: []Job{base, j}})
			if tc.row >= 0 {
				if checks[tc.row].Result != "conflicts" {
					t.Fatal("mismatch was not a conflict", checks[tc.row])
				}
			} else {
				for _, c := range checks {
					if c.Result != "agrees" {
						t.Fatal("valid authority did not supply agreement", c)
					}
				}
			}
		})
	}
}

func TestReleaseArrivalUnknownUntrustedValues(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer, base := arrivalFixture(t, s)
	for row, key := range []string{"MUSICBRAINZ_ALBUMID", "DISCNUMBER", "TRACKNUMBER", "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ_TRACKID"} {
		for _, reason := range []string{"missing", "invalid", "empty", "multi", "repeated-alias", "empty-alias"} {
			t.Run(key+"/"+reason, func(t *testing.T) {
				j := cloneArrivalPeer(t, base)
				switch reason {
				case "missing":
					delete(j.Proposed.Tags, key)
				case "invalid":
					j.Proposed.Tags[key] = []string{"<invalid>"}
				case "empty":
					j.Proposed.Tags[key] = []string{""}
				case "multi":
					j.Proposed.Tags[key] = append(j.Proposed.Tags[key], j.Proposed.Tags[key][0])
				case "repeated-alias":
					j.Proposed.Tags[strings.ReplaceAll(key, "_", " ")+" "] = j.Proposed.Tags[key]
				case "empty-alias":
					j.Proposed.Tags[key+" "] = nil
				}
				if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, j}})[row]; c.Result != "unknown" {
					t.Fatal("untrusted input reported known result", c)
				}
			})
		}
	}
	for row, key := range []string{"DISCNUMBER", "TRACKNUMBER"} {
		j := cloneArrivalPeer(t, base)
		j.Proposed.Tags[key] = []string{strings.Split(j.Proposed.Value(key), "/")[0]}
		if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, j}})[row+1]; c.Result != "unknown" {
			t.Fatal("missing total reported agreement", c)
		}
	}
	for _, seconds := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		j := cloneArrivalPeer(t, base)
		j.Duration = seconds
		if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, j}})[5]; c.Result != "unknown" {
			t.Fatal("invalid duration reported agreement", seconds, c)
		}
	}
}

func TestReleaseArrivalDurationBoundaryAndMissingCatalogLength(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, arrival := arrivalFixture(t, s)
	for _, tc := range []struct {
		seconds float64
		want    string
	}{{4, "agrees"}, {4.001, "conflicts"}, {4.0000001, "conflicts"}} {
		j := arrival
		j.Duration = tc.seconds
		if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{base, j}})[5]; c.Result != tc.want {
			t.Fatal("inclusive millisecond boundary", tc, c)
		}
	}
	peer := cloneArrivalPeer(t, base)
	p := peer.AcceptedRecordingIdentity.Inspection.Preview
	p.Millis[p.Layout.Positions[1].ReleaseTrack] = 10000
	bindArrivalPeer(t, &peer)
	for _, tc := range []struct {
		seconds float64
		want    string
	}{{7, "agrees"}, {6.999, "conflicts"}, {6.9999999, "conflicts"}} {
		j := arrival
		j.Duration = tc.seconds
		if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, j}})[5]; c.Result != tc.want {
			t.Fatal("lower inclusive millisecond boundary", tc, c)
		}
	}
	for _, length := range []int64{0, -1} {
		peer := cloneArrivalPeer(t, base)
		p := peer.AcceptedRecordingIdentity.Inspection.Preview
		p.Millis[p.Layout.Positions[1].ReleaseTrack] = length
		bindArrivalPeer(t, &peer)
		if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, arrival}})[5]; c.Result != "unknown" {
			t.Fatal("empty/invalid catalogue length reported agreement", c)
		}
	}
}

func TestReleaseArrivalAuthorityBoundaries(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, arrival := arrivalFixture(t, s)
	for _, reason := range []string{"new-release", "unapproved", "missing-identity", "incomplete", "consent", "approval-conflict", "binding", "linked", "changed-source", "reapproved-upgrade", "duration", "nonmember", "wrong-release", "replaced", "replaced-by", "multi-position"} {
		t.Run(reason, func(t *testing.T) {
			peer := cloneArrivalPeer(t, base)
			release := int64(7)
			switch reason {
			case "new-release":
				release, peer.Release = 0, nil
			case "unapproved":
				peer.Approved = nil
			case "missing-identity":
				peer.AcceptedRecordingIdentity = nil
			case "incomplete":
				peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions = peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[:1]
			case "consent":
				peer.AcceptedRecordingIdentity.EditionAt = time.Time{}
			case "approval-conflict":
				peer.Approved.Tags["TRACKNUMBER"] = []string{"2/3"}
			case "binding":
				peer.AcceptedRecordingIdentity.Binding.Observation = strings.Repeat("0", 64)
			case "linked":
				peer.Source, peer.Replaces = "new-link.flac", 123
			case "changed-source":
				peer.SourceHash = "changed bytes"
			case "reapproved-upgrade":
				peer.SourceHash, peer.ApprovedSourceHash = "changed bytes", "changed bytes"
			case "duration":
				peer.Duration = 1.001
			case "nonmember":
				peer.Release = nil
			case "wrong-release":
				peer.Release.ID = 8
			case "replaced":
				peer.State = "replaced"
			case "replaced-by":
				peer.ReplacedBy = 123
			case "multi-position":
				peer.Approved.Tags["TRACKNUMBER"] = []string{"1/3", "1/3"}
			}
			for _, c := range arrivalChecks(t, Association{Release: release, Tracks: []Job{peer, arrival}}) {
				if c.Result != "unknown" {
					t.Fatal("ineligible authority supplied a result", reason, c)
				}
			}
		})
	}
}

func TestReleaseArrivalContradictoryValidPeers(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, arrival := arrivalFixture(t, s)
	for _, reason := range []string{"release", "position", "recording", "title", "length", "missing-length", "track-total", "media-total"} {
		t.Run(reason, func(t *testing.T) {
			peer := cloneArrivalPeer(t, base)
			peer.ID, peer.Source = 44, "other-peer.flac"
			a := peer.AcceptedRecordingIdentity
			p := a.Inspection.Preview
			switch reason {
			case "release":
				a.Binding.Release, a.Inspection.Release, p.Layout.Release = mbOther, mbOther, mbOther
			case "position":
				p.Layout.Positions[2].ReleaseTrack = mbOther
			case "recording":
				p.Layout.Positions[2].Recording = mbOther
			case "title":
				p.Layout.Positions[2].Title = "Different saved title"
			case "length":
				p.Millis[p.Layout.Positions[2].ReleaseTrack] = 1001
			case "missing-length":
				delete(p.Millis, p.Layout.Positions[2].ReleaseTrack)
			case "track-total":
				for i := range p.Layout.Positions {
					p.Layout.Positions[i].Tracks = 4
				}
				p.Layout.Positions = append(p.Layout.Positions, LayoutPosition{Disc: 1, Track: 4, Tracks: 4, ReleaseTrack: mbOther, Recording: mbOther, Title: "Fourth position"})
				a.Binding.Tracks = 4
				peer.Approved.Tags["TRACKNUMBER"] = []string{"1/4"}
			case "media-total":
				p.Layout.Media, a.Binding.Media = 2, 2
				p.Layout.Positions = append(p.Layout.Positions, LayoutPosition{Disc: 2, Track: 1, Tracks: 1, ReleaseTrack: mbOther, Recording: mbOther, Title: "Second medium"})
				peer.Approved.Tags["DISCNUMBER"] = []string{"1/2"}
			}
			bindArrivalPeer(t, &peer)
			for _, tracks := range [][]Job{{base, peer, arrival}, {peer, base, arrival}} {
				comparison := Association{Release: 7, Tracks: tracks}.ArrivalComparisons()
				if len(comparison) != 1 || !strings.Contains(comparison[0].Explanation, "No peer wins") {
					t.Fatal("missing ambiguity explanation")
				}
				for _, c := range comparison[0].Checks {
					if c.Result != "unknown" {
						t.Fatal("arbitrary winning peer", reason, c)
					}
				}
			}
		})
	}
	peer := cloneArrivalPeer(t, base)
	peer.ID, peer.Source = 44, "other-peer.flac"
	slices.Reverse(peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions)
	bindArrivalPeer(t, &peer)
	for _, c := range arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, base, arrival}}) {
		if c.Result != "agrees" {
			t.Fatal("equivalent inventory depended on order", c)
		}
	}
}

func TestReleaseArrivalMissingVersusZeroLengthPeers(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const fourth = "ffffffff-ffff-4fff-8fff-ffffffffffff"
	makePeer := func(path string, pos int, supplied bool) Job {
		t.Helper()
		j := identityApprovalReview(t, s, path, mbReleaseID, pos)
		j.Proposed.Tags["TRACKNUMBER"] = []string{fmt.Sprintf("%d/4", pos)}
		p := j.RecordingObservation().Inspection.Preview
		for i := range p.Layout.Positions {
			p.Layout.Positions[i].Tracks = 4
		}
		p.Layout.Positions = append(p.Layout.Positions, LayoutPosition{Disc: 1, Track: 4, Tracks: 4, ReleaseTrack: fourth, Recording: mbOther, Title: "Fourth saved position"})
		if supplied {
			p.Millis[fourth] = 0
		}
		track := p.Layout.Positions[pos-1].ReleaseTrack
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true,
			recordingIdentityNote, recordingEditionReference, "Read synthetic edition material: one medium, exactly four positions; every observed position agrees.", true, true, false); err != nil {
			t.Fatal(err)
		}
		j = identityApprove(t, s, jobAt(t, s, path), false)
		j.Release = &Membership{ID: 7, Note: "Explicit synthetic edition membership"}
		if err := j.checkPublishedAcceptedEvidence(); err != nil {
			t.Fatal("peer lacks valid accepted evidence", err)
		}
		return j
	}
	missing := makePeer("missing/one.flac", 1, false)
	zero := makePeer("zero/two.flac", 2, true)
	if missing.ID == zero.ID || missing.Source == zero.Source || missing.SourceHash == zero.SourceHash ||
		missing.AcceptedRecordingIdentity.Binding.ReleaseTrack == zero.AcceptedRecordingIdentity.Binding.ReleaseTrack {
		t.Fatal("peers must have distinct jobs, sources, versions and accepted occurrences")
	}
	if missing.AcceptedRecordingIdentity.Inspection.Preview.SuppliedMillis(fourth) != "Unknown" || zero.AcceptedRecordingIdentity.Inspection.Preview.SuppliedMillis(fourth) != "0" {
		t.Fatal("fixture does not retain missing versus supplied-zero duration")
	}
	p := missing.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[2]
	arrival := Job{ID: 99, Source: "joining/three.flac", SourceHash: "synthetic arrival", State: "review", Duration: 1,
		Proposed: Metadata{Tags: releaseTags("1/1", "3/4", "Third arrival", "MUSICBRAINZ_ALBUMID", mbReleaseID, "MUSICBRAINZ_RELEASETRACKID", p.ReleaseTrack, "MUSICBRAINZ_TRACKID", p.Recording)}}
	// Each authority alone must be eligible and supply all seven agreements.
	// Their only inventory disagreement is outside both bindings and arrival.
	for _, peer := range []Job{missing, zero} {
		for _, c := range arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, arrival}}) {
			if c.Result != "agrees" {
				t.Fatal("fixture bypassed eligible accepted authority", peer.Source, c)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		peers []Job
	}{{"missing-first", []Job{missing, zero}}, {"zero-first", []Job{zero, missing}}} {
		t.Run(tc.name, func(t *testing.T) {
			comparison := Association{Release: 7, Tracks: append(tc.peers, arrival)}.ArrivalComparisons()
			if len(comparison) != 1 || len(comparison[0].Checks) != 7 {
				t.Fatal("missing arrival evidence")
			}
			if !strings.Contains(comparison[0].Explanation, "2 eligible approved member(s)") || !strings.Contains(comparison[0].Explanation, "No peer wins") {
				t.Error("missing eligible inventory disagreement", comparison[0].Explanation)
			}
			for _, c := range comparison[0].Checks {
				if c.Result != "unknown" {
					t.Error("missing versus zero inventory disagreement must make every row Unknown", c)
				}
			}
		})
	}
}

func TestReleaseArrivalStoreReadOnlyAndJoinRefusals(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer, arrival := arrivalFixture(t, s)
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	arrival.SourceHash = digestText("synthetic arrival bytes")
	if err := os.WriteFile(filepath.Join(s.InputPath, arrival.Source), []byte("synthetic arrival bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	arrival.ID = 0
	if err := s.save(&arrival); err != nil {
		t.Fatal(err)
	}
	before, files, queue := initialRawState(t, s), recoveryFiles(t, s), maps.Clone(s.queued)
	chosen := []int64{peer.ID, arrival.ID}
	plan, err := s.Associate(chosen)
	if err != nil || plan.Blocked != nil {
		t.Fatal(err, plan.Blocked)
	}
	for _, c := range arrivalChecks(t, plan) {
		if c.Result != "agrees" {
			t.Fatal(c)
		}
	}
	unchanged := func() {
		t.Helper()
		if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || !reflect.DeepEqual(queue, s.queued) {
			t.Fatal("comparison/refusal mutated jobs, History, queue or files")
		}
	}
	unchanged()
	for _, trial := range []string{"identity", "evidence", "stale"} {
		seen, confirmed, note := revisions(peer, arrival), true, "Independent membership evidence"
		switch trial {
		case "identity":
			confirmed = false
		case "evidence":
			note = ""
		case "stale":
			seen[arrival.ID]--
		}
		if err := s.Join(chosen, seen, confirmed, note); err == nil {
			t.Fatal("comparison authorized Join", trial)
		}
		unchanged()
	}
	plan, err = s.Associate([]int64{peer.ID})
	if err != nil || len(plan.ArrivalComparisons()) != 0 {
		t.Fatal("suggested an unchosen arrival", err)
	}
	if err := s.Join(chosen, revisions(peer, arrival), true, "Independent membership evidence"); err != nil {
		t.Fatal(err)
	}
	got := jobAt(t, s, arrival.Source)
	if got.Approved != nil || got.AcceptedRecordingIdentity != nil || got.RecordingIdentityDraft() != nil || got.ApprovalNote != "" || got.ApprovedSourceHash != "" || got.State != "review" || got.Release == nil || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("Join copied comparison authority or changed files")
	}
}

func TestReleaseArrivalOccupancyAmbiguityAndScope(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer, arrival := arrivalFixture(t, s)
	for _, tc := range []struct {
		name, want string
		edit       func(*Job)
	}{
		{"unapproved occupant", "conflicts", func(*Job) {}},
		{"ambiguous position", "unknown", func(j *Job) { j.Proposed.Tags["TRACKNUMBER"] = []string{"2/3", "2/3"} }},
		{"replaced occupant", "agrees", func(j *Job) { j.State = "replaced" }},
		{"wrong release occupant", "agrees", func(j *Job) { j.Release.ID = 8 }},
		{"nonmember", "agrees", func(j *Job) { j.Release = nil; j.Approved = &Metadata{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := cloneArrivalPeer(t, arrival)
			other.ID, other.Source, other.Release = 3, "another-member.flac", &Membership{ID: 7}
			tc.edit(&other)
			if c := arrivalChecks(t, Association{Release: 7, Tracks: []Job{peer, arrival, other}})[6]; c.Result != tc.want {
				t.Fatal("incorrect occupancy", c)
			}
		})
	}
}

func TestReleaseArrivalMultipleArrivalsShareOccupancy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, arrival := arrivalFixture(t, s)
	for _, tc := range []struct {
		name                                  string
		ambiguous, unavailable, contradictory bool
	}{
		{name: "occupied-and-free"},
		{name: "occupied-and-ambiguous", ambiguous: true},
		{name: "no-usable-authority", ambiguous: true, unavailable: true},
		{name: "contradictory-authority", ambiguous: true, contradictory: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := cloneArrivalPeer(t, base)
			if tc.unavailable {
				peer.AcceptedRecordingIdentity = nil
			}
			tracks := []Job{peer}
			member := func(id int64, at string) Job {
				return Job{ID: id, Source: fmt.Sprintf("member-%d.flac", id), State: "review", Release: &Membership{ID: 7}, Proposed: Metadata{Tags: releaseTags("1/1", at, "Unapproved member")}}
			}
			tracks = append(tracks, member(10, "2/3"), member(11, "2/3"), member(12, "4/4"))
			replaced, marked, elsewhere := member(13, "3/3"), member(14, "3/3"), member(15, "3/3")
			replaced.State, marked.ReplacedBy, elsewhere.Release.ID = "replaced", 90, 8
			tracks = append(tracks, replaced, marked, elsewhere)
			if tc.ambiguous {
				ambiguous := member(16, "3/3")
				ambiguous.Proposed.Tags["TRACKNUMBER"] = []string{"3/3", "3/3"}
				tracks = append(tracks, ambiguous)
			}
			if tc.contradictory {
				other := cloneArrivalPeer(t, base)
				other.ID, other.Source = 17, "contradictory-peer.flac"
				other.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[2].Title = "Different saved observation"
				bindArrivalPeer(t, &other)
				tracks = append(tracks, other)
			}
			for i, at := range []string{"1/3", "2/3", "3/3", "4/4", "2/1", "2/3"} {
				j := cloneArrivalPeer(t, arrival)
				j.ID, j.Source = int64(100+i), fmt.Sprintf("arrival-%d.flac", i)
				j.Proposed.Tags["TRACKNUMBER"] = []string{at}
				if i == 5 {
					j.Proposed.Tags["DISCNUMBER"] = []string{"1/1", "1/1"}
				}
				tracks = append(tracks, j)
			}
			before, err := json.Marshal(tracks)
			if err != nil {
				t.Fatal(err)
			}
			comparison := Association{Release: 7, Tracks: tracks}.ArrivalComparisons()
			if len(comparison) != 6 {
				t.Fatal("lost chosen arrivals", len(comparison))
			}
			results := []string{"conflicts", "conflicts", "agrees", "unknown", "unknown", "unknown"}
			if tc.ambiguous {
				results[2] = "unknown"
			}
			counts := []int{1, 2, 0, 1, 2, 0}
			for i, c := range comparison {
				if c.ID != int64(100+i) || len(c.Checks) != 7 {
					t.Fatal("changed arrival order or rows", c)
				}
				check := c.Checks[6]
				if tc.unavailable || tc.contradictory {
					for _, row := range c.Checks {
						if row.Result != "unknown" || row.Theirs != "Unknown" {
							t.Fatal("unusable authority supplied comparison", row)
						}
					}
					continue
				}
				want := fmt.Sprintf("%d non-replaced member(s) at this saved position", counts[i])
				if check.Result != results[i] || check.Theirs != want {
					t.Fatal("changed occupancy display", i, check, results[i], want)
				}
			}
			after, err := json.Marshal(tracks)
			if err != nil || string(before) != string(after) {
				t.Fatal("comparison changed its snapshot", err)
			}
		})
	}
}
