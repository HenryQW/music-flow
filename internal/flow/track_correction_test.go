package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestTrackCorrectionIndependentFields(t *testing.T) {
	for _, keys := range [][]string{{"TITLE"}, {"ARTIST"}, {"TITLE", "ARTIST"}} {
		t.Run(strings.Join(keys, "+"), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := linkPair(t, s)
			j.Roles = map[string]RoleChoice{"CONDUCTOR": {Note: "Saved role"}}
			j.Work = &WorkChoice{Note: "Saved work"}
			delete(j.Approved.Tags, "LYRICS")
			j.Instrumental = &InstrumentalDecision{Source: j.Source, SourceHash: j.SourceHash, Note: "Saved instrumental", At: time.Now().UTC()}
			j.Approved.Tags["CONDUCTOR"], j.Approved.Tags["WORK"] = []string{"Conductor"}, []string{"Work"}
			j.Approved.Tags["CUSTOM"] = []string{"", "Exact optional value", "last"}
			j.Refresh = &Refresh{Number: 4, Revision: j.Revision + 1, SourceHash: j.SourceHash}
			j.LyricRefresh = &LyricChoice{SourceHash: j.SourceHash}
			j.RelationshipPreview = &RelationshipPreview{Revision: j.Revision + 1}
			j.RefreshedTitleResolution = &TitleResolution{Provider: "MusicBrainz", Value: "Historical refresh title"}
			j.Retry = &PublicationRetry{Count: 2}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := jobAt(t, s, j.Source)
			tags := map[string][]string{}
			for _, key := range keys {
				tags[key] = map[string][]string{"TITLE": {"Original <title>"}, "ARTIST": {"乙", "甲", "Original <credit>"}}[key]
			}
			note := "Booklet <private evidence>"
			if err := s.CorrectTrack(j.ID, j.Revision, tags, note, true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "queued" || j.Revision != before.Revision+1 || len(j.TrackCorrections) != len(keys) || j.Refresh != nil || j.LyricRefresh != nil || j.RelationshipPreview != nil || j.Retry != nil {
				t.Fatal("correction did not queue once with evidence and retire previews")
			}
			for key, values := range tags {
				c := j.TrackCorrections[key]
				if !slices.Equal(j.Approved.Tags[key], values) || j.FieldSources[key] != "manual" || !slices.Equal(c.Before, before.Approved.Tags[key]) || !slices.Equal(c.Values, values) || c.Source != before.Source || c.SourceHash != before.SourceHash || c.Note != note || c.At.IsZero() {
					t.Fatal("lost exact field evidence or order", key)
				}
			}
			// Compare the complete job after accounting only for authorized changes.
			want := before
			want.Approved = &Metadata{}
			*want.Approved = *before.Approved
			want.Approved.Tags = cloneTags(before.Approved.Tags)
			want.FieldSources = map[string]string{}
			for key, value := range before.FieldSources {
				want.FieldSources[key] = value
			}
			for key, values := range tags {
				want.Approved.Tags[key], want.FieldSources[key] = values, "manual"
			}
			want.State, want.Revision, want.Message, want.TrackCorrections = "queued", j.Revision, j.Message, j.TrackCorrections
			want.Refresh, want.LyricRefresh, want.RelationshipPreview, want.Retry = nil, nil, nil, nil
			if !reflect.DeepEqual(want, j) {
				t.Fatal("correction changed unrelated job data")
			}
			if err := checkOwned(s.output, before.Owned); err != nil {
				t.Fatal("correction changed old output", err)
			}
			history, err := s.History(j.ID)
			if err != nil || !strings.HasPrefix(history[len(history)-1].Message, "Direct correction approved:") || strings.Contains(history[len(history)-1].Message, note) {
				t.Fatal("missing generic correction History or evidence leaked", err)
			}
		})
	}
}

