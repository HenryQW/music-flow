package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// These are synthetic store fixtures, not imported media or provider results.
// Each review still passes the real PrepareInitial source and approval checks.
func initialLibrary(t *testing.T, s *Store, n int) (map[int64]int, []byte, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 192, 192))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Uint32())
	}
	var artwork bytes.Buffer
	if err := jpeg.Encode(&artwork, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatal(err)
	}
	source := bytes.Repeat([]byte("synthetic source bytes only\n"), 40)
	artworkSHA256 := artworkHash(artwork.Bytes())
	seen := map[int64]int{}
	for i := range n {
		path := fmt.Sprintf("track-%04d.flac", i)
		if err := os.WriteFile(filepath.Join(s.InputPath, path), source, 0600); err != nil {
			t.Fatal(err)
		}
		hash, err := rootHash(s.input, path)
		if err != nil {
			t.Fatal(err)
		}
		j := Job{Source: path, SourceHash: hash, State: "review", Proposed: Metadata{Tags: releaseTags("1/1", fmt.Sprintf("%d/%d", i+1, n), path), ArtworkSHA256: artworkSHA256, ArtworkBytes: artwork.Len()}}
		if n == 100 {
			j.Release = &Membership{ID: 1, Note: "Explicit synthetic exact-edition membership", At: time.Unix(1, 0).UTC()}
		}
		j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("Synthetic exact optional evidence <credit>. ", 100)}
		if err = s.save(&j); err != nil {
			t.Fatal(err)
		}
		input := initialInput(j)
		input.Note = strings.Repeat("Synthetic identity evidence. ", 60)
		input.IdentifierNote = "Synthetic optional evidence"
		input.Metadata.Designated = map[string]string{"COMMENT": "uncertain"}
		input.Profile = i % len(Profiles)
		if err = s.PrepareInitial(j.ID, j.Revision, hash, s.Settings().Priority, input, true); err != nil {
			t.Fatal(err)
		}
		seen[j.ID] = j.Revision + 1
	}
	return seen, artwork.Bytes(), source
}

func measureInitial(t *testing.T, name string, action func() error) {
	t.Helper()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	err := action()
	runtime.ReadMemStats(&after)
	t.Logf("%s: elapsed=%s allocated_bytes=%d heap_bytes=%d", name, time.Since(start), after.TotalAlloc-before.TotalAlloc, after.HeapAlloc)
	if status, e := os.ReadFile("/proc/self/status"); e == nil {
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "VmHWM:") {
				t.Log(line)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitialLibraryCapacity(t *testing.T) {
	// Keep heavy records bounded independently of the selected-member limit.
	for _, n := range []int{51, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			start := time.Now()
			seen, artwork, source := initialLibrary(t, s, n)
			var size int64
			if err := s.db.QueryRow("SELECT sum(octet_length(body)) FROM jobs").Scan(&size); err != nil {
				t.Fatal(err)
			}
			t.Logf("prepare: tracks=%d artwork_bytes_each=%d job_bytes=%d elapsed=%s", n, len(artwork), size, time.Since(start))
			var number int64
			measureInitial(t, "preview", func() error {
				var err error
				number, err = s.PreviewInitial(seen)
				return err
			})
			if err := s.db.QueryRow("SELECT octet_length(body) FROM initial_previews").Scan(&size); err != nil {
				t.Fatal(err)
			}
			t.Logf("preview_bytes=%d", size)
			measureInitial(t, "display", func() error {
				p, err := s.Initial()
				if err == nil && (p.Problem != "" || len(p.Preview.Members) != n) {
					return fmt.Errorf("incomplete preview: %s", p.Problem)
				}
				return err
			})
			if n == 100 {
				tooMany := map[int64]int{}
				for id := range MaxInitialTracks + 1 {
					tooMany[int64(id+1)] = 2
				}
				if _, err := s.PreviewInitial(tooMany); err == nil {
					t.Fatal("one-over track capacity accepted")
				}
				// Include unselected data, without exceeding the per-record bound.
				if err := s.db.QueryRow("SELECT sum(octet_length(body)) FROM jobs").Scan(&size); err != nil {
					t.Fatal(err)
				}
				initialFillRaw(t, s, MaxInitialJobBytes-int(size))
				if err := s.CheckInitialCapacity(); err != nil {
					t.Fatal("exact current aggregate bound refused", err)
				}
				if _, err := s.PreviewInitial(seen); !errors.Is(err, ErrInitialCapacity) {
					t.Fatal("projected growth beyond aggregate bound accepted", err)
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=body || ' ' WHERE id=(SELECT max(id) FROM jobs)"); err != nil {
					t.Fatal(err)
				}
				if _, err := s.PreviewInitial(seen); !errors.Is(err, ErrInitialCapacity) {
					t.Fatal("one-over aggregate bound accepted", err)
				}
				if err := s.ApplyInitial(number, true); err == nil {
					t.Fatal("over-budget apply accepted")
				}
				p, err := s.Initial()
				if !errors.Is(err, ErrInitialCapacity) || p.Preview != nil {
					t.Fatal("resource refusal decoded frozen selection", err)
				}
				if _, err := s.db.Exec("DELETE FROM jobs WHERE source LIKE 'unselected-%'"); err != nil {
					t.Fatal(err)
				}
				// The lowest identifier is the last member in the saved order.
				// Display stays immutable even while its source is unavailable.
				path := filepath.Join(s.InputPath, "track-0000.flac")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				p, err = s.Initial()
				if err != nil || p.Problem != "" || p.Preview.Number != number {
					t.Fatal("display read source bytes", err, p.Problem)
				}
				if err = s.ApplyInitial(number, true); err == nil {
					t.Fatal("missing late source accepted")
				}
				if err = os.WriteFile(path, []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, true); err == nil {
					t.Fatal("changed late source accepted")
				}
				if err = os.WriteFile(path, source, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec("CREATE TRIGGER refuse_initial_capacity BEFORE INSERT ON history WHEN NEW.job=1 AND NEW.state='queued' BEGIN SELECT RAISE(ABORT,'late History write'); END"); err != nil {
					t.Fatal(err)
				}
				var history int
				if err = s.db.QueryRow("SELECT count(*) FROM history").Scan(&history); err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, true); err == nil {
					t.Fatal("late transaction failure accepted")
				}
				var changed, after int
				if err = s.db.QueryRow("SELECT count(*) FROM jobs WHERE json_extract(body,'$.State')!='review' OR json_extract(body,'$.Approved') IS NOT NULL OR json_extract(body,'$.Revision')!=2").Scan(&changed); err != nil {
					t.Fatal(err)
				}
				if err = s.db.QueryRow("SELECT count(*) FROM history").Scan(&after); err != nil || changed != 0 || history != after {
					t.Fatal("failed batch changed approvals, revisions or History", err)
				}
				if _, err = s.db.Exec("DROP TRIGGER refuse_initial_capacity"); err != nil {
					t.Fatal(err)
				}
			}
			measureInitial(t, "single consent", func() error { return s.ApplyInitial(number, true) })
			artworkSHA256 := artworkHash(artwork)
			for id := range seen {
				j, err := s.Get(id)
				if err != nil || j.State != "queued" || j.Approved == nil || j.InitialReview != nil || j.Profile != int(id-1)%len(Profiles) || j.ApprovalNote != strings.TrimSpace(strings.Repeat("Synthetic identity evidence. ", 60)) || j.ApprovedSourceHash != j.SourceHash || j.Approved.ArtworkSHA256 != artworkSHA256 || j.Approved.ArtworkBytes != len(artwork) || j.Approved.Designated["COMMENT"] != "uncertain" {
					t.Fatal("approval lost exact review, source, profile or artwork", id, err)
				}
			}
		})
	}
}

func TestInitialPreviewResourceRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(printf('%.*c',?,' '))", MaxInitialPreviewBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.initialPreview(); !errors.Is(err, errInitialPreviewSize) {
		t.Fatal("oversized preview decoded", err)
	}
	if p, err := s.Initial(); !errors.Is(err, errInitialPreviewSize) || p.Preview != nil {
		t.Fatal("oversized preview hid the selection page or refusal", err)
	}
	// A changed library must refuse before even the prior preview size check.
	if _, err := s.db.Exec("INSERT INTO jobs(source,body) VALUES('oversized',printf('%.*c',?,' '))", MaxInitialRecordBytes+1); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Initial(); !errors.Is(err, ErrInitialCapacity) || p.Preview != nil {
		t.Fatal("read decoded preview before current admission", err)
	}
	if err := s.ApplyInitial(1, true); err != ErrInitialCapacity {
		t.Fatal("apply read preview before current admission", err)
	}
	var size int
	if err := s.db.QueryRow("SELECT length(body) FROM initial_previews").Scan(&size); err != nil || size != MaxInitialPreviewBytes+1 {
		t.Fatal("refusal changed durable preview", err)
	}
}

func TestInitialPriorMemberCountRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	// A typed decode would return a type error, not the capacity refusal.
	poison := `{"Before":{"ID":"not-an-integer"}}`
	tooMany := `[` + poison + strings.Repeat(`,{}`, MaxInitialTracks) + `]`
	bodies := []string{
		`{"Members":` + tooMany + `}`,
		`{"Members":[` + poison + `],"members":[]}`,
		`{"Members":null,"members":[` + poison + `]}`,
		`{"Members":[` + poison + `],"members":null}`,
	}
	for _, key := range []string{"Members", "members", "MEMBERS", "mEmBeRs", "Memberſ", `Member\u017f`, `\u004dembers`} {
		bodies = append(bodies,
			`{"Members":[{}],"`+key+`":`+tooMany+`}`,
			`{"`+key+`":`+tooMany+`,"Members":[{}]}`,
			`{"Members":[`+poison+`],"`+key+`":[{}]}`)
	}
	for _, body := range bodies {
		if _, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(?)", body); err != nil {
			t.Fatal(err)
		}
		if _, err := s.initialPreview(); !errors.Is(err, errInitialPreviewSize) {
			t.Fatal("invalid saved member count accepted", err)
		}
	}
}

