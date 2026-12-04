// QQ Music song search adapted from github.com/guohuiyuan/music-lib v1.1.2,
// qq/song.go, commit 9090970e54527d382e4e5b2818c6b072e838d912.
// Licensed under AGPL-3.0; see
// LICENSES/music-lib-AGPL-3.0.txt. This version changes transport, validation,
// consent and result handling; it does not filter paid candidates.
package flow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type QQMusicSearch struct {
	Source, SourceHash             string
	Number                         int
	Status, Failure, Title, Artist string
	AttemptedAt                    time.Time
	Results                        []QQMusicResult
	ResultTitle, ResultArtist      string
	ResultAt                       time.Time
	ResultRevision                 int
	Selected                       *QQMusicSelection `json:",omitempty"`
}
type QQMusicResult struct {
	ID                                  int64
	MID, Title, Artist, Album           string
	Duration                            int
	PayPlay, PayDownload, PayTrackPrice int
}

func (s *QQMusicSearch) UnmarshalJSON(raw []byte) error {
	type wire QQMusicSearch
	var v wire
	fields := []string{"Source", "SourceHash", "Number", "Status", "Failure", "Title", "Artist", "AttemptedAt", "Results", "ResultTitle", "ResultArtist", "ResultAt", "ResultRevision"}
	if err := rejectRepeatedLayoutFields(raw, "Selected"); err != nil {
		return err
	}
	if err := readSavedLRCLIB(raw, fields, "Results", &v); err != nil {
		return err
	}
	*s = QQMusicSearch(v)
	return nil
}
func (r *QQMusicResult) UnmarshalJSON(raw []byte) error {
	type wire QQMusicResult
	var v wire
	fields := []string{"ID", "MID", "Title", "Artist", "Album", "Duration", "PayPlay", "PayDownload", "PayTrackPrice"}
	if err := readSavedLRCLIB(raw, fields, "", &v); err != nil {
		return err
	}
	*r = QQMusicResult(v)
	return nil
}

// Track the evidence read with a job, including the linked review. This is
// separate from the proposed values so intentional source transitions remain safe.
func (j *Job) captureQQEvidence() error {
	var linked *QQMusicSearch
	if j.LinkPrior != nil {
		linked = j.LinkPrior.Review.QQMusicSearch
	}
	if j.QQMusicSearch == nil && linked == nil && j.QQMusicApproval == nil {
		j.qqEvidenceSnapshot = ""
		j.qqEvidenceSnapshotKnown = false
		return nil
	}
	b, err := json.Marshal([3]*QQMusicSearch{j.QQMusicSearch, linked, j.QQMusicApproval})
	if err != nil {
		return err
	}
	j.qqEvidenceSnapshot = string(b)
	j.qqEvidenceSnapshotKnown = true
	return nil
}

type qqMusicDispatchGuardKey struct{}

// QQMusicDispatchRefusal preserves the cause when the local dispatch guard fails.
type QQMusicDispatchRefusal struct{ Err error }

func (e *QQMusicDispatchRefusal) Error() string { return e.Err.Error() }
func (e *QQMusicDispatchRefusal) Unwrap() error { return e.Err }

// QQMusicStorageError keeps database details out of messages while retaining the cause.
type QQMusicStorageError struct {
	Message string
	Err     error
}

func (e *QQMusicStorageError) Error() string { return e.Message }
func (e *QQMusicStorageError) Unwrap() error { return e.Err }

type QQMusic struct {
	// Transport is injectable for offline tests. It must be set explicitly.
	Transport http.RoundTripper
	dispatch  chan struct{}
	db        *sql.DB
	disabled  bool
	pace
}

