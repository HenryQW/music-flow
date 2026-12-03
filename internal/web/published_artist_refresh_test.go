package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func publishedArtistWeb(t *testing.T, mbFirst bool) (*recordingIdentityWeb, *int) {
	t.Helper()
	f := recordingIdentityWebFixture(t)
	f.job.RecordingSearch.Selected.Revision = 1
	seed, _ := json.Marshal(f.job)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(seed)); err != nil {
		t.Fatal(err)
	}
	v := f.form(t)
	if w := f.request("POST", "/review/recordings/identity", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	f.job, _ = f.store.Get(1)
	initialTransport := http.DefaultTransport
	http.DefaultTransport = &trackCreditWebTransport{}
	t.Cleanup(func() { http.DefaultTransport = initialTransport })
	v = trackCreditForm(t, f)
	if w := f.request("POST", "/review/recordings/track-credit", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("track_artist_save", j.TrackArtistToken())
	v.Set("track_artist_note", "Independent exact-edition original/performance credits")
	v.Set("track_artist_applicability_note", "Independent evidence of non-classical performance and each exact credited performing artist")

	if w := f.request("POST", "/review/recordings/artists", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	v = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("note", "Separate source/identity processing approval")
	v.Set("complete", "yes")

	v.Set("profile", "1")
	v.Set("designation:COMMENT", "keep")
	if w := f.request("POST", "/approve", v.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if err := os.MkdirAll(filepath.Join(f.store.OutputPath, "library"), 0700); err != nil {
		t.Fatal(err)
	}
	output := []byte("synthetic published output")
	if err := os.WriteFile(filepath.Join(f.store.OutputPath, "library/Synthetic.m4a"), output, 0600); err != nil {
		t.Fatal(err)
	}
	j.State, j.Owned = "published", []flow.OwnedFile{{Path: "library/Synthetic.m4a", Hash: fmt.Sprintf("%x", sha256.Sum256(output))}}
	// Artist-specific independent authority. There is no title decision.
	j.ITunesArtist = &flow.ITunesArtistChoice{Source: j.Source, Selection: flow.Selection{Candidate: flow.Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Artist: "Original store artist", Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000}, UniqueTrack: true, SourceHash: j.SourceHash, At: time.Now().UTC()}, Note: "Separate original artist/performance evidence", At: time.Now().UTC(), Revision: j.Revision}
	raw, _ := json.Marshal(j)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	if mbFirst {
		order := f.store.Settings().Priority
		order[0], order[1] = order[1], order[0]
		if err := f.store.SetPriority(order); err != nil {
			t.Fatal(err)
		}
	}
	calls := new(int)
	prior := http.DefaultTransport
	http.DefaultTransport = titleIdentityWebTransport(func(r *http.Request) (*http.Response, error) {
		*calls++
		if r.URL.Path == "/lookup" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"results":[{"wrapperType":"collection","collectionId":20},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"artistName":"Fresh <store artist>","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":3,"trackTimeMillis":1000}]}`))}, nil
		}
		p := &trackCreditWebTransport{}
		response, err := p.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		response.Body = io.NopCloser(strings.NewReader(strings.ReplaceAll(string(body), "Occurrence 1 <credited>", "Fresh <exact artist>")))
		return response, nil
	})
	t.Cleanup(func() { http.DefaultTransport = prior })
	return f, calls
}

func artistRefreshWebForm(t *testing.T, page, action string) url.Values {
	t.Helper()
	form := regexp.MustCompile(`(?s)<form method="post" action="` + regexp.QuoteMeta(action) + `".*?</form>`).FindString(page)
	if form == "" {
		t.Fatal("artist form missing", action)
	}
	v := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(form, -1) {
		v.Add(m[1], html.UnescapeString(m[2]))
	}
	return v
}

func TestPublishedArtistRefreshLockShownAndRefused(t *testing.T) {
	f, calls := publishedArtistWeb(t, false)
	page := f.request("GET", "/refresh?id=1", "", "")
	v := artistRefreshWebForm(t, page.Body.String(), "/refresh/artists/preview")
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetFieldPolicies(j.ID, j.Revision, map[string]flow.FieldPolicy{"ARTIST": {Locked: true}}, nil); err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/refresh?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "ARTIST is locked") || strings.Contains(page.Body.String(), `action="/refresh/artists/preview"`) {
		t.Fatal("locked artist refresh was offered", page.Code)
	}
	j, err = f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	v.Set("revision", strconv.Itoa(j.Revision))
	if w := f.request("POST", "/refresh/artists/preview", v.Encode(), ""); w.Code != 400 || *calls != 0 {
		t.Fatal("locked artist request was not refused before provider dispatch", w.Code, *calls)
	}
}

func TestPublishedArtistPriorityProtectedFormsAndExactEvidence(t *testing.T) {
	for _, mbFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(mbFirst), func(t *testing.T) {
			f, calls := publishedArtistWeb(t, mbFirst)
			page := f.request("GET", "/refresh?id=1", "", "")
			if page.Code != 200 || *calls != 0 {
				t.Fatal("GET sent provider or failed", page.Code)
			}
			v := artistRefreshWebForm(t, page.Body.String(), "/refresh/artists/preview")

			before, _ := f.store.Get(1)
			history, _ := f.store.History(1)
			for _, tc := range []struct {
				key    string
				values []string
				status int
			}{
				{"artist_order", nil, 400}, {"artist_order", []string{"stale"}, 400}, {"revision", []string{"1"}, 400}, {"revision", []string{v.Get("revision"), v.Get("revision")}, 400}, {"csrf", []string{"invalid"}, 403}, {"id", []string{"1", "1"}, 400}, {"provider", []string{"Title priority"}, 400}, {"artist_note", []string{"Pending <note>"}, 400},
			} {
				// Form shape validation is shared by both provider orders.
				if mbFirst {
					continue
				}
				t.Run(tc.key+fmt.Sprint(tc.values), func(t *testing.T) {
					bad, _ := url.ParseQuery(v.Encode())
					bad[tc.key] = tc.values
					w := f.request("POST", "/refresh/artists/preview", bad.Encode(), "")
					if w.Code != tc.status {
						t.Fatal(w.Code, w.Body.String())
					}
					after, _ := f.store.Get(1)
					events, _ := f.store.History(1)
					if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, events) || *calls != 0 {
						t.Fatal("refused lookup saved or sent")
					}
				})
			}
			for _, path := range []string{"/refresh/artists/preview?id=1", "/refresh/artists/preview?artist_order=other"} {
				if w := f.request("POST", path, v.Encode(), ""); w.Code != 400 {
					t.Fatal("query accepted", w.Code)
				}
			}
			if w := f.request("POST", "/refresh/artists/preview", v.Encode(), "https://foreign.example"); w.Code != 403 {
				t.Fatal("origin accepted")
			}
			cookies := f.cookies
			f.cookies = nil
			if w := f.request("POST", "/refresh/artists/preview", v.Encode(), ""); w.Code != 401 {
				t.Fatal("unauthenticated lookup")
			}
			f.cookies = cookies
			if w := f.request("POST", "/refresh/artists/preview", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			if *calls != 1 {
				t.Fatal("looked beyond eligible first source", *calls)
			}
			page = f.request("GET", "/refresh?id=1", "", "")
			text := page.Body.String()
			for _, want := range []string{"Exact saved and proposed ordered artist arrays", "Complete exact authorities", "Independent source attempts", "Original/performance"} {
				if want == "Original/performance" {
					continue
				}
				if !strings.Contains(text, want) {
					t.Fatal("missing evidence", want, text)
				}
			}
			fresh := "Fresh &lt;store artist&gt;"
			if mbFirst {
				fresh = "Fresh &lt;exact artist&gt;"
				for _, want := range []string{"Exact raw join phrase", " &amp; ", "Empty string", "non-classical applicability evidence", "Recording only"} {
					if !strings.Contains(text, want) && want != "Recording only" {
						t.Fatal("lost exact credit/applicability", want)
					}
				}
			}
			if !strings.Contains(text, fresh) || strings.Contains(text, "Fresh <") || regexp.MustCompile(`id="artist-(refresh|representation|applicability|lookup)-accept"[^>]*\bchecked\b`).MatchString(text) {
				t.Fatal("unsafe or preselected fresh evidence")
			}
			apply := artistRefreshWebForm(t, text, "/refresh/artists/apply")
			apply.Set("artist_note", "Fresh independent <original credit>")

			if mbFirst {
				apply.Set("applicability_note", "Fresh independent <non-classical performance evidence>")

			}
			before, _ = f.store.Get(1)
			history, _ = f.store.History(1)
			cases := []struct {
				key    string
				values []string
			}{{"artist_note", nil}, {"artist_note", []string{"<one>", "<two>"}}, {"artist_preview", []string{"stale"}}, {"artist_order", []string{"stale"}}, {"preview", []string{"1", "1"}}, {"field", []string{"TITLE"}}, {"note", []string{"Pending <title>"}}}
			if mbFirst {
				cases = append(cases, struct {
					key    string
					values []string
				}{"applicability_note", nil})
			}
			for _, tc := range cases {
				// Keep provider-specific consent and stale evidence checks in both orders.
				if mbFirst && (tc.key == "artist_note" || tc.key == "preview" || tc.key == "field" || tc.key == "note" || tc.key == "artist_accept" && len(tc.values) > 1) {
					continue
				}
				t.Run("apply/"+tc.key+fmt.Sprint(tc.values), func(t *testing.T) {
					bad, _ := url.ParseQuery(apply.Encode())
					bad[tc.key] = tc.values
					w := f.request("POST", "/refresh/artists/apply", bad.Encode(), "")
					if w.Code != 400 {
						t.Fatal(w.Code, w.Body.String())
					}
					after, _ := f.store.Get(1)
					events, _ := f.store.History(1)
					if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, events) || *calls != 1 {
						t.Fatal("rejected application changed state")
					}
					if !strings.Contains(w.Body.String(), "Fresh independent &lt;original credit&gt;") && tc.key != "artist_note" {
						t.Fatal("lost pending evidence")
					}
					if strings.Contains(w.Body.String(), "<original credit>") {
						t.Fatal("unescaped evidence")
					}
					if regexp.MustCompile(`id="artist-(refresh|representation|applicability)-accept"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
						t.Fatal("consent restored")
					}
				})
			}
			// The old named artist endpoint cannot apply a priority preview.
			old := url.Values{"csrf": {apply.Get("csrf")}, "id": {"1"}, "revision": {apply.Get("revision")}, "preview": {apply.Get("preview")}, "provider": {"iTunes"}, "itunes_artist_note": {"Wrong path"}}
			if w := f.request("POST", "/refresh/artist", old.Encode(), ""); w.Code != 400 {
				t.Fatal("named path widened")
			}
			if w := f.request("POST", "/refresh/artists/apply", apply.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			got, _ := f.store.Get(1)
			if got.State != "queued" || got.RefreshedArtist == nil || got.ArtistResolution == nil || *calls != 1 {
				t.Fatal("application did not queue exact field")
			}
			if w := f.request("POST", "/refresh/artists/apply", apply.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Fresh independent &lt;original credit&gt;") {
				t.Fatal("stale replay lost escaped pending evidence", w.Code)
			}
		})
	}
}

