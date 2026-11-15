package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func initialMappedPair(t *testing.T, s *Store) (Job, Job, Job) {
	t.Helper()
	a := composerFixture(t, s)
	acceptMappingAuthority(t, s, a)
	// A later member still needs its own source, exact position and identity.
	tags := maps.Clone(a.Proposed.Tags)
	tags["TRACKNUMBER"] = []string{"2/3"}
	tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"00000002-0000-4000-8000-000000000000"}
	putSource(t, s, "later/second.m4a", tags)
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, other := jobAt(t, s, "later/second.m4a"), jobAt(t, s, "other/third.m4a")
	if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b, other), true, "Own exact edition position"); err != nil {
		t.Fatal(err)
	}
	b = jobAt(t, s, b.Source)
	if err := s.CheckMusicBrainz(t.Context(), b.ID, b.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	b = jobAt(t, s, b.Source)
	if err := s.ReviewTitle(b.ID, b.Revision, form(b), "Own independent identity", true); err != nil {
		t.Fatal(err)
	}
	a, b = saveMapping(t, s, jobAt(t, s, a.Source)), saveMapping(t, s, jobAt(t, s, b.Source))
	return a, b, jobAt(t, s, other.Source)
}

func TestInitialClassicalMixedRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	a, b, other := initialMappedPair(t, s)
	ordinary := initialCapacityTrack(t, s)
	selected := []Job{a, b, ordinary}
	for i, j := range selected {
		selected[i] = prepareInitial(t, s, j, initialInput(j))
	}
	number, err := s.PreviewInitial(revisions(selected...))
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := s.Initial()
	if err != nil || frozen.Problem != "" {
		t.Fatal(err, frozen.Problem)
	}
	for _, row := range frozen.Preview.Members {
		if row.Before.DraftClassical != nil && (row.After.Classical == nil || !row.After.Classical.AcceptedAt.IsZero()) {
			t.Fatal("preview claimed processing acceptance")
		}
	}
	// Display and size projection must not mutate even shared preview pointers.
	initialApprovals(frozen.Preview.Members, number)
	again, _ := s.Initial()
	if !reflect.DeepEqual(frozen, again) {
		t.Fatal("size projection changed frozen evidence")
	}
	s.Close()
	s = reopen()
	again, err = s.Initial()
	if err != nil || !reflect.DeepEqual(frozen, again) {
		t.Fatal("restart changed preview", err)
	}
	if err = s.SetSettings(0, true); err != nil {
		t.Fatal(err)
	}
	before := initialRawState(t, s)
	if err = s.ApplyInitial(number, false); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("mapping implied batch consent", err)
	}
	started := time.Now().UTC().Truncate(time.Second)
	if err = s.ApplyInitial(number, true); err != nil {
		t.Fatal(err)
	}
	ended := time.Now().UTC()
	s.Close()
	s = reopen()
	for _, old := range selected {
		got := jobAt(t, s, old.Source)
		if got.State != "queued" || got.Approved == nil || got.InitialReview != nil {
			t.Fatal("selected approval missing")
		}
		if d := old.DraftClassical; d != nil {
			accepted := *got.Classical
			if accepted.AcceptedAt.Before(started) || accepted.AcceptedAt.After(ended) || accepted.AcceptedAt.Nanosecond() != 0 {
				t.Fatal("processing time is not final whole-second time")
			}
			accepted.AcceptedAt = time.Time{}
			if !reflect.DeepEqual(*d, accepted) {
				t.Fatal("mapping approval rewrote independent consents or identity")
			}
			for key, values := range d.Tags {
				if !reflect.DeepEqual(values, got.Approved.Tags[key]) || got.FieldSources[key] != classicalSource {
					t.Fatal("mapping lost exact values or provenance", key)
				}
			}
		}
		if hash, err := rootHash(s.input, old.Source); err != nil || hash != old.SourceHash {
			t.Fatal("source changed", err)
		}
	}
	if got := jobAt(t, s, other.Source); !reflect.DeepEqual(got, other) {
		t.Fatal("unselected member changed")
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("pause ignored", err)
	}
	if err = s.ApplyInitial(number, true); err == nil {
		t.Fatal("replay accepted")
	}
}

