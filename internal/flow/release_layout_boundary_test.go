package flow

import (
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// Hand-written wire bodies are independent of mbRelease and its JSON encoder.
func TestReleaseLayoutRawInterface(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	track := `{"id":"` + mbTrack + `","position":1,"title":"Track","length":1000,"recording":{"id":"` + mbRecording + `","title":"Recording"}}`
	medium := `{"position":1,"track-count":1,"track-offset":0,"tracks":[` + track + `],"pregap":null,"data-tracks":[]}`
	wrap := func(media string) string {
		return `{"id":"` + mbReleaseID + `","title":"Release","media":[` + media + `]}`
	}
	for _, tc := range []struct{ name, media, want string }{
		{"ordinary", medium, ""},
		{"pregap", strings.Replace(medium, `"pregap":null`, `"pregap":{"id":"00000000-0000-4000-8000-000000000001","position":0,"title":"Pregap","recording":{"id":"`+mbRecording+`","title":"Recording"}}`, 1), "pregap"},
		{"data tracks", strings.Replace(medium, `"data-tracks":[]`, `"data-tracks":[{"position":2,"title":"Data"}]`, 1), "data tracks"},
		{"partial list", strings.Replace(medium, `"track-count":1`, `"track-count":2`, 1), "incomplete"},
		{"empty native medium", `{"position":1,"track-count":0}`, "track-offset"},
		{"empty track array", `{"position":1,"track-count":0,"track-offset":0,"tracks":[]}`, "incomplete"},
		{"missing offset", strings.Replace(medium, `"track-offset":0,`, "", 1), "track-offset"},
		{"null offset", strings.Replace(medium, `"track-offset":0`, `"track-offset":null`, 1), "track-offset"},
		{"nonzero offset", strings.Replace(medium, `"track-offset":0`, `"track-offset":1`, 1), "track-offset"},
		{"string offset", strings.Replace(medium, `"track-offset":0`, `"track-offset":"0"`, 1), "unreadable medium"},
		{"over media count", strings.TrimSuffix(strings.Repeat(`{"track-offset":0,"tracks":[]},`, 101), ","), "media collection limit"},
		{"over track count", `{"track-offset":0,"tracks":[` + strings.TrimSuffix(strings.Repeat(`{},`, 1001), ",") + `]}`, "track positions collection limit"},
		{"aggregate track count", strings.TrimSuffix(strings.Repeat(`{"track-offset":0,"tracks":[`+strings.TrimSuffix(strings.Repeat(`{},`, 501), ",")+`]},`, 2), ","), "track positions collection limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.respond(func(w http.ResponseWriter, _ *http.Request) bool { fmt.Fprint(w, wrap(tc.media)); return true })
			_, layout, err := s.MusicBrainz.releaseLayout(t.Context(), mbReleaseID)
			if tc.want == "" {
				if err != nil || len(layout.Positions) != 1 {
					t.Fatal("ordinary native response refused", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q; got %v", tc.want, err)
			}
		})
	}
	// Missing offset remains allowed for the existing per-track check and cache.
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		fmt.Fprint(w, wrap(strings.Replace(medium, `"track-offset":0,`, "", 1)))
		return true
	})
	r, err := s.MusicBrainz.Release(t.Context(), mbReleaseID, true)
	if err != nil || !r.titleStructure() {
		t.Fatal("fresh layout rule changed title/cache behavior", err)
	}
}

