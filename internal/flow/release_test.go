package flow

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

const idTrack2 = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"

// putSource writes a synthetic M4A source with tags at rel in the input root.
func putSource(t *testing.T, s *Store, rel string, tags map[string][]string) {
	t.Helper()
	p := filepath.Join(s.InputPath, rel)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(audio(t, tags)), 0600); e != nil {
		t.Fatal(e)
	}
}

// releaseTags are the tags of one track of the synthetic release, with
// optional identifier key and value pairs.
func releaseTags(disc, track, title string, ids ...string) map[string][]string {
	tags := map[string][]string{"TITLE": {title}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {disc}, "TRACKNUMBER": {track}}
	for i := 0; i+1 < len(ids); i += 2 {
		tags[ids[i]] = []string{ids[i+1]}
	}
	return tags
}

func jobAt(t *testing.T, s *Store, rel string) Job {
	t.Helper()
	jobs, e := s.List()
	if e != nil {
		t.Fatal(e)
	}
	for _, j := range jobs {
		if j.Source == rel {
			return j
		}
	}
	t.Fatalf("no job for %s", rel)
	return Job{}
}

// approveAndPublish approves the imported tags of a track awaiting its first
// approval, verifying the identifiers named in verify, and publishes it.
func approveAndPublish(t *testing.T, s *Store, rel string, verify ...string) Job {
	t.Helper()
	j := jobAt(t, s, rel)
	m := j.Proposed
	m.Verified = map[string]Verification{}
	for _, family := range verify {
		m.Verified[keyOf(t, j, family)] = Verification{Evidence: "Release material"}
	}
	if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal("publication did not run:", e)
	}
	if j = jobAt(t, s, rel); j.State != "published" {
		t.Fatalf("%s: %s", j.State, j.Message)
	}
	return j
}

func revisions(jobs ...Job) map[int64]int {
	out := map[int64]int{}
	for _, j := range jobs {
		out[j.ID] = j.Revision
	}
	return out
}

// Members share album credits, hold distinct positions within known totals
// and agree with verified release identifiers. Unknown totals, unverified
// identifiers, unapproved tracks and the same recording at another position
// do not conflict.
func TestReleaseConflicts(t *testing.T) {
	member := func(source, disc, track string, edit func(*Metadata)) Job {
		m := Metadata{Tags: releaseTags(disc, track, source)}
		if edit != nil {
			edit(&m)
		}
		return Job{Source: source, Approved: &m}
	}
	verified := func(key, value string) func(*Metadata) {
		return func(m *Metadata) {
			m.Tags[key] = []string{value}
			if m.Verified == nil {
				m.Verified = map[string]Verification{}
			}
			m.Verified[key] = Verification{Values: []string{value}}
		}
	}
	for _, c := range []struct {
		name   string
		tracks []Job
		want   string
	}{
		{"two discs", []Job{member("a", "1/2", "1/2", nil), member("b", "2/2", "1/1", nil), member("c", "1/2", "2/2", nil)}, ""},
		{"unknown totals", []Job{member("a", "1", "1", nil), member("b", "2", "7/9", nil)}, ""},
		{"same recording at two positions", []Job{member("a", "1", "1", verified("MUSICBRAINZ_TRACKID", idRecording)), member("b", "1", "2", verified("MUSICBRAINZ_TRACKID", idRecording))}, ""},
		{"unverified release", []Job{member("a", "1", "1", verified("MUSICBRAINZ_ALBUMID", idRelease)), member("b", "1", "2", func(m *Metadata) { m.Tags["MUSICBRAINZ_ALBUMID"] = []string{idGroup} })}, ""},
		{"unapproved track", []Job{member("a", "1", "1", nil), {Source: "b", Proposed: Metadata{Tags: releaseTags("1", "1", "b")}}}, ""},
		{"album", []Job{member("a", "1", "1", nil), member("b", "1", "2", func(m *Metadata) { m.Tags["ALBUM"] = []string{"Other"} })}, "ALBUM of b differs"},
		{"album artists", []Job{member("a", "1", "1", nil), member("b", "1", "2", func(m *Metadata) { m.Tags["ALBUMARTIST"] = []string{"Artist", "Guest"} })}, "ALBUMARTIST of b differs"},
		{"position", []Job{member("a", "1/2", "3", nil), member("b", "1", "3/9", nil)}, "repeats disc 1, track 3"},
		{"disc total", []Job{member("a", "1/2", "1", nil), member("b", "2/3", "1", nil)}, "gives 3 discs"},
		{"track total", []Job{member("a", "1", "1/10", nil), member("b", "1", "2/12", nil)}, "gives 12 tracks on disc 1"},
		{"beyond disc total", []Job{member("a", "2", "1", nil), member("b", "1/1", "1", nil)}, "is disc 2"},
		{"beyond track total", []Job{member("a", "1", "3", nil), member("b", "1", "1/2", nil)}, "is track 3"},
		{"release", []Job{member("a", "1", "1", verified("MUSICBRAINZ_ALBUMID", idRelease)), member("b", "1", "2", verified("MusicBrainz Album Id", strings.ToUpper(idGroup)))}, "contradicts release"},
		{"release case", []Job{member("a", "1", "1", verified("MUSICBRAINZ_ALBUMID", idRelease)), member("b", "1", "2", verified("MUSICBRAINZ_ALBUMID", strings.ToUpper(idRelease)))}, ""},
		{"release track", []Job{member("a", "1", "1", verified("MUSICBRAINZ_RELEASETRACKID", idTrack)), member("b", "1", "2", verified("MUSICBRAINZ_RELEASETRACKID", idTrack))}, "also verified for release member a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := releaseConflict(c.tracks)
			if c.want == "" && e != nil || c.want != "" && (e == nil || !strings.Contains(e.Error(), c.want)) {
				t.Fatalf("want %q, got %v", c.want, e)
			}
		})
	}
}

