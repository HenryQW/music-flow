package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// AutoMatchSong names the recording of an automatic match and compares it with
// the tags of the file. It is evidence for a person, never a field choice.
type AutoMatchSong struct {
	ID     string
	Fields []AutoMatchField
	// Partial is the failure of the lookup when the names come from the checked
	// release instead: no aliases and no other albums.
	Partial string `json:",omitempty"`
}

// AutoMatchField is one value of the file beside the value of the match.
type AutoMatchField struct {
	Name, File, Match string
	State             string // one of the matchField constants
}

const (
	matchFieldSame    = "same"
	matchFieldSimilar = "similar" // the same song or singer, written in another way
	matchFieldDiffers = "differs"
	matchFieldUnknown = "unknown" // one side has no value
)

// Warnings names the fields that make the match another song than the tags say:
// the title and the artist. An album differs often, because a recording is on
// many releases.
func (m *AutoMatchSong) Warnings() []string {
	var names []string
	if m != nil {
		for _, f := range m.Fields {
			if f.State == matchFieldDiffers && (f.Name == "Title" || f.Name == "Artist") {
				names = append(names, strings.ToLower(f.Name))
			}
		}
	}
	return names
}

// mbSong is the answer of a recording lookup. The artists carry their aliases,
// so that a Latin spelling of a Chinese name is no difference.
type mbSong struct {
	ID, Title string
	Length    *int64
	Credit    []mbSongCredit `json:"artist-credit"`
	Releases  []struct{ Title string }
}

type mbSongCredit struct {
	Name, Joinphrase string
	Artist           struct {
		Name    string
		Aliases []struct{ Name string }
	}
}

// mbLinkedLimit is the most releases that MusicBrainz lists with one recording.
const mbLinkedLimit = 25

func (c *MusicBrainz) song(ctx context.Context, id string) (mbSong, error) {
	unreadable := &ProviderError{"MusicBrainz returned data that could not be read."}
	body, err := c.get(ctx, "/ws/2/recording/"+id+"?"+url.Values{"inc": {"artist-credits releases aliases"}, "fmt": {"json"}}.Encode())
	if err != nil {
		return mbSong{}, err
	}
	var r mbSong
	// A merged recording answers with its new identifier.
	if json.Unmarshal(body, &r) != nil || !mbid.MatchString(r.ID) || !text(r.Title) || r.Length != nil && *r.Length < 0 || len(r.Credit) == 0 {
		return mbSong{}, unreadable
	}
	for _, credit := range r.Credit {
		if !text(credit.Name) || credit.Joinphrase != "" && !text(credit.Joinphrase) {
			return mbSong{}, unreadable
		}
	}
	for _, release := range r.Releases {
		if !text(release.Title) {
			return mbSong{}, unreadable
		}
	}
	return r, nil
}

// artistSeparator splits the text of several artists. Both sides are split in
// the same way, so a name that holds one of these signs still compares equal.
var artistSeparator = regexp.MustCompile(`(?i)\s*[/;,&+×、，；／＆]\s*|[\s(（\[［【]+(?:(?:feat|ft)\.\s*|(?:feat|ft|featuring|with|vs\.?|x|and)\s+)`)

const openBrackets, closeBrackets = "(（[［【", ")）]］】"

// artistNames returns the spellings of each name in the values: the whole name,
// also when a separator cut a pair of brackets, and the name without brackets.
func artistNames(values ...string) (names [][]string) {
	for _, value := range values {
		for _, name := range artistSeparator.Split(words(value), -1) {
			opened, closed := 0, 0
			for _, r := range name {
				if strings.ContainsRune(openBrackets, r) {
					opened++
				} else if strings.ContainsRune(closeBrackets, r) {
					closed++
				}
			}
			if closed > opened {
				name = strings.TrimRight(name, closeBrackets+" ")
			}
			var spellings []string
			add := func(v string) {
				if v = words(v); v != "" && !slices.Contains(spellings, v) {
					spellings = append(spellings, v)
				}
			}
			add(name)
			add(stripMatchBrackets(name))
			if opened > closed {
				add(name[:strings.LastIndexAny(name, openBrackets)])
			}
			if len(spellings) > 0 {
				names = append(names, spellings)
			}
		}
	}
	return names
}

var (
	bracketText = regexp.MustCompile(`[(（\[［【]([^()（）\[\]［］【】]*)[)）\]］】]`)
	guestText   = regexp.MustCompile(`(?i)^\s*(?:feat|ft|featuring|with)\b`)
	bracketWord = regexp.MustCompile(`\p{Han}|\p{N}+|[^\p{Han}\P{L}]+`)
)

// bracketsDiffer reports two titles whose brackets name different things, such
// as "(No. 1)" and "(No. 2)". One text inside the other, such as "(Live)" and
// "(Live 2001)", is no difference, and the names of guests do not count.
func bracketsDiffer(a, b string) bool {
	parts := func(title string) (found []string) {
		for _, m := range bracketText.FindAllStringSubmatch(title, -1) {
			if !guestText.MatchString(m[1]) {
				found = append(found, bracketWord.FindAllString(strings.ToLower(m[1]), -1)...)
			}
		}
		return found
	}
	within := func(all, some []string) bool {
		return !slices.ContainsFunc(some, func(v string) bool { return !slices.Contains(all, v) })
	}
	left, right := parts(a), parts(b)
	return !within(left, right) && !within(right, left)
}

