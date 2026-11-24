package flow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func albumArtistFixture(t *testing.T) (*Store, Job, Job, Job) {
	t.Helper()
	s, incoming, first, second := albumConversionFixture(t)
	for _, j := range []*Job{&first, &second} {
		m := *j.Approved
		m.Tags = cloneTags(m.Tags)
		m.Tags["ALBUMARTIST"] = []string{"First", "繁體中文", "Third"}
		j.Approved = &m
		j.FieldSources = map[string]string{"ALBUM": "album source", "ALBUMARTIST": "artist source"}
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	return s, incoming, jobAt(t, s, first.Source), jobAt(t, s, second.Source)
}

func syntheticAlbumArtistPreview(t *testing.T, s *Store) CorrectionPreview {
	t.Helper()
	p := syntheticAlbumPreview(t, s)
	p.Tags["ALBUM"] = []string{"繁體中文"}
	p.Tags["ALBUMARTIST"] = []string{"First", "繁体中文", "Third"}
	p.Conversion.Field = "ALBUMARTIST"
	p.Conversion.Index = 1
	p.Conversion.AlbumArtists = []string{"First", "繁體中文", "Third"}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(body), p.Number); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChineseAlbumArtistApplyAndLinkCancellation(t *testing.T) {
	s, incoming, first, second := albumArtistFixture(t)
	p := syntheticAlbumArtistPreview(t, s)
	if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet", true, true); err == nil {
		t.Fatal("album route accepted artist preview")
	}
	for _, consent := range [][2]bool{{false, true}, {true, false}} {
		if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", consent[0], consent[1]); err == nil {
			t.Fatal("accepted without both consents")
		}
	}
	if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", true, true); err != nil {
		t.Fatal(err)
	}
	for _, before := range []Job{first, second} {
		j, err := s.Get(before.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Approved.Value("ALBUM") != "繁體中文" || !slices.Equal(j.Approved.Tags["ALBUMARTIST"], []string{"First", "繁体中文", "Third"}) || len(j.ChineseAlbumHistory) != 1 {
			t.Fatal("conversion changed an unrelated value or lost history")
		}
		h := j.ChineseAlbumHistory[0]
		if h.PriorFieldSource != "artist source" || !reflect.DeepEqual(h.PriorCorrection, before.Correction) || !reflect.DeepEqual(h.Preview, p.Conversion) || h.Source != before.Source || h.SourceHash != before.SourceHash || h.Revision != before.Revision {
			t.Fatal("conversion lost per-member evidence")
		}
	}
	first = jobAt(t, s, first.Source)
	history := slices.Clone(first.ChineseAlbumHistory)
	first.State = "published"
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(incoming.ID, incoming.Revision, first.ID, first.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	incoming, first = jobAt(t, s, incoming.Source), jobAt(t, s, first.Source)
	if !reflect.DeepEqual(incoming.ChineseAlbumHistory, history) {
		t.Fatal("link lost artist conversion history")
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, first.ID, first.Revision, true); err != nil {
		t.Fatal(err)
	}
	if len(jobAt(t, s, incoming.Source).ChineseAlbumHistory) != 0 || !reflect.DeepEqual(jobAt(t, s, first.Source).ChineseAlbumHistory, history) {
		t.Fatal("cancellation did not restore histories")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM chinese_album_snapshots").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one shared snapshot: %d %v", count, err)
	}
}

func TestChineseAlbumArtistRefusesUnsafePreview(t *testing.T) {
	for _, condition := range []string{"stale", "member left", "source", "output", "other artist", "album", "index", "field", "converter", "credit"} {
		t.Run(condition, func(t *testing.T) {
			s, _, _, second := albumArtistFixture(t)
			p := syntheticAlbumArtistPreview(t, s)
			switch condition {
			case "stale":
				second.Message = "Changed"
				if err := s.save(&second); err != nil {
					t.Fatal(err)
				}
			case "member left":
				second.Release = nil
				if err := s.save(&second); err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, second.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := s.output.WriteFile("library/earlier.m4a", []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "other artist":
				p.Tags["ALBUMARTIST"][2] = "Changed"
			case "album":
				p.Tags["ALBUM"] = []string{"Changed"}
			case "index":
				p.Conversion.Index = 99
			case "field":
				p.Conversion.Field = "ALBUM"
			case "converter":
				p.Conversion.ConfigSHA256 = strings.Repeat("b", 64)
			}
			if condition == "other artist" || condition == "album" || condition == "index" || condition == "field" || condition == "converter" {
				body, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(body), p.Number); err != nil {
					t.Fatal(err)
				}
			}
			note := "Booklet"
			if condition == "credit" {
				note = " "
			}
			if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, note, true, true); err == nil {
				t.Fatal("unsafe conversion accepted")
			}
			if got := jobAt(t, s, "earlier.flac"); !slices.Equal(got.Approved.Tags["ALBUMARTIST"], []string{"First", "繁體中文", "Third"}) {
				t.Fatal("failed approval changed member")
			}
		})
	}
}

