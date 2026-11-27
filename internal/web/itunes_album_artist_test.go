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

func TestITunesAlbumArtistForm(t *testing.T) {
	tmpl, err := template.New("test").ParseFS(assets, "templates/itunes_album_artist.html")
	if err != nil {
		t.Fatal(err)
	}
	p := Page{Job: flow.Job{ID: 1, Revision: 2}, AlbumArtist: "<script>artist</script>", AlbumNote: "<script>evidence</script>"}
	var out bytes.Buffer
	if err = tmpl.ExecuteTemplate(&out, "itunes-album-artist-review", p); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;artist&lt;/script&gt;") {
		t.Fatal("wrapper or evidence was not escaped")
	}
	f := recordingIdentityWebFixture(t)
	main := f.form(t)
	v := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "action": {"save"}, "binding": {"bound"}, "order": {"iTunes|MusicBrainz"}, "note": {strings.Repeat("a", 2000)}, "language_note": {strings.Repeat("b", 2000)}, "applicability_note": {strings.Repeat("c", 2000)}}
	w := f.request("POST", "/review/itunes-album-artist", v.Encode(), "")
	if w.Code != 400 || strings.Contains(w.Body.String(), "Form is too large or invalid.") {
		t.Fatal("valid bounded evidence rejected before review", w.Code)
	}
}
