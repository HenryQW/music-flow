package flow

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// This reachability probe uses only user-facing store actions to create authority.
func itunesAlbumPublishedFixture(t *testing.T) (*Store, Job, string) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(func() { s.Close() })
	const source = "Album/one.m4a"
	putSource(t, s, source, releaseTags("1/1", "1/2", "Imported"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal("scan:", err)
	}
	j := jobAt(t, s, source)
	if err := s.Join([]int64{j.ID}, revisions(j), true, "Synthetic booklet lists this release member."); err != nil {
		t.Fatal("associate:", err)
	}
	j = jobAt(t, s, source)
	body := strings.Replace(twoSongCollection, `"trackNumber":2,"trackCount":2,`, `"trackNumber":2,"trackCount":2,"trackTimeMillis":1000,`, 1)
	s.Catalogue.limit = 1000
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
			t.Errorf("unexpected iTunes request: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal("collection discovery:", err)
	}
	j = jobAt(t, s, source)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal("collection selection:", err)
	}
	j = jobAt(t, s, source)
	if err := observeCollection(t, s, j); err != nil {
		t.Fatal("collection observation:", err)
	}
	j = jobAt(t, s, source)
	j = pickObservation(t, s, searchObservation(t, s, j), mbRecording)
	wire := recordingInspectionLayout(2, "Candidate <title>")
	wire = strings.Replace(wire, `"position":2,"title":"Candidate <title>"`, `"position":2,"title":"Second"`, 1)
	wire = strings.Replace(wire, `"position":1,"track-count"`, `"position":1,"format":"Digital Media","format-id":"907a28d9-b3b2-3ef6-89a8-7b18d91d4794","track-count"`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal("release inspection:", err)
	}
	j = jobAt(t, s, source)
	track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true,
		"Synthetic recording matches this performance and position.", "Synthetic digital edition catalogue.", "Synthetic inventory documents the complete two-track medium.", true, true, false); err != nil {
		t.Fatal("recording identity review:", err)
	}
	j = jobAt(t, s, source)
	links := fmt.Sprintf(`{"id":%q,"relations":[{"target-type":"url","type":"purchase for download","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","ended":false,"begin":null,"end":null,"attributes":[],"url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, mbReleaseID)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(links), nil })
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal("release link observation:", err)
	}
	j = jobAt(t, s, source)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal("edition preview:", err)
	}
	if err := s.SetITunesEditionDraft(j.ID, j.Revision, token, "Synthetic label inventory", "Synthetic evidence independently matches the complete digital tracklist.", true); err != nil {
		t.Fatal("edition review:", err)
	}
	j = jobAt(t, s, source)
	j = identityApprove(t, s, j, false)
	if j.AcceptedRecordingIdentity == nil || j.AcceptedITunesEdition == nil {
		t.Fatal("independent approvals absent")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("publication ran=%v err=%v", ran, err)
	}
	j = jobAt(t, s, source)
	if j.State != "published" {
		t.Fatalf("publication state=%s message=%s", j.State, j.Message)
	}
	if _, err := providerDateIdentity(j); err != nil {
		t.Fatal("published current-source identity:", err)
	}
	e := j.AcceptedITunesEdition
	if e.Identity.Binding.Source != j.Source || e.Identity.Binding.SourceHash != j.SourceHash || e.Identity.Binding != j.AcceptedRecordingIdentity.Binding {
		t.Fatal("edition does not bind to current source and recording")
	}
	if err := eligibilityLink(e.Links.Preview.Native.Response, e.Identity.Binding.Release, e.Collection.Retained.Selection.Store, e.Collection.Retained.Selection.CollectionID); err != nil {
		t.Fatal("edition relationship:", err)
	}
	var native struct {
		Results []itunesResult `json:"results"`
	}
	if err := json.Unmarshal(e.Collection.Retained.Wire, &native); err != nil {
		t.Fatal(err)
	}
	positions := e.Identity.Inspection.Preview.Layout.Positions
	if len(positions) != 2 || len(native.Results) != 3 {
		t.Fatal("complete native two-track layout missing")
	}
	for i, song := range native.Results[1:] {
		if song.TrackID < 1 || song.TrackTimeMillis != 1000 || song.DiscNumber != positions[i].Disc || song.TrackNumber != positions[i].Track {
			t.Fatalf("native track %d is incomplete or mismatched: %+v", i, song)
		}
	}
	jobs, members, err := s.albumSnapshot(t.Context(), j.Release.ID)
	if err != nil || len(jobs) != 1 || len(members) != 1 {
		t.Fatalf("published release snapshot: jobs=%d members=%d err=%v", len(jobs), len(members), err)
	}
	if len(s.settings.Priority) == 0 || s.settings.Priority[0] != "iTunes" {
		t.Fatal("default source order is not iTunes-first")
	}
	freshTitle := strings.ReplaceAll(string(e.Collection.Retained.Wire), "Album <observed>", "Album <changed>")
	if freshTitle == string(e.Collection.Retained.Wire) {
		t.Fatal("synthetic fresh response did not change the title")
	}
	strict := collectionWire{selected: e.Collection.Retained.Selection}
	if err := strict.parse([]byte(freshTitle)); err == nil {
		t.Fatal("existing selected-collection parser unexpectedly accepted a changed title")
	}
	if title, store, id, err := checkITunesAlbumLayout([]byte(freshTitle), jobs); err != nil || title != "Album <changed>" || store != "HK" || id != 20 {
		t.Fatalf("fresh title layout: title=%q store=%q id=%d err=%v", title, store, id, err)
	}
	return s, j, freshTitle
}

func TestITunesAlbumRefreshReachablePublication(t *testing.T) {
	s, j, freshTitle := itunesAlbumPublishedFixture(t)
	const source = "Album/one.m4a"
	calls := 0
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(freshTitle)), Header: make(http.Header)}, nil
	})
	if err := s.SetPriority(s.Settings().Priority); err != nil {
		t.Fatal("save complete priority order:", err)
	}
	page, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatalf("refresh page: %+v %v", page.RequestBlocked, err)
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, false); err == nil || calls != 0 {
		t.Fatal("request lacked separate consent")
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal("refresh observation:", err)
	}
	page, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.Latest == nil || page.Latest.Status != "observed" || string(page.Latest.Response) != freshTitle || calls != 1 {
		t.Fatalf("retained observation: %+v calls=%d err=%v", page.Latest, calls, err)
	}
	if _, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single original language", false, true); err == nil {
		t.Fatal("title consent was not required")
	}
	if _, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single original language", true, false); err == nil {
		t.Fatal("language consent was not required")
	}
	preview, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single original language", true, true)
	if err != nil {
		t.Fatal("refresh preview:", err)
	}
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, false); err == nil {
		t.Fatal("application consent was not required")
	}
	priorTags := maps.Clone(j.Approved.Tags)
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err != nil {
		t.Fatal("refresh application:", err)
	}
	j = jobAt(t, s, source)
	if j.Approved.Value("ALBUM") != "Album <changed>" || j.FieldSources["ALBUM"] != "iTunes" || j.State != "queued" {
		t.Fatalf("refreshed album: %q source %q state %q", j.Approved.Value("ALBUM"), j.FieldSources["ALBUM"], j.State)
	}
	delete(priorTags, "ALBUM")
	remaining := maps.Clone(j.Approved.Tags)
	delete(remaining, "ALBUM")
	if !reflect.DeepEqual(priorTags, remaining) {
		t.Fatal("refresh changed another metadata field")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publish refreshed album", ran, err)
	}
	j = jobAt(t, s, source)
	if j.State != "published" || len(j.Owned) == 0 {
		t.Fatal("refreshed publication missing", j.State)
	}
	tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !reflect.DeepEqual(tags["ALBUM"], []string{"Album <changed>"}) {
		t.Fatalf("published album tags: %v %v", tags["ALBUM"], err)
	}
	if hash, err := rootHash(s.input, source); err != nil || hash != j.SourceHash {
		t.Fatal("source changed during refresh", err)
	}
}

func itunesAlbumReadyPreview(t *testing.T, s *Store, j Job, wire string) int64 {
	t.Helper()
	if err := s.SetPriority(s.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	page, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatalf("refresh page: %v %v", page.RequestBlocked, err)
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.Latest == nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies original title", "Booklet confirms a single language", true, true)
	if err != nil {
		t.Fatal(err)
	}
	return preview
}

func TestITunesAlbumRefreshRejectsChangedNativeEvidence(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	jobs, _, err := s.albumSnapshot(t.Context(), j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, changed := range map[string]string{
		"changed song identifier": strings.Replace(wire, `"trackId":31`, `"trackId":32`, 1),
		"changed duration":        strings.Replace(wire, `"trackTimeMillis":1000`, `"trackTimeMillis":2000`, 1),
		"missing duration":        strings.Replace(wire, `"trackTimeMillis":1000,`, ``, 1),
		"changed position":        strings.Replace(wire, `"trackNumber":2`, `"trackNumber":1`, 1),
		"duplicate key":           strings.Replace(wire, `"collectionId":20`, `"collectionId":20,"collectionId":20`, 1),
		"wrong count":             strings.Replace(wire, `"resultCount":3`, `"resultCount":2`, 1),
		"malformed":               wire + "{",
		"oversized":               wire + strings.Repeat(" ", maxCollectionWireBytes),
	} {
		t.Run(name, func(t *testing.T) {
			if changed == wire {
				t.Fatal("test mutation did not change the response")
			}
			if _, _, _, err := checkITunesAlbumLayout([]byte(changed), jobs); err == nil {
				t.Fatal("changed native evidence was accepted")
			}
		})
	}
}

func TestITunesAlbumRefreshRejectsStalePreview(t *testing.T) {
	for _, name := range []string{"source", "order", "member"} {
		t.Run(name, func(t *testing.T) {
			s, j, wire := itunesAlbumPublishedFixture(t)
			preview := itunesAlbumReadyPreview(t, s, j, wire)
			before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			switch name {
			case "source":
				putSource(t, s, j.Source, releaseTags("1/1", "1/2", "Changed synthetic source"))
			case "order":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "member":
				putSource(t, s, "Album/two.m4a", releaseTags("1/1", "2/2", "Imported"))
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				first, second := jobAt(t, s, j.Source), jobAt(t, s, "Album/two.m4a")
				if err := s.Join([]int64{first.ID, second.ID}, revisions(first, second), true, "Synthetic inventory lists both members"); err != nil {
					t.Fatal(err)
				}
				before = savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			}
			if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err == nil {
				t.Fatal("stale preview was applied")
			}
			if after := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); after != before {
				t.Fatal("refusal changed the saved job")
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM release_itunes_album_applications").Scan(&count); err != nil || count != 0 {
				t.Fatalf("application history changed: %d %v", count, err)
			}
		})
	}
}

func TestITunesAlbumRefreshPreservesManualTrackCorrection(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"TITLE": {"Manually reviewed title"}}, "Synthetic booklet confirms this track title", true, true); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publish correction", ran, err)
	}
	j = jobAt(t, s, j.Source)
	before := j.TrackCorrections["TITLE"]
	preview := itunesAlbumReadyPreview(t, s, j, wire)
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err != nil {
		t.Fatal(err)
	}
	after := jobAt(t, s, j.Source)
	if after.Approved.Value("TITLE") != "Manually reviewed title" || !reflect.DeepEqual(after.TrackCorrections["TITLE"], before) || after.Approved.Value("ALBUM") != "Album <changed>" {
		t.Fatal("manual track correction or new album was lost")
	}
}

func TestITunesAlbumRefreshProtectsUnknownSavedEvidence(t *testing.T) {
	for _, damaged := range []string{"unknown", "malformed"} {
		t.Run(damaged, func(t *testing.T) {
			s, j, wire := itunesAlbumPublishedFixture(t)
			preview := itunesAlbumReadyPreview(t, s, j, wire)
			originalJob := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			original := savedRaw(t, s, "SELECT body FROM release_itunes_album_previews WHERE id=?", preview)
			bad := "{"
			if damaged == "unknown" {
				bad = strings.TrimSuffix(original, "}") + `,"FutureEvidence":{"keep":true}}`
			}
			if _, err := s.db.Exec("UPDATE release_itunes_album_previews SET body=? WHERE id=?", bad, preview); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err == nil {
				t.Fatal("damaged history was accepted")
			}
			if got := savedRaw(t, s, "SELECT body FROM release_itunes_album_previews WHERE id=?", preview); got != bad {
				t.Fatal("damaged history was changed")
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != originalJob {
				t.Fatal("job was changed")
			}
		})
	}
}

func TestITunesAlbumRefreshRollsBackDecisionAndJob(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	preview := itunesAlbumReadyPreview(t, s, j, wire)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if _, err := s.db.Exec(`CREATE TRIGGER synthetic_album_rollback BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT, 'synthetic update failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err == nil || !strings.Contains(err.Error(), "synthetic update failure") {
		t.Fatalf("application did not reach failing save: %v", err)
	}
	if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != before {
		t.Fatal("failed application changed the job")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM release_itunes_album_applications").Scan(&count); err != nil || count != 0 {
		t.Fatalf("decision escaped rollback: %d %v", count, err)
	}
}