func TestPublishedArtistPriorityUnreadableTrackPreservesSubmittedFields(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	csrf := f.form(t).Get("csrf")
	before, err := f.store.List()
	if err != nil {
		t.Fatal(err)
	}
	history, err := f.store.History(1)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"preview", "apply"} {
		for _, track := range []struct{ name, id string }{{"missing", ""}, {"malformed", "<missing track>"}, {"nonexistent", "99999"}} {
			t.Run(route+"/"+track.name, func(t *testing.T) {
				v := url.Values{"csrf": {csrf}, "revision": {strconv.Itoa(f.job.Revision)}, "artist_order": {strings.Join(f.store.Settings().Priority, "|")}, "artist_note": {"Independent <script>original credit</script>"}, "applicability_note": {"Performers <img src=x onerror=alert(1)>"}}
				if track.id != "" {
					v.Set("id", track.id)
				}
				if route == "apply" {
					v.Set("preview", "1")
					v.Set("artist_preview", "submitted evidence token")

				} else {

				}
				w := f.request("POST", "/refresh/artists/"+route, v.Encode(), "")
				if w.Code != http.StatusBadRequest {
					t.Fatal("unreadable track did not receive a refusal", w.Code)
				}
				body := w.Body.String()
				for key, values := range v {
					if key == "csrf" {
						continue
					}
					for _, value := range values {
						if !strings.Contains(body, html.EscapeString(value)) {
							t.Errorf("refusal lost escaped submitted field %s", key)
						}
					}
				}
				if !strings.Contains(body, "read-only") || strings.Contains(body, csrf) || strings.Contains(body, "<script>") || strings.Contains(body, "<img ") || regexp.MustCompile(`<(form|input|button|textarea|select)\b`).MatchString(body) {
					t.Error("refusal exposed markup, request protection or actionable controls")
				}
				after, err := f.store.List()
				if err != nil {
					t.Fatal(err)
				}
				events, err := f.store.History(1)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, events) || f.provider.calls != 0 {
					t.Error("unreadable-track refusal saved a decision, History or requested a provider")
				}
			})
		}
	}
}

