package web

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"go.senan.xyz/taglib"
	"os"
	"os/exec"
	"path/filepath"

	"fmt"
	"github.com/HenryQW/music-flow/internal/flow"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type qqMusicWebTransport struct{ calls int }

func (p *qqMusicWebTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	if r.URL.Scheme != "https" || r.URL.Host != "c.y.qq.com" || r.URL.Query().Get("w") != "Imported Artist" {
		return nil, fmt.Errorf("unexpected search request")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"song":{"list":[{"songid":42,"songmid":"abc123","songname":"<script>bad</script>","albumname":"Album","interval":123,"singer":[{"name":"Artist"}],"pay":{"payplay":1,"paydownload":1,"paytrackprice":2}}]}}}`))}, nil
}
func TestQQMusicAuthenticatedReviewSearch(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	provider := &qqMusicWebTransport{}
	f.store.QQMusic.Transport = provider
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(page, "qqmusic_consent") {
		t.Fatal("QQ Music search still asks for a consent box")
	}
	form := classicalApprovalForm(t, page)
	form.Set("qqmusic_search", f.job.SourceHash)
	unauth := httptest.NewRequest("POST", "/review/qqmusic", strings.NewReader(form.Encode()))
	unauth.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	denied := httptest.NewRecorder()
	f.handler.ServeHTTP(denied, unauth)
	if denied.Code == http.StatusOK || provider.calls != 0 {
		t.Fatal("unauthenticated search dispatched", denied.Code)
	}
	form.Set("revision", "99999")
	if w := f.request("POST", "/review/qqmusic", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("stale form dispatched", w.Code, provider.calls)
	}
	form = classicalApprovalForm(t, page)
	form.Set("qqmusic_search", f.job.SourceHash)
	w := f.request("POST", "/review/qqmusic", form.Encode(), "")
	if w.Code != 200 || provider.calls != 1 {
		t.Fatal("search failed", w.Code, provider.calls, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `<details class="panel"><summary>Search QQ Music candidates</summary>`) {
		t.Fatal("active QQ Music results were folded")
	}
	if strings.Contains(w.Body.String(), "<script>bad</script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;bad&lt;/script&gt;") || !strings.Contains(w.Body.String(), "play 1") {
		t.Fatal("missing or unsafe candidate", w.Body.String())
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.Approved != nil || j.QQMusicSearch == nil || len(j.QQMusicSearch.Results) != 1 {
		t.Fatal("search changed approval or lost evidence", err)
	}
}

func TestQQMusicSelectionRejectsInvalidCandidateAndRetainsEdits(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	f.store.QQMusic.Transport = &qqMusicWebTransport{}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	search := classicalApprovalForm(t, page)
	search.Set("qqmusic_search", f.job.SourceHash)
	result := f.request("POST", "/review/qqmusic", search.Encode(), "")
	if result.Code != http.StatusOK {
		t.Fatalf("search: %d %s", result.Code, result.Body.String())
	}
	form := classicalApprovalForm(t, result.Body.String())
	form.Set("qqmusic_select", f.job.SourceHash)
	form.Set("qqmusic_candidate", "invalid")
	form.Set("qqmusic_identity", "<synthetic identity>")
	form.Set("qqmusic_lyric", "<synthetic lyric>")
	form.Set("TITLE", "Edited title")
	w := f.request("POST", "/review/qqmusic/select", form.Encode(), "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Choose a valid QQ Music candidate ID") ||
		!strings.Contains(w.Body.String(), "&lt;synthetic identity&gt;") || !strings.Contains(w.Body.String(), "&lt;synthetic lyric&gt;") ||
		!strings.Contains(w.Body.String(), "Edited title") {
		t.Fatalf("selection refusal lost inputs: %d %s", w.Code, w.Body.String())
	}
	form.Del("csrf")
	if w := f.request("POST", "/review/qqmusic/select", form.Encode(), ""); w.Code != http.StatusForbidden {
		t.Fatalf("missing request token: %d", w.Code)
	}
}

func TestQQMusicGuardErrorIsNotExposed(t *testing.T) {
	cause := errors.New("private SQL query details")
	err := qqMusicSearchError(&flow.QQMusicDispatchRefusal{Err: cause})
	if err == nil || strings.Contains(err.Error(), cause.Error()) || !strings.Contains(err.Error(), "stopped before sending") {
		t.Fatalf("unsafe refusal: %v", err)
	}
	ordinary := errors.New("ordinary review problem")
	if got := qqMusicSearchError(ordinary); got != ordinary {
		t.Fatalf("ordinary error changed: %v", got)
	}
	cooldown := &flow.ProviderError{Message: "QQ Music cooldown could not be saved; manual recovery is required."}
	err = qqMusicSearchError(errors.Join(&flow.QQMusicDispatchRefusal{Err: cause}, cooldown))
	if err == nil || strings.Contains(err.Error(), cause.Error()) || !strings.Contains(err.Error(), "manual recovery is required") {
		t.Fatalf("unsafe cooldown refusal: %v", err)
	}
}

func TestQQMusicRecoveryWebPreservesDatabaseCause(t *testing.T) {
	cause := errors.New("private synthetic SQL details")
	databaseError := &url.Error{Op: "private SQL operation", Err: cause}
	recovery := &flow.QQMusicRecoveryError{ProviderError: &flow.ProviderError{Message: "QQ Music cooldown unknown; manual recovery is required."}}
	err := qqMusicSearchError(errors.Join(databaseError, recovery))
	var recovered *flow.QQMusicRecoveryError
	var underlying *url.Error
	if !errors.Is(err, cause) || !errors.As(err, &underlying) || underlying != databaseError || !errors.As(err, &recovered) || strings.Contains(err.Error(), databaseError.Error()) || !strings.Contains(err.Error(), "manual recovery") || !strings.Contains(err.Error(), "service") {
		t.Fatalf("lost or exposed recovery cause: %v", err)
	}
}

func TestQQMusicSelectionReviewAndBothApprovals(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprint(batch), func(t *testing.T) {
			f := recordingIdentityWebFixtureWithTransport(t, false)
			sourcePath := filepath.Join(f.store.InputPath, f.job.Source)
			output, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", sourcePath).CombinedOutput()
			if err != nil {
				t.Fatalf("synthetic media: %v %s", err, output)
			}
			bytes, err := os.ReadFile(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			f.job.SourceHash = fmt.Sprintf("%x", sha256.Sum256(bytes))
			f.job.RecordingSearch = nil
			raw, err := json.Marshal(f.job)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), f.job.ID); err != nil {
				t.Fatal(err)
			}
			f.store.QQMusic.Transport = &qqMusicWebTransport{}
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			search := classicalApprovalForm(t, page)
			search.Set("qqmusic_search", f.job.SourceHash)
			result := f.request("POST", "/review/qqmusic", search.Encode(), "")
			if result.Code != 200 {
				t.Fatalf("search status %d", result.Code)
			}
			form := classicalApprovalForm(t, result.Body.String())
			form.Set("qqmusic_select", f.job.SourceHash)
			form.Set("qqmusic_candidate", "42")
			form.Set("qqmusic_identity", "Synthetic recording matches")
			form.Set("qqmusic_title_evidence", "Synthetic original title")
			form.Set("qqmusic_artist_evidence", "Synthetic original artist")
			form.Set("qqmusic_lyric_ext", ".lrc")
			form.Set("qqmusic_lyric", "[00:01.00] Synthetic line")
			form.Set("qqmusic_lyric_identity", "Synthetic recording lyric")
			form.Set("qqmusic_lyric_rights", "Licensed to retain and embed")
			selected := f.request("POST", "/review/qqmusic/select", form.Encode(), "")
			if selected.Code != 200 {
				t.Fatalf("selection status %d: %s", selected.Code, selected.Body.String())
			}
			j, err := f.store.Get(1)
			if err != nil || j.QQMusicSearch.Selected == nil || j.Approved != nil {
				t.Fatal("selection not saved", err)
			}
			page = f.request("GET", "/review?id=1", "", "").Body.String()
			approval := classicalApprovalForm(t, page)
			approval.Set("complete", "yes")
			approval.Set("profile", "1")
			approval.Set("designation:COMMENT", "keep")
			approval.Set("note", "Independent approval identity")
			if batch {
				approval.Set("initial_note", "Independent batch identity")
				w := f.request("POST", "/review/initial", approval.Encode(), "")
				if w.Code != 200 {
					t.Fatalf("prepare status %d: %s", w.Code, w.Body.String())
				}
				j, _ = f.store.Get(1)
				w = f.request("POST", "/initial/preview", url.Values{"csrf": {approval.Get("csrf")}, "member": {fmt.Sprintf("1:%d", j.Revision)}}.Encode(), "")
				if w.Code != 303 {
					t.Fatalf("preview status %d: %s", w.Code, w.Body.String())
				}
				initial, err := f.store.Initial()
				if err != nil || initial.Preview == nil {
					t.Fatal("preview", err)
				}
				w = f.request("POST", "/initial/apply", url.Values{"csrf": {approval.Get("csrf")}, "preview": {fmt.Sprint(initial.Preview.Number)}}.Encode(), "")
				if w.Code != 303 {
					t.Fatalf("apply status %d: %s", w.Code, w.Body.String())
				}
			} else {
				w := f.request("POST", "/approve", approval.Encode(), "")
				if w.Code != 303 {
					t.Fatalf("approval status %d: %s", w.Code, w.Body.String())
				}
			}
			j, err = f.store.Get(1)
			if err != nil || j.Approved == nil || j.Approved.Value("TITLE") != "<script>bad</script>" || j.Approved.Value("ARTIST") != "Artist" || j.FieldSources["TITLE"] != "QQ Music" || j.FieldSources["ARTIST"] != "QQ Music" || j.Approved.Lyrics != "[00:01.00] Synthetic line" || (j.QQMusicApproval == nil || j.QQMusicApproval.Selected == nil || j.QQMusicApproval.Selected.LyricRights != "Licensed to retain and embed") {
				t.Fatalf("approved evidence: %+v, %v", j, err)
			}
			if ran, err := f.store.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("publish: ran %v err %v", ran, err)
			}
			j, err = f.store.Get(1)
			if err != nil || j.State != "published" || len(j.Owned) == 0 {
				t.Fatalf("publication: %s %s %v", j.State, j.Message, err)
			}
			tags, err := taglib.ReadTags(filepath.Join(f.store.OutputPath, j.Owned[0].Path))
			if err != nil || len(tags["TITLE"]) == 0 || tags["TITLE"][0] != "<script>bad</script>" {
				t.Fatalf("copy tags %v %v", tags, err)
			}

			var lyricSidecar string
			for _, owned := range j.Owned {
				if filepath.Ext(owned.Path) == ".lrc" {
					lyricSidecar = owned.Path
				}
			}
			if lyricSidecar == "" {
				t.Fatal("published timed lyric sidecar missing")
			}
			lyric, err := os.ReadFile(filepath.Join(f.store.OutputPath, lyricSidecar))
			if err != nil || string(lyric) != "[00:01.00] Synthetic line\n" {
				t.Fatalf("published lyric %q: %v", lyric, err)
			}
			original, err := os.ReadFile(sourcePath)
			if err != nil || fmt.Sprintf("%x", sha256.Sum256(original)) != f.job.SourceHash {
				t.Fatal("source changed", err)
			}

		})
	}
}
