package web

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReleaseCorrectionHistoryOlderNotesAreAccessible(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec("INSERT INTO job_lifetimes(id,job) VALUES(7,1)"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 70; i++ {
		_, err := f.db.Exec(`INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at)
 VALUES(7,1,'applied',1,3,'["ALBUM"]',?,'2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`, fmt.Sprintf("note %d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	w := f.request("GET", "/history?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "note 70") || strings.Contains(w.Body.String(), ">note 1<") {
		t.Fatal("first page did not show the latest bounded notes")
	}
	link := regexp.MustCompile(`href="([^"]+)"[^>]*>Older notes</a>`).FindStringSubmatch(w.Body.String())
	if len(link) != 2 {
		t.Fatal("older notes have no link")
	}
	path, _, _ := strings.Cut(html.UnescapeString(link[1]), "#")
	w = f.request("GET", path, "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), ">note 1<") || strings.Contains(w.Body.String(), ">note 70<") {
		t.Fatalf("older notes page is incorrect: status=%d link=%q body=%s", w.Code, link[1], w.Body.String())
	}
}

func TestCorrectionHistoryShowsCurrentSourceObservation(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(body,'$.SourceHash','current-hash','$.Correction',json('{"Release":1,"Fields":["ALBUM"],"Note":"credit note","At":"2026-01-02T03:04:05Z"}')) WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','credit note','2026-01-02T03:04:05Z','previous-hash','2026-01-02T03:04:05Z')`); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/history?id=1", "", "")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Current source version:") || !strings.Contains(body, "current-hash") || !strings.Contains(body, "previous-hash") {
		t.Fatalf("history did not show both source observations: status=%d body=%s", w.Code, body)
	}
}

func TestCorrectionHistoryOversizedJobShowsEvents(t *testing.T) {
	for _, scenario := range []string{"body", "source", "held"} {
		t.Run(scenario, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if scenario == "source" {
				if _, err := f.db.Exec("UPDATE jobs SET source=? WHERE id=1", strings.Repeat("s", flow.MaxInitialRecordBytes+1)); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.padding',?) WHERE id=1", strings.Repeat("x", flow.MaxInitialRecordBytes)); err != nil {
					t.Fatal(err)
				}
				if scenario == "held" {
					if _, err := f.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(1,?,?)", strings.Repeat("a", 64), "synthetic hold"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := f.db.Exec("INSERT INTO job_lifetimes(id,job) VALUES(7,1)"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec(`INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','Saved ledger evidence','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec(`INSERT INTO history(job,at,attempt,state,message,profile,source,outputs) VALUES(1,'2026-01-02T03:04:05Z',1,'review','Synthetic history survives',1,'hash','')`); err != nil {
				t.Fatal(err)
			}
			w := f.request("GET", "/history?id=1", "", "")
			body := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(body, "Synthetic history survives") || !strings.Contains(body, "Saved ledger evidence") || !strings.Contains(body, "Job details") || !strings.Contains(body, "current correction") {
				t.Fatalf("bounded history missing: status=%d", w.Code)
			}
			if scenario == "held" && !strings.Contains(strings.ToLower(body), "hold") {
				t.Fatal("hold diagnostic missing")
			}
			f.cookies = nil
			if unauthenticated := f.request("GET", "/history?id=1", "", ""); unauthenticated.Code == http.StatusOK {
				t.Fatal("unauthenticated history was exposed")
			}
		})
	}
}

func TestCorrectionHistoryWarnsAndKeepsValidNotes(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Correction',json(?)) WHERE id=1`, `{"Release":1,"Fields":["ALBUM"],"Note":"`+strings.Repeat("x", 2001)+`","At":"2026-01-02T03:04:05Z"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 65; i++ {
		if _, err := f.db.Exec(`INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','valid ledger note','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`); err != nil {
			t.Fatal(err)
		}
	}
	w := f.request("GET", "/history?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "valid ledger note") || !strings.Contains(w.Body.String(), "Older notes") || !strings.Contains(w.Body.String(), "Current correction cannot be read safely") {
		t.Fatalf("valid notes or warning missing: status=%d", w.Code)
	}
}

