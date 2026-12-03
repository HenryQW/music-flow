package flow

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestPublishedCoverArtRefresh(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, mustJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":123,"approved":true,"front":true,"back":false,"types":["Front"],"comment":""}]}`, mbReleaseID)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	old := coverArtImageBytes(t, "png", 32, 24)
	file := "mbid-" + mbReleaseID + "-123.png"
	fixture := func(data []byte) *int {
		return coverArtImageFixture(t, s.coverArt, mbReleaseID, "123", "https://archive.org/download/mbid-"+mbReleaseID+"/"+file, "https://ia800100.us.archive.org/12/items/mbid-"+mbReleaseID+"/"+file, coverArtImageResponse("image/png", data))
	}
	fixture(old)
	if err := s.RequestSelectedCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), "123", "Exact edition", "Rights for this image"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if err := s.AuthorizeSelectedCoverArt(j.ID, j.Revision, j.DraftCoverArt.SHA256, "Original embedding rights"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	out := filepath.Join(s.OutputPath, j.Owned[0].Path)
	originalOutput, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Job){
		func(j *Job) { j.FieldPolicies = map[string]FieldPolicy{"ARTWORK": {Locked: true}} },
		func(j *Job) { j.FieldSources = map[string]string{"ARTWORK": "manual"} },
		func(j *Job) { j.Approved.CoverArt.SourceHash = "other" },
		func(j *Job) { j.Approved.CoverArt.OwnerID++ },
		func(j *Job) { j.Approved.CoverArt.RightsBasis = "" },
		func(j *Job) {
			j.Approved.Tags = map[string][]string{"MUSICBRAINZ ALBUM ID": {"00000000-0000-0000-0000-000000000000"}}
			j.Approved.Verified = map[string]Verification{"MUSICBRAINZ ALBUM ID": {Values: []string{"00000000-0000-0000-0000-000000000000"}}}
		},
	} {
		copy := j
		metadata := *j.Approved
		art := *metadata.CoverArt
		metadata.CoverArt = &art
		copy.Approved = &metadata
		change(&copy)
		if copy.CanRefreshPublishedCoverArt() == nil {
			t.Fatal("accepted incompatible artwork evidence")
		}
	}
	if _, err := s.db.Exec(`CREATE TRIGGER withdraw_art AFTER UPDATE OF body ON jobs WHEN json_extract(NEW.body,'$.CoverArtRefresh.RetentionBasis') IS NOT NULL BEGIN UPDATE jobs SET body=json_remove(NEW.body,'$.CoverArtRefresh') WHERE id=NEW.id; END`); err != nil {
		t.Fatal(err)
	}
	s.coverArt.client.Transport = coverArtRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("dispatched after refresh permission withdrawal")
		return nil, nil
	})
	if err := s.PreviewPublishedCoverArt(t.Context(), j.ID, j.Revision, "Synthetic retention rights"); err == nil {
		t.Fatal("accepted withdrawn refresh permission")
	}
	if _, err := s.db.Exec("DROP TRIGGER withdraw_art"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("failed")), Request: r}, nil
	})
	if err := s.PreviewPublishedCoverArt(t.Context(), j.ID, j.Revision, "New retention rights"); err == nil {
		t.Fatal("accepted failed request")
	}
	failed, _ := s.Get(j.ID)
	if failed.CoverArtRefresh.Failure == "" || failed.Approved.ArtworkSHA256 != j.Approved.ArtworkSHA256 {
		t.Fatal("failure changed approved image")
	}
	if err := s.ApplyPublishedCoverArt(j.ID, failed.Revision, failed.CoverArtRefresh.Number, "x", "Embedding rights"); err == nil {
		t.Fatal("applied failed preview")
	}
	fresh := coverArtImageBytes(t, "png", 20, 16)
	calls := fixture(fresh)
	if err := s.PreviewPublishedCoverArt(t.Context(), j.ID, failed.Revision, "New retention rights"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if *calls != 3 || j.CoverArtRefresh.New.SHA256 != artworkHash(fresh) || j.CoverArtRefresh.Old.SHA256 != artworkHash(old) {
		t.Fatal("wrong preview")
	}
	if j.CoverArtRefresh.New.EmbedBasis != "" || j.CoverArtRefresh.New.EmbedSHA256 != "" {
		t.Fatal("preview reused embedding permission")
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number, j.CoverArtRefresh.Old.SHA256, "New embedding rights"); err == nil {
		t.Fatal("accepted old digest")
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number, j.CoverArtRefresh.New.SHA256, ""); err == nil {
		t.Fatal("accepted missing embedding rights")
	}
	forged := j
	preview := *j.CoverArtRefresh
	newArt := *preview.New
	newArt.OwnerID++
	preview.New = &newArt
	forged.CoverArtRefresh = &preview
	if validPublishedCoverArtPreview(forged) {
		t.Fatal("accepted preview owned by another job")
	}
	for _, which := range []string{"old", "new"} {
		got, typ, err := s.PublishedCoverArtBytes(j.ID, which)
		if err != nil || typ != "image/png" || (which == "old" && !bytes.Equal(got, old)) || (which == "new" && !bytes.Equal(got, fresh)) {
			t.Fatal("image preview", which, err)
		}
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number+1, j.CoverArtRefresh.New.SHA256, "New embedding rights"); err == nil {
		t.Fatal("accepted wrong preview")
	}
	if err := os.WriteFile(out, []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number, j.CoverArtRefresh.New.SHA256, "New embedding rights"); err == nil {
		t.Fatal("accepted changed output")
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "external edit" {
		t.Fatal("changed output was overwritten", err)
	}
	if err := os.WriteFile(out, originalOutput, 0600); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(s.InputPath, j.Source)
	sourceBytes, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number, j.CoverArtRefresh.New.SHA256, "New embedding rights"); err == nil {
		t.Fatal("accepted changed source")
	}
	if err := os.WriteFile(sourcePath, sourceBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE selected_cover_art SET body=? WHERE id=?", []byte("corrupt"), j.CoverArtRefresh.New.BlobID); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number, j.CoverArtRefresh.New.SHA256, "New embedding rights"); err == nil {
		t.Fatal("accepted corrupt preview image")
	}
	if _, err := s.db.Exec("UPDATE selected_cover_art SET body=? WHERE id=?", fresh, j.CoverArtRefresh.New.BlobID); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedCoverArt(j.ID, j.Revision, j.CoverArtRefresh.Number, j.CoverArtRefresh.New.SHA256, "New embedding rights"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.State != "published" || j.Approved.ArtworkSHA256 != artworkHash(fresh) {
		t.Fatal("apply did not save without queue")
	}
	data, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(data, originalOutput) {
		t.Fatal("apply changed output", err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	got, err := taglib.ReadImage(out)
	if j.State != "published" || err != nil || !bytes.Equal(got, fresh) {
		t.Fatal("rebuild did not publish refreshed artwork", j.State, j.Message, err)
	}
}
