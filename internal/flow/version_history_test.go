package flow

import (
	"context"
	"fmt"
	"reflect"
	"testing"
)

func TestTrackVersionsRealApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	m := j.Proposed
	m.Tags["TITLE"] = []string{"approved title"}
	if err := s.Approve(j.ID, j.Revision, m, "synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	versions, err := s.TrackVersions(j.ID, 0)
	if err != nil || len(versions) != 2 || !versions[0].Approved || versions[0].Tags["TITLE"][0] != "approved title" || versions[1].Approved {
		t.Fatalf("approval history: %+v, %v", versions, err)
	}
}

func TestTrackVersionsCaptureAndRetain(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "one.flac", SourceHash: "source-1", State: "review"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	m := metadata()
	m.Tags["MUSICBRAINZ_TRACKID"] = []string{"id-1"}
	m.Tags["ACOUSTID_FINGERPRINT"] = []string{"large-fingerprint"}
	m.Tags["LYRICS:TRACKID"] = []string{"large-lyrics"}
	m.Tags["CUSTOM"] = []string{"custom-id"}
	m.Designated = map[string]string{"CUSTOM": "identifier"}
	m.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Values: []string{"id-1"}, Evidence: "evidence"}}
	m.Lyrics, m.ArtworkSHA256 = "large-lyrics", "artwork"
	j.Approved, j.ApprovedSourceHash = &m, j.SourceHash
	j.FieldSources = map[string]string{"TITLE": "manual"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j.Message = "unrelated"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j.SourceHash = "source-2"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j.Approved.Tags["TITLE"] = []string{"new title"}
	j.Approved.Tags["MUSICBRAINZ_TRACKID"] = []string{"id-2"}
	j.Approved.Verified = nil
	j.FieldSources["TITLE"] = "imported"
	j.ApprovedSourceHash = j.SourceHash
	j.Replaces = 42
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	versions, err := s.TrackVersions(j.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 4 {
		t.Fatalf("got %d versions: %+v", len(versions), versions)
	}
	if versions[0].Tags["TITLE"][0] != "new title" || versions[0].Replaces != 42 || versions[0].ApprovedSourceHash != "source-2" {
		t.Fatalf("current: %+v", versions[0])
	}
	old := versions[1]
	if old.SourceHash != "source-2" || old.ApprovedSourceHash != "source-1" || old.Tags["TITLE"][0] != "合成曲" || old.FieldSources["TITLE"] != "manual" {
		t.Fatalf("previous: %+v", old)
	}
	if !reflect.DeepEqual(old.Verified["MUSICBRAINZ_TRACKID"], []string{"id-1"}) || old.Designated["CUSTOM"] != "identifier" {
		t.Fatalf("identifier history: %+v", old)
	}
	for _, key := range []string{"LYRICS", "LYRICS:TRACKID", "ACOUSTID_FINGERPRINT"} {
		if _, ok := old.Tags[key]; ok {
			t.Fatalf("stored content %s", key)
		}
	}
	if versions[3].Approved || versions[3].SourceHash != "source-1" {
		t.Fatalf("initial: %+v", versions[3])
	}
}

func TestTrackVersionsLegacyRollbackPaginationAndLifetime(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "legacy.flac", SourceHash: "old", State: "review", Approved: ptrMetadata(metadata())}
	j.Approved.Tags["ARTIST"] = []string{"Björk"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	// Simulate a job saved before this table existed.
	if _, err := s.db.Exec("DELETE FROM track_versions"); err != nil {
		t.Fatal(err)
	}
	hits, next, err := s.SearchTrackVersions(t.Context(), "BJÖRK", 0)
	if err != nil || next != 0 || len(hits) != 1 || hits[0].Job != j.ID || hits[0].ID >= 0 {
		t.Fatalf("untouched legacy song: %+v %d %v", hits, next, err)
	}
	j.Message = "legacy status update"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	baseline, err := s.TrackVersions(j.ID, 0)
	if err != nil || len(baseline) != 1 || baseline[0].SourceHash != "old" {
		t.Fatalf("legacy baseline: %+v, %v", baseline, err)
	}
	hits, next, err = s.SearchTrackVersions(t.Context(), "BJÖRK", 0)
	if err != nil || next != 0 || len(hits) != 1 || hits[0].Job != j.ID || hits[0].ID != baseline[0].ID {
		t.Fatalf("recorded version after first save: %+v %d %v", hits, next, err)
	}
	j.SourceHash = "new"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	versions, err := s.TrackVersions(j.ID, 0)
	if err != nil || len(versions) != 2 || versions[1].SourceHash != "old" {
		t.Fatalf("legacy: %+v, %v", versions, err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_version BEFORE INSERT ON track_versions BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	j.SourceHash = "rollback"
	if err = s.save(&j); err == nil {
		t.Fatal("expected transaction failure")
	}
	stored, err := s.get(j.ID)
	if err != nil || stored.SourceHash != "new" {
		t.Fatalf("rollback: %+v, %v", stored, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER reject_version"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_job BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT, 'refused job'); END`); err != nil {
		t.Fatal(err)
	}
	j = stored
	j.SourceHash = "rollback-after-version"
	if err = s.save(&j); err == nil {
		t.Fatal("expected job update failure")
	}
	versions, err = s.TrackVersions(j.ID, 0)
	if err != nil || len(versions) != 2 {
		t.Fatalf("version insert did not roll back: %+v, %v", versions, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER reject_job"); err != nil {
		t.Fatal(err)
	}
	j = stored
	for i := 0; i < 51; i++ {
		j.SourceHash = fmt.Sprintf("hash-%d", i)
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.TrackVersions(j.ID, 0)
	if err != nil || len(first) != 50 {
		t.Fatalf("first page: %d, %v", len(first), err)
	}
	second, err := s.TrackVersions(j.ID, first[len(first)-1].ID)
	if err != nil || len(second) != 3 || second[0].ID >= first[len(first)-1].ID {
		t.Fatalf("second page: %+v, %v", second, err)
	}
	if _, err = s.TrackVersions(j.ID, -1); err == nil {
		t.Fatal("negative cursor accepted")
	}
	oldID := j.ID
	if _, err = s.db.Exec("DELETE FROM jobs WHERE id=?", oldID); err != nil {
		t.Fatal(err)
	}
	replacement := Job{Source: "replacement.flac", State: "review"}
	if err = s.save(&replacement); err != nil {
		t.Fatal(err)
	}
	if replacement.ID != oldID {
		t.Fatalf("expected reused job ID, got %d", replacement.ID)
	}
	versions, err = s.TrackVersions(oldID, 0)
	if err != nil || len(versions) != 1 || versions[0].Source != replacement.Source {
		t.Fatalf("reused ID: %+v, %v", versions, err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM track_versions").Scan(&count); err != nil || count != 54 {
		t.Fatalf("permanent rows: %d, %v", count, err)
	}
}

func ptrMetadata(m Metadata) *Metadata { return &m }
