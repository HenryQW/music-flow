package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// LRCLIB lyric retrieval is disabled. Rights to retain, embed or publish
// third-party lyrics are not established (docs/LRCLIB-LYRIC-RETRIEVAL.md).
// retrieveLRCLIBLyrics sends the documented by-ID request through a client
// that its caller supplies. No route, form, setting or runtime client calls
// it; only tests call it, with a fixture transport. No outcome is saved.

// LRCLIBLyricSelection is an explicit choice of one saved summary result. It
// binds the record to the source version, the exact selected summary and the
// original search query, time and revision that returned it.
type LRCLIBLyricSelection struct {
	Source, SourceHash        string
	Record                    LRCLIBResult
	SearchTitle, SearchArtist string
	SearchAt                  time.Time
	SearchRevision            int
}

// LRCLIBLyricOutcome is an unapproved observation of one record. No status
// approves lyrics, a field or an instrumental decision.
type LRCLIBLyricOutcome struct {
	Selection LRCLIBLyricSelection
	Record    LRCLIBResult
	// Status is "candidate" (exact match with lyrics), "review" (Reasons
	// name each ambiguity) or "instrumental-flag" (provider flag only).
	Status  string
	Reasons []string
	// Plain and Timed are the validated record texts; both stay empty for
	// an instrumental flag. ResponseSHA256 identifies the exact response,
	// because the record ID does not identify an immutable lyric revision.
	Plain, Timed   string
	ResponseSHA256 string
}

// selectLRCLIBRecord binds an explicitly chosen record ID to the saved search
// evidence of the current source. It never chooses a record itself.
func selectLRCLIBRecord(j Job, id int64) (LRCLIBLyricSelection, error) {
	p := j.LRCLIBSearch
	if j.Approved != nil || j.SourceHash == "" || p == nil || p.Source != j.Source || p.SourceHash != j.SourceHash {
		return LRCLIBLyricSelection{}, errors.New("LRCLIB lyric selection needs saved search results for the current unapproved source")
	}
	// Earlier results stay saved after a failed, empty or interrupted attempt.
	// Only the result set of the latest attempt can be acted on.
	if p.Status != "results" {
		return LRCLIBLyricSelection{}, errors.New("the latest LRCLIB search did not return results; search again before selecting a record")
	}
	if p.ResultAt.IsZero() || p.ResultRevision <= 0 || words(p.ResultTitle) == "" || words(p.ResultArtist) == "" || len(p.Results) == 0 || len(p.Results) > maxLRCLIBResults || !validLRCLIBResults(p.Results) {
		return LRCLIBLyricSelection{}, errors.New("the saved LRCLIB results are invalid; search again before selecting a record")
	}
	for _, r := range p.Results {
		if r.ID == id {
			return LRCLIBLyricSelection{Source: j.Source, SourceHash: j.SourceHash, Record: r, SearchTitle: p.ResultTitle, SearchArtist: p.ResultArtist, SearchAt: p.ResultAt, SearchRevision: p.ResultRevision}, nil
		}
	}
	return LRCLIBLyricSelection{}, errors.New("the selected LRCLIB record is not in the saved search results")
}

// checkLRCLIBSelection refuses a selection whose source, search evidence or
// selected summary changed after the choice.
func checkLRCLIBSelection(j Job, sel LRCLIBLyricSelection) error {
	current, err := selectLRCLIBRecord(j, sel.Record.ID)
	if err != nil {
		return err
	}
	if current.Source != sel.Source || current.SourceHash != sel.SourceHash || current.Record != sel.Record || current.SearchTitle != sel.SearchTitle || current.SearchArtist != sel.SearchArtist || !current.SearchAt.Equal(sel.SearchAt) || current.SearchRevision != sel.SearchRevision {
		return errors.New("the source or LRCLIB search evidence changed after selection; select the record again")
	}
	return nil
}

// retrieveLRCLIBLyrics checks the selection, then requests the native by-ID
// record through client. A stale selection or a missing client sends no request.
func retrieveLRCLIBLyrics(ctx context.Context, client *http.Client, j Job, sel LRCLIBLyricSelection) (LRCLIBLyricOutcome, error) {
	if client == nil {
		return LRCLIBLyricOutcome{}, errors.New("LRCLIB lyric retrieval needs an explicit HTTP client")
	}
	if err := checkLRCLIBSelection(j, sel); err != nil {
		return LRCLIBLyricOutcome{}, err
	}
	body, err := fetchLRCLIBRecord(ctx, client, sel.Record.ID)
	if err != nil {
		return LRCLIBLyricOutcome{}, err
	}
	rec, err := readLRCLIBRecord(body, sel.Record.ID)
	if err != nil {
		return LRCLIBLyricOutcome{}, err
	}
	return evaluateLRCLIBRecord(j, sel, rec, body), nil
}