func TestTrackCorrectionRefusalsAndRollback(t *testing.T) {
	for _, reason := range []string{"consent", "identity", "evidence", "long-evidence", "invalid-evidence", "stale", "source", "missing-source", "output", "missing-output", "no-output", "no-approval", "approval", "empty-hash", "identity-note", "review", "queued", "active", "held", "failed", "skipped", "replaced", "journal", "no-selection", "other-field", "unchanged-title", "unchanged-artists", "empty", "blank-artist", "empty-artist", "many-artists", "multi-title", "newline", "control", "invalid-text", "long-value", "invalid-approval", "job-save", "history-save"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := linkPair(t, s)
			tags := map[string][]string{"TITLE": {"Corrected title"}, "ARTIST": {"Second", "First"}}
			note, identity, consent := "Original credits", true, true
			var err error
			switch reason {
			case "consent":
				consent = false
			case "identity":
				identity = false
			case "evidence":
				note = " \n "
			case "long-evidence":
				note = strings.Repeat("界", 667)
			case "invalid-evidence":
				note = string([]byte{0xff})
			case "source":
				err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600)
			case "missing-source":
				err = os.Remove(filepath.Join(s.InputPath, j.Source))
			case "output":
				err = s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600)
			case "missing-output":
				err = s.output.Remove(j.Owned[0].Path)
			case "no-output":
				j.Owned = nil
			case "no-approval":
				j.Approved = nil
			case "approval":
				j.ApprovedSourceHash = "older source"
			case "empty-hash":
				j.SourceHash, j.ApprovedSourceHash = "", ""
			case "identity-note":
				j.ApprovalNote = " "
			case "review", "queued", "active", "held", "failed", "skipped", "replaced":
				j.State = reason
			case "journal":
				j.Pending = &Journal{Directory: ".staging/keep"}
			case "no-selection":
				tags = nil
			case "other-field":
				tags["ALBUM"] = []string{"Not authorized"}
			case "unchanged-title":
				tags["TITLE"] = j.Approved.Tags["TITLE"]
			case "unchanged-artists":
				tags["ARTIST"] = j.Approved.Tags["ARTIST"]
			case "empty":
				tags["TITLE"] = nil
			case "blank-artist":
				tags["ARTIST"] = []string{"First", " "}
			case "empty-artist":
				tags["ARTIST"] = []string{""}
			case "many-artists":
				tags["ARTIST"] = slices.Repeat([]string{"Artist"}, 65)
			case "multi-title":
				tags["TITLE"] = []string{"First", "Second"}
			case "newline":
				tags["TITLE"] = []string{"First\nSecond"}
			case "control":
				tags["ARTIST"] = []string{"Unsafe\x00credit"}
			case "invalid-text":
				tags["TITLE"] = []string{string([]byte{0xff})}
			case "long-value":
				tags["TITLE"] = []string{strings.Repeat("x", 65537)}
			case "invalid-approval":
				j.Approved.Tags["ALBUM"] = nil
			}
			if err != nil {
				t.Fatal(err)
			}
			j.Refresh, j.LyricRefresh = &Refresh{Number: 3}, &LyricChoice{SourceHash: j.SourceHash}
			if err = s.save(&j); err != nil {
				t.Fatal(err)
			}
			rev := j.Revision
			if reason == "stale" {
				rev--
			}
			if reason == "job-save" || reason == "history-save" {
				op, table := "UPDATE", "jobs"
				if reason == "history-save" {
					op, table = "INSERT", "history"
				}
				if _, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_correction BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
			}
			before := jobAt(t, s, j.Source)
			history, err := s.History(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			err = s.CorrectTrack(j.ID, rev, tags, note, identity, consent)
			if err == nil {
				t.Fatal("unsafe correction accepted")
			}
			if (reason == "job-save" || reason == "history-save") && !strings.Contains(err.Error(), "synthetic failure") {
				t.Fatal("did not reach failed transaction", err)
			}
			after, err := s.History(j.ID)
			if err != nil || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
				t.Fatal("rejection changed job, evidence, previews or History", err)
			}
		})
	}
}

