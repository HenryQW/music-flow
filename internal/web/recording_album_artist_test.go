package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestRecordingAlbumArtistAuthenticatedForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	p := f.job.RecordingSearch.Selected
	b, err := json.Marshal(struct {
		Source, SourceHash, ListToken string
		Result                        flow.RecordingSearchResult
		Revision                      int
		At                            time.Time
	}{p.Source, p.SourceHash, p.ListToken, p.Result, p.Revision, p.At})
	if err != nil {
		t.Fatal(err)
	}
	selection := fmt.Sprintf("%x", sha256.Sum256(b))
	p.AlbumArtistObservation = &flow.ReleaseArtistObservation{Source: f.job.Source, SourceHash: f.job.SourceHash, Selection: selection, Release: mbRelease, Number: 1, Revision: p.Revision, InspectedAt: p.Inspection.Preview.At, Status: "supplied", Raw: `[{"name":"First <name>","joinphrase":"","artist":{"id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}}]`}
	b, err = json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), f.job.ID); err != nil {
		t.Fatal(err)
	}
	v := f.form(t)
	if w := f.request("POST", "/review/recordings/identity", v.Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code)
	}
	f.job, _ = f.store.Get(1)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "First &lt;name&gt;") || !strings.Contains(page, "even if the request fails") {
		t.Fatal("credit or reinspection warning missing")
	}
	if strings.Count(page, `id="recording-inspection-help"`) != 1 || !strings.Contains(page, "conditional track title") || !strings.Contains(page, "saved edition reuse proposals") || !strings.Contains(page, "album-title conversion") || !strings.Contains(page, "including any album-title or album-artist conversion") || !strings.Contains(page, "conditional album-title or album-artist conversion") {
		t.Fatal("identity-changing actions do not describe the decisions they retire")
	}
	v = classicalApprovalForm(t, page)
	v.Set("recording_album_artist_save", f.job.RecordingAlbumArtistToken())
	v.Set("recording_album_artist_note", "Original <credit> evidence")
	v.Set("recording_album_artist_language_note", "Full language inventory")

	if v.Get("recording_album_artist_save") == "" {
		t.Fatal("no eligible credit")
	}
	if w := f.request("POST", "/review/recordings/album-artist", v.Encode(), ""); w.Code != 400 {
		t.Fatal("missing non-classical applicability evidence and consent was accepted", w.Code)
	}
	v.Set("recording_album_artist_applicability_note", "Independent non-classical evidence")

	before := f.job
	for _, key := range []string{"recording_album_artist_note", "recording_album_artist_language_note", "recording_album_artist_applicability_note"} {
		bad, _ := url.ParseQuery(v.Encode())
		bad.Del(key)
		if w := f.request("POST", "/review/recordings/album-artist", bad.Encode(), ""); w.Code != 400 {
			t.Fatal("missing field accepted", key, w.Code)
		}
		got, _ := f.store.Get(1)
		if !reflect.DeepEqual(before, got) {
			t.Fatal("refusal changed state")
		}
	}
	bad, _ := url.ParseQuery(v.Encode())
	bad.Add("recording_album_artist_note", v.Get("recording_album_artist_note"))
	if w := f.request("POST", "/review/recordings/album-artist", bad.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Original &lt;credit&gt; evidence") {
		t.Fatal("repeated evidence or lost pending evidence", w.Code)
	}
	artists := largeReviewArtistCredits()
	v.Set("ARTIST", artists)
	body := v.Encode()
	if len(body) <= 128<<10 {
		t.Fatal("fixture fits the smaller form limit", len(body))
	}
	if w := f.request("POST", "/review/recordings/album-artist", body, ""); w.Code != 200 {
		t.Fatal("save", w.Code, w.Body.String())
	}
	got, _ := f.store.Get(1)
	if got.RecordingAlbumArtistChoice() == nil || got.Approved != nil || f.provider.calls != 0 || got.Draft["ARTIST"] != strings.ReplaceAll(artists, "\r\n", "\n") {
		t.Fatal("save lost the choice or artist edits, or changed approval or provider state")
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if !regexp.MustCompile(`(?s)id="origin-ALBUMARTIST"[^>]*>\s*<span.{0,300}>MusicBrainz — unapproved</span>`).MatchString(page) {
		t.Fatal("review does not identify the saved MusicBrainz album artist proposal")
	}
	if !strings.Contains(page, "Original &lt;credit&gt; evidence") {
		t.Fatal("saved evidence not escaped")
	}
}
