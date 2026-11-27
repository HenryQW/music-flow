package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func albumConversionFixture(t *testing.T) (*Store, Job, Job, Job) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(func() { s.Close() })
	incoming, first := linkPair(t, s)
	first.Approved.Tags["ALBUM"] = []string{"繁體中文"}
	first.Approved.Tags["TRACKNUMBER"] = []string{"1/2"}
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	first = jobAt(t, s, first.Source)
	second := first
	second.ID, second.Revision = 0, 0
	second.Source, second.SourceHash, second.ApprovedSourceHash = "second.flac", digestText("second"), digestText("second")
	second.State, second.Owned, second.PublishedStem = "failed", nil, ""
	m := *first.Approved
	m.Tags = cloneTags(m.Tags)
	m.Tags["TRACKNUMBER"] = []string{"2/2"}
	second.Approved = &m
	if err := os.WriteFile(filepath.Join(s.InputPath, second.Source), []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&second); err != nil {
		t.Fatal(err)
	}
	return s, incoming, first, jobAt(t, s, second.Source)
}

// Save synthetic converter output to exercise approval without a native binary.
func syntheticAlbumPreview(t *testing.T, s *Store) CorrectionPreview {
	t.Helper()
	tags := map[string][]string{"ALBUM": {"繁体中文"}, "ALBUMARTIST": {"甲", "乙"}}
	if err := s.PreviewCorrection(1, tags); err != nil {
		t.Fatal(err)
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p == nil {
		t.Fatal("missing preview", err)
	}
	hash := strings.Repeat("a", 64)
	p.Conversion = &ChineseAlbumPreview{Release: 1, Field: "ALBUM", Index: 0, OriginalAlbum: []string{"繁體中文"}, Members: p.Seen, AlbumArtists: slices.Clone(tags["ALBUMARTIST"]), Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Booklet identifies this album as Chinese", ExecutableSHA256: hash, ConfigSHA256: chineseConfigSHA256, PhraseSHA256: chinesePhraseSHA256, CharacterSHA256: chineseCharacterSHA256, LibrarySHA256: hash, MarisaSHA256: hash, PackageVersions: chinesePackageVersions, ReportedVersion: chineseReportedVersion, At: time.Now().UTC()}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(body), p.Number); err != nil {
		t.Fatal(err)
	}
	return *p
}

func TestChineseAlbumApprovalAndLinkHistory(t *testing.T) {
	s, incoming, first, second := albumConversionFixture(t)
	prior := *first.Correction
	p := syntheticAlbumPreview(t, s)
	if err := s.ApplyCorrection(1, p.Number, p.Tags, "Booklet credits"); err == nil {
		t.Fatal("ordinary correction accepted conversion")
	}
	if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, false); err == nil {
		t.Fatal("accepted without release-wide consent")
	}
	if err := s.ApplyChineseAlbumConversion(1, p.Number, " ", true, true); err == nil {
		t.Fatal("accepted without original-credit evidence")
	}
	if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err != nil {
		t.Fatal(err)
	}
	for _, before := range []Job{first, second} {
		j := jobAt(t, s, before.Source)
		if j.Approved.Value("ALBUM") != "繁体中文" || !slices.Equal(j.Approved.Tags["ALBUMARTIST"], before.Approved.Tags["ALBUMARTIST"]) || len(j.ChineseAlbumHistory) != 1 {
			t.Fatal("conversion did not preserve values and history")
		}
		h := j.ChineseAlbumHistory[0]
		resolved, err := s.Get(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if h.Member != before.ID || !reflect.DeepEqual(h.PriorCorrection, &prior) || h.Source != before.Source || h.SourceHash != before.SourceHash || h.Revision != before.Revision || h.PriorFieldSource != "manual" || h.Preview != nil || !reflect.DeepEqual(resolved.ChineseAlbumHistory[0].Preview, p.Conversion) || h.OriginalCreditEvidence != "Booklet credits" || j.FieldSources["ALBUM"] != "manual" {
			t.Fatal("conversion lost evidence or prior correction")
		}
	}
	first = jobAt(t, s, first.Source)
	second = jobAt(t, s, second.Source)
	if first.State != "queued" || second.State != "failed" {
		t.Fatal("incorrect publication state")
	}
	history := slices.Clone(first.ChineseAlbumHistory)
	first.State = "published" // Synthetic output has not changed.
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(incoming.ID, incoming.Revision, first.ID, first.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	incoming, first = jobAt(t, s, incoming.Source), jobAt(t, s, first.Source)
	if !reflect.DeepEqual(incoming.ChineseAlbumHistory, history) {
		t.Fatal("link lost conversion history")
	}
	linked, err := s.Get(incoming.ID)
	if err != nil || !reflect.DeepEqual(linked.ChineseAlbumHistory[0].Preview, p.Conversion) {
		t.Fatalf("linked history cannot resolve: %v", err)
	}
	var originalSnapshot string
	if err := s.db.QueryRow("SELECT body FROM chinese_album_snapshots WHERE id=?", p.Number).Scan(&originalSnapshot); err != nil {
		t.Fatal(err)
	}
	corrupt := *p.Conversion
	corrupt.Members = map[int64]int{first.ID + 10000: history[0].Revision}
	corruptBody, err := json.Marshal(corrupt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE chinese_album_snapshots SET body=? WHERE id=?", string(corruptBody), p.Number); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(incoming.ID); err == nil {
		t.Fatal("linked history accepted a different member with the same revision")
	}
	if _, err := s.db.Exec("UPDATE chinese_album_snapshots SET body=? WHERE id=?", originalSnapshot, p.Number); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, first.ID, first.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming, first = jobAt(t, s, incoming.Source), jobAt(t, s, first.Source)
	if len(incoming.ChineseAlbumHistory) != 0 || !reflect.DeepEqual(first.ChineseAlbumHistory, history) {
		t.Fatal("cancellation lost prior histories")
	}
	restored, err := s.Get(first.ID)
	if err != nil || !reflect.DeepEqual(restored.ChineseAlbumHistory[0].Preview, p.Conversion) {
		t.Fatalf("restored history cannot resolve: %v", err)
	}
}

func TestChineseAlbumRejectsStaleAndUnsafePreview(t *testing.T) {
	for _, condition := range []string{"member revision", "source", "output", "capacity", "superseded"} {
		t.Run(condition, func(t *testing.T) {
			s, _, _, second := albumConversionFixture(t)
			if condition == "capacity" {
				second.ChineseAlbumHistory = make([]ChineseAlbumDecision, maxChineseTitleHistory)
				if err := s.save(&second); err != nil {
					t.Fatal(err)
				}
			}
			p := syntheticAlbumPreview(t, s)
			switch condition {
			case "member revision":
				second.Message = "Changed"
				if err := s.save(&second); err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, second.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := s.output.WriteFile("library/earlier.m4a", []byte("external edit"), 0600); err != nil {
					t.Fatal(err)
				}
			case "superseded":
				if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "", false); err == nil {
					t.Fatal("accepted without Chinese evidence")
				}
			}
			if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err == nil {
				t.Fatal("unsafe conversion accepted")
			}
			if got := jobAt(t, s, second.Source); got.Approved.Value("ALBUM") != "繁體中文" {
				t.Fatal("refusal changed another member")
			}
			if got := jobAt(t, s, "earlier.flac"); got.Approved.Value("ALBUM") != "繁體中文" {
				t.Fatal("refusal partially applied the conversion")
			}
		})
	}
}

func TestChineseAlbumNativePreview(t *testing.T) {
	s, _, _, _ := albumConversionFixture(t)
	if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Booklet identifies this album as Chinese", true); err != nil {
		t.Fatal(err)
	}
	c, err := s.Correction(1)
	if err != nil || c.Preview == nil || c.Preview.Conversion == nil {
		t.Fatal("missing conversion preview", err)
	}
	p := c.Preview.Conversion
	if p.Original != "繁體中文" || p.Converted != "繁体中文" || p.ConfigSHA256 == "" || p.ExecutableSHA256 == "" || p.PackageVersions == "" || len(c.Rows) != 2 || c.Blocked != nil {
		t.Fatalf("invalid preview: %+v", c)
	}
	if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Chinese\x00 evidence", true); err == nil {
		t.Fatal("null language evidence accepted")
	}
	if p, err := latestPreview(s.db, 1); err != nil || p != nil {
		t.Fatal("invalid replacement left an earlier preview active", err)
	}
}

