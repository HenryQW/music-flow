package flow

import (
	"database/sql"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
	"modernc.org/sqlite"
)

const wrapperCredit = "Duet <A> & B"

// PublishedArtistWebFixture provides the ordinary authenticated handler with a
// separately approved digital edition, a published copy and an offline provider.
func PublishedArtistWebFixture(t *testing.T) (*Store, Job) {
	t.Helper()
	s, j, _ := itunesAlbumPublishedFixture(t)
	artistResponse(s, j, wrapperCredit)
	return s, j
}

// BreakITunesArtistReviewWrites keeps saved reviews readable but makes a new
// review insert fail in SQLite. The returned function restores the table.
func BreakITunesArtistReviewWrites(t *testing.T, s *Store) func() {
	t.Helper()
	if _, err := s.db.Exec(`ALTER TABLE release_itunes_artist_reviews RENAME TO saved_artist_reviews; CREATE VIEW release_itunes_artist_reviews AS SELECT * FROM saved_artist_reviews`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := s.db.Exec(`DROP VIEW release_itunes_artist_reviews; ALTER TABLE saved_artist_reviews RENAME TO release_itunes_artist_reviews`); err != nil {
			t.Fatal(err)
		}
	}
}

func artistResponse(s *Store, j Job, credit string) (string, *int) {
	wire := strings.Replace(string(j.AcceptedITunesEdition.Collection.Retained.Wire), `"artistName":"Album artist"`, `"artistName":"`+credit+`"`, 1)
	calls := 0
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	return wire, &calls
}

