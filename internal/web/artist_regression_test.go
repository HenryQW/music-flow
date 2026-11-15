package web

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestArtistOrdinaryEncodedBodyAllowance(t *testing.T) {
	for _, path := range []string{"/review/recordings/artists", "/review/artists/resolve"} {
		t.Run(path, func(t *testing.T) {
			f, p, v := artistPriorityWeb(t)
			var names []string
			for i := 0; i < 64; i++ {
				names = append(names, strings.Repeat("奏", 339)+fmt.Sprintf("%03d", i))
			}
			artists := strings.Join(names, "\r\n")
			v.Set("ARTIST", artists)
			v.Set("identifier_note", "Pending <large form evidence>")
			if path == "/review/artists/resolve" {
				v.Del("track_artist_save")
				v.Set("artist_resolve", "yes")
			}
			body := v.Encode()
			if len(body) <= 131072 || len(body) > 328436 {
				t.Fatal("fixture outside ordinary encoded form bounds", len(body))
			}
			before, _ := f.store.Get(1)
			if w := f.request("POST", "/action", body, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Form is too large or invalid.") {
				t.Fatal("unrelated global body limit changed", w.Code)
			}
			w := f.request("POST", path, body, "")
			if w.Code != 200 {
				t.Fatalf("valid %d-byte artist form refused: %d: %.300s", len(body), w.Code, w.Body.String())
			}
			got, _ := f.store.Get(1)
			if got.Revision != before.Revision+1 || got.Draft["ARTIST"] != strings.ReplaceAll(artists, "\r\n", "\n") || len(p.calls) != 1 || !strings.Contains(w.Body.String(), "Pending &lt;large form evidence&gt;") {
				t.Fatal("large form lost values or made an extra request")
			}
		})
	}
}

// Clone the actual ordinary rendered form, including hidden source controls.
func initialArtistForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	v := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("note", "Separate identity evidence")
	v.Set("designation:COMMENT", "keep")
	v.Set("complete", "yes")
	v.Set("initial_accept", "yes")
	return v
}

func assertArtistUnchanged(t *testing.T, f *recordingIdentityWeb, before flow.Job, history []flow.Event) {
	t.Helper()
	got, _ := f.store.Get(1)
	after, _ := f.store.History(1)
	if !reflect.DeepEqual(before, got) || !reflect.DeepEqual(history, after) {
		t.Fatal("rejection changed job or History")
	}
}

func artistWithITunesChoice(t *testing.T, nonwinning bool) (*recordingIdentityWeb, *trackCreditWebTransport) {
	t.Helper()
	f, p, v := artistPriorityWeb(t)
	if nonwinning {
		order := f.store.Settings().Priority
		order[0], order[1] = order[1], order[0]
		if err := f.store.SetPriority(order); err != nil {
			t.Fatal(err)
		}
		v.Set("artist_order", strings.Join(order, "|"))
	}
	if w := f.request("POST", "/review/recordings/artists", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	j, _ := f.store.Get(1)
	// Install a synthetic storefront observation, without contacting a provider.
	j.Selected = &flow.Selection{Candidate: flow.Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Artist: "Store <artist>", Title: "Store title", Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000}, SourceHash: j.SourceHash, UniqueTrack: true, At: time.Now().UTC()}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("itunes_artist_note", "Independent exact-edition store artist credit and same performance")
	v.Set("confirm_itunes_artist", "yes")
	if w := f.request("POST", "/review/itunes-artist", v.Encode(), ""); w.Code != 200 && w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	return f, p
}

func TestArtistInitialRenderedITunesControls(t *testing.T) {
	for _, nonwinning := range []bool{false, true} {
		for _, discard := range []bool{false, true} {
			t.Run(fmt.Sprintf("nonwinning=%t/discard=%t", nonwinning, discard), func(t *testing.T) {
				f, p := artistWithITunesChoice(t, nonwinning)
				before, _ := f.store.Get(1)
				choice := before.DraftITunesArtist
				v := initialArtistForm(t, f)
				if v.Get("itunes_artist_source") != before.SourceHash {
					t.Fatal("rendered form lacks artist source")
				}
				if discard {
					v.Set("discard_itunes_artist", "yes")
				}
				w := f.request("POST", "/review/initial", v.Encode(), "")
				if w.Code != 200 {
					t.Fatalf("ordinary iTunes controls refused: %d: %.350s", w.Code, w.Body.String())
				}
				got, _ := f.store.Get(1)
				if got.InitialReview == nil || !reflect.DeepEqual(choice, got.DraftITunesArtist) || got.Approved != nil || got.Pending != nil || len(p.calls) != 1 {
					t.Fatal("initial preparation consumed artist discard or lost evidence")
				}
				if nonwinning && got.DraftArtistResolution.Provider != "MusicBrainz" {
					t.Fatal("nonwinning choice fixture has no MusicBrainz winner")
				}
				returned := classicalApprovalForm(t, w.Body.String())
				if returned.Get("discard_itunes_artist") != "" {
					t.Fatal("discard consent restored")
				}
				for _, key := range []string{"itunes_artist_source", "discard_itunes_artist"} {
					bad, _ := url.ParseQuery(v.Encode())
					bad[key] = []string{"<one>", "<two>"}
					current, _ := f.store.Get(1)
					history, _ := f.store.History(1)
					if r := f.request("POST", "/review/initial", bad.Encode(), ""); r.Code != 400 || !strings.Contains(r.Body.String(), html.EscapeString("<two>")) {
						t.Fatal("repeated artist controls accepted or lost")
					}
					assertArtistUnchanged(t, f, current, history)
				}
			})
		}
	}
}

