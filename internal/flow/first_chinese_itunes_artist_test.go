package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Keep the independently reviewed MusicBrainz credit as a competing source.
func firstITunesArtistReview(t *testing.T, s *Store) Job {
	t.Helper()
	order := s.Settings().Priority
	i := slices.Index(order, "iTunes")
	order[0], order[i] = order[i], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	j := firstArtistReview(t, s)
	j = priorityCandidate(t, s, j, "繁體中文")
	j.Selected.Artist = "繁體藝人"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Synthetic original credit and same performance", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftArtistResolution.Provider != "iTunes" || j.firstChineseArtistEligible(s.Settings().Priority) != nil {
		t.Fatal("reviewed iTunes artist did not win")
	}
	return j
}

func saveFirstITunesArtist(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese artist evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
		t.Fatal("artist conversion saved without separate consent")
	}
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestFirstChineseITunesArtistCombinedApprovals(t *testing.T) {
	for _, artistFirst := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("artistFirst=%t/initial=%t", artistFirst, initial), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := firstITunesArtistReview(t, s)
				j = reviewPriorityITunes(t, s, j)
				originalArtist, originalResolution := *j.DraftITunesArtist, *j.DraftArtistResolution
				originalTitle, titleResolution := *j.DraftITunesTitle, *j.DraftResolution
				title := func() {
					t.Helper()
					if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese title evidence", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
						t.Fatal("title conversion saved without separate consent")
					}
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				}
				artist := func() { j = saveFirstITunesArtist(t, s, j) }
				if artistFirst {
					artist()
					title()
				} else {
					title()
					artist()
				}
				artistPreview, titlePreview := j.FirstChineseArtist.Preview, j.FirstChineseTitle.Preview
				if j.Approved != nil || j.Pending != nil || j.Shown("ARTIST") != "繁体艺人" || j.Shown("TITLE") != "繁体中文" {
					t.Fatal("conversion changed processing authority or lost proposed values")
				}
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err == nil {
					t.Fatal("conversion bypassed identity evidence")
				}
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity", false, false, false, false, j.Profile); err == nil {
					t.Fatal("conversion bypassed processing consent")
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				if !reflect.DeepEqual(j.FirstChineseArtist.Preview, artistPreview) || !reflect.DeepEqual(j.FirstChineseTitle.Preview, titlePreview) {
					t.Fatal("restart lost independent evidence")
				}
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					if err = s.ApplyInitial(n, false); err == nil {
						t.Fatal("initial approval bypassed consent")
					}
					if err = s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				} else {
					j = identityApprove(t, s, j, false)
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				if j.Approved == nil || !slices.Equal(j.Approved.Tags["ARTIST"], []string{"繁体艺人"}) || j.Approved.Value("TITLE") != "繁体中文" || j.FieldSources["ARTIST"] != "manual" || !reflect.DeepEqual(j.ITunesArtist, &originalArtist) || !reflect.DeepEqual(j.ArtistResolution, &originalResolution) || !reflect.DeepEqual(j.ITunesTitle, &originalTitle) || !reflect.DeepEqual(j.TitleResolution, &titleResolution) {
					t.Fatal("approval lost original decisions, converted output or provenance")
				}
				if len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].Preview, artistPreview) || j.ChineseArtistHistory[0].PriorFieldSource != "iTunes" || len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].Preview, titlePreview) || j.TrackCorrections["ARTIST"].ArtistConversion == nil {
					t.Fatal("approval lost conversion evidence")
				}
			})
		}
	}
}

func TestFirstChineseITunesArtistStaleEvidence(t *testing.T) {
	for _, mutation := range []string{"source bytes", "source hash", "choice source", "choice credit", "selection", "priority", "alias", "classical", "classification", "identity", "resolution order"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveFirstITunesArtist(t, s, firstITunesArtistReview(t, s))
			switch mutation {
			case "source bytes":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "source hash":
				j.SourceHash = "changed"
			case "choice source":
				j.DraftITunesArtist.Source = "changed"
			case "choice credit":
				j.DraftITunesArtist.Note = "changed evidence"
			case "selection":
				j.Selected.Artist = "changed artist"
			case "priority":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "alias":
				j.Proposed.Tags["artist"] = []string{"alias"}
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
			case "classification":
				j.DraftClassification = &ClassificationDraft{}
			case "identity":
				j.RecordingIdentityDraft().RecordingAt = time.Time{}
			case "resolution order":
				j.DraftArtistResolution.Order[0], j.DraftArtistResolution.Order[1] = j.DraftArtistResolution.Order[1], j.DraftArtistResolution.Order[0]
			}
			if mutation != "source bytes" && mutation != "priority" {
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("approved stale artist evidence")
			}
			if got := jobAt(t, s, j.Source); got.Approved != nil || got.Pending != nil {
				t.Fatal("stale evidence granted authority")
			}
		})
	}
}

func TestFirstChineseITunesArtistRequiresIndependentReviews(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstITunesArtistReview(t, s)
	for _, tc := range []struct {
		name     string
		index    int
		evidence string
		chinese  bool
	}{
		{"missing language confirmation", 0, "Synthetic evidence", false},
		{"missing evidence", 0, "", true},
		{"wrong value", 1, "Synthetic evidence", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, tc.index, tc.evidence, tc.chinese); err == nil {
				t.Fatal("accepted incomplete per-value review")
			}
			j = jobAt(t, s, j.Source)
		})
	}
	j.DraftITunesArtist = nil
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic evidence", true); err == nil {
		t.Fatal("accepted artist without original credit review")
	}
}

