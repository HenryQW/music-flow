package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func differentAlbumArtistReview(t *testing.T, s *Store, carry bool) (Job, HistoricalAlbumArtistDecision) {
	t.Helper()
	j := identityApprove(t, s, savedFirstAlbumArtist(t, s), false)
	prior := HistoricalAlbumArtistDecision{Credit: j.AcceptedAlbumArtist, Conversion: j.AcceptedChineseAlbumArtist}
	if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	var fields []string
	if carry {
		fields = []string{"ALBUMARTIST"}
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, fields, "Independent new recording and edition"); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source), prior
}

func TestAlbumArtistHistoryDifferentIdentity(t *testing.T) {
	for _, carry := range []bool{false, true} {
		t.Run(fmt.Sprint(carry), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, prior := differentAlbumArtistReview(t, s, carry)
			output := j.Shown("ALBUMARTIST")
			if carry && output != "繁体艺人\nSecond" {
				t.Fatalf("manual conversion not carried: %q", output)
			}
			if !carry && output == "繁体艺人\nSecond" {
				t.Fatal("conversion carried without choice")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "New identity evidence", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if len(j.HistoricalAlbumArtists) != 1 || !reflect.DeepEqual(j.HistoricalAlbumArtists[0], prior) {
				t.Fatal("lost original credit or conversion evidence")
			}
			if j.AcceptedAlbumArtist != nil || j.AcceptedChineseAlbumArtist != nil || j.AcceptedRecordingIdentity != nil || j.Approved.Value("ALBUMARTIST") != output {
				t.Fatal("old evidence granted authority or changed new output")
			}
			if carry && j.FieldSources["ALBUMARTIST"] != "manual" {
				t.Fatal("carried value gained provider provenance")
			}
		})
	}
}

func TestAlbumArtistHistoryLimitAndLink(t *testing.T) {
	t.Run("limit", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, prior := differentAlbumArtistReview(t, s, false)
		for i := 0; i < maxChineseTitleHistory; i++ {
			j.HistoricalAlbumArtists = append(j.HistoricalAlbumArtists, HistoricalAlbumArtistDecision{Credit: &ReleaseArtistChoice{Note: fmt.Sprint(i)}})
		}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "new identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("full history silently discarded evidence")
		}
		after := jobAt(t, s, j.Source)
		if !reflect.DeepEqual(after.AcceptedAlbumArtist, prior.Credit) || !reflect.DeepEqual(after.AcceptedChineseAlbumArtist, prior.Conversion) || len(after.HistoricalAlbumArtists) != maxChineseTitleHistory {
			t.Fatal("failed approval changed evidence")
		}
	})
	t.Run("link cancellation", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := firstAlbumArtistReview(t, s)
		_, target := linkPair(t, s)
		own := HistoricalAlbumArtistDecision{Credit: &ReleaseArtistChoice{Note: "source prior"}}
		inherited := HistoricalAlbumArtistDecision{Credit: &ReleaseArtistChoice{Note: "target prior"}}
		j.HistoricalAlbumArtists = []HistoricalAlbumArtistDecision{own}
		target.HistoricalAlbumArtists = []HistoricalAlbumArtistDecision{inherited}
		if err := s.save(&j, &target); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		target = jobAt(t, s, target.Source)
		if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "synthetic same identity"); err != nil {
			t.Fatal(err)
		}
		linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
		if !reflect.DeepEqual(linked.HistoricalAlbumArtists, []HistoricalAlbumArtistDecision{own, inherited}) {
			t.Fatal("link lost history")
		}
		if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(jobAt(t, s, j.Source).HistoricalAlbumArtists, []HistoricalAlbumArtistDecision{own}) || !reflect.DeepEqual(jobAt(t, s, target.Source).HistoricalAlbumArtists, []HistoricalAlbumArtistDecision{inherited}) {
			t.Fatal("cancellation changed history")
		}
	})
}

func TestAlbumArtistHistoryRawProtection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, prior := differentAlbumArtistReview(t, s, false)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "new identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw := recoveryBody(t, s, j.ID)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"RecordingSearch", "AcceptedAlbumArtist", "AcceptedChineseAlbumArtist", "AcceptedRecordingIdentity"} {
		delete(fields, key)
	}
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	altered := strings.Replace(string(b), `"HistoricalAlbumArtists":[{`, `"HistoricalAlbumArtists":[{"FutureEvidence":1,`, 1)
	if altered == string(b) {
		t.Fatal("history absent")
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
		t.Fatal(err)
	}
	j.HistoricalAlbumArtists = nil
	j.Message = "unrelated"
	if err = s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
		t.Fatalf("unknown evidence save: %v", err)
	}
	if recoveryBody(t, s, j.ID) != altered || prior.Conversion == nil {
		t.Fatal("unknown history was changed")
	}
}

func TestAlbumArtistHistoryOversizeHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _ := differentAlbumArtistReview(t, s, false)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "new identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"RecordingSearch", "AcceptedAlbumArtist", "AcceptedChineseAlbumArtist", "AcceptedRecordingIdentity"} {
		delete(fields, key)
	}
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	altered := strings.Replace(string(b), `"HistoricalAlbumArtists":[{`, `"HistoricalAlbumArtists":[{"FutureEvidence":"`+strings.Repeat("x", MaxInitialRecordBytes)+`",`, 1)
	if altered == string(b) {
		t.Fatal("history absent")
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("oversized history ran=%v err=%v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != altered {
		t.Fatal("hold rewrote history")
	}
}
