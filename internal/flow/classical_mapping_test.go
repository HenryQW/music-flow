package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func acceptMappingAuthority(t *testing.T, s *Store, j Job) ReleaseComposerRecord {
	t.Helper()
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("person:%d", i%2)
		composerEdit(t, s, j, ComposerEdit{Action: "position", Position: i, Composers: []ComposerCredit{{id, "Composer " + id, "Exact original position credit"}}, Material: "Synthetic exact-edition booklet", Assessment: "Complete position credits checked"})
	}
	for rank, id := range []string{"person:1", "person:0"} {
		composerEdit(t, s, j, ComposerEdit{Action: "shared", Rank: rank + 1, Credit: ComposerCredit{id, "Composer " + id, "Exact shared original credit"}})
	}
	p := composerEdit(t, s, j, ComposerEdit{Action: "assessment", ReleaseAssessment: composerAssessment()})
	if err := acceptComposer(s, p); err != nil {
		t.Fatal(err)
	}
	return composerPage(t, s, j).Record
}
func principalCredits() []PrincipalCredit {
	return []PrincipalCredit{{"ensemble", "group:1", "乐团 <original>", "Booklet page 2 names this principal ensemble"}, {"performer", "person:solo", "Soloist", "Booklet page 2 names this principal soloist"}}
}
func saveMapping(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	p, err := s.ClassicalMappingPreview(j.ID)
	if err != nil || p.Problem != "" {
		t.Fatal(p.Problem, err)
	}
	if err = s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, p.Hash, principalCredits(), true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}
