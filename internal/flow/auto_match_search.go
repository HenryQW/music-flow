package flow

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// AutoMatchResult contains discovery evidence only; it does not approve identity.
type AutoMatchResult struct {
	Status           string
	Summary          string
	Attempts         []string
	Candidates       []string
	Searches         []AutoMatchSearch `json:",omitempty"`
	MatchingToken    string            `json:",omitempty"`
	HistoryTruncated bool              `json:",omitempty"`
	OmittedSearches  int               `json:",omitempty"`
}

// AutoMatchSearch retains one ordered provider response, including non-matches.
type AutoMatchSearch struct {
	Provider, Store, Title, Artist, Query, Failure string
	Skipped                                        int
	Omitted                                        int                     `json:",omitempty"`
	ITunes                                         []Candidate             `json:",omitempty"`
	Recordings                                     []RecordingSearchResult `json:",omitempty"`
}

type autoSearchTerms struct{ title, artist string }

const autoMatchArtistLimit = 16

var autoChineseLanguage = regexp.MustCompile(`^(zh|zho|chi|cmn)(-[a-z]{3}){0,3}(-[a-z]{4})?(-([a-z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*(-[0-9a-wy-z](-[a-z0-9]{2,8})+)*(-x(-[a-z0-9]{1,8})+)?$`)

// Imported language supports search variants only, never metadata authority.
func autoMatchLanguage(j Job, title string, artists []string) (bool, bool) {
	for _, value := range append([]string{title}, artists...) {
		for _, r := range value {
			if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) || r >= 0xff65 && r <= 0xff9f {
				return false, true
			}
		}
	}
	if j.MatchExcluded("LANGUAGE") {
		return false, false
	}
	chinese, other := false, false
	for key, values := range j.Proposed.Tags {
		if !strings.EqualFold(key, "LANGUAGE") {
			continue
		}
		for _, value := range values {
			v := strings.ToLower(strings.TrimSpace(value))
			parts := strings.FieldsFunc(v, func(r rune) bool { return r == '-' || r == '_' || r == '(' || unicode.IsSpace(r) })
			primary := ""
			if len(parts) > 0 {
				primary = parts[0]
			}
			if primary == "ja" || primary == "jpn" || primary == "japanese" || primary == "ko" || primary == "kor" || primary == "korean" {
				return false, true
			}
			if autoChineseLanguage.MatchString(v) || v == "chinese" || v == "mandarin" {
				chinese = true
			} else {
				other = true
			}
		}
	}
	return chinese && !other, false
}