// An association joins at most one existing release with explicitly chosen,
// eligible tracks; it never merges releases or repeats a track.
func TestAssociateRefusals(t *testing.T) {
	approved := func(id int64, state, track string) Job {
		return Job{ID: id, Source: string(rune('a' + id)), State: state, SourceHash: "v", ApprovedSourceHash: "v", Approved: &Metadata{Tags: releaseTags("1", track, "t")}}
	}
	in := func(j Job, release int64) Job { j.Release = &Membership{ID: release}; return j }
	pending, changed := approved(7, "held", "7"), approved(8, "review", "8")
	pending.Pending = &Journal{}
	changed.SourceHash = "w"
	jobs := []Job{in(approved(1, "published", "1"), 1), in(approved(2, "queued", "2"), 1), in(approved(3, "published", "3"), 2),
		approved(4, "published", "4"), approved(5, "queued", "5"), approved(6, "active", "6"), pending, changed, approved(9, "replaced", "9"),
		{ID: 10, Source: "k", State: "review", Proposed: Metadata{Tags: releaseTags("1", "1", "t")}}, approved(11, "skipped", "4")}
	for _, chosen := range [][]int64{{1, 3}, {4, 4}, {4, 99}} {
		if _, e := associate(jobs, chosen); e == nil {
			t.Fatalf("%v accepted", chosen)
		}
	}
	for chosen, want := range map[[2]int64]string{{1, 2}: "not yet a member", {0, 0}: "not yet a member", {5, 0}: "queued", {1, 5}: "queued", {1, 6}: "processing",
		{1, 7}: "pending", {1, 8}: "without its own approval", {1, 9}: "replaced", {4, 11}: "repeats disc 1, track 4"} {
		a, e := associate(jobs, slices.DeleteFunc(chosen[:], func(n int64) bool { return n == 0 }))
		if e != nil || a.Blocked == nil || !strings.Contains(a.Blocked.Error(), want) {
			t.Fatalf("%v: want %q, got %v %v", chosen, want, e, a.Blocked)
		}
	}
	// A queued member stays in the release it already belongs to, and an
	// unapproved track is checked at its approval, even at a held position.
	a, e := associate(jobs, []int64{4, 1, 10})
	if e != nil || a.Blocked != nil || a.Release != 1 || len(a.Tracks) != 4 {
		t.Fatalf("join of release 1: %v %+v", e, a)
	}
}