func approveMapping(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent current-source identity and import review", j.Approved != nil, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}
func publishMapping(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	return j
}

func TestClassicalMappingPublicationAndSameIdentityLifecycle(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := composerFixture(t, s)
	authority := acceptMappingAuthority(t, s, j)
	before, _ := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	proposed := j.Proposed
	j = saveMapping(t, s, j)
	if j.Approved != nil || j.State != "review" {
		t.Fatal("mapping approved audio")
	}
	j = approveMapping(t, s, j)
	snapshot := j.Classical
	if snapshot == nil || snapshot.AcceptedAt.IsZero() || j.DraftClassical != nil || !reflect.DeepEqual(j.Proposed, proposed) {
		t.Fatal("lost snapshot or changed source metadata")
	}
	j = publishMapping(t, s, j)
	out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	for key, values := range snapshot.Tags {
		if !slices.Equal(out.Tags[key], values) {
			t.Fatal(key, out.Tags[key], values)
		}
	}
	after, _ := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if string(before) != string(after) {
		t.Fatal("source bytes changed")
	}
	for _, key := range []string{"TITLE", "ALBUM", "CONDUCTOR", "WORK", "LYRICS"} {
		if !slices.Equal(j.Approved.Tags[key], proposed.Tags[key]) && key != "TITLE" {
			t.Fatal("unrelated field changed", key)
		}
	}
	// Accepted edition authority does not require any old mutable layout.
	if _, err = s.db.Exec("UPDATE release_layouts SET body='{unreadable' WHERE release=?", j.Release.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if err = s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, j)
	if !reflect.DeepEqual(snapshot, j.Classical) {
		t.Fatal("rebuild changed accepted evidence")
	}
	// A real changed synthetic source needs separate same-identity approval.
	if err = taglib.WriteTags(filepath.Join(s.InputPath, j.Source), map[string][]string{"COMMENT": {"synthetic upgrade"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !j.SourceChanged() {
		t.Fatal("upgrade inherited source approval")
	}
	if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Other recording"); err == nil {
		t.Fatal("different identity dropped mapping")
	}
	j = approveMapping(t, s, j)
	j = publishMapping(t, s, j)
	if !reflect.DeepEqual(snapshot, j.Classical) {
		t.Fatal("upgrade changed accepted evidence")
	}
	// Move protection, but not source approval, to a new job; cancel exactly.
	putSource(t, s, "upgrade/linked.m4a", releaseTags("1/1", "1/3", "new source"))
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	linked := jobAt(t, s, "upgrade/linked.m4a")
	prior := linked
	if err = s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Same exact recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, j = jobAt(t, s, linked.Source), jobAt(t, s, j.Source)
	if linked.ApprovedSourceHash != "" || !reflect.DeepEqual(linked.Classical, snapshot) {
		t.Fatal("link inherited source approval or lost mapping")
	}
	if err = s.CancelLink(linked.ID, linked.Revision, j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	linked, j = jobAt(t, s, linked.Source), jobAt(t, s, j.Source)
	if linked.Classical != nil || linked.Approved != nil || !reflect.DeepEqual(linked.Proposed, prior.Proposed) || !reflect.DeepEqual(j.Classical, snapshot) || j.State != "published" {
		t.Fatal("cancellation lost protection or prior review")
	}
	if err = s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Same exact recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked = approveMapping(t, s, jobAt(t, s, linked.Source))
	linked = publishMapping(t, s, linked)
	if !reflect.DeepEqual(linked.Classical, snapshot) {
		t.Fatal("linked publication changed snapshot")
	}
	got, err := s.composerRecord(snapshot.Release)
	if err != nil || !reflect.DeepEqual(got, authority) {
		t.Fatal("lifecycle changed immutable edition authority", err)
	}
}

// leaveOffered reports whether the Releases listing and the removal preview
// offer removal of j; they must agree.
func leaveOffered(t *testing.T, s *Store, j Job) bool {
	t.Helper()
	l, err := s.ReleasePage(t.Context(), 1, j.Release.ID, nil, func(Job) {})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(l.Groups, func(g ReleaseGroup) bool { return g.Member && g.Release == j.Release.ID })
	got, _, blocked, err := s.PreviewLeave(t.Context(), j.ID)
	if i < 0 || err != nil {
		t.Fatal("release listing or removal preview failed", err)
	}
	listed := !l.Groups[i].Fixed && got.CanLeave() == nil
	if listed != (blocked == nil) {
		t.Fatal("release listing and removal preview disagree")
	}
	return listed
}

func TestClassicalMappingAuthorityConsentAndStaleness(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	p, _ := s.ClassicalMappingPreview(j.ID)
	if err := s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, p.Hash, principalCredits(), true, true); err == nil {
		t.Fatal("unaccepted authority used")
	}
	if !leaveOffered(t, s, j) {
		t.Fatal("unaccepted composer draft hid ordinary removal")
	}
	acceptMappingAuthority(t, s, j)
	p, _ = s.ClassicalMappingPreview(j.ID)
	before, _ := s.Get(j.ID)
	for _, consent := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		if err := s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, p.Hash, principalCredits(), consent[0], consent[1]); err == nil {
			t.Fatal("missing independent consent")
		}
	}
	for _, trial := range []struct {
		name              string
		revision          int
		source, authority string
		credits           []PrincipalCredit
	}{
		{"revision", j.Revision - 1, j.SourceHash, p.Hash, principalCredits()},
		{"source", j.Revision, "old", p.Hash, principalCredits()},
		{"authority", j.Revision, j.SourceHash, "old", principalCredits()},
		{"role", j.Revision, j.SourceHash, p.Hash, []PrincipalCredit{{"composer", "person:a", "Name", "Credit"}}},
		{"name collision", j.Revision, j.SourceHash, p.Hash, []PrincipalCredit{{"ensemble", "a", "Same", "Credit"}, {"performer", "b", "Same", "Credit"}}},
		{"identity collision", j.Revision, j.SourceHash, p.Hash, []PrincipalCredit{{"ensemble", "a", "One", "Credit"}, {"performer", "a", "Two", "Credit"}}},
		{"line break", j.Revision, j.SourceHash, p.Hash, []PrincipalCredit{{"performer", "a", "One\nTwo", "Credit"}}},
		{"evidence", j.Revision, j.SourceHash, p.Hash, []PrincipalCredit{{"performer", "a", "One", ""}}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if err := s.SaveClassicalMapping(j.ID, trial.revision, trial.source, trial.authority, trial.credits, true, true); err == nil {
				t.Fatal("invalid mapping saved")
			}
		})
	}
	if got, _ := s.Get(j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("rejected mapping changed job")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity", false, false, false, true, 0); err == nil {
		t.Fatal("first approval bypassed mapping without a draft")
	}
	if leaveOffered(t, s, j) {
		t.Fatal("removal offered that the accepted Classical release refuses")
	}
	if err := s.Leave(j.ID, j.Revision); err == nil {
		t.Fatal("membership bypassed required mapping")
	}
	j = saveMapping(t, s, j)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, false, 0); err == nil {
		t.Fatal("mapping implied completed import")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, 0); err == nil {
		t.Fatal("mapping implied final identity consent")
	}
	if err := s.ReviewTitle(j.ID, j.Revision, form(j), "Replacement separate identity consent", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, 0); err == nil {
		t.Fatal("new identity consent inherited old mapping")
	}
	j = saveMapping(t, s, j)
	if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), map[string][]string{"COMMENT": {"unscanned change"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, 0); err == nil {
		t.Fatal("unscanned change approved")
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Release == nil || j.DraftClassical != nil {
		t.Fatal("scan dropped protection or retained source consent")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, 0); err == nil {
		t.Fatal("changed source bypassed required mapping")
	}
}

func TestClassicalMappingFrozenInitialAndLaterMember(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	other := jobAt(t, s, "other/third.m4a")
	otherInput := initialInput(other)
	otherInput.Metadata.Tags["ALBUM"] = strings.Split(j.Shown("ALBUM"), "\n")
	otherInput.Metadata.Tags["ALBUMARTIST"] = strings.Split(j.Shown("ALBUMARTIST"), "\n")
	other = prepareInitial(t, s, other, otherInput)
	number, err := s.PreviewInitial(revisions(j, other))
	if err != nil {
		t.Fatal(err)
	}
	if err = captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	composerEdit(t, s, j, ComposerEdit{Action: "start"})
	acceptMappingAuthority(t, s, j)
	before, _ := s.List()
	if err = s.ApplyInitial(number, true); err == nil {
		t.Fatal("frozen selection bypassed composer acceptance")
	}
	if _, err = s.PreviewInitial(revisions(j, other)); err == nil {
		t.Fatal("preview bypassed mapping")
	}
	if err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err == nil {
		t.Fatal("prepare bypassed mapping")
	}
	after, _ := s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("selection partially changed")
	}
	page, err := s.Initial()
	if err != nil || page.Preview == nil || page.Preview.Number != number || page.Problem == "" {
		t.Fatal("frozen evidence lost", err)
	}
	j = publishMapping(t, s, approveMapping(t, s, saveMapping(t, s, j)))
	// A previously absent position joins after acceptance and must supply its
	// own exact-source identity review, not the old anchor's member binding.
	tags := maps.Clone(j.Proposed.Tags)
	tags["TRACKNUMBER"] = []string{"2/3"}
	tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"00000002-0000-4000-8000-000000000000"}
	putSource(t, s, "later/second.m4a", tags)
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	later := jobAt(t, s, "later/second.m4a")
	if err = s.Join([]int64{j.ID, later.ID}, revisions(j, other, later), true, "Exact absent edition position"); err != nil {
		t.Fatal(err)
	}
	later = jobAt(t, s, later.Source)
	if err = s.Approve(later.ID, later.Revision, shownMetadata(later), "Identity", false, false, false, true, 0); err == nil {
		t.Fatal("later member inherited mapping")
	}
	// Reuse the synthetic local catalogue already captured by the fixture.
	if err = s.CheckMusicBrainz(t.Context(), later.ID, later.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	later = jobAt(t, s, later.Source)
	if err = s.ReviewTitle(later.ID, later.Revision, form(later), "Own exact-source identity and position", true); err != nil {
		t.Fatal(err)
	}
	later = saveMapping(t, s, jobAt(t, s, later.Source))
	if later.DraftClassical.Position != 1 || later.DraftClassical.Identity.Evidence.SourceHash != later.SourceHash {
		t.Fatal("later member inherited anchor identity")
	}
	later = approveMapping(t, s, later)
	if later.Approved.Value("COMPOSER") != "Composer person:1" {
		t.Fatal("wrong position composer")
	}
}

