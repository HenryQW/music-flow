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
	// Rules is the version of the comparison, songRules.
	Rules int `json:",omitempty"`
	// Partial is the failure of the lookup when the names come from the checked
	// release instead: no aliases and no other albums.
	Partial string `json:",omitempty"`
}

// AutoMatchField is one value of the file beside the value of the match.
type AutoMatchField struct {
	Name, File, Match string
	State             string // one of the matchField constants
	// Kind names a kind of recording that only one side has, such as a live version.
	// Note names the singers that only one side has.
	Kind, Note string `json:",omitempty"`
	// Other is the title that the recording or the checked release has beside the
	// shown one, when the two are different.
	Other string `json:",omitempty"`
	// Values are the titles of the match, or its singers one by one. A review field
	// that holds them answers the warning.
	Values []string `json:",omitempty"`
	// Unsaid are the kinds of recording that only the match names.
	Unsaid []string `json:",omitempty"`
	// Missing are the singers of the match that the file does not name.
	Missing []string `json:",omitempty"`
}

// songRules is the version of the comparison. A saved match with an earlier one
// is compared again, see staleSongs.
const songRules = 7

// keepMatch makes a saved match an earlier one, so that the matcher searches
// again and a person can still read it. The row counts as new work.
func keepMatch(why string) string {
	return `UPDATE auto_match_results SET status='kept',attempts=0,due=unixepoch(),stopped=0,
 body=CAST(json_set(CAST(body AS TEXT),'$.Status','kept','$.Kept','` + why + `') AS BLOB)
 WHERE status='matched' AND json_valid(CAST(body AS TEXT)) AND json_extract(CAST(body AS TEXT),'$.Song') IS NOT NULL`
}

const (
	keptForRules = "This version of the app compares a match in another way."
	keptForFile  = "The state of the file changed after this search. Its content is not compared yet."
	keptForInput = "The evidence, the tags or the matching rules of this track changed after this search."
	keptForAgain = "A new search was started."
)

// staleSongs keeps the matches that an earlier comparison made until the matcher
// makes them again. While matching is off they stay as they are.
var staleSongs = keepMatch(keptForRules) + fmt.Sprintf(`
 AND json_extract(CAST(body AS TEXT),'$.Song.Rules') IS NOT %d AND (SELECT enabled FROM auto_match_policy WHERE id=1)=1;`, songRules)

