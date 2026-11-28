package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestEnglishReviewSearch(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	previous := http.DefaultTransport
	transport := &http.Transport{}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = previous; transport.CloseIdleConnections() }()
	var stores []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stores = append(stores, r.URL.Query().Get("country"))
		if r.URL.Query().Get("term") != "漢字 café Artist" {
			t.Errorf("unexpected query: %s", r.URL)
		}
		if r.URL.Query().Get("country") == "US" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		fmt.Fprint(w, collectionReselectBody)
	}))
	defer provider.Close()
	f.store.Catalogue.Base = provider.URL
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "English search hint: United States (US), United Kingdom (GB)") || strings.Contains(page, `value="english" selected`) {
		t.Fatal("explicit English hint missing or selected by default")
	}
	form := classicalApprovalForm(t, page)
	form.Set("store", "english")
	form.Set("by", "artist")
	form.Set("lookup", "find")
	form.Set("match_title", "漢字 café")
	form.Set("match_artist", "Artist")
	response := f.request("POST", "/review/lookup", form.Encode(), "")
	if response.Code != http.StatusOK {
		t.Fatalf("search rejected: %d %s", response.Code, response.Body.String())
	}
	page = response.Body.String()
	if !reflect.DeepEqual(stores, []string{"US", "GB"}) || !strings.Contains(page, "US — empty; GB — candidates returned") || !strings.Contains(page, `value="english" selected`) {
		t.Fatal("search order or outcomes missing", stores)
	}
	j, err := f.store.Get(1)
	if err != nil || j.Selected != nil || j.Approved != nil || j.State != "review" {
		t.Fatal("search granted authority", err)
	}
}
