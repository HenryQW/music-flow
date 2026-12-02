package web

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestSavePrimaryNavigationPreservesCompletedBatch(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	input := flow.ApprovalInput{Metadata: f.job.Proposed, Note: "Batch identity evidence", IdentifierNote: "Optional tag evidence", ImportComplete: true, Profile: 1}
	input.Metadata.Designated = map[string]string{"COMMENT": "uncertain"}
	if err := f.store.PrepareInitial(f.job.ID, f.job.Revision, f.job.SourceHash, f.store.Settings().Priority, input, true); err != nil {
		t.Fatal(err)
	}
	before, err := f.store.Get(f.job.ID)
	if err != nil || before.InitialReview == nil {
		t.Fatal("batch review missing", err)
	}
	v := primarySaveForm(t, f)
	if v.Get("initial_note") != "Batch identity evidence" || v.Get("note") != "" {
		t.Fatalf("batch and personal notes: %q / %q", v.Get("initial_note"), v.Get("note"))
	}
	v.Set("save_primary", "date:"+v.Get("save_primary"))
	w := f.request("POST", "/review/save-primary", v.Encode(), "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/review/date?id=1"`) {
		t.Fatalf("navigation: %d %q", w.Code, w.Header().Get("Location"))
	}
	after, err := f.store.Get(f.job.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("navigation changed completed review", err)
	}
	v.Set("initial_note", "Unsaved batch edit")
	w = f.request("POST", "/review/save-primary", v.Encode(), "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Unsaved batch edit") || !strings.Contains(w.Body.String(), `href="/review/date?id=1"`) {
		t.Fatalf("unsaved batch note lost: %d", w.Code)
	}
	after, err = f.store.Get(f.job.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("unsaved batch note changed review", err)
	}
}