func TestReleaseLayoutRepeatedRawCollections(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	track := `{"id":"` + mbTrack + `","position":1,"title":"Track","length":1000,"recording":{"id":"` + mbRecording + `","title":"Recording"}}`
	largeMedia := `[` + strings.TrimSuffix(strings.Repeat(`{},`, maxLayoutMedia+1), ",") + `]`
	largeTracks := `[` + strings.TrimSuffix(strings.Repeat(`{},`, maxLayoutTracks+1), ",") + `]`
	for _, variant := range []struct{ name, media, tracks, data string }{
		{"same", "media", "tracks", "data-tracks"},
		{"upper", "MEDIA", "TRACKS", "DATA-TRACKS"},
		{"escaped Unicode fold", `\u004dedia`, `track\u017f`, `data-track\u017f`},
	} {
		for _, kind := range []string{"single fields", "media", "tracks", "data-tracks", "both track collections", "all collections"} {
			t.Run(variant.name+"/"+kind, func(t *testing.T) {
				fields := ""
				if kind == "tracks" || kind == "both track collections" || kind == "all collections" {
					fields += `"tracks":` + largeTracks + `,`
				}
				if kind == "data-tracks" || kind == "both track collections" || kind == "all collections" {
					fields += `"data-tracks":` + largeTracks + `,`
				}
				fields += fmt.Sprintf(`"%s":[%s],"%s":[]`, variant.tracks, track, variant.data)
				medium := `{"position":1,"track-count":1,"track-offset":0,` + fields + `}`
				prefix := ""
				if kind == "media" || kind == "all collections" {
					prefix = `"media":` + largeMedia + `,`
				}
				body := fmt.Sprintf(`{"id":"%s","title":"Release",%s"%s":[%s]}`, mbReleaseID, prefix, variant.media, medium)
				f.respond(func(w http.ResponseWriter, _ *http.Request) bool { fmt.Fprint(w, body); return true })
				r, layout, err := s.MusicBrainz.releaseLayout(t.Context(), mbReleaseID)
				if kind == "single fields" {
					if err != nil || len(layout.Positions) != 1 {
						t.Fatal("unique case-equivalent fields refused", err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "repeated") || len(r.Media) != 0 {
					t.Fatal("unchecked earlier collection reached full typed decoding", err)
				}
			})
		}
	}
}

func TestReleaseLayoutRepeatedRawModeledFields(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	recording := `{"id":"` + mbRecording + `","title":"Recording","artist-credit":[]}`
	track := `{"id":"` + mbTrack + `","title":"Track","position":1,"length":1000,"artist-credit":[],"recording":` + recording + `}`
	medium := `{"position":1,"track-count":1,"track-offset":0,"pregap":null,"data-track-count":0,"data-track-offset":0,"data-tracks":[],"tracks":[` + track + `]}`
	body := `{"id":"` + mbReleaseID + `","title":"Release","artist-credit":[],"media":[` + medium + `]}`
	for _, tc := range []struct{ name, old, replacement, field string }{
		{"release identity", `"id":"` + mbReleaseID + `"`, `"id":"bad","ID":"` + mbReleaseID + `"`, "id"},
		{"release title", `"title":"Release"`, `"title":"","TITLE":"Release"`, "title"},
		{"release credit", `"artist-credit":[]`, `"artist-credit":[{"name":"\u0000"}],"ARTIST-CREDIT":[]`, "artist-credit"},
		{"medium position", `"position":1`, `"position":0,"POSITION":1`, "position"},
		{"medium count", `"track-count":1`, `"track-count":2,"TRACK-COUNT":1`, "track-count"},
		{"medium offset", `"track-offset":0`, `"track-offset":1,"TRACK-OFFSET":0`, "track-offset"},
		{"hidden pregap", `"pregap":null`, `"pregap":{"position":0,"title":"Pregap"},"PREGAP":null`, "pregap"},
		{"data count", `"data-track-count":0`, `"data-track-count":1,"DATA-TRACK-COUNT":0`, "data-track-count"},
		{"data offset", `"data-track-offset":0`, `"data-track-offset":1,"DATA-TRACK-OFFSET":0`, "data-track-offset"},
		{"track identity", `"id":"` + mbTrack + `"`, `"id":"bad","ID":"` + mbTrack + `"`, "id"},
		{"track title", `"title":"Track"`, `"title":"","TITLE":"Track"`, "title"},
		{"track position Unicode fold", `"title":"Track","position":1`, `"title":"Track","position":0,"po\u017fition":1`, "position"},
		{"track length", `"length":1000`, `"length":-1,"LENGTH":1000`, "length"},
		{"track credit", `"length":1000,"artist-credit":[]`, `"length":1000,"artist-credit":[{"name":"\u0000"}],"ARTIST-CREDIT":[]`, "artist-credit"},
		{"merged incomplete recordings", `"recording":` + recording, `"recording":{"id":"` + mbRecording + `"},"RECORDING":{"title":"Recording","artist-credit":[]}`, "recording"},
		{"recording identity", `"recording":` + recording, `"recording":{"ID":"bad",` + recording[1:], "id"},
		{"recording title", `"title":"Recording"`, `"title":"","TITLE":"Recording"`, "title"},
		{"recording credit", `"title":"Recording","artist-credit":[]`, `"title":"Recording","artist-credit":[{"name":"\u0000"}],"ARTIST-CREDIT":[]`, "artist-credit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := strings.Replace(body, tc.old, tc.replacement, 1)
			f.respond(func(w http.ResponseWriter, _ *http.Request) bool { fmt.Fprint(w, wire); return true })
			r, _, err := s.MusicBrainz.releaseLayout(t.Context(), mbReleaseID)
			if err == nil || !strings.Contains(err.Error(), "repeated "+tc.field+" field") || len(r.Media) != 0 {
				t.Fatal("hidden or merged value reached full typed decoding", err)
			}
		})
	}
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool { fmt.Fprint(w, body); return true })
	if _, layout, err := s.MusicBrainz.releaseLayout(t.Context(), mbReleaseID); err != nil || len(layout.Positions) != 1 {
		t.Fatal("valid native response was refused", err)
	}
}

