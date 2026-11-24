package web

import (
	"fmt"
	"html"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestRecordingIdentityApprovalDisplayAndProtection(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			seedNativeIdentityInspection(t, f)
			v := f.form(t)
			w := f.request("POST", "/review/recordings/identity", v.Encode(), "")
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			before, _ := f.store.Get(1)
			if before.RecordingIdentityDraft() == nil {
				t.Fatal("draft not saved")
			}
			history := f.request("GET", "/history?id=1", "", "")
			if history.Code != 200 || !strings.Contains(history.Body.String(), "Recording identity draft: UNAPPROVED") {
				t.Fatal("History hides proposed identity", history.Code)
			}
			actual := classicalApprovalForm(t, w.Body.String())
			actual.Set("complete", "yes")
			actual.Set("accept", "yes")
			path := "/approve"
			if initial {
				path = "/review/initial"
				actual.Set("initial_accept", "yes")
			}
			for _, trial := range []string{"session", "token", "origin", "revision", "repeat", "repeat-identity", "query", "unknown", "processing", "import"} {
				bad, _ := url.ParseQuery(actual.Encode())
				origin := ""
				requestPath := path
				code := 400
				cookies := f.cookies
				switch trial {
				case "session":
					f.cookies = nil
					code = 401
				case "token":
					bad.Set("csrf", "forged")
					code = 403
				case "origin":
					origin = "https://untrusted.invalid"
					code = 403
				case "revision":
					bad.Set("revision", "4")
				case "repeat":
					bad.Add("revision", bad.Get("revision"))
				case "repeat-identity":
					bad["recording_inventory_note"] = []string{"Repeated <one>", "Repeated <two>"}
				case "query":
					requestPath += "?id=1"
				case "unknown":
					bad.Set("unoffered", "Untrusted <field>")
				case "processing":
					if initial {
						bad.Del("initial_accept")
					} else {
						bad.Del("accept")
					}
				case "import":
					bad.Del("complete")
				}
				response := f.request("POST", requestPath, bad.Encode(), origin)
				f.cookies = cookies
				if response.Code != code {
					t.Fatal("identity bypassed independent protected approval", trial, response.Code)
				}
				got, _ := f.store.Get(1)
				if !reflect.DeepEqual(before, got) {
					t.Fatal("rejected approval changed draft", trial)
				}
				if strings.Contains(response.Body.String(), "Source <performance>") {
					t.Fatal("unescaped evidence")
				}
				if regexp.MustCompile(`id="recording-(identity|edition)-accept"[^>]*\bchecked\b`).MatchString(response.Body.String()) {
					t.Fatal("identity consent restored")
				}
			}
			w = f.request("POST", path, actual.Encode(), "")
			want := 303
			if initial {
				want = 200
			}
			if w.Code != want {
				t.Fatal("valid saved draft did not promote", w.Code)
			}
			if initial {
				j, _ := f.store.Get(1)
				n, err := f.store.PreviewInitial(map[int64]int{j.ID: j.Revision})
				if err != nil {
					t.Fatal(err)
				}
				detail := f.request("GET", fmt.Sprintf("/initial/member?preview=%d&member=0", n), "", "")
				body := detail.Body.String()
				for _, text := range []string{"Proposed recording and edition identity, not approved for processing", "Original MusicBrainz release response", "&lt;script&gt;bad&lt;/script&gt;", "Complete frozen recording identity evidence", html.EscapeString(v.Get("recording_identity_note")), html.EscapeString(v.Get("recording_edition_reference")), before.SourceHash, "Saved &lt;recording&gt;", "Position", "1000"} {
					// JSON escapes catalogue angle brackets while human evidence has native text.
					if text == "Saved &lt;recording&gt;" {
						text = `Saved \u003crecording\u003e`
					}
					if detail.Code != 200 || !strings.Contains(body, text) {
						t.Fatal("frozen initial detail lost identity evidence", text, detail.Code)
					}
				}
				if strings.Contains(body, "Source <performance>") || !strings.Contains(body, "It grants no title") {
					t.Fatal("detail escaped text or permission boundary failed")
				}
				page := f.request("GET", fmt.Sprintf("/initial?preview=%d", n), "", "").Body.String()
				if regexp.MustCompile(`id="initial-consent"[^>]*\bchecked\b`).MatchString(page) {
					t.Fatal("processing consent selected")
				}
				token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)
				if len(token) != 2 {
					t.Fatal("missing initial request token")
				}
				apply := url.Values{"csrf": {token[1]}, "preview": {fmt.Sprint(n)}, "consent": {"yes"}}
				if w = f.request("POST", "/initial/apply", apply.Encode(), ""); w.Code != 303 {
					t.Fatal(w.Code, w.Body.String())
				}
				if w = f.request("POST", "/initial/apply", apply.Encode(), ""); w.Code != 400 {
					t.Fatal("repeated initial consent accepted")
				}
			} else if repeat := f.request("POST", path, actual.Encode(), ""); repeat.Code != 400 {
				t.Fatal("repeated ordinary approval accepted")
			}
			got, _ := f.store.Get(1)
			if got.AcceptedRecordingIdentity == nil || got.RecordingSearch != nil || len(got.Approved.Verified) != 0 || got.Approved.Value("MUSICBRAINZ_TRACKID") != "" || got.Title != nil || f.provider.calls != 0 {
				t.Fatal("promotion lost identity, created unrelated authority or requested provider")
			}
			for _, path := range []string{"/review?id=1", "/history?id=1"} {
				display := f.request("GET", path, "", "")
				for _, text := range []string{"Saved approved recording and edition identity", "Original MusicBrainz release response", "&lt;script&gt;bad&lt;/script&gt;", before.SourceHash, html.EscapeString(v.Get("recording_identity_note")), "Complete saved selected recording and successful inspection evidence", "outgoing identifier tags"} {
					if display.Code != 200 || !strings.Contains(display.Body.String(), text) {
						t.Fatal("approved identity missing from Review/History", path, text, display.Code)
					}
				}
			}
		})
	}
}
