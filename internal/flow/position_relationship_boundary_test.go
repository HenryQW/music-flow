package flow

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestPositionRelationshipsLargeQualifiersSurviveReview(t *testing.T) {
	for _, mode := range []string{"observation", "historical"} {
		t.Run(mode, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, _, f, p := positionReview(t, s)
			r := syntheticRelationships(t)
			rel := &r.Relations[0].Work.Relations[0]
			rel.AttributeIDs = map[string]string{}
			rel.AttributeValues = map[string]string{}
			rel.AttributeCredits = map[string]string{}
			for i := 0; i < 1001; i++ {
				key := strconv.Itoa(i)
				rel.Attributes = append(rel.Attributes, key)
				rel.AttributeIDs[key] = "identity:" + key
				rel.AttributeValues[key] = "value:" + key
				rel.AttributeCredits[key] = "credit:" + key
			}
			evidence := recordingRelationshipEvidence(r)
			if mode == "historical" {
				// The earlier writer marshaled this complete shape with only a byte check.
				p.Record.Positions = map[int]PositionRelationshipRecord{1: {
					Number: 1, AttemptedAt: p.Record.Preview.At,
					Observation: &PositionRelationshipObservation{At: p.Record.Preview.At, Evidence: evidence},
				}}
				raw, err := json.Marshal(p.Record)
				if err != nil || len(raw) > maxLayoutBytes {
					t.Fatal("historical fixture exceeds the unchanged byte limit", err)
				}
				if _, err := s.db.Exec("UPDATE release_layouts SET body=? WHERE release=?", string(raw), p.Release); err != nil {
					t.Fatal(err)
				}
			} else {
				offerRelationships(t, f, r, nil)
				if err := observePosition(s, p, 1); err != nil {
					t.Fatal(err)
				}
			}
			p = layoutPage(t, s, j)
			observed := p.Record.Positions[1].Observation
			if observed == nil || !reflect.DeepEqual(observed.Evidence, evidence) {
				t.Fatal("layout lost qualifier evidence")
			}
			composer := composerEdit(t, s, j, ComposerEdit{Action: "start"})
			if !reflect.DeepEqual(composer.Record.Layout, p.Record) {
				t.Fatal("composer snapshot lost layout evidence")
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(layoutPage(t, s, j).Record, p.Record) || !reflect.DeepEqual(composerPage(t, s, j).Record, composer.Record) {
				t.Fatal("restart changed layout or nested composer evidence")
			}
		})
	}
}

func TestReleaseLayoutStructuralWriteRefusalPreservesRecordAndHistory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, _, p := positionReview(t, s)
	var before, after string
	if err := s.db.QueryRow("SELECT body FROM release_layouts WHERE release=?", p.Release).Scan(&before); err != nil {
		t.Fatal(err)
	}
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.Record.Positions = map[int]PositionRelationshipRecord{-1: {Number: 1}}
	s.mu.Lock()
	err = s.saveLayout(p.Release, p.Anchor, p.Record, "invalid position fixture")
	s.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "position keys must be canonical") {
		t.Fatal("structurally invalid layout write was not refused", err)
	}
	if err := s.db.QueryRow("SELECT body FROM release_layouts WHERE release=?", p.Release).Scan(&after); err != nil {
		t.Fatal(err)
	}
	events, err := s.History(j.ID)
	if err != nil || before != after || !reflect.DeepEqual(history, events) {
		t.Fatal("refused write changed the earlier record or History", err)
	}
}

func TestPositionRelationshipsSelectSavedRecordingNotAnchor(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := layoutReview(t, s)
	r := layoutRelease(t)
	r.Media[0].Tracks[1].Recording.ID = secondRecordingID
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool { encodeLayoutRelease(t, w, r); return true })
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	p := layoutPage(t, s, j)
	calls := f.count()
	f.respond(func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/ws/2/recording/"+secondRecordingID || req.URL.Query().Get("inc") != "artist-rels work-rels work-level-rels" || req.URL.Query().Get("fmt") != "json" {
			t.Error("position used anchor or another request interface", req.URL)
		}
		recording := syntheticRelationships(t)
		recording.ID = secondRecordingID
		json.NewEncoder(w).Encode(recording)
		return true
	})
	if err := observePosition(s, p, 1); err != nil {
		t.Fatal(err)
	}
	if f.count() != calls+1 || layoutPage(t, s, j).Record.Positions[1].Observation == nil {
		t.Fatal("missing exact position observation")
	}
}