func TestClassicalMappingBypassAndRollback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	acceptMappingAuthority(t, s, j)
	j = saveMapping(t, s, j)
	before, _ := s.List()
	history, _ := s.History(j.ID)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_mapping_history BEFORE INSERT ON history BEGIN SELECT RAISE(FAIL,'synthetic history failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, 0); err == nil {
		t.Fatal("write failure accepted")
	}
	after, _ := s.List()
	events, _ := s.History(j.ID)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, events) {
		t.Fatal("failed transaction partly saved approval")
	}
	s.db.Exec("DROP TRIGGER fail_mapping_history")
	j = publishMapping(t, s, approveMapping(t, s, j))
	before, _ = s.List()
	history, _ = s.History(j.ID)
	for _, trial := range []struct {
		name string
		run  func() error
	}{
		{"track artist", func() error {
			return s.CorrectTrack(j.ID, j.Revision, map[string][]string{"ARTIST": {"Override"}}, "New original credit", true, true)
		}},
		{"membership", func() error {
			if !errors.Is(j.CanLeave(), errClassicalMembership) {
				t.Error("mapped track offered removal")
			}
			return s.Leave(j.ID, j.Revision)
		}},
		{"optional composer", func() error {
			return s.VerifyIdentifiers(j.ID, j.Revision, nil, map[string]string{"COMPOSER": "uncertain"})
		}},
		{"ordinary reapproval", func() error {
			candidate := j
			candidate.State = "review"
			m := *j.Approved
			m.Tags = maps.Clone(m.Tags)
			m.Tags["ARTIST"] = []string{"Override"}
			candidate.Approved = &m
			return s.save(&candidate)
		}},
		{"snapshot removal", func() error { candidate := j; candidate.Classical = nil; return s.save(&candidate) }},
		{"snapshot edit", func() error {
			candidate := j
			d := *j.Classical
			d.Position = 1
			candidate.Classical = &d
			return s.save(&candidate)
		}},
		{"relationship provenance", func() error {
			candidate := j
			candidate.Roles = map[string]RoleChoice{"COMPOSER": {Note: "Provider override"}}
			return s.save(&candidate)
		}},
		{"refresh provenance", func() error {
			candidate := j
			candidate.FieldSources = maps.Clone(j.FieldSources)
			candidate.FieldSources["ARTIST"] = "iTunes"
			return s.save(&candidate)
		}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if err := trial.run(); err == nil {
				t.Fatal("mapping bypass accepted")
			}
		})
	}
	after, _ = s.List()
	events, _ = s.History(j.ID)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, events) {
		t.Fatal("rejected bypass changed state")
	}
	// Album-only and title-only corrections remain available.
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"TITLE": {"Reviewed title"}}, "Independent title material", true, true); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, j)
	album := map[string][]string{"ALBUM": {"Reviewed album"}, "ALBUMARTIST": j.Approved.Tags["ALBUMARTIST"]}
	if err := s.PreviewCorrection(j.Release.ID, album); err != nil {
		t.Fatal(err)
	}
	c, err := s.Correction(j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyCorrection(j.Release.ID, c.Preview.Number, album, "Independent album material"); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, j)
	album["ALBUMARTIST"] = []string{"Override"}
	if err = s.PreviewCorrection(j.Release.ID, album); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Correction(j.Release.ID)
	if err = s.ApplyCorrection(j.Release.ID, c.Preview.Number, album, "Override credit"); err == nil {
		t.Fatal("release correction replaced mapping")
	}
	// Skip and cancellation retain accepted protection; returning to Review
	// cannot submit other mapped values.
	if err = s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err = s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err = s.Action(j.ID, j.Revision, "review"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	m := shownMetadata(j)
	m.Tags["ARTIST"] = []string{"Override"}
	if err = s.Approve(j.ID, j.Revision, m, "Same identity", true, false, false, true, 0); err == nil {
		t.Fatal("skipped reapproval bypassed mapping")
	}
}

