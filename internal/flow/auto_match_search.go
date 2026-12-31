package flow

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
	Names            map[string]string `json:",omitempty"` // title and artist of each candidate
	Song             *AutoMatchSong    `json:",omitempty"` // the matched recording beside the file tags
	NotOffered       []string          `json:",omitempty"` // songs of the answers that are no candidate, with the reason
	Searches         []AutoMatchSearch `json:",omitempty"`
	MatchingToken    string            `json:",omitempty"`
	Inputs           string            `json:",omitempty"` // autoMatchInputs of the search
	HistoryTruncated bool              `json:",omitempty"`
	OmittedSearches  int               `json:",omitempty"`
	SourceHash       string            `json:",omitempty"` // the content that the search compared
	Ignored          []string          `json:",omitempty"` // fields that a person kept out of the search
	// A match with the status "kept" is an earlier one. It stays until a new
	// search succeeds: Kept says why a search runs again, Failed how the last one
	// ended. Changed means that the file has other content than the match knew.
	Kept, Failed string `json:",omitempty"`
	Changed      bool   `json:",omitempty"`
	// Saved are the candidates of earlier searches, see lists.
	Saved []AutoMatchResult `json:",omitempty"`
	// Stopped says that no more attempt starts by itself. AutoMatchStatus sets it.
	Stopped bool `json:"-"`
	// Waiting says that a search waits or runs, and Earlier that the candidates are
	// those of an earlier search. AutoMatchStatus sets both.
	Waiting, Earlier bool `json:"-"`
	// EarlierContent explains a hidden search when automatic matching is off.
	EarlierContent bool `json:"-"`
}

// shortened limits the number and the length of all texts. The searches stay.
func (r AutoMatchResult) shortened() AutoMatchResult {
	first := func(values []string, limit int) []string {
		var out []string
		for _, v := range values[:min(len(values), limit)] {
			out = append(out, clip(v))
		}
		return out
	}
	// A part of a list, or a part of a name, would answer a warning that stays true.
	whole := func(values []string) []string {
		if len(values) > autoMatchArtistLimit || !slices.Equal(first(values, len(values)), values) {
			return nil
		}
		return values
	}
	r.Summary, r.Kept, r.Failed = clip(r.Summary), clip(r.Kept), clip(r.Failed)
	r.Attempts = first(r.Attempts, maxAutoMatchAttempts)
	if r.Song != nil {
		song := AutoMatchSong{ID: r.Song.ID, Rules: r.Song.Rules, Partial: clip(r.Song.Partial)}
		for _, f := range r.Song.Fields {
			f.File, f.Match, f.Kind, f.Note = clip(f.File), clip(f.Match), clip(f.Kind), clip(f.Note)
			f.Other, f.Missing, f.Values = clip(f.Other), whole(f.Missing), whole(f.Values)
			song.Fields = append(song.Fields, f)
		}
		r.Song = &song
	}
	r.NotOffered = first(r.NotOffered, autoMatchNotOffered+1)
	keys := r.Candidates[:min(len(r.Candidates), 128)]
	r.Candidates = first(keys, len(keys))
	names := r.Names
	r.Names = nil
	for _, key := range keys {
		if name, ok := names[key]; ok {
			if r.Names == nil {
				r.Names = map[string]string{}
			}
			r.Names[key] = clip(name)
		}
	}
	return r
}

// AutoMatchSearch retains one ordered provider response, including non-matches.
type AutoMatchSearch struct {
	Provider, Store, Title, Artist, Query, Failure string
	Skipped                                        int
	Omitted                                        int                     `json:",omitempty"`
	ITunes                                         []Candidate             `json:",omitempty"`
	Recordings                                     []RecordingSearchResult `json:",omitempty"`
	// Reasons says for each song of the list why it is no candidate, by candidate key.
	Reasons map[string]string `json:",omitempty"`
}

// WhyNotOffered returns nothing for a song of the list that is a candidate.
func (a AutoMatchSearch) WhyNotOffered(song any) string {
	switch c := song.(type) {
	case Candidate:
		return a.Reasons[itunesCandidateKey(a.Store, c)]
	case RecordingSearchResult:
		return a.Reasons["MusicBrainz:"+c.ID]
	}
	return ""
}

func itunesCandidateKey(store string, c Candidate) string {
	return fmt.Sprintf("iTunes:%s:%d:%d", store, c.CollectionID, c.TrackID)
}

type autoSearchTerms struct{ title, artist string }

const autoMatchArtistLimit = 16

