package web

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// Model the response boundary after a successful preview and an intervening
// saved review. The submitted recording note forces the non-redirect path.
func TestSearchVariantSuccessfulPreviewCannotHideConcurrentSavedReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	v := variantPreviewForm(t, f)
	v.Set("recording_identity_note", "Pending recording evidence")
	r := httptest.NewRequest(http.MethodPost, "/review/search-variant/preview", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, templates: template.Must(template.New("page").Parse("editable old form"))}
	w := httptest.NewRecorder()
	var saved *flow.InitialReview
	server.reviewRevisionStep(w, r, "test", "/review?id=%d#search-variant-preview", func(id int64, rev int, draft map[string]string) (int, error) {
		req := flow.SearchVariantRequest{Store: r.PostForm.Get("store"), By: r.PostForm.Get("by"), Direction: r.PostForm.Get("variant_direction"), Fields: map[string]flow.SearchVariantField{"TITLE": {Chinese: true, Evidence: r.PostForm.Get("variant_title_evidence")}}}
		if err := f.store.PreviewSearchVariant(r.Context(), id, rev, draft, req); err != nil {
			t.Fatal("preview", err)
		}
		j, err := f.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		input := flow.ApprovalInput{Metadata: j.Proposed, Note: "Saved identity evidence", IdentifierNote: "Saved identifier evidence", ImportComplete: true, Profile: 7}
		if err := f.store.PrepareInitial(id, j.Revision, j.SourceHash, f.store.Settings().Priority, input, true); err != nil {
			t.Fatal("prepare initial review", err)
		}
		j, err = f.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		saved = j.InitialReview
		return rev, nil
	})
	j, err := f.store.Get(1)
	if err != nil || saved == nil || !reflect.DeepEqual(saved, j.InitialReview) {
		t.Fatal("saved review changed", err)
	}
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "saved complete review") || strings.Contains(w.Body.String(), "editable old form") {
		t.Fatalf("response hid a concurrently saved review: %d %s", w.Code, w.Body.String())
	}
}