func TestChineseAlbumSupersedesInFlightConversion(t *testing.T) {
	s, _, _, _ := albumConversionFixture(t)
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewChineseAlbumConversion(ctx, 1, "Booklet identifies album as Chinese", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("native preview did not start")
	}
	if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "", false); err == nil {
		t.Fatal("accepted a request without language evidence")
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded conversion completed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("superseded conversion did not finish")
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p != nil {
		t.Fatal("superseded preview remained actionable", err)
	}
}

func TestChineseAlbumUnapprovedSourceChanges(t *testing.T) {
	for _, phase := range []string{"preview", "apply"} {
		t.Run(phase, func(t *testing.T) {
			s, incoming, first, second := albumConversionFixture(t)
			incoming.Release = &Membership{ID: 1}
			if err := s.save(&incoming); err != nil {
				t.Fatal(err)
			}
			incoming = jobAt(t, s, incoming.Source)
			var p CorrectionPreview
			if phase == "apply" {
				p = syntheticAlbumPreview(t, s)
			}
			var err error
			if phase == "preview" {
				ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
				result := make(chan error, 1)
				go func() { result <- s.PreviewChineseAlbumConversion(ctx, 1, "Chinese booklet", true) }()
				select {
				case <-ctx.started:
				case <-time.After(10 * time.Second):
					t.Fatal("conversion did not start")
				}
				writeErr := os.WriteFile(filepath.Join(s.InputPath, incoming.Source), []byte("changed"), 0600)
				close(ctx.release)
				if writeErr != nil {
					t.Fatal(writeErr)
				}
				select {
				case err = <-result:
				case <-time.After(10 * time.Second):
					t.Fatal("conversion did not finish")
				}
			} else {
				if err = os.WriteFile(filepath.Join(s.InputPath, incoming.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
				err = s.ApplyChineseAlbumConversion(1, p.Number, "Original credits", true, true)
			}
			if err == nil {
				t.Fatal("changed unapproved source accepted")
			}
			for _, before := range []Job{first, second, incoming} {
				if got := jobAt(t, s, before.Source); !reflect.DeepEqual(got, before) {
					t.Fatalf("refusal changed %s", before.Source)
				}
			}
		})
	}
}

func TestChineseAlbumInterruptedReservationOnRestart(t *testing.T) {
	s, reopen := testStore(t)
	j := Job{Source: "member.flac", SourceHash: digestText("member"), State: "review", Release: &Membership{ID: 1}, Proposed: metadata()}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("member"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	const pending = `{"Pending":true,"Tags":{"ALBUM":["original"]},"extra":{"retain":[1]}}`
	const completed = `{"Tags":{"ALBUM":["completed"]},"extra":"keep"}`
	const malformed = `{"Pending":true,"Tags":"malformed"}`
	// Place the second pending row beyond the first startup batch.
	if _, err := s.db.Exec("INSERT INTO release_previews(id, release, body) VALUES(1, 1, ?), (2, 3, ?)", pending, malformed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE ids(id) AS (VALUES(3) UNION ALL SELECT id+1 FROM ids WHERE id<32)
INSERT INTO release_previews(id, release, body) SELECT id, 2, ? FROM ids`, completed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO release_previews(id, release, body) VALUES(35, 4, ?)", pending); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	defer s.Close()
	got, err := latestPreview(s.db, 1)
	if err != nil || got == nil || got.Pending || !got.Interrupted {
		t.Fatalf("reservation not interrupted: %+v %v", got, err)
	}
	page, err := s.Correction(1)
	if err != nil || page.Blocked == nil || !strings.Contains(page.Blocked.Error(), "interrupted") {
		t.Fatalf("interrupted preview remained actionable: %+v %v", page, err)
	}
	for id, want := range map[int64]string{
		2: malformed, 3: completed, 32: completed,
		35: `{"Interrupted":true,"Pending":false,"Tags":{"ALBUM":["original"]},"extra":{"retain":[1]}}`,
	} {
		var body string
		if err = s.db.QueryRow("SELECT body FROM release_previews WHERE id=?", id).Scan(&body); err != nil || body != want {
			t.Fatalf("preview %d: got %s, want %s: %v", id, body, want, err)
		}
	}
}

// cancelDuringAlbumHash cancels on the first context-aware source read after
// the conversion has acquired the store lock for final validation.
type cancelDuringAlbumHash struct {
	context.Context
	store       *Store
	cancel      context.CancelFunc
	lockedCalls atomic.Int32
}

func (c *cancelDuringAlbumHash) Err() error {
	if c.store.mu.TryLock() {
		c.store.mu.Unlock()
	} else if c.lockedCalls.Add(1) == 3 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestChineseAlbumCancellationDuringSourceHash(t *testing.T) {
	s, _, _, _ := albumConversionFixture(t)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &cancelDuringAlbumHash{Context: base, store: s, cancel: cancel}
	err := s.PreviewChineseAlbumConversion(ctx, 1, "Chinese booklet", true)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during source hash: %v", err)
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p != nil {
		t.Fatalf("cancelled preview remained: %+v, %v", p, err)
	}
}

func TestInvalidOrdinaryCorrectionRetiresOnlyConversion(t *testing.T) {
	for _, kind := range []string{"conversion", "pending", "ordinary"} {
		t.Run(kind, func(t *testing.T) {
			s, _, _, _ := albumConversionFixture(t)
			p := syntheticAlbumPreview(t, s)
			if kind != "conversion" {
				p.Conversion = nil
				p.Pending = kind == "pending"
				body, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(body), p.Number); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.PreviewCorrection(1, map[string][]string{"ALBUM": {""}, "ALBUMARTIST": {"Artist"}}); err == nil {
				t.Fatal("invalid correction accepted")
			}
			got, err := latestPreview(s.db, 1)
			if err != nil {
				t.Fatal(err)
			}
			if (got != nil) != (kind == "ordinary") {
				t.Fatalf("wrong preview retained: %+v", got)
			}
		})
	}
}

func TestChineseAlbumSharedSnapshotAndRollback(t *testing.T) {
	s, _, first, _ := albumConversionFixture(t)
	if _, err := s.db.Exec("DELETE FROM jobs"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(10000); id < 11000; id++ {
		j := first
		j.ID, j.Revision, j.Source = id, 1, fmt.Sprintf("member-%d.flac", id)
		j.State, j.Owned, j.PublishedStem = "failed", nil, ""
		m := *j.Approved
		m.Tags = cloneTags(m.Tags)
		m.Tags["TRACKNUMBER"] = []string{fmt.Sprint(id - 9999)}
		j.Approved = &m
		j.SourceHash, j.ApprovedSourceHash = digestText("source"), digestText("source")
		if err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("source"), 0600); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO jobs(id, source, body) VALUES(?,?,?)", id, j.Source, string(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	p := syntheticAlbumPreview(t, s)
	if _, err = s.db.Exec(`CREATE TRIGGER fail_album_job BEFORE UPDATE ON jobs WHEN NEW.id=10001 BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err == nil {
		t.Fatal("transaction failure accepted")
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM chinese_album_snapshots").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed transaction retained snapshot: %d %v", count, err)
	}
	unchanged, err := s.Get(10999)
	if err != nil || unchanged.Approved.Value("ALBUM") != "繁體中文" || len(unchanged.ChineseAlbumHistory) != 0 {
		t.Fatalf("failed transaction changed a member: %+v %v", unchanged.ChineseAlbumHistory, err)
	}
	if current, err := latestPreview(s.db, 1); err != nil || current == nil || current.Number != p.Number {
		t.Fatalf("failed transaction lost preview: %+v %v", current, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_album_job"); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err != nil {
		t.Fatal(err)
	}
	var total int
	if err = s.db.QueryRow("SELECT count(*), sum(length(json_extract(body, '$.ChineseAlbumHistory'))) FROM jobs").Scan(&count, &total); err != nil {
		t.Fatal(err)
	}
	if count != 1000 || total >= MaxInitialRecordBytes {
		t.Fatalf("unbounded history: %d jobs, %d bytes", count, total)
	}
	t.Logf("%d job histories occupy %d bytes", count, total)
	if err = s.db.QueryRow("SELECT count(*) FROM chinese_album_snapshots").Scan(&count); err != nil || count != 1 {
		t.Fatalf("snapshot count: %d %v", count, err)
	}
	base := filepath.Dir(s.InputPath)
	s.Close()
	s, err = Open(filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j, err := s.Get(10500)
	if err != nil || len(j.ChineseAlbumHistory) != 1 || !reflect.DeepEqual(j.ChineseAlbumHistory[0].Preview, p.Conversion) {
		t.Fatalf("history did not resolve: %v", err)
	}
}

func TestInvalidOrdinaryCorrectionSupersedesInFlightConversion(t *testing.T) {
	s, _, _, _ := albumConversionFixture(t)
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	result := make(chan error, 1)
	go func() { result <- s.PreviewChineseAlbumConversion(ctx, 1, "Chinese booklet", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		close(ctx.release)
		t.Fatal("conversion did not start")
	}
	err := s.PreviewCorrection(1, map[string][]string{"ALBUM": {""}, "ALBUMARTIST": {"Artist"}})
	close(ctx.release)
	if err == nil {
		t.Fatal("invalid correction accepted")
	}
	select {
	case err = <-result:
		if err == nil {
			t.Fatal("superseded conversion completed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("conversion did not finish")
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p != nil {
		t.Fatalf("preview remained: %+v %v", p, err)
	}
}

func TestChineseAlbumInvalidSharedValueRetiresPreview(t *testing.T) {
	for _, values := range [][]string{nil, {"one", "two"}} {
		t.Run(fmt.Sprint(values), func(t *testing.T) {
			s, _, first, second := albumConversionFixture(t)
			p := syntheticAlbumPreview(t, s)
			for _, j := range []*Job{&first, &second} {
				j.Approved.Tags = cloneTags(j.Approved.Tags)
				j.Approved.Tags["ALBUM"] = values
				if err := s.save(j); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Chinese booklet", true); err == nil {
				t.Fatal("invalid shared album accepted")
			}
			if got, err := latestPreview(s.db, 1); err != nil || got != nil {
				t.Fatalf("previous preview retained: %+v, %v", got, err)
			}
			if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err == nil {
				t.Fatal("retired preview accepted")
			}
		})
	}
}

func TestChineseAlbumHistoryRejectsInvalidSnapshots(t *testing.T) {
	for _, kind := range []string{"null", "empty", "malformed", "missing", "evidence", "member", "binding", "converter", "oversized", "invalid-utf8"} {
		t.Run(kind, func(t *testing.T) {
			s, _, first, _ := albumConversionFixture(t)
			p := syntheticAlbumPreview(t, s)
			if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err != nil {
				t.Fatal(err)
			}
			var body string
			switch kind {
			case "null":
				body = "null"
			case "empty":
				body = "{}"
			case "malformed":
				body = "{"
			case "evidence":
				p.Conversion.LanguageEvidence = ""
			case "member":
				p.Conversion.Members = map[int64]int{first.ID: first.Revision + 100}
			case "binding":
				p.Conversion.Members = map[int64]int{first.ID + 10000: first.Revision}
			case "converter":
				p.Conversion.ExecutableSHA256 = ""
			case "oversized":
				body = strings.Repeat("x", MaxInitialRecordBytes+1)
			case "invalid-utf8":
				b, err := json.Marshal(p.Conversion)
				if err != nil {
					t.Fatal(err)
				}
				body = strings.Replace(string(b), "繁體中文", string([]byte{0xff}), 1)
			}
			if kind == "evidence" || kind == "member" || kind == "binding" || kind == "converter" {
				b, err := json.Marshal(p.Conversion)
				if err != nil {
					t.Fatal(err)
				}
				body = string(b)
			}
			if kind == "missing" {
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body, '$.ChineseAlbumHistory[0].Snapshot', ?) WHERE id=?", p.Number+10000, first.ID); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.db.Exec("UPDATE chinese_album_snapshots SET body=? WHERE id=?", body, p.Number); err != nil {
				t.Fatal(err)
			}
			var before string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", first.ID).Scan(&before); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(first.ID); err == nil || !strings.Contains(err.Error(), "album conversion history snapshot") {
				t.Fatalf("invalid snapshot accepted or unclear error: %v", err)
			}
			var after, stored string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", first.ID).Scan(&after); err != nil || before != after {
				t.Fatalf("job record changed: %v", err)
			}
			if err := s.db.QueryRow("SELECT body FROM chinese_album_snapshots WHERE id=?", p.Number).Scan(&stored); err != nil || (kind != "missing" && stored != body) {
				t.Fatalf("snapshot record changed: %v", err)
			}
		})
	}
}

func TestInvalidAlbumSupersedesInFlightWithoutRemovingNewerPreview(t *testing.T) {
	s, _, first, second := albumConversionFixture(t)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &blockedTitleContext{Context: base, started: make(chan struct{}), release: make(chan struct{})}
	result := make(chan error, 1)
	go func() { result <- s.PreviewChineseAlbumConversion(ctx, 1, "Chinese booklet", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		close(ctx.release)
		t.Fatal("conversion did not start")
	}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	for _, j := range []*Job{&first, &second} {
		j.Approved.Tags = cloneTags(j.Approved.Tags)
		j.Approved.Tags["ALBUM"] = []string{"one", "two"}
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Chinese booklet", true); err == nil {
		t.Fatal("invalid shared album accepted")
	}
	for _, j := range []*Job{&first, &second} {
		j.Approved.Tags["ALBUM"] = []string{"繁體中文"}
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PreviewCorrection(1, map[string][]string{"ALBUM": {"new album"}, "ALBUMARTIST": {"Artist"}}); err != nil {
		t.Fatal(err)
	}
	newer, err := latestPreview(s.db, 1)
	if err != nil || newer == nil {
		t.Fatalf("missing newer preview: %v", err)
	}
	cancel()
	close(ctx.release)
	select {
	case err = <-result:
		if err == nil {
			t.Fatal("superseded conversion completed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("conversion did not finish")
	}
	got, err := latestPreview(s.db, 1)
	if err != nil || got == nil || got.Number != newer.Number {
		t.Fatalf("newer preview lost: %+v, %v", got, err)
	}
}

func TestChineseAlbumLinkRejectsUnresolvableHistory(t *testing.T) {
	for _, side := range []string{"incoming", "target"} {
		for _, kind := range []string{"missing", "corrupt"} {
			t.Run(side+"/"+kind, func(t *testing.T) {
				s, incoming, target, _ := albumConversionFixture(t)
				j := &incoming
				if side == "target" {
					j = &target
				}
				j.ChineseAlbumHistory = []ChineseAlbumDecision{{Snapshot: 999}}
				if err := s.save(j); err != nil {
					t.Fatal(err)
				}
				if kind == "corrupt" {
					if _, err := s.db.Exec("INSERT INTO chinese_album_snapshots(id, body) VALUES(999, 'null')"); err != nil {
						t.Fatal(err)
					}
				}
				preview := syntheticAlbumPreview(t, s)
				beforeIncoming, beforeTarget := jobAt(t, s, incoming.Source), jobAt(t, s, target.Source)
				if err := s.Link(incoming.ID, beforeIncoming.Revision, target.ID, beforeTarget.Revision, "Same recording and edition"); err == nil {
					t.Fatal("link accepted unresolvable history")
				}
				if !reflect.DeepEqual(jobAt(t, s, incoming.Source), beforeIncoming) || !reflect.DeepEqual(jobAt(t, s, target.Source), beforeTarget) {
					t.Fatal("failed link changed a job")
				}
				got, err := latestPreview(s.db, 1)
				if err != nil || !reflect.DeepEqual(got, &preview) {
					t.Fatalf("failed link changed preview: %+v %v", got, err)
				}
			})
		}
	}
}

func TestChineseAlbumApprovalRejectsInvalidSnapshot(t *testing.T) {
	for _, kind := range []string{"executable", "config", "phrase", "character", "library", "marisa", "nonhex", "packages", "version", "timestamp", "evidence", "member"} {
		t.Run(kind, func(t *testing.T) {
			s, _, first, second := albumConversionFixture(t)
			p := syntheticAlbumPreview(t, s)
			switch kind {
			case "executable":
				p.Conversion.ExecutableSHA256 = ""
			case "config":
				p.Conversion.ConfigSHA256 = ""
			case "phrase":
				p.Conversion.PhraseSHA256 = ""
			case "character":
				p.Conversion.CharacterSHA256 = ""
			case "library":
				p.Conversion.LibrarySHA256 = ""
			case "marisa":
				p.Conversion.MarisaSHA256 = ""
			case "nonhex":
				p.Conversion.ExecutableSHA256 = strings.Repeat("z", 64)
			case "packages":
				p.Conversion.PackageVersions = " "
			case "version":
				p.Conversion.ReportedVersion = " "
			case "timestamp":
				p.Conversion.At = time.Time{}
			case "evidence":
				p.Conversion.LanguageEvidence = " "
			case "member":
				p.Conversion.Members = map[int64]int{first.ID: 0}
			}
			body, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(body), p.Number); err != nil {
				t.Fatal(err)
			}
			if err = s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err == nil {
				t.Fatal("invalid snapshot approved")
			}
			for _, before := range []Job{first, second} {
				if got := jobAt(t, s, before.Source); !reflect.DeepEqual(got, before) {
					t.Fatalf("failed approval changed %s", before.Source)
				}
			}
			var saved string
			if err = s.db.QueryRow("SELECT body FROM release_previews WHERE id=?", p.Number).Scan(&saved); err != nil || saved != string(body) {
				t.Fatalf("failed approval changed preview: %v", err)
			}
			var count int
			if err = s.db.QueryRow("SELECT count(*) FROM chinese_album_snapshots").Scan(&count); err != nil || count != 0 {
				t.Fatalf("failed approval saved history: %d %v", count, err)
			}
		})
	}
}

func TestChineseAlbumReservationFailureRetiresPreview(t *testing.T) {
	for _, kind := range []string{"oversized", "insert", "delete"} {
		t.Run(kind, func(t *testing.T) {
			s, _, first, _ := albumConversionFixture(t)
			p := syntheticAlbumPreview(t, s)
			switch kind {
			case "oversized":
				first.Approved.Tags = cloneTags(first.Approved.Tags)
				first.Approved.Tags["ALBUMARTIST"] = []string{strings.Repeat("x", MaxInitialRecordBytes+1)}
				// Simulate a legacy oversized record. Current typed saves reject it.
				body, err := json.Marshal(jobForSave(first))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), first.ID); err != nil {
					t.Fatal(err)
				}
			case "insert":
				if _, err := s.db.Exec(`CREATE TRIGGER fail_album_reservation BEFORE INSERT ON release_previews BEGIN SELECT RAISE(ABORT, 'insert failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "delete":
				if _, err := s.db.Exec(`CREATE TRIGGER fail_album_retirement BEFORE DELETE ON release_previews BEGIN SELECT RAISE(ABORT, 'delete failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Chinese booklet", true)
			if err == nil {
				t.Fatal("reservation unexpectedly succeeded")
			}
			if kind == "oversized" && !strings.Contains(err.Error(), "exceeds its size limit") {
				t.Fatalf("expected size failure: %v", err)
			}
			if kind == "insert" && !strings.Contains(err.Error(), "insert failure") {
				t.Fatalf("expected insertion failure: %v", err)
			}
			if kind == "delete" && !strings.Contains(err.Error(), "may remain active") {
				t.Fatalf("retirement failure not reported: %v", err)
			}
			got, readErr := latestPreview(s.db, 1)
			if readErr != nil || (got != nil) != (kind == "delete") {
				t.Fatalf("wrong preview after failure: %+v %v", got, readErr)
			}
			if kind != "delete" {
				if err := s.ApplyChineseAlbumConversion(1, p.Number, "Booklet credits", true, true); err == nil {
					t.Fatal("retired preview remained actionable")
				}
			}
		})
	}
}

func TestChineseAlbumReservationCleanupFailureReported(t *testing.T) {
	s, _, _, _ := albumConversionFixture(t)
	syntheticAlbumPreview(t, s)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_pending_retirement BEFORE DELETE ON release_previews WHEN OLD.body LIKE '%"Pending":true%' BEGIN SELECT RAISE(ABORT, 'cleanup failure'); END`); err != nil {
		t.Fatal(err)
	}
	err := s.PreviewChineseAlbumConversion(context.Background(), 1, "", false)
	if err == nil || !strings.Contains(err.Error(), "cannot clear conversion request") || !strings.Contains(err.Error(), "cleanup failure") {
		t.Fatalf("cleanup failure not reported: %v", err)
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p == nil || !p.Pending {
		t.Fatalf("expected retained pending reservation: %+v %v", p, err)
	}
}

func TestChineseAlbumFailedReservationSupersedesInFlight(t *testing.T) {
	s, _, _, _ := albumConversionFixture(t)
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewChineseAlbumConversion(ctx, 1, "Chinese booklet", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("conversion did not start")
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_next_reservation BEFORE INSERT ON release_previews BEGIN SELECT RAISE(ABORT, 'insert failure'); END`); err != nil {
		t.Fatal(err)
	}
	err := s.PreviewChineseAlbumConversion(context.Background(), 1, "Chinese booklet", true)
	if err == nil || !strings.Contains(err.Error(), "insert failure") {
		t.Fatalf("replacement did not fail on insertion: %v", err)
	}
	close(ctx.release)
	select {
	case err = <-result:
		if err == nil {
			t.Fatal("superseded conversion completed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("conversion did not finish")
	}
	p, err := latestPreview(s.db, 1)
	if err != nil || p != nil {
		t.Fatalf("superseded reservation remained: %+v %v", p, err)
	}
}

func TestChineseAlbumLegacyStoredHistoryAndEarlierConverter(t *testing.T) {
	s, incoming, first, _ := albumConversionFixture(t)
	p := syntheticAlbumPreview(t, s)
	if err := s.ApplyChineseAlbumConversion(1, p.Number, "Exact booklet credit", true, true); err != nil {
		t.Fatal(err)
	}
	// Write the exact earlier album-only shape to the real snapshot table.
	var stored string
	if err := s.db.QueryRow("SELECT body FROM chinese_album_snapshots WHERE id=?", p.Number).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var old map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stored), &old); err != nil {
		t.Fatal(err)
	}
	delete(old, "Field")
	delete(old, "Index")
	delete(old, "OriginalAlbum")
	old["ConfigSHA256"], _ = json.Marshal(strings.Repeat("b", 64))
	old["PackageVersions"], _ = json.Marshal("earlier valid package versions")
	old["ReportedVersion"], _ = json.Marshal("earlier valid converter")
	body, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE chinese_album_snapshots SET body=? WHERE id=?", string(body), p.Number); err != nil {
		t.Fatal(err)
	}
	first = jobAt(t, s, first.Source)
	first.State = "published"
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	check := func(store *Store, id int64) {
		t.Helper()
		j, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(j.ChineseAlbumHistory) != 1 {
			t.Fatal("missing history")
		}
		h := j.ChineseAlbumHistory[0]
		expected := *p.Conversion
		expected.ConfigSHA256 = strings.Repeat("b", 64)
		expected.PackageVersions = "earlier valid package versions"
		expected.ReportedVersion = "earlier valid converter"
		if !reflect.DeepEqual(h.Preview, &expected) || h.OriginalCreditEvidence != "Exact booklet credit" || h.Source != first.Source || h.SourceHash != first.SourceHash || h.Member != first.ID || h.Revision != p.Seen[first.ID] {
			t.Fatalf("legacy evidence changed: %+v", h)
		}
	}
	check(s, first.ID)
	if err := s.Link(incoming.ID, incoming.Revision, first.ID, first.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	incoming, first = jobAt(t, s, incoming.Source), jobAt(t, s, first.Source)
	check(s, incoming.ID)
	if err := s.CancelLink(incoming.ID, incoming.Revision, first.ID, first.Revision, true); err != nil {
		t.Fatal(err)
	}
	first = jobAt(t, s, first.Source)
	check(s, first.ID)
	base := filepath.Dir(s.InputPath)
	s.Close()
	s, err = Open(filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check(s, first.ID)
	var persisted string
	if err := s.db.QueryRow("SELECT body FROM chinese_album_snapshots WHERE id=?", p.Number).Scan(&persisted); err != nil || persisted != string(body) {
		t.Fatalf("history was rewritten: %v", err)
	}

	// The same legacy shape in a pending preview has no new approval authority.
	legacyPreview := syntheticAlbumPreview(t, s)
	encoded, err := json.Marshal(legacyPreview)
	if err != nil {
		t.Fatal(err)
	}
	var savedPreview map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &savedPreview); err != nil {
		t.Fatal(err)
	}
	var savedConversion map[string]json.RawMessage
	if err := json.Unmarshal(savedPreview["Conversion"], &savedConversion); err != nil {
		t.Fatal(err)
	}
	delete(savedConversion, "Field")
	delete(savedConversion, "Index")
	delete(savedConversion, "OriginalAlbum")
	savedPreview["Conversion"], err = json.Marshal(savedConversion)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(savedPreview)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE release_previews SET body=? WHERE id=?", string(encoded), legacyPreview.Number); err != nil {
		t.Fatal(err)
	}
	page, err := s.Correction(1)
	if err != nil || page.Blocked == nil || page.Blocked.Error() != "this conversion preview uses an earlier or unsupported format; preview it again" {
		t.Fatalf("earlier preview should require a new preview: %+v %v", page.Blocked, err)
	}
	if err := s.ApplyChineseAlbumConversion(1, legacyPreview.Number, "Booklet", true, true); err == nil {
		t.Fatal("legacy preview became approvable")
	}
}
