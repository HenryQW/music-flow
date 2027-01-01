package web

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

// browser drives one page of a headless Chrome over its debugging pipe.
type browser struct {
	t       *testing.T
	in, out *os.File
	read    *bufio.Reader
	id      int
	session string
}

// openBrowser needs MUSIC_FLOW_TEST_BROWSER, the path of Chrome or Chromium.
func openBrowser(t *testing.T) *browser {
	t.Helper()
	program := os.Getenv("MUSIC_FLOW_TEST_BROWSER")
	if program == "" {
		t.Skip("set MUSIC_FLOW_TEST_BROWSER to the path of Chrome or Chromium")
	}
	commands, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, answers, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(program, "--headless", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage", "--no-first-run", "--no-proxy-server",
		"--disable-background-networking", "--remote-debugging-pipe", "--user-data-dir="+t.TempDir(), "about:blank")
	c.ExtraFiles = []*os.File{commands, answers} // Chrome reads 3 and writes 4.
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	commands.Close()
	answers.Close()
	b := &browser{t: t, in: in, out: out, read: bufio.NewReader(out)}
	t.Cleanup(func() {
		b.send("Browser.close", nil)
		stop := time.AfterFunc(10*time.Second, func() { c.Process.Kill() })
		c.Wait()
		stop.Stop()
		in.Close()
		out.Close()
	})
	var target struct{ TargetID string }
	b.must("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct{ SessionID string }
	b.must("Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	b.session = attached.SessionID
	b.must("Page.enable", nil, nil)
	return b
}

func (b *browser) send(method string, params any) int {
	b.id++
	message := map[string]any{"id": b.id, "method": method}
	if params != nil {
		message["params"] = params
	}
	if b.session != "" && !strings.HasPrefix(method, "Browser.") {
		message["sessionId"] = b.session
	}
	raw, _ := json.Marshal(message)
	b.in.Write(append(raw, 0))
	return b.id
}

func (b *browser) call(method string, params, result any) error {
	id := b.send(method, params)
	b.out.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		raw, err := b.read.ReadBytes(0)
		if err != nil {
			b.t.Fatalf("%s: no answer from the browser: %v", method, err)
		}
		var m struct {
			ID     int
			Method string
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err = json.Unmarshal(raw[:len(raw)-1], &m); err != nil {
			b.t.Fatal(err)
		}
		if m.Method == "Page.javascriptDialogOpening" { // The page asks before typed text gets lost.
			b.send("Page.handleJavaScriptDialog", map[string]any{"accept": true})
		}
		switch {
		case m.ID != id:
		case m.Error != nil:
			return errors.New(m.Error.Message)
		case result != nil:
			return json.Unmarshal(m.Result, result)
		default:
			return nil
		}
	}
}

func (b *browser) must(method string, params, result any) {
	b.t.Helper()
	if err := b.call(method, params, result); err != nil {
		b.t.Fatalf("%s: %v", method, err)
	}
}

// eval returns the JSON value of a script.
func (b *browser) eval(script string, value any) error {
	var answer struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct{ Text string }
	}
	if err := b.call("Runtime.evaluate", map[string]any{"expression": script, "returnByValue": true, "awaitPromise": true, "userGesture": true}, &answer); err != nil {
		return err
	}
	if answer.ExceptionDetails != nil {
		return errors.New(answer.ExceptionDetails.Text)
	}
	if value == nil || len(answer.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(answer.Result.Value, value)
}

// leave does something that opens another page, and waits for that page.
func (b *browser) leave(do func()) {
	b.t.Helper()
	// After Back, Chrome can show the kept page again instead of a new one.
	if err := b.eval("window.before = true; addEventListener('pageshow', () => { window.before = false; }, {once: true})", nil); err != nil {
		b.t.Fatal(err)
	}
	do()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		var ready bool
		// The page that opens replaces the one that answers, so an error is no failure.
		if b.eval("!window.before && document.readyState === 'complete' && performance.getEntriesByType('navigation')[0].loadEventEnd > 0", &ready) == nil && ready {
			return
		}
	}
	b.t.Fatal("no other page opened")
}

func (b *browser) open(address string) {
	b.t.Helper()
	b.leave(func() { b.must("Page.navigate", map[string]any{"url": address}, nil) })
}

func (b *browser) click(selector string) {
	b.t.Helper()
	var at struct{ X, Y float64 }
	if err := b.eval(fmt.Sprintf(`(() => { const e = document.querySelector(%q); e.scrollIntoView({block: 'center', behavior: 'instant'}); const r = e.getBoundingClientRect(); return {X: r.x + r.width / 2, Y: r.y + r.height / 2}; })()`, selector), &at); err != nil {
		b.t.Fatalf("%s: %v", selector, err)
	}
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		b.must("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": at.X, "y": at.Y, "button": "left", "clickCount": 1}, nil)
	}
}

