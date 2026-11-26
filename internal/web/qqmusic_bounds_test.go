package web

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/HenryQW/music-flow/internal/flow"
	"modernc.org/sqlite"
)

// This monitor uses the same SQLite driver interfaces as the flow bounds tests.
type qqWebSQLiteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.Execer
	driver.ExecerContext
	driver.Queryer
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}
type qqWebConnector struct {
	driver.Connector
	before func(string) error
	large  *bool
}

func (c qqWebConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(qqWebSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &qqWebConn{qqWebSQLiteConn: base, before: c.before, large: c.large}, nil
}

type qqWebConn struct {
	qqWebSQLiteConn
	before func(string) error
	large  *bool
}

func (c *qqWebConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.before(q); err != nil {
		return nil, err
	}
	rows, err := c.qqWebSQLiteConn.QueryContext(ctx, q, args)
	if err != nil {
		return nil, err
	}
	return &qqWebRows{Rows: rows, large: c.large}, nil
}

type qqWebRows struct {
	driver.Rows
	large *bool
}

func (r *qqWebRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if err != nil {
		return err
	}
	for _, v := range dest {
		switch v := v.(type) {
		case string:
			if len(v) > flow.MaxInitialRecordBytes {
				*r.large = true
			}
		case []byte:
			if len(v) > flow.MaxInitialRecordBytes {
				*r.large = true
			}
		}
	}
	return nil
}

func TestQQMusicWebConcurrentOversizedReview(t *testing.T) {
	for _, phase := range []string{"before", "after"} {
		for _, field := range []string{"source", "body"} {
			t.Run(phase+"/"+field, func(t *testing.T) {
				f := recordingIdentityWebFixtureWithTransport(t, false)
				provider := &qqMusicWebTransport{}
				f.store.QQMusic.Transport = provider
				page := f.request("GET", "/review?id=1", "", "").Body.String()
				form := classicalApprovalForm(t, page)
				form.Set("qqmusic_search", f.job.SourceHash)
				form.Set("qqmusic_consent", "yes")
				form.Set("note", "Submitted evidence remains visible")
				if phase == "after" {
					// SearchQQMusic refuses this stale revision before provider dispatch.
					form.Set("revision", "99999")
				}
				var evidence, hash string
				var history int
				if err := f.db.QueryRow("SELECT json_extract(body,'$.RecordingSearch'),json_extract(body,'$.SourceHash') FROM jobs WHERE id=?", f.job.ID).Scan(&evidence, &hash); err != nil {
					t.Fatal(err)
				}
				if err := f.db.QueryRow("SELECT count(*) FROM history WHERE job=?", f.job.ID).Scan(&history); err != nil {
					t.Fatal(err)
				}
				base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(f.store.InputPath), "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				var large, changed bool
				hits := 0
				before := func(q string) error {
					if changed || !(strings.Contains(q, "FROM edition_capacity_holds h JOIN jobs") || strings.Contains(q, "SELECT octet_length(source)")) {
						return nil
					}
					hits++
					target := 1
					if phase == "after" {
						// Initial page, decisions and search admission precede the final page read.
						target = 4
					}
					if hits < target {
						return nil
					}
					oversized := strings.Repeat("x", flow.MaxInitialRecordBytes+1)
					var err error
					if field == "source" {
						_, err = f.db.Exec("UPDATE jobs SET source=? WHERE id=?", oversized, f.job.ID)
					} else {
						_, err = f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", oversized, f.job.ID)
					}
					if err == nil {
						changed = true
					}
					return err
				}
				// Replace only this test store's private connection so the existing driver-monitor pattern observes the real route.
				slot := reflect.ValueOf(f.store).Elem().FieldByName("db")
				private := reflect.NewAt(slot.Type(), unsafe.Pointer(slot.UnsafeAddr())).Elem()
				original := private.Interface().(*sql.DB)
				monitored := sql.OpenDB(qqWebConnector{Connector: base, before: before, large: &large})
				monitored.SetMaxOpenConns(1)
				private.Set(reflect.ValueOf(monitored))
				t.Cleanup(func() { private.Set(reflect.ValueOf(original)); monitored.Close() })
				w := f.request("POST", "/review/qqmusic", form.Encode(), "")
				if !changed || large || provider.calls != 0 || w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "safe QQ Music") || !strings.Contains(w.Body.String(), "Submitted evidence remains visible") || !strings.Contains(w.Body.String(), "read-only") {
					t.Fatalf("changed=%v transferred=%v requests=%d status=%d explicit=%v", changed, large, provider.calls, w.Code, strings.Contains(w.Body.String(), "safe QQ Music"))
				}
				var afterEvidence, afterHash string
				var afterHistory int
				if err := f.db.QueryRow("SELECT json_extract(body,'$.RecordingSearch'),json_extract(body,'$.SourceHash') FROM jobs WHERE id=?", f.job.ID).Scan(&afterEvidence, &afterHash); err != nil {
					t.Fatal(err)
				}
				if err := f.db.QueryRow("SELECT count(*) FROM history WHERE job=?", f.job.ID).Scan(&afterHistory); err != nil {
					t.Fatal(err)
				}
				if evidence != afterEvidence || hash != afterHash || history != afterHistory {
					t.Fatal("request changed saved evidence, source hash, or history")
				}
			})
		}
	}
}

