package web

import (
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestEditionReusePaddedStoredForms(t *testing.T) {
	for _, action := range []string{"save", "preview", "approve", "discard"} {
		t.Run(action, func(t *testing.T) {
			f, _, j := editionWebFixture(t)
			v := editionWebForm(t, f, j)
			path := "/review/edition"
			method := "POST"
			if action == "approve" || action == "discard" {
				if w := f.request("POST", path, v.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code, w.Body.String())
				}
				j, _ = f.store.Get(j.ID)
				if action == "approve" {
					v = classicalApprovalForm(t, f.request("GET", "/review?id=2", "", "").Body.String())
					v.Set("complete", "yes")
					v.Set("accept", "yes")
					v.Set("note", "Independent recording/performance")
					path = "/approve"
				} else {
					v = url.Values{"csrf": v["csrf"], "id": {fmt.Sprint(j.ID)}, "revision": {fmt.Sprint(j.Revision)}, "source": {j.SourceHash}, "token": {j.EditionReuseDiscardToken()}, "action": {"discard"}, "consent": {"yes"}}
				}
			}
			if action == "preview" {
				path = "/review/edition?id=2"
				method = "GET"
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.FutureEvidence',json(?)) WHERE id=?", `{"note":"unknown evidence must remain"}`, j.ID); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw += strings.Repeat(" ", flow.MaxInitialRecordBytes+1-len(raw))
			if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			before := editionWebState(t, f)
			w := f.request(method, path, v.Encode(), "")
			if action == "discard" {
				if w.Code != 303 {
					t.Fatal("explicit earlier-token recovery discard failed", w.Code, w.Body.String())
				}
				var future string
				if err := f.db.QueryRow("SELECT json_extract(body,'$.FutureEvidence.note') FROM jobs WHERE id=?", j.ID).Scan(&future); err != nil || future != "unknown evidence must remain" {
					t.Fatal("discard lost unknown job evidence", err)
				}
				got, _ := f.store.Get(j.ID)
				if len(got.DraftEditionReuse) > 0 || got.Approved != nil {
					t.Fatal("discard retained draft or approved source")
				}
			} else {
				message := "524288 stored bytes"
				if action == "preview" {
					message = "no current edition-only draft can be recovered"
				}
				if w.Code != 400 || !strings.Contains(w.Body.String(), message) || !reflect.DeepEqual(before, editionWebState(t, f)) {
					t.Fatal("oversized recipient bypassed protected form admission", w.Code, w.Body.String())
				}
			}
			if f.provider.calls != 0 {
				t.Fatal("capacity check contacted provider")
			}
		})
	}
}
