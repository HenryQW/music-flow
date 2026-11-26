package flow

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func releaseReview(t *testing.T, s *Store) (Job, Job, ReleaseReusePage) {
	t.Helper()
	provider := &forbidLidarrProvider{}
	for _, client := range []*http.Client{s.Catalogue.client, s.MusicBrainz.client, s.AcoustID.client} {
		client.Transport = provider
	}
	t.Cleanup(func() {
		if provider.calls.Load() != 0 {
			t.Error("release reuse asked a provider")
		}
	})
	putSource(t, s, "A/one.m4a", releaseTags("1/1", "1/2", "One"))
	putSource(t, s, "B/two.m4a", releaseTags("1/1", "2/2", "Two"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := approveWith(t, s, "A/one.m4a", func(_ Job, m *Metadata) {
		m.Tags["ALBUM"], m.Tags["ALBUMARTIST"] = []string{"Accepted <album>"}, []string{"Credit B", "Credit A"}
	})
	joinAll(t, s, a.Source, "B/two.m4a")
	a, b := jobAt(t, s, a.Source), jobAt(t, s, "B/two.m4a")
	p, err := s.ReleaseValues(b.ID)
	if err != nil || p.Problem != "" || p.Token == "" {
		t.Fatal(p, err)
	}
	return a, b, p
}

func selectRelease(t *testing.T, s *Store, j Job, p ReleaseReusePage) Job {
	t.Helper()
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), Correctable, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestReleaseReuseMultipleReleases(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, b, p := releaseReview(t, s)
	b = selectRelease(t, s, b, p)
	if err := s.Approve(b.ID, b.Revision, shownMetadata(b), "Identity", false, false, false, true, b.Profile); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, "C/three.m4a", releaseTags("1/1", "3", "Three"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	joinAll(t, s, a.Source, b.Source, "C/three.m4a")
	j := jobAt(t, s, "C/three.m4a")
	want, err := s.ReleaseValues(j.ID)
	if err != nil || want.Problem != "" || len(want.Authority.Members) != 3 || len(want.Authority.Suppliers) != 2 {
		t.Fatal(want, err)
	}
	if want.Authority.Suppliers[0].ID != a.ID || want.Authority.Suppliers[1].ID != b.ID ||
		want.Authority.Suppliers[0].Sources["ALBUM"] != "manual" || want.Authority.Suppliers[1].Sources["ALBUM"] != "release member" {
		t.Fatal("supplier order or provenance changed", want.Authority)
	}
	// These saved approvals have no source files. Neither another release nor
	// an unassociated job can supply values or require source checks here.
	other := Job{Source: "other-release", State: "published", Approved: a.Approved, Release: &Membership{ID: j.Release.ID + 1}}
	unassociated := Job{Source: "unassociated", State: "published", Approved: a.Approved}
	if err := s.save(&other, &unassociated); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReleaseValues(j.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("other releases changed comparison or token", got, err)
	}
	bounded, err := s.ReviewReleaseValues(j.ID)
	if err != nil || !reflect.DeepEqual(bounded, want) {
		t.Fatal("bounded review changed supplier order, provenance, or token", bounded, err)
	}
	before, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	draft := form(j)
	draft["TITLE"] = "Saved core edit"
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, want.Token, draft, Correctable, true); err != nil {
		t.Fatal(err)
	}
	saved := jobAt(t, s, j.Source)
	if saved.State != "review" || saved.Approved != nil || saved.Revision != j.Revision+1 || saved.Shown("TITLE") != draft["TITLE"] ||
		saved.DraftRelease == nil || !reflect.DeepEqual(saved.DraftRelease.Authority, want.Authority) || !reflect.DeepEqual(saved.DraftRelease.Keys, Correctable) {
		t.Fatal("selection changed authority or save behavior", saved)
	}
	for _, previous := range before {
		if previous.ID == j.ID {
			continue
		}
		if current, err := s.Get(previous.ID); err != nil || !reflect.DeepEqual(current, previous) {
			t.Fatal("selection changed another job", err)
		}
	}
}

func TestReleaseReuseDecodeErrorsPrecedeAuthority(t *testing.T) {
	for _, membership := range []bool{true, false} {
		t.Run(fmt.Sprint(membership), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			older := Job{Source: "older unrelated"}
			j := Job{Source: "missing target", State: "review"}
			if membership {
				j.Release = &Membership{ID: 1}
			}
			supplier := Job{Source: "missing supplier", State: "published", Release: &Membership{ID: 1}, Approved: &Metadata{}}
			newer := Job{Source: "newer unrelated"}
			if err := s.save(&older, &j, &supplier, &newer); err != nil {
				t.Fatal(err)
			}
			jobs := []Job{older, j, supplier, newer}
			histories := make([][]Event, len(jobs))
			for i, job := range jobs {
				var err error
				if histories[i], err = s.History(job.ID); err != nil {
					t.Fatal(err)
				}
			}
			// A late decode error must precede membership and source checks.
			// When both ends are corrupt, the newest row's error must win.
			for _, corrupt := range []struct {
				id              int64
				source          string
				body            string
				cause           string
				newerMembership string
			}{{older.ID, older.Source, `{"Release":{"ID":2},"Proposed":{"Artwork":"invalid"}}`, "illegal base64 data at input byte 4", ""}, {newer.ID, newer.Source, `{"Release":{"ID":2},"Attempt":"invalid"}`, "cannot unmarshal string into Go struct field Job.Attempt", ""}, {older.ID, older.Source, `{"Release":{"ID":2},"Proposed":{"Artwork":"invalid"}}`, "illegal base64 data at input byte 4", `{"Source":"newer unrelated","Release":{"ID":2,"id":3}}`}} {
				if corrupt.newerMembership != "" {
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", corrupt.newerMembership, newer.ID); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", corrupt.body, corrupt.id); err != nil {
					t.Fatal(err)
				}
				before := make([]string, len(jobs))
				for i, job := range jobs {
					before[i] = recoveryBody(t, s, job.ID)
				}
				queue, files := maps.Clone(s.queued), recoveryFiles(t, s)
				_, want := s.List()
				if want == nil || !strings.Contains(want.Error(), corrupt.cause) {
					t.Fatal("wrong List decode error or precedence", want)
				}
				page, err := s.ReleaseValues(j.ID)
				if err == nil || err.Error() != want.Error() || !reflect.DeepEqual(page, ReleaseReusePage{}) {
					t.Fatal("comparison lost the List decode error", page, err, want)
				}
				page, err = s.ReviewReleaseValues(j.ID)
				if err == nil || err.Error() != want.Error() || !reflect.DeepEqual(page, ReleaseReusePage{}) {
					t.Fatal("bounded comparison lost the List decode error", page, err, want)
				}
				if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, "stale token", nil, Correctable, true); err == nil || err.Error() != want.Error() {
					t.Fatal("selection lost the List decode error", err, want)
				}
				for _, complete := range []bool{false, true} {
					err := s.Approve(j.ID, j.Revision, metadata(), "Identity", false, false, false, complete, j.Profile)
					cause := errors.Unwrap(err)
					if err == nil || err.Error() != fmt.Sprintf("job %d source %q: %s", corrupt.id, corrupt.source, want) || cause == nil || cause.Error() != want.Error() || reflect.TypeOf(cause) != reflect.TypeOf(want) {
						t.Fatal("approval lost the List decode error, source or precedence", err, want)
					}
				}
				if !reflect.DeepEqual(queue, s.queued) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("decode error changed queue or files")
				}
				for i, job := range jobs {
					if events, err := s.History(job.ID); err != nil || !reflect.DeepEqual(events, histories[i]) || recoveryBody(t, s, job.ID) != before[i] {
						t.Fatal("decode error changed jobs or history", err)
					}
				}
			}
		})
	}
}