func observeReleaseArtist(t *testing.T, s *Store, j Job, credit string) int64 {
	t.Helper()
	wire, calls := artistResponse(s, j, credit)
	p, err := s.ITunesAlbumArtistRefresh(j.Release.ID)
	if err != nil || p.RequestBlocked != nil {
		t.Fatal(err, p.RequestBlocked)
	}
	if err = s.ObserveITunesAlbumArtistRefresh(t.Context(), j.Release.ID, p.Token, false); err == nil || *calls != 0 {
		t.Fatal("observation without consent", err, *calls)
	}
	if err = s.ObserveITunesAlbumArtistRefresh(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	p, err = s.ITunesAlbumArtistRefresh(j.Release.ID)
	if err != nil || p.Latest == nil || p.Artist != credit || string(p.Latest.Response) != wire || *calls != 1 {
		t.Fatal("retained observation", p.Artist, err, *calls)
	}
	return p.Latest.Number
}
func previewReleaseArtist(t *testing.T, s *Store, j Job, credit string) *ITunesReleaseArtistReview {
	t.Helper()
	id := observeReleaseArtist(t, s, j, credit)
	preview := func(a, b, c bool) (int64, error) {
		return s.PreviewITunesAlbumArtistRefresh(j.Release.ID, id, "Booklet names both artists together", "All liner notes identify one language", "The label identifies this edition as pop", a, b, c)
	}
	for _, consent := range [][3]bool{{false, true, true}, {true, false, true}, {true, true, false}} {
		if _, err := preview(consent[0], consent[1], consent[2]); err == nil {
			t.Fatal("accepted missing review consent", consent)
		}
	}
	n, err := preview(true, true, true)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.ITunesAlbumArtistRefresh(j.Release.ID)
	if err != nil || p.Blocked != nil || p.Preview == nil || p.Preview.Number != n {
		t.Fatal("saved preview", err, p.Blocked)
	}
	return p.Preview
}
func TestITunesReleaseArtistPublishedMembersAndLongHistory(t *testing.T) {
	s, j, _ := itunesAlbumPublishedFixture(t)
	second := publishSecondITunesMember(t, s, j)
	j = jobAt(t, s, j.Source)
	// Jobs saved before History existed lack its completeness flag. An update
	// must preserve their partial History without inventing earlier events.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body,'$.FullHistory') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	// Events use the original nine-column History schema. Older messages are opaque.
	_, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<4100) INSERT INTO history(job,at,attempt,state,message,profile,source,outputs) SELECT ?, '2020-01-01T00:00:00Z',i,'published',?,0,?,'old/file.m4a' FROM n`, j.ID, strings.Repeat("legacy ", 320), j.SourceHash)
	if err != nil {
		t.Fatal(err)
	}
	p := previewReleaseArtist(t, s, j, wrapperCredit)
	if len(p.Members) != 2 {
		t.Fatal("preview omitted member")
	}
	apply := func(token string, consent bool) error {
		return s.ApplyITunesAlbumArtistRefresh(j.Release.ID, p.Number, token, consent)
	}
	if apply(p.Token(), false) == nil || apply("old page", true) == nil {
		t.Fatal("applied without exact preview consent")
	}
	if err = apply(p.Token(), true); err != nil {
		t.Fatal(err)
	}
	if apply(p.Token(), true) == nil {
		t.Fatal("applied twice")
	}
	for _, old := range []Job{j, second} {
		next := jobAt(t, s, old.Source)
		tags := maps.Clone(old.Approved.Tags)
		tags["ALBUMARTIST"] = []string{wrapperCredit}
		if next.ID == j.ID && next.FullHistory {
			t.Fatal("legacy event history was marked complete")
		}
		if next.State != "queued" || next.FieldSources["ALBUMARTIST"] != "iTunes" || !reflect.DeepEqual(next.Approved.Tags, tags) || !reflect.DeepEqual(next.AcceptedITunesEdition, old.AcceptedITunesEdition) {
			t.Fatal("changed unrelated approval or missed member", old.Source)
		}
	}
	for range 2 {
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatal("publish", ran, err)
		}
	}
	for _, old := range []Job{j, second} {
		next := jobAt(t, s, old.Source)
		tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, next.Owned[0].Path))
		if err != nil || next.State != "published" || !reflect.DeepEqual(tags["ALBUMARTIST"], []string{wrapperCredit}) {
			t.Fatal("published opaque artist", err, tags["ALBUMARTIST"])
		}
		if hash, err := rootHash(s.input, next.Source); err != nil || hash != old.SourceHash {
			t.Fatal("source changed", err)
		}
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM history WHERE job=? AND message=?`, j.ID, strings.Repeat("legacy ", 320)).Scan(&count); err != nil || count != 4100 {
		t.Fatal("old History changed", count, err)
	}
	s.Close()
	s, err = Open(filepath.Join(filepath.Dir(s.InputPath), "data"), s.InputPath, s.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p = previewReleaseArtist(t, s, jobAt(t, s, j.Source), "Second reviewed credit")
	if err = apply(p.Token(), true); err != nil {
		t.Fatal("repeat after restart", err)
	}
}
func TestITunesReleaseArtistProtectsManualAndEdition(t *testing.T) {
	s, j, _ := itunesAlbumPublishedFixture(t)
	wire := string(j.AcceptedITunesEdition.Collection.Retained.Wire)
	for _, pair := range [][2]string{{"Candidate artist", "different track artist"}, {"Album <observed>", "different album"}, {"<wrapper>", "different native evidence"}} {
		bad := strings.ReplaceAll(wire, pair[0], pair[1])
		if bad == wire {
			t.Fatal("missing fixture field")
		}
		if _, _, _, err := checkITunesAlbumArtistLayout([]byte(bad), []Job{j}); err == nil {
			t.Fatal("accepted conflicting evidence", pair)
		}
	}
	tags := map[string][]string{"ALBUM": j.Approved.Tags["ALBUM"], "ALBUMARTIST": {"Manual credit"}}
	if err := s.PreviewCorrection(j.Release.ID, tags); err != nil {
		t.Fatal(err)
	}
	page, err := s.Correction(j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyCorrection(j.Release.ID, page.Preview.Number, tags, "Booklet identifies this manual artist"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publish manual credit", ran, err)
	}
	j = jobAt(t, s, j.Source)
	id := observeReleaseArtist(t, s, j, wrapperCredit)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if _, err = s.PreviewITunesAlbumArtistRefresh(j.Release.ID, id, "Original credit", "Single language", "Popular music", true, true, true); err == nil {
		t.Fatal("manual credit accepted")
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != before {
		t.Fatal("manual job changed")
	}
}
func TestITunesReleaseArtistLockedEvidence(t *testing.T) {
	s, j, _ := itunesAlbumPublishedFixture(t)
	p := previewReleaseArtist(t, s, j, wrapperCredit)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if _, err := s.db.Exec(`CREATE TEMP TRIGGER rewrite_history AFTER UPDATE ON jobs BEGIN UPDATE history SET message='changed'; END`); err != nil {
		t.Fatal(err)
	}
	apply := func() error { return s.ApplyITunesAlbumArtistRefresh(j.Release.ID, p.Number, p.Token(), true) }
	if err := apply(); err == nil || !strings.Contains(err.Error(), "temporary") {
		t.Fatal("temporary trigger accepted", err)
	}
	if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != before {
		t.Fatal("job changed")
	}
	if _, err := s.db.Exec(`DROP TRIGGER temp.rewrite_history; ALTER TABLE history ADD COLUMN unknown TEXT`); err != nil {
		t.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), "unsupported History schema") {
		t.Fatal("unsupported history shape accepted", err)
	}
	if _, err := s.db.Exec(`ALTER TABLE history DROP COLUMN unknown`); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	original := s.db
	defer original.Close()
	s.db = sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		_, err := original.Exec(`UPDATE release_itunes_artist_observations SET body=json_set(body,'$.Store','US') WHERE id=?`, p.AttemptID)
		return err
	}})
	s.db.SetMaxOpenConns(1)
	if err = apply(); err == nil || !strings.Contains(err.Error(), "damaged iTunes album artist review") {
		t.Fatal("expected changed storefront to invalidate review", err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != before {
		t.Fatal("concurrent refusal overwrote job")
	}
}

func TestITunesReleaseArtistPreviewAdmission(t *testing.T) {
	s, j, _ := itunesAlbumPublishedFixture(t)
	p := previewReleaseArtist(t, s, j, wrapperCredit)
	preview := func() error {
		_, err := s.PreviewITunesAlbumArtistRefresh(j.Release.ID, p.AttemptID, p.CreditNote, p.LanguageNote, p.ApplicabilityNote, true, true, true)
		return err
	}
	row, err := s.db.Exec(`INSERT INTO release_itunes_artist_reviews(release,body) VALUES(?,zeroblob(?))`, j.Release.ID, maxProviderAlbumBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err = preview(); err == nil || !strings.Contains(err.Error(), "evidence limit") {
		t.Fatal("oversized preview history admitted", err)
	}
	pad, err := row.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`DELETE FROM release_itunes_artist_reviews WHERE id=?`, pad); err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?) INSERT INTO release_itunes_artist_reviews(release,body) SELECT r.release,r.body FROM release_itunes_artist_reviews r,n WHERE r.id=?`, maxLayoutMembers-1, p.Number)
	if err != nil {
		t.Fatal(err)
	}
	if err = preview(); err == nil || !strings.Contains(err.Error(), "history is full") {
		t.Fatal("full preview history admitted", err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM release_itunes_artist_reviews WHERE release=?`, j.Release.ID).Scan(&count); err != nil || count != maxLayoutMembers {
		t.Fatal("refusal changed saved reviews", count, err)
	}
}