func TestArtistInitialRejectedShapeStaysReadOnly(t *testing.T) {
	f, _, _ := artistPriorityWeb(t)
	before, _ := f.store.Get(1)
	history, _ := f.store.History(1)
	base := initialArtistForm(t, f)
	base.Set("ARTIST", "Rejected <first artist>")
	base.Set("ALBUM", "Rejected <album>")
	base.Set("note", "Rejected <identity note>")
	base.Set("instrumental_note", "Rejected <instrumental note>")
	base.Set("classification_note", "Rejected <classification note>")
	base.Set("itunes_artist_note", "Rejected <store note>")
	base.Set("recording_identity_note", "Rejected <recording note>")
	base.Set("recording_release", "Rejected <release>")
	base.Set("identifier_note", "Rejected <identifier note>")
	base.Set("profile", "7")
	for _, key := range []string{"ARTIST", "id", "revision", "instrumental_note", "bad-utf8"} {
		t.Run(key, func(t *testing.T) {
			bad, _ := url.ParseQuery(base.Encode())
			if key == "bad-utf8" {
				bad.Set("instrumental_note", string([]byte{0xff}))
			} else {
				bad.Add(key, "Rejected <second value>")
			}
			w := f.request("POST", "/review/initial", bad.Encode(), "")
			if w.Code != 400 {
				t.Fatal("malformed shape accepted", w.Code)
			}
			body := w.Body.String()
			// A read-only error or a fresh current form is safe. A submitted edit in
			// any editable control is not, even when an unrelated field was repeated.
			if strings.Contains(body, `<textarea`) {
				returned := classicalApprovalForm(t, body)
				for _, field := range []string{"ARTIST", "ALBUM", "note", "instrumental_note", "classification_note", "itunes_artist_note", "recording_identity_note", "recording_release", "identifier_note"} {
					if strings.Contains(returned.Get(field), "Rejected <") {
						t.Fatalf("invalid %s transferred first value to editable %s", key, field)
					}
				}
				if returned.Get("profile") == "7" || returned.Get("complete") != "" {
					t.Fatal("invalid shape transferred profile or consent")
				}
			}
			if !strings.Contains(body, html.EscapeString(base.Get("ARTIST"))) || strings.Contains(body, "Rejected <first artist>") {
				t.Fatal("escaped read-only submitted evidence lost")
			}
			if key != "bad-utf8" && !strings.Contains(body, "Rejected &lt;second value&gt;") {
				t.Fatal("repeated evidence lost")
			}
			assertArtistUnchanged(t, f, before, history)
		})
	}
}

func TestArtistInitialRecoverableValidationKeepsEditsNotConsent(t *testing.T) {
	f, _, _ := artistPriorityWeb(t)
	before, _ := f.store.Get(1)
	history, _ := f.store.History(1)
	v := initialArtistForm(t, f)
	v.Set("ARTIST", "Recoverable <artist>")
	v.Set("ALBUM", "Recoverable <album>")
	v.Set("itunes_artist_note", "Recoverable <store note>")
	v.Set("identifier_note", "Recoverable <identifier note>")
	v.Set("profile", "7")
	v.Set("note", "") // A normal missing-evidence error, not malformed shape.
	w := f.request("POST", "/review/initial", v.Encode(), "")
	if w.Code != 400 {
		t.Fatal("missing identity evidence accepted", w.Code)
	}
	returned := classicalApprovalForm(t, w.Body.String())
	for _, key := range []string{"ARTIST", "ALBUM", "itunes_artist_note", "identifier_note", "profile"} {
		if returned.Get(key) != v.Get(key) {
			t.Fatal("recoverable validation lost editable value", key)
		}
	}
	for _, key := range []string{"complete", "initial_accept", "accept", "track_artist_accept", "track_artist_representation_accept", "track_artist_applicability_accept"} {
		if returned.Get(key) != "" {
			t.Fatal("consent restored", key)
		}
	}
	assertArtistUnchanged(t, f, before, history)
}