func TestReleaseReuseChoicesAndGates(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, j, p := releaseReview(t, s)
	for _, keys := range [][]string{nil, {"TITLE"}, {"ALBUM", "ALBUM"}} {
		if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), keys, true); err == nil {
			t.Fatal("invalid choices accepted", keys)
		}
	}
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), Correctable, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	draft := form(j)
	draft["ALBUM"] = "Competing manual album"
	if err := s.SaveDraft(j.ID, j.Revision, draft); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p, _ = s.ReleaseValues(j.ID)
	if !p.Fields[0].Manual || p.Fields[0].Equal || p.Fields[0].Current[0] != draft["ALBUM"] {
		t.Fatal("manual comparison lost")
	}
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), Correctable, true); err == nil || !strings.Contains(err.Error(), "manual draft") {
		t.Fatal("manual choice overwritten", err)
	}
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
		t.Fatal("failed choice saved edits")
	}
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), []string{"ALBUMARTIST"}, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Shown("ALBUM") != draft["ALBUM"] || j.Shown("ALBUMARTIST") != a.Approved.Value("ALBUMARTIST") {
		t.Fatal("independent choice replaced an unselected manual value")
	}
	if err := s.DiscardReleaseValues(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p, _ = s.ReleaseValues(j.ID)
	// Returning to imported text in the same ordinary form explicitly removes
	// the competing draft before the release choice is saved.
	draft = form(j)
	draft["ALBUM"] = j.Proposed.Value("ALBUM")
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, draft, Correctable, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if got := jobAt(t, s, a.Source); !reflect.DeepEqual(got, a) {
		t.Fatal("supplier changed")
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("selection queued work", err)
	}
	for _, gate := range []string{"identity", "completion", "profile", "identifier", "manual", "order", "joined values"} {
		m, note, complete, profile := shownMetadata(j), "Identity", true, j.Profile
		switch gate {
		case "identity":
			note = ""
		case "completion":
			complete = false
		case "profile":
			profile = len(Profiles)
		case "identifier":
			m.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Evidence: "not offered"}}
		case "manual":
			m.Tags["ALBUM"] = []string{"Other manual choice"}
		case "order":
			m.Tags["ALBUMARTIST"] = []string{"Credit A", "Credit B"}
		case "joined values":
			m.Tags["ALBUMARTIST"] = []string{"Credit B\nCredit A"}
		}
		if err := s.Approve(j.ID, j.Revision, m, note, false, false, false, complete, profile); err == nil {
			t.Fatal("approval bypassed", gate)
		}
		if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
			t.Fatal("failed approval changed review", gate)
		}
	}
	if err := s.DiscardReleaseValues(j.ID, j.Revision, j.SourceHash, form(j), false); err == nil {
		t.Fatal("discard lacked consent")
	}
	draft = form(j)
	draft["ALBUM"] = "Explicit manual choice"
	if err := s.DiscardReleaseValues(j.ID, j.Revision, j.SourceHash, draft, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftRelease != nil || j.Shown("ALBUM") != draft["ALBUM"] || j.Shown("ALBUMARTIST") != j.Proposed.Value("ALBUMARTIST") {
		t.Fatal("discard lost manual edit or kept reuse default")
	}
	// Equal manual text remains a genuine manual choice, not borrowed provenance.
	p, _ = s.ReleaseValues(j.ID)
	draft = form(j)
	draft["ALBUM"] = a.Approved.Value("ALBUM")
	if err := s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, draft, Correctable, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FieldSources["ALBUM"] != "manual" || j.FieldSources["ALBUMARTIST"] != "release member" {
		t.Fatal("equal manual value lost its provenance")
	}
}