type qqWebCancelTransport struct {
	cancel context.CancelFunc
	calls  int
}

func (p *qqWebCancelTransport) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls++
	p.cancel()
	return nil, context.Canceled
}

func TestQQMusicWebCanceledDispatchShowsRecovery(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	form := classicalApprovalForm(t, page)
	form.Set("qqmusic_search", f.job.SourceHash)
	form.Set("qqmusic_consent", "yes")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider := &qqWebCancelTransport{cancel: cancel}
	f.store.QQMusic.Transport = provider
	r := httptest.NewRequest("POST", "/review/qqmusic", strings.NewReader(form.Encode())).WithContext(ctx)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range f.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if provider.calls != 1 || w.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(w.Body.String()), "context canceled") || !strings.Contains(w.Body.String(), "manual recovery is required") {
		t.Fatalf("calls=%d status=%d missing cancellation or recovery", provider.calls, w.Code)
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.QQMusicSearch == nil || !strings.Contains(j.QQMusicSearch.Failure, "manual recovery is required") {
		t.Fatalf("saved failure missing: %v", err)
	}
}

type qqWebFailTransport struct {
	calls  int
	cancel context.CancelFunc
}

func (p *qqWebFailTransport) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls++
	if p.cancel != nil {
		p.cancel()
		return nil, context.Canceled
	}
	return nil, errors.New("synthetic transport failure")
}

func TestQQMusicWebConcurrentEditKeepsRecovery(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		t.Run(fmt.Sprint("oversized=", oversized), func(t *testing.T) {
			f := recordingIdentityWebFixtureWithTransport(t, false)
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			form := classicalApprovalForm(t, page)
			form.Set("qqmusic_search", f.job.SourceHash)
			form.Set("qqmusic_consent", "yes")
			form.Set("note", "Evidence retained during recovery")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			provider := &qqWebFailTransport{cancel: cancel}
			f.store.QQMusic.Transport = provider
			base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(f.store.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			var changed, large bool
			var editorBody string
			var editorHistory int
			monitored := sql.OpenDB(qqWebConnector{Connector: base, large: &large, before: func(q string) error {
				if provider.calls == 0 || changed {
					return nil
				}
				message := "concurrent edit"
				if oversized {
					message = strings.Repeat("x", flow.MaxInitialRecordBytes+1)
				}
				if _, e := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", message, f.job.ID); e != nil {
					return e
				}
				if e := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", f.job.ID).Scan(&editorBody); e != nil {
					return e
				}
				if e := f.db.QueryRow("SELECT count(*) FROM history WHERE job=?", f.job.ID).Scan(&editorHistory); e != nil {
					return e
				}
				changed = true
				return nil
			}})
			monitored.SetMaxOpenConns(1)
			slot := reflect.ValueOf(f.store).Elem().FieldByName("db")
			private := reflect.NewAt(slot.Type(), unsafe.Pointer(slot.UnsafeAddr())).Elem()
			original := private.Interface().(*sql.DB)
			private.Set(reflect.ValueOf(monitored))
			t.Cleanup(func() { private.Set(reflect.ValueOf(original)); monitored.Close() })
			r := httptest.NewRequest("POST", "/review/qqmusic", strings.NewReader(form.Encode())).WithContext(ctx)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for _, cookie := range f.cookies {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, r)
			if !changed || provider.calls != 1 || large || w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "manual recovery") || !strings.Contains(strings.ToLower(w.Body.String()), "cancel") {
				t.Fatalf("changed=%v calls=%d large=%v status=%d recovery=%v canceled=%v", changed, provider.calls, large, w.Code, strings.Contains(w.Body.String(), "manual recovery"), strings.Contains(strings.ToLower(w.Body.String()), "cancel"))
			}
			if oversized && (!strings.Contains(w.Body.String(), "Evidence retained during recovery") || !strings.Contains(w.Body.String(), "read-only")) {
				t.Fatal("recovery refusal lost submitted text")
			}
			var body string
			var history int
			if e := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", f.job.ID).Scan(&body); e != nil {
				t.Fatal(e)
			}
			if e := f.db.QueryRow("SELECT count(*) FROM history WHERE job=?", f.job.ID).Scan(&history); e != nil {
				t.Fatal(e)
			}
			if body != editorBody || history != editorHistory {
				t.Fatal("concurrent body or history changed")
			}
		})
	}
}