func TestInitialLateComposerAcceptance(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	composerEdit(t, s, j, ComposerEdit{Action: "start"})
	p := completeComposerDraft(t, s, j)
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	if err = acceptComposer(s, p); err != nil {
		t.Fatal(err)
	}
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
		t.Fatal("composer acceptance unexpectedly changed job")
	}
	before := initialRawState(t, s)
	page, err := s.Initial()
	if err != nil || page.Problem == "" || page.Preview.Number != number {
		t.Fatal("late acceptance did not block display", err)
	}
	if err = s.ApplyInitial(number, true); err == nil {
		t.Fatal("late acceptance reused frozen ordinary consent")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("late acceptance refusal changed selection or jobs")
	}
}

func TestInitialClassicalAuthorityAndRollback(t *testing.T) {
	for _, reason := range []string{"record", "missing", "unaccepted", "classification", "job", "History", "snapshot", "group"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			acceptMappingAuthority(t, s, j)
			j = saveMapping(t, s, j)
			j = prepareInitial(t, s, j, initialInput(j))
			ordinary := initialCapacityTrack(t, s)
			ordinary = prepareInitial(t, s, ordinary, initialInput(ordinary))
			number, err := s.PreviewInitial(revisions(j, ordinary))
			if err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "record":
				_, err = s.db.Exec("UPDATE release_composers SET body=json_set(body,'$.Assessment.Reason','Changed evidence, same revision') WHERE release=?", j.Release.ID)
			case "missing":
				_, err = s.db.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID)
			case "unaccepted":
				_, err = s.db.Exec("UPDATE release_composers SET body=json_set(body,'$.AcceptedAt','0001-01-01T00:00:00Z') WHERE release=?", j.Release.ID)
			case "classification":
				_, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.DraftClassification',json('{}')) WHERE id=?", j.ID)
			case "job":
				_, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_mapped BEFORE UPDATE ON jobs WHEN NEW.id=%d AND json_extract(NEW.body,'$.State')='queued' BEGIN SELECT RAISE(ABORT,'mapped job write'); END", j.ID))
			case "History":
				_, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_mapped BEFORE INSERT ON history WHEN NEW.job=%d AND NEW.state='queued' BEGIN SELECT RAISE(ABORT,'mapped History write'); END", j.ID))
			case "snapshot":
				_, err = s.db.Exec("UPDATE initial_previews SET body=json_set(body,'$.Members[1].After.Classical.MappingConsent','2020-01-01T00:00:00Z') WHERE id=?", number)
			case "group":
				_, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Approved',json_extract(body,'$.Proposed'),'$.ApprovedSourceHash',json_extract(body,'$.SourceHash'),'$.Approved.Tags.ALBUM',json_array('Conflicting approved album')) WHERE source='other/third.m4a'")
			}
			if err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if reason == "record" || reason == "missing" || reason == "unaccepted" || reason == "classification" {
				page, err := s.Initial()
				if err != nil || page.Problem == "" {
					t.Fatal("stale authority remained actionable", err)
				}
				if _, err = s.PreviewInitial(revisions(j, ordinary)); err == nil {
					t.Fatal("invalid authority passed preview")
				}
			}
			if err = s.ApplyInitial(number, true); err == nil {
				t.Fatal("invalid selection applied")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("refusal changed jobs, History or frozen preview")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("rollback queued work", err)
			}
		})
	}
}

