package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const twoSongCollection = `{"resultCount":3,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album <observed>","artistName":"Album artist","trackCount":2,"extra":{"raw":"<wrapper>"}},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Candidate <title>","artistName":"Candidate artist","collectionName":"Album <observed>","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":2,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"Second","artistName":"Candidate artist","collectionName":"Album <observed>","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":2,"extra":["ordered",7]}]}`

func selectedCollectionFixture(t *testing.T, s *Store, response *string, calls *atomic.Int32) Job {
	return selectedCollectionFixtureWithSetup(t, s, response, calls, nil)
}

func selectedCollectionFixtureWithSetup(t *testing.T, s *Store, response *string, calls *atomic.Int32, setup func(Job) Job) Job {
	t.Helper()
	j := collectionJob(t, s)
	if setup != nil {
		j = setup(j)
	}
	s.Catalogue.limit = 1000
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
			t.Errorf("unexpected provider request %s", r.URL.RequestURI())
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(*response)), Header: make(http.Header)}, nil
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}
func observeCollection(t *testing.T, s *Store, j Job) error {
	t.Helper()
	return s.ObserveITunesCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), true)
}

func TestITunesCollectionObservationPreservesInitialReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	body := twoSongCollection
	var calls atomic.Int32
	j := selectedCollectionFixture(t, s, &body, &calls)
	j.InitialReview = &InitialReview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, At: time.Now().UTC()}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := recoveryBody(t, s, j.ID)
	if err := observeCollection(t, s, j); err == nil {
		t.Fatal("collection request accepted while a complete review was saved")
	}
	if calls.Load() != 1 || recoveryBody(t, s, j.ID) != before {
		t.Fatal("request changed saved review or contacted provider")
	}
}

func TestITunesCollectionObservationRetentionAndStaleness(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	body := twoSongCollection
	var calls atomic.Int32
	j := selectedCollectionFixture(t, s, &body, &calls)
	beforeSource, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ObserveITunesCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), false); err == nil {
		t.Fatal("request without separate consent accepted")
	}
	if err := s.ObserveITunesCollection(t.Context(), j.ID, j.Revision, "stale", true); err == nil {
		t.Fatal("stale binding accepted")
	}
	if calls.Load() != 1 {
		t.Fatal("invalid request reached provider")
	}
	// The observation is fresh, preserves native whitespace and unknown values,
	// and cannot use the previously populated typed cache.
	body = " \n" + twoSongCollection + "\n"
	if err := observeCollection(t, s, j); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if calls.Load() != 2 || got.CollectionObservation == nil || got.CollectionObservation.Retained == nil || got.CollectionObservation.Retained.Raw() != body || !got.CollectionObservationCurrent() {
		t.Fatal("exact fresh observation missing", got.CollectionObservation)
	}
	if got.Approved != nil || got.DraftITunesTitle != nil || got.DraftITunesArtist != nil || got.State != "review" || !reflect.DeepEqual(got.Selected, j.Selected) {
		t.Fatal("observation granted authority or changed selection")
	}
	retained := *got.CollectionObservation.Retained
	s.Close()
	s = reopen()
	s.Catalogue.limit = 1000
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	got = mustJob(t, s)
	if !reflect.DeepEqual(retained, *got.CollectionObservation.Retained) || !got.CollectionObservationCurrent() {
		t.Fatal("restart changed retained wire")
	}
	// The second candidate changes the binding but does not discard evidence.
	if err := s.Select(t.Context(), got.ID, got.Revision, nil, 31); err != nil {
		t.Fatal(err)
	}
	got = mustJob(t, s)
	if got.CollectionObservationCurrent() || !reflect.DeepEqual(retained, *got.CollectionObservation.Retained) {
		t.Fatal("selection change hid stale evidence")
	}
	body = strings.Replace(twoSongCollection, `"extra":{"raw":"<wrapper>"}`, `"extra":{"raw":1,"RAW":2}`, 1)
	if err := observeCollection(t, s, got); err == nil {
		t.Fatal("duplicate native evidence accepted")
	}
	got = mustJob(t, s)
	if got.CollectionObservation.Attempt.Status != "failed" || !reflect.DeepEqual(retained, *got.CollectionObservation.Retained) || got.CollectionObservationCurrent() {
		t.Fatal("failed attempt replaced stale evidence")
	}
	afterSource, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil || !bytes.Equal(beforeSource, afterSource) {
		t.Fatal("source bytes changed", err)
	}
}

