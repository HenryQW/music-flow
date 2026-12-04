package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func automaticClassificationFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "classification")
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The digital inventory matches each track and position.", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	jobs, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := recordingTitleEvidence(&e.Identity)
	if err != nil {
		t.Fatal(err)
	}
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{identity.Release}
	j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{identity.ReleaseTrack}
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{identity.Recording}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	wire := recordingInspectionLayout(2, "Candidate <title>")
	wire = strings.Replace(wire, `"position":2,"title":"Candidate <title>"`, `"position":2,"title":"Second"`, 1)
	wire = strings.Replace(wire, `"position":1,"track-count"`, `"position":1,"format":"Digital Media","format-id":"907a28d9-b3b2-3ef6-89a8-7b18d91d4794","track-count"`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	if err = s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err = s.ReviewTitle(j.ID, j.Revision, form(j), "Independent catalogue identifies this exact recording and original release-track title.", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func automaticReleaseFixture() string {
	return fmt.Sprintf(`{"id":%q,"genres":[{"name":"classical","count":1}],"release-group":{"id":%q,"secondary-types":[],"genres":[]}}`, mbReleaseID, mbOther)
}

func TestAutomaticClassificationProposalAndUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response string
		positive bool
	}{
		{"classical", automaticReleaseFixture(), true},
		{"soundtrack", strings.Replace(automaticReleaseFixture(), `"secondary-types":[]`, `"secondary-types":["Soundtrack"]`, 1), false},
		{"crossover", strings.Replace(automaticReleaseFixture(), `"genres":[]`, `"genres":[{"name":"pop","count":1}]`, 1), false},
		{"film title", strings.Replace(automaticReleaseFixture(), `"release-group":{`, `"release-group":{"title":"Original motion picture score",`, 1), false},
		{"missing group types", strings.Replace(automaticReleaseFixture(), `"secondary-types":[],`, ``, 1), false},
		{"duplicate genre field", strings.Replace(automaticReleaseFixture(), `"genres":[`, `"genres":[],"genres":[`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := automaticClassificationFixture(t, s)
			recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/ws/2/release/"+mbReleaseID || r.URL.Query().Get("inc") != "release-groups genres" {
					t.Errorf("unexpected lookup: %s", r.URL)
				}
				return recordingSearchResponse(tc.response), nil
			})
			if _, err := s.ObserveAutomaticClassification(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			p := j.RecordingObservation().ClassificationObservation
			if p == nil || (j.DraftClassification != nil) != tc.positive {
				t.Fatalf("observation=%+v draft=%+v", p, j.DraftClassification)
			}
			if !tc.positive {
				if p.Result != "Uncertain" {
					t.Fatal(p.Result)
				}
				return
			}
			if p.Result != "Classical" || j.DraftClassification.Automatic == nil || !strings.Contains(j.DraftClassification.Reference, mbReleaseID) {
				t.Fatal("missing traceable proposal")
			}
			if !j.DraftClassification.AcceptedAt.IsZero() {
				t.Fatal("proposal bypassed acceptance")
			}
			if err := j.DraftClassification.checkIdentity(j, j.Shown); err != nil {
				t.Fatalf("%v: obs equal=%v edition=%q/%q collection=%v lengths=%d/%d", err, reflect.DeepEqual(j.DraftClassification.Automatic, j.RecordingObservation().ClassificationObservation), j.DraftClassification.Automatic.Edition, j.ITunesEditionDraft().Binding, reflect.DeepEqual(j.DraftClassification.Automatic.Collection, j.CollectionObservation.Retained.Wire), len(j.DraftClassification.Automatic.Collection), len(j.CollectionObservation.Retained.Wire))
			}
			changed := j
			observation := *j.CollectionObservation
			retained := *observation.Retained
			retained.Wire = []byte(strings.Replace(string(retained.Wire), `"primaryGenreName":"Classical"`, `"primaryGenreName":"Pop"`, 1))
			observation.Retained = &retained
			changed.CollectionObservation = &observation
			if err := changed.DraftClassification.checkIdentity(changed, changed.Shown); err == nil {
				t.Fatal("changed collection evidence retained authority")
			}
			if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil {
				t.Fatal("proposal bypassed composer mapping")
			}
		})
	}
}

func TestAutomaticClassificationRequiresCompleteEditionGenres(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := automaticClassificationFixture(t, s)
	jobs, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		t.Fatal(err)
	}
	original := append([]byte(nil), e.Collection.Retained.Wire...)
	for _, tc := range []struct{ name, wire string }{
		{"missing wrapper genre", strings.Replace(string(original), `"primaryGenreName":"Classical",`, ``, 1)},
		{"mixed track genre", strings.Replace(string(original), `"primaryGenreName":"Classical","trackId":31`, `"primaryGenreName":"Pop","trackId":31`, 1)},
		{"film title", strings.Replace(string(original), `"trackName":"Second"`, `"trackName":"Original Soundtrack"`, 1)},
		{"duplicate wrapper genre", strings.Replace(string(original), `"primaryGenreName":"Classical",`, `"primaryGenreName":"Rock","primaryGenreName":"Classical",`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.Collection.Retained.Wire = []byte(tc.wire)
			if _, err := classifyRelease(e, []byte(automaticReleaseFixture())); err == nil {
				t.Fatal("ambiguous edition classified")
			}
		})
	}
}

func TestAutomaticClassificationKeepsConcurrentReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := automaticClassificationFixture(t, s)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		_, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Message','Concurrent change') WHERE id=?`, j.ID)
		if err != nil {
			return nil, err
		}
		return recordingSearchResponse(automaticReleaseFixture()), nil
	})
	if _, err := s.ObserveAutomaticClassification(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err == nil {
		t.Fatal("saved proposal over a changed track")
	}
	current := mustJob(t, s)
	if current.Message != "Concurrent change" || current.DraftClassification != nil {
		t.Fatal("concurrent review was replaced")
	}
}
