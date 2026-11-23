package web

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFirstGenreProtectedReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	p := f.request("GET", "/review/genre?id=1", "", "")
	if p.Code != 200 {
		t.Fatal(p.Code, p.Body.String())
	}
	main := f.form(t)
	v := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "source": {f.job.SourceHash}, "action": {"save"}, "genre": {"Alternative"}, "rationale": {"Independent <listening>"}}
	before := f.job
	for _, consent := range [][]string{nil, {"yes", "yes"}} {
		v["accept"] = consent
		w := f.request("POST", "/review/genre", v.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Independent &lt;listening&gt;") {
			t.Fatal("consent refusal lost pending values", w.Code)
		}
		got, err := f.store.Get(1)
		if err != nil || !reflect.DeepEqual(before, got) {
			t.Fatal("refusal changed state", err)
		}
	}
	v.Set("accept", "yes")
	v.Set("rationale", "Independent\x00evidence")
	w := f.request("POST", "/review/genre", v.Encode(), "")
	if w.Code != 400 {
		t.Fatal("null character in genre evidence was accepted", w.Code)
	}
	got, err := f.store.Get(1)
	if err != nil || !reflect.DeepEqual(before, got) {
		t.Fatal("invalid evidence changed state", err)
	}
	v.Set("rationale", "Independent <listening>")
	w = f.request("POST", "/review/genre", v.Encode(), "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, err = f.store.Get(1)
	if err != nil || got.DraftGenre == nil || got.Approved != nil || got.Pending != nil {
		t.Fatal("genre granted other authority", err)
	}
}

func TestFirstGenreEncodedBoundary(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	main := f.form(t)
	v := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "source": {f.job.SourceHash}, "action": {"save"}, "genre": {strings.Repeat("界", 20000)}, "rationale": {"Independent listening judgement"}, "accept": {"yes"}}
	w := f.request("POST", "/review/genre", v.Encode(), "")
	if w.Code != 303 {
		t.Fatal("valid encoded genre refused", w.Code, w.Body.String())
	}
}

func TestITunesGenreFormRequiresEdition(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	main := f.form(t)
	v := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "action": {"itunes-save"}, "binding": {"forged"}, "order": {strings.Join(f.store.Settings().Priority, "|")}, "rationale": {"Independent descriptive review"}, "accept": {"yes"}}
	before := f.job
	w := f.request("POST", "/review/genre", v.Encode(), "")
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, err := f.store.Get(1)
	if err != nil || !reflect.DeepEqual(got, before) {
		t.Fatal("missing edition changed evidence", err)
	}
}

func TestITunesGenrePageReportsUnreadablePeer(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", 2, "other.flac", "{"); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review/genre?id=1", "", "")
	if w.Code != 500 || !strings.Contains(w.Body.String(), "Cannot check iTunes genre evidence") {
		t.Fatalf("unreadable peer not reported: %d %s", w.Code, w.Body.String())
	}
}

func TestITunesGenrePageReportsSourceChange(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if err := os.WriteFile(filepath.Join(f.store.InputPath, f.job.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review/genre?id=1", "", "")
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Cannot verify the current source") {
		t.Fatalf("source problem hidden: %d %s", w.Code, w.Body.String())
	}
}
