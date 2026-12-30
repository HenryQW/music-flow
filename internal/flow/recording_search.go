package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const recordingSearchLimit = 25

// RecordingSearchResult is discovery evidence, never an identity or field choice.
// Release data, scores and provider URLs are deliberately not retained.
type RecordingSearchResult struct {
	ID, Title, Artist, Disambiguation string
	Millis                            *int64
	Video                             bool     `json:",omitempty"`
	Albums                            []string `json:",omitempty"` // the first releases of the answer
	MoreAlbums                        int      `json:",omitempty"`
}

// maxRecordingAlbums limits the releases that a result names.
const maxRecordingAlbums = 3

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
	Source, SourceHash           string
	Number                       int
	Status, Failure              string
	Method, ResultMethod         string `json:",omitempty"`
	ImportedID, ResultImportedID string `json:",omitempty"`
	Title, Artist                string
	AttemptedAt                  time.Time
	Results                      []RecordingSearchResult
	ResultTitle, ResultArtist    string
	ResultAt                     time.Time
	ResultRevision               int
	HistoryOmitted               int                   `json:",omitempty"`
	Selected                     *RecordingObservation `json:",omitempty"`
}

// literalRecordingQuery escapes Lucene syntax before URL encoding. Callers
// supply literal text, not a query language or a provider address.
func literalRecordingQuery(title, artist string) (string, error) {
	if words(title) == "" || words(artist) == "" {
		return "", errors.New("recording search needs a title and artist of 1 to 300 bytes each")
	}
	return partialRecordingQuery(title, artist)
}

