package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestCollectionTextRevalidationRenderedAction(t *testing.T) {
	for _, change := range []struct {
		name, old, new string
		chosen         bool
	}{
		{"unchanged", "", "", true},
		{"ordinary search has no wrapper authority", `"collectionName":"Wrapper album"`, `"collectionName":"Different wrapper"`, true},
		{"title", `"trackName":"Exact title"`, `"trackName":"Changed valid title"`, false},
		{"artist", `"artistName":"Exact artist"`, `"artistName":"Changed valid artist"`, false},
		{"raw album", `"collectionName":"Raw track album"`, `"collectionName":"Changed raw album"`, false},
	} {
		t.Run(change.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			var calls, nativeMode atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body := collectionReselectBody
				if r.URL.Path == "/search" {
					if r.URL.Query().Get("country") == "TW" {
						fmt.Fprint(w, `{"results":[]}`)
						return
					}
					if change.old != "" {
						body = strings.Replace(body, change.old, change.new, 1)
					}
				}
				if r.URL.Path == "/lookup" && nativeMode.Load() != 0 {
					if nativeMode.Load() == 1 {
						w.WriteHeader(403)
						return
					}
					body = strings.Replace(collectionReselectBody, change.old, change.new, 1)
				}
				fmt.Fprint(w, body)
			}))
			defer provider.Close()
			previous := http.DefaultTransport
			transport := &http.Transport{}
			http.DefaultTransport = transport
			defer func() { http.DefaultTransport = previous; transport.CloseIdleConnections() }()
			f.store.Catalogue.Base = provider.URL
			if w := f.request("POST", "/review/collection", collectionWebForm(t, f).Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			choose := classicalApprovalForm(t, page)
			choose.Set("candidate", "30")
			if w := f.request("POST", "/review/select", choose.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			j, _ := f.store.Get(1)
			order := strings.Join(f.store.Settings().Priority, "|")
			if err := f.store.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent title", true); err != nil {
				t.Fatal(err)
			}
			j, _ = f.store.Get(1)
			if err := f.store.ReviewITunesArtist(j.ID, j.Revision, map[string]string{flow.ArtistOrderField: order}, "Independent artist", true); err != nil {
				t.Fatal(err)
			}
			before, _ := f.store.Get(1)
			form := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
			form.Set("store", flow.TraditionalChineseStores)
			form.Set("by", "artist")
			form.Set("lookup", "find")
			if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			after, _ := f.store.Get(1)
			if after.Lookup.Origin != "" || after.Lookup.Store != "HK" || calls.Load() != 3 {
				t.Fatal("fixture did not perform real numeric-to-Traditional search")
			}
			page = f.request("GET", "/review?id=1", "", "").Body.String()
			row := regexp.MustCompile(`(?s)<li class="candidate[^"]*".*?</li>`).FindString(page)
			if row == "" {
				t.Fatal("no displayed candidate")
			}
			if strings.Contains(row, `id="choose-30"`) == change.chosen || strings.Contains(row, "Chosen</span>") != change.chosen {
				t.Error("changed song text was marked Chosen or unchanged comparable evidence hid Chosen", row)
			}
			if !change.chosen && !strings.Contains(row, "Use this") {
				t.Error("changed evidence lacks explicit native action")
			}
			if !reflect.DeepEqual(before.Selected, after.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, after.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, after.DraftITunesArtist) || calls.Load() != 3 {
				t.Fatal("search/render changed independent choice or automatically revalidated")
			}
			if change.chosen {
				return
			}
			nativeMode.Store(1)
			action := classicalApprovalForm(t, page)
			action.Set("candidate", "30")
			if w := f.request("POST", "/review/select", action.Encode(), ""); w.Code != 303 {
				t.Fatal("native refusal", w.Code, w.Body.String())
			}
			refused, _ := f.store.Get(1)
			if calls.Load() != 4 || !reflect.DeepEqual(before.Selected, refused.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, refused.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, refused.DraftITunesArtist) {
				t.Fatal("refused explicit action changed prior choice/field decisions or reused older cache")
			}
			if w := f.request("POST", "/review/select", action.Encode(), ""); w.Code != 400 {
				t.Fatal("stale native form accepted", w.Code)
			}
			stale, _ := f.store.Get(1)
			if calls.Load() != 4 || !reflect.DeepEqual(refused, stale) {
				t.Fatal("stale form dispatched or overwrote exact retained state")
			}
			nativeMode.Store(2)
			action = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
			action.Set("candidate", "30")
			if w := f.request("POST", "/review/select", action.Encode(), ""); w.Code != 303 {
				t.Fatal("native refresh", w.Code, w.Body.String())
			}
			refreshed, _ := f.store.Get(1)
			c := refreshed.Lookup.Candidates[0]
			if calls.Load() != 5 || refreshed.Selected.Title != c.Title || refreshed.Selected.Artist != c.Artist || refreshed.Selected.CollectionAlbum != c.Album || refreshed.DraftITunesTitle != nil || refreshed.DraftITunesArtist != nil || refreshed.Approved != nil {
				t.Fatal("successful native refresh did not replace evidence separately from field consent")
			}
			row = regexp.MustCompile(`(?s)<li class="candidate[^"]*".*?</li>`).FindString(f.request("GET", "/review?id=1", "", "").Body.String())
			if strings.Contains(row, `id="choose-30"`) || !strings.Contains(row, "Chosen</span>") || calls.Load() != 5 {
				t.Fatal("refreshed exact row is not Chosen or render dispatched")
			}
		})
	}
}