func TestChineseAlbumArtistPreviewAndSupersession(t *testing.T) {
	s, _, _, _ := albumArtistFixture(t)
	if err := s.PreviewChineseAlbumArtistConversion(context.Background(), 1, 1, albumArtistForm(t, s), "Chinese artist in booklet", true); err != nil {
		t.Fatal(err)
	}
	page, err := s.Correction(1)
	if err != nil || page.Preview == nil || page.Preview.Conversion == nil {
		t.Fatalf("missing preview: %v", err)
	}
	p := page.Preview
	if p.Conversion.Field != "ALBUMARTIST" || p.Conversion.Index != 1 || !slices.Equal(p.Conversion.OriginalAlbum, []string{"繁體中文"}) || !slices.Equal(p.Conversion.AlbumArtists, []string{"First", "繁體中文", "Third"}) || !slices.Equal(p.Tags["ALBUMARTIST"], []string{"First", "繁体中文", "Third"}) || !slices.Equal(p.Tags["ALBUM"], []string{"繁體中文"}) {
		t.Fatal("preview did not preserve original release values")
	}
	for _, index := range []int{-1, 3} {
		if err := s.PreviewChineseAlbumArtistConversion(context.Background(), 1, index, albumArtistForm(t, s), "Chinese artist in booklet", true); err == nil {
			t.Fatal("invalid index accepted")
		}
		if got, err := latestPreview(s.db, 1); err != nil || got != nil {
			t.Fatalf("invalid request retained preview: %v %v", got, err)
		}
	}
	if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", true, true); err == nil {
		t.Fatal("superseded preview accepted")
	}
	if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Chinese album in booklet", true); err != nil {
		t.Fatal(err)
	}
	album, err := latestPreview(s.db, 1)
	if err != nil || album == nil {
		t.Fatal(err)
	}
	if err := s.ApplyChineseAlbumArtistConversion(1, album.Number, "Booklet", true, true); err == nil {
		t.Fatal("artist route accepted album preview")
	}
}

func TestChineseAlbumArtistCancelledRequestSupersedes(t *testing.T) {
	s, _, _, _ := albumArtistFixture(t)
	p := syntheticAlbumArtistPreview(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.PreviewChineseAlbumArtistConversion(ctx, 1, 1, albumArtistForm(t, s), "Chinese artist in booklet", true); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("cancelled request: %v", err)
	}
	if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", true, true); err == nil {
		t.Fatal("cancelled replacement left old preview active")
	}
	if got, err := latestPreview(s.db, 1); err != nil || got != nil {
		t.Fatalf("cancelled reservation remained: %v %v", got, err)
	}
}

func TestChineseAlbumArtistBusySupersedesPreview(t *testing.T) {
	s, _, _, _ := albumArtistFixture(t)
	p := syntheticAlbumArtistPreview(t, s)
	for i := 0; i < cap(s.slots); i++ {
		s.slots <- struct{}{}
	}
	defer func() {
		for len(s.slots) > 0 {
			<-s.slots
		}
	}()
	err := s.PreviewChineseAlbumArtistConversion(context.Background(), 1, 1, albumArtistForm(t, s), "Chinese artist in booklet", true)
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("busy request: %v", err)
	}
	if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", true, true); err == nil {
		t.Fatal("busy request left old preview active")
	}
}

func TestChineseAlbumArtistFailedRequestSupersedesInFlight(t *testing.T) {
	s, _, _, _ := albumArtistFixture(t)
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	result := make(chan error, 1)
	displayed := albumArtistForm(t, s)
	go func() {
		result <- s.PreviewChineseAlbumArtistConversion(ctx, 1, 1, displayed, "Chinese artist in booklet", true)
	}()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		close(ctx.release)
		t.Fatal("conversion did not start")
	}
	if err := s.PreviewChineseAlbumArtistConversion(context.Background(), 1, -1, albumArtistForm(t, s), "Chinese artist in booklet", true); err == nil {
		close(ctx.release)
		t.Fatal("invalid replacement accepted")
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded conversion completed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("conversion did not finish")
	}
	if p, err := latestPreview(s.db, 1); err != nil || p != nil {
		t.Fatalf("superseded preview remained: %v %v", p, err)
	}
}

