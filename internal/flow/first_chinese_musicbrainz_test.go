package flow

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func syntheticChineseMusicBrainz(t *testing.T, s *Store) Job {
	t.Helper()
	j, _, provider := checkedTitle(t, s)
	release := titleRelease(t)
	release.Media[0].Tracks[0].Title = "繁體中文"
	provider.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		json.NewEncoder(w).Encode(release)
		return true
	})
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Synthetic original edition and title evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.DraftResolution == nil || j.DraftResolution.Provider != "MusicBrainz" {
		t.Fatal("MusicBrainz title was not selected by priority")
	}
	if err := j.firstChineseEligible(s.Settings().Priority); err != nil {
		t.Fatalf("reviewed MusicBrainz title refused: %v", err)
	}
	j.FirstChineseRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: j.Revision}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	p := ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Synthetic Chinese booklet", ExecutableSHA256: "synthetic executable", ConfigSHA256: "synthetic configuration", PhraseSHA256: "synthetic phrases", CharacterSHA256: "synthetic characters", LibrarySHA256: "synthetic library", MarisaSHA256: "synthetic dependency", PackageVersions: "synthetic packages", ReportedVersion: "synthetic version", At: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := s.saveFirstChinesePreview(j, j.Revision, p); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestFirstChineseMusicBrainzApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		name := "ordinary"
		if initial {
			name = "initial library"
		}
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := syntheticChineseMusicBrainz(t, s)
			original := *j.DraftTitle
			resolution := *j.DraftResolution
			if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
				t.Fatal("accepted without separate conversion consent")
			}
			if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Approved != nil || j.Pending != nil || j.Shown("TITLE") != "繁体中文" {
				t.Fatal("conversion granted processing authority or lost its proposal")
			}
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				p, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision})
				if err != nil {
					t.Fatal(err)
				}
				s.Close()
				s = reopen()
				if err := s.ApplyInitial(p, true); err != nil {
					t.Fatal(err)
				}
			} else if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Approved.Value("TITLE") != "繁体中文" || j.FieldSources["TITLE"] != "manual" || !reflect.DeepEqual(j.Title, &original) || !reflect.DeepEqual(j.TitleResolution, &resolution) || j.ITunesTitle != nil {
				t.Fatal("approval lost the original MusicBrainz decision or manual provenance")
			}
			if len(j.ChineseTitleHistory) != 1 || j.TrackCorrections["TITLE"].Conversion == nil || j.FirstChineseTitle != nil {
				t.Fatal("approval lost conversion history or protected correction")
			}
			j = runJob(t, s)
			if j.State != "published" || j.PriorityTitleRefreshable() || j.TitleRefreshable() {
				t.Fatal("publication failed or automatic refresh could replace the manual conversion")
			}
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || j.Approved.Value("TITLE") != "繁体中文" || !reflect.DeepEqual(j.Title, &original) || !reflect.DeepEqual(j.TitleResolution, &resolution) {
				t.Fatal("rebuild lost converted title or original decision")
			}
		})
	}
}

func TestFirstChineseMusicBrainzChangedDecisionRefused(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := syntheticChineseMusicBrainz(t, s)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.DraftTitle.Note = "Changed original credit evidence"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Synthetic identity evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("approved a conversion after its original title decision changed")
	}
	j = mustJob(t, s)
	if j.Approved != nil || j.Pending != nil {
		t.Fatal("stale original evidence granted processing approval")
	}
}