func TestArtistComposerOnlyCreditNeedsIndependentApplicability(t *testing.T) {
	f, p, _ := artistPriorityWeb(t)
	j, _ := f.store.Get(1)
	observation := j.TrackCreditObservation()
	observation.Credit.Entries = observation.Credit.Entries[:1]
	observation.Credit.Entries[0].Name = "Composer <only>"
	observation.Credit.Entries[0].Joinphrase = ""
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	v := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("track_artist_save", j.TrackArtistToken())
	v.Set("track_artist_note", "Exact classical edition booklet credits Composer <only> as composer; Different Orchestra performs this recording.")
	v.Set("track_artist_accept", "yes")
	v.Set("track_artist_representation_accept", "yes")
	// Original credit plus representation says nothing about whether the
	// non-classical track-artist rule applies. Do not assert it falsely here.
	v.Del("track_artist_applicability_accept")
	history, _ := f.store.History(1)
	w := f.request("POST", "/review/recordings/artists", v.Encode(), "")
	if w.Code != 400 {
		t.Fatalf("two consents selected composer-only classical credit: %d", w.Code)
	}
	assertArtistUnchanged(t, f, j, history)
	if len(p.calls) != 1 || !strings.Contains(w.Body.String(), "Different Orchestra") || strings.Contains(w.Body.String(), "Composer <only>") {
		t.Fatal("lost escaped truthful evidence or called provider")
	}
}

func TestArtistApplicabilityConsentsAndInitialIsolation(t *testing.T) {
	f, p, v := artistPriorityWeb(t)
	before, _ := f.store.Get(1)
	history, _ := f.store.History(1)
	for mask := 0; mask < 7; mask++ {
		bad, _ := url.ParseQuery(v.Encode())
		for bit, key := range []string{"track_artist_accept", "track_artist_representation_accept", "track_artist_applicability_accept"} {
			if mask&(1<<bit) == 0 {
				bad.Del(key)
			}
		}
		w := f.request("POST", "/review/recordings/artists", bad.Encode(), "")
		if w.Code != 400 {
			t.Fatal("missing independent consent accepted", mask, w.Code)
		}
		returned := classicalApprovalForm(t, w.Body.String())
		for _, key := range []string{"track_artist_accept", "track_artist_representation_accept", "track_artist_applicability_accept"} {
			if returned.Get(key) != "" {
				t.Fatal("independent consent restored", key)
			}
		}
		if !strings.Contains(w.Body.String(), "Independent exact-edition &lt;booklet&gt; establishes this non-classical recording") {
			t.Fatal("lost escaped applicability evidence")
		}
		assertArtistUnchanged(t, f, before, history)
	}
	// Sending the same pending text and three consents to initial preparation
	// cannot create a choice, classification or performing-role authority.
	initial := initialArtistForm(t, f)
	for _, key := range []string{"track_artist_note", "track_artist_applicability_note", "track_artist_accept", "track_artist_representation_accept", "track_artist_applicability_accept"} {
		initial[key] = v[key]
	}
	w := f.request("POST", "/review/initial", initial.Encode(), "")
	if w.Code != 200 {
		t.Fatal("ordinary pending applicability fields refused", w.Code)
	}
	got, _ := f.store.Get(1)
	if got.InitialReview == nil || got.TrackArtistChoice() != nil || got.DraftArtistResolution != nil || got.DraftClassification != nil || got.Classical != nil || got.Roles != nil || got.Approved != nil || len(p.calls) != 1 {
		t.Fatal("initial preparation consumed applicability or granted authority")
	}
	returned := classicalApprovalForm(t, w.Body.String())
	for _, key := range []string{"track_artist_accept", "track_artist_representation_accept", "track_artist_applicability_accept", "complete"} {
		if returned.Get(key) != "" {
			t.Fatal("initial preparation restored consent", key)
		}
	}
	if !strings.Contains(w.Body.String(), html.EscapeString(v.Get("track_artist_applicability_note"))) {
		t.Fatal("initial response lost applicability evidence")
	}
	for _, key := range []string{"track_artist_applicability_accept", "track_artist_applicability_note"} {
		bad, _ := url.ParseQuery(initial.Encode())
		bad[key] = []string{"Repeated <one>", "Repeated <two>"}
		current, _ := f.store.Get(1)
		events, _ := f.store.History(1)
		r := f.request("POST", "/review/initial", bad.Encode(), "")
		if r.Code != 400 || !strings.Contains(r.Body.String(), "Repeated &lt;two&gt;") || strings.Contains(r.Body.String(), `<textarea`) {
			t.Fatal("repeated applicability transferred to editable controls or lost")
		}
		assertArtistUnchanged(t, f, current, events)
	}
}