// matchedSong looks up the recording and compares the file with it. e is the
// checked release of the file tags, or nothing. It also answers for a failed
// lookup, with less detail.
func (s *Store) matchedSong(ctx context.Context, j Job, id string, e *Evidence) (*AutoMatchSong, error) {
	r, err := s.MusicBrainz.song(ctx, id)
	partial := ""
	if err != nil {
		var provider *ProviderError
		if !errors.As(err, &provider) || e == nil || e.RecordingTitle == "" || e.RecordingArtist == "" {
			return nil, err
		}
		partial = clip(err.Error())
		r = mbSong{Title: e.RecordingTitle}
		if e.Millis > 0 {
			r.Length = &e.Millis
		}
		r.Credit = append(r.Credit, mbSongCredit{Name: e.RecordingArtist})
	}
	song, err := compareSong(ctx, j, id, r, e)
	if song != nil {
		song.Partial = partial
	}
	return song, err
}

func compareSong(ctx context.Context, j Job, id string, r mbSong, e *Evidence) (*AutoMatchSong, error) {
	var credit strings.Builder
	var credited [][]string // each artist of the match, with all known spellings
	for _, c := range r.Credit {
		credit.WriteString(c.Name + c.Joinphrase)
		spellings := []string{words(c.Name), words(c.Artist.Name)}
		for _, alias := range c.Artist.Aliases {
			spellings = append(spellings, words(alias.Name))
		}
		credited = append(credited, spellings)
	}
	albums := make([]string, 0, len(r.Releases)+1)
	if e != nil && e.ReleaseTitle != "" {
		albums = append(albums, e.ReleaseTitle)
	}
	for _, release := range r.Releases {
		if !slices.Contains(albums, release.Title) {
			albums = append(albums, release.Title)
		}
	}
	title, album := strings.Join(j.Proposed.Tags["TITLE"], " / "), strings.Join(j.Proposed.Tags["ALBUM"], " / ")
	artists := j.Proposed.Tags["ARTIST"]
	folded := scriptFold{}
	texts := append([]string{title, r.Title, album}, albums...)
	names := artistNames(artists...)
	texts = append(append(texts, artists...), credit.String())
	for _, spellings := range append(slices.Clone(names), credited...) {
		texts = append(texts, spellings...)
	}
	// Without the converter, Simplified and Traditional text can look different.
	// That gives a warning too many, never one too few.
	if err := folded.add(ctx, texts...); err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	compare := func(file, match string) string {
		switch {
		case words(file) == "" || words(match) == "":
			return matchFieldUnknown
		case same(folded.of(file), folded.of(match)):
			return matchFieldSame
		case autoTitlePlausible(folded.of(file), folded.of(match)) && !bracketsDiffer(folded.of(file), folded.of(match)):
			return matchFieldSimilar
		}
		return matchFieldDiffers
	}
	song := &AutoMatchSong{ID: id}
	song.Fields = append(song.Fields, AutoMatchField{"Title", title, r.Title, compare(title, r.Title)})

	state := matchFieldUnknown
	if len(names) > 0 {
		known := func(spellings []string, name ...string) bool {
			return slices.ContainsFunc(spellings, func(v string) bool {
				return slices.ContainsFunc(name, func(n string) bool { return same(folded.of(v), folded.of(n)) })
			})
		}
		// A credit such as "A & B" can be one artist or two, so the parts count too.
		parts := append([][]string{}, credited...)
		for _, spellings := range credited {
			if split := artistNames(spellings[0]); len(split) > 1 {
				parts = append(parts, split...)
				for _, name := range split {
					texts = append(texts, name...)
				}
			}
		}
		_ = folded.add(ctx, texts...)
		found, missing := 0, 0
		for _, name := range names {
			if slices.ContainsFunc(parts, func(spellings []string) bool { return known(spellings, name...) }) {
				found++
			} else {
				missing++
			}
		}
		absent := 0
		for _, spellings := range credited {
			if !slices.ContainsFunc(names, func(name []string) bool { return known(spellings, name...) }) {
				absent++
			}
		}
		whole := slices.ContainsFunc(credited, func(spellings []string) bool { return known(spellings, strings.Join(artists, " / ")) })
		switch {
		case whole && len(credited) == 1, missing == 0 && absent == 0, known([]string{credit.String()}, strings.Join(artists, " / ")):
			state = matchFieldSame
		case found > 0 && (missing == 0 || absent == 0):
			state = matchFieldSimilar
		default:
			state = matchFieldDiffers
		}
	}
	song.Fields = append(song.Fields, AutoMatchField{"Artist", strings.Join(artists, " / "), credit.String(), state})

	field := AutoMatchField{Name: "Album", File: album, State: matchFieldUnknown}
	if len(albums) > 0 {
		best := 0
		for _, want := range []string{matchFieldSame, matchFieldSimilar} {
			if i := slices.IndexFunc(albums, func(v string) bool { return compare(album, v) == want }); i >= 0 {
				best = i
				break
			}
		}
		field.Match, field.State = albums[best], compare(album, albums[best])
		if field.State == matchFieldDiffers && len(r.Releases) >= mbLinkedLimit {
			field.State = matchFieldUnknown // The album can be one that the answer left out.
		}
		if more := len(albums) - 1; more > 0 {
			field.Match += fmt.Sprintf(" (and %d more)", more)
		}
	}
	song.Fields = append(song.Fields, field)

	length := AutoMatchField{Name: "Duration", State: matchFieldUnknown}
	if j.Duration > 0 {
		length.File = clock(int64(j.Duration + 0.5))
	}
	millis := int64(0)
	if r.Length != nil {
		millis = *r.Length
	}
	if millis > 0 {
		length.Match = clock((millis + 500) / 1000)
		if j.Duration > 0 {
			length.State = matchFieldDiffers
			if durationWithin(millis, j.Duration, 3000) {
				length.State = matchFieldSame
			}
		}
	}
	song.Fields = append(song.Fields, length)
	return song, nil
}