func TestTrackCorrectionPublicationLifecycle(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Original identity evidence", false, false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	original := j
	// Independent successive decisions must keep the earlier field's exact evidence.
	for _, tags := range []map[string][]string{{"TITLE": {"Original <title>"}}, {"ARTIST": {"乙", "甲", "Third credit"}}} {
		old := j
		if err := s.CorrectTrack(j.ID, j.Revision, tags, "Separate original <credits>", true, true); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if err := checkOwned(s.output, old.Owned); err != nil {
			t.Fatal("old output changed before validation", err)
		}
		decision := j.TrackCorrections
		s.Close()
		s = reopen()
		j = mustJob(t, s)
		if !reflect.DeepEqual(j.TrackCorrections, decision) {
			t.Fatal("restart lost correction evidence")
		}
		path := os.Getenv("PATH")
		t.Setenv("PATH", t.TempDir())
		j = runJob(t, s)
		if j.State != "failed" {
			t.Fatal("missing tool did not stop replacement", j.Message)
		}
		if err := checkOwned(s.output, old.Owned); err != nil {
			t.Fatal("failed replacement changed output", err)
		}
		t.Setenv("PATH", path)
		if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
			t.Fatal(err)
		}
		j = runJob(t, s)
		if j.State != "published" || j.PublishedStem != original.PublishedStem || j.Profile != 1 {
			t.Fatal("replacement lost stem or profile", j.Message)
		}
		m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
		if err != nil || !reflect.DeepEqual(m.Tags["TITLE"], j.Approved.Tags["TITLE"]) || !reflect.DeepEqual(m.Tags["ARTIST"], j.Approved.Tags["ARTIST"]) {
			t.Fatal("replacement tags differ", err)
		}
		if !reflect.DeepEqual(j.Approved.Tags["LYRICS"], original.Approved.Tags["LYRICS"]) || len(j.Owned) != len(original.Owned) {
			t.Fatal("correction lost lyrics or sidecar")
		}
	}
	decision := j.TrackCorrections
	if len(decision) != 2 {
		t.Fatal("later artist correction lost title evidence")
	}
	if h, err := fileHash(src); err != nil || h != original.SourceHash {
		t.Fatal("correction modified source", err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || !reflect.DeepEqual(decision, j.TrackCorrections) {
		t.Fatal("rebuild lost evidence", j.Message)
	}
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"New source tag"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.State != "review" {
		t.Fatal("changed source skipped review")
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Confirmed same recording and exact edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || !reflect.DeepEqual(decision, j.TrackCorrections) || j.TrackCorrections["TITLE"].SourceHash == j.SourceHash {
		t.Fatal("upgrade rewrote evidence version", j.Message)
	}
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Different recording"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.DecideIdentity(j.ID, j.Revision, true, []string{"TITLE", "ARTIST"}, "Different performance, carry values only"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	oldOutput := j.Owned
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "New recording and exact edition", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if len(j.TrackCorrections) != 0 || j.Approved.Value("TITLE") != decision["TITLE"].Values[0] {
		t.Fatal("different identity inherited evidence or lost explicit carried value")
	}
	if err := checkOwned(s.output, oldOutput); err != nil {
		t.Fatal("different identity removed old output before validation", err)
	}
}

func TestTrackCorrectionLinkAndHistoricalIdentity(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	if err := s.CorrectTrack(old.ID, old.Revision, map[string][]string{"TITLE": {"Manual original title"}}, "Booklet", true, true); err != nil {
		t.Fatal(err)
	}
	old = setState(t, s, old.Source, "published")
	decision, title, resolution := old.TrackCorrections, old.Title, old.TitleResolution
	if old.TitleRefreshable() || old.PriorityTitleRefreshable() {
		t.Fatal("historical provider decision authorized manual title refresh")
	}
	prior := j
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if !reflect.DeepEqual(decision, j.TrackCorrections) {
		t.Fatal("link or restart lost evidence")
	}
	if err := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if j.TrackCorrections != nil || !reflect.DeepEqual(old.TrackCorrections, decision) || !reflect.DeepEqual(prior.Draft, j.Draft) {
		t.Fatal("link cancellation did not restore evidence boundaries")
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and exact edition again"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "New source, same accepted identity", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.TrackCorrections, decision) || !reflect.DeepEqual(j.Title, title) || !reflect.DeepEqual(j.TitleResolution, resolution) {
		t.Fatal("same-identity link approval lost historical decisions")
	}
	// A later ordinary edit must not label different values with old evidence.
	j = setState(t, s, j.Source, "review")
	m := *j.Approved
	m.Tags = cloneTags(m.Tags)
	m.Tags["TITLE"] = []string{"Later ordinary manual edit"}
	if err := s.Approve(j.ID, j.Revision, m, "Same identity, later edit", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.TrackCorrections) != 0 || !reflect.DeepEqual(j.TitleResolution, resolution) {
		t.Fatal("later edit kept inapplicable correction evidence or lost provider identity")
	}
}

func TestTrackCorrectionKeepsReviewedProviderIdentity(t *testing.T) {
	for _, winner := range []string{"MusicBrainz", "iTunes"} {
		t.Run(winner, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src, provider := publishedRelationshipTitle(t, s, winner)
			identity, err := j.RelationshipIdentity()
			if err != nil {
				t.Fatal(err)
			}
			resolution, title, itunesTitle, calls := j.TitleResolution, j.Title, j.ITunesTitle, provider.count()
			if err = s.CorrectTrack(j.ID, j.Revision, map[string][]string{"TITLE": {"Manual corrected title"}}, "Documented original credits", true, true); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			check := func() {
				t.Helper()
				got, err := j.RelationshipIdentity()
				if j.State != "published" || err != nil || !reflect.DeepEqual(got, identity) || !reflect.DeepEqual(j.TitleResolution, resolution) || !reflect.DeepEqual(j.Title, title) || !reflect.DeepEqual(j.ITunesTitle, itunesTitle) || provider.count() != calls {
					t.Fatal("correction lost reviewed identity or requested a provider", err, j.Message)
				}
				if j.TitleRefreshable() || j.PriorityTitleRefreshable() {
					t.Fatal("historical identity authorized manual title refresh")
				}
				if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err == nil {
					t.Fatal("named provider title refresh accepted manual title")
				}
				if err := s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err == nil {
					t.Fatal("priority refresh accepted manual title")
				}
				if provider.count() != calls {
					t.Fatal("blocked refresh called a provider")
				}
			}
			check()
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			check()
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Source upgraded"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and exact edition after upgrade", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			check()
		})
	}
}