const maxLRCLIBRecord = 512 << 10

// fetchLRCLIBRecord sends the documented GET /api/get/{id} request and
// returns the bounded JSON body of a 200 response.
func fetchLRCLIBRecord(ctx context.Context, client *http.Client, id int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://lrclib.net/api/get/"+strconv.FormatInt(id, 10), nil)
	if err != nil {
		return nil, &ProviderError{"LRCLIB record request could not be prepared."}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	// A shallow copy keeps the caller's transport, timeout and jar, but it
	// never sends a request to a redirect target.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return nil, &ProviderError{"LRCLIB record could not be read."}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, &ProviderError{"LRCLIB redirected the record request."}
	case resp.StatusCode == http.StatusNotFound:
		return nil, &ProviderError{"LRCLIB has no record with the selected ID."}
	case resp.StatusCode != http.StatusOK:
		return nil, &ProviderError{fmt.Sprintf("LRCLIB returned HTTP %d.", resp.StatusCode)}
	}
	if mediaType, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type")); e != nil || mediaType != "application/json" {
		return nil, &ProviderError{"LRCLIB returned an unexpected response type."}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLRCLIBRecord+1))
	if err != nil || len(body) > maxLRCLIBRecord {
		return nil, &ProviderError{"LRCLIB returned an unreadable or oversized record."}
	}
	return body, nil
}

// lrclibRecord holds the parsed record. The documented record always has a
// Lyricsfile YAML document, even an instrumental one, and this code does not
// interpret it. HasLyricsfile therefore stays false: presence shows nothing.
type lrclibRecord struct {
	LRCLIBResult
	Plain, Synced *string
}

