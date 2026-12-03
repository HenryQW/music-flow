package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionSearchReturn(t *testing.T) {
	handler := matchHistoryFixture(t, true)
	request := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	search := request("/versions?q=Synthetic&before=100")
	link := `/versions?id=1&amp;q=Synthetic&amp;from=100`
	if search.Code != http.StatusOK || !strings.Contains(search.Body.String(), `href="`+link+`">Synthetic.flac · Job 1</a>`) {
		t.Fatalf("legacy search result lost its version link: %d", search.Code)
	}
	detail := request("/versions?id=1&q=Synthetic&from=100")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `href="/versions?q=Synthetic&amp;before=100">Return to search results</a>`) {
		t.Fatalf("search return was lost: %d", detail.Code)
	}
	for _, path := range []string{"/versions?from=3&q=x", "/versions?id=1&from=0&q=x", "/versions?id=1&from=3"} {
		if w := request(path); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", path, w.Code)
		}
	}
}
