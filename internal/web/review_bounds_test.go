package web

import (
	"database/sql"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/HenryQW/music-flow/internal/flow"
	"modernc.org/sqlite"
)

func TestQQMusicResponseInputRechecksAreBounded(t *testing.T) {
	for _, kind := range []string{"identity", "relationship"} {
		t.Run(kind, func(t *testing.T) {
			f := recordingIdentityWebFixtureWithTransport(t, false)
			html := f.request("GET", "/review?id=1", "", "").Body.String()
			form := classicalApprovalForm(t, html)
			form.Set("qqmusic_search", f.job.SourceHash)
			form.Set("recording_identity_note", "keep identity text")
			form.Set("identifier_note", "keep identifier text")
			req := httptest.NewRequest("POST", "/review/qqmusic", nil)
			req.PostForm = form
			base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(f.store.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			var changed, large bool
			before := func(q string) error {
				if changed || !strings.Contains(q, "FROM jobs") {
					return nil
				}
				_, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", flow.MaxInitialRecordBytes+1), f.job.ID)
				changed = err == nil
				return err
			}
			slot := reflect.ValueOf(f.store).Elem().FieldByName("db")
			private := reflect.NewAt(slot.Type(), unsafe.Pointer(slot.UnsafeAddr())).Elem()
			original := private.Interface().(*sql.DB)
			monitored := sql.OpenDB(qqWebConnector{Connector: base, before: before, large: &large})
			monitored.SetMaxOpenConns(1)
			private.Set(reflect.ValueOf(monitored))
			t.Cleanup(func() { private.Set(reflect.ValueOf(original)); monitored.Close() })
			server := &Server{store: f.store}
			p := Page{Job: f.job}
			if kind == "identity" {
				server.recordingIdentityInputs(req, f.job, &p, f.job.Revision)
			} else {
				server.relationshipInputs(req, f.job, &p, f.job.Revision, false)
			}
			key, value := "recording_identity_note", "keep identity text"
			if kind == "relationship" {
				key, value = "identifier_note", "keep identifier text"
			}
			if !changed || large || len(p.RelationshipInputs[key]) != 1 || p.RelationshipInputs[key][0] != value {
				t.Fatalf("changed=%v transferred=%v retained=%q", changed, large, p.RelationshipInputs[key])
			}
		})
	}
}
