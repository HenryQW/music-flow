package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestEnglishCollectionLinkConsentAndFallback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("failure=", fail), func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			previous := http.DefaultTransport
			transport := &http.Transport{}
			http.DefaultTransport = transport
			defer func() { http.DefaultTransport = previous; transport.CloseIdleConnections() }()
			var stores []string
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				store := r.URL.Query().Get("country")
				stores = append(stores, store)
				if fail && store == "GB" {
					http.Error(w, "unavailable", http.StatusForbidden)
					return
				}
				if store == "JP" {
					fmt.Fprint(w, collectionReselectBody)
					return
				}
				fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
			}))
			defer provider.Close()
			f.store.Catalogue.Base = provider.URL
			page := f.request("GET", "/review/collection?id=1", "", "").Body.String()
			if !strings.Contains(page, "English: US, GB") {
				t.Fatal("English plan missing")
			}
			form := collectionWebForm(t, f)
			form.Set("plan", "english")
			form.Set("store", "JP")
			form.Set("collection", "https://music.apple.com/jp/album/20")
			form.Del("consent")
			form.Set("fallback_consent", "yes")
			if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 400 || len(stores) != 0 {
				t.Fatal("missing collection consent dispatched")
			}
			form.Set("consent", "yes")
			form.Del("fallback_consent")
			if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 400 || len(stores) != 0 {
				t.Fatal("missing fallback consent dispatched")
			}
			form.Set("fallback_consent", "yes")
			form.Set("store", "US")
			if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 400 || len(stores) != 0 {
				t.Fatal("mismatched link dispatched")
			}
			form.Set("store", "JP")
			w := f.request("POST", "/review/collection", form.Encode(), "")
			if !fail && w.Code != 303 || fail && w.Code != 400 {
				t.Fatalf("response %d: %s", w.Code, w.Body.String())
			}
			wantStores := []string{"US", "GB", "JP"}
			wantText := []string{"US: not listed", "GB: not listed", "JP: candidates"}
			if fail {
				wantStores = []string{"US", "GB"}
				wantText = []string{"US: not listed", "GB: failed", "JP: not attempted"}
			}
			if !reflect.DeepEqual(stores, wantStores) {
				t.Fatalf("stores: %v", stores)
			}
			page = f.request("GET", "/review/collection?id=1", "", "").Body.String()
			for _, want := range wantText {
				if !strings.Contains(page, want) {
					t.Fatalf("missing %s", want)
				}
			}
			j, err := f.store.Get(1)
			if err != nil || j.Selected != nil || j.Approved != nil || j.State != "review" {
				t.Fatal("discovery granted authority", err)
			}
		})
	}
}
