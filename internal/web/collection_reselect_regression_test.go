package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

const collectionReselectBody = `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Wrapper album","artistName":"Album credit","trackCount":3},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Exact title","artistName":"Exact artist","collectionName":"Raw track album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":3,"trackTimeMillis":1000}]}`

func TestCollectionCandidateRevalidation(t *testing.T) {
	for _, change := range []struct{ name, old, new string }{
		{"title", `"trackName":"Exact title"`, `"trackName":"Changed title"`},
		{"artist", `"artistName":"Exact artist"`, `"artistName":"Changed artist"`},
		{"exact padded artist", `"artistName":"Exact artist"`, `"artistName":"Exact artist "`},
		{"provider link", `"trackName":`, `"trackViewUrl":"https://music.apple.com/hk/album/x/20?i=30","trackName":`},
		{"duration", `"trackTimeMillis":1000`, `"trackTimeMillis":1500`},
		{"disc", `"discNumber":1`, `"discNumber":2`},
		{"disc total", `"discCount":1`, `"discCount":2`},
		{"position", `"trackNumber":1`, `"trackNumber":2`},
		{"track total", `"trackCount":3`, `"trackCount":4`},
		{"raw track album", `"collectionName":"Raw track album"`, `"collectionName":"Changed raw album"`},
		{"wrapper album", `"collectionName":"Wrapper album"`, `"collectionName":"Changed wrapper album"`},
		{"album artist", `"artistName":"Album credit"`, `"artistName":"Changed album credit"`},
		{"track identity", `"trackId":30`, `"trackId":31`},
	} {
		t.Run(change.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			body, status := collectionReselectBody, 200
			var calls atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(status); fmt.Fprint(w, body) }))
			defer provider.Close()
			transport := &http.Transport{}
			http.DefaultTransport = transport
			defer transport.CloseIdleConnections()
			f.store.Catalogue.Base = provider.URL
			if w := f.request("POST", "/review/collection", collectionWebForm(t, f).Encode(), ""); w.Code != 303 {
				t.Fatal("discovery", w.Code)
			}
			choose := func(page string, track string) url.Values {
				v := classicalApprovalForm(t, page)
				v.Set("candidate", track)
				return v
			}
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			if w := f.request("POST", "/review/select", choose(page, "30").Encode(), ""); w.Code != 303 {
				t.Fatal("original selection", w.Code, w.Body.String())
			}
			j, _ := f.store.Get(1)
			order := strings.Join(f.store.Settings().Priority, "|")
			if err := f.store.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent title", true); err != nil {
				t.Fatal(err)
			}
			j, _ = f.store.Get(1)
			if err := f.store.ReviewITunesArtist(j.ID, j.Revision, map[string]string{"artist_order": order}, "Independent artist", true); err != nil {
				t.Fatal(err)
			}
			before, _ := f.store.Get(1)
			same := collectionWebForm(t, f)
			same.Set("action", "retry")
			if w := f.request("POST", "/review/collection", same.Encode(), ""); w.Code != 303 {
				t.Fatal("unchanged retry", w.Code)
			}
			unchangedJob, _ := f.store.Get(1)
			if !reflect.DeepEqual(before.Selected, unchangedJob.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, unchangedJob.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, unchangedJob.DraftITunesArtist) {
				t.Fatal("unchanged retry changed decisions")
			}
			unchanged := f.request("GET", "/review?id=1", "", "").Body.String()
			if strings.Contains(unchanged, `id="choose-30"`) {
				t.Fatal("unchanged raw/provider evidence was not chosen")
			}
			body = strings.Replace(collectionReselectBody, change.old, change.new, 1)
			v := collectionWebForm(t, f)
			v.Set("action", "retry")
			if w := f.request("POST", "/review/collection", v.Encode(), ""); w.Code != 303 {
				t.Fatal("changed discovery", w.Code, w.Body.String())
			}
			current, _ := f.store.Get(1)
			if !reflect.DeepEqual(before.Selected, current.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, current.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, current.DraftITunesArtist) {
				t.Fatal("retry silently promoted evidence or decisions")
			}
			track := "30"
			if change.name == "track identity" {
				track = "31"
			}
			page = f.request("GET", "/review?id=1", "", "").Body.String()
			button := regexp.MustCompile(`(?s)<button[^>]*id="choose-` + track + `".*?</button>`).FindString(page)
			if button == "" {
				t.Fatal("changed same-identity candidate is marked Chosen without revalidation")
			}
			for _, label := range []string{"track " + track, "collection 20", "HK"} {
				if !strings.Contains(button, label) {
					t.Error("candidate action lacks distinct accessible identity", label)
				}
			}
			freshForm := choose(page, track)
			if err := f.store.Catalogue.ForgetAlbum("HK", 20); err != nil {
				t.Fatal(err)
			}
			status = 403
			if w := f.request("POST", "/review/select", freshForm.Encode(), ""); w.Code != 303 {
				t.Fatal("refused native selection", w.Code)
			}
			refused, _ := f.store.Get(1)
			if !reflect.DeepEqual(before.Selected, refused.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, refused.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, refused.DraftITunesArtist) {
				t.Fatal("refused native revalidation removed earlier evidence")
			}
			count := calls.Load()
			if w := f.request("POST", "/review/select", freshForm.Encode(), ""); w.Code != 400 || calls.Load() != count {
				t.Fatal("stale reselect dispatched", w.Code)
			}
			stale, _ := f.store.Get(1)
			if !reflect.DeepEqual(refused, stale) {
				t.Fatal("stale reselect changed earlier evidence")
			}
			status = 200
			page = f.request("GET", "/review?id=1", "", "").Body.String()
			if w := f.request("POST", "/review/select", choose(page, track).Encode(), ""); w.Code != 303 {
				t.Fatal("fresh native revalidation", w.Code, w.Body.String())
			}
			after, _ := f.store.Get(1)
			if reflect.DeepEqual(before.Selected, after.Selected) || after.DraftITunesTitle != nil || after.DraftITunesArtist != nil || after.Approved != nil || calls.Load() != count+1 {
				t.Fatal("selection did not use separate native revalidation")
			}
			changed := false
			switch change.name {
			case "title":
				changed = after.Selected.Title == "Changed title"
			case "artist":
				changed = after.Selected.Artist == "Changed artist"
			case "exact padded artist":
				changed = after.Selected.Artist == "Exact artist "
			case "provider link":
				changed = after.Selected.TrackURL == "https://music.apple.com/hk/album/x/20?i=30"
			case "duration":
				changed = after.Selected.Millis == 1500
			case "disc":
				changed = after.Selected.Disc == 2
			case "disc total":
				changed = after.Selected.Discs == 2
			case "position":
				changed = after.Selected.Track == 2
			case "track total":
				changed = after.Selected.Total == 4
			case "raw track album":
				changed = after.Selected.CollectionAlbum == "Changed raw album"
			case "wrapper album":
				changed = after.Selected.Album == "Changed wrapper album"
			case "album artist":
				changed = after.Selected.AlbumArtist == "Changed album credit"
			case "track identity":
				changed = after.Selected.TrackID == 31
			}
			if !changed {
				t.Fatal("successful action changed time but did not retain the fresh native field", change.name)
			}
			if strings.Contains(f.request("GET", "/review?id=1", "", "").Body.String(), `id="choose-`+track+`"`) {
				t.Fatal("successfully revalidated exact evidence was not chosen")
			}
		})
	}
}