// One local track can join without claiming the rest of its edition. A later
// member needs its own evidence and consent, not the first member's decision.
func TestReleaseSingleMemberAndLaterJoin(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	putSource(t, s, "Album/01.m4a", releaseTags("1/1", "1/3", "One"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := jobAt(t, s, "Album/01.m4a")
	// The same refusal and preservation checks apply to each new member.
	join := func(chosen []int64, before ...Job) Job {
		t.Helper()
		j := before[len(before)-1]
		plan, err := s.Associate(chosen)
		if err != nil || plan.Blocked != nil || len(plan.Tracks) != len(before) {
			t.Fatalf("comparison: %+v, %v", plan, err)
		}
		seen := revisions(before...)
		stale := revisions(before...)
		stale[j.ID]--
		for _, c := range []struct {
			seen map[int64]int
			yes  bool
			note string
		}{{stale, true, "Booklet"}, {seen, false, "Booklet"}, {seen, true, " "}} {
			if err := s.Join(chosen, c.seen, c.yes, c.note); err == nil {
				t.Fatal("association accepted stale review or absent evidence/identity consent")
			}
		}
		path := filepath.Join(s.InputPath, j.Source)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("changed synthetic source"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = s.Join(chosen, seen, true, "Booklet"); err == nil || !strings.Contains(err.Error(), "changed") {
			t.Fatal("unscanned source change accepted:", err)
		}
		if err = os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
		for _, old := range before {
			if !reflect.DeepEqual(old, jobAt(t, s, old.Source)) {
				t.Fatal("refusal changed a job")
			}
		}
		note := "Synthetic booklet identifies " + j.Source + " at its imported position"
		if err = s.Join(chosen, seen, true, note); err != nil {
			t.Fatal(err)
		}
		got := jobAt(t, s, j.Source)
		if got.Release == nil || got.Release.Note != note || got.Release.At.IsZero() || got.Revision != j.Revision+1 {
			t.Fatal("membership evidence or revision not saved")
		}
		for _, old := range before {
			current := jobAt(t, s, old.Source)
			if old.ID == j.ID {
				current.Release, current.Revision = old.Release, old.Revision
			}
			if !reflect.DeepEqual(current, old) {
				t.Fatal("association changed metadata, approval, identity, state or another member")
			}
			if hash, err := rootHash(s.input, old.Source); err != nil || hash != old.SourceHash {
				t.Fatal("association changed source bytes", err)
			}
		}
		if event := lastEvent(t, s, j.ID); !strings.Contains(event, "Associated with release") || strings.Contains(event, note) {
			t.Fatal("missing or nongeneric association History")
		}
		if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
			t.Fatal("association queued work", err)
		}
		for _, dir := range []string{"library", ".staging"} {
			if files, err := os.ReadDir(filepath.Join(s.OutputPath, dir)); err != nil || len(files) != 0 {
				t.Fatal("association created output or staging files", err)
			}
		}
		return got
	}
	a = join([]int64{a.ID}, a)
	if got := Completeness([]Job{a}); !strings.Contains(got, "0 of 1 member(s) approved") || !strings.Contains(got, "completeness of the release is unknown") {
		t.Fatal("unapproved local member implied completeness:", got)
	}
	// Association cannot supply completed-import consent or initial review evidence.
	input := ApprovalInput{Metadata: a.Proposed, Note: "Separate identity evidence", Profile: a.Profile}
	if err := s.Approve(a.ID, a.Revision, input.Metadata, input.Note, false, false, false, input.ImportComplete, input.Profile); err == nil {
		t.Fatal("association bypassed ordinary approval")
	}
	if err := s.PrepareInitial(a.ID, a.Revision, a.SourceHash, s.Settings().Priority, input, true); err == nil {
		t.Fatal("association bypassed initial review completion")
	}
	input.Note, input.ImportComplete = "", true
	if err := s.PrepareInitial(a.ID, a.Revision, a.SourceHash, s.Settings().Priority, input, true); err == nil {
		t.Fatal("association bypassed initial review evidence")
	}
	s.Close()
	s = reopen()
	if got := jobAt(t, s, a.Source); !reflect.DeepEqual(got, a) {
		t.Fatal("restart or refused approval changed the member")
	}
	putSource(t, s, "Later/02.m4a", releaseTags("1/1", "2/3", "Two"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	a = jobAt(t, s, a.Source)
	b := jobAt(t, s, "Later/02.m4a")
	if b.Release != nil {
		t.Fatal("later import inherited membership")
	}
	b = join([]int64{a.ID, b.ID}, a, b)
	if b.Release.ID != a.Release.ID || b.Release.Note == a.Release.Note {
		t.Fatal("later member did not retain its independent release evidence")
	}
}

func TestReleaseSingleMemberCompleteness(t *testing.T) {
	for _, c := range []struct{ disc, track, want string }{
		{"1", "1", "completeness of the release is unknown"},
		{"1/1", "1/3", "1 of 3 positions on 1 disc(s) have an approved member; missing disc 1 track 2, disc 1 track 3"},
		{"1/1", "1/1", "All 1 positions on 1 disc(s) have an approved member"},
	} {
		j := Job{Approved: &Metadata{Tags: releaseTags(c.disc, c.track, "One")}}
		if got := Completeness([]Job{j}); !strings.Contains(got, c.want) {
			t.Fatalf("%s %s: %s", c.disc, c.track, got)
		}
	}
}

// Tracks in different folders on different discs join one release only by
// an explicit decision with evidence, which changes no approval, state, queue
// or file and survives a restart. Completeness is claimed only with totals.
func TestReleaseMembershipAcrossDiscs(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	d1, d2 := "Box/CD1/01 One.m4a", "Box/CD2/01 Two.m4a"
	putSource(t, s, d1, releaseTags("1/2", "1/2", "One", "MUSICBRAINZ_ALBUMID", idRelease, "MUSICBRAINZ_RELEASETRACKID", idTrack))
	putSource(t, s, d2, releaseTags("2/2", "1/1", "Two", "MUSICBRAINZ_ALBUMID", idRelease, "MUSICBRAINZ_RELEASETRACKID", idTrack2))
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	a := approveAndPublish(t, s, d1, "MusicBrainz release", "MusicBrainz release track")
	b := approveAndPublish(t, s, d2, "MusicBrainz release", "MusicBrainz release track")
	if a.Release != nil || b.Release != nil {
		t.Fatal("membership inferred from shared tags or identifiers")
	}
	ids, seen := []int64{a.ID, b.ID}, revisions(a, b)
	stale := revisions(a, b)
	stale[b.ID]--
	if e := s.Join(ids, stale, false, "Booklet"); e == nil || !strings.Contains(e.Error(), "changed") {
		t.Fatal("stale comparison accepted:", e)
	}
	if e := s.Join(ids, seen, false, " "); e == nil {
		t.Fatal("association without evidence accepted")
	}
	if got := jobAt(t, s, d1); got.Revision != a.Revision || got.Release != nil {
		t.Fatal("refused association changed a track")
	}
	if e := s.Join(ids, seen, false, "Booklet lists both discs"); e != nil {
		t.Fatal(e)
	}
	for _, j := range []Job{a, b} {
		got := jobAt(t, s, j.Source)
		if got.Release == nil || got.Release.ID != 1 || got.Release.Note != "Booklet lists both discs" || got.State != "published" ||
			!reflect.DeepEqual(got.Approved, j.Approved) || !slices.Equal(got.Owned, j.Owned) {
			t.Fatalf("membership changed more than itself: %+v", got)
		}
		if e := checkOwned(s.output, got.Owned); e != nil {
			t.Fatal(e)
		}
	}
	if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
		t.Fatal("membership queued work")
	}
	var shown []Job
	listing, e := s.ReleasePage(t.Context(), 1, 0, nil, func(j Job) { shown = append(shown, j) })
	if e != nil || len(listing.Groups) == 0 || !listing.Groups[0].Member || !strings.Contains(listing.Groups[0].Completeness, "2 of 3 positions on 2 disc(s) have an approved member; missing disc 1 track 2") {
		t.Fatalf("completeness: %v %+v", e, listing.Groups)
	}
	if !strings.Contains(Completeness(shown[:1]), "completeness of the release is unknown") {
		t.Fatal("completeness claimed without the second disc's track total")
	}
	if e = s.Join(ids, revisions(jobAt(t, s, d1), jobAt(t, s, d2)), false, "Again"); e == nil {
		t.Fatal("repeated association accepted")
	}
	s.Close()
	s = reopen()
	if got := jobAt(t, s, d2); got.Release == nil || got.Release.ID != 1 {
		t.Fatal("membership lost at restart")
	}
}

func TestReleaseListingPartitionsTracksInSourceOrder(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES
		(1,'c','{"ID":1,"Source":"c","Release":{"ID":8}}'),
		(2,'d','{"ID":2,"Source":"d"}'),
		(3,'b','{"ID":3,"Source":"b","Release":{"ID":2}}'),
		(4,'a','{"ID":4,"Source":"a","Release":{"ID":8}}'),
		(5,'e','{"ID":5,"Source":"e","State":"replaced"}'),
		(6,'f','{"ID":6,"Source":"f"}')`)
	if err != nil {
		t.Fatal(err)
	}
	var shown []int64
	listing, err := s.ReleasePage(t.Context(), 1, 0, nil, func(j Job) { shown = append(shown, j.ID) })
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Groups) != 3 || listing.Groups[0].Release != 2 || listing.Groups[1].Release != 8 || listing.Groups[2].Member ||
		!slices.Equal(shown, []int64{3, 4, 1, 2, 6}) {
		t.Fatalf("expected release 2 with b, release 8 with a and c, then only unassociated d and f: %v", shown)
	}
	target, group, blocked, err := s.PreviewLeave(t.Context(), 1)
	if err != nil || blocked != nil || target.ID != 1 || len(group) != 2 || group[0].ID != 4 || group[1].ID != 1 {
		t.Fatalf("release removal preview: target %d, %d members, error %v", target.ID, len(group), err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body='{' WHERE id=5`); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.PreviewLeave(t.Context(), 1); err == nil {
		t.Fatal("release comparison hid an unreadable track")
	}
	target, group, blocked, err = s.PreviewLeave(t.Context(), 2)
	if err != nil || blocked == nil || len(group) != 0 {
		t.Fatalf("unassociated track should show its own refusal: %v", err)
	}
}

func TestPreviewLeaveConcurrentMembership(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES
		(1,'a','{"ID":1,"Source":"a","Release":{"ID":8}}'),
		(2,'b','{"ID":2,"Source":"b","Release":{"ID":8}}')`); err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	var changed bool
	before := func(query string) error {
		if changed || query != "SELECT body FROM jobs ORDER BY id DESC" {
			return nil
		}
		_, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body,'$.Release') WHERE id=1`)
		changed = err == nil
		return err
	}
	reader := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: before, large: new(bool)})
	defer reader.Close()
	preview := &Store{db: reader}
	target, members, blocked, err := preview.PreviewLeave(t.Context(), 1)
	if err != nil || !changed || blocked != nil || len(members) != 2 || members[0].ID != target.ID {
		t.Fatalf("inconsistent removal preview: target %d, %d members, concurrent change %t, error %v", target.ID, len(members), changed, err)
	}
	target, members, blocked, err = preview.PreviewLeave(t.Context(), 1)
	if err != nil || blocked == nil || target.Release != nil || len(members) != 0 {
		t.Fatalf("subsequent preview missed removal: %v", err)
	}
}