// readLRCLIBRecord accepts only the documented v1 record shape for the
// requested ID. The two lyric fields can be null; every field must be present.
func readLRCLIBRecord(body []byte, id int64) (lrclibRecord, error) {
	bad := &ProviderError{"LRCLIB returned an invalid lyric record."}
	fields := []string{"id", "name", "trackName", "artistName", "albumName", "duration", "instrumental", "hasWordSync", "plainLyrics", "syncedLyrics", "lyricsfile"}
	if !json.Valid(body) || !utf8.Valid(body) || !validJSONUnicode(body) || rejectRepeatedLayoutFields(body, fields...) != nil {
		return lrclibRecord{}, bad
	}
	var present map[string]json.RawMessage
	if json.Unmarshal(body, &present) != nil || len(present) != len(fields) {
		return lrclibRecord{}, bad
	}
	for _, f := range fields {
		if _, ok := present[f]; !ok {
			return lrclibRecord{}, bad
		}
	}
	var v struct {
		ID           *int64   `json:"id"`
		Name         *string  `json:"name"`
		Title        *string  `json:"trackName"`
		Artist       *string  `json:"artistName"`
		Album        *string  `json:"albumName"`
		Duration     *float64 `json:"duration"`
		Instrumental *bool    `json:"instrumental"`
		Word         *bool    `json:"hasWordSync"`
		Plain        *string  `json:"plainLyrics"`
		Synced       *string  `json:"syncedLyrics"`
		File         *string  `json:"lyricsfile"`
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || v.ID == nil || *v.ID != id || v.Name == nil || v.Title == nil || *v.Name != *v.Title || v.Artist == nil || v.Album == nil || v.Duration == nil || v.Instrumental == nil || v.Word == nil || v.File == nil {
		return lrclibRecord{}, bad
	}
	has := func(s *string) bool { return s != nil && strings.TrimSpace(*s) != "" }
	r := LRCLIBResult{*v.ID, *v.Title, *v.Artist, *v.Album, *v.Duration, *v.Instrumental, *v.Word, has(v.Plain), has(v.Synced), false}
	if !validLRCLIBResults([]LRCLIBResult{r}) {
		return lrclibRecord{}, bad
	}
	return lrclibRecord{r, v.Plain, v.Synced}, nil
}

// evaluateLRCLIBRecord sends every ambiguity to Review. Only a record that
// matches the current draft and source, with no competing saved result and
// consistent lyrics, becomes a candidate.
func evaluateLRCLIBRecord(j Job, sel LRCLIBLyricSelection, rec lrclibRecord, body []byte) LRCLIBLyricOutcome {
	sum := sha256.Sum256(body)
	out := LRCLIBLyricOutcome{Selection: sel, Record: rec.LRCLIBResult, ResponseSHA256: hex.EncodeToString(sum[:])}
	var reasons []string
	title, artist, album := j.Shown("TITLE"), j.Shown("ARTIST"), j.Shown("ALBUM")
	// The summary hasLyricsfile flag has no record counterpart to compare.
	summary := sel.Record
	summary.HasLyricsfile = false
	if rec.LRCLIBResult != summary {
		reasons = append(reasons, "The record differs from the selected search result.")
	}
	if words(title) != sel.SearchTitle || words(artist) != sel.SearchArtist {
		reasons = append(reasons, "The current title or artist differs from the original search query.")
	}
	if !same(rec.Title, title) {
		reasons = append(reasons, "The record title differs from the current draft title.")
	}
	if !same(rec.Artist, artist) {
		reasons = append(reasons, "The record artist differs from the current draft artist.")
	}
	// An empty album cannot confirm the edition, so it is not a match.
	if words(rec.Album) == "" {
		reasons = append(reasons, "The record has no album, so the edition cannot be compared.")
	} else if !same(rec.Album, album) {
		reasons = append(reasons, "The record album differs from the current draft album.")
	}
	if j.Duration <= 0 {
		reasons = append(reasons, "The source duration is not measured, so the version cannot be compared.")
	} else if math.Abs(rec.Duration-j.Duration) > 2 {
		reasons = append(reasons, fmt.Sprintf("The record duration differs from the source by more than 2 seconds (%.1f s against %.1f s).", rec.Duration, j.Duration))
	}
	// Another saved result that fits the draft equally well is a competing
	// version. An empty album or unmeasured source cannot exclude it.
	for _, r := range j.LRCLIBSearch.Results {
		if r.ID != sel.Record.ID && same(r.Title, title) && same(r.Artist, artist) && (words(r.Album) == "" || same(r.Album, album)) && (j.Duration <= 0 || math.Abs(r.Duration-j.Duration) <= 2) {
			reasons = append(reasons, fmt.Sprintf("Saved search result %d also matches the current draft title, artist, album and duration.", r.ID))
		}
	}
	if rec.Instrumental {
		// Any lyric text, even blank, contradicts or blurs the flag.
		if rec.Plain != nil || rec.Synced != nil {
			reasons = append(reasons, "The record is marked instrumental but has lyric text.")
		}
		// hasWordSync documents word timings in the Lyricsfile, so lyrics.
		if rec.HasWordSync {
			reasons = append(reasons, "The record is marked instrumental but its Lyricsfile has word timings.")
		}
		if j.ChosenLyrics != nil {
			reasons = append(reasons, "The record is marked instrumental but the current review has chosen lyrics.")
		}
		out.Reasons, out.Status = reasons, "instrumental-flag"
		if len(reasons) > 0 {
			out.Status = "review"
		}
		return out
	}
	if j.DraftInstrumental != nil {
		reasons = append(reasons, "The current review has an instrumental draft but the record is not marked instrumental.")
	}
	var plain, timedPlain string
	if rec.HasPlainLyrics {
		if raw, _, e := checkLRCLIBText(".txt", *rec.Plain); e != nil {
			reasons = append(reasons, "Plain lyrics are unusable: "+e.Error()+".")
		} else {
			out.Plain, plain = raw, raw
		}
	}
	if rec.HasSyncedLyrics {
		if raw, p, e := checkLRCLIBText(".lrc", *rec.Synced); e != nil {
			reasons = append(reasons, "Timed lyrics are unusable: "+e.Error()+".")
		} else {
			out.Timed, timedPlain = raw, p
		}
	}
	switch {
	case !rec.HasPlainLyrics && !rec.HasSyncedLyrics:
		reasons = append(reasons, "The record is not marked instrumental but has no lyric text.")
	case plain != "" && timedPlain != "" && lyricLines(plain) != lyricLines(timedPlain):
		reasons = append(reasons, "The plain and timed lyrics differ.")
	}
	out.Reasons, out.Status = reasons, "candidate"
	if len(reasons) > 0 {
		out.Status = "review"
	}
	return out
}

// checkLRCLIBText applies the lyric-file size and format rules.
func checkLRCLIBText(ext, text string) (raw, plain string, e error) {
	if len(text) > maxLyricFile {
		return "", "", errors.New("the text is over 64 KiB")
	}
	return parseLyrics(ext, text)
}

// lyricLines compares lyric text without spacing or blank lines.
func lyricLines(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = words(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