func TestInitialPreviewMemberAdmission(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for _, body := range []string{
		`{"Members":[{}],"Other":{"Members":[]}}`,
		`{"Members":[{}],"Members\u0000":[{},{}]}`,
		`{"Member\u017f":[{}]}`,
	} {
		if _, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(?)", body); err != nil {
			t.Fatal(err)
		}
		if p, err := s.initialPreview(); err != nil || len(p.Members) != 1 {
			t.Fatal("valid member key or unknown data changed admission", err)
		}
	}
	for _, body := range []string{`{"Members":[{}`, `{"Members":[{"Before":{"ID":"not-an-integer"}}]}`} {
		if _, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(?)", body); err != nil {
			t.Fatal(err)
		}
		_, err := s.initialPreview()
		var typed *json.UnmarshalTypeError
		if err == nil || (!strings.Contains(err.Error(), "malformed JSON") && !errors.As(err, &typed)) {
			t.Fatal("lost malformed-input error", err)
		}
	}
}

func TestInitialPreviewLargeDuplicateMembers(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	prefix, suffix := `{"Members":[{"Before":{"ID":"not-an-integer"}}],"Member\u017f":[`, `{}]}`
	n := (MaxInitialPreviewBytes - len(prefix) - len(suffix)) / 3
	body := prefix + strings.Repeat(`{},`, n) + suffix
	if _, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(?)", body); err != nil {
		t.Fatal(err)
	}
	t.Logf("synthetic preview: bytes=%d members_in_duplicate=%d", len(body), n+1)
	measureInitial(t, "reject duplicate before typed decode", func() error {
		if p, err := s.initialPreview(); !errors.Is(err, errInitialPreviewSize) || p != nil {
			return fmt.Errorf("large duplicate was decoded: %v", err)
		}
		return nil
	})
	var retained string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&retained); err != nil || retained != body {
		t.Fatal("refusal changed saved preview", err)
	}
}

func TestInitialEncodingBudget(t *testing.T) {
	b := &initialJSON{*bytes.NewBuffer(make([]byte, 0, MaxInitialPreviewBytes))}
	if _, err := b.Write(make([]byte, MaxInitialPreviewBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("x")); !errors.Is(err, errInitialPreviewSize) || b.Len() != MaxInitialPreviewBytes || b.Cap() != MaxInitialPreviewBytes {
		t.Fatal("encoding grew beyond its admitted buffer", err)
	}
}

func TestInitialPreparationReadAdmission(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j, release := releaseReview(t, s)
	before, err := s.InitialJob(j.ID)
	if err != nil || !reflect.DeepEqual(before, j) {
		t.Fatal("admitted preparation input changed", err)
	}
	view, err := s.InitialReviewView(j.ID, j.Revision, j.SourceHash)
	if err == nil && view.Job.reviewObservation == nil {
		t.Fatal("admitted review lost its bound row observation")
	}
	view.Job.reviewObservation = nil
	if err != nil || !view.Current || !reflect.DeepEqual(view.Job, j) || !reflect.DeepEqual(view.ReleaseValues, release) {
		t.Fatal("admitted review lost source or approved release authority", err)
	}
	if view, err := s.InitialReviewView(j.ID, j.Revision-1, j.SourceHash); err != nil || view.Current {
		t.Fatal("stale input can edit the current snapshot", err)
	}
	// Growth after route admission must be checked again under each read's
	// lock. Invalid oversized data makes an unintended release-list decode fail.
	if err := s.CheckInitialCapacity(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO jobs(source,body) VALUES('growth',printf('%.*c',?,'!'))", MaxInitialRecordBytes+1); err != nil {
		t.Fatal(err)
	}
	if got, err := s.InitialJob(j.ID); err != ErrInitialCapacity || got.ID != 0 {
		t.Fatal("preparation input bypassed current admission", err)
	}
	if got, err := s.InitialReviewView(j.ID, j.Revision, j.SourceHash); err != ErrInitialCapacity || got.Job.ID != 0 || got.ReleaseValues.Token != "" {
		t.Fatal("preparation response loaded over-capacity job or release data", err)
	}
	// Ordinary reads remain outside initial-library admission.
	if got, err := s.Get(j.ID); err != nil || got.ID != j.ID {
		t.Fatal("initial admission restricted ordinary review", err)
	}
}

func TestInitialRecordCountAdmission(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<?) INSERT INTO jobs(source,body) SELECT 'synthetic-'||x, '{}' FROM n", MaxInitialJobs); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckInitialCapacity(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO jobs(source,body) VALUES('one-over','not decoded')"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckInitialCapacity(); err != ErrInitialCapacity {
		t.Fatal("record count did not refuse before decode", err)
	}
}
