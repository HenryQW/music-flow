package web

import (
	"bytes"
	"html/template"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestStandaloneNavigation(t *testing.T) {
	for _, tc := range []struct{ file, root string }{
		{"edition_reuse", "edition-reuse"},
		{"edition_reuse", "edition-discard-recovery"},
		{"partial_identifier_review", "partial-identifier-review"},
		{"recording_release_links", "recording-release-links"},
		{"recording_cover_art", "recording-cover-art"},
		{"recording_genres", "recording-genres"},
		{"wrong_match", "wrong-match-page"},
	} {
		t.Run(tc.root, func(t *testing.T) {
			tmpl, err := template.New("test").Funcs(template.FuncMap{"join": strings.Join}).ParseFiles("templates/navigation.html", "templates/"+tc.file+".html")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tmpl.Parse(`{{define "recording-identity-evidence"}}{{end}}{{define "recording-identity-native-response"}}{{end}}`); err != nil {
				t.Fatal(err)
			}
			for _, anonymous := range []bool{false, true} {
				var out bytes.Buffer
				if err := tmpl.ExecuteTemplate(&out, tc.root, Page{CSRF: "token<&", NoSignIn: anonymous}); err != nil {
					t.Fatal(err)
				}
				body := out.String()
				for _, want := range []string{`href="#main"`, `<main id="main"`, `aria-label="Main"`, `href="/releases"`, `href="/versions"`} {
					if !strings.Contains(body, want) {
						t.Errorf("missing %s", want)
					}
				}
				if strings.Count(body, `<main `) != 1 || strings.Count(body, `aria-label="Main"`) != 1 || strings.Contains(body, "<script") {
					t.Error("unexpected landmarks or scripts")
				}
				if strings.Contains(body, `action="/logout"`) == anonymous || !anonymous && !strings.Contains(body, `value="token&lt;&amp;"`) {
					t.Error("sign-in mode or logout token was not preserved")
				}
				depth := 0
				for _, tag := range regexp.MustCompile(`</?form(?:\s[^>]*)?>`).FindAllString(body, -1) {
					if strings.HasPrefix(tag, "</") {
						depth--
					} else {
						depth++
					}
					if depth < 0 || depth > 1 {
						t.Error("nested or unbalanced forms")
					}
				}
				if depth != 0 {
					t.Error("unbalanced forms")
				}
			}
		})
	}
}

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
