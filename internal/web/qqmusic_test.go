package web

import (
	"errors"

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
	if !strings.Contains(page, `name="qqmusic_consent"`) {
		t.Fatal("missing consent control")
	}
	form := classicalApprovalForm(t, page)
	form.Set("qqmusic_search", f.job.SourceHash)
	if w := f.request("POST", "/review/qqmusic", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("missing consent", w.Code, provider.calls)
	}
	form.Set("qqmusic_consent", "yes")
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
	form.Set("qqmusic_consent", "yes")
	w := f.request("POST", "/review/qqmusic", form.Encode(), "")
	if w.Code != 200 || provider.calls != 1 {
		t.Fatal("consented search failed", w.Code, provider.calls, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "<script>bad</script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;bad&lt;/script&gt;") || !strings.Contains(w.Body.String(), "play 1") {
		t.Fatal("missing or unsafe candidate", w.Body.String())
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.Approved != nil || j.QQMusicSearch == nil || len(j.QQMusicSearch.Results) != 1 {
		t.Fatal("search changed approval or lost evidence", err)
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