func TestITunesCollectionObservationRejectsUnsupportedAndOversize(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	body := twoSongCollection
	var calls atomic.Int32
	j := selectedCollectionFixture(t, s, &body, &calls)
	if err := observeCollection(t, s, j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	retained := *j.CollectionObservation.Retained
	var decoded struct{ Results []json.RawMessage }
	if err := json.Unmarshal([]byte(twoSongCollection), &decoded); err != nil {
		t.Fatal(err)
	}
	duplicate, _ := json.Marshal(map[string]any{"resultCount": 3, "results": []json.RawMessage{decoded.Results[0], decoded.Results[1], decoded.Results[1]}})
	cases := map[string]string{
		"missing count":         strings.Replace(twoSongCollection, `"resultCount":3,`, "", 1),
		"count mismatch":        strings.Replace(twoSongCollection, `"resultCount":3`, `"resultCount":2`, 1),
		"wrapper count":         strings.Replace(twoSongCollection, `"trackCount":2`, `"trackCount":3`, 1),
		"missing position":      strings.Replace(twoSongCollection, `"discCount":1,`, "", 1),
		"duplicate song":        string(duplicate),
		"position gap":          strings.Replace(twoSongCollection, `"trackNumber":2`, `"trackNumber":3`, 1),
		"unsupported kind":      strings.Replace(twoSongCollection, `"kind":"song"`, `"kind":"music-video"`, 1),
		"foreign collection":    strings.Replace(twoSongCollection, `"collectionId":20`, `"collectionId":21`, 1),
		"missing selected song": strings.Replace(twoSongCollection, `"trackId":30`, `"trackId":32`, 1),
		"oversize":              strings.Replace(twoSongCollection, `<wrapper>`, strings.Repeat("x", maxCollectionWireBytes), 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			body = input
			j = mustJob(t, s)
			if err := observeCollection(t, s, j); err == nil {
				t.Fatal("invalid response accepted")
			}
			got := mustJob(t, s)
			if got.CollectionObservation.Attempt.Status != "failed" || !reflect.DeepEqual(retained, *got.CollectionObservation.Retained) {
				t.Fatal("invalid response replaced retained evidence")
			}
		})
	}
}

func TestITunesCollectionObservationDiscardsLateResult(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	body := twoSongCollection
	var calls atomic.Int32
	j := selectedCollectionFixture(t, s, &body, &calls)
	started, release := make(chan struct{}), make(chan struct{})
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-release
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	result := make(chan error, 1)
	go func() {
		result <- s.ObserveITunesCollection(context.Background(), j.ID, j.Revision, j.CollectionDiscoveryToken(), true)
	}()
	<-started
	newer := mustJob(t, s)
	newer.DraftNote = "Newer independent review"
	if err := s.save(&newer); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; err == nil {
		t.Fatal("late result accepted")
	}
	got := mustJob(t, s)
	if got.DraftNote != newer.DraftNote || got.CollectionObservation.Attempt.Status != "incomplete: request started; no result saved" || got.CollectionObservation.Retained != nil {
		t.Fatal("late response overwrote newer review")
	}
}