func TestInitialComposerCapacityBeforeDecode(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	p := acceptMappingAuthority(t, s, j)
	j = saveMapping(t, s, j)
	j = prepareInitial(t, s, j, initialInput(j))
	selected := []Job{j}
	p.AcceptedAt, p.ClassificationAcceptedAt = time.Time{}, time.Time{}
	draft, _ := json.Marshal(p)
	var original string
	if err := s.db.QueryRow("SELECT body FROM release_composers WHERE release=?", j.Release.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	// Eight full records fit exactly. The ninth selected release has no record.
	for i := int64(1); i <= 9; i++ {
		body := string(draft)
		if i == j.Release.ID {
			body = original
		} else {
			if _, err := s.db.Exec("INSERT INTO releases(id) VALUES(?)", i); err != nil {
				t.Fatal(err)
			}
			source := fmt.Sprintf("synthetic-%d.flac", i)
			if err := os.WriteFile(filepath.Join(s.InputPath, source), []byte("synthetic source"), 0600); err != nil {
				t.Fatal(err)
			}
			hash, err := rootHash(s.input, source)
			if err != nil {
				t.Fatal(err)
			}
			other := Job{Source: source, SourceHash: hash, State: "review", Release: &Membership{ID: i}, Proposed: Metadata{Tags: releaseTags("1", "1", source)}}
			if err = s.save(&other); err != nil {
				t.Fatal(err)
			}
			selected = append(selected, prepareInitial(t, s, other, initialInput(other)))
		}
		if i < 9 {
			body += strings.Repeat(" ", maxComposerBytes-len(body))
			if _, err := s.db.Exec("INSERT INTO release_composers(release,body) VALUES(?,?) ON CONFLICT(release) DO UPDATE SET body=excluded.body", i, body); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Unselected records do not block preparation, display or a small selection,
	// even when their total is too large and their contents cannot be decoded.
	if _, err := s.db.Exec("INSERT INTO release_composers(release,body) VALUES(9,'x')"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckInitialCapacity(); err != nil {
		t.Fatal("job admission read unrelated composers", err)
	}
	if _, err := s.InitialJob(j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InitialReviewView(j.ID, j.Revision, j.SourceHash); err != nil {
		t.Fatal(err)
	}
	j = prepareInitial(t, s, j, initialInput(j))
	selected[0] = j
	if _, err := s.PreviewInitial(revisions(j)); err != nil {
		t.Fatal("unselected composer blocked preview", err)
	}
	if page, err := s.Initial(); err != nil || page.Problem != "" {
		t.Fatal("unselected composer blocked display", err, page.Problem)
	}
	if _, err := s.db.Exec("DELETE FROM release_composers WHERE release=9"); err != nil {
		t.Fatal(err)
	}
	number, err := s.PreviewInitial(revisions(selected...))
	if err != nil {
		t.Fatal("exact aggregate preview refused", err)
	}
	// One byte over the selected aggregate must fail before even the first
	// selected record is decoded. Keep the durable preview and all jobs intact.
	if _, err = s.db.Exec("INSERT INTO release_composers(release,body) VALUES(9,'x')"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", "{"+strings.Repeat(" ", maxComposerBytes-1), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	before := initialRawState(t, s)
	for _, check := range []func() error{
		func() error { _, err := s.Initial(); return err },
		func() error { _, err := s.PreviewInitial(revisions(selected...)); return err },
		func() error { return s.ApplyInitial(number, true) },
	} {
		if err := check(); !errors.Is(err, ErrInitialCapacity) {
			t.Fatal("composer decode preceded selected aggregate admission", err)
		}
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("capacity refusal changed durable state")
	}
	// A prepared track must still admit its own record before decoding it.
	if _, err = s.db.Exec("UPDATE release_composers SET body=body || ' ' WHERE release=?", j.Release.ID); err != nil {
		t.Fatal(err)
	}
	for _, check := range []func() error{
		func() error { _, err := s.InitialJob(j.ID); return err },
		func() error { _, err := s.InitialReviewView(j.ID, j.Revision, j.SourceHash); return err },
		func() error {
			return s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
		},
	} {
		if err := check(); !errors.Is(err, ErrInitialCapacity) {
			t.Fatal("prepared record bypassed admission", err)
		}
	}
	if _, err = s.db.Exec("DELETE FROM release_composers WHERE release=9"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", original+strings.Repeat(" ", maxComposerBytes-len(original)), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(number, true); err != nil {
		t.Fatal("exact composer aggregate apply refused", err)
	}
	if _, err = s.db.Exec("INSERT INTO release_composers(release,body) VALUES(9,'x')"); err != nil {
		t.Fatal(err)
	}
	ordinary := initialCapacityTrack(t, s)
	ordinary = prepareInitial(t, s, ordinary, initialInput(ordinary))
	number, err = s.PreviewInitial(revisions(ordinary))
	if err != nil {
		t.Fatal("unrelated malformed composer blocked ordinary selection", err)
	}
	if err = s.ApplyInitial(number, true); err != nil {
		t.Fatal("unrelated composer records blocked final apply", err)
	}
}