// searchAutoMatch searches bounded variants of the imported values. A match is
// corroborated discovery evidence, not permission to publish or select an edition.
func (s *Store) searchAutoMatch(ctx context.Context, j Job) (AutoMatchResult, error) {
	result := AutoMatchResult{Status: "exhausted"}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	titles := j.Proposed.Tags["TITLE"]
	if !j.MatchExcluded("TITLE") && (len(titles) != 1 || !text(titles[0]) || strings.TrimSpace(titles[0]) == "") {
		result.Summary = "The imported title is missing or ambiguous."
		return result, nil
	}
	title := ""
	if !j.MatchExcluded("TITLE") {
		title = words(titles[0])
	}
	var artists []string
	for _, a := range j.Proposed.Tags["ARTIST"] {
		if j.MatchExcluded("ARTIST") {
			break
		}
		a = words(a)
		if a == "" || !text(a) {
			result.Summary = "An imported artist is missing or invalid."
			return result, nil
		}
		if !slices.ContainsFunc(artists, func(b string) bool { return same(a, b) }) {
			artists = append(artists, a)
		}
	}
	if len(artists) == 0 && !j.MatchExcluded("ARTIST") {
		result.Summary = "The imported artist is missing or invalid."
		return result, nil
	}
	if title == "" && len(artists) == 0 {
		result.Summary = "All search fields are excluded."
		return result, nil
	}
	importedChinese, veto := autoMatchLanguage(j, title, artists)
	limited := len(artists) > autoMatchArtistLimit
	if limited {
		artists = artists[:autoMatchArtistLimit]
	}
	chinese := func(field, value string) bool {
		if veto {
			return false
		}
		if importedChinese {
			return true
		}
		p := j.SearchVariantPreview
		if p == nil || p.Source != j.Source || p.SourceHash == "" || p.SourceHash != j.SourceHash {
			return false
		}
		f, ok := p.Fields[field]
		return ok && f.Original == value && strings.TrimSpace(f.LanguageEvidence) != ""
	}
	type conversionKey struct{ field, value, direction string }
	converted := map[conversionKey]string{}
	convert := func(field, value, direction string) (string, error) {
		if !chinese(field, value) {
			return value, nil
		}
		key := conversionKey{field, value, direction}
		if v, ok := converted[key]; ok {
			return v, nil
		}
		config, ok := searchConversion(direction)
		if !ok {
			return "", errors.New("Chinese conversion configuration is unavailable")
		}
		v, err := convertChineseWith(ctx, value, "/usr/bin/opencc", config.config)
		if err == nil {
			converted[key] = v
		}
		return v, err
	}
	var conversionFailed bool
	var terms []autoSearchTerms
	add := func(t, a string) {
		if (t == "" && !j.MatchExcluded("TITLE")) || (a == "" && !j.MatchExcluded("ARTIST")) || (t == "" && a == "") || slices.ContainsFunc(terms, func(v autoSearchTerms) bool {
			return strings.EqualFold(v.title, t) && strings.EqualFold(v.artist, a)
		}) {
			return
		}
		terms = append(terms, autoSearchTerms{t, a})
	}
	searchArtists := artists
	if len(searchArtists) == 0 {
		searchArtists = []string{""}
	}
	for _, artist := range searchArtists {
		for _, direction := range []string{"", "t2s", "s2t"} {
			t, a := title, artist
			if direction != "" {
				var err error
				if title != "" {
					t, err = convert("TITLE", title, direction)
				}
				if err == nil && artist != "" {
					a, err = convert("ARTIST", artist, direction)
				}
				if err != nil {
					if ctx.Err() != nil {
						return result, ctx.Err()
					}
					conversionFailed = true
					continue
				}
			}
			add(t, a)
			add(words(stripMatchBrackets(t)), words(stripMatchBrackets(a)))
		}
	}
	store := SuggestStore(title + " " + strings.Join(artists, " "))
	itunes := map[string]Candidate{}
	brainz := map[string]RecordingSearchResult{}
	incomplete := false
	var failures []string
	if conversionFailed {
		failures = append(failures, "Chinese search conversion unavailable")
	}
	failed := map[string]bool{}
	fail := func(service string, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var provider *ProviderError
		if !errors.As(err, &provider) {
			return err
		}
		failed[service] = true
		failures = append(failures, service+": "+clip(provider.Message))
		return nil
	}
	itunesQueries := map[string][]Candidate{}
	for _, term := range terms {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		query, queryErr := partialRecordingQuery(term.title, term.artist)
		itunesQuery := words(term.title + " " + term.artist)
		queryKey := strings.ToLower(itunesQuery)
		if !failed["iTunes"] {
			found, seen := itunesQueries[queryKey]
			if !seen {
				var skipped int
				var err error
				found, skipped, err = s.Catalogue.Search(ctx, store, itunesQuery, false)
				attempt := AutoMatchSearch{Provider: "iTunes", Store: store, Title: term.title, Artist: term.artist, Query: itunesQuery, Skipped: skipped, ITunes: found}
				if err != nil {
					attempt.Failure = clip(err.Error())
				}
				result.Searches = append(result.Searches, attempt)
				result.Attempts = append(result.Attempts, fmt.Sprintf("iTunes %s: %s / %s", store, term.title, term.artist))
				if err != nil {
					found = nil
					if err := fail("iTunes", err); err != nil {
						return result, err
					}
				} else {
					itunesQueries[queryKey] = found
					if skipped > 0 || len(found) >= 25 {
						incomplete = true
					}
				}
			}
			for _, c := range found {
				if c.Title == "" {
					incomplete = true
				}
				if autoPartialPlausible(term, c.Title, c.Artist) {
					key := fmt.Sprintf("iTunes:%s:%d:%d", store, c.CollectionID, c.TrackID)
					if old, ok := itunes[key]; !ok {
						result.Candidates = append(result.Candidates, key)
					} else if old != c {
						incomplete = true
					}
					itunes[key] = c
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if queryErr != nil {
			result.Attempts = append(result.Attempts, "MusicBrainz skipped a variant: "+queryErr.Error())
			continue
		}
		if !failed["MusicBrainz"] {
			records, err := s.MusicBrainz.searchRecordings(ctx, query)
			attempt := AutoMatchSearch{Provider: "MusicBrainz", Title: term.title, Artist: term.artist, Query: query, Recordings: records}
			if err != nil {
				attempt.Failure = clip(err.Error())
			}
			result.Searches = append(result.Searches, attempt)
			result.Attempts = append(result.Attempts, fmt.Sprintf("MusicBrainz: %s / %s", term.title, term.artist))
			if err != nil {
				if err := fail("MusicBrainz", err); err != nil {
					return result, err
				}
			} else {
				if len(records) >= recordingSearchLimit {
					incomplete = true
				}
				for _, c := range records {
					if term.artist != "" && c.Artist == "" && (term.title == "" || autoTitlePlausible(term.title, c.Title)) {
						incomplete = true
					}
					if autoPartialPlausible(term, c.Title, c.Artist) {
						key := "MusicBrainz:" + c.ID
						if old, ok := brainz[key]; !ok {
							result.Candidates = append(result.Candidates, key)
						} else if old.Title != c.Title || old.Artist != c.Artist || old.Disambiguation != c.Disambiguation || (old.Millis == nil) != (c.Millis == nil) || old.Millis != nil && c.Millis != nil && *old.Millis != *c.Millis {
							incomplete = true
						}
						brainz[key] = c
					}
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	slices.Sort(result.Candidates)
	result.Summary = "Search alternatives exhausted; review the candidate evidence."
	if len(failures) > 0 {
		result.Status = "retry"
		result.Summary = "Search incomplete: " + strings.Join(failures, "; ")
	}
	if limited {
		result.Summary += fmt.Sprintf(" Search limited to the first %d distinct artists; remaining artists require review.", autoMatchArtistLimit)
	}
	if incomplete {
		result.Summary += " Provider results were incomplete; review is required."
	}
	if limited || incomplete || len(failures) > 0 {
		return result, nil
	}
	if j.MatchExcluded("DURATION") || j.MatchExcluded("TITLE") || j.MatchExcluded("ARTIST") || len(itunes) != 1 || len(brainz) != 1 || len(artists) != 1 {
		return result, nil
	}
	var i Candidate
	var m RecordingSearchResult
	for _, c := range itunes {
		i = c
	}
	for _, c := range brainz {
		m = c
	}
	artistExact := slices.ContainsFunc(artists, func(a string) bool { return same(a, i.Artist) && same(a, m.Artist) })
	if !same(title, i.Title) || !same(title, m.Title) || !artistExact || m.Disambiguation != "" || j.Duration <= 0 || i.Millis <= 0 || m.Millis == nil || *m.Millis <= 0 || !durationWithin(i.Millis, j.Duration, 3000) || !durationWithin(*m.Millis, j.Duration, 3000) || !durationWithin(i.Millis, float64(*m.Millis)/1000, 3000) {
		return result, nil
	}
	if album := j.Proposed.Value("ALBUM"); !j.MatchExcluded("ALBUM") && album != "" && !same(album, i.Album) {
		return result, nil
	}
	for _, p := range []struct {
		key, raw string
		got      int
	}{{"DISCNUMBER", j.Proposed.Value("DISCNUMBER"), i.Disc}, {"TRACKNUMBER", j.Proposed.Value("TRACKNUMBER"), i.Track}} {
		if !j.MatchExcluded(p.key) && p.raw != "" {
			n, err := strconv.Atoi(strings.SplitN(p.raw, "/", 2)[0])
			if err != nil || n <= 0 || n != p.got {
				return result, nil
			}
		}
	}
	result.Status = "matched"
	result.Summary = "One recording candidate is corroborated by both providers; edition and identity still require review."
	return result, nil
}

func autoTitlePlausible(a, b string) bool {
	a, b = strings.ToLower(words(stripMatchBrackets(a))), strings.ToLower(words(stripMatchBrackets(b)))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	for _, separator := range []string{" - ", " – ", " — ", ": "} {
		if strings.HasPrefix(a, b+separator) || strings.HasPrefix(b, a+separator) {
			return true
		}
	}
	return false
}

func autoPlausible(title string, artists []string, candidateTitle, candidateArtist string) bool {
	if !autoTitlePlausible(title, candidateTitle) {
		return false
	}
	return slices.ContainsFunc(artists, func(a string) bool { return same(stripMatchBrackets(a), stripMatchBrackets(candidateArtist)) })
}

func autoPartialPlausible(term autoSearchTerms, title, artist string) bool {
	return (term.title == "" || autoTitlePlausible(term.title, title)) && (term.artist == "" || same(stripMatchBrackets(term.artist), stripMatchBrackets(artist)))
}