func TestClassicalMappingAuthorityIntegrityAndJournal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	acceptMappingAuthority(t, s, j)
	j = approveMapping(t, s, saveMapping(t, s, j))
	var raw string
	s.db.QueryRow("SELECT body FROM release_composers WHERE release=?", j.Release.ID).Scan(&raw)
	for _, change := range []string{"version", "revision", "evidence"} {
		var p ReleaseComposerRecord
		json.Unmarshal([]byte(raw), &p)
		switch change {
		case "version":
			p.Version++
		case "revision":
			p.Revision++
		default:
			p.Shared[0].Evidence = "Changed accepted evidence"
		}
		body, _ := json.Marshal(p)
		s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", string(body), j.Release.ID)
		if err := s.checkClassicalPublication(j); err == nil {
			t.Fatal("accepted authority integrity bypassed", change)
		}
		page, err := s.ClassicalMappingPreview(j.ID)
		if err != nil || page.Problem == "" {
			t.Fatal("changed authority was not visible on mapping review", err)
		}
	}
	s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", raw, j.Release.ID)
	// Interrupt normal publication after its saved journal. The guard reads
	// the hash-matched private audio snapshot before any publication move.
	read := inspectStaged
	inspectStaged = func(path string) (Metadata, error) {
		got, err := read(path)
		if err == nil {
			got.Tags["ARTIST"] = []string{"wrong staged principal"}
		}
		return got, err
	}
	t.Cleanup(func() { inspectStaged = read })
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, "classical") || len(j.Owned) != 0 {
		t.Fatal("journal bypassed mapping", j.State, j.Message)
	}
	for _, f := range j.Pending.New {
		if _, err := os.Stat(filepath.Join(s.OutputPath, f.Path)); !os.IsNotExist(err) {
			t.Fatal("held journal published bytes", err)
		}
	}
	inspectStaged = read
	if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, j)
	if j.Attempt != 2 {
		t.Fatal("journal recovery did not reuse publication")
	}
}

