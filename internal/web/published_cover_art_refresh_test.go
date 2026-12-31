package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestPublishedCoverArtRefreshWeb(t *testing.T) {
	f, calls := publishedArtistWeb(t, false)
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	art := &flow.SelectedCoverArt{Source: j.Source, SourceHash: j.SourceHash, OwnerID: j.ID, Release: mbRelease, ImageID: "123", Status: "staged", EditionEvidence: "Edition <evidence>", RightsBasis: "Rights <basis>", RetentionAuthorized: true, EmbedBasis: "Embedding", EmbedSHA256: "digest", Width: 2, Height: 2, Bytes: 32, SHA256: "digest"}
	j.Approved.ArtworkSHA256, j.Approved.ArtworkBytes = art.SHA256, art.Bytes
	j.Approved.CoverArt = art
	j.CoverArtRefresh = &flow.PublishedCoverArtRefresh{Number: 1, Revision: j.Revision, Old: art, New: art}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/refresh?id=1", "", "")
	if page.Code != 200 {
		t.Fatal(page.Code, page.Body.String())
	}
	for _, want := range []string{"Edition &lt;evidence&gt;", "Rights &lt;basis&gt;", "/refresh/cover-art/old?id=1", "/refresh/cover-art/new?id=1", "Use Rebuild in Songs"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Fatal("missing", want)
		}
	}
	preview := artistRefreshWebForm(t, page.Body.String(), "/refresh/cover-art/preview")
	apply := artistRefreshWebForm(t, page.Body.String(), "/refresh/cover-art/apply")
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/refresh/cover-art/preview", preview},
		{"/refresh/cover-art/apply", apply},
	} {
		for _, key := range []string{"id", "revision", "csrf"} {
			bad, _ := url.ParseQuery(tc.form.Encode())
			bad.Add(key, bad.Get(key))
			if w := f.request("POST", tc.path, bad.Encode(), ""); w.Code != 400 {
				t.Fatalf("%s repeated %s: %d", tc.path, key, w.Code)
			}
		}
		bad, _ := url.ParseQuery(tc.form.Encode())
		bad.Set("unexpected", "value")
		if w := f.request("POST", tc.path, bad.Encode(), ""); w.Code != 400 {
			t.Fatalf("unexpected field: %d", w.Code)
		}
		if w := f.request("POST", tc.path+"?id=1", tc.form.Encode(), ""); w.Code != 400 {
			t.Fatalf("query field: %d", w.Code)
		}
		if w := f.request("POST", tc.path, tc.form.Encode(), "https://foreign.example"); w.Code != 403 {
			t.Fatalf("foreign origin: %d", w.Code)
		}
	}
	for _, path := range []string{"/refresh/cover-art/old?id=1&revision=1", "/refresh/cover-art/new?id=1&revision=1&preview=1&extra=1", "/refresh/cover-art/old?id=1&id=1&revision=1&preview=1"} {
		if w := f.request("GET", path, "", ""); w.Code != 400 {
			t.Fatalf("invalid image query: %d", w.Code)
		}
	}
	f.cookies = nil
	if w := f.request("GET", "/refresh/cover-art/old?id=1&revision=1&preview=1", "", ""); w.Code != 303 {
		t.Fatalf("unprotected image: %d", w.Code)
	}
	if w := f.request("POST", "/refresh/cover-art/apply", apply.Encode(), ""); w.Code != 401 {
		t.Fatalf("unprotected apply: %d", w.Code)
	}
	if *calls != 0 {
		t.Fatal("rejected request contacted provider")
	}
}

