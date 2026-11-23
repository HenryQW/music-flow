package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestCollectionFallbackConsentAndOutcomes(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	previous := http.DefaultTransport
	http.DefaultTransport = &http.Transport{}
	defer func() { http.DefaultTransport = previous }()
	var stores []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		store := r.URL.Query().Get("country")
		stores = append(stores, store)
		if store == "CN" {
			fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
			return
		}
		fmt.Fprint(w, `{"resultCount":2,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Credit","trackCount":1},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Title","artistName":"Artist","collectionName":"Album","discNumber":1,"trackNumber":1}]}`)
	}))
	defer provider.Close()
	f.store.Catalogue.Base = provider.URL
	page := f.request("GET", "/review/collection?id=1", "", "").Body.String()
	for _, text := range []string{"CN, HK, TW", "TW, HK, CN", "JP, US, GB", `name="fallback_consent"`} {
		if !strings.Contains(page, text) {
			t.Fatalf("plan controls missing %s", text)
		}
	}
	form := collectionWebForm(t, f)
	form.Set("plan", "simplified-chinese")
	if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 400 || len(stores) != 0 {
		t.Fatalf("missing consent dispatched: %d %v", w.Code, stores)
	}
	form.Set("fallback_consent", "yes")
	if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("fallback rejected: %d %s", w.Code, w.Body.String())
	}
	if !reflect.DeepEqual(stores, []string{"CN", "HK"}) {
		t.Fatalf("unexpected storefronts: %v", stores)
	}
	result := f.request("GET", "/review/collection?id=1", "", "").Body.String()
	if !strings.Contains(result, "CN: not listed") || !strings.Contains(result, "HK: candidates") {
		t.Fatal("per-store evidence hidden")
	}
	j, err := f.store.Get(1)
	if err != nil || j.Approved != nil || j.Selected != nil {
		t.Fatal("lookup granted approval or selection", err)
	}
}

func TestCollectionFallbackLinkedStoreConsent(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	previous := http.DefaultTransport
	http.DefaultTransport = &http.Transport{}
	defer func() { http.DefaultTransport = previous }()
	var stores []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stores = append(stores, r.URL.Query().Get("country"))
		fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
	}))
	defer provider.Close()
	f.store.Catalogue.Base = provider.URL
	page := f.request("GET", "/review/collection?id=1", "", "").Body.String()
	if !strings.Contains(page, "then the linked storefront if it is outside the order") {
		t.Fatal("fallback consent does not disclose the linked storefront")
	}
	form := collectionWebForm(t, f)
	form.Set("plan", "simplified-chinese")
	form.Set("store", "GB")
	form.Set("collection", "https://music.apple.com/gb/album/20")
	if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 400 || len(stores) != 0 {
		t.Fatal("missing fallback consent dispatched")
	}
	form.Set("fallback_consent", "yes")
	form.Set("store", "US")
	if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 400 || len(stores) != 0 {
		t.Fatal("mismatched link dispatched")
	}
	form.Set("store", "GB")
	if w := f.request("POST", "/review/collection", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("link refused: %d %s", w.Code, w.Body.String())
	}
	if !reflect.DeepEqual(stores, []string{"CN", "HK", "TW", "GB"}) {
		t.Fatalf("requests = %v", stores)
	}
	page = f.request("GET", "/review/collection?id=1", "", "").Body.String()
	if !strings.Contains(page, "GB: not listed") {
		t.Fatal("linked storefront outcome missing")
	}
}