func TestReleaseReuseStaleAuthority(t *testing.T) {
	for _, change := range []string{"target review", "target leave", "supplier leave", "supplier revision", "supplier values", "supplier approval hash", "supplier different identity", "supplier source", "target source", "supplier missing", "target missing", "scanned source", "member joins", "disagreement", "skip", "pending"} {
		for _, phase := range []string{"select", "approve"} {
			t.Run(change+"/"+phase, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				a, j, p := releaseReview(t, s)
				if phase == "approve" {
					j = selectRelease(t, s, j, p)
				}
				switch change {
				case "target review":
					if err := s.SaveDraft(j.ID, j.Revision, map[string]string{"TITLE": "Later edit"}); err != nil {
						t.Fatal(err)
					}
				case "target leave":
					if err := s.Leave(j.ID, j.Revision); err != nil {
						t.Fatal(err)
					}
				case "supplier leave":
					if err := s.Leave(a.ID, a.Revision); err != nil {
						t.Fatal(err)
					}
				case "supplier revision":
					setState(t, s, a.Source, "failed")
				case "supplier values":
					tags := cloneTags(p.Authority.Suppliers[0].Tags)
					tags["ALBUM"] = []string{"New accepted album"}
					if err := s.ApplyCorrection(1, preview(t, s, tags), tags, "New credits"); err != nil {
						t.Fatal(err)
					}
				case "supplier approval hash":
					a.ApprovedSourceHash = ""
					if err := s.save(&a); err != nil {
						t.Fatal(err)
					}
				case "supplier different identity":
					putSource(t, s, a.Source, releaseTags("1/1", "1/2", "Different recording"))
					if _, err := s.Scan(t.Context()); err != nil {
						t.Fatal(err)
					}
					a = jobAt(t, s, a.Source)
					if err := s.DecideIdentity(a.ID, a.Revision, true, nil, "Different recording"); err != nil {
						t.Fatal(err)
					}
				case "supplier missing", "target missing":
					path := j.Source
					if change == "supplier missing" {
						path = a.Source
					}
					if err := os.Remove(filepath.Join(s.InputPath, path)); err != nil {
						t.Fatal(err)
					}
				case "supplier source", "target source":
					path := j.Source
					if change == "supplier source" {
						path = a.Source
					}
					if err := os.WriteFile(filepath.Join(s.InputPath, path), []byte("changed source"), 0600); err != nil {
						t.Fatal(err)
					}
				case "scanned source":
					putSource(t, s, j.Source, releaseTags("1/1", "2/2", "New source"))
					if _, err := s.Scan(t.Context()); err != nil {
						t.Fatal(err)
					}
				case "member joins", "disagreement":
					putSource(t, s, "C/three.m4a", releaseTags("1/1", "3", "Three"))
					if _, err := s.Scan(t.Context()); err != nil {
						t.Fatal(err)
					}
					joinAll(t, s, a.Source, j.Source, "C/three.m4a")
					if change == "disagreement" {
						third := jobAt(t, s, "C/three.m4a")
						third.Approved, third.ApprovedSourceHash = &third.Proposed, third.SourceHash
						if err := s.save(&third); err != nil {
							t.Fatal(err)
						}
						if got, err := s.ReleaseValues(j.ID); err != nil || !strings.Contains(got.Problem, "disagree") || got.Token != "" {
							t.Fatal("inconsistent approvals offered", got, err)
						}
					}
				case "skip":
					if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
						t.Fatal(err)
					}
				case "pending":
					j.Pending = &Journal{}
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
				before := jobAt(t, s, j.Source)
				jobs, err := s.List()
				if err != nil {
					t.Fatal(err)
				}
				histories := map[int64][]Event{}
				for _, job := range jobs {
					if histories[job.ID], err = s.History(job.ID); err != nil {
						t.Fatal(err)
					}
				}
				if phase == "select" {
					err = s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), Correctable, true)
				} else {
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile)
				}
				if err == nil {
					t.Fatal("stale action succeeded")
				}
				if got, err := s.List(); err != nil || !reflect.DeepEqual(got, jobs) {
					t.Fatal("failed approval changed jobs", err)
				}
				for id, history := range histories {
					if events, err := s.History(id); err != nil || !reflect.DeepEqual(events, history) {
						t.Fatal("failed approval changed history", err)
					}
				}
				if change == "target leave" || change == "scanned source" {
					if before.DraftRelease != nil || before.Release != nil {
						t.Fatal("source or membership change retained draft")
					}
				}
			})
		}
	}
}