func partialRecordingQuery(title, artist string) (string, error) {
	title, artist = words(title), words(artist)
	if len(title) > 300 || len(artist) > 300 || (title != "" && !text(title)) || (artist != "" && !text(artist)) || (title == "" && artist == "") {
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
	var parts []string
	if title != "" {
		parts = append(parts, `recording:"`+escape(title)+`"`)
	}
	if artist != "" {
		parts = append(parts, `artist:"`+escape(artist)+`"`)
	}
	return strings.Join(parts, " AND "), nil
}

func (c *MusicBrainz) searchRecordings(ctx context.Context, query, album string) ([]RecordingSearchResult, error) {
	body, err := c.get(ctx, "/ws/2/recording/?"+url.Values{"query": {query}, "fmt": {"json"}, "limit": {"25"}}.Encode())
	if err != nil {
		return nil, err
	}
	results, err := readRecordingSearch(ctx, body, album)
	if err != nil {
		return nil, &ProviderError{"MusicBrainz returned an unreadable or oversized recording search response."}
	}
	return results, nil
}

// readRecordingSearch names the album of the file among the few albums that it
// keeps of each recording.
func readRecordingSearch(ctx context.Context, body []byte, album string) ([]RecordingSearchResult, error) {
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
			Video          any
			Releases       json.RawMessage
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
		// These two only help a person to compare. An odd value is no reason to
		// refuse the whole answer.
		r.Video = record.Video == true
		var releases []struct{ Title any }
		_ = json.Unmarshal(record.Releases, &releases)
		listed := map[string]bool{}
		for _, release := range releases {
			title, _ := release.Title.(string)
			if strings.TrimSpace(title) == "" || !text(title) || len(title) > 200 || listed[title] {
				continue
			}
			listed[title] = true
			r.Albums = append(r.Albums, title)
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
	keepAlbums(ctx, results, album)
	encoded, err := json.Marshal(results)
	if err == nil && len(encoded) > 64<<10 {
		for i := range results {
			results[i].Albums, results[i].MoreAlbums = nil, 0
		}
		encoded, err = json.Marshal(results)
	}
	if err != nil || len(encoded) > 64<<10 {
		return nil, bad
	}
	return results, nil
}

// keepAlbums keeps the first albums of each result and the album of the file.
func keepAlbums(ctx context.Context, results []RecordingSearchResult, album string) {
	texts := []string{album}
	for _, r := range results {
		if len(r.Albums) > maxRecordingAlbums {
			texts = append(texts, r.Albums...)
		}
	}
	if len(texts) == 1 {
		return
	}
	// Without the Chinese converter only the other script is missed.
	compare, _ := newMatchText(ctx, texts...)
	for i := range results {
		r := &results[i]
		if len(r.Albums) <= maxRecordingAlbums {
			continue
		}
		if at := compare.index(r.Albums, album); at >= maxRecordingAlbums {
			r.Albums[maxRecordingAlbums-1] = r.Albums[at]
		}
		r.MoreAlbums = len(r.Albums) - maxRecordingAlbums
		r.Albums = slices.Clone(r.Albums[:maxRecordingAlbums])
	}
}

// FingerprintRecordingIDs returns bounded saved evidence, not evidence about
// the current bytes. The request path checks those bytes separately.
func (j Job) FingerprintRecordingIDs() []string {
	f := j.AcoustID
	if j.fingerprintExcluded() || !j.CanLookup() || j.SourceHash == "" || f == nil || f.At.IsZero() || f.SourceHash != j.SourceHash {
		return nil
	}
	ids := f.Recordings()
	if len(ids) == 0 || len(ids) > recordingSearchLimit {
		return nil
	}
	for _, id := range ids {
		if !mbid.MatchString(id) {
			return nil
		}
	}
	return ids
}

// recordingIdentifierAlias also recognizes non-ASCII letters in place of a
// single ASCII character, so a confusable spelling cannot hide a conflict.
func recordingIdentifierAlias(key string) bool {
	const target = "MUSICBRAINZTRACKID"
	if normalized(key) == target {
		return true
	}
	var skeleton []rune
	for _, r := range strings.ToUpper(key) {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			skeleton = append(skeleton, r)
		case r >= 'Ａ' && r <= 'Ｚ':
			skeleton = append(skeleton, r-'Ａ'+'A')
		case r >= '０' && r <= '９':
			skeleton = append(skeleton, r-'０'+'0')
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			skeleton = append(skeleton, '?')
		}
	}
	if len(skeleton) != len(target) {
		return false
	}
	for i, r := range skeleton {
		if r != '?' && r != rune(target[i]) {
			return false
		}
	}
	return true
}

// ImportedRecordingID reads only an unambiguous imported MusicBrainz recording tag.
// Other provider identifiers and release-track identifiers never supply this value.
func (j Job) ImportedRecordingID() string {
	if !j.CanLookup() || j.SourceHash == "" {
		return ""
	}
	var id string
	for key, values := range j.Proposed.Tags {
		if !recordingIdentifierAlias(key) || j.MatchExcluded(key) {
			continue
		}
		upper := strings.ToUpper(key)
		if (upper != "MUSICBRAINZ_TRACKID" && upper != "MUSICBRAINZ TRACK ID") || id != "" || len(values) != 1 {
			return ""
		}
		for i := 0; i < len(key); i++ {
			if key[i] >= 0x80 {
				return ""
			}
		}
		id = strings.ToLower(strings.TrimSpace(values[0]))
		if !mbid.MatchString(id) {
			return ""
		}
	}
	return id
}

// SearchMusicBrainzRecordings saves review edits and discovery evidence only.
// Every request/retry and acceptance checks the saved review and actual source.
func (s *Store) SearchMusicBrainzRecordings(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string, terms ...map[string]string) (int, error) {
	return s.searchMusicBrainzRecordings(ctx, id, rev, sourceHash, draft, "title and artist", "", terms...)
}

// SearchFingerprintRecordings explicitly searches the saved fingerprint IDs.
func (s *Store) SearchFingerprintRecordings(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string) (int, error) {
	return s.searchMusicBrainzRecordings(ctx, id, rev, sourceHash, draft, "saved fingerprint identifiers", "")
}

// SearchImportedRecording explicitly searches one unapproved imported identifier.
func (s *Store) SearchImportedRecording(ctx context.Context, id int64, rev int, sourceHash, consentedID string, draft map[string]string) (int, error) {
	return s.searchMusicBrainzRecordings(ctx, id, rev, sourceHash, draft, "imported recording identifier", consentedID)
}

// currentExactBody is called under the store lock. The guarded save checks
// these bytes again under SQLite's writer lock before replacing them.
func (s *Store) currentExactBody(id int64, expected string) (Job, error) {
	j, body, err := s.getWithBody(id)
	if err != nil {
		return j, err
	}
	if body != expected || !j.CanLookup() {
		return j, errors.New("the review changed during the lookup; reload and try again")
	}
	if j.hasCollectionEvidence() {
		if err := j.checkCollectionEvidence(); err != nil {
			return j, err
		}
	}
	return j, nil
}

func (s *Store) searchMusicBrainzRecordings(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string, method, consentedID string, terms ...map[string]string) (int, error) {
	var query string
	var ids []string
	begin := s.beginReview
	if method == "imported recording identifier" {
		begin = s.beginReviewExact
	}
	j, err := begin(id, rev, draft, func(j *Job) error {
		if j.SourceHash != sourceHash {
			return errors.New("recording search source changed; reload the review")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := j.requireManualDateDiscard(); err != nil {
			return err
		}
		if method == "saved fingerprint identifiers" {
			ids = j.FingerprintRecordingIDs()
			if len(ids) == 0 {
				return errors.New("recording search needs current saved fingerprint evidence with 1 to 25 valid recording identifiers")
			}
		} else if method == "imported recording identifier" {
			imported := j.ImportedRecordingID()
			if imported == "" {
				return errors.New("recording search needs exactly one valid, unambiguous imported MusicBrainz recording identifier")
			}
			if imported != consentedID {
				return errors.New("imported recording identifier changed; reload the review before searching")
			}
			ids = []string{imported}
		}
		title, artist := j.Shown("TITLE"), j.Shown("ARTIST")
		if method == "title and artist" && len(terms) > 0 {
			title, artist = searchTerm(terms[0], "TITLE", title), searchTerm(terms[0], "ARTIST", artist)
		}
		if j.MatchExcluded("TITLE") {
			title = ""
		}
		if j.MatchExcluded("ARTIST") {
			artist = ""
		}
		if method == "title and artist" && ((!j.MatchExcluded("TITLE") && words(title) == "") || (!j.MatchExcluded("ARTIST") && words(artist) == "")) {
			return errors.New("recording search needs title and artist unless excluded")
		}
		if len(ids) > 0 {
			terms := make([]string, len(ids))
			for i, id := range ids {
				terms[i] = `rid:"` + id + `"`
			}
			query = strings.Join(terms, " OR ")
		} else {
			var err error
			query, err = partialRecordingQuery(title, artist)
			if err != nil {
				return err
			}
		}
		p := RecordingSearch{Source: j.Source, SourceHash: j.SourceHash}
		if j.RecordingSearch != nil {
			p = *j.RecordingSearch
		}
		p.Number++
		p.Status, p.Failure, p.Title, p.Artist, p.AttemptedAt = "incomplete", "", words(title), words(artist), time.Now().UTC()
		p.Method, p.ImportedID = method, consentedID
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
	var savedBody string
	if method == "imported recording identifier" {
		body, e := json.Marshal(j)
		if e != nil {
			return rev, e
		}
		savedBody = string(body)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		if savedBody == "" {
			return s.recheckLookup(id, j)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		current, e := s.currentExactBody(id, savedBody)
		if e != nil {
			return e
		}
		return s.checkTitleSource(current)
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	var results []RecordingSearchResult
	if err == nil {
		defer done()
		if err = check(); err == nil {
			results, err = s.MusicBrainz.searchRecordings(ctx, query, j.Proposed.Value("ALBUM"))
			if err == nil && len(ids) > 0 {
				for _, result := range results {
					if !slices.Contains(ids, result.ID) {
						results = nil
						err = &ProviderError{"MusicBrainz returned a recording outside the submitted identifiers."}
						break
					}
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var current Job
	var e error
	if savedBody != "" {
		current, e = s.currentExactBody(id, savedBody)
	} else {
		current, e = s.current(id, j)
	}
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
		p.ResultMethod, p.ResultImportedID = p.Method, p.ImportedID
		p.ResultRevision, p.Selected, p.HistoryOmitted = current.Revision+1, nil, 0
		current.retireRecordingChoices()
	}
	current.decision = "MusicBrainz recording search attempt: " + p.Status + ". Discovery evidence only; no identity, metadata, files or queue changed."
	if p.Selected != nil {
		if e = checkRecordingObservationSize(current); e != nil {
			return rev, e
		}
	}
	if savedBody != "" {
		e = s.saveIfBody(&current, savedBody)
	} else {
		e = s.save(&current)
	}
	if e != nil {
		return rev, e
	}
	var provider *ProviderError
	if err != nil && !errors.As(err, &provider) {
		return current.Revision, err
	}
	return current.Revision, nil
}
