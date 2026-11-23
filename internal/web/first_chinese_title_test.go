package web

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestFirstChineseTitleFormRejectsAmbiguousControls(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		form       url.Values
	}{
		{"duplicate revision", "/review/convert-title", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2", "3"}, "action": {"save"}, "accept": {"yes"}}},
		{"query override", "/review/convert-title?id=2", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}}},
		{"unknown control", "/review/convert-title", url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"2"}, "action": {"save"}, "accept": {"yes"}, "other": {"yes"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if _, _, err := firstChineseFields(r); err == nil {
				t.Fatal("accepted ambiguous conversion decision")
			}
		})
	}
}
