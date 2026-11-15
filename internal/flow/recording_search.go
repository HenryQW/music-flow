package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const recordingSearchLimit = 25

// RecordingSearchResult is discovery evidence, never an identity or field choice.
// Release data, scores and provider URLs are deliberately not retained.
type RecordingSearchResult struct {
	ID, Title, Artist, Disambiguation string
	Millis                            *int64
}

func (r RecordingSearchResult) Link() string { return "https://musicbrainz.org/recording/" + r.ID }

func (r RecordingSearchResult) Duration() string {
	if r.Millis == nil {
		return ""
	}
	return clock(*r.Millis / 1000)
}

// RecordingSearch keeps the latest attempt separate from the last nonempty list.
// An interrupted request remains incomplete, including after restart.
type RecordingSearch struct {
	Source, SourceHash        string
	Number                    int
	Status, Failure           string
	Title, Artist             string
	AttemptedAt               time.Time
	Results                   []RecordingSearchResult
	ResultTitle, ResultArtist string
	ResultAt                  time.Time
	ResultRevision            int
	Selected                  *RecordingObservation `json:",omitempty"`
}

// literalRecordingQuery escapes Lucene syntax before URL encoding. Callers
// supply literal text, not a query language or a provider address.
func literalRecordingQuery(title, artist string) (string, error) {
	title, artist = words(title), words(artist)
	if len(title) > 300 || len(artist) > 300 || !text(title) || !text(artist) {
		return "", errors.New("recording search needs a title and artist of 1 to 300 bytes each")
	}
	escape := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if strings.ContainsRune(`+-&|!(){}[]^"~*?:\/`, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	return `recording:"` + escape(title) + `" AND artist:"` + escape(artist) + `"`, nil
}

func (c *MusicBrainz) searchRecordings(ctx context.Context, query string) ([]RecordingSearchResult, error) {
	body, err := c.get(ctx, "/ws/2/recording/?"+url.Values{"query": {query}, "fmt": {"json"}, "limit": {"25"}}.Encode())
	if err != nil {
		return nil, err
	}
	results, err := readRecordingSearch(body)
	if err != nil {
		return nil, &ProviderError{"MusicBrainz returned an unreadable or oversized recording search response."}
	}
	return results, nil
}

func readRecordingSearch(body []byte) ([]RecordingSearchResult, error) {
	bad := errors.New("invalid recording search response")
	// Reuse the existing bounded raw collection and repeated-field readers.
	if len(body) > 4<<20 || !utf8.Valid(body) || rejectRepeatedLayoutFields(body, "count", "offset", "recordings") != nil {
		return nil, bad
	}
	var response struct {
		Count, Offset *int64
		Recordings    json.RawMessage
	}
	if json.Unmarshal(body, &response) != nil || response.Count == nil || *response.Count < 0 || *response.Count > 2147483647 || response.Offset == nil || *response.Offset != 0 {
		return nil, bad
	}
	var results []RecordingSearchResult
	seen := map[string]bool{}
	n, err := layoutArray(response.Recordings, recordingSearchLimit, "recording search", func(raw json.RawMessage) error {
		if rejectRepeatedLayoutFields(raw, "id", "title", "length", "disambiguation", "artist-credit") != nil {
			return bad
		}
		var record struct {
			ID, Title      string
			Length         *int64
			Disambiguation *string
			Credit         json.RawMessage `json:"artist-credit"`
		}
		if json.Unmarshal(raw, &record) != nil || !mbid.MatchString(record.ID) || seen[record.ID] || !text(record.Title) || strings.TrimSpace(record.Title) == "" {
			return bad
		}
		seen[record.ID] = true
		r := RecordingSearchResult{ID: record.ID, Title: record.Title}
		if record.Length != nil {
			if *record.Length < 0 || *record.Length > 86400000 {
				return bad
			}
			r.Millis = record.Length
		}
		if record.Disambiguation != nil {
			if *record.Disambiguation != "" && (!text(*record.Disambiguation) || strings.TrimSpace(*record.Disambiguation) == "") {
				return bad
			}
			r.Disambiguation = *record.Disambiguation
		}
		if len(record.Credit) > 0 && string(record.Credit) != "null" {
			var credit strings.Builder
			complete := true
			_, err := layoutArray(record.Credit, 64, "recording artist credits", func(raw json.RawMessage) error {
				if rejectRepeatedLayoutFields(raw, "name", "joinphrase") != nil {
					return bad
				}
				var c struct{ Name, Joinphrase *string }
				if json.Unmarshal(raw, &c) != nil {
					return bad
				}
				if c.Name == nil || *c.Name == "" {
					complete = false
				} else {
					if !text(*c.Name) || strings.TrimSpace(*c.Name) == "" {
						return bad
					}
					credit.WriteString(*c.Name)
				}
				if c.Joinphrase != nil && *c.Joinphrase != "" {
					if !text(*c.Joinphrase) {
						return bad
					}
					credit.WriteString(*c.Joinphrase)
				}
				if credit.Len() > 1024 {
					return bad
				}
				return nil
			})
			if err != nil {
				return bad
			}
			// Nested artist names cannot substitute for absent credited names.
			if complete {
				r.Artist = credit.String()
			}
		}
		results = append(results, r)
		return nil
	})
	if err != nil || int64(n) > *response.Count || (n == 0 && *response.Count != 0) {
		return nil, bad
	}
	encoded, err := json.Marshal(results)
	if err != nil || len(encoded) > 64<<10 {
		return nil, bad
	}
	return results, nil
}

// SearchMusicBrainzRecordings saves review edits and discovery evidence only.
// Every request/retry and acceptance checks the saved review and actual source.
func (s *Store) SearchMusicBrainzRecordings(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string) (int, error) {
	var query string
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.SourceHash != sourceHash {
			return errors.New("recording search source changed; reload the review")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		var err error
		query, err = literalRecordingQuery(j.Shown("TITLE"), j.Shown("ARTIST"))
		if err != nil {
			return err
		}
		p := RecordingSearch{Source: j.Source, SourceHash: j.SourceHash}
		if j.RecordingSearch != nil {
			p = *j.RecordingSearch
		}
		p.Number++
		p.Status, p.Failure, p.Title, p.Artist, p.AttemptedAt = "incomplete", "", words(j.Shown("TITLE")), words(j.Shown("ARTIST")), time.Now().UTC()
		j.RecordingSearch = &p
		j.decision = "MusicBrainz recording search started. Discovery only; review remains unapproved."
		if p.Selected != nil {
			return checkRecordingObservationSize(*j)
		}
		return nil
	})
	if err != nil {
		return rev, err
	}
	rev = j.Revision
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error { return s.recheckLookup(id, j) }
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	var results []RecordingSearchResult
	if err == nil {
		defer done()
		if err = check(); err == nil {
			results, err = s.MusicBrainz.searchRecordings(ctx, query)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.current(id, j)
	if e != nil {
		return rev, e
	}
	if current.Source != j.Source {
		return rev, errors.New("recording search source changed; result discarded")
	}
	if e = s.checkTitleSource(current); e != nil {
		return rev, e
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	p := current.RecordingSearch
	switch {
	case err != nil:
		p.Status, p.Failure = "failed", "The recording search stopped before completion. Retry the search."
		var provider *ProviderError
		if errors.As(err, &provider) {
			p.Failure = provider.Message
		}
	case len(results) == 0:
		p.Status = "empty"
	default:
		p.Status, p.Results, p.ResultTitle, p.ResultArtist, p.ResultAt = "results", results, p.Title, p.Artist, time.Now().UTC()
		p.ResultRevision, p.Selected = current.Revision+1, nil
		current.DraftEditionReuse = nil
	}
	current.decision = "MusicBrainz recording search attempt: " + p.Status + ". Discovery evidence only; no identity, metadata, files or queue changed."
	if p.Selected != nil {
		if e = checkRecordingObservationSize(current); e != nil {
			return rev, e
		}
	}
	if e = s.save(&current); e != nil {
		return rev, e
	}
	var provider *ProviderError
	if err != nil && !errors.As(err, &provider) {
		return current.Revision, err
	}
	return current.Revision, nil
}
