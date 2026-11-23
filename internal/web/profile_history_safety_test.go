package web

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestHeldInvalidProfileHistoryAndOfflineRepairRefusal(t *testing.T) {
	for _, bad := range []int{-1, len(flow.Profiles)} {
		t.Run(fmt.Sprint(bad), func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if _, err := f.db.Exec(`INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(?, ?, 0, 'review', 'Earlier saved event', ?, '', '')`, f.job.ID, "2026-01-01T00:00:00Z", f.job.Profile); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body, '$.Profile', ?) WHERE id=?", bad, f.job.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.ProcessOne(context.Background()); err != nil {
				t.Fatal(err)
			}
			var old int
			if err := f.db.QueryRow("SELECT profile FROM history WHERE job=? ORDER BY id DESC LIMIT 1", f.job.ID).Scan(&old); err != nil || old != bad {
				t.Fatalf("hold event profile=%d error=%v", old, err)
			}
			input, output := f.store.InputPath, f.store.OutputPath
			f.store.Close()
			if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body, '$.Profile', ?) WHERE id=?", f.job.Profile, f.job.ID); err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(filepath.Dir(input), "data")
			if reopened, err := flow.Open(data, input, output); err == nil {
				reopened.Close()
				t.Fatal("offline edit of held body was accepted")
			} else if !strings.Contains(err.Error(), "held job body does not match its saved digest") {
				t.Fatalf("unexpected offline edit error: %v", err)
			}
			// Fabricate an ordinary held row only for the history test. Deleting a
			// real capacity hold is unsafe and is not a recovery procedure.
			if _, err := f.db.Exec("DELETE FROM edition_capacity_holds WHERE job=?", f.job.ID); err != nil {
				t.Fatal(err)
			}
			s, err := flow.Open(data, input, output)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			f.handler, err = New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
			}
			f.cookies = nil
			page := f.request("GET", "/login", "", "").Body.String()
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)
			if len(token) != 2 {
				t.Fatal("missing login token")
			}
			if w := f.request("POST", "/login", url.Values{"csrf": {token[1]}, "password": {"synthetic-password-for-tests"}}.Encode(), ""); w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			func() {
				defer func() {
					if v := recover(); v != nil {
						t.Errorf("authenticated history panicked: %v", v)
					}
				}()
				w := f.request("GET", "/history?id=1", "", "")
				if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf("Unknown saved profile (%d)", bad)) || !strings.Contains(w.Body.String(), flow.Profiles[f.job.Profile].Summary()) {
					t.Errorf("history omitted saved profiles %d and %d: status=%d body=%s", bad, f.job.Profile, w.Code, w.Body.String())
				}
			}()
			if err := f.db.QueryRow("SELECT profile FROM history WHERE job=? ORDER BY id DESC LIMIT 1", f.job.ID).Scan(&old); err != nil || old != bad {
				t.Errorf("history changed: profile=%d error=%v", old, err)
			}
		})
	}
}