func TestFirstChineseITunesArtistLinkCancel(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveFirstITunesArtist(t, s, firstITunesArtistReview(t, s))
	before := j.FirstChineseArtist
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.FirstChineseArtist != nil {
		t.Fatal("linked output inherited conversion")
	}
	if err := s.PreviewFirstChineseArtist(context.Background(), linked.ID, linked.Revision, 0, "Synthetic Chinese evidence", true); err == nil {
		t.Fatal("linked source accepted conversion")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseArtist, before) || j.Shown("ARTIST") != "繁体艺人" {
		t.Fatal("link cancellation lost conversion")
	}
	_ = identityApprove(t, s, j, false)
}

func TestFirstChineseITunesArtistStandaloneApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "itunes-only.flac", mbReleaseID, 3))
	j = priorityCandidate(t, s, j, "Store title")
	j.Selected.Artist = "繁體藝人"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Synthetic same recording and original credit", true); err != nil {
		t.Fatal(err)
	}
	j = saveFirstITunesArtist(t, s, jobAt(t, s, j.Source))
	choice, resolution := *j.DraftITunesArtist, *j.DraftArtistResolution
	j = identityApprove(t, s, j, false)
	if j.Approved.Value("ARTIST") != "繁体艺人" || !reflect.DeepEqual(j.ITunesArtist, &choice) || !reflect.DeepEqual(j.ArtistResolution, &resolution) || len(j.ChineseArtistHistory) != 1 {
		t.Fatal("standalone conversion lost its output or original choice")
	}
}

func TestFirstChineseITunesArtistChangedPreviewAndLosingPriority(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstITunesArtistReview(t, s)
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.DraftITunesArtist.Note = "Changed original evidence"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err == nil {
		t.Fatal("saved a preview after its artist decision changed")
	}

	// Resolving again with MusicBrainz first must not allow conversion of the
	// lower-priority iTunes value, even though its separate decision survives.
	order := s.Settings().Priority
	i := slices.Index(order, "MusicBrainz")
	order[0], order[i] = order[i], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveArtists(j.ID, j.Revision, artistForm(s, j), strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftArtistResolution.Provider != "MusicBrainz" || j.firstChineseArtistEligible(order) != nil {
		t.Fatal("MusicBrainz winner lost its existing conversion path")
	}
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseArtistPreview.Resolution.Provider != "MusicBrainz" || !slices.Equal(j.FirstChineseArtistPreview.Preview.Originals, j.TrackArtistChoice().Values) {
		t.Fatal("converted the losing iTunes credit")
	}
}

func TestFirstChineseITunesArtistHistorySurvivesLinkCancelAndSourceChange(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	old := saveFirstITunesArtist(t, s, firstITunesArtistReview(t, s))
	old = identityApprove(t, s, old, false)
	history, resolution, choice := slices.Clone(old.ChineseArtistHistory), *old.ArtistResolution, *old.ITunesArtist
	if len(history) != 1 || history[0].PriorFieldSource != "iTunes" {
		t.Fatal("approval did not retain the original iTunes conversion")
	}
	// Give the approved synthetic job an owned output to exercise the source
	// link. This fixture tests provenance, not audio publication.
	output := []byte("synthetic owned output")
	if err := s.output.WriteFile("library/converted.m4a", output, 0600); err != nil {
		t.Fatal(err)
	}
	old.State, old.Pending, old.PublishedStem = "published", nil, "library/converted"
	old.Owned = []OwnedFile{{Path: "library/converted.m4a", Hash: digestText(string(output))}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	incomingPath := "incoming/replacement.flac"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(s.InputPath, incomingPath)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, incomingPath), []byte("synthetic incoming source"), 0600); err != nil {
		t.Fatal(err)
	}
	incoming := Job{Source: incomingPath, SourceHash: digestText("synthetic incoming source"), State: "review", Proposed: metadata(), Profile: 1}
	if err := s.save(&incoming); err != nil {
		t.Fatal(err)
	}
	incoming = jobAt(t, s, incomingPath)
	if err := s.Link(incoming.ID, incoming.Revision, old.ID, old.Revision, "Synthetic same recording and exact edition evidence"); err != nil {
		t.Fatal(err)
	}
	incoming, old = jobAt(t, s, incomingPath), jobAt(t, s, old.Source)
	if !reflect.DeepEqual(incoming.ChineseArtistHistory, history) || !reflect.DeepEqual(incoming.ArtistResolution, &resolution) || !reflect.DeepEqual(incoming.ITunesArtist, &choice) {
		t.Fatal("link lost the approved artist conversion or original iTunes evidence")
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	incoming, old = jobAt(t, s, incomingPath), jobAt(t, s, old.Source)
	if len(incoming.ChineseArtistHistory) != 0 || !reflect.DeepEqual(old.ChineseArtistHistory, history) || !reflect.DeepEqual(old.ArtistResolution, &resolution) || !reflect.DeepEqual(old.ITunesArtist, &choice) {
		t.Fatal("cancellation or restart lost the earlier owner's evidence")
	}
	newSource, err := os.ReadFile(source(t, s, "flac"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, old.Source), newSource, 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.scanFile(context.Background(), old.Source, ".flac"); err != nil || !changed {
		t.Fatalf("synthetic source change was not inspected: changed=%v err=%v", changed, err)
	}
	old = jobAt(t, s, old.Source)
	if old.State != "review" || old.Approved == nil || !reflect.DeepEqual(old.ChineseArtistHistory, history) || !reflect.DeepEqual(old.ArtistResolution, &resolution) || !reflect.DeepEqual(old.ITunesArtist, &choice) {
		t.Fatal("source change erased approved history or silently granted processing")
	}
}