func TestReleaseReuseRollback(t *testing.T) {
	for _, phase := range []string{"select", "discard", "approve"} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(phase+"/"+table, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j, p := releaseReview(t, s)
				if phase != "select" {
					j = selectRelease(t, s, j, p)
				}
				history, _ := s.History(j.ID)
				op := "UPDATE"
				if table == "history" {
					op = "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_reuse BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
				var err error
				switch phase {
				case "select":
					err = s.SelectReleaseValues(j.ID, j.Revision, j.SourceHash, p.Token, form(j), Correctable, true)
				case "discard":
					err = s.DiscardReleaseValues(j.ID, j.Revision, j.SourceHash, form(j), true)
				case "approve":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile)
				}
				after, _ := s.History(j.ID)
				if err == nil || !strings.Contains(err.Error(), "synthetic failure") || !reflect.DeepEqual(jobAt(t, s, j.Source), j) || !reflect.DeepEqual(history, after) {
					t.Fatal("failed transaction changed state", err)
				}
			})
		}
	}
}

func TestReleaseReuseIdentityAndLink(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	a, j, p := releaseReview(t, s)
	// Older approvals can lack field provenance. A correction note cannot
	// establish the source or historical value of their current album credit.
	delete(a.FieldSources, "ALBUM")
	a.Correction = &Correction{Release: a.Release.ID, Fields: []string{"ALBUM"}, Note: "Earlier credit decision"}
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	p, err := s.ReleaseValues(j.ID)
	if err != nil || p.Problem != "" || p.Authority.Suppliers[0].Sources["ALBUM"] != "" {
		t.Fatal("unknown provenance replaced by correction history", p, err)
	}
	j = selectRelease(t, s, j, p)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runAt(t, s, j.Source)
	decision := j.AcceptedRelease
	if decision.Authority.Suppliers[0].Sources["ALBUM"] != "" || !reflect.DeepEqual(decision.Authority.Suppliers[0].Tags, p.Authority.Suppliers[0].Tags) {
		t.Fatal("approval invented supplier provenance or changed its exact values")
	}
	if p, err := s.ReleaseValues(j.ID); err != nil || p.Token != "" {
		t.Fatal("approved member offered a first approval choice", err)
	}
	// Changed bytes keep the saved approval and its original provenance, but
	// never offer a new first-approval choice for the new source.
	putSource(t, s, j.Source, releaseTags("1/1", "2/2", "Upgraded source"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if p, _ := s.ReleaseValues(j.ID); p.Token != "" {
		t.Fatal("upgrade offered reuse")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Same identity", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runAt(t, s, j.Source)
	if !reflect.DeepEqual(j.AcceptedRelease, decision) || j.FieldSources["ALBUM"] != "release member" {
		t.Fatal("same identity lost provenance")
	}
	putSource(t, s, "C/linked.m4a", releaseTags("1/1", "2/2", "Linked source"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := jobAt(t, s, "C/linked.m4a")
	if err := s.SaveDraft(next.ID, next.Revision, map[string]string{"TITLE": "Prior manual title"}); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if err := s.Link(next.ID, next.Revision, j.ID, j.Revision, "Same identity"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	next, j = jobAt(t, s, next.Source), jobAt(t, s, j.Source)
	if !reflect.DeepEqual(next.AcceptedRelease, decision) || next.DraftRelease != nil {
		t.Fatal("link lost saved provenance or retained draft")
	}
	if err := s.CancelLink(next.ID, next.Revision, j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	next, j = jobAt(t, s, next.Source), jobAt(t, s, j.Source)
	if next.AcceptedRelease != nil || next.Shown("TITLE") != "Prior manual title" || !reflect.DeepEqual(j.AcceptedRelease, decision) {
		t.Fatal("cancellation did not restore exact approvals and review")
	}
	if err := s.Link(next.ID, next.Revision, j.ID, j.Revision, "Same identity"); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if err := s.DecideIdentity(next.ID, next.Revision, true, nil, "Another recording"); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if p, _ := s.ReleaseValues(next.ID); p.Token != "" {
		t.Fatal("different identity offered reuse")
	}
	if err := s.Approve(next.ID, next.Revision, shownMetadata(next), "Different identity", false, false, false, true, next.Profile); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if next.AcceptedRelease != nil || next.DraftRelease != nil || next.Release != nil || next.FieldSources["ALBUM"] != "imported" {
		t.Fatal("different identity inherited release values")
	}
}
