package web

import (
	"strings"
	"testing"
)

func TestJobsNamesTheJobThatBlocksPublication(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	jobs := func() string {
		w := f.request("GET", "/jobs", "", "")
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if strings.Contains(jobs(), "New publications wait") {
		t.Fatal("Jobs reports a wait without a journal")
	}
	if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(body, '$.State', 'held', '$.Pending', json('{"Directory":".staging/job-1-synthetic"}')) WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if page := jobs(); !strings.Contains(page, "New publications wait") || !strings.Contains(page, `href="/jobs?around=1#job-1"`) {
		t.Error("Jobs does not name the job that blocks publication")
	}
	if _, err := f.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash, cause) VALUES(1, 'invalid', '')`); err != nil {
		t.Fatal(err)
	}
	if page := jobs(); !strings.Contains(page, "changed after the hold was created") || strings.Contains(page, `action="/retry"`) {
		t.Error("Jobs does not show the changed hold as held")
	}
}
