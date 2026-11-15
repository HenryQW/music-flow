package web

import (
	"fmt"
	"html"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func artistPriorityWeb(t *testing.T) (*recordingIdentityWeb, *trackCreditWebTransport, url.Values) {
	t.Helper()
	f, p := trackCreditWeb(t)
	v := trackCreditForm(t, f)
	if w := f.request("POST", "/review/recordings/track-credit", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	f.job = j
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("track_artist_save", j.TrackArtistToken())
	v.Set("track_artist_note", "Independent exact-edition <booklet> original/performance credits")
	v.Set("track_artist_accept", "yes")
	v.Set("track_artist_representation_accept", "yes")
	v.Set("track_artist_applicability_note", "Independent exact-edition <booklet> establishes this non-classical recording and every displayed name as an applicable performing artist, not merely a composer")
	v.Set("track_artist_applicability_accept", "yes")
	return f, p, v
}

func TestArtistPriorityProtectedRepresentationForm(t *testing.T) {
	f, p, v := artistPriorityWeb(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if len(p.calls) != 1 || strings.Contains(page, "Occurrence 1 <credited>") || !strings.Contains(page, "Exact ordered outgoing ARTIST values") || !strings.Contains(page, "One exact credited name per value") || !strings.Contains(page, " &amp; ") {
		t.Fatal("saved evidence/value representation missing or unsafe")
	}
	for _, id := range []string{"track-artist-accept", "track-artist-representation-accept", "track-artist-applicability-accept"} {
		if regexp.MustCompile(`id="` + id + `"[^>]*\bchecked\b`).MatchString(page) {
			t.Fatal("independent consent preselected")
		}
	}
	v.Set("recording_title_note", "Pending <title>")
	v.Set("recording_title_accept", "yes")
	v.Set("itunes_artist_note", "Pending <store artist>")
	v.Set("designation:COMMENT", "uncertain")
	v.Set("identifier_note", "Pending <identifier>")
	v.Set("profile", "1")
	before, _ := f.store.Get(1)
	history, _ := f.store.History(1)
	for _, tt := range []struct {
		key    string
		values []string
		status int
	}{
		{"track_artist_accept", nil, 400}, {"track_artist_representation_accept", nil, 400}, {"track_artist_applicability_accept", nil, 400},
		{"track_artist_applicability_accept", []string{"yes", "yes"}, 400}, {"track_artist_applicability_accept", []string{"no"}, 400},
		{"track_artist_applicability_note", nil, 400}, {"track_artist_applicability_note", []string{""}, 400}, {"track_artist_applicability_note", []string{"<one>", "<two>"}, 400}, {"track_artist_note", []string{"<one>", "<two>"}, 400},
		{"track_artist_accept", []string{"yes", "yes"}, 400}, {"track_artist_representation_accept", []string{"no"}, 400},
		{"track_artist_save", []string{"stale"}, 400}, {"track_artist_save", []string{v.Get("track_artist_save"), v.Get("track_artist_save")}, 400},
		{"artist_order", nil, 400}, {"artist_order", []string{"iTunes|stale"}, 400}, {"artist_order", []string{v.Get("artist_order"), v.Get("artist_order")}, 400},
		{"track_artist_value", []string{"partial list"}, 400}, {"artist_resolve", []string{"yes"}, 400}, {"recording_title_save", []string{"mixed"}, 400},
		{"revision", []string{"0"}, 400}, {"csrf", []string{"invalid"}, 403},
	} {
		t.Run(tt.key+fmt.Sprint(tt.values), func(t *testing.T) {
			bad, _ := url.ParseQuery(v.Encode())
			bad[tt.key] = tt.values
			w := f.request("POST", "/review/recordings/artists", bad.Encode(), "")
			if w.Code != tt.status {
				t.Fatal(w.Code, w.Body.String())
			}
			got, _ := f.store.Get(1)
			after, _ := f.store.History(1)
			if !reflect.DeepEqual(before, got) || !reflect.DeepEqual(history, after) || len(p.calls) != 1 {
				t.Fatal("refusal changed saved evidence, History or called provider")
			}
			if tt.status == 400 && (!strings.Contains(w.Body.String(), "Pending &lt;title&gt;") || strings.Contains(w.Body.String(), "<booklet>")) {
				t.Fatal("rejected text lost or unescaped")
			}
		})
	}
	for _, query := range []string{"?id=1", "?unknown=%zz"} {
		if w := f.request("POST", "/review/recordings/artists"+query, v.Encode(), ""); w.Code != 400 {
			t.Fatal("query accepted")
		}
	}
	if w := f.request("POST", "/review/recordings/artists", v.Encode(), "https://invalid.example"); w.Code != 403 {
		t.Fatal("origin bypass")
	}
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("POST", "/review/recordings/artists", v.Encode(), ""); w.Code != 401 {
		t.Fatal("authentication bypass")
	}
	f.cookies = cookies
	w := f.request("POST", "/review/recordings/artists", v.Encode(), "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, _ := f.store.Get(1)
	if got.TrackArtistChoice() == nil || got.Approved != nil || got.AcceptedRecordingIdentity != nil || got.RecordingTitleChoice() != nil || got.DraftITunesArtist != nil || got.Pending != nil || len(p.calls) != 1 || got.Shown("ARTIST") != "Occurrence 1 <credited>\nSecond exact" {
		t.Fatal("artist consent granted other authority")
	}
	body := w.Body.String()
	for _, text := range []string{"Pending &lt;title&gt;", "Pending &lt;store artist&gt;", "Pending &lt;identifier&gt;", `value="uncertain" selected`, `value="1" selected`, "Independent exact-edition &lt;booklet&gt;"} {
		if !strings.Contains(body, text) {
			t.Fatal("lost escaped unsaved inputs", text)
		}
	}
	if w = f.request("POST", "/review/recordings/artists", v.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Pending &lt;title&gt;") {
		t.Fatal("stale replay accepted or lost pending inputs")
	}
}

func TestArtistPriorityWebBothApprovalsAndFrozenEvidence(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			f, p, v := artistPriorityWeb(t)
			if w := f.request("POST", "/review/recordings/artists", v.Encode(), ""); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			j, _ := f.store.Get(1)
			choice, observation := j.TrackArtistChoice(), j.TrackCreditObservation()
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			v = classicalApprovalForm(t, page)
			v.Set("note", "Separate processing identity evidence")
			v.Set("designation:COMMENT", "keep")
			v.Set("complete", "yes")
			v.Set("profile", "1")
			if initial {
				v.Set("initial_accept", "yes")
				if w := f.request("POST", "/review/initial", v.Encode(), ""); w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
				j, _ = f.store.Get(1)
				selectForm := url.Values{"csrf": {v.Get("csrf")}, "member": {fmt.Sprintf("1:%d", j.Revision)}}
				if w := f.request("POST", "/initial/preview", selectForm.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code, w.Body.String())
				}
				frozen, err := f.store.Initial()
				if err != nil {
					t.Fatal(err)
				}
				number := strconv.FormatInt(frozen.Preview.Number, 10)
				page = f.request("GET", "/initial/member?preview="+number+"&member=0", "", "").Body.String()
				if !strings.Contains(page, html.EscapeString(frozen.Preview.Members[0].Evidence())) || !strings.Contains(page, "TrackArtistChoice") {
					t.Fatal("frozen detail lost complete evidence")
				}
				apply := url.Values{"csrf": {v.Get("csrf")}, "preview": {number}, "consent": {"yes"}}
				if w := f.request("POST", "/initial/apply", apply.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code, w.Body.String())
				}
			} else {
				v.Set("accept", "yes")
				if w := f.request("POST", "/approve", v.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			j, _ = f.store.Get(1)
			if j.State != "queued" || j.FieldSources["ARTIST"] != "MusicBrainz" || j.ArtistResolution == nil || j.AcceptedRecordingIdentity == nil || j.Roles != nil || j.Title != nil || len(p.calls) != 1 {
				t.Fatal("wrong field promotion or extra authority")
			}
			var retained flow.ArtistOutcome
			for _, o := range j.ArtistResolution.Outcomes {
				if o.Source == "MusicBrainz" {
					retained = o
				}
			}
			if !reflect.DeepEqual(retained.MusicBrainz, choice) || !reflect.DeepEqual(retained.Observation, observation) {
				t.Fatal("approval changed complete evidence or exact consent times")
			}
		})
	}
}

func TestArtistPriorityWebSettingsAndOtherActions(t *testing.T) {
	f, p, v := artistPriorityWeb(t)
	if w := f.request("POST", "/review/recordings/artists", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	j, _ := f.store.Get(1)
	old := j.DraftArtistResolution
	shown := j.Shown("ARTIST")
	order := f.store.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := f.store.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	got, _ := f.store.Get(1)
	if !reflect.DeepEqual(j, got) || !reflect.DeepEqual(old, got.DraftArtistResolution) || got.Shown("ARTIST") != shown || len(p.calls) != 1 || !strings.Contains(page, "Final approval blocked") {
		t.Fatal("Settings/view silently resolved artists")
	}
	v = classicalApprovalForm(t, page)
	v.Set("accept", "yes")
	v.Set("complete", "yes")
	v.Set("note", "Processing identity")
	if w := f.request("POST", "/approve", v.Encode(), ""); w.Code != 400 {
		t.Fatal("stale snapshot approved")
	}
	v.Del("accept")
	v.Set("artist_resolve", "yes")
	v.Set("track_artist_note", "Pending <new credit>")
	if w := f.request("POST", "/review/artists/resolve", v.Encode(), ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Pending &lt;new credit&gt;") {
		t.Fatal(w.Code, w.Body.String())
	}
	got, _ = f.store.Get(1)
	if _, manual := got.Draft["ARTIST"]; manual || len(p.calls) != 1 {
		t.Fatal("unchanged text became manual or provider requested")
	}
	// Other ordinary buttons may retain text but must reject another named action.
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("track_artist_save", got.TrackArtistToken())
	v.Set("track_artist_note", "Mixed <artist>")
	for _, path := range []string{"/approve", "/review/initial", "/review/resolve-titles", "/review/itunes-artist", "/review/recordings/track-credit"} {
		before, _ := f.store.Get(1)
		w := f.request("POST", path, v.Encode(), "")
		after, _ := f.store.Get(1)
		if w.Code != 400 || !reflect.DeepEqual(before, after) || len(p.calls) != 1 {
			t.Fatal("mixed action consumed", path, w.Code)
		}
	}
}