// compareMatchAgain starts a new comparison of a saved match, because the release
// gives the song another title now. The search inputs do not hold that title.
// Hold s.mu.
func (s *Store) compareMatchAgain(id int64) error {
	if _, err := s.db.Exec(keepMatch(keptForInput)+" AND job=?", id); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE auto_match_results SET attempts=0,due=0,stopped=0,body=CAST(json_set(CAST(body AS TEXT),'$.Song.Rules',0) AS BLOB)
 WHERE status='kept' AND json_valid(CAST(body AS TEXT)) AND job=?`, id)
	s.wakeAutoMatch()
	return err
}

const (
	matchFieldSame    = "same"
	matchFieldSimilar = "similar" // the same song or singer, written in another way
	matchFieldDiffers = "differs"
	matchFieldUnknown = "unknown" // one side has no value
)

// Warnings names what makes the match another song than the tags say: the title,
// the artist, the kind of recording or a part of the singers. An album differs
// often, because a recording is on many releases.
func (m *AutoMatchSong) Warnings() []string {
	var names []string
	if m != nil {
		kind, singers := false, false
		for _, f := range m.Fields {
			if f.State == matchFieldDiffers && (f.Name == "Title" || f.Name == "Artist") {
				names = append(names, strings.ToLower(f.Name))
			}
			kind, singers = kind || f.Kind != "", singers || f.Note != ""
		}
		if singers {
			names = append(names, "list of singers")
		}
		if kind {
			names = append(names, "kind of recording")
		}
	}
	return names
}

// warningText joins the warnings into one text for "another ... than the file".
func warningText(names []string) string {
	if n := len(names); n > 2 {
		names = []string{strings.Join(names[:n-1], ", "), names[n-1]}
	}
	return strings.Join(names, " and ")
}

// mbSong is the answer of a recording lookup. The artists carry their aliases,
// so that a Latin spelling of a Chinese name is no difference.
type mbSong struct {
	ID, Title      string
	Disambiguation string
	Length         *int64
	Credit         []mbSongCredit `json:"artist-credit"`
	Releases       []struct{ Title string }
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
	if r.Disambiguation != "" && !text(r.Disambiguation) {
		return mbSong{}, unreadable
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
var artistSeparator = regexp.MustCompile(`(?i)\s*[/;,&+×、，；／＆_＿|｜\\＼]\s*|[\s(（\[［【]+(?:(?:feat|ft)\.\s*|(?:feat|ft|featuring|with|vs\.?|x|and)\s+)`)

const openBrackets, closeBrackets = "(（[［【", ")）]］】"

// artistNames returns the spellings of each name in the values: the whole name,
// also when a separator cut a pair of brackets, and the name without brackets.
func artistNames(values ...string) (names []singer) {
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
			var spellings singer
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

// fileSingers takes each artist tag as one singer. The comparison splits it when
// the match does not know it as one name.
func fileSingers(artists []string) (names []singer) {
	for _, value := range artists {
		if value = words(value); value != "" {
			names = append(names, singer{value})
		}
	}
	return names
}

var (
	bracketText = regexp.MustCompile(`[(（\[［【]([^()（）\[\]［］【】]*)[)）\]］】]`)
	guestText   = regexp.MustCompile(`(?i)^\s*(?:feat|ft|featuring)\b`)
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
	if e != nil && e.RecordingID != id {
		e = nil // The names of another recording say nothing about this one.
	}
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
	var credited []singer // each artist of the match, with all known spellings
	for _, c := range r.Credit {
		credit.WriteString(c.Name + c.Joinphrase)
		spellings := singer{words(c.Name), words(c.Artist.Name)}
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
	file := fileSingers(artists)
	// One recording can have another title on each release, such as one in another
	// language. The title of the checked release is as good as its own title.
	titles := []string{r.Title}
	var trackGuests []singer
	if e != nil && words(e.TrackTitle) != "" && e.TrackTitle != r.Title {
		titles = append(titles, e.TrackTitle)
		trackGuests = append(guests(e.TrackTitle), namesIn(withName, e.TrackTitle)...)
	}
	texts := slices.Concat([]string{title, album}, titles, albums)
	for _, list := range [][]singer{withParts(file), withParts(credited), guests(title), guests(r.Title), namesIn(withName, title), namesIn(withName, r.Title), trackGuests} {
		for _, spellings := range list {
			texts = append(texts, spellings...)
		}
	}
	// Without the converter, Simplified and Traditional text can look different.
	// That gives a warning too many, never one too few.
	compare, err := newMatchText(ctx, texts...)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	song := &AutoMatchSong{ID: id, Rules: songRules}
	songTitle := AutoMatchField{Name: "Title", File: title, Match: r.Title, State: compare.title(title, r.Title)}
	if len(titles) > 1 {
		songTitle.Other = "The checked release has the title " + e.TrackTitle
	}
	// Two titles can name one song in two languages. "No. 1" and "No. 2" are two
	// songs, so the title of the release then says nothing for the recording.
	if len(titles) > 1 && compare.partsDiffer(r.Title, e.TrackTitle) {
		if songTitle.State != matchFieldUnknown && compare.partsDiffer(title, r.Title) {
			songTitle.State = matchFieldDiffers
		}
	} else if len(titles) > 1 {
		songTitle.Values = titles
		rank := []string{matchFieldSame, matchFieldSimilar, matchFieldDiffers, matchFieldUnknown}
		if state := compare.title(title, e.TrackTitle); slices.Index(rank, state) < slices.Index(rank, songTitle.State) {
			songTitle.Match, songTitle.State = e.TrackTitle, state
			songTitle.Other = "This is the title on the checked release. The recording has the title " + r.Title
		}
	}
	artist := AutoMatchField{Name: "Artist", File: strings.Join(artists, " / "), Match: credit.String(), State: matchFieldUnknown}
	for _, spellings := range credited {
		artist.Values = append(artist.Values, spellings[0])
	}
	for _, guest := range guests(r.Title) { // The title can name a singer that the credit does not.
		if !compare.known(guest, withParts(credited)) {
			artist.Values = append(artist.Values, guest[0])
		}
	}
	if len(file) > 0 {
		// A guest in the title of the release confirms a singer of the file. It can
		// be written in another way than in the credit, so it gives no warning.
		artist.State, artist.Note, artist.Missing = compare.singers(file, title, credited, r.Title, trackGuests...)
	}
	// A kind in the title of one side can stand in the singer or the album of the other.
	inTitles, inArtists := titleKinds(title), titleKinds(artists...)
	matchTitles, matchArtists := append(titleKinds(titles...), kindsIn(r.Disambiguation)...), titleKinds(artist.Match)
	fileSaid := append(saidKinds(title, album), inArtists...)
	matchSaid := slices.Concat(saidKinds(append(slices.Clone(titles), albums...)...), matchTitles, matchArtists)
	note := func(f *AutoMatchField, file, match []string) {
		if f.State == matchFieldUnknown {
			return
		}
		for _, kind := range match {
			if !slices.Contains(file, kind) && !slices.Contains(fileSaid, kind) && !slices.Contains(f.Unsaid, kind) {
				f.Unsaid = append(f.Unsaid, kind)
			}
		}
		if f.Kind = kindNote(file, fileSaid, match, matchSaid); f.Kind != "" && f.State == matchFieldSame {
			f.State = matchFieldSimilar
		}
	}
	note(&songTitle, inTitles, matchTitles)
	note(&artist, inArtists, matchArtists)
	song.Fields = append(song.Fields, songTitle, artist)

	field := AutoMatchField{Name: "Album", File: album, State: matchFieldUnknown}
	if len(albums) > 0 {
		best := 0
		for _, want := range []string{matchFieldSame, matchFieldSimilar} {
			if i := slices.IndexFunc(albums, func(v string) bool { return compare.title(album, v) == want }); i >= 0 {
				best = i
				break
			}
		}
		field.Match, field.State = albums[best], compare.title(album, albums[best])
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