func TestQQMusicWebSavedFailureSurvivesFinalRead(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		for _, failRead := range []bool{false, true} {
			t.Run(fmt.Sprintf("canceled=%v/readError=%v", canceled, failRead), func(t *testing.T) {
				f := recordingIdentityWebFixtureWithTransport(t, false)
				page := f.request("GET", "/review?id=1", "", "").Body.String()
				form := classicalApprovalForm(t, page)
				form.Set("qqmusic_search", f.job.SourceHash)
				form.Set("qqmusic_consent", "yes")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				provider := &qqWebFailTransport{}
				if canceled {
					provider.cancel = cancel
				}
				f.store.QQMusic.Transport = provider
				base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(f.store.InputPath), "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				var large, injected bool
				failure := errors.New("private synthetic SQL details")
				monitored := sql.OpenDB(qqWebConnector{Connector: base, large: &large, before: func(string) error {
					if !failRead || provider.calls == 0 || injected {
						return nil
					}
					var status sql.NullString
					e := f.db.QueryRow("SELECT json_extract(body,'$.QQMusicSearch.Status') FROM jobs WHERE id=?", f.job.ID).Scan(&status)
					if e != nil {
						return e
					}
					if status.String == "failed" {
						injected = true
						return failure
					}
					return nil
				}})
				monitored.SetMaxOpenConns(1)
				slot := reflect.ValueOf(f.store).Elem().FieldByName("db")
				private := reflect.NewAt(slot.Type(), unsafe.Pointer(slot.UnsafeAddr())).Elem()
				original := private.Interface().(*sql.DB)
				private.Set(reflect.ValueOf(monitored))
				t.Cleanup(func() { private.Set(reflect.ValueOf(original)); monitored.Close() })
				r := httptest.NewRequest("POST", "/review/qqmusic", strings.NewReader(form.Encode())).WithContext(ctx)
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				for _, cookie := range f.cookies {
					r.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				f.handler.ServeHTTP(w, r)
				wantStatus := http.StatusBadRequest
				if failRead {
					wantStatus = http.StatusInternalServerError
				}
				if provider.calls != 1 || injected != failRead || large || w.Code != wantStatus || !strings.Contains(w.Body.String(), "manual recovery") || strings.Contains(w.Body.String(), failure.Error()) || (canceled && !strings.Contains(strings.ToLower(w.Body.String()), "cancel")) {
					t.Fatalf("calls=%d injected=%v large=%v status=%d recovery=%v leaked=%v", provider.calls, injected, large, w.Code, strings.Contains(w.Body.String(), "manual recovery"), strings.Contains(w.Body.String(), failure.Error()))
				}
				var status, message string
				if err := f.db.QueryRow("SELECT json_extract(body,'$.QQMusicSearch.Status'),json_extract(body,'$.QQMusicSearch.Failure') FROM jobs WHERE id=?", f.job.ID).Scan(&status, &message); err != nil || status != "failed" || !strings.Contains(message, "manual recovery") {
					t.Fatalf("saved status=%q failure=%q err=%v", status, message, err)
				}
			})
		}
	}
}