// Pages split a release only for display: completeness covers every member,
// chosen tracks elsewhere are reported, and an undecodable row is named and
// refuses the listing. Rows are older records with only a few saved fields.
func TestReleasePageBoundariesChoicesAndUnreadableRows(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	insert := func(id int64, source, extra string) {
		t.Helper()
		body := fmt.Sprintf(`{"ID":%d,"Source":%q%s}`, id, source, extra)
		if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", id, source, body); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 99 {
		insert(int64(1000+i), fmt.Sprintf("r2/%03d", i), `,"Release":{"ID":2}`)
	}
	// Release 5 spans the page boundary at listing places 100 to 102.
	insert(1, "r5/c", `,"Release":{"ID":5}`)
	insert(2, "r5/a", `,"Release":{"ID":5},"Approved":{"Tags":{"DISCNUMBER":["1/1"],"TRACKNUMBER":["1/3"]}}`)
	insert(3, "r5/b", `,"Release":{"ID":5}`)
	for i := range 10 {
		insert(int64(2000+i), fmt.Sprintf("z/%02d", i), `,"State":"review"`)
	}
	insert(3000, "z/replaced", `,"State":"replaced"`)
	read := func(page int, release int64, chosen ...int64) (ReleaseListing, []int64) {
		t.Helper()
		var shown []int64
		l, err := s.ReleasePage(t.Context(), page, release, chosen, func(j Job) { shown = append(shown, j.ID) })
		if err != nil {
			t.Fatal(err)
		}
		return l, shown
	}
	first, shown := read(1, 0, 1, 1000, 3000, 9999)
	if first.Page != 1 || first.Pages != 2 || first.Previous != 0 || first.Next != 2 || first.Tracks != 112 || first.Outside != 10 || len(shown) != releasePageSize ||
		len(first.Groups) != 2 || first.Groups[0].Members != 99 || first.Groups[0].Partial() || shown[99] != 2 {
		t.Fatalf("page 1: %+v, last shown %d", first, shown[len(shown)-1])
	}
	split := first.Groups[1]
	if split.Release != 5 || split.First != 1 || split.Last() != 1 || split.Members != 3 || !split.Partial() || !strings.Contains(split.Completeness, "1 of 3 member(s) approved") || !strings.Contains(split.Completeness, "1 of 3 positions") {
		t.Fatalf("split release on page 1: %+v", split)
	}
	if len(first.Elsewhere) != 1 || first.Elsewhere[0].ID != 1 || first.Elsewhere[0].Page != 2 || first.Elsewhere[0].Release != 5 || !slices.Equal(first.Unlisted, []int64{3000, 9999}) {
		t.Fatalf("choices on page 1: elsewhere %+v, unlisted %v", first.Elsewhere, first.Unlisted)
	}
	second, shown := read(2, 0, 1, 1000)
	if second.Previous != 1 || second.Next != 0 || len(second.Groups) != 2 || second.Groups[0].First != 2 || second.Groups[0].Shown != 2 ||
		second.Groups[0].Completeness != split.Completeness || second.Groups[1].Member || second.Groups[1].Shown != 10 || !slices.Equal(shown[:2], []int64{3, 1}) ||
		len(second.Elsewhere) != 1 || second.Elsewhere[0].ID != 1000 || second.Elsewhere[0].Page != 1 {
		t.Fatalf("page 2: %+v, shown %v", second, shown)
	}
	if l, _ := read(9, 0); l.Page != 2 {
		t.Fatal("page beyond the listing was not clamped", l.Page)
	}
	if l, _ := read(2, 5); l.Page != 1 || l.ReleaseMissing {
		t.Fatal("release did not select the page of its first member", l.Page)
	}
	if l, _ := read(2, 7); l.Page != 1 || !l.ReleaseMissing {
		t.Fatal("missing release was not reported")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body='{' WHERE id IN (3, 2005)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.ID',42) WHERE id=1001`); err != nil {
		t.Fatal(err)
	}
	broken, shown := read(1, 0, 1)
	if broken.UnreadableTotal != 3 || !slices.Equal(broken.Unreadable, []int64{2005, 1001, 3}) || broken.Groups != nil || broken.Elsewhere != nil || broken.Tracks != 0 || len(shown) != 0 {
		t.Fatalf("unreadable rows hidden or listing shown: %+v", broken)
	}
}