func TestITunesReleaseArtistObservationAdmission(t *testing.T) {
	s, j, _ := itunesAlbumPublishedFixture(t)
	first := observeReleaseArtist(t, s, j, wrapperCredit)
	_, calls := artistResponse(s, j, wrapperCredit)
	observe := func() error {
		t.Helper()
		p, err := s.ITunesAlbumArtistRefresh(j.Release.ID)
		if err != nil || p.RequestBlocked != nil {
			t.Fatal(err, p.RequestBlocked)
		}
		return s.ObserveITunesAlbumArtistRefresh(t.Context(), j.Release.ID, p.Token, true)
	}
	count := func() int {
		t.Helper()
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM release_itunes_artist_observations WHERE release=?`, j.Release.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	copyFirst := `INSERT INTO release_itunes_artist_observations(release,body) SELECT release,body FROM release_itunes_artist_observations WHERE id=?`
	// An older large observation leaves no room for another bounded response.
	padding, err := s.db.Exec(`INSERT INTO release_itunes_artist_observations(release,body) VALUES(?,?)`, j.Release.ID, strings.Repeat("x", maxProviderAlbumBytes-maxCollectionWireBytes/2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(copyFirst, first); err != nil {
		t.Fatal(err)
	}
	if err = observe(); err == nil || !strings.Contains(err.Error(), "cannot retain another bounded response") || *calls != 0 {
		t.Fatal("admitted an observation beyond the byte ceiling", err, *calls)
	}
	padID, _ := padding.LastInsertId()
	if _, err = s.db.Exec(`DELETE FROM release_itunes_artist_observations WHERE id=?`, padID); err != nil {
		t.Fatal(err)
	}
	for count() < maxLayoutMembers {
		if _, err = s.db.Exec(copyFirst, first); err != nil {
			t.Fatal(err)
		}
	}
	if err = observe(); err == nil || !strings.Contains(err.Error(), "history is full") || *calls != 0 {
		t.Fatal("admitted an observation beyond the count ceiling", err, *calls)
	}
	if count() != maxLayoutMembers {
		t.Fatal("refusal changed retained observations")
	}
}
