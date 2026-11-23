package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The provider returns synthetic, one-second songs that match the source.
func provenanceProvider(t *testing.T, f *fakeITunes) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		songs := `{"wrapperType":"track","kind":"song","trackId":101,"collectionId":100,"trackName":"First","artistName":"Synthetic artist","collectionName":"Synthetic album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":2,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":102,"collectionId":100,"trackName":"Second","artistName":"Synthetic artist","collectionName":"Synthetic album","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":2,"trackTimeMillis":1000}`
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionType":"Album","collectionId":100,"artistName":"Synthetic artist","collectionName":"Synthetic album","trackCount":2},`+songs+`]}`)
		} else {
			fmt.Fprint(w, `{"results":[`+songs+`]}`)
		}
		return true
	}
}

func guidedSelection(t *testing.T, s *Store, j Job) (Job, *SearchVariantPreview) {
	t.Helper()
	q := Query{Store: "HK", By: "artist"}
	draft := map[string]string{"TITLE": "繁體"}
	j = syntheticSearchVariant(t, s, j, q, draft)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	preview := j.Lookup.Variant
	if preview == nil {
		t.Fatal("guided result lost preview")
	}
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 101); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Selected == nil || !reflect.DeepEqual(j.Selected.SearchVariant, preview) || j.Approved != nil {
		t.Fatal("selection lost preview or granted approval")
	}
	return j, preview
}

func TestSearchSelectionProvenanceSurvivesReplacementAndCopies(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, preview := guidedSelection(t, s, j)
	if j.Selected.SearchResult == nil {
		t.Fatal("guided selection lost original search row")
	}
	searched := *j.Selected.SearchResult
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title evidence", false); err == nil {
		t.Fatal("guided search granted title consent")
	}
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent original artist evidence", false); err == nil {
		t.Fatal("guided search granted artist consent")
	}
	if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent original artist evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "TW", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Lookup.Variant != nil || j.SearchAttempt.Variant != nil || j.SearchAttempt.Status != "candidates returned" || !reflect.DeepEqual(j.Selected.SearchVariant, preview) || !reflect.DeepEqual(j.Selected.SearchResult, &searched) || !reflect.DeepEqual(j.DraftITunesTitle.Selection.SearchVariant, preview) || !reflect.DeepEqual(j.DraftITunesArtist.Selection.SearchVariant, preview) {
		t.Fatal("ordinary result changed guided selection or separate decisions")
	}
	member := InitialMember{Before: j, After: Job{Approved: &Metadata{}}}
	var evidence map[string]json.RawMessage
	if err := json.Unmarshal([]byte(member.Evidence()), &evidence); err != nil {
		t.Fatal(err)
	}
	var attempt TextSearchAttempt
	if err := json.Unmarshal(evidence["iTunes text search attempt"], &attempt); err != nil || !reflect.DeepEqual(&attempt, j.SearchAttempt) {
		t.Fatal("initial evidence omitted or changed separate search attempt", err)
	}
	var selected Selection
	if err := json.Unmarshal(evidence["chosen candidate"], &selected); err != nil || !reflect.DeepEqual(selected.SearchVariant, preview) {
		t.Fatal("initial evidence lost selected preview", err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.Selected.SearchVariant, preview) || !reflect.DeepEqual(j.Selected.SearchResult, &searched) || !reflect.DeepEqual(j.DraftITunesTitle.Selection.SearchVariant, preview) || !reflect.DeepEqual(j.DraftITunesArtist.Selection.SearchVariant, preview) {
		t.Fatal("restart lost guided provenance")
	}
	s.Catalogue.Base = f.URL
	_, target := linkPair(t, s)
	j = jobAt(t, s, j.Source)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Independent same recording and edition evidence"); err != nil {
		t.Fatal(err)
	}
	linked, target := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.LinkPrior == nil || !reflect.DeepEqual(linked.LinkPrior.Review.Selected.SearchVariant, preview) || !reflect.DeepEqual(linked.LinkPrior.Review.Selected.SearchResult, &searched) {
		t.Fatal("link lost prior selected provenance")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.Selected.SearchVariant, preview) || !reflect.DeepEqual(j.Selected.SearchResult, &searched) {
		t.Fatal("cancel lost original selected provenance")
	}
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 102); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Selected.TrackID != 102 || j.Selected.SearchVariant != nil {
		t.Fatal("ordinary candidate inherited unrelated guided provenance")
	}
}

