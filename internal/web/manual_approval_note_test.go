package web

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestManualApprovalWithoutIdentityNote(t *testing.T) {
	for _, tc := range []struct {
		name, path, draft, submitted, want string
		includeNote                        bool
	}{
		{"approve omitted", "/approve", "", "", "", false},
		{"next blank", "/approve/next", "", "", "", true},
		{"saved draft", "/approve", "Previously saved evidence", "", "Previously saved evidence", false},
		{"saved draft with blank field", "/approve", "Previously saved evidence", "", "Previously saved evidence", true},
		{"explicit note", "/approve", "Previous draft", "Explicit evidence", "Explicit evidence", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			f.job.DraftNote = tc.draft
			saveArrivalWebJob(t, f, f.job, false)
			page := f.request("GET", "/review?id=1", "", "")
			form := classicalApprovalForm(t, page.Body.String())
			form.Del("note")
			if tc.includeNote {
				form.Set("note", tc.submitted)
			}
			form.Set("designation:COMMENT", "uncertain")
			form.Set("complete", "yes")
			before := time.Now().UTC().Add(-time.Second)
			w := f.request("POST", tc.path, form.Encode(), "")
			if w.Code != 303 {
				t.Fatalf("approval: %d %s", w.Code, w.Body.String())
			}
			job, err := f.store.Get(f.job.ID)
			if err != nil || job.State != "queued" || job.ApprovalNote != tc.want || job.Approved == nil {
				t.Fatalf("approval state: %+v, %v", job, err)
			}
			events, err := f.store.History(job.ID)
			if err != nil || len(events) == 0 {
				t.Fatalf("history: %v", err)
			}
			last := events[len(events)-1]
			if last.Time.Before(before) || last.State != "queued" || !strings.Contains(last.Message, "Explicit manual approval saved") {
				t.Fatalf("approval history: %+v", last)
			}
		})
	}
}

func TestManualApprovalRejectsRepeatedNote(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	form := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	form.Set("complete", "yes")
	form["note"] = []string{"first", "second"}
	w := f.request("POST", "/approve", form.Encode(), "")
	if w.Code != 400 {
		t.Fatalf("repeated note accepted: %d", w.Code)
	}
	job, err := f.store.Get(f.job.ID)
	if err != nil || job.Approved != nil {
		t.Fatalf("repeated note changed approval: %v", err)
	}
}

func TestOrdinaryReviewActionKeepsOmittedDraftNote(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.DraftNote = "Earlier written evidence"
	saveArrivalWebJob(t, f, f.job, false)
	form := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	form.Del("note")
	w := f.request("POST", "/review/lyrics", form.Encode(), "")
	if w.Code != 303 {
		t.Fatalf("review action: %d %s", w.Code, w.Body.String())
	}
	job, err := f.store.Get(f.job.ID)
	if err != nil || job.DraftNote != "Earlier written evidence" {
		t.Fatalf("draft evidence lost: %q, %v", job.DraftNote, err)
	}
}

func TestOrdinaryReviewFieldsAllowOmittedNote(t *testing.T) {
	form := url.Values{"csrf": {"token"}, "id": {"1"}, "revision": {"1"}}
	for _, key := range flow.Core {
		form.Set(key, "value")
	}
	r := httptest.NewRequest("POST", "/review/recordings", nil)
	r.PostForm = form
	if err := recordingObservationFields(r, ""); err != nil {
		t.Fatal(err)
	}
	form["note"] = []string{"first", "second"}
	if err := recordingObservationFields(r, ""); err == nil {
		t.Fatal("repeated note accepted")
	}
}
