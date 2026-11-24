package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestAlbumPreviewReadFailureWarnsPriorMayRemain(t *testing.T) {
	d := t.TempDir()
	in := filepath.Join(d, "input")
	if err := os.Mkdir(in, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(filepath.Join(d, "data"), in, filepath.Join(d, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", filepath.Join(d, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO release_previews(id,release,body) VALUES(1,1,'{}'); CREATE TRIGGER refuse_preview_delete BEFORE DELETE ON release_previews BEGIN SELECT RAISE(FAIL,'synthetic retirement failure'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"csrf": {"dummy"}, "release": {"1"}, "evidence": {"one", "two"}, "chinese": {"yes"}}
	r := httptest.NewRequest(http.MethodPost, "/release/convert-album", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	(&Server{store: s}).previewChineseAlbum(w, r, "")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "earlier preview may remain active") {
		t.Fatalf("missing refusal warning: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM release_previews WHERE id=1").Scan(&n); err != nil || n != 1 {
		t.Fatalf("preview must remain for this test: %d %v", n, err)
	}
}

func TestLinkComparisonRejectsMissingTargetAlbumHistory(t *testing.T) {
	d := t.TempDir()
	in := filepath.Join(d, "input")
	if err := os.Mkdir(in, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(filepath.Join(d, "data"), in, filepath.Join(d, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", filepath.Join(d, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, j := range []flow.Job{{ID: 1, Source: "target.flac", ChineseAlbumHistory: []flow.ChineseAlbumDecision{{Snapshot: 1, Member: 1}}}, {ID: 2, Source: "incoming.flac"}} {
		b, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (&Server{store: s}).linkView("", 2, 1); err == nil {
		t.Fatal("link comparison accepted target with missing conversion snapshot")
	}
}
