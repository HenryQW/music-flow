package flow

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// approveWith approves the imported tags of a track awaiting its first
// approval after edit, and publishes it.
func approveWith(t *testing.T, s *Store, rel string, edit func(Job, *Metadata)) Job {
	t.Helper()
	j := jobAt(t, s, rel)
	m := j.Proposed
	m.Tags = cloneTags(m.Tags)
	edit(j, &m)
	if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	return runAt(t, s, rel)
}

func cloneTags(tags map[string][]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range tags {
		out[k] = slices.Clone(v)
	}
	return out
}

// setState saves a synthetic state, such as a failure, under the store lock.
func setState(t *testing.T, s *Store, rel, state string) Job {
	t.Helper()
	j := jobAt(t, s, rel)
	j.State, j.Message = state, "Synthetic "+state+" state."
	s.mu.Lock()
	e := s.save(&j)
	s.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	return jobAt(t, s, rel)
}

func joinAll(t *testing.T, s *Store, rels ...string) {
	t.Helper()
	var ids []int64
	seen := map[int64]int{}
	for _, rel := range rels {
		j := jobAt(t, s, rel)
		ids, seen[j.ID] = append(ids, j.ID), j.Revision
	}
	if e := s.Join(ids, seen, true, "Booklet"); e != nil {
		t.Fatal(e)
	}
}

func preview(t *testing.T, s *Store, tags map[string][]string) int64 {
	t.Helper()
	if e := s.PreviewCorrection(1, tags); e != nil {
		t.Fatal(e)
	}
	c, e := s.Correction(1)
	if e != nil || c.Preview == nil {
		t.Fatal("no preview:", e)
	}
	return c.Preview.Number
}

var deluxe = map[string][]string{"ALBUM": {"Album (deluxe)"}, "ALBUMARTIST": {"Artist"}}