func newQQMusic(db *sql.DB) *QQMusic {
	return &QQMusic{db: db, pace: pace{interval: time.Second}, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}, dispatch: make(chan struct{}, 1)}
}
func (c *QQMusic) search(ctx context.Context, title, artist string) (results []QQMusicResult, resultErr error) {
	if c.Transport == nil {
		return nil, &ProviderError{"QQ Music transport is unavailable."}
	}
	done, err := lockProviderRequest(ctx, c.dispatch)
	if err != nil {
		return nil, err
	}
	defer done()
	if c.disabled {
		return nil, &ProviderError{"QQ Music cooldown is unavailable; manual recovery is required."}
	}
	if c.db != nil {
		var saved string
		err = c.db.QueryRowContext(ctx, "SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&saved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, &QQMusicStorageError{"QQ Music cooldown could not be checked; the saved attempt remains incomplete.", err}
		}
		if err == nil {
			if saved == "pending" {
				return nil, &ProviderError{"QQ Music request was interrupted before its cooldown was saved; manual recovery is required."}
			}
			at, e := time.Parse(time.RFC3339Nano, saved)
			if e != nil {
				return nil, &ProviderError{"QQ Music cooldown is invalid."}
			}
			c.mu.Lock()
			if at.After(c.next) {
				c.next = at
			}
			c.mu.Unlock()
		}
	}
	if err = c.wait(ctx, "QQ Music", "a pause between requests"); err != nil {
		return nil, err
	}
	if err = checkProviderRequest(ctx); err != nil {
		return nil, err
	}
	params := url.Values{"w": {words(title + " " + artist)}, "format": {"json"}, "p": {"1"}, "n": {"10"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://c.y.qq.com/soso/fcgi-bin/search_for_qq_cp?"+params.Encode(), nil)
	if err != nil {
		return nil, &ProviderError{"QQ Music request could not be prepared."}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", "http://m.y.qq.com")
	req.Header.Set("Accept", "application/json")
	client := http.Client{Transport: c.Transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if c.db != nil {
		if _, err := c.db.ExecContext(ctx, "INSERT INTO qq_music_cooldown(id,until) VALUES(1,'pending') ON CONFLICT(id) DO UPDATE SET until='pending'"); err != nil {
			return nil, &QQMusicStorageError{"QQ Music request could not be reserved; the saved attempt remains incomplete.", err}
		}
	}
	unknownCooldown := false
	defer func() {
		if unknownCooldown {
			c.disabled = true
			return
		}
		c.mu.Lock()
		if next := time.Now().Add(c.interval); next.After(c.next) {
			c.next = next
		}
		at := c.next
		c.mu.Unlock()
		if c.db != nil {
			if _, e := c.db.Exec("INSERT INTO qq_music_cooldown(id,until) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET until=excluded.until", at.UTC().Format(time.RFC3339Nano)); e != nil {
				c.disabled = true
				results = nil
				failure := &QQMusicRecoveryError{&ProviderError{"QQ Music cooldown could not be saved; manual recovery is required."}}
				storage := &QQMusicStorageError{"QQ Music cooldown could not be saved; the saved attempt remains incomplete.", e}
				resultErr = errors.Join(resultErr, failure, storage)
			}
		}
	}()
	release := func() {}
	if guard, ok := ctx.Value(qqMusicDispatchGuardKey{}).(func() (func(), error)); ok {
		release, err = guard()
		if err != nil {
			return nil, &QQMusicDispatchRefusal{Err: err}
		}
	}
	resp, err := func() (*http.Response, error) { defer release(); return client.Do(req) }()
	if err != nil {
		unknownCooldown = true
		recovery := &QQMusicRecoveryError{&ProviderError{"QQ Music could not be reached; its cooldown is unknown and manual recovery is required."}}
		if errors.Is(err, context.Canceled) {
			return nil, errors.Join(context.Canceled, recovery)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.Join(context.DeadlineExceeded, recovery)
		}
		return nil, recovery
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		c.pause(resp.Header)
		return nil, &ProviderError{fmt.Sprintf("QQ Music is busy or limiting requests (HTTP %d). Try again later.", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &ProviderError{fmt.Sprintf("QQ Music returned HTTP %d.", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10+1))
	if err != nil || len(body) > 512<<10 {
		return nil, &ProviderError{"QQ Music returned an unreadable or oversized response."}
	}
	results, err = readQQMusic(body)
	if err != nil {
		return nil, &ProviderError{"QQ Music returned an invalid search response."}
	}
	return results, nil
}
func readQQMusic(body []byte) ([]QQMusicResult, error) {
	bad := errors.New("invalid QQ Music response")
	if !utf8.Valid(body) || !validJSONUnicode(body) || !json.Valid(body) {
		return nil, bad
	}
	var root struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if rejectRepeatedLayoutFields(body, "code", "data") != nil || json.Unmarshal(body, &root) != nil || root.Code == nil || *root.Code != 0 {
		return nil, bad
	}
	var data struct {
		Song json.RawMessage `json:"song"`
	}
	if rejectRepeatedLayoutFields(root.Data, "song") != nil || json.Unmarshal(root.Data, &data) != nil {
		return nil, bad
	}
	var song struct {
		List json.RawMessage `json:"list"`
	}
	if rejectRepeatedLayoutFields(data.Song, "list") != nil || json.Unmarshal(data.Song, &song) != nil || len(song.List) == 0 || bytes.Equal(bytes.TrimSpace(song.List), []byte("null")) {
		return nil, bad
	}
	var results []QQMusicResult
	ids := map[int64]bool{}
	mids := map[string]bool{}
	_, err := layoutArray(song.List, 10, "QQ Music candidates", func(raw json.RawMessage) error {
		if rejectRepeatedLayoutFields(raw, "songid", "songmid", "songname", "albumname", "interval", "singer", "pay") != nil {
			return bad
		}
		var v struct {
			ID       *int64          `json:"songid"`
			MID      *string         `json:"songmid"`
			Title    *string         `json:"songname"`
			Album    *string         `json:"albumname"`
			Duration *int            `json:"interval"`
			Singer   json.RawMessage `json:"singer"`
			Pay      json.RawMessage `json:"pay"`
		}
		if json.Unmarshal(raw, &v) != nil || v.ID == nil || *v.ID <= 0 || ids[*v.ID] || v.MID == nil || !text(*v.MID) || len(*v.MID) > 100 || strings.TrimSpace(*v.MID) == "" || mids[*v.MID] || v.Title == nil || !text(*v.Title) || strings.TrimSpace(*v.Title) == "" || v.Album == nil || (*v.Album != "" && !text(*v.Album)) || v.Duration == nil || *v.Duration < 0 || *v.Duration > 86400 {
			return bad
		}
		var names []string
		_, e := layoutArray(v.Singer, 30, "QQ Music singers", func(raw json.RawMessage) error {
			var n struct {
				Name *string `json:"name"`
			}
			if rejectRepeatedLayoutFields(raw, "name") != nil || json.Unmarshal(raw, &n) != nil || n.Name == nil || !text(*n.Name) || strings.TrimSpace(*n.Name) == "" {
				return bad
			}
			names = append(names, *n.Name)
			return nil
		})
		if e != nil || len(names) == 0 {
			return bad
		}
		var p struct {
			Play     *int `json:"payplay"`
			Download *int `json:"paydownload"`
			Price    *int `json:"paytrackprice"`
		}
		if rejectRepeatedLayoutFields(v.Pay, "payplay", "paydownload", "paytrackprice") != nil || json.Unmarshal(v.Pay, &p) != nil || p.Play == nil || p.Download == nil || p.Price == nil || *p.Play < 0 || *p.Download < 0 || *p.Price < 0 {
			return bad
		}
		ids[*v.ID] = true
		mids[*v.MID] = true
		results = append(results, QQMusicResult{*v.ID, *v.MID, *v.Title, strings.Join(names, "、"), *v.Album, *v.Duration, *p.Play, *p.Download, *p.Price})
		return nil
	})
	if err != nil {
		return nil, bad
	}
	return results, nil
}
