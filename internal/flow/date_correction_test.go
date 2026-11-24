package flow

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestReleaseDateCorrection(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	for i, rel := range []string{"R/a.flac", "R/b.flac", "R/c.flac"} {
		tags := releaseTags("1", string(rune('1'+i)), rel)
		tags["DATE"] = []string{"1999", "2001-02"}
		tags["CUSTOM"] = []string{"keep", "ordered"}
		putSource(t, s, rel, tags)
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := approveAndPublish(t, s, "R/a.flac")
	b := approveAndPublish(t, s, "R/b.flac")
	beforeB, err := os.ReadFile(filepath.Join(s.OutputPath, b.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	c := jobAt(t, s, "R/c.flac")
	joinAll(t, s, a.Source, b.Source, c.Source)
	a = jobAt(t, s, a.Source)
	b = jobAt(t, s, b.Source)
	c = jobAt(t, s, c.Source)
	if err := s.PreviewDateCorrection(1, "2020-02-30"); err == nil {
		t.Fatal("invalid date accepted")
	}
	if err := s.PreviewDateCorrection(1, "2020-02-29"); err != nil {
		t.Fatal(err)
	}
	p, err := s.Correction(1)
	if err != nil || p.Blocked != nil {
		t.Fatal(err, p.Blocked)
	}
	if err := s.ApplyCorrection(1, p.Preview.Number, p.Preview.Tags, "edition"); err == nil {
		t.Fatal("ordinary endpoint accepted date preview")
	}
	if err := s.ApplyDateCorrection(1, p.Preview.Number, "2020-02-29", "edition", true, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err := s.ApplyDateCorrection(1, p.Preview.Number, "2020-02-29", "edition", true, true); err != nil {
		t.Fatal(err)
	}
	for _, prior := range []Job{a, b} {
		got := jobAt(t, s, prior.Source)
		correction := got.TrackCorrections["DATE"]
		if got.State != "queued" || !reflect.DeepEqual(correction.Before, prior.Approved.Tags["DATE"]) || !reflect.DeepEqual(got.Approved.Tags["DATE"], []string{"2020-02-29"}) || !reflect.DeepEqual(got.Approved.Tags["CUSTOM"], prior.Approved.Tags["CUSTOM"]) {
			t.Fatalf("correction lost values: %+v", got)
		}
	}
	if got := jobAt(t, s, c.Source); !reflect.DeepEqual(got, c) {
		t.Fatal("unapproved member changed")
	}
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("restart publication", err)
	}
	got := jobAt(t, s, a.Source)
	if got.State != "published" || got.TrackCorrections["DATE"].Note != "edition" {
		t.Fatal("publication lost correction", got.Message)
	}
	tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, got.Owned[0].Path))
	if err != nil || !reflect.DeepEqual(tags["DATE"], []string{"2020-02-29"}) {
		t.Fatalf("published DATE differs: %v %v", tags["DATE"], err)
	}
	hash, err := rootHash(s.input, a.Source)
	if err != nil || hash != a.SourceHash {
		t.Fatal("source changed", err)
	}
	afterB, err := os.ReadFile(filepath.Join(s.OutputPath, b.Owned[0].Path))
	if err != nil || !reflect.DeepEqual(afterB, beforeB) {
		t.Fatal("unprocessed published member changed", err)
	}
}

func TestReleaseDateCorrectionGuards(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for i, rel := range []string{"R/a.flac", "R/b.flac"} {
		putSource(t, s, rel, releaseTags("1", string(rune('1'+i)), rel))
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := approveAndPublish(t, s, "R/a.flac")
	b := jobAt(t, s, "R/b.flac")
	joinAll(t, s, a.Source, b.Source)
	if err := s.PreviewDateCorrection(1, "2020"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.Correction(1)
	b = jobAt(t, s, b.Source)
	if err := s.Action(b.ID, b.Revision, "skip"); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyDateCorrection(1, p.Preview.Number, "2020", "edition", true, true); err == nil {
		t.Fatal("stale unapproved member accepted")
	}
	a = jobAt(t, s, a.Source)
	a.Proposed.Tags["date"] = []string{"1999"}
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewDateCorrection(1, "2020"); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Correction(1)
	if p.Blocked == nil || !strings.Contains(p.Blocked.Error(), "alias") {
		t.Fatal("alias not blocked", p.Blocked)
	}
}

func TestReleaseDateCorrectionRetainsPriorEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := dateReview(t, s, "prior/a.flac", "2020", 1)
	j.Proposed.Tags["DATE"] = []string{"1998", "1999-12"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020", "Earlier independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, jobAt(t, s, j.Source), false)
	earlier := j.TrackCorrections["DATE"]
	if earlier.Note != "Earlier independent edition evidence" || earlier.Source != j.Source || earlier.SourceHash != j.SourceHash || earlier.At.IsZero() || !reflect.DeepEqual(earlier.Before, []string{"1998", "1999-12"}) || !reflect.DeepEqual(earlier.Values, []string{"2020"}) {
		t.Fatalf("incomplete earlier evidence: %+v", earlier)
	}
	j.State, j.PublishedStem = "published", "library/a"
	if err := s.output.WriteFile("library/a.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "library/a.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Join([]int64{j.ID}, revisions(j), false, "Exact edition"); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewDateCorrection(1, "2021"); err != nil {
		t.Fatal(err)
	}
	p, err := s.Correction(1)
	if err != nil || p.Blocked != nil {
		t.Fatalf("preview blocked: %v %v", err, p.Blocked)
	}
	if err := s.ApplyDateCorrection(1, p.Preview.Number, "2021", "Later independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	later := j.TrackCorrections["DATE"]
	if later.Note != "Later independent edition evidence" || later.Source != j.Source || later.SourceHash != j.SourceHash || later.At.IsZero() || !reflect.DeepEqual(later.Before, []string{"2020"}) || !reflect.DeepEqual(later.Values, []string{"2021"}) || !reflect.DeepEqual(j.DateCorrectionHistory, []TrackCorrection{earlier}) {
		t.Fatalf("correction lost full evidence: current=%+v history=%+v", later, j.DateCorrectionHistory)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.DateCorrectionHistory, []TrackCorrection{earlier}) || !reflect.DeepEqual(j.TrackCorrections["DATE"], later) {
		t.Fatal("restart lost full date evidence")
	}
	// Link to another synthetic source, then restore its distinct prior history.
	incoming := Job{Source: "incoming.flac", SourceHash: digestText("incoming"), State: "review", Proposed: metadata(), Profile: 1}
	if err := os.WriteFile(filepath.Join(s.InputPath, incoming.Source), []byte("incoming"), 0600); err != nil {
		t.Fatal(err)
	}
	incomingHistory := earlier
	incomingHistory.Note, incomingHistory.Source, incomingHistory.SourceHash = "Incoming prior evidence", incoming.Source, incoming.SourceHash
	incoming.DateCorrectionHistory = []TrackCorrection{incomingHistory, earlier}
	incomingCurrent := incomingHistory
	incomingCurrent.Note = "Incoming current evidence"
	incoming.TrackCorrections = map[string]TrackCorrection{"DATE": incomingCurrent}
	j.State = "published"
	if err := s.save(&j, &incoming); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(incoming.ID, incoming.Revision, j.ID, j.Revision, "Same synthetic edition"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	incoming, j = jobAt(t, s, incoming.Source), jobAt(t, s, j.Source)
	if !reflect.DeepEqual(incoming.DateCorrectionHistory, []TrackCorrection{incomingHistory, earlier, incomingCurrent, earlier}) || !reflect.DeepEqual(incoming.TrackCorrections["DATE"], later) || !reflect.DeepEqual(j.DateCorrectionHistory, []TrackCorrection{earlier}) || !reflect.DeepEqual(j.TrackCorrections["DATE"], later) {
		t.Fatal("link or restart lost full date evidence")
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	incoming, j = jobAt(t, s, incoming.Source), jobAt(t, s, j.Source)
	if !reflect.DeepEqual(incoming.DateCorrectionHistory, []TrackCorrection{incomingHistory, earlier}) || !reflect.DeepEqual(incoming.TrackCorrections["DATE"], incomingCurrent) || !reflect.DeepEqual(j.DateCorrectionHistory, []TrackCorrection{earlier}) || !reflect.DeepEqual(j.TrackCorrections["DATE"], later) {
		t.Fatal("link cancellation or restart lost full date evidence")
	}
}

func TestDateCorrectionHistoryIdentityAndCapacity(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	prior := TrackCorrection{Before: []string{"1999", "2000-01"}, Values: []string{"2020"}, Source: old.Source, SourceHash: old.SourceHash, Note: "Earlier synthetic edition", At: old.Release.At}
	old.TrackCorrections = map[string]TrackCorrection{"DATE": prior}
	old.Approved.Tags["DATE"] = []string{"2020"}
	old.FieldSources["DATE"] = "manual"
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same synthetic edition"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different synthetic edition"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Different synthetic edition", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if _, ok := j.TrackCorrections["DATE"]; ok || !reflect.DeepEqual(j.DateCorrectionHistory, []TrackCorrection{prior}) {
		t.Fatal("different identity retained authority or lost full historical evidence")
	}

	// The append must refuse without changing either job or preview at capacity.
	old = jobAt(t, s, old.Source)
	old.State, old.ReplacedBy = "published", 0
	old.Owned, old.PublishedStem = j.Owned, j.PublishedStem
	old.Release = &Membership{ID: 1, Note: "Synthetic", At: prior.At}
	old.DateCorrectionHistory = make([]TrackCorrection, maxChineseTitleHistory)
	for i := range old.DateCorrectionHistory {
		old.DateCorrectionHistory[i] = prior
	}
	j.Release, j.Owned, j.PublishedStem, j.State = nil, nil, "", "replaced"
	if err := s.save(&j, &old); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewDateCorrection(1, "2021"); err != nil {
		t.Fatal(err)
	}
	p, err := s.Correction(1)
	if err != nil || p.Blocked != nil {
		t.Fatal(err, p.Blocked)
	}
	before := recoveryBody(t, s, old.ID)
	if err := s.ApplyDateCorrection(1, p.Preview.Number, "2021", "Later evidence", true, true); err == nil || !strings.Contains(err.Error(), "history is full") {
		t.Fatalf("capacity: %v", err)
	}
	if recoveryBody(t, s, old.ID) != before {
		t.Fatal("capacity refusal rewrote evidence")
	}
}

func TestDateCorrectionHistoryRawAndSizeGuards(t *testing.T) {
	for _, location := range []string{"job", "linked history", "linked current"} {
		t.Run(location, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			c := TrackCorrection{Before: []string{"1998", "1999"}, Values: []string{"2000"}, Source: "synthetic.flac", SourceHash: digestText("synthetic"), Note: "evidence", At: time.Now().UTC()}
			j := Job{Source: "synthetic.flac", State: "review"}
			switch location {
			case "job":
				j.DateCorrectionHistory = []TrackCorrection{c}
			case "linked history":
				j.LinkPrior = &LinkPrior{Review: LinkReview{DateCorrectionHistory: []TrackCorrection{c}}}
			case "linked current":
				j.LinkPrior = &LinkPrior{Review: LinkReview{DateCorrection: &c}}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			original := recoveryBody(t, s, j.ID)
			raw := strings.Replace(original, `{`, `{"FutureEvidence":{"preserve":true},`, 1)
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			// Simulate a caller clearing typed evidence; the saved raw marker must still guard it.
			j.DateCorrectionHistory, j.LinkPrior = nil, nil
			if err := s.save(&j); err == nil {
				t.Fatal("unknown evidence was rewritten")
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("unknown evidence changed")
			}
			err := s.update(func(tx *sql.Tx) error {
				return checkNativeEditionSize(tx, j.ID, strings.Repeat("x", MaxInitialRecordBytes+1))
			})
			if !errors.Is(err, ErrEditionRecipientCapacity) {
				t.Fatalf("native capacity: %v", err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", original, j.ID); err != nil {
				t.Fatal(err)
			}
			j.Message = strings.Repeat("x", MaxInitialRecordBytes)
			if err := s.save(&j); !errors.Is(err, ErrEditionRecipientCapacity) {
				t.Fatalf("typed capacity: %v", err)
			}
			if recoveryBody(t, s, j.ID) != original {
				t.Fatal("capacity refusal rewrote evidence")
			}
		})
	}
}

func TestDateCorrectionHistoryLinkAndIdentityCapacity(t *testing.T) {
	for _, operation := range []string{"link", "identity"} {
		t.Run(operation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			incoming, old := linkPair(t, s)
			prior := TrackCorrection{Before: []string{"1998", "1999"}, Values: []string{"2000"}, Source: old.Source, SourceHash: old.SourceHash, Note: "prior decision", At: old.Release.At}
			old.TrackCorrections = map[string]TrackCorrection{"DATE": prior}
			old.Approved.Tags["DATE"] = []string{"2000"}
			history := make([]TrackCorrection, maxChineseTitleHistory)
			for i := range history {
				history[i] = prior
			}
			if operation == "link" {
				incoming.DateCorrectionHistory = history
				old.DateCorrectionHistory = []TrackCorrection{prior}
			} else {
				old.DateCorrectionHistory = history
			}
			if err := s.save(&incoming, &old); err != nil {
				t.Fatal(err)
			}
			incoming, old = jobAt(t, s, incoming.Source), jobAt(t, s, old.Source)
			beforeIncoming, beforeOld := recoveryBody(t, s, incoming.ID), recoveryBody(t, s, old.ID)
			err := s.Link(incoming.ID, incoming.Revision, old.ID, old.Revision, "Same synthetic edition")
			if operation == "link" {
				if err == nil || !strings.Contains(err.Error(), "history is full") {
					t.Fatalf("link capacity: %v", err)
				}
				if recoveryBody(t, s, incoming.ID) != beforeIncoming || recoveryBody(t, s, old.ID) != beforeOld {
					t.Fatal("link capacity refusal rewrote jobs")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			incoming = jobAt(t, s, incoming.Source)
			if err := s.DecideIdentity(incoming.ID, incoming.Revision, true, nil, "Different synthetic edition"); err != nil {
				t.Fatal(err)
			}
			incoming = jobAt(t, s, incoming.Source)
			beforeIncoming = recoveryBody(t, s, incoming.ID)
			err = s.Approve(incoming.ID, incoming.Revision, incoming.Proposed, "Different synthetic edition", false, false, false, true, incoming.Profile)
			if err == nil || !strings.Contains(err.Error(), "history is full") {
				t.Fatalf("identity capacity: %v", err)
			}
			if recoveryBody(t, s, incoming.ID) != beforeIncoming {
				t.Fatal("identity capacity refusal rewrote evidence")
			}
		})
	}
}