func TestITunesAlbumRefreshDoesNotAuthorizeLinkedSourceHistory(t *testing.T) {
	s, old, wire := itunesAlbumPublishedFixture(t)
	putSource(t, s, "Album/replacement.m4a", releaseTags("1/1", "1/2", "Replacement"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	old, replacement := jobAt(t, s, old.Source), jobAt(t, s, "Album/replacement.m4a")
	if err := s.Link(replacement.ID, replacement.Revision, old.ID, old.Revision, "Synthetic inventory identifies the same recording and edition"); err != nil {
		t.Fatal(err)
	}
	replacement = jobAt(t, s, replacement.Source)
	if replacement.AcceptedITunesEdition != nil || len(replacement.HistoricalITunesEditions) == 0 {
		t.Fatal("linked source did not retain edition only as history")
	}
	if err := s.SetPriority(s.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	page, err := s.ITunesAlbumRefresh(old.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), old.Release.ID, page.Token, true); err == nil || calls != 0 {
		t.Fatal("linked history authorized a request", err, calls)
	}
}

func TestITunesAlbumRefreshLeavesUnapprovedMemberUntouched(t *testing.T) {
	s, first, wire := itunesAlbumPublishedFixture(t)
	putSource(t, s, "Album/two.m4a", releaseTags("1/1", "2/2", "Unapproved"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, second := jobAt(t, s, first.Source), jobAt(t, s, "Album/two.m4a")
	if err := s.Join([]int64{first.ID, second.ID}, revisions(first, second), true, "Synthetic inventory lists both members"); err != nil {
		t.Fatal(err)
	}
	first, second = jobAt(t, s, first.Source), jobAt(t, s, second.Source)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID)
	preview := itunesAlbumReadyPreview(t, s, first, wire)
	if err := s.ApplyITunesAlbumRefresh(first.Release.ID, preview, true); err != nil {
		t.Fatal(err)
	}
	if after := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID); after != before {
		t.Fatal("unapproved member was changed or queued")
	}
}

func TestITunesAlbumRefreshAppliesTwoIndependentlyApprovedMembers(t *testing.T) {
	s, first, fresh := itunesAlbumPublishedFixture(t)
	second := publishSecondITunesMember(t, s, first)
	first = jobAt(t, s, first.Source)
	preview := itunesAlbumReadyPreview(t, s, first, fresh)
	if err := s.ApplyITunesAlbumRefresh(first.Release.ID, preview, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{first.Source, second.Source} {
		j := jobAt(t, s, name)
		if j.Approved.Value("ALBUM") != "Album <changed>" || j.State != "queued" {
			t.Fatalf("member %s: album=%q state=%s", name, j.Approved.Value("ALBUM"), j.State)
		}
	}
}

func publishSecondITunesMember(t *testing.T, s *Store, first Job) Job {
	t.Helper()
	const path = "Album/two.m4a"
	putSource(t, s, path, releaseTags("1/1", "2/2", "Second"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, second := jobAt(t, s, first.Source), jobAt(t, s, path)
	if err := s.Join([]int64{first.ID, second.ID}, revisions(first, second), true, "Synthetic inventory lists both members"); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	body := strings.Replace(twoSongCollection, `"trackNumber":2,"trackCount":2,`, `"trackNumber":2,"trackCount":2,"trackTimeMillis":1000,`, 1)
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	if err := discover(t, s, second, false); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	if err := s.Select(t.Context(), second.ID, second.Revision, nil, 31); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	if err := observeCollection(t, s, second); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	second = pickObservation(t, s, searchObservation(t, s, second), mbOther)
	wire := recordingInspectionLayout(2, "Candidate <title>")
	wire = strings.Replace(wire, `"position":2,"title":"Candidate <title>"`, `"position":2,"title":"Second"`, 1)
	wire = strings.Replace(wire, `"position":1,"track-count"`, `"position":1,"format":"Digital Media","format-id":"907a28d9-b3b2-3ef6-89a8-7b18d91d4794","track-count"`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	if _, err := s.InspectRecordingRelease(t.Context(), second.ID, second.Revision, second.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	track := second.RecordingObservation().Inspection.Preview.Layout.Positions[1].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(second.ID, second.Revision, second.RecordingIdentityToken(), track, form(second), true, "Synthetic recording matches the second position", "Synthetic digital edition catalogue", "Synthetic inventory documents both tracks", true, true, false); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	links := fmt.Sprintf(`{"id":%q,"relations":[{"target-type":"url","type":"purchase for download","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","ended":false,"begin":null,"end":null,"attributes":[],"url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, mbReleaseID)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(links), nil })
	if err := s.ObserveRecordingReleaseLinks(t.Context(), second.ID, second.Revision, second.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	second = jobAt(t, s, path)
	_, token, err := s.ITunesEditionReview(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetITunesEditionDraft(second.ID, second.Revision, token, "Synthetic label inventory", "Synthetic evidence independently matches the second track", true); err != nil {
		t.Fatal(err)
	}
	second = identityApprove(t, s, jobAt(t, s, path), false)
	if second.AcceptedITunesEdition == nil || second.AcceptedRecordingIdentity == nil {
		t.Fatal("second independent approval missing")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publish second", ran, err)
	}
	return jobAt(t, s, path)
}
