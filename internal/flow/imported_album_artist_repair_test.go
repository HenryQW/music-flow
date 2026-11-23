package flow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestImportedRepairQueueCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, jobAt(t, s, j.Source), false)
	putSource(t, s, "other/track.m4a", releaseTags("1/1", "1/1", "Other synthetic recording"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := jobAt(t, s, "other/track.m4a")
	if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Independent synthetic identity", false, false, false, true, other.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	// Store a valid queued job that fits, but whose active transition exceeds the bound.
	j.Warning, j.Message = "", ""
	active := j
	active.Attempt++
	active.State = "active"
	active.Message = "Preparing and validating a private listening copy."
	b, _ := json.Marshal(jobForSave(active))
	j.Warning = strings.Repeat("x", MaxInitialRecordBytes-len(b)+1)
	b, _ = json.Marshal(j)
	if len(b) >= MaxInitialRecordBytes {
		t.Fatal("fixture too large", len(b))
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated job blocked: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("hold rewrote saved job")
	}
	other, err := s.Get(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if other.State != "published" {
		t.Fatalf("unrelated job did not publish: %s %s", other.State, other.Message)
	}
}

func TestImportedRepairMalformedHeldJournal(t *testing.T) {
	for _, pending := range []string{"null", "journal", "journal-duplicate", "journal-unknown", "duplicate", "absent", "unknown-root", "wrong-id"} {
		t.Run(pending, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			putSource(t, s, "other/track.m4a", releaseTags("1/1", "1/1", "Independent synthetic recording"))
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			other := jobAt(t, s, "other/track.m4a")
			if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Independent synthetic identity", false, false, false, true, other.Profile); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			raw = strings.Replace(raw, `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`, `"OriginalEvidence":null`, 1)
			switch pending {
			case "journal":
				raw = strings.Replace(raw, `"Pending":null`, `"Pending":{"Directory":".staging/other"}`, 1)
			case "journal-duplicate":
				raw = strings.Replace(raw, `"Pending":null`, `"Pending":{"Directory":"a","Directory":"b"}`, 1)
			case "journal-unknown":
				raw = strings.Replace(raw, `"Pending":null`, `"Pending":{"FutureField":true}`, 1)
			case "absent":
				raw = strings.Replace(raw, `"Pending":null,`, "", 1)
			case "unknown-root":
				raw = strings.Replace(raw, `"ID":`, `"FutureField":true,"ID":`, 1)
			case "duplicate":
				raw = strings.Replace(raw, `"Pending":null`, `"Pending":null,"Pending":null`, 1)
			case "wrong-id":
				// Test the identity check after the malformed record receives its hold.
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("hold changed raw evidence")
			}
			if pending == "wrong-id" {
				raw = strings.Replace(raw, fmt.Sprintf(`"ID":%d`, j.ID), `"ID":999`, 1)
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", editionBodyDigest(raw), j.ID); err != nil {
					t.Fatal(err)
				}
			}
			err := s.checkOtherPublications(0)
			if pending == "null" && err != nil {
				t.Fatalf("held record with null journal blocks independent publication: %v", err)
			}
			if pending != "null" && err == nil {
				t.Fatal("ambiguous identity or journal accepted")
			}
			if pending == "null" {
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatalf("independent job blocked: %v %v", ran, err)
				}
				other, err = s.Get(other.ID)
				if err != nil {
					t.Fatal(err)
				}
				if other.State != "published" {
					t.Fatalf("independent job did not publish: %s %s", other.State, other.Message)
				}
			}
		})
	}
}

func TestImportedRepairCancelRevisionCapacity(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	if err := s.DiscardFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	// Populate the boundary with complete synthetic history entries, rather
	// than empty placeholders. The final preview is independently recorded.
	for i := 0; i < 60; i++ {
		d := *j.HistoricalAlbumArtists[0].Conversion
		credit := *d.Imported
		credit.OriginalEvidence = fmt.Sprintf("Synthetic original credit review %d", i)
		credit.OriginalAt = credit.OriginalAt.Add(time.Duration(i+1) * time.Nanosecond)
		d.Imported = &credit
		j.HistoricalAlbumArtists = append(j.HistoricalAlbumArtists, HistoricalAlbumArtistDecision{Conversion: &d})
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = previewImportedAlbumArtist(t, s, jobAt(t, s, j.Source))
	before := j.FirstChineseAlbumArtistPreview
	if len(j.HistoricalAlbumArtists) != 63 {
		t.Fatal("fixture history", len(j.HistoricalAlbumArtists))
	}
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "same synthetic recording"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatalf("reserved history slot must permit safe cancellation: %v", err)
	}
	s.Close()
	s = reopen()
	j, old = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if j.LinkPrior != nil || j.Replaces != 0 || j.FirstChineseAlbumArtistPreview != nil || j.FirstChineseAlbumArtist != nil {
		t.Fatal("cancellation left a link or conversion authority")
	}
	if len(j.HistoricalAlbumArtists) != maxChineseTitleHistory || !reflect.DeepEqual(j.HistoricalAlbumArtists[len(j.HistoricalAlbumArtists)-1].Conversion, before) {
		t.Fatal("cancellation did not retain the exact preview in bounded history")
	}
	if old.State != "published" || old.ReplacedBy != 0 || !reflect.DeepEqual(old.Owned, target.Owned) {
		t.Fatal("cancellation did not restore the target")
	}
}

func TestImportedRepairCancelTargetEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	target := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	if err := s.SaveFirstChineseAlbumArtist(target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	target = identityApprove(t, s, jobAt(t, s, target.Source), false)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("publish target: %v %v", ran, err)
	}
	target = jobAt(t, s, target.Source)
	if target.State != "published" || target.AcceptedChineseAlbumArtist == nil {
		t.Fatal("target was not published with imported evidence")
	}
	evidence := target.AcceptedChineseAlbumArtist
	putSource(t, s, "incoming/track.m4a", releaseTags("1/1", "1/1", "Incoming synthetic recording"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := jobAt(t, s, "incoming/track.m4a")
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "same synthetic recording"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	prior := len(j.HistoricalAlbumArtists)
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming, restored := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if len(incoming.HistoricalAlbumArtists) != prior || !reflect.DeepEqual(restored.AcceptedChineseAlbumArtist, evidence) {
		t.Fatalf("target evidence copied to incoming or lost: before=%d after=%d", prior, len(incoming.HistoricalAlbumArtists))
	}
}

func TestImportedRepairRetainsAcceptedConsentTime(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := *j.FirstChineseAlbumArtist
	j.FirstChineseAlbumArtist.AcceptedAt = before.AcceptedAt.Add(time.Second)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	for _, h := range j.HistoricalAlbumArtists {
		if reflect.DeepEqual(h.Conversion, &before) {
			return
		}
	}
	t.Fatal("changed consent time discarded the original accepted decision")
}

func TestImportedRepairInitialProjectedAggregate(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	input := initialInput(j)
	var projected Job
	if err := unmarshalJob([]byte(recoveryBody(t, s, j.ID)), &projected); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{NoteField: input.Note}
	for _, key := range Core {
		values[key] = input.Metadata.Value(key)
	}
	if err := projected.setDraft(values); err != nil {
		t.Fatal(err)
	}
	projected.InitialReview = &InitialReview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Order: s.Settings().Priority, Input: input, At: time.Now().UTC()}
	prior := []byte(recoveryBody(t, s, j.ID))
	candidate, _ := json.Marshal(jobForSave(projected))
	extra, _ := json.Marshal(HistoricalAlbumArtistDecision{Conversion: j.FirstChineseAlbumArtistPreview})
	if len(extra) < 1000 {
		t.Fatal("fixture evidence too small", len(extra))
	}
	guarded := projected
	guarded.HistoricalAlbumArtists = append(append([]HistoricalAlbumArtistDecision(nil), projected.HistoricalAlbumArtists...), HistoricalAlbumArtistDecision{Conversion: j.FirstChineseAlbumArtistPreview})
	guardedBytes, _ := json.Marshal(jobForSave(guarded))
	largest := max(len(prior), len(candidate))
	if len(guardedBytes) <= largest {
		t.Fatalf("fixture has no aggregate window: prior=%d pre=%d post=%d", len(prior), len(candidate), len(guardedBytes))
	}
	// Unselected skipped records fill the aggregate but each remains below its individual bound.
	remaining := int(MaxInitialJobBytes) - largest - (len(guardedBytes)-largest)/2
	for id := int64(100); remaining > 0; id++ {
		filler := Job{ID: id, Source: fmt.Sprintf("filler-%d.flac", id), State: "skipped", Message: ""}
		base, _ := json.Marshal(filler)
		chunk := min(remaining, MaxInitialRecordBytes-1000)
		if chunk <= len(base) {
			t.Fatal("fixture remainder", remaining)
		}
		filler.Message = strings.Repeat("x", chunk-len(base))
		body, _ := json.Marshal(filler)
		if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", id, filler.Source, string(body)); err != nil {
			t.Fatal(err)
		}
		remaining -= len(body)
	}
	if err := s.checkInitialCapacity(); err != nil {
		t.Fatalf("fixture exceeds existing capacity: %v", err)
	}
	if err := checkInitialReplacement(s.db, &projected); err != nil {
		t.Fatalf("fixture exceeds unguarded projection: %v", err)
	}
	before := recoveryBody(t, s, j.ID)
	err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true)
	if err != errInitialSaveSize {
		t.Fatalf("expected aggregate capacity refusal, got %v", err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("refused initial review changed job")
	}
}