func TestCorrectionHistoryDatabaseErrorIsNotPartial(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec("UPDATE jobs SET source=? WHERE id=1", strings.Repeat("s", flow.MaxInitialRecordBytes+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("DROP TABLE edition_capacity_holds"); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/history?id=1", "", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("database failure returned status %d", w.Code)
	}
}

func TestCorrectionHistoryMalformedLedgerShowsEvents(t *testing.T) {
	for _, scenario := range []string{"timestamp", "oversized", "bad release"} {
		t.Run(scenario, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1)`); err != nil {
				t.Fatal(err)
			}
			at, note := "2026-01-02T03:04:05Z", "credit"
			var release any = 1
			if scenario == "timestamp" {
				at = "invalid"
			}
			if scenario == "oversized" {
				note = strings.Repeat("x", 2001)
			}
			if scenario == "bad release" {
				release = "bad"
			}
			if _, err := f.db.Exec(`INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',?,3,'["ALBUM"]',?,?,'hash','2026-01-02T03:04:05Z')`, release, note, at); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec(`INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','readable newer note','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec(`INSERT INTO history(job,at,attempt,state,message,profile,source,outputs) VALUES(1,'2026-01-02T03:04:05Z',1,'review','Synthetic event survives',1,'hash','')`); err != nil {
				t.Fatal(err)
			}
			w := f.request("GET", "/history?id=1", "", "")
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Synthetic event survives") || !strings.Contains(w.Body.String(), "readable newer note") || !strings.Contains(w.Body.String(), "Cannot read release correction notes") {
				t.Fatalf("malformed ledger hid history: status=%d", w.Code)
			}
		})
	}
}

func TestCorrectionHistoryPagesPastDamagedRows(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1)`); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		at := "2026-01-02T03:04:05Z"
		if i == 2 || i == 4 {
			at = "invalid"
		}
		if _, err := f.db.Exec(`INSERT INTO release_correction_notes(id,lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(?,7,1,'applied',1,3,'["ALBUM"]',?,?,'hash','2026-01-02T03:04:05Z')`, i, fmt.Sprintf("evidence %d", i), at); err != nil {
			t.Fatal(err)
		}
	}
	path := "/history?id=1"
	linkPattern := regexp.MustCompile(`href="([^"]+)"[^>]*>Older notes</a>`)
	for _, want := range []string{"evidence 5", "evidence 3", "evidence 1"} {
		w := f.request("GET", path, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) || !strings.Contains(strings.ToLower(w.Body.String()), "unreadable") {
			t.Fatalf("page lost evidence or warning: status=%d path=%s", w.Code, path)
		}
		link := linkPattern.FindStringSubmatch(w.Body.String())
		if want != "evidence 1" {
			if len(link) != 2 {
				t.Fatalf("damaged row blocks older evidence: %s", path)
			}
			path, _, _ = strings.Cut(html.UnescapeString(link[1]), "#")
		}
	}
}