func TestCollectionCandidateDistinctAccessibleActions(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	body := strings.TrimSuffix(collectionReselectBody, "]}") + `,{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"Exact title","artistName":"Exact artist","collectionName":"Raw track album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":3,"trackTimeMillis":1000}]}`
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer provider.Close()
	transport := &http.Transport{}
	http.DefaultTransport = transport
	defer transport.CloseIdleConnections()
	f.store.Catalogue.Base = provider.URL
	if w := f.request("POST", "/review/collection", collectionWebForm(t, f).Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, track := range []string{"30", "31"} {
		button := regexp.MustCompile(`(?s)<button[^>]*id="choose-` + track + `".*?</button>`).FindString(page)
		if !strings.Contains(button, "track "+track) || !strings.Contains(button, "collection 20") || !strings.Contains(button, "HK storefront") {
			t.Fatal("visually equal candidates lack distinct accessible names", track)
		}
	}
}

func TestCollectionAttemptApprovedDisplay(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer provider.Close()
	transport := &http.Transport{}
	http.DefaultTransport = transport
	defer transport.CloseIdleConnections()
	f.store.Catalogue.Base = provider.URL
	if w := f.request("POST", "/review/collection", collectionWebForm(t, f).Encode(), ""); w.Code != 400 {
		t.Fatal("missing synthetic refusal", w.Code)
	}
	j, _ := f.store.Get(1)
	if err := f.store.Approve(j.ID, j.Revision, j.Proposed, "Independent identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/history?id=1", "", "").Body.String()
	for _, text := range []string{"Retained numeric collection attempt, not authority", "HK storefront, collection 20", "failed", "HTTP 403"} {
		if !strings.Contains(page, text) {
			t.Error("approved provenance missing from display", text)
		}
	}
}
