package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestITunesAlbumEncodedEvidenceBoundary(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	main := f.form(t)
	v := url.Values{
		"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)},
		"action": {"save"}, "binding": {"synthetic"}, "order": {strings.Join(f.store.Settings().Priority, "|")},
		"note": {strings.Repeat("界", 666)}, "language_note": {strings.Repeat("語", 666)},
		"title_consent": {"yes"}, "language_consent": {"yes"},
	}
	w := f.request("POST", "/review/itunes-album", v.Encode(), "")
	if w.Code != 400 || strings.Contains(w.Body.String(), "Form is too large or invalid.") {
		t.Fatal("valid encoded evidence was rejected before review", w.Code, w.Body.String())
	}
}

func TestITunesAlbumReviewRequiresSeparateConsentsAndEscapesEvidence(t *testing.T) {
	tmpl, err := template.New("test").ParseFS(assets, "templates/itunes_album_title.html")
	if err != nil {
		t.Fatal(err)
	}
	p := Page{Job: flow.Job{ID: 1, Revision: 2}, AlbumTitle: "<script>title</script>", AlbumNote: "<script>note</script>"}
	var out bytes.Buffer
	if err = tmpl.ExecuteTemplate(&out, "itunes-album-review", p); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"&lt;script&gt;title&lt;/script&gt;", "&lt;script&gt;note&lt;/script&gt;", `name="title_consent"`, `name="language_consent"`, `name="binding"`, `name="order"`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(out.String(), "<script>") {
		t.Fatal("unescaped evidence")
	}
	if !strings.Contains(out.String(), "I confirm my separate evidence establishes that this release is not mixed-language.") {
		t.Fatal("album title consent does not confirm mixed-language eligibility")
	}
}

func TestFirstChineseITunesAlbumEvidenceDisplay(t *testing.T) {
	details, err := assets.ReadFile("templates/track_correction.html")
	if err != nil {
		t.Fatal(err)
	}
	conversion := strings.SplitN(string(details), `{{define "track-correction"}}`, 2)[0]
	tmpl, err := template.New("test").Funcs(template.FuncMap{"join": strings.Join}).Parse(conversion + `{{define "album-title-evidence"}}{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tmpl.ParseFS(assets, "templates/first_chinese_album_title.html")
	if err != nil {
		t.Fatal(err)
	}
	d := &flow.FirstChineseAlbumTitle{ITunes: &flow.ITunesAlbumReview{Title: "<original>", Provider: "iTunes", Value: "<original>", Order: []string{"iTunes", "MusicBrainz"}, Note: "<evidence>"}, Preview: flow.ChineseTitlePreview{Original: "<original>", Converted: "<converted>", LanguageEvidence: "<language>"}}
	for _, name := range []string{"first-chinese-album-title", "first-album-title-conversion-details"} {
		var out bytes.Buffer
		var data any = d
		if name == "first-chinese-album-title" {
			data = Page{Job: flow.Job{ID: 1, State: "review", FirstChineseAlbumTitlePreview: d}}
		}
		if err := tmpl.ExecuteTemplate(&out, name, data); err != nil {
			t.Fatal(err)
		}
		body := out.String()
		for _, want := range []string{"iTunes", "&lt;original&gt;", "&lt;language&gt;"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %s", name, want)
			}
		}
		if strings.Contains(body, "<original>") {
			t.Fatal("unescaped original")
		}
	}
}