func (b *browser) enter() {
	b.t.Helper()
	for _, kind := range []string{"keyDown", "keyUp"} {
		b.must("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "text": "\r"}, nil)
	}
}

// view is what a person sees of a song without an action.
type view struct {
	Scroll                          float64
	Title, Headline, Notice, Action string // the texts that are fully in the window
	Field                           string // the name of the field with the focus, when both are in the window
	Focus                           string
	Points                          []string
}

func (b *browser) view() (v view) {
	b.t.Helper()
	if err := b.eval(`(() => {
 const inside = e => { const r = e?.getBoundingClientRect(); return r && r.height > 0 && r.top >= 0 && r.bottom <= innerHeight; };
 const seen = s => { const e = document.querySelector(s); return inside(e) ? e.innerText.trim() : ''; };
 const label = document.activeElement.labels?.[0];
 return {Scroll: scrollY, Title: seen('#track-title'), Headline: seen('#auto-match-outcome'), Notice: seen('.alert-notice'), Action: seen('[data-first-action]'),
  Field: inside(label) && inside(document.activeElement) ? label.textContent : '',
  Focus: document.activeElement.id || document.activeElement.innerText.trim().slice(0, 40), Points: Array.from(document.querySelectorAll('.open-points li')).filter(e => e.offsetHeight).map(e => e.dataset.missing || e.dataset.field || 'other')};
})()`, &v); err != nil {
		b.t.Fatal(err)
	}
	return v
}

// browserSongs opens a browser at the widths of a phone and a desktop on three songs
// of one folder. Song 1 has no match. Songs 2 and 3 have one, and need only the disc.
func browserSongs(t *testing.T, test func(t *testing.T, b *browser, f *recordingIdentityWeb, site string)) {
	for _, size := range []struct {
		width, height int
		mobile        bool
	}{{390, 844, true}, {1440, 900, false}} {
		t.Run(fmt.Sprint(size.width), func(t *testing.T) {
			b := openBrowser(t)
			b.must("Emulation.setDeviceMetricsOverride", map[string]any{"width": size.width, "height": size.height, "deviceScaleFactor": 1, "mobile": size.mobile}, nil)
			f := recordingIdentityWebFixture(t)
			matched := flow.AutoMatchResult{Status: "matched", Song: &flow.AutoMatchSong{ID: mbRecording, Fields: []flow.AutoMatchField{{Name: "Title", File: "Same", Match: "Same", State: "same"}}}}
			content, err := os.ReadFile(filepath.Join(f.input, f.job.Source))
			if err != nil {
				t.Fatal(err)
			}
			f.job.RecordingSearch = nil
			saveArrivalWebJob(t, f, f.job, false)
			f.saveAutoMatch(t, flow.AutoMatchResult{Status: "exhausted"})
			for id := int64(2); id <= 3; id++ {
				f.job.ID, f.job.Source = id, fmt.Sprintf("Song %d.flac", id)
				f.job.Proposed = flow.Metadata{Tags: map[string][]string{"TITLE": {fmt.Sprintf("Song %d", id)}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "TRACKNUMBER": {"1/3"}}}
				if err = os.WriteFile(filepath.Join(f.input, f.job.Source), content, 0600); err != nil {
					t.Fatal(err)
				}
				saveArrivalWebJob(t, f, f.job, true)
				f.saveAutoMatch(t, matched)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Host = "localhost:8080"
				if r.Header.Get("Origin") != "" {
					r.Header.Set("Origin", "http://localhost:8080")
				}
				for _, cookie := range f.cookies {
					r.AddCookie(cookie)
				}
				f.handler.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			test(t, b, f, server.URL)
		})
	}
}

// A song opens at its title, its reason and the notice about the song before. The
// empty field is one key away, and its focus must not move the page.
func TestBrowserOpensEachSongAtItsTop(t *testing.T) {
	browserSongs(t, func(t *testing.T, b *browser, f *recordingIdentityWeb, site string) {
		atTop := func(when, title, headline, notice, action string) {
			t.Helper()
			v := b.view()
			if v.Scroll != 0 || v.Title != title || v.Headline != headline || v.Notice != notice || v.Action != action || action != "" && v.Focus != action {
				t.Errorf("%s the page shows %+v", when, v)
			}
		}
		b.open(site + "/review?id=3")
		atTop("after a link,", "Song 3", "Disc is missing", "", "Enter Disc")
		b.open(site + "/review")
		b.leave(func() { b.click("#job-3-review") })
		atTop("after the list,", "Song 3", "Disc is missing", "", "Enter Disc")

		typeDisc := func() {
			t.Helper()
			b.enter()
			if v := b.view(); v.Focus != "field-DISCNUMBER" || v.Field != "Disc, proposed" {
				t.Fatalf("Enter does not lead to the empty field and its name: %+v", v)
			}
			b.must("Input.insertText", map[string]any{"text": "1/1"}, nil)
			if v := b.view(); len(v.Points) > 0 {
				t.Fatalf("the disc stays missing: %+v", v)
			}
		}
		typeDisc()
		b.leave(func() { b.click(`.track-links a[href^="/history"]`) })
		b.leave(func() { b.eval("history.back()", nil) })
		var disc string
		if err := b.eval("document.querySelector('#field-DISCNUMBER').value", &disc); err != nil || disc != "1/1" {
			t.Fatalf("the browser did not keep the typed disc: %q, %v", disc, err)
		}
		if v := b.view(); len(v.Points) > 0 {
			t.Errorf("after Back the disc is missing again: %+v", v)
		}

		approve := func() { b.leave(func() { b.click(`[formaction="/approve/next"]`) }) }
		approve()
		atTop("after the approval of song 3,", "Song 2", "Disc is missing", "Approved and queued song 3.", "Enter Disc")
		typeDisc()
		approve()
		atTop("after the approval of song 2,", "Imported", "The search found no match", "Approved and queued song 2. Next group: Needs a match or a check by hand.", "")
	})
}

// The links of the lists open a song at its top too, also a finished one.
func TestBrowserOpensASongOfTheListsAtItsTop(t *testing.T) {
	browserSongs(t, func(t *testing.T, b *browser, f *recordingIdentityWeb, site string) {
		f.job.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
		saveArrivalWebJob(t, f, f.job, false)
		f.saveAutoMatch(t, flow.AutoMatchResult{Status: "matched", Song: &flow.AutoMatchSong{ID: mbRecording, Fields: []flow.AutoMatchField{{Name: "Title", File: "Same", Match: "Same", State: "same"}}}})
		for _, from := range []struct{ list, link, title, headline string }{
			{"/jobs?state=review&reason=ready", "#job-3-review", "Song 3", "A match was found, without a warning"},
			{"/review", "#job-3-review", "Song 3", "A match was found, without a warning"},
			{"/jobs?state=review&reason=manual", "#job-1-review", "Imported", "The search found no match"},
		} {
			b.open(site + from.list)
			b.leave(func() { b.click(from.link) })
			if v := b.view(); v.Scroll != 0 || v.Title != from.title || v.Headline != from.headline {
				t.Errorf("from %s the song opens at %+v", from.list, v)
			}
		}
	})
}

// The folder has an approved song with another album, so the approval is refused. The
// page says so before. It keeps the typed values after the refusal, a reload and Back,
// and the app saves none of them.
func TestBrowserKeepsTypedValuesAfterARefusal(t *testing.T) {
	browserSongs(t, func(t *testing.T, b *browser, f *recordingIdentityWeb, site string) {
		enter := func(key, text string) {
			t.Helper()
			if err := b.eval("document.querySelector('#field-"+key+"').select()", nil); err != nil {
				t.Fatal(err)
			}
			b.must("Input.insertText", map[string]any{"text": text}, nil)
		}
		approve := func() { b.leave(func() { b.click(`[formaction="/approve/next"]`) }) }
		points := func(when string, want ...string) {
			t.Helper()
			if v := b.view(); !slices.Equal(v.Points, want) {
				t.Errorf("%s the open points are %q, not %q", when, v.Points, want)
			}
		}
		b.open(site + "/review?id=3")
		enter("DISCNUMBER", "1/1")
		approve()
		b.open(site + "/review?id=2")
		before, err := f.store.Get(2)
		if err != nil {
			t.Fatal(err)
		}
		enter("DISCNUMBER", "1/2")
		points("with the album of the folder")
		enter("ALBUM", "Other Album")
		points("with another album", "ALBUM")
		approve()
		disc := "1/2"
		kept := func(when string) {
			t.Helper()
			var shown struct{ Refusal, Album, Disc string }
			if err := b.eval(`({Refusal: document.querySelector('.alert-danger[role="alert"] p')?.innerText, Album: document.querySelector('#field-ALBUM')?.value, Disc: document.querySelector('#field-DISCNUMBER')?.value})`, &shown); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(shown.Refusal, "Album must agree with approved track Song 3.flac") || shown.Album != "Other Album" || shown.Disc != disc {
				t.Errorf("%s the page shows %+v", when, shown)
			}
		}
		kept("after the refusal,")
		b.eval(`document.querySelector('.alert-danger a[href="#field-ALBUM"]').click()`, nil)
		kept("after the link to the album,")
		b.leave(func() { b.must("Page.reload", nil, nil) })
		kept("after a reload,")
		points("after a reload", "ALBUM")
		disc = "1/3"
		enter("DISCNUMBER", disc)
		b.leave(func() { b.must("Page.reload", nil, nil) })
		kept("after another edit and a reload,")
		disc = "1/4"
		enter("DISCNUMBER", disc)
		b.eval("new Promise(done => { addEventListener('hashchange', done, {once: true}); history.back(); })", nil)
		b.leave(func() { b.must("Page.reload", nil, nil) })
		kept("after another edit, Back in the page and a reload,")
		b.leave(func() { b.click(`.track-links a[href^="/history"]`) })
		b.leave(func() { b.eval("history.back()", nil) })
		kept("after Back,")
		if now, err := f.store.Get(2); err != nil || !reflect.DeepEqual(now, before) {
			t.Errorf("the refusal changed the saved song: %+v, %v", now, err)
		}
		enter("ALBUM", "Album")
		points("with the right album")
		approve()
		if now, err := f.store.Get(2); err != nil || now.Approved == nil || now.Approved.Value("DISCNUMBER") != disc {
			t.Errorf("the song is not approved: %+v, %v", now, err)
		}
	})
}