// A release-wide correction applies exactly the previewed album values to
// every approved member as manual corrections in one step. Published members
// are queued and replaced one by one; skipped, failed and unapproved members
// keep their state, and unapproved members are not approved.
func TestReleaseCorrection(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	ctx := context.Background()
	manual := func(album string) map[string][]string {
		tags := releaseTags("1/2", "1/1", "One", "MUSICBRAINZ_ALBUMID", idRelease)
		tags["ALBUM"] = []string{album}
		return tags
	}
	putSource(t, s, "R/CD1/01.m4a", manual("Album"))
	for rel, track := range map[string]string{"R/CD2/01.m4a": "1", "R/CD2/02.m4a": "2", "R/CD2/03.m4a": "3"} {
		tags := releaseTags("2/2", track, "Track "+track)
		tags["ALBUM"] = []string{"Album (manual)"}
		putSource(t, s, rel, tags)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a := approveWith(t, s, "R/CD1/01.m4a", func(j Job, m *Metadata) {
		m.Tags["ALBUM"] = []string{"Album (manual)"}
		m.Verified = map[string]Verification{keyOf(t, j, "MusicBrainz release"): {Evidence: "Booklet"}}
	})
	b := approveAndPublish(t, s, "R/CD2/01.m4a")
	approveAndPublish(t, s, "R/CD2/03.m4a")
	d := setState(t, s, "R/CD2/03.m4a", "failed")
	c := jobAt(t, s, "R/CD2/02.m4a")
	if e := s.Action(c.ID, c.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	joinAll(t, s, a.Source, b.Source, c.Source, d.Source)
	for _, rel := range []string{a.Source, b.Source, d.Source} {
		savedRetry(t, s, jobAt(t, s, rel))
	}
	before := map[string]Job{}
	for _, rel := range []string{a.Source, b.Source, c.Source, d.Source} {
		before[rel] = jobAt(t, s, rel)
	}
	if e := s.ApplyCorrection(1, 1, deluxe, "Booklet"); e == nil {
		t.Fatal("approval without a preview accepted")
	}
	first := preview(t, s, deluxe)
	page, _ := s.Correction(1)
	if page.Blocked != nil || len(page.Rows) != 4 {
		t.Fatalf("preview: %v %d rows", page.Blocked, len(page.Rows))
	}
	for _, r := range page.Rows {
		got, j := jobAt(t, s, r.Job.Source), before[r.Job.Source]
		if got.Revision != j.Revision {
			t.Fatal("preview changed a track")
		}
		switch r.Job.Source {
		case a.Source:
			if !slices.Equal(r.Replaces, []string{"ALBUM"}) || r.Sources["ALBUM"] != "manual" {
				t.Fatalf("manual correction not reported: %+v", r)
			}
		case b.Source:
			if r.Replaces != nil || r.Sources["ALBUM"] != "imported" || !strings.Contains(r.Effect, "queued") {
				t.Fatalf("published member: %+v", r)
			}
		case c.Source:
			if r.Approved || !strings.Contains(r.Effect, "Not approved and skipped") {
				t.Fatalf("unapproved member: %+v", r)
			}
		case d.Source:
			if !strings.Contains(r.Effect, "stays failed") {
				t.Fatalf("failed member: %+v", r)
			}
		}
	}
	for _, tc := range []struct {
		number int64
		tags   map[string][]string
		note   string
	}{{first, map[string][]string{"ALBUM": {"Tampered"}, "ALBUMARTIST": {"Artist"}}, "Booklet"}, {first + 1, deluxe, "Booklet"}, {first, deluxe, " "}} {
		if e := s.ApplyCorrection(1, tc.number, tc.tags, tc.note); e == nil {
			t.Fatalf("approval %d %v %q accepted", tc.number, tc.tags, tc.note)
		}
	}
	// A member that changed after the preview makes it stale.
	c = jobAt(t, s, c.Source)
	if e := s.Action(c.ID, c.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	c = jobAt(t, s, c.Source)
	if e := s.Action(c.ID, c.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	if e := s.ApplyCorrection(1, first, deluxe, "Booklet"); e == nil || !strings.Contains(e.Error(), "preview the correction again") {
		t.Fatal("stale preview approved:", e)
	}
	second := preview(t, s, deluxe)
	if second <= first {
		t.Fatal("preview number reused")
	}
	if e := s.ApplyCorrection(1, first, deluxe, "Booklet"); e == nil {
		t.Fatal("superseded preview approved")
	}
	c = jobAt(t, s, c.Source)
	if e := s.ApplyCorrection(1, second, cloneTags(deluxe), "Booklet credits checked"); e != nil {
		t.Fatal(e)
	}
	if e := s.ApplyCorrection(1, second, deluxe, "Booklet credits checked"); e == nil {
		t.Fatal("replayed approval accepted")
	}
	if page, e := s.Correction(1); e != nil || page.Preview != nil {
		t.Fatal("the approved preview is still offered:", e)
	}
	for rel, state := range map[string]string{a.Source: "queued", b.Source: "queued", d.Source: "failed"} {
		got, j := jobAt(t, s, rel), before[rel]
		want := cloneTags(j.Approved.Tags)
		want["ALBUM"] = []string{"Album (deluxe)"}
		if got.State != state || got.Retry != nil || !reflect.DeepEqual(got.Approved.Tags, want) || !reflect.DeepEqual(got.Approved.Verified, j.Approved.Verified) ||
			got.FieldSources["ALBUM"] != "manual" || got.FieldSources["ALBUMARTIST"] != j.FieldSources["ALBUMARTIST"] || !slices.Equal(got.Owned, j.Owned) ||
			got.Correction == nil || got.Correction.Note != "Booklet credits checked" || !slices.Equal(got.Correction.Fields, []string{"ALBUM"}) {
			t.Fatalf("%s after correction: %s %+v %+v", rel, got.State, got.Approved.Tags, got.FieldSources)
		}
		if event := lastEvent(t, s, got.ID); !strings.Contains(event, "Release-wide correction of release 1") || strings.Contains(event, "Booklet") || strings.Contains(event, "deluxe") {
			t.Fatalf("history event %q", event)
		}
	}
	if got := jobAt(t, s, c.Source); got.Revision != c.Revision || got.Approved != nil || got.State != "skipped" {
		t.Fatal("unapproved member changed")
	}
	// Publication runs one track at a time; the next copy keeps its old values
	// until its own replacement is validated, also across a restart.
	if a = runAt(t, s, a.Source); a.State != "published" || published(t, s, a)["ALBUM"][0] != "Album (deluxe)" {
		t.Fatalf("%s: %s", a.State, a.Message)
	}
	if b = jobAt(t, s, b.Source); b.State != "queued" || published(t, s, b)["ALBUM"][0] != "Album (manual)" {
		t.Fatal("second copy replaced early")
	}
	s.Close()
	s = reopen()
	if b = runAt(t, s, b.Source); b.State != "published" || published(t, s, b)["ALBUM"][0] != "Album (deluxe)" {
		t.Fatalf("%s: %s", b.State, b.Message)
	}
	// The unapproved member's first approval must agree with the correction.
	if e := s.Action(c.ID, c.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	c = jobAt(t, s, c.Source)
	if e := s.Approve(c.ID, c.Revision, c.Proposed, "Booklet", false, false, false, true, c.Profile); e == nil || !strings.Contains(e.Error(), "ALBUM of") {
		t.Fatal("old album approved for an unapproved member:", e)
	}
	p, e := s.ReleaseValues(c.ID)
	if e != nil || p.Problem != "" || len(p.Fields) != 2 || p.Fields[0].Equal || !p.Fields[1].Equal {
		t.Fatal("accepted value comparison", p, e)
	}
	draft := form(c)
	draft["TITLE"], draft[NoteField] = "Manual track title", "Booklet"
	if e = s.SelectReleaseValues(c.ID, c.Revision, c.SourceHash, p.Token, draft, []string{"ALBUM"}, true); e != nil {
		t.Fatal(e)
	}
	c = jobAt(t, s, c.Source)
	if c.Approved != nil || c.State != "review" || c.Shown("ALBUM") != "Album (deluxe)" || c.Shown("TITLE") != "Manual track title" || c.DraftNote != "Booklet" || c.Proposed.Value("ALBUM") != "Album (manual)" {
		t.Fatal("selection changed approval or lost review edits", c)
	}
	decision := c.DraftRelease
	s.Close()
	s = reopen()
	c = jobAt(t, s, c.Source)
	if !reflect.DeepEqual(c.DraftRelease, decision) {
		t.Fatal("restart lost exact decision")
	}
	if e = s.Approve(c.ID, c.Revision, shownMetadata(c), "Booklet", false, false, false, true, c.Profile); e != nil {
		t.Fatal(e)
	}
	c = runAt(t, s, c.Source)
	if c.State != "published" || c.DraftRelease != nil || !reflect.DeepEqual(c.AcceptedRelease, decision) || c.FieldSources["ALBUM"] != "release member" || c.FieldSources["ALBUMARTIST"] != "imported" || c.FieldSources["TITLE"] != "manual" || published(t, s, c)["ALBUM"][0] != "Album (deluxe)" {
		t.Fatal("release values did not publish with genuine provenance", c)
	}
	if h, e := rootHash(s.input, c.Source); e != nil || h != c.SourceHash {
		t.Fatal("source changed", e)
	}
}

// A correction is refused as a whole, with no value changed, while a member
// is queued, has a changed or missing source, awaits review, has changed
// output or left the release after the preview. Changed output holds a
// published member and leaves a skipped member skipped.
func TestReleaseCorrectionRefusals(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	putSource(t, s, "A/01.m4a", releaseTags("1", "1", "One"))
	putSource(t, s, "B/02.m4a", releaseTags("1", "2", "Two"))
	putSource(t, s, "C/03.m4a", releaseTags("1", "3", "Three"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "A/01.m4a"), approveAndPublish(t, s, "B/02.m4a")
	approveAndPublish(t, s, "C/03.m4a")
	e3 := setState(t, s, "C/03.m4a", "failed")
	if e := s.Action(e3.ID, e3.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	joinAll(t, s, a.Source, b.Source, e3.Source)
	unchanged := func() {
		t.Helper()
		for _, rel := range []string{a.Source, b.Source, e3.Source} {
			if j := jobAt(t, s, rel); j.Approved.Value("ALBUM") != "Album" || j.Correction != nil {
				t.Fatalf("%s changed by a refused correction", rel)
			}
		}
	}
	refused := func(want string) {
		t.Helper()
		n := preview(t, s, deluxe)
		if e := s.ApplyCorrection(1, n, deluxe, "Booklet"); e == nil || !strings.Contains(e.Error(), want) {
			t.Fatalf("want %q, got %v", want, e)
		}
		unchanged()
	}
	b = jobAt(t, s, b.Source)
	if e := s.Action(b.ID, b.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	refused("queued")
	runAt(t, s, b.Source)
	src := filepath.Join(s.InputPath, a.Source)
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(src, append(slices.Clone(data), 0), 0600); e != nil {
		t.Fatal(e)
	}
	refused("source changed or is missing")
	if e = os.Remove(src); e != nil {
		t.Fatal(e)
	}
	refused("source changed or is missing")
	if e = os.WriteFile(src, data, 0600); e != nil {
		t.Fatal(e)
	}
	// External output edits are detected, never overwritten.
	for _, j := range []Job{b, e3} {
		f := filepath.Join(s.OutputPath, jobAt(t, s, j.Source).Owned[0].Path)
		if e = os.WriteFile(f, []byte("edited"), 0644); e != nil {
			t.Fatal(e)
		}
	}
	refused("owned output changed")
	if got := jobAt(t, s, b.Source); got.State != "held" {
		t.Fatal("changed output did not hold the published member:", got.State)
	}
	if got := jobAt(t, s, e3.Source); got.State != "skipped" {
		t.Fatal("skip decision cleared:", got.State)
	}
	if got, _ := os.ReadFile(filepath.Join(s.OutputPath, jobAt(t, s, b.Source).Owned[0].Path)); string(got) != "edited" {
		t.Fatal("external edit overwritten")
	}
	refused("held")
	// A changed source that was scanned awaits review.
	putSource(t, s, a.Source, releaseTags("1", "1", "One, upgraded"))
	if _, e = s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	refused("awaits review")
	// A member that leaves after the preview makes it stale.
	n := preview(t, s, deluxe)
	e3 = jobAt(t, s, e3.Source)
	if e = s.Leave(e3.ID, e3.Revision); e != nil {
		t.Fatal(e)
	}
	if e = s.ApplyCorrection(1, n, deluxe, "Booklet"); e == nil || !strings.Contains(e.Error(), "preview the correction again") {
		t.Fatal("stale preview approved:", e)
	}
}

// A same-identity link carries the corrected values and their evidence; a
// different identity does not carry the evidence.
func TestReleaseCorrectionLink(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	putSource(t, s, "A/01.m4a", releaseTags("1", "1", "One"))
	putSource(t, s, "B/02.m4a", releaseTags("1", "2", "Two"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "A/01.m4a"), approveAndPublish(t, s, "B/02.m4a")
	joinAll(t, s, a.Source, b.Source)
	if e := s.ApplyCorrection(1, preview(t, s, deluxe), deluxe, "Booklet"); e != nil {
		t.Fatal(e)
	}
	runAt(t, s, a.Source)
	runAt(t, s, b.Source)
	putSource(t, s, "Upgrade/01.m4a", releaseTags("1", "1", "One"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	a, n := jobAt(t, s, a.Source), jobAt(t, s, "Upgrade/01.m4a")
	if e := s.Link(n.ID, n.Revision, a.ID, a.Revision, "Same release"); e != nil {
		t.Fatal(e)
	}
	n = jobAt(t, s, n.Source)
	if n.Correction == nil || n.Correction.Note != "Booklet" || n.FieldSources["ALBUM"] != "manual" || n.Approved.Value("ALBUM") != "Album (deluxe)" {
		t.Fatalf("link lost the correction: %+v", n.Correction)
	}
	if e := s.Approve(n.ID, n.Revision, *n.Approved, "Same release", true, false, false, true, n.Profile); e != nil {
		t.Fatal(e)
	}
	if n = runAt(t, s, n.Source); n.State != "published" || n.Correction == nil || published(t, s, n)["ALBUM"][0] != "Album (deluxe)" {
		t.Fatalf("%s: %s", n.State, n.Message)
	}
	putSource(t, s, b.Source, releaseTags("1", "2", "Two, live"))
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	b = jobAt(t, s, b.Source)
	if b.Correction == nil {
		t.Fatal("a changed source lost the evidence before its decision")
	}
	if e := s.DecideIdentity(b.ID, b.Revision, true, nil, "Live recording"); e != nil {
		t.Fatal(e)
	}
	b = jobAt(t, s, b.Source)
	if e := s.Approve(b.ID, b.Revision, b.Proposed, "Live recording", false, false, false, true, b.Profile); e != nil {
		t.Fatal(e)
	}
	if b = jobAt(t, s, b.Source); b.Correction != nil {
		t.Fatal("a different identity carried the correction evidence")
	}
}
