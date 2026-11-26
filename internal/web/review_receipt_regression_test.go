package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/HenryQW/music-flow/internal/flow"
	"modernc.org/sqlite"
)

func TestMalformedLidarrReceiptJobsRetainsHints(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	hint := `{"Revision":1,"ReportedPath":"/reported/one.flac","Prefix":"/reported","Relative":"one.flac","State":"error","Problem":"Held for review"}`
	if _, err := f.db.Exec("INSERT INTO lidarr_receipt(id,body) VALUES(1,'{')"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", "/reported/one.flac", hint); err != nil {
		t.Fatal(err)
	}
	status, err := f.store.LidarrStatus()
	if err != nil || len(status.Hints) != 1 || status.Hints[0].Invalid || status.Hints[0].State != "error" {
		t.Fatalf("held hint was not valid: status=%+v err=%v", status, err)
	}
	w := f.request("GET", "/jobs", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Saved Lidarr receipt is oversized or invalid") || !strings.Contains(w.Body.String(), "/reported/one.flac") || !strings.Contains(w.Body.String(), "Held for review") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var receipt, saved string
	if err := f.db.QueryRow("SELECT body FROM lidarr_receipt WHERE id=1").Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow("SELECT body FROM lidarr_hints LIMIT 1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if receipt != "{" || saved != hint {
		t.Fatal("saved evidence changed")
	}
}

func TestQQMusicHistoryReadRefusalRetainsInputs(t *testing.T) {
	for _, phase := range []string{"before", "middle", "after"} {
		for _, failure := range []string{"oversized", "database"} {
			if phase == "middle" && failure == "oversized" {
				continue
			}
			t.Run(phase+"/"+failure, func(t *testing.T) {
				f := recordingIdentityWebFixtureWithTransport(t, false)
				provider := &qqMusicWebTransport{}
				f.store.QQMusic.Transport = provider
				now := time.Now().UTC()
				hash := strings.Repeat("a", 64)
				preview := flow.ChineseAlbumPreview{Release: 1, Field: "ALBUM", OriginalAlbum: []string{"原版"}, AlbumArtists: []string{"Artist"}, Members: map[int64]int{f.job.ID: 1}, Original: "原版", Converted: "原本", LanguageEvidence: "Chinese", ExecutableSHA256: hash, ConfigSHA256: hash, PhraseSHA256: hash, CharacterSHA256: hash, LibrarySHA256: hash, MarisaSHA256: hash, PackageVersions: "synthetic", ReportedVersion: "synthetic", At: now}
				snapshot, err := json.Marshal(preview)
				if err != nil {
					t.Fatal(err)
				}
				decision, err := json.Marshal([]flow.ChineseAlbumDecision{{Snapshot: 999, Member: f.job.ID, Source: f.job.Source, SourceHash: f.job.SourceHash, Revision: 1, OriginalCreditEvidence: "synthetic", AcceptedAt: now}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.db.Exec("INSERT INTO chinese_album_snapshots(id,body) VALUES(999,?)", string(snapshot)); err != nil {
					t.Fatal(err)
				}
				if _, err = f.db.Exec("UPDATE jobs SET body=json_set(body,'$.ChineseAlbumHistory',json(?)) WHERE id=?", string(decision), f.job.ID); err != nil {
					t.Fatal(err)
				}
				page := f.request("GET", "/review?id=1", "", "")
				if page.Code != http.StatusOK {
					t.Fatalf("initial page: %d %s", page.Code, page.Body.String())
				}
				form := classicalApprovalForm(t, page.Body.String())
				form.Set("qqmusic_search", f.job.SourceHash)
				form.Set("qqmusic_consent", "yes")
				form.Set("note", "Evidence <kept> & safe")
				var beforeBody string
				var beforeHistory int
				if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", f.job.ID).Scan(&beforeBody); err != nil {
					t.Fatal(err)
				}
				if err = f.db.QueryRow("SELECT count(*) FROM history WHERE job=?", f.job.ID).Scan(&beforeHistory); err != nil {
					t.Fatal(err)
				}
				base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(f.store.InputPath), "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				var large, injected bool
				var historyReads int
				privateError := errors.New("private SQL details")
				monitored := sql.OpenDB(qqWebConnector{Connector: base, large: &large, before: func(q string) error {
					if injected || !strings.Contains(q, "FROM chinese_album_snapshots") {
						return nil
					}
					historyReads++
					if (phase == "middle" && historyReads < 2) || (phase == "after" && provider.calls == 0) {
						return nil
					}
					injected = true
					if failure == "database" {
						return privateError
					}
					_, err := f.db.Exec("UPDATE chinese_album_snapshots SET body=? WHERE id=999", strings.Repeat("x", flow.MaxInitialRecordBytes+1))
					return err
				}})
				monitored.SetMaxOpenConns(1)
				slot := reflect.ValueOf(f.store).Elem().FieldByName("db")
				private := reflect.NewAt(slot.Type(), unsafe.Pointer(slot.UnsafeAddr())).Elem()
				original := private.Interface().(*sql.DB)
				private.Set(reflect.ValueOf(monitored))
				t.Cleanup(func() { private.Set(reflect.ValueOf(original)); monitored.Close() })
				w := f.request("POST", "/review/qqmusic", form.Encode(), "")
				body := w.Body.String()
				if !injected || large || w.Code != http.StatusInternalServerError || !strings.Contains(body, "Evidence &lt;kept&gt; &amp; safe") || !strings.Contains(body, "read-only") || strings.Contains(body, "<form") || strings.Contains(body, privateError.Error()) {
					t.Errorf("injected=%v large=%v calls=%d status=%d body=%s", injected, large, provider.calls, w.Code, body)
				}
				for key, values := range form {
					if key == "csrf" {
						continue
					}
					if !strings.Contains(body, "<dt class=\"path\">"+html.EscapeString(key)+"</dt>") {
						t.Errorf("missing input %q", key)
					}
					for _, value := range values {
						if value == "" {
							value = "Empty"
						}
						if !strings.Contains(body, "<dd class=\"value\">"+html.EscapeString(value)+"</dd>") {
							t.Errorf("missing value for %q", key)
						}
					}
				}
				var afterBody string
				var afterHistory int
				if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", f.job.ID).Scan(&afterBody); err != nil {
					t.Fatal(err)
				}
				if err = f.db.QueryRow("SELECT count(*) FROM history WHERE job=?", f.job.ID).Scan(&afterHistory); err != nil {
					t.Fatal(err)
				}
				if phase != "after" && (provider.calls != 0 || beforeBody != afterBody || beforeHistory != afterHistory) {
					t.Fatal("initial failure mutated review")
				}
				if phase == "after" && (provider.calls != 1 || !strings.Contains(afterBody, `"Status":"results"`) || afterHistory <= beforeHistory || !strings.Contains(body, "saved")) {
					t.Errorf("completed search or warning missing: calls=%d history=%d/%d", provider.calls, beforeHistory, afterHistory)
				}
				var saved string
				if err = f.db.QueryRow("SELECT body FROM chinese_album_snapshots WHERE id=999").Scan(&saved); err != nil {
					t.Fatal(err)
				}
				if failure == "oversized" && len(saved) != flow.MaxInitialRecordBytes+1 || failure == "database" && saved != string(snapshot) {
					t.Fatal(fmt.Sprint("snapshot evidence changed for ", failure))
				}
			})
		}
	}
}