// Members of a shown release are read from the same snapshot as the listing.
func TestReleasePageReadsOneSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES
		(1,'a','{"ID":1,"Source":"a","Release":{"ID":8}}'),
		(2,'b','{"ID":2,"Source":"b","Release":{"ID":8}}')`); err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	var changed bool
	before := func(query string) error {
		if changed || query != "SELECT body FROM jobs WHERE id=?" {
			return nil
		}
		_, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body,'$.Release') WHERE id=2`)
		changed = err == nil
		return err
	}
	reader := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: before, large: new(bool)})
	defer reader.Close()
	var members []Job
	l, err := (&Store{db: reader}).ReleasePage(t.Context(), 1, 0, nil, func(j Job) { members = append(members, j) })
	if err != nil || !changed || len(l.Groups) != 1 || l.Groups[0].Members != 2 || len(members) != 2 || members[1].Release == nil {
		t.Fatalf("listing mixed two snapshots: %+v, changed %t, error %v", l, changed, err)
	}
}

// A later track without approval joins only by confirmed identity, keeps its
// skip, and must agree with the release at its first approval; a change of
// its source before then removes the membership.
func TestReleaseLaterMemberSkipAndSourceChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	putSource(t, s, "Album/01.m4a", releaseTags("1/1", "1/3", "One"))
	putSource(t, s, "Album/02.m4a", releaseTags("1/1", "2/3", "Two"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "Album/01.m4a"), approveAndPublish(t, s, "Album/02.m4a")
	if e := s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Booklet"); e != nil {
		t.Fatal(e)
	}
	a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
	putSource(t, s, "Bonus/03.m4a", releaseTags("1/1", "2/3", "Three"))
	putSource(t, s, "Other/04.m4a", releaseTags("1", "4", "Four"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	c, d := jobAt(t, s, "Bonus/03.m4a"), jobAt(t, s, "Other/04.m4a")
	if e := s.Join([]int64{a.ID, c.ID}, revisions(a, b, c), false, "Booklet"); e == nil || !strings.Contains(e.Error(), "confirm") {
		t.Fatal("unapproved track joined without identity confirmation:", e)
	}
	if e := s.Action(c.ID, c.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	c = jobAt(t, s, c.Source)
	if e := s.Join([]int64{a.ID, c.ID}, revisions(a, b, c), true, "Booklet lists track 3"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	if c = jobAt(t, s, c.Source); c.State != "skipped" || c.Release == nil || c.Release.ID != 1 {
		t.Fatalf("skip or membership not kept: %s %+v", c.State, c.Release)
	}
	if e := s.Action(c.ID, c.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	c = jobAt(t, s, c.Source)
	c.Selected = &Selection{Candidate: Candidate{Store: "JP", TrackID: 30, CollectionID: 20, Title: "Store title", Album: "Store album", Disc: 1, Discs: 1, Track: 3, Tracks: 3}, AlbumArtist: "Store credit", SourceHash: c.SourceHash, UniqueTrack: true, Listed: 1, Total: 3}
	if e := s.save(&c); e != nil {
		t.Fatal(e)
	}
	c = jobAt(t, s, c.Source)
	// Storefront positions cannot repair an imported release conflict.
	m := shownMetadata(c)
	if e := s.Approve(c.ID, c.Revision, m, "Booklet", false, false, false, true, c.Profile); e == nil || !strings.Contains(e.Error(), "repeats disc 1, track 2") {
		t.Fatal("duplicate position approved:", e)
	}
	m.Tags = map[string][]string{}
	for k, v := range c.Proposed.Tags {
		m.Tags[k] = v
	}
	m.Tags["TRACKNUMBER"], m.Tags["ALBUM"] = []string{"3/3"}, []string{"Bonus album"}
	if e := s.Approve(c.ID, c.Revision, m, "Booklet", false, false, false, true, c.Profile); e == nil || !strings.Contains(e.Error(), "ALBUM of") {
		t.Fatal("different album approved:", e)
	}
	m.Tags["ALBUM"] = []string{"Album"}
	if e := s.Approve(c.ID, c.Revision, m, "Booklet", false, false, false, true, c.Profile); e != nil {
		t.Fatal(e)
	}
	if c = runAt(t, s, c.Source); c.State != "published" || c.Release == nil || c.FieldSources["TRACKNUMBER"] != "manual" || c.FieldSources["ALBUM"] != "imported" || c.FieldSources["ALBUMARTIST"] != "imported" || c.FieldSources["DISCNUMBER"] != "imported" {
		t.Fatalf("%s %+v %v", c.State, c.Release, c.FieldSources)
	}
	// A source changed after its scan is refused; after a new scan it joins,
	// and a later change removes the membership.
	putSource(t, s, d.Source, releaseTags("1", "4", "Four, changed"))
	a, b, c = jobAt(t, s, a.Source), jobAt(t, s, b.Source), jobAt(t, s, c.Source)
	if e := s.Join([]int64{a.ID, d.ID}, revisions(a, b, c, d), true, "Booklet"); e == nil || !strings.Contains(e.Error(), "changed") {
		t.Fatal("changed source joined:", e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	d = jobAt(t, s, d.Source)
	if e := s.Join([]int64{a.ID, d.ID}, revisions(a, b, c, d), true, "Booklet"); e != nil {
		t.Fatal(e)
	}
	putSource(t, s, d.Source, releaseTags("1", "4", "Four, again"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	if d = jobAt(t, s, d.Source); d.Release != nil || !strings.Contains(d.Message, "Association with release 1 removed") {
		t.Fatalf("membership kept after a source change: %s", d.Message)
	}
}

// runAt runs the next queued job and returns the job at rel.
func runAt(t *testing.T, s *Store, rel string) Job {
	t.Helper()
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal("job did not run:", e)
	}
	return jobAt(t, s, rel)
}

// Identifier verification of a member must agree with the release.
func TestReleaseIdentifierVerification(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "A/01.m4a", releaseTags("1", "1", "One", "MUSICBRAINZ_ALBUMID", idRelease))
	putSource(t, s, "B/02.m4a", releaseTags("1", "2", "Two", "MUSICBRAINZ_ALBUMID", idGroup))
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "A/01.m4a", "MusicBrainz release"), approveAndPublish(t, s, "B/02.m4a")
	if e := s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Booklet"); e != nil {
		t.Fatal("an unverified identifier blocked the association:", e)
	}
	b = jobAt(t, s, b.Source)
	key := keyOf(t, b, "MusicBrainz release")
	if e := s.VerifyIdentifiers(b.ID, b.Revision, map[string]Verification{key: {Evidence: "Sleeve"}}, nil); e == nil || !strings.Contains(e.Error(), "contradicts release") {
		t.Fatal("contradicting release identifier verified:", e)
	}
	if got := jobAt(t, s, b.Source); got.Revision != b.Revision || len(got.Approved.Verified) != 0 {
		t.Fatal("refused verification changed the track")
	}
}

// A same-identity link moves the membership in the same transaction. A
// different-identity decision keeps it until approval, which removes it with
// an explanation that survives a restart.
func TestReleaseLinkAndDifferentIdentity(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	ctx := context.Background()
	putSource(t, s, "Album/01.m4a", releaseTags("1", "1/2", "One"))
	putSource(t, s, "Album/02.m4a", releaseTags("1", "2/2", "Two"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "Album/01.m4a"), approveAndPublish(t, s, "Album/02.m4a")
	if e := s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Booklet"); e != nil {
		t.Fatal(e)
	}
	putSource(t, s, "Upgrade/01.m4a", releaseTags("1", "1/2", "One"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, n := jobAt(t, s, a.Source), jobAt(t, s, "Upgrade/01.m4a")
	if e := s.Link(n.ID, n.Revision, a.ID, a.Revision, "Same release, better source"); e != nil {
		t.Fatal(e)
	}
	a, n = jobAt(t, s, a.Source), jobAt(t, s, n.Source)
	if a.Release != nil || n.Release == nil || n.Release.ID != 1 || n.Release.Note != "Booklet" {
		t.Fatalf("membership did not move with the link: %+v %+v", a.Release, n.Release)
	}
	m := *n.Approved
	if e := s.Approve(n.ID, n.Revision, m, "Same release", true, false, false, true, n.Profile); e != nil {
		t.Fatal(e)
	}
	if n = runAt(t, s, n.Source); n.State != "published" || n.Release == nil {
		t.Fatalf("%s: %s", n.State, n.Message)
	}
	putSource(t, s, b.Source, releaseTags("1", "1/2", "Live version"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	b = jobAt(t, s, b.Source)
	if e := s.DecideIdentity(b.ID, b.Revision, true, nil, "Live recording"); e != nil {
		t.Fatal(e)
	}
	if b = jobAt(t, s, b.Source); b.Release == nil {
		t.Fatal("a different-identity decision removed the membership before approval")
	}
	// The new identity at another release's position is approved because it
	// leaves the release; it is not assumed to be on the same edition.
	if e := s.Approve(b.ID, b.Revision, b.Proposed, "Live recording", false, false, false, true, b.Profile); e != nil {
		t.Fatal(e)
	}
	if b = jobAt(t, s, b.Source); b.Release != nil || !strings.Contains(b.Message, "Association with release 1 removed") {
		t.Fatalf("different identity kept its membership: %s", b.Message)
	}
	s.Close()
	s = reopen()
	if b = runAt(t, s, b.Source); b.State != "published" || b.Release != nil {
		t.Fatalf("%s %+v", b.State, b.Release)
	}
	events, e := s.History(b.ID)
	if e != nil || !slices.ContainsFunc(events, func(v Event) bool { return strings.Contains(v.Message, "Association with release 1 removed") }) {
		t.Fatal("the removal is not in the history")
	}
	if n = jobAt(t, s, n.Source); n.Release == nil || n.Release.ID != 1 {
		t.Fatal("the remaining member lost its membership")
	}
}

// lastEvent is the latest history message of a job.
func lastEvent(t *testing.T, s *Store, id int64) string {
	t.Helper()
	events, e := s.History(id)
	if e != nil || len(events) == 0 {
		t.Fatal("no history:", e)
	}
	return events[len(events)-1].Message
}

// Removal from a release, of a published or an unapproved skipped member,
// changes only the membership and adds one history event without the
// evidence note. Stale versions and queued, processing or pending work are
// refused, and a release number is never used again, even after a restart.
func TestReleaseLeave(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	ctx := context.Background()
	putSource(t, s, "Album/01.m4a", releaseTags("1", "1/3", "One", "MUSICBRAINZ_ALBUMID", idRelease))
	putSource(t, s, "Album/02.m4a", releaseTags("1", "2/3", "Two"))
	putSource(t, s, "Bonus/03.m4a", releaseTags("1", "3/3", "Three"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "Album/01.m4a", "MusicBrainz release"), approveAndPublish(t, s, "Album/02.m4a")
	c := jobAt(t, s, "Bonus/03.m4a")
	const note = "Private booklet note"
	if e := s.Join([]int64{a.ID, b.ID, c.ID}, revisions(a, b, c), true, note); e != nil {
		t.Fatal(e)
	}
	b, c = jobAt(t, s, b.Source), jobAt(t, s, c.Source)
	if e := s.Action(c.ID, c.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	a, c = jobAt(t, s, a.Source), jobAt(t, s, c.Source)
	if got := lastEvent(t, s, a.ID); !strings.Contains(got, "Associated with release 1") || strings.Contains(got, note) || a.Message == got {
		t.Fatalf("association event %q, message %q", got, a.Message)
	}
	if e := s.Leave(a.ID, a.Revision-1); e == nil {
		t.Fatal("stale removal accepted")
	}
	for _, j := range []Job{a, c} {
		if e := s.Leave(j.ID, j.Revision); e != nil {
			t.Fatal(e)
		}
		got := jobAt(t, s, j.Source)
		if got.Release != nil || got.State != j.State || got.Message != j.Message || !reflect.DeepEqual(got.Approved, j.Approved) || !slices.Equal(got.Owned, j.Owned) {
			t.Fatalf("removal changed more than the membership: %+v", got)
		}
		if event := lastEvent(t, s, j.ID); !strings.Contains(event, "Removed from release 1") || strings.Contains(event, note) {
			t.Fatalf("removal event %q", event)
		}
		if e := s.Leave(got.ID, got.Revision); e == nil {
			t.Fatal("removal from no release accepted")
		}
	}
	if e := checkOwned(s.output, a.Owned); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(ctx); ran || e != nil {
		t.Fatal("removal queued work")
	}
	if e := s.Action(b.ID, b.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	b = jobAt(t, s, b.Source)
	if e := s.Leave(b.ID, b.Revision); e == nil || !strings.Contains(e.Error(), "queued") {
		t.Fatal("queued member removed:", e)
	}
	for _, j := range []Job{{Release: &Membership{ID: 1}, State: "active"}, {Release: &Membership{ID: 1}, State: "held", Pending: &Journal{}}} {
		if j.CanLeave() == nil {
			t.Fatalf("%s member with journal %v may leave", j.State, j.Pending != nil)
		}
	}
	if b = runAt(t, s, b.Source); b.State != "published" {
		t.Fatal(b.Message)
	}
	if e := s.Leave(b.ID, b.Revision); e != nil {
		t.Fatal(e)
	}
	// Release 1 has no member now; even one-member releases take new numbers.
	for want := int64(2); want <= 3; want++ {
		a = jobAt(t, s, a.Source)
		if e := s.Join([]int64{a.ID}, revisions(a), false, "Booklet"); e != nil {
			t.Fatal(e)
		}
		if a = jobAt(t, s, a.Source); a.Release == nil || a.Release.ID != want {
			t.Fatalf("release number %+v, want %d", a.Release, want)
		}
		if e := s.Leave(a.ID, a.Revision); e != nil {
			t.Fatal(e)
		}
		s.Close()
		s = reopen()
	}
}

// The submitted comparison must be exactly the current one: a member that
// left, an extra track and a missing track are refused.
func TestReleaseJoinNeedsExactComparison(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "A/01.m4a", releaseTags("1", "1", "One"))
	putSource(t, s, "B/02.m4a", releaseTags("1", "2", "Two"))
	putSource(t, s, "C/03.m4a", releaseTags("1", "3", "Three"))
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	a, b, c := approveAndPublish(t, s, "A/01.m4a"), approveAndPublish(t, s, "B/02.m4a"), approveAndPublish(t, s, "C/03.m4a")
	if e := s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Booklet"); e != nil {
		t.Fatal(e)
	}
	a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
	compared := revisions(a, b, c)
	extra := revisions(a, b, c)
	extra[99] = 1
	for _, seen := range []map[int64]int{extra, revisions(a, c)} {
		if e := s.Join([]int64{a.ID, c.ID}, seen, false, "Booklet"); e == nil || !strings.Contains(e.Error(), "changed") {
			t.Fatalf("comparison %v accepted: %v", seen, e)
		}
	}
	if e := s.Leave(b.ID, b.Revision); e != nil {
		t.Fatal(e)
	}
	if e := s.Join([]int64{a.ID, c.ID}, compared, false, "Booklet"); e == nil || !strings.Contains(e.Error(), "changed") {
		t.Fatal("comparison with a member that left accepted:", e)
	}
	if got := jobAt(t, s, c.Source); got.Release != nil {
		t.Fatal("refused association saved")
	}
}

// The folder guard compares only tracks in no release. Two explicit releases
// in one folder, and a confirmed different identity that leaves its release,
// are not held to a folder-mate's album; checks within a release stay.
func TestReleaseFolderGuardScope(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	edition := func(album, disc, track, title string) map[string][]string {
		tags := releaseTags(disc, track, title)
		tags["ALBUM"] = []string{album}
		return tags
	}
	putSource(t, s, "Mixed/01.m4a", edition("Edition A", "1", "1", "One"))
	putSource(t, s, "Mixed/02.m4a", edition("Edition B", "1", "1", "One"))
	putSource(t, s, "OtherA/02.m4a", edition("Edition A", "1", "2", "Two"))
	putSource(t, s, "OtherB/02.m4a", edition("Edition B", "1", "2", "Two"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a1, a2 := approveAndPublish(t, s, "Mixed/01.m4a"), approveAndPublish(t, s, "OtherA/02.m4a")
	b1, b2 := jobAt(t, s, "Mixed/02.m4a"), jobAt(t, s, "OtherB/02.m4a")
	if e := s.Approve(b1.ID, b1.Revision, b1.Proposed, "Booklet", false, false, false, true, b1.Profile); e == nil || !strings.Contains(e.Error(), "ALBUM must agree") {
		t.Fatal("folder guard missing for tracks in no release:", e)
	}
	if e := s.Join([]int64{a1.ID, a2.ID}, revisions(a1, a2), false, "Edition A booklet"); e != nil {
		t.Fatal(e)
	}
	if e := s.Join([]int64{b1.ID, b2.ID}, revisions(b1, b2), true, "Edition B booklet"); e != nil {
		t.Fatal(e)
	}
	b1 = approveAndPublish(t, s, b1.Source)
	b2 = jobAt(t, s, b2.Source)
	if e := s.Approve(b2.ID, b2.Revision, Metadata{Tags: edition("Edition A", "1", "2", "Two")}, "Booklet", false, false, false, true, b2.Profile); e == nil || !strings.Contains(e.Error(), "ALBUM of") {
		t.Fatal("release check missing:", e)
	}
	approveAndPublish(t, s, b2.Source)
	// A neighbor in no release is held to no member's album.
	putSource(t, s, "Mixed/03.m4a", edition("Loose album", "1", "3", "Three"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	approveAndPublish(t, s, "Mixed/03.m4a")
	// A different identity of a member leaves the release and is held neither
	// to the other release nor to the neighbor in no release in its folder.
	putSource(t, s, a1.Source, edition("Live album", "1", "1", "One, live"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a1 = jobAt(t, s, a1.Source)
	if e := s.DecideIdentity(a1.ID, a1.Revision, true, nil, "Live recording"); e != nil {
		t.Fatal(e)
	}
	a1 = jobAt(t, s, a1.Source)
	if e := s.Approve(a1.ID, a1.Revision, a1.Proposed, "Live recording", false, false, false, true, a1.Profile); e != nil {
		t.Fatal("folder guard overrode a confirmed different identity:", e)
	}
	if a1 = runAt(t, s, a1.Source); a1.State != "published" || a1.Release != nil {
		t.Fatalf("%s %+v", a1.State, a1.Release)
	}
	// Now in no release, it holds later tracks in no release to its album.
	putSource(t, s, "Mixed/04.m4a", edition("Loose album", "1", "4", "Four"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	n := jobAt(t, s, "Mixed/04.m4a")
	if e := s.Approve(n.ID, n.Revision, n.Proposed, "Booklet", false, false, false, true, n.Profile); e == nil || !strings.Contains(e.Error(), "must agree with approved track "+a1.Source) {
		t.Fatal("folder guard missing after the member left its release:", e)
	}
	// The page of the song knows it before the approval. It names the newest song first.
	folder, e := s.FolderValues(n)
	if e != nil || len(folder) != 3 || folder[0] != (FolderValue{"ALBUM", "Loose album", "Mixed/03.m4a"}) || folder[2] != (FolderValue{"ALBUM", "Live album", a1.Source}) {
		t.Fatalf("%+v %v", folder, e)
	}
	// A same-identity source upgrade keeps its unchanged saved album, which
	// differs from its neighbor in no release; a changed album must agree.
	putSource(t, s, a1.Source, edition("Live album", "1", "1", "One, live, upgraded source"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a1 = jobAt(t, s, a1.Source)
	m := *a1.Approved
	m.Tags = maps.Clone(m.Tags)
	m.Tags["ALBUM"] = []string{"Live album, remastered"}
	if e := s.Approve(a1.ID, a1.Revision, m, "Same recording", true, false, false, true, a1.Profile); e == nil || !strings.Contains(e.Error(), "ALBUM must agree with approved track Mixed/03.m4a") {
		t.Fatal("changed album of a same identity not held to the folder:", e)
	}
	if e := s.Approve(a1.ID, a1.Revision, *a1.Approved, "Same recording", true, false, false, true, a1.Profile); e != nil {
		t.Fatal("unchanged saved album refused at a same-identity upgrade:", e)
	}
	if a1 = runAt(t, s, a1.Source); a1.State != "published" || a1.Approved.Value("ALBUM") != "Live album" {
		t.Fatalf("%s: %s", a1.State, a1.Message)
	}
}

func TestAmbiguousPeerMembershipRefusesApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "Album/01.m4a", releaseTags("1/1", "1/3", "One"))
	putSource(t, s, "Album/02.m4a", releaseTags("1/1", "2/3", "Two"))
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := approveAndPublish(t, s, "Album/01.m4a")
	b := approveAndPublish(t, s, "Album/02.m4a")
	if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Synthetic booklet"); err != nil {
		t.Fatal(err)
	}
	a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
	putSource(t, s, "Bonus/03.m4a", releaseTags("1/1", "2/3", "Three"))
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := jobAt(t, s, "Bonus/03.m4a")
	if err := s.Join([]int64{a.ID, c.ID}, revisions(a, b, c), true, "Synthetic booklet"); err != nil {
		t.Fatal(err)
	}
	c = jobAt(t, s, c.Source)
	before := recoveryBody(t, s, c.ID)
	ambiguous := strings.TrimSuffix(recoveryBody(t, s, b.ID), "}") + `,"Release":null}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", ambiguous, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(c.ID, c.Revision, c.Proposed, "Separate synthetic review", false, false, false, true, c.Profile); err == nil {
		t.Fatal("approved a duplicate release position while a peer membership was ambiguous")
	}
	if recoveryBody(t, s, b.ID) != ambiguous || recoveryBody(t, s, c.ID) != before {
		t.Fatal("refused approval changed saved evidence")
	}
}