// autoMatchNotOffered limits the songs that Review names one by one.
const autoMatchNotOffered = 20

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
	offer := func(key, title, artist string) {
		if result.Names == nil {
			result.Names = map[string]string{}
		}
		result.Candidates = append(result.Candidates, key)
		result.Names[key] = title + " · " + artist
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
		failures = append(failures, service+": "+strings.TrimSuffix(clip(provider.Message), "."))
		return nil
	}
	folded := scriptFold{}
	// judge returns why a returned song is no candidate. Simplified and
	// Traditional text can make a song a candidate, but never an automatic
	// match: that compares the exact text below.
	judge := func(term autoSearchTerms, title, artist string) string {
		reason := autoDropReason(term, title, artist)
		if reason == "" || veto {
			return reason
		}
		return autoDropReason(autoSearchTerms{folded.of(term.title), folded.of(term.artist)}, folded.of(title), folded.of(artist))
	}
	fold := func(term autoSearchTerms, texts []string) error {
		if veto {
			return nil
		}
		err := folded.add(ctx, append(texts, term.title, term.artist)...)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && !conversionFailed {
			conversionFailed = true
			failures = append(failures, "Chinese search conversion unavailable")
		}
		return nil
	}
	type refusedSong struct {
		key, provider, title, artist, reason string
		millis                               int64
		near                                 bool
	}
	var refused []refusedSong
	refuse := func(search int, song refusedSong) {
		if search >= 0 {
			if result.Searches[search].Reasons == nil {
				result.Searches[search].Reasons = map[string]string{}
			}
			result.Searches[search].Reasons[song.key] = song.reason
		}
		song.near = song.reason != autoBothDiffer && (song.reason != autoTitleDiffers || !j.MatchExcluded("DURATION") && durationWithin(song.millis, j.Duration, 3000))
		if i := slices.IndexFunc(refused, func(r refusedSong) bool { return r.key == song.key }); i < 0 {
			refused = append(refused, song)
		} else if song.near && !refused[i].near {
			refused[i] = song
		}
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
			search := -1
			if !seen {
				var skipped int
				var err error
				found, skipped, err = s.Catalogue.Search(ctx, store, itunesQuery, false)
				attempt := AutoMatchSearch{Provider: "iTunes", Store: store, Title: term.title, Artist: term.artist, Query: itunesQuery, Skipped: skipped, ITunes: found}
				if err != nil {
					attempt.Failure = clip(err.Error())
				}
				result.Searches = append(result.Searches, attempt)
				search = len(result.Searches) - 1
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
			var texts []string
			for _, c := range found {
				texts = append(texts, c.Title, c.Artist)
			}
			if err := fold(term, texts); err != nil {
				return result, err
			}
			for _, c := range found {
				if c.Title == "" {
					incomplete = true
				}
				key := itunesCandidateKey(store, c)
				if reason := judge(term, c.Title, c.Artist); reason != "" {
					refuse(search, refusedSong{key: key, provider: "iTunes " + store, title: c.Title, artist: c.Artist, reason: reason, millis: c.Millis})
					continue
				}
				if old, ok := itunes[key]; !ok {
					offer(key, c.Title, c.Artist)
				} else if old != c {
					incomplete = true
				}
				itunes[key] = c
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
			records, err := s.MusicBrainz.searchRecordings(ctx, query, j.Proposed.Value("ALBUM"))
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
				var texts []string
				for _, c := range records {
					texts = append(texts, c.Title, c.Artist)
				}
				if err := fold(term, texts); err != nil {
					return result, err
				}
				for _, c := range records {
					if term.artist != "" && c.Artist == "" && (term.title == "" || autoTitlePlausible(term.title, c.Title)) {
						incomplete = true
					}
					key := "MusicBrainz:" + c.ID
					if reason := judge(term, c.Title, c.Artist); reason != "" {
						var millis int64
						if c.Millis != nil {
							millis = *c.Millis
						}
						refuse(len(result.Searches)-1, refusedSong{key: key, provider: "MusicBrainz", title: c.Title, artist: c.Artist, reason: reason, millis: millis})
						continue
					}
					if old, ok := brainz[key]; !ok {
						offer(key, c.Title, c.Artist)
					} else if old.Title != c.Title || old.Artist != c.Artist || old.Disambiguation != c.Disambiguation || (old.Millis == nil) != (c.Millis == nil) || old.Millis != nil && c.Millis != nil && *old.Millis != *c.Millis {
						incomplete = true
					}
					brainz[key] = c
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	slices.Sort(result.Candidates)
	// Another variant of the search terms can still accept a refused song.
	for _, search := range result.Searches {
		maps.DeleteFunc(search.Reasons, func(key, _ string) bool { return slices.Contains(result.Candidates, key) })
	}
	refused = slices.DeleteFunc(refused, func(song refusedSong) bool { return slices.Contains(result.Candidates, song.key) })
	near := map[bool]int{} // by MusicBrainz or not
	brainzSong := func(song refusedSong) bool { return song.provider == "MusicBrainz" }
	for _, song := range refused {
		if song.near {
			near[brainzSong(song)]++
		}
	}
	// Each source has half of the places, and those that the other does not use.
	places := map[bool]int{}
	for _, source := range []bool{false, true} {
		places[source] = max(autoMatchNotOffered/2, autoMatchNotOffered-near[!source])
	}
	others := 0
	for _, song := range refused {
		if !song.near || places[brainzSong(song)] == 0 {
			others++
			continue
		}
		places[brainzSong(song)]--
		length := "unknown length"
		if song.millis > 0 {
			length = fmt.Sprintf("%d:%02d", song.millis/60000, song.millis/1000%60)
		}
		result.NotOffered = append(result.NotOffered, fmt.Sprintf("%s: “%s” by %s (%s) is not offered, because %s.", song.provider, song.title, song.artist, length, song.reason))
	}
	if others > 0 {
		result.NotOffered = append(result.NotOffered, fmt.Sprintf("More songs in the answers that are not offered: %d. Match history gives the reason for each.", others))
	}
	result.Summary = "Search alternatives exhausted; review the candidate evidence."
	if len(failures) > 0 {
		result.Status = "retry"
		result.Summary = "Search incomplete: " + strings.Join(failures, ". ") + "."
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

const (
	autoTitleDiffers  = "the title differs from the source"
	autoArtistDiffers = "the artist differs from the source"
	autoBothDiffer    = "the title and the artist differ from the source"
)

// autoDropReason returns nothing for a song that is a candidate for the terms.
func autoDropReason(term autoSearchTerms, title, artist string) string {
	titleOK := term.title == "" || autoTitlePlausible(term.title, title)
	artistOK := term.artist == "" || same(stripMatchBrackets(term.artist), stripMatchBrackets(artist))
	switch {
	case titleOK && artistOK:
		return ""
	case titleOK:
		return autoArtistDiffers
	case artistOK:
		return autoTitleDiffers
	}
	return autoBothDiffer
}
