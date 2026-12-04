package flow

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestSelectedCoverArtApprovalAndRebuild(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, mustJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	const imageID = "123"
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":123,"approved":true,"front":true,"back":false,"types":["Front"],"comment":""}]}`, mbReleaseID)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	binding := j.RecordingObservation().CoverArtToken()
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) { calls++; t.Fatal("unexpected request"); return nil, nil })
	for _, tc := range []struct{ binding, id, edition, rights string }{
		{binding, imageID, "edition", ""}, {binding, imageID, "", "rights"},
		{"forged", imageID, "edition", "rights"}, {binding, "124", "edition", "rights"},
	} {
		if err := s.RequestSelectedCoverArt(t.Context(), j.ID, j.Revision, tc.binding, tc.id, tc.edition, tc.rights); err == nil {
			t.Fatal("missing evidence or invalid selection accepted")
		}
	}
	if calls != 0 {
		t.Fatal("refusal contacted provider")
	}
	if _, err := s.db.Exec(`CREATE TRIGGER withdraw_art AFTER UPDATE OF body ON jobs WHEN json_extract(NEW.body,'$.DraftCoverArt.Status')='incomplete' BEGIN UPDATE jobs SET body=json_remove(NEW.body,'$.DraftCoverArt') WHERE id=NEW.id; END`); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestSelectedCoverArt(t.Context(), j.ID, j.Revision, binding, imageID, "Synthetic edition", "Synthetic rights"); err == nil || calls != 0 {
		t.Fatal("dispatched after retention permission was withdrawn", err, calls)
	}
	if _, err := s.db.Exec("DROP TRIGGER withdraw_art"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	data := coverArtImageBytes(t, "png", 32, 24)
	file := "mbid-" + mbReleaseID + "-" + imageID + ".png"
	count := coverArtImageFixture(t, s.coverArt, mbReleaseID, imageID, "https://archive.org/download/mbid-"+mbReleaseID+"/"+file, "https://ia800100.us.archive.org/12/items/mbid-"+mbReleaseID+"/"+file, coverArtImageResponse("image/png", data))
	transport := s.coverArt.client.Transport
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		var body string
		if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil || !strings.Contains(body, `"RightsBasis":"Synthetic permitted use"`) || !strings.Contains(body, `"Status":"incomplete"`) {
			t.Fatal("request began before rights evidence was durable", err)
		}
		return transport.RoundTrip(r)
	})
	if err := s.RequestSelectedCoverArt(t.Context(), j.ID, j.Revision, binding, imageID, "Synthetic exact edition", "Synthetic permitted use"); err != nil {
		t.Fatal(err)
	}
	if *count != 3 {
		t.Fatal("expected exact redirect chain", *count)
	}
	j, _ = s.Get(j.ID)
	if j.Approved != nil || j.DraftCoverArt == nil || j.DraftCoverArt.Status != "staged" {
		t.Fatal("request incorrectly approved image")
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("approved without embedding permission")
	}
	if err := s.AuthorizeSelectedCoverArt(j.ID, j.Revision, "wrong", "Embedding rights"); err == nil {
		t.Fatal("accepted wrong digest")
	}
	if err := s.AuthorizeSelectedCoverArt(j.ID, j.Revision, j.DraftCoverArt.SHA256, ""); err == nil {
		t.Fatal("accepted missing embedding rights")
	}
	if err := s.AuthorizeSelectedCoverArt(j.ID, j.Revision, j.DraftCoverArt.SHA256, "Embedding rights"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	data = coverArtImageBytes(t, "png", 24, 20)
	coverArtImageFixture(t, s.coverArt, mbReleaseID, imageID, "https://archive.org/download/mbid-"+mbReleaseID+"/"+file, "https://ia800100.us.archive.org/12/items/mbid-"+mbReleaseID+"/"+file, coverArtImageResponse("image/png", data))
	if err := s.RequestSelectedCoverArt(t.Context(), j.ID, j.Revision, binding, imageID, "Synthetic exact edition", "New retention rights"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.DraftCoverArt.EmbedBasis != "" || j.DraftCoverArt.EmbedSHA256 != "" {
		t.Fatal("new bytes reused embedding permission")
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("new bytes approved without new embedding permission")
	}
	if err := s.AuthorizeSelectedCoverArt(j.ID, j.Revision, j.DraftCoverArt.SHA256, "New embedding rights"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	conflict := j.Proposed
	conflict.Tags = map[string][]string{"MUSICBRAINZ_ALBUMID": {idGroup}}
	conflict.Verified = map[string]Verification{"MUSICBRAINZ_ALBUMID": {Values: []string{idGroup}, Evidence: "reviewed"}}
	if j.AcceptedRecordingIdentity != nil {
		t.Fatal("test requires no accepted identity")
	}
	if err := s.applySelectedCoverArt(j, &conflict); err == nil {
		t.Fatal("accepted artwork conflicting with approved release identifier")
	}
	conflict.Verified = nil
	if err := s.applySelectedCoverArt(j, &conflict); err != nil {
		t.Fatal("unverified release identifier blocked artwork", err)
	}
	if _, err := s.db.Exec("UPDATE selected_cover_art SET body=? WHERE id=?", []byte("changed"), j.DraftCoverArt.BlobID); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("approval accepted altered staged bytes")
	}
	if _, err := s.db.Exec("UPDATE selected_cover_art SET body=? WHERE id=?", data, j.DraftCoverArt.BlobID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j, _ = s.Get(j.ID)
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{idGroup}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	if err := s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"MUSICBRAINZ_ALBUMID": {Evidence: "Reviewed a different edition"}}, nil); err == nil || !strings.Contains(err.Error(), "artwork edition") {
		t.Fatal("accepted conflicting release identifier", err)
	}
	out := filepath.Join(s.OutputPath, j.Owned[0].Path)
	journal := Journal{New: []NewFile{{Path: j.Owned[0].Path, Stage: j.Owned[0].Path, Hash: j.Owned[0].Hash}}}
	if held, err := s.stagedMetadata(journal, *j.Approved, &j); err != nil || len(held) != 0 {
		t.Fatal("valid journal rejected", held, err)
	}
	wrong := *j.Approved
	art := *wrong.CoverArt
	art.SHA256, art.EmbedSHA256, wrong.ArtworkSHA256 = artworkHash([]byte("different")), artworkHash([]byte("different")), artworkHash([]byte("different"))
	wrong.CoverArt = &art
	if _, err := s.stagedMetadata(journal, wrong, &j); err == nil {
		t.Fatal("journal with another artwork digest accepted")
	}
	art.EmbedBasis = ""
	if _, err := s.stagedMetadata(journal, wrong, &j); err == nil {
		t.Fatal("journal without embedding permission accepted")
	}
	got, err := taglib.ReadImage(out)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("publication lost selected artwork", err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	got, err = taglib.ReadImage(out)
	if j.State != "published" || err != nil || !bytes.Equal(got, data) {
		t.Fatal("rebuild lost selected artwork", j.Message, err)
	}
	if _, err := s.db.Exec("UPDATE selected_cover_art SET body=? WHERE id=?", []byte("changed"), j.Approved.CoverArt.BlobID); err != nil {
		t.Fatal(err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	got, err = taglib.ReadImage(out)
	if j.State != "held" || err != nil || !bytes.Equal(got, data) {
		t.Fatal("corrupted staging did not preserve published output", j.State, j.Message, err)
	}
}

func TestSelectedCoverArtLinkCancellationPreservesBytes(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	data := coverArtImageBytes(t, "png", 32, 24)
	result, err := s.db.Exec("INSERT INTO selected_cover_art(job, body) VALUES(?, ?)", j.ID, data)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	j.DraftCoverArt = &SelectedCoverArt{Source: j.Source, SourceHash: j.SourceHash, Release: mbReleaseID, ImageID: "123", Binding: "synthetic binding", EditionEvidence: "Synthetic edition", RightsBasis: "Synthetic permitted use", RetentionAuthorized: true, Status: "staged", SHA256: artworkHash(data), Format: "png", Bytes: len(data), Width: 32, Height: 24, BlobID: blob, OwnerID: j.ID}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior := j.DraftCoverArt
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, replaced := jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if linked.DraftCoverArt != nil || linked.LinkPrior == nil || !reflect.DeepEqual(linked.LinkPrior.Review.DraftCoverArt, prior) {
		t.Fatal("link failed to isolate the incoming artwork draft")
	}
	// A different identity starts fresh, but must not apply the saved link snapshot.
	linked.NewIdentity = linked.SourceHash
	if !linked.Fresh() || linked.DraftCoverArt != nil {
		t.Fatal("different identity could apply the earlier artwork draft")
	}
	s.Close()
	s = reopen()
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(restored.DraftCoverArt, prior) {
		t.Fatal("cancellation lost artwork evidence")
	}
	got, err := s.selectedCoverBytes(restored.DraftCoverArt)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("cancellation lost staged image bytes", err)
	}
	earlier := jobAt(t, s, old.Source)
	if err := s.Link(restored.ID, restored.Revision, earlier.ID, earlier.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked = jobAt(t, s, j.Source)
	if err := s.DecideIdentity(linked.ID, linked.Revision, true, nil, "Synthetic different recording"); err != nil {
		t.Fatal(err)
	}
	linked = jobAt(t, s, j.Source)
	if err := s.Approve(linked.ID, linked.Revision, linked.Proposed, "Synthetic different recording", false, false, false, true, linked.Profile); err != nil {
		t.Fatal("different identity approval failed", err)
	}
	linked = jobAt(t, s, j.Source)
	if linked.Approved == nil || linked.Approved.CoverArt != nil {
		t.Fatal("different identity inherited the prior artwork draft")
	}
}

func TestSelectedCoverArtStopsWhenReviewChangesDuringRequest(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":123,"approved":true,"front":true,"back":false,"types":["Front"],"comment":""}]}`, mbReleaseID)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	binding := j.RecordingObservation().CoverArtToken()
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Message','changed during request') WHERE id=?`, j.ID); err != nil {
			t.Fatal(err)
		}
		file := "mbid-" + mbReleaseID + "-123.png"
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://archive.org/download/mbid-" + mbReleaseID + "/" + file}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if err := s.RequestSelectedCoverArt(t.Context(), j.ID, j.Revision, binding, "123", "Synthetic edition", "Synthetic rights"); err == nil {
		t.Fatal("changed review accepted")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM selected_cover_art").Scan(&count); err != nil || calls != 1 || count != 0 {
		t.Fatal("stale request dispatched or staged", calls, count, err)
	}
	current, err := s.Get(j.ID)
	if err != nil || current.DraftCoverArt == nil || current.DraftCoverArt.Status != "incomplete" || current.DraftCoverArt.RightsBasis != "Synthetic rights" {
		t.Fatal("request evidence was not retained", err)
	}
}
