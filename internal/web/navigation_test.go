package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVersionHistoryRejectsInvalidCursor(t *testing.T) {
	handler := matchHistoryFixture(t, true)
	request := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	for _, path := range []string{"/versions?from=3&q=x", "/versions?id=1&from=0&q=x", "/versions?id=1&from=3"} {
		if w := request(path); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", path, w.Code)
		}
	}
}
