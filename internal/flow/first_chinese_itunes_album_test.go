package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func chineseITunesAlbumFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "album-chinese")
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The documented digital edition matches every track and position.", true); err != nil {
		t.Fatal(err)
	}
	return saveITunesAlbum(t, s, mustJob(t, s))
}

func convertITunesAlbum(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "The synthetic booklet identifies this album title as Traditional Chinese.", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, false); err == nil {
		t.Fatal("conversion consent bypassed")
	}
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestFirstChineseITunesAlbumApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := chineseITunesAlbumFixture(t, s)
			original := *j.ITunesAlbumReview()
			j = convertITunesAlbum(t, s, j)
			if j.Approved != nil || j.AcceptedITunesEdition != nil || j.Shown("ALBUM") != "繁体标题" || !reflect.DeepEqual(j.FirstChineseAlbumTitle.ITunes, &original) {
				t.Fatal("conversion lost original or granted authority")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, false, j.Profile); err == nil {
				t.Fatal("import consent bypassed")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				number, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, false); err == nil {
					t.Fatal("processing consent bypassed")
				}
				if err = s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if j.Approved.Value("ALBUM") != "繁体标题" || j.FieldSources["ALBUM"] != "manual" || j.AcceptedChineseAlbumTitle == nil || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle.ITunes, &original) || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumReview, &original) {
				t.Fatal("approval lost output or evidence")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.AcceptedChineseAlbumTitle == nil || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle.ITunes, &original) {
				t.Fatal("restart lost evidence")
			}
		})
	}
}

func TestFirstChineseITunesAlbumRefusals(t *testing.T) {
	for _, scenario := range []string{"language", "manual", "classical", "order", "source", "decision", "stale"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := chineseITunesAlbumFixture(t, s)
			switch scenario {
			case "language":
				if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "", true); err == nil {
					t.Fatal("missing language evidence accepted")
				}
				return
			case "manual":
				j.Draft = map[string]string{"ALBUM": "manual"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			case "order":
				j = saveAlbumChoice(t, s, j)
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "decision":
				j = convertITunesAlbum(t, s, j)
				j.FirstChineseAlbumTitle.ITunes.Title = "other"
				if err := j.checkFirstChineseAlbumTitle(shownMetadata(j)); err == nil {
					t.Fatal("changed original evidence was accepted")
				}
				return
			case "stale":
				if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "synthetic Chinese booklet", true); err != nil {
					t.Fatal(err)
				}
				old := j.Revision
				j = mustJob(t, s)
				if err := s.SaveFirstChineseAlbumTitle(j.ID, old, true); err == nil {
					t.Fatal("stale preview accepted")
				}
				return
			}
			if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "synthetic Chinese booklet", true); err == nil {
				t.Fatal("unsafe conversion accepted")
			}
		})
	}
}

func TestFirstChineseITunesAlbumNonWinning(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumFixture(t, s)
	j = saveAlbumChoice(t, s, j)
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveITunesAlbum(j.ID, j.Revision, strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ITunesAlbumReview().Provider != "MusicBrainz" {
		t.Fatal("wrong winning provider")
	}
	// MusicBrainz may be reviewed independently, but an iTunes snapshot must never be inferred.
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "synthetic Chinese booklet", true); err == nil {
		j = mustJob(t, s)
		if j.FirstChineseAlbumTitlePreview.ITunes != nil {
			t.Fatal("nonwinning iTunes selected")
		}
	}
}

func TestFirstChineseITunesAlbumLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := convertITunesAlbum(t, s, chineseITunesAlbumFixture(t, s))
	before := *j.FirstChineseAlbumTitle
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	data := "synthetic output"
	if err := s.output.WriteFile("library/old.m4a", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText(data)}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseAlbumTitle, &before) {
		t.Fatal("link cancellation lost conversion")
	}
}

func TestFirstChineseITunesAlbumRawEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := convertITunesAlbum(t, s, chineseITunesAlbumFixture(t, s))
	raw := recoveryBody(t, s, j.ID)
	altered := strings.Replace(raw, `"ITunes":{"Source":`, `"ITunes":{"Source":"duplicate","Source":`, 1)
	if altered == raw {
		t.Fatal("conversion snapshot missing")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("duplicate snapshot evidence accepted")
	}
	if recoveryBody(t, s, j.ID) != altered {
		t.Fatal("unsupported bytes were rewritten")
	}
}

func TestFirstChineseITunesAlbumGroupConflict(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := convertITunesAlbum(t, s, chineseITunesAlbumFixture(t, s))
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "Album/other.flac", mbReleaseID, 3))
			b.Proposed.Tags["ALBUM"] = []string{"Different"}
			if err := s.save(&b); err != nil {
				t.Fatal(err)
			}
			if initial {
				a = prepareInitial(t, s, a, initialInput(a))
				b = prepareInitial(t, s, b, initialInput(b))
				if _, err := s.PreviewInitial(revisions(a, b)); err == nil {
					t.Fatal("conflicting shared release accepted")
				}
			} else {
				b = identityApprove(t, s, b, false)
				if err := s.Approve(a.ID, a.Revision, shownMetadata(a), "identity", false, false, false, true, a.Profile); err == nil {
					t.Fatal("conflicting shared release accepted")
				}
			}
		})
	}
}

func TestFirstChineseITunesAlbumOrderChangesAfterPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumFixture(t, s)
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "synthetic Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err == nil {
		t.Fatal("changed source order accepted")
	}
}

func TestFirstChineseITunesAlbumHistory(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := identityApprove(t, s, convertITunesAlbum(t, s, chineseITunesAlbumFixture(t, s)), false)
	prior := j.AcceptedChineseAlbumTitle
	if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent new recording and edition"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "New identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.HistoricalAlbumTitles) != 1 || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, prior) || j.AcceptedChineseAlbumTitle != nil {
		t.Fatal("historical iTunes conversion lost or reused")
	}
}

func TestFirstChineseITunesAlbumOverlappingRequests(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumFixture(t, s)
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewFirstChineseAlbumTitle(ctx, j.ID, j.Revision, "First evidence", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("request did not reserve")
	}
	reserved := jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "", false); err == nil {
		t.Fatal("invalid newer request succeeded")
	}
	if err := s.saveFirstChineseAlbumTitlePreview(reserved, reserved.Revision, ChineseTitlePreview{}, nil); err == nil {
		t.Fatal("late preview saved")
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded request succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("request did not finish")
	}
	got := jobAt(t, s, j.Source)
	if got.FirstChineseAlbumTitlePreview != nil || got.FirstChineseAlbumTitleRequest != nil || !reflect.DeepEqual(got.ITunesAlbumReview(), j.ITunesAlbumReview()) {
		t.Fatal("late request changed evidence")
	}
}

func TestFirstChineseITunesAlbumTitleNullSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := convertITunesAlbum(t, s, chineseITunesAlbumFixture(t, s))
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FirstChineseAlbumTitle.ITunes',json('null')) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("null original iTunes title evidence was accepted")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("null original iTunes title evidence was rewritten")
	}
}
