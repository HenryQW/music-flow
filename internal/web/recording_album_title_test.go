package web

import (
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestRecordingAlbumTitleForm(t *testing.T) {
	f := conditionalTitleWeb(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Conditional original album title: UNAPPROVED") || regexp.MustCompile(`id="recording-album-(title|nonmixed)-accept"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("missing separate unchecked controls")
	}
	v := classicalApprovalForm(t, page)
	v.Set("recording_album_title_save", f.job.RecordingAlbumTitleToken())
	v.Set("recording_album_title_note", "Booklet <title> evidence")
	v.Set("recording_album_language_note", "Full <language> inventory")
	v.Set("recording_album_title_accept", "yes")
	v.Set("recording_album_nonmixed_accept", "yes")
	before := f.job
	for _, key := range []string{"recording_album_title_accept", "recording_album_nonmixed_accept", "recording_album_title_note", "recording_album_language_note"} {
		bad, _ := url.ParseQuery(v.Encode())
		bad.Del(key)
		w := f.request("POST", "/review/recordings/album-title", bad.Encode(), "")
		if w.Code != 400 {
			t.Fatal("missing evidence or consent accepted", key, w.Code)
		}
		j, _ := f.store.Get(1)
		if !reflect.DeepEqual(before, j) || f.provider.calls != 0 {
			t.Fatal("refusal changed state")
		}
	}
	bad, _ := url.ParseQuery(v.Encode())
	bad.Add("recording_album_nonmixed_accept", "yes")
	if w := f.request("POST", "/review/recordings/album-title", bad.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Booklet &lt;title&gt; evidence") {
		t.Fatal("repeated consent or escaped pending text", w.Code)
	}
	if w := f.request("POST", "/review/recordings/album-title", v.Encode(), ""); w.Code != 200 {
		t.Fatal("save", w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	choice := j.RecordingAlbumTitleChoice()
	if choice == nil || j.Approved != nil || f.provider.calls != 0 {
		t.Fatal("save granted processing or called provider")
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if !regexp.MustCompile(`(?s)id="origin-ALBUM"[^>]*>\s*<span[^>]*>MusicBrainz — unapproved</span>`).MatchString(page) {
		t.Fatal("review does not identify the saved MusicBrainz album proposal")
	}
	for _, field := range fields(j, map[string]string{"ALBUM": "A separate manual title"}) {
		if field.Key == "ALBUM" && field.Origin != "Your edit" {
			t.Fatal("an unsaved manual title was attributed to the provider", field.Origin)
		}
	}
	if !strings.Contains(page, "Booklet &lt;title&gt; evidence") || strings.Contains(page, "Booklet <title> evidence") {
		t.Fatal("saved evidence not escaped")
	}
	if !strings.Contains(page, "Opening the conversion page does not save unsaved Review edits or other form choices.") {
		t.Fatal("conversion link does not warn that unsaved review inputs will be lost")
	}
	v = classicalApprovalForm(t, page)
	v.Set("accept", "yes")
	v.Set("complete", "yes")
	v.Set("note", "Separate processing identity")
	if w := f.request("POST", "/approve", v.Encode(), ""); w.Code != 200 && w.Code != 303 {
		t.Fatal("approval", w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if !reflect.DeepEqual(choice, j.AcceptedAlbumTitle) || j.Approved.Value("ALBUM") != choice.Title || f.provider.calls != 0 {
		t.Fatal("approval lost album choice")
	}
}