func TestReleaseLayoutMidRequestMemberGrowth(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := layoutReview(t, s)
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	p := layoutPage(t, s, j)
	var started string
	var history []Event
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		if err := s.db.QueryRow("SELECT body FROM release_layouts WHERE release=?", p.Release).Scan(&started); err != nil {
			t.Error(err)
		}
		var err error
		history, err = s.History(j.ID)
		if err != nil {
			t.Error(err)
		}
		// Valid saved JSON grows beyond the member limit while transport is running.
		if _, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?`, strings.Repeat("界", maxLayoutMemberBytes/3+1), j.ID); err != nil {
			t.Error(err)
		}
		encodeLayoutRelease(t, w, layoutRelease(t))
		return true
	})
	if err := captureLayout(s, p); err == nil || !strings.Contains(err.Error(), "audit member exceeds") {
		t.Fatal("unbounded failure-audit read", err)
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM release_layouts WHERE release=?", p.Release).Scan(&after); err != nil {
		t.Fatal(err)
	}
	events, err := s.History(j.ID)
	if err != nil || started == "" || after != started || !reflect.DeepEqual(events, history) {
		t.Fatal("oversized audit changed request-start state or History", err)
	}
	saved, err := s.ReleaseLayoutPreview(p.Release, p.Anchor)
	if err != nil || !reflect.DeepEqual(saved.Record.Preview, p.Record.Preview) || !strings.Contains(saved.Record.Failure, "incomplete") {
		t.Fatal("earlier preview or interrupted-attempt warning changed", err)
	}
}

func TestReleaseLayoutPeerIdentityContradictions(t *testing.T) {
	for _, kind := range []string{"reviewed", "approved reviewed", "approved verified", "unknown", "unverified tags", "stale approved"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, other, f := layoutReview(t, s)
			if kind != "unknown" {
				if err := taglib.WriteTags(filepath.Join(s.InputPath, other.Source), map[string][]string{
					"MUSICBRAINZ_ALBUMID": {mbOther}, "MUSICBRAINZ_RELEASETRACKID": {layoutRelease(t).Media[0].Tracks[2].ID}, "MUSICBRAINZ_TRACKID": {mbRecording},
				}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j, other = jobAt(t, s, j.Source), jobAt(t, s, other.Source)
				if err := s.Join([]int64{j.ID, other.ID}, revisions(j, other), true, "Explicit synthetic association"); err != nil {
					t.Fatal(err)
				}
				other = jobAt(t, s, other.Source)
			}
			switch kind {
			case "reviewed", "approved reviewed":
				r := layoutRelease(t)
				r.ID = mbOther
				f.respond(func(w http.ResponseWriter, _ *http.Request) bool { encodeLayoutRelease(t, w, r); return true })
				if err := s.CheckMusicBrainz(t.Context(), other.ID, other.Revision, nil, true); err != nil {
					t.Fatal(err)
				}
				other = jobAt(t, s, other.Source)
				draft := form(other)
				draft["TITLE"] = "Manual title still wins"
				if err := s.ReviewTitle(other.ID, other.Revision, draft, "Separate conflicting release identity", true); err != nil {
					t.Fatal(err)
				}
				other = jobAt(t, s, other.Source)
				if _, err := other.relationshipDraftIdentity(other.Shown); err != nil {
					t.Fatal("fixture has no applicable reviewed identity", err)
				}
				if kind == "approved reviewed" {
					if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Explicit current-source approval", false, false, false, true, other.Profile); err != nil {
						t.Fatal(err)
					}
					if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
						t.Fatal("publication", err)
					}
					other = jobAt(t, s, other.Source)
					if _, err := other.RelationshipIdentity(); err != nil {
						t.Fatal("fixture lost its nonwinning approved identity", err)
					}
				}
			case "approved verified", "stale approved":
				other = approveAndPublish(t, s, other.Source, "MusicBrainz release")
				if kind == "stale approved" {
					if err := taglib.WriteTags(filepath.Join(s.InputPath, other.Source), map[string][]string{"COMMENT": {"New source without approval"}}, 0); err != nil {
						t.Fatal(err)
					}
					if _, err := s.Scan(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
			}
			f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
				encodeLayoutRelease(t, w, layoutRelease(t))
				return true
			})
			j = jobAt(t, s, j.Source)
			page, err := s.ReleaseLayoutPreview(j.Release.ID, j.ID)
			if err != nil {
				t.Fatal(err)
			}
			conflict := kind == "reviewed" || kind == "approved reviewed" || kind == "approved verified"
			before, _ := s.List()
			calls := f.count()
			if conflict {
				page.Token = strings.Repeat("0", 64)
			}
			err = captureLayout(s, page)
			if conflict {
				if !strings.Contains(page.Problem, "conflicts") || err == nil || !strings.Contains(err.Error(), "conflicts") || f.count() != calls {
					t.Fatal("known peer contradiction reached provider", page.Problem, err)
				}
			} else if page.Problem != "" || err != nil || f.count() != calls+1 {
				t.Fatal("unknown or stale peer identity became required authority", page.Problem, err)
			}
			after, _ := s.List()
			if !reflect.DeepEqual(before, after) {
				t.Fatal("layout changed peer approval or jobs")
			}
		})
	}
}