func TestPublishedCoverArtRefreshWebPath(t *testing.T) {
	f, _ := publishedArtistWeb(t, false)
	makeImage := func(c color.RGBA) []byte {
		t.Helper()
		var b bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.SetRGBA(0, 0, c)
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	old := makeImage(color.RGBA{R: 255, A: 255})
	fresh := makeImage(color.RGBA{B: 255, A: 255})
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.db.Exec("INSERT INTO selected_cover_art(job, body) VALUES(?, ?)", j.ID, old)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	art := &flow.SelectedCoverArt{Source: j.Source, SourceHash: j.SourceHash, OwnerID: j.ID, BlobID: blob, Release: mbRelease, ImageID: "123", Binding: "saved", Status: "staged", EditionEvidence: "Exact edition", RightsBasis: "Item rights", RetentionAuthorized: true, EmbedBasis: "Embedding rights", EmbedSHA256: fmt.Sprintf("%x", sha256.Sum256(old)), Format: "png", Width: 2, Height: 2, Bytes: len(old), SHA256: fmt.Sprintf("%x", sha256.Sum256(old))}
	j.Approved.CoverArt, j.Approved.ArtworkSHA256, j.Approved.ArtworkBytes = art, art.SHA256, art.Bytes
	raw, _ := json.Marshal(j)
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	prior := http.DefaultTransport
	calls := 0
	http.DefaultTransport = titleIdentityWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		base := "mbid-" + mbRelease + "/mbid-" + mbRelease + "-123.png"
		headers := http.Header{}
		status := http.StatusOK
		var body io.Reader = bytes.NewReader(fresh)
		switch calls {
		case 1:
			status = http.StatusTemporaryRedirect
			headers.Set("Location", "https://archive.org/download/"+base)
		case 2:
			status = http.StatusFound
			headers.Set("Location", "https://ia800100.us.archive.org/12/items/"+base)
		case 3:
			headers.Set("Content-Type", "image/png")
		default:
			t.Fatal("unexpected archive request", r.URL)
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(body), Request: r}, nil
	})
	defer func() { http.DefaultTransport = prior }()
	page := f.request("GET", "/refresh?id=1", "", "")
	preview := artistRefreshWebForm(t, page.Body.String(), "/refresh/cover-art/preview")
	if w := f.request("POST", "/refresh/cover-art/preview", preview.Encode(), ""); w.Code != 400 || calls != 0 {
		t.Fatal("missing retention permission", w.Code, calls)
	}
	preview.Set("retention", "New retention rights")
	if w := f.request("POST", "/refresh/cover-art/preview", preview.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/refresh?id=1", "", "")
	j, _ = f.store.Get(1)
	if j.CoverArtRefresh == nil || calls != 3 {
		t.Fatal("missing preview", calls)
	}
	for _, v := range []struct {
		which string
		data  []byte
	}{{"old", old}, {"new", fresh}} {
		url := fmt.Sprintf("/refresh/cover-art/%s?id=1&revision=%d&preview=%d", v.which, j.Revision, j.CoverArtRefresh.Number)
		w := f.request("GET", url, "", "")
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), v.data) || w.Header().Get("Content-Type") != "image/png" {
			t.Fatal(v.which, w.Code)
		}
	}
	if !strings.Contains(page.Body.String(), fmt.Sprintf("%x", sha256.Sum256(old))) || !strings.Contains(page.Body.String(), fmt.Sprintf("%x", sha256.Sum256(fresh))) {
		t.Fatal("missing digests")
	}
	apply := artistRefreshWebForm(t, page.Body.String(), "/refresh/cover-art/apply")
	if w := f.request("POST", "/refresh/cover-art/apply", apply.Encode(), ""); w.Code != 400 {
		t.Fatal("missing embedding permission", w.Code)
	}
	apply.Set("embed", "New embedding rights")
	wrong, _ := url.ParseQuery(apply.Encode())
	wrong.Set("digest", fmt.Sprintf("%x", sha256.Sum256(old)))
	if w := f.request("POST", "/refresh/cover-art/apply", wrong.Encode(), ""); w.Code != 400 {
		t.Fatal("old digest accepted", w.Code)
	}
	if w := f.request("POST", "/refresh/cover-art/apply", apply.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, _ = f.store.Get(1)
	if j.State != "published" || j.Approved.ArtworkSHA256 != fmt.Sprintf("%x", sha256.Sum256(fresh)) {
		t.Fatal("apply queued or lost artwork")
	}
}