func TestPositionRelationshipsAuditBoundsAndInterruptedRestart(t *testing.T) {
	for _, kind := range []string{"member", "history"} {
		t.Run(kind, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, _, f, p := positionReview(t, s)
			offerRelationships(t, f, syntheticRelationships(t), nil)
			if err := observePosition(s, p, 1); err != nil {
				t.Fatal(err)
			}
			p = layoutPage(t, s, j)
			var started string
			var events int
			f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
				if err := s.db.QueryRow("SELECT body FROM release_layouts WHERE release=?", p.Release).Scan(&started); err != nil {
					t.Error(err)
				}
				if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&events); err != nil {
					t.Error(err)
				}
				query := `UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?`
				if kind == "history" {
					query = `UPDATE history SET message=? WHERE id=(SELECT id FROM history WHERE job=? ORDER BY id DESC LIMIT 1)`
				}
				if _, err := s.db.Exec(query, strings.Repeat("x", maxLayoutMemberBytes+1), j.ID); err != nil {
					t.Error(err)
				}
				json.NewEncoder(w).Encode(syntheticRelationships(t))
				return true
			})
			if err := observePosition(s, p, 1); err == nil || !strings.Contains(err.Error(), "audit "+kind+" exceeds") {
				t.Fatal("oversized audit not refused", err)
			}
			var after string
			var afterEvents int
			if err := s.db.QueryRow("SELECT body FROM release_layouts WHERE release=?", p.Release).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&afterEvents); err != nil {
				t.Fatal(err)
			}
			if after != started || events != afterEvents {
				t.Fatal("failed audit changed durable start or history")
			}
			s.Close()
			s = reopen()
			kept, err := s.ReleaseLayoutPreview(p.Release, p.Anchor)
			if err != nil || !strings.Contains(kept.Record.Positions[1].Failure, "incomplete") || !reflect.DeepEqual(kept.Record.Positions[1].Observation, p.Record.Positions[1].Observation) {
				t.Fatal("restart lost earlier observation or interrupted warning", err)
			}
		})
	}
}

func TestPositionRelationshipsRecordCapacityRefusesStartAndRead(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f, p := positionReview(t, s)
	// Fill the same release record exactly. A new position attempt must not
	// silently delete sibling evidence or increase the unchanged record limit.
	p.Record.Positions = map[int]PositionRelationshipRecord{0: {Failure: ""}}
	raw, err := json.Marshal(p.Record)
	if err != nil {
		t.Fatal(err)
	}
	row := p.Record.Positions[0]
	row.Failure = strings.Repeat("x", maxLayoutBytes-len(raw))
	p.Record.Positions[0] = row
	s.mu.Lock()
	err = s.saveLayout(p.Release, p.Anchor, p.Record, "synthetic capacity fixture")
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	p = layoutPage(t, s, j)
	events, _ := s.History(j.ID)
	calls := f.count()
	if err := observePosition(s, p, 1); err == nil || !strings.Contains(err.Error(), "1048576") {
		t.Fatal("oversized start accepted", err)
	}
	after := layoutPage(t, s, j)
	afterEvents, _ := s.History(j.ID)
	if !reflect.DeepEqual(after.Record, p.Record) || !reflect.DeepEqual(events, afterEvents) || f.count() != calls {
		t.Fatal("overflow changed earlier evidence, History or sent request")
	}
	if _, err := s.db.Exec("UPDATE release_layouts SET body=? WHERE release=?", strings.Repeat("x", maxLayoutBytes+1), p.Release); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseLayoutPreview(p.Release, p.Anchor); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatal("oversized stored record decoded", err)
	}
}