func TestSearchSelectionInitialPreviewShowsSeparateAttempt(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, preview := guidedSelection(t, s, j)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "TW", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	input := initialInput(j)
	input.Metadata.Tags["ALBUM"] = []string{"Synthetic album"}
	input.Metadata.Tags["ALBUMARTIST"] = []string{"Synthetic artist"}
	input.Metadata.Tags["DISCNUMBER"] = []string{"1/1"}
	input.Metadata.Tags["TRACKNUMBER"] = []string{"1/2"}
	j = prepareInitial(t, s, j, input)
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Initial()
	if err != nil || page.Preview == nil || len(page.Preview.Members) != 1 {
		t.Fatal("initial preview unavailable", err, page.Problem)
	}
	var evidence map[string]json.RawMessage
	if err := json.Unmarshal([]byte(page.Preview.Members[0].Evidence()), &evidence); err != nil {
		t.Fatal(err)
	}
	var attempt TextSearchAttempt
	var selected Selection
	if err := json.Unmarshal(evidence["iTunes text search attempt"], &attempt); err != nil || !reflect.DeepEqual(&attempt, j.SearchAttempt) {
		t.Fatal("actual initial preview lost search attempt", err)
	}
	if err := json.Unmarshal(evidence["chosen candidate"], &selected); err != nil || !reflect.DeepEqual(selected.SearchVariant, preview) {
		t.Fatal("actual initial preview lost selected provenance", err)
	}
	if err := s.ApplyInitial(number, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "queued" || j.Selected == nil || !reflect.DeepEqual(j.Selected.SearchVariant, preview) {
		t.Fatal("explicit initial approval lost selected provenance")
	}
}

func TestSearchSelectionCapacityKeepsDraftWithoutSelecting(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	q := Query{Store: "HK", By: "artist"}
	j = syntheticSearchVariant(t, s, j, q, map[string]string{"TITLE": "繁體"})
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": "繁體"}, q, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Proposed = metadata()
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-100)
	before := j
	if err := s.Select(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": "Unsaved change"}, 101); err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatal("oversized selection was not refused", err)
	}
	got := jobAt(t, s, j.Source)
	if got.Shown("TITLE") != "Unsaved change" || got.Revision <= before.Revision || !reflect.DeepEqual(got.Lookup, before.Lookup) || !reflect.DeepEqual(got.Selected, before.Selected) || !reflect.DeepEqual(got.Approved, before.Approved) {
		t.Fatal("capacity refusal lost the saved draft or changed selection evidence")
	}
}

func TestSearchSelectionLegacyNumericSeal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	j = collectionNullSelected(t, s, j)
	if j.Selected.SearchVariant != nil || j.Selected.Integrity == "" || j.checkCollectionEvidence() != nil {
		t.Fatal("legacy numeric selection is not valid")
	}
	var old map[string]any
	b, err := json.Marshal(j.Selected)
	if err != nil || json.Unmarshal(b, &old) != nil {
		t.Fatal(err)
	}
	if _, exists := old["SearchVariant"]; exists || selectionIntegrity(*j.Selected) != j.Selected.Integrity {
		t.Fatal("optional provenance changed legacy numeric seal")
	}
}

func TestSearchSelectionNumericTransitionKeepsEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	j = collectionNullSelected(t, s, j)
	oldSeal := j.Selected.Integrity
	q := Query{Store: "HK", By: "artist", Fresh: true}
	j = syntheticSearchVariant(t, s, j, q, nil)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	preview := j.Lookup.Variant
	if j.Selected.Integrity != oldSeal || j.checkCollectionEvidence() != nil {
		t.Fatal("guided search changed legacy numeric selection")
	}
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected == nil || !reflect.DeepEqual(j.Selected.SearchVariant, preview) || j.Selected.SearchResult == nil || j.Selected.Origin != "" || j.Selected.Integrity != "" || j.checkCollectionEvidence() != nil {
		t.Fatal("guided text selection lost its evidence or displayed origin")
	}
}

func TestSearchSelectionDecisionCapacityRefusesWithoutChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, _ = guidedSelection(t, s, j)
	j.Proposed = metadata()
	j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
	j.Proposed.Tags["TRACKNUMBER"] = []string{"1/2"}
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-1000)
	before := j
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title evidence", true); err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatal("oversized title decision was not refused", err)
	}
	if !reflect.DeepEqual(jobAt(t, s, j.Source), before) {
		t.Fatal("refused title decision changed the saved job")
	}
}

func TestSearchSelectionInitialCapacityRefusesWithoutChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, _ = guidedSelection(t, s, j)
	j.Proposed = metadata()
	j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
	j.Proposed.Tags["TRACKNUMBER"] = []string{"1/2"}
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-1000)
	before := j
	input := initialInput(j)
	if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true); err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatal("oversized initial review was not refused", err)
	}
	if !reflect.DeepEqual(jobAt(t, s, j.Source), before) {
		t.Fatal("refused initial review changed the saved job")
	}
}

func TestSearchSelectionLinkCapacityRefusesWithoutChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, _ = guidedSelection(t, s, j)
	j.Proposed = metadata()
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-1000)
	_, target := linkPair(t, s)
	before, old := j, jobAt(t, s, target.Source)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent same recording and edition evidence"); err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatal("oversized link was not refused", err)
	}
	if !reflect.DeepEqual(jobAt(t, s, j.Source), before) || !reflect.DeepEqual(jobAt(t, s, old.Source), old) {
		t.Fatal("refused link changed a saved job")
	}
}