func TestCorrectionHistoryDamagedRowCursorBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name           string
		damaged, older int64
		hasOlder       bool
	}{
		{"maximum", 9223372036854775807, 9223372036854775806, true},
		{"zero", 0, -1, true},
		{"negative", -1, -2, true},
		{"minimum", -9223372036854775808, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1)`); err != nil {
				t.Fatal(err)
			}
			insert := func(id int64, at, note string) {
				t.Helper()
				if _, err := f.db.Exec(`INSERT INTO release_correction_notes(id,lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(?,7,1,'applied',1,3,'["ALBUM"]',?,?,'hash','2026-01-02T03:04:05Z')`, id, note, at); err != nil {
					t.Fatal(err)
				}
			}
			if tc.hasOlder {
				insert(tc.older, "2026-01-02T03:04:05Z", "old boundary evidence")
			}
			insert(tc.damaged, "invalid", "damaged boundary evidence")
			first := f.request("GET", "/history?id=1", "", "")
			link := regexp.MustCompile(`href="([^"]+)"[^>]*>Older notes</a>`).FindStringSubmatch(first.Body.String())
			if first.Code != http.StatusOK || len(link) != 2 {
				t.Fatalf("no boundary link, status=%d", first.Code)
			}
			path, _, _ := strings.Cut(html.UnescapeString(link[1]), "#")
			next := f.request("GET", path, "", "")
			if next.Code != http.StatusOK || !strings.Contains(strings.ToLower(next.Body.String()), "unreadable") || (tc.hasOlder && !strings.Contains(next.Body.String(), "old boundary evidence")) {
				t.Fatalf("boundary continuation failed: %d %s", next.Code, path)
			}
			if tc.hasOlder {
				forged := strings.Replace(path, fmt.Sprintf("damaged=%d", tc.damaged), fmt.Sprintf("damaged=%d", tc.older), 1)
				if w := f.request("GET", forged, "", ""); w.Code == http.StatusOK {
					t.Fatal("valid row forged an unreadable warning")
				}
			}
			if w := f.request("GET", path+"&lifetime=8", "", ""); w.Code != http.StatusBadRequest {
				t.Fatalf("repeated lifetime accepted: %d", w.Code)
			}
			if w := f.request("GET", strings.Replace(path, "lifetime=7", "lifetime=8", 1), "", ""); w.Code == http.StatusOK {
				t.Fatal("wrong lifetime accepted")
			}
			if w := f.request("GET", path+"&damaged=1", "", ""); w.Code != http.StatusBadRequest {
				t.Fatalf("repeated warning accepted: %d", w.Code)
			}
			var at, note string
			if err := f.db.QueryRow("SELECT at,note FROM release_correction_notes WHERE id=?", tc.damaged).Scan(&at, &note); err != nil || at != "invalid" || note != "damaged boundary evidence" {
				t.Fatalf("damaged row changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryWarningPersistsAcrossFullPages(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1)`); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 71; i++ {
		at := "2026-01-02T03:04:05Z"
		if i == 71 {
			at = "invalid"
		}
		if _, err := f.db.Exec(`INSERT INTO release_correction_notes(id,lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(?,7,1,'applied',1,3,'["ALBUM"]',?,?,'hash','2026-01-02T03:04:05Z')`, i, fmt.Sprintf("full page note %d", i), at); err != nil {
			t.Fatal(err)
		}
	}
	path := "/history?id=1"
	linkPattern := regexp.MustCompile(`href="([^"]+)"[^>]*>Older notes</a>`)
	for page := 0; page < 3; page++ {
		w := f.request("GET", path, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Unreadable notes remain stored") {
			t.Fatalf("warning absent on page %d: %d", page, w.Code)
		}
		if page == 2 && !strings.Contains(w.Body.String(), "full page note 1") {
			t.Fatal("oldest note was hidden")
		}
		if page < 2 {
			link := linkPattern.FindStringSubmatch(w.Body.String())
			if len(link) != 2 {
				t.Fatalf("page %d has no continuation", page)
			}
			path, _, _ = strings.Cut(html.UnescapeString(link[1]), "#")
		}
	}
}

func TestCorrectionHistoryUnknownCorrectionWarnsWithLedger(t *testing.T) {
	for _, at := range []string{"2026-01-02T03:04:05Z", "invalid"} {
		t.Run(at, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			current := `{"Release":1,"Fields":["ALBUM"],"Note":"current","At":"` + at + `","Future":"preserve"}`
			if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Correction',json(?)) WHERE id=1`, current); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','saved ledger note','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`); err != nil {
				t.Fatal(err)
			}
			w := f.request("GET", "/history?id=1", "", "")
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "saved ledger note") || !strings.Contains(w.Body.String(), "unknown release correction field") {
				t.Fatalf("missing warning or evidence: status=%d", w.Code)
			}
		})
	}
}
