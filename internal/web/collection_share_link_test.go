package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCollectionShareLinkDiscovery(t *testing.T) {
	for _, tc := range []struct{ link, store, album string }{
		{"https://music.apple.com/us/album/efecto/1622045624", "US", "1622045624"},
		{"https://music.apple.com/us/album/1622045624", "US", "1622045624"},
		{"https://music.apple.com/us/album/efecto/1622045624?uo=4", "US", "1622045624"},
		{"https://music.apple.com/us/album/efecto/1622045624?i=1622045954&uo=4", "US", "1622045624"},
		{"https://music.apple.com/us/album/efecto/1622045624?i=1622045954", "US", "1622045624"},
		{"https://music.apple.com/tw/album/%E5%A4%AA%E9%99%BD%E4%B9%8B%E5%AD%90/1622045624", "TW", "1622045624"},
		{"https://music.apple.com/jp/album/日本語/1622045624", "JP", "1622045624"},
	} {
		t.Run(tc.link, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			var calls atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.RequestURI() != "/lookup?country="+tc.store+"&entity=song&id="+tc.album+"&limit=200" {
					t.Errorf("unexpected provider request: %s", r.URL.RequestURI())
				}
				fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionId":1622045624,"collectionName":"Album","artistName":"Credit","trackCount":1},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":1622045624,"trackName":"Title","artistName":"Artist","collectionName":"Album","discNumber":1,"trackNumber":1}]}`)
			}))
			defer provider.Close()
			previous := http.DefaultTransport
			transport := &http.Transport{}
			http.DefaultTransport = transport
			defer func() { http.DefaultTransport = previous; transport.CloseIdleConnections() }()
			f.store.Catalogue.Base = provider.URL
			original, _ := f.store.Get(1)
			page := f.request("GET", "/review/collection?id=1", "", "").Body.String()
			if !strings.Contains(page, "does not select or verify a song") {
				t.Fatal("song identifier limitation is missing")
			}
			v := collectionWebForm(t, f)
			v.Set("store", tc.store)
			v.Set("collection", tc.link)
			withoutConsent := v.Get("consent")
			v.Del("consent")
			if w := f.request("POST", "/review/collection", v.Encode(), ""); w.Code != http.StatusBadRequest || calls.Load() != 0 {
				t.Fatal("link bypassed lookup consent", w.Code)
			}
			v.Set("consent", withoutConsent)
			if w := f.request("POST", "/review/collection", v.Encode(), ""); w.Code != http.StatusSeeOther {
				t.Fatal("link discovery failed", w.Code, w.Body.String())
			}
			current, _ := f.store.Get(1)
			if calls.Load() != 1 || current.Lookup.CollectionID != 1622045624 || current.Lookup.Store != tc.store || current.Selected != nil || current.Approved != nil || !reflect.DeepEqual(current.RecordingSearch, original.RecordingSearch) {
				t.Fatal("link changed lookup identity, consent, or existing evidence")
			}
			if w := f.request("POST", "/review/collection", v.Encode(), ""); w.Code != http.StatusBadRequest || calls.Load() != 1 {
				t.Fatal("stale link form reached provider", w.Code)
			}
		})
	}
}

func TestCollectionShareLinkRejectsUntrustedInput(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	original, _ := f.store.Get(1)
	v := collectionWebForm(t, f)
	v.Set("store", "US")
	for _, link := range []string{
		"http://music.apple.com/us/album/efecto/20",
		"https://music.apple.com.evil.test/us/album/efecto/20",
		"https://evil.test@music.apple.com/us/album/efecto/20",
		"https://music.apple.com:443/us/album/efecto/20",
		"https://music.apple.com/gb/album/efecto/20",
		"https://music.apple.com/US/album/efecto/20",
		"https://music.apple.com/us/album/efecto/20/",
		"https://music.apple.com/us/song/efecto/20",
		"https://music.apple.com/us/album//20",
		"https://music.apple.com/us/album/e%66ecto/20",
		"https://music.apple.com/us/album/%2F/20",
		"https://music.apple.com/us/album/%FF/20",
		"https://music.apple.com/us/album/%E2%80%AE/20",
		"https://music.apple.com/us/album/%E2%80%A8/20",
		"https://music.apple.com/us/album/\u2028/20",
		"https://music.apple.com/us/album/%EF%BC%8F/20",
		"https://music.apple.com/us/album/／/20",
		"https://music.apple.com/us/album/" + strings.Repeat("a", 2048) + "/20",
		"https://music.apple.com/us/album/efecto/%32%30",
		"https://music.apple.com/us/album/efecto/0",
		"https://music.apple.com/us/album/efecto/020",
		"https://music.apple.com/us/album/020",
		"https://music.apple.com/us/album/20/",
		"https://music.apple.com/us/album/20?other=1",
		"https://music.apple.com/us/album/20?uo=5",
		"https://music.apple.com/us/album/20?uo=4&other=1",
		"https://music.apple.com/us/album/efecto/9223372036854775808",
		"https://music.apple.com/us/album/efecto/20?i=0",
		"https://music.apple.com/us/album/efecto/20?i=030",
		"https://music.apple.com/us/album/efecto/20?i=9223372036854775808",
		"https://music.apple.com/us/album/efecto/20?i=30&i=31",
		"https://music.apple.com/us/album/efecto/20?i=30&other=1",
		"https://music.apple.com/us/album/efecto/20?%69=30",
		"https://music.apple.com/us/album/efecto/20?i=%33%30",
		"https://music.apple.com/us/album/efecto/20?",
		"https://music.apple.com/us/album/efecto/20#",
	} {
		t.Run(link, func(t *testing.T) {
			v.Set("collection", link)
			w := f.request("POST", "/review/collection", v.Encode(), "")
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "album") {
				t.Fatal("untrusted link accepted or unclear error", w.Code, w.Body.String())
			}
		})
	}
	current, _ := f.store.Get(1)
	if !reflect.DeepEqual(current, original) || f.provider.calls != 0 {
		t.Fatal("rejected link changed saved review or reached a provider")
	}
}
