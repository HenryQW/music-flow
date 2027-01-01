package web

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApproveAndReviewNext(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	// Exercise ordinary manual review with catalogue matching stopped.
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	next := f.job
	next.ID, next.Source, next.RecordingSearch = 2, "second/Next.flac", nil
	if err := os.Mkdir(filepath.Join(f.store.InputPath, "second"), 0700); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(f.store.InputPath, f.job.Source))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.store.InputPath, next.Source), content, 0600); err != nil {
		t.Fatal(err)
	}
	saveArrivalWebJob(t, f, next, true)
	skip := next
	skip.ID, skip.Source, skip.State = 3, "skip.flac", "skipped"
	saveArrivalWebJob(t, f, skip, true)
	held := next
	held.ID, held.Source = 4, "held.flac"
	saveArrivalWebJob(t, f, held, true)
	var body []byte
	if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=4").Scan(&body); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(4,?, '')`, fmt.Sprintf("%x", sha256.Sum256(body))); err != nil {
		t.Fatal(err)
	}
	// Warm the list, then change a cached review before the first approval.
	if w := f.request("GET", "/review", "", ""); w.Code != 200 || strings.Contains(w.Body.String(), held.Source) {
		t.Fatal("Review cannot be read, or lists the song on hold", w.Code)
	}
	if list := f.request("GET", "/jobs?state=held", "", "").Body.String(); !strings.Contains(list, held.Source) || !strings.Contains(list, "Review capacity hold</strong>") || strings.Contains(list, "Check and retry") {
		t.Fatal("the list of held songs names an action that this hold does not have")
	}
	skip.State = "review"
	saveArrivalWebJob(t, f, skip, false)
	skip.State = "skipped"
	saveArrivalWebJob(t, f, skip, false)
	for _, id := range []int64{1, 2} {
		page := f.request("GET", fmt.Sprintf("/review?id=%d", id), "", "").Body.String()
		if !strings.Contains(page, `formaction="/approve/next"`) || strings.Contains(page, `name="accept"`) {
			t.Fatal("approval button missing or retired checkbox rendered")
		}
		form := classicalApprovalForm(t, page)
		form.Set("note", "Confirmed against the synthetic source")
		form.Set("designation:COMMENT", "uncertain")
		if w := f.request("POST", "/approve/next", form.Encode(), ""); w.Code != 400 || w.Header().Get("Location") != "" {
			t.Fatal("advanced without import confirmation", w.Code)
		}
		form.Set("complete", "yes")
		if id == 2 { // An older form can still contain the retired checkboxes.
			for _, key := range []string{"accept", "classification_accept", "confirm_itunes_artist", "lrclib_consent"} {
				form.Set(key, "yes")
			}
		}
		w := f.request("POST", "/approve/next", form.Encode(), "")
		dest, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if w.Code != 303 || !strings.Contains(dest.Query().Get("notice"), fmt.Sprintf("queued song %d", id)) {
			t.Fatalf("approval %d status %d location %s: %s", id, w.Code, dest, w.Body.String())
		}
		if id == 1 && (dest.Path != "/review" || dest.Query().Get("id") != "2") {
			t.Fatal("wrong next track", dest)
		}
		if id == 2 && (dest.Path != "/jobs" || dest.Fragment != "job-2") {
			t.Fatal("wrong final destination", dest)
		}
		if id == 1 {
			j, err := f.store.Get(next.ID)
			if err != nil || j.State != "review" || j.Approved != nil {
				t.Fatal("continuation modified the next track", err)
			}
		}
		if repeat := f.request("POST", "/approve/next", form.Encode(), ""); repeat.Code != 400 || repeat.Header().Get("Location") != "" {
			t.Fatal("stale form advanced", repeat.Code)
		}
	}
}

func TestReviewNextAfterReadingPendingRelease(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	// Exercise ordinary manual review with catalogue matching stopped.
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	form := classicalApprovalForm(t, page)
	form.Set("note", "Confirmed from synthetic evidence")
	form.Set("designation:COMMENT", "uncertain")
	form.Set("complete", "yes")
	form.Set("recording_release", "unsaved <release>")
	w := f.request("POST", "/approve/next", form.Encode(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "unsaved &lt;release&gt;") || !strings.Contains(w.Body.String(), `href="/review/next?id=1&amp;group=manual"`) {
		t.Fatal("missing read-only release input or continuation", w.Code)
	}
	j := f.job
	j.ID, j.Source = 2, "new-after-approval.flac"
	saveArrivalWebJob(t, f, j, true)
	w = f.request("GET", "/review/next?id=1", "", "")
	if w.Code != 303 || w.Header().Get("Location") != "/review?id=2" {
		t.Fatal("receipt missed a later arrival", w.Code, w.Header().Get("Location"))
	}
}