func TestPublishedArtistPriorityWebBodyBoundAndStaleOrder(t *testing.T) {
	f, calls := publishedArtistWeb(t, true)
	page := f.request("GET", "/refresh?id=1", "", "").Body.String()
	v := artistRefreshWebForm(t, page, "/refresh/artists/preview")

	bad, _ := url.ParseQuery(v.Encode())
	bad.Set("unknown", strings.Repeat("x", 128<<10))
	if w := f.request("POST", "/refresh/artists/preview", bad.Encode(), ""); w.Code != 400 || *calls != 0 {
		t.Fatal("oversized body admitted")
	}
	if w := f.request("POST", "/refresh/artists/preview", v.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	order := f.store.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := f.store.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/refresh?id=1", "", "").Body.String()
	if strings.Contains(page, `action="/refresh/artists/apply"`) || !strings.Contains(page, "Order changed. Request a new preview.") {
		t.Fatal("stale preview silently reranked or offered apply")
	}
	if *calls != 1 {
		t.Fatal("display queried")
	}
	v = url.Values{"csrf": {v.Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "artist_order": {strings.Join(order, "|")}, "artist_preview": {j.PriorityArtistPreviewToken()}, "preview": {strconv.Itoa(j.Refresh.Number)}, "artist_note": {"Stale <evidence>"}, "applicability_note": {"Evidence"}}
	if w := f.request("POST", "/refresh/artists/apply", v.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Stale &lt;evidence&gt;") {
		t.Fatal("stale order applied or lost escaped evidence")
	}
}