func TestITunesCollectionObservationLinkCancellationAndRawHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	snapshot := &ITunesCollectionSnapshot{Source: j.Source, SourceHash: j.SourceHash, ReviewRevision: j.Revision, Selection: *j.Selected, At: time.Now().UTC(), Wire: collectionWireBytes(twoSongCollection)}
	j.CollectionObservation = &ITunesCollectionObservation{Attempt: ITunesCollectionAttempt{Status: "observed; completeness not established"}, Retained: snapshot}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	old = jobAt(t, s, old.Source)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, replaced := jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if linked.CollectionObservationCurrent() || !reflect.DeepEqual(linked.CollectionObservation.Retained, snapshot) {
		t.Fatal("link replaced or made stale evidence current")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	got := jobAt(t, s, j.Source)
	if !got.CollectionObservationCurrent() || !reflect.DeepEqual(got.CollectionObservation.Retained, snapshot) {
		t.Fatal("cancellation lost original observation")
	}
	// Explicit null and missing fields must never become zero values on save.
	original := recoveryBody(t, s, got.ID)
	for _, mutation := range []string{
		`json_set(body,'$.CollectionObservation.Attempt.Status',NULL)`,
		`json_remove(body,'$.CollectionObservation.Retained.Wire')`,
		`json_set(body,'$.CollectionObservation.Retained.Selection.AlbumArtist',NULL)`,
		`json_remove(body,'$.CollectionObservation.Retained.Selection.AlbumArtist')`,
	} {
		if _, err := s.db.Exec(`UPDATE jobs SET body=`+mutation+` WHERE id=?`, got.ID); err != nil {
			t.Fatal(err)
		}
		nullRaw := recoveryBody(t, s, got.ID)
		if _, err := s.Get(got.ID); err == nil {
			t.Fatalf("unsupported collection evidence was accepted: %s", mutation)
		}
		if recoveryBody(t, s, got.ID) != nullRaw {
			t.Fatal("invalid collection evidence was rewritten")
		}
		if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, original, got.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Unsupported wire shapes are held across restart instead of decoded or rewritten.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.CollectionObservation.Retained.Wire',json('[65]')) WHERE id=?`, got.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, got.ID)
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, got.ID, true)
	if gotRaw := recoveryBody(t, s, got.ID); gotRaw != raw {
		t.Fatal("restart rewrote unsupported raw evidence")
	}
	if err := s.checkOtherPublications(0); err != nil {
		t.Fatalf("held observation without a journal blocked unrelated publication: %v", err)
	}
	for _, extra := range []string{`,"pENDING":null`, `,"ID":999`, `,"unsafe\u0000key":1`, `,"Pending":{"New":[]}`} {
		bad := raw[:len(raw)-1] + extra + "}"
		if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, bad, got.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE edition_capacity_holds SET body_hash=? WHERE job=?`, editionBodyDigest(bad), got.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.checkOtherPublications(0); err == nil {
			t.Fatalf("unsafe held root evidence did not block publication: %s", extra)
		}
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, got.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE edition_capacity_holds SET body_hash=? WHERE job=?`, editionBodyDigest(raw), got.ID); err != nil {
		t.Fatal(err)
	}
	var cause string
	if err := s.db.QueryRow("SELECT cause FROM edition_capacity_holds WHERE job=?", got.ID).Scan(&cause); err != nil || !strings.Contains(cause, "wire must be a base64 string") {
		t.Fatal("hold did not explain invalid wire", cause, err)
	}
}

func TestCollectionSnapshotGuidedEvidenceRoundTrip(t *testing.T) {
	selected := Selection{Candidate: Candidate{TrackID: 30, CollectionID: 20, Store: "HK", Title: "Title"}, AlbumArtist: "Artist", SourceHash: "source", At: time.Unix(1, 0).UTC()}
	selected.SearchResult = &Candidate{TrackID: 30, Title: "Original"}
	selected.SearchVariant = &SearchVariantPreview{Source: "source", Draft: map[string]string{"TITLE": "繁體"}, Fields: map[string]ChineseTitlePreview{"TITLE": {Original: "繁體", Converted: "繁体", At: time.Unix(2, 0).UTC()}}, At: time.Unix(3, 0).UTC()}
	original := ITunesCollectionSnapshot{Source: "source.flac", SourceHash: "source", ReviewRevision: 3, Selection: selected, At: time.Unix(4, 0).UTC(), Wire: collectionWireBytes(twoSongCollection)}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ITunesCollectionSnapshot
	if err = json.Unmarshal(raw, &decoded); err != nil || !reflect.DeepEqual(original, decoded) {
		t.Fatalf("guided selection lost evidence: %v", err)
	}
}