func TestChineseAlbumArtistPreservesMultipleAlbumValues(t *testing.T) {
	s, _, first, second := albumArtistFixture(t)
	for _, j := range []*Job{&first, &second} {
		m := *j.Approved
		m.Tags = cloneTags(m.Tags)
		m.Tags["ALBUM"] = []string{"繁體中文", "Second album value"}
		j.Approved = &m
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PreviewChineseAlbumArtistConversion(context.Background(), 1, 1, albumArtistForm(t, s), "Chinese artist in booklet", true); err != nil {
		t.Fatal(err)
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p == nil || p.Conversion == nil {
		t.Fatalf("missing preview: %v", err)
	}
	original := []string{"繁體中文", "Second album value"}
	if !slices.Equal(p.Conversion.OriginalAlbum, original) || !slices.Equal(p.Tags["ALBUM"], original) {
		t.Fatal("preview lost an album value")
	}
	if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", true, true); err != nil {
		t.Fatal(err)
	}
	for _, before := range []Job{first, second} {
		j := jobAt(t, s, before.Source)
		if !slices.Equal(j.Approved.Tags["ALBUM"], original) {
			t.Fatal("approval changed the album")
		}
	}
}

func albumArtistForm(t *testing.T, s *Store) string {
	t.Helper()
	page, err := s.Correction(1)
	if err != nil {
		t.Fatal(err)
	}
	return page.AlbumArtistForm
}

func TestChineseAlbumArtistRejectsAliasWithoutChangingMetadata(t *testing.T) {
	s, _, first, second := albumArtistFixture(t)
	m := *second.Approved
	m.Tags = cloneTags(m.Tags)
	m.Tags["ALBUM ARTIST"] = []string{"Old conflicting credit"}
	second.Approved = &m
	if err := s.save(&second); err != nil {
		t.Fatal(err)
	}
	before := jobAt(t, s, second.Source)
	p := syntheticAlbumArtistPreview(t, s)
	if err := s.ApplyChineseAlbumArtistConversion(1, p.Number, "Booklet", true, true); err == nil || !strings.Contains(err.Error(), "ambiguous album artist") {
		t.Fatalf("alias was not refused: %v", err)
	}
	if got := jobAt(t, s, second.Source); !reflect.DeepEqual(got.Approved, before.Approved) {
		t.Fatal("alias refusal changed metadata")
	}
	if got := jobAt(t, s, first.Source); !reflect.DeepEqual(got.Approved, first.Approved) {
		t.Fatal("alias refusal changed another member")
	}
	if err := s.PreviewChineseAlbumArtistConversion(context.Background(), 1, 1, albumArtistForm(t, s), "Booklet", true); err == nil || !strings.Contains(err.Error(), "ambiguous album artist") {
		t.Fatalf("alias preview: %v", err)
	}
}

func TestChineseAlbumArtistRefusesAcceptedClassicalMapping(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	acceptMappingAuthority(t, s, j)
	j = approveMapping(t, s, saveMapping(t, s, j))
	page, err := s.Correction(j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	original := slices.Clone(page.Current["ALBUMARTIST"])
	if len(original) == 0 {
		t.Fatal("classical mapping has no album artists")
	}
	tags := map[string][]string{"ALBUM": slices.Clone(page.Current["ALBUM"]), "ALBUMARTIST": slices.Clone(original)}
	tags["ALBUMARTIST"][0] += " converted"
	if err := s.PreviewCorrection(j.Release.ID, tags); err != nil {
		t.Fatalf("ordinary preview: %v", err)
	}
	p, err := latestPreview(s.db, j.Release.ID)
	if err != nil || p == nil {
		t.Fatalf("missing preview: %v", err)
	}
	hash := strings.Repeat("a", 64)
	p.Conversion = &ChineseAlbumPreview{Release: j.Release.ID, Field: "ALBUMARTIST", Index: 0, OriginalAlbum: slices.Clone(page.Current["ALBUM"]), Members: p.Seen, AlbumArtists: original, Original: original[0], Converted: tags["ALBUMARTIST"][0], LanguageEvidence: "Booklet identifies Chinese credit", ExecutableSHA256: hash, ConfigSHA256: chineseConfigSHA256, PhraseSHA256: chinesePhraseSHA256, CharacterSHA256: chineseCharacterSHA256, LibrarySHA256: hash, MarisaSHA256: hash, PackageVersions: chinesePackageVersions, ReportedVersion: chineseReportedVersion, At: time.Now().UTC()}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(body), p.Number); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyChineseAlbumArtistConversion(j.Release.ID, p.Number, "Booklet", true, true); err == nil || !strings.Contains(err.Error(), "protected by accepted classical mapping") {
		t.Fatalf("classical refusal: %v", err)
	}
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got.Approved, j.Approved) {
		t.Fatal("classical refusal changed metadata")
	}
}
