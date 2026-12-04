package web

import (
	"bytes"
	"fmt"
	"html"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestSelectedCoverArtWebReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	calls := 0
	old := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		redirect := func(status int, location string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Location": {location}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		file := "mbid-" + mbRelease + "-123.png"
		switch calls {
		case 1:
			body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":123,"approved":true,"front":true,"back":false,"types":["Front"],"comment":""}]}`, mbRelease)
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		case 2:
			return redirect(307, "https://archive.org/download/mbid-"+mbRelease+"/"+file)
		case 3:
			return redirect(302, "https://ia800100.us.archive.org/12/items/mbid-"+mbRelease+"/"+file)
		case 4:
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: int64(imageData.Len()), Body: io.NopCloser(bytes.NewReader(imageData.Bytes())), Request: r}, nil
		default:
			t.Fatal("unexpected request", r.URL)
			return nil, nil
		}
	})
	defer func() { http.DefaultTransport = old }()
	page := f.request("GET", "/review/recordings/cover-art?id=1", "", "")
	values := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "binding", "action"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
		if len(m) != 2 {
			t.Fatal("missing listing field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	if w := f.request("POST", "/review/recordings/cover-art", values.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/recordings/cover-art?id=1", "", "")
	if !strings.Contains(page.Body.String(), "Written rights basis to retain this image") {
		t.Fatal("rights field missing")
	}
	for _, key := range []string{"csrf", "id", "revision", "binding"} {
		matches := regexp.MustCompile(`name="`+key+`" value="([^"]*)"`).FindAllStringSubmatch(page.Body.String(), -1)
		values.Set(key, html.UnescapeString(matches[len(matches)-1][1]))
	}
	values.Set("action", "request")
	values.Set("image", "123")
	values.Set("edition", "Synthetic exact edition")
	values.Set("rights", "")
	if w := f.request("POST", "/review/recordings/cover-art/selected", values.Encode(), ""); w.Code != 400 || calls != 1 {
		t.Fatal("missing rights dispatched", w.Code, calls)
	}
	values.Set("rights", "Synthetic rights <basis>")
	if w := f.request("POST", "/review/recordings/cover-art/selected", values.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/recordings/cover-art?id=1", "", "")
	if !strings.Contains(page.Body.String(), "Synthetic rights &lt;basis&gt;") {
		t.Fatal("saved evidence missing or unescaped")
	}
	if !strings.Contains(page.Body.String(), "Written rights basis to embed this exact image") {
		t.Fatal("embedding form missing")
	}
	authorize := url.Values{}
	// The page has several forms with this action; select the authorization form.
	for _, key := range []string{"csrf", "id", "revision", "digest"} {
		matches := regexp.MustCompile(`name="`+key+`" value="([^"]*)"`).FindAllStringSubmatch(page.Body.String(), -1)
		if len(matches) == 0 {
			t.Fatal("missing authorization field", key)
		}
		authorize.Set(key, html.UnescapeString(matches[len(matches)-1][1]))
	}
	authorize.Set("action", "authorize")
	authorize.Set("embed", "")
	if w := f.request("POST", "/review/recordings/cover-art/selected", authorize.Encode(), ""); w.Code != 400 {
		t.Fatal("missing embedding basis accepted", w.Code)
	}
	authorize.Set("embed", "Synthetic embedding rights")
	authorize.Set("digest", "wrong")
	if w := f.request("POST", "/review/recordings/cover-art/selected", authorize.Encode(), ""); w.Code != 400 {
		t.Fatal("wrong digest accepted", w.Code)
	}
	digest := regexp.MustCompile(`name="digest" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
	authorize.Set("digest", digest[1])
	if w := f.request("POST", "/review/recordings/cover-art/selected", authorize.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	img := f.request("GET", "/review/recordings/cover-art/image?id=1", "", "")
	if img.Code != 200 || img.Header().Get("Content-Type") != "image/png" || !bytes.Equal(img.Body.Bytes(), imageData.Bytes()) {
		t.Fatal("wrong staged preview", img.Code)
	}
	page = f.request("GET", "/review?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Synthetic rights &lt;basis&gt;") {
		t.Fatal("approval did not disclose selected image", page.Code)
	}
	f.cookies = nil
	if img = f.request("GET", "/review/recordings/cover-art/image?id=1", "", ""); img.Code != 303 {
		t.Fatal("image preview was not protected", img.Code)
	}
}