func TestClassicalDuplicateEvidenceCannotBeRewritten(t *testing.T) {
	for _, duplicate := range []string{
		`,"Classical":null,"Release":null}`,
		`,"cLaSsIcAl":null}`,
		`,"rElEaSe":null}`,
	} {
		t.Run(duplicate, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := composerFixture(t, s)
			acceptMappingAuthority(t, s, j)
			j = approveMapping(t, s, saveMapping(t, s, j))
			other := Job{Source: "unrelated-synthetic.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			ambiguous := strings.TrimSuffix(raw, "}") + duplicate
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", ambiguous, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Action(j.ID, j.Revision, "cancel"); err == nil {
				t.Fatal("ambiguous classical evidence authorized a save")
			}
			if recoveryBody(t, s, j.ID) != ambiguous {
				t.Fatal("refusal changed the saved evidence")
			}
			s.Close()
			s = reopen()
			if recoveryBody(t, s, j.ID) != ambiguous {
				t.Fatal("restart changed the saved evidence")
			}
			var holds int
			if err := s.db.QueryRow("SELECT count(*) FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&holds); err != nil || holds != 1 {
				t.Fatalf("ambiguous job was not held: count=%d error=%v", holds, err)
			}
			if _, ok := s.queued[other.ID]; !ok {
				t.Fatal("ambiguous classical evidence blocked unrelated queued work")
			}
			if err := s.checkOtherPublications(other.ID); err != nil {
				t.Fatalf("journal-free hold blocked unrelated publication: %v", err)
			}
		})
	}
}
