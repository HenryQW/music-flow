package flow

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// This file compares a song with the file for the eyes of a person. The matcher
// and the approval rules never use it: they keep their own strict comparison.

// plainSigns are other ways to write one sign.
var plainSigns = strings.NewReplacer(
	"‘", "'", "’", "'", "‚", "'", "‛", "'", "`", "'", "´", "'", "ʼ", "'", "′", "'",
	"“", `"`, "”", `"`, "„", `"`, "‟", `"`, "″", `"`, "「", `"`, "」", `"`, "『", `"`, "』", `"`,
	"⋯", "…", "...", "…", "‐", "-", "‑", "-", "‒", "-", "–", "-", "—", "-", "―", "-", "−", "-", "﹣", "-",
	"、", ",", "。", ".", "【", "[", "】", "]", "〔", "[", "〕", "]", "〜", "~", "・", "·", "•", "·",
	// Other names of a language and of a version, so that one pattern finds them.
	"韓国語", "韓語", "韓國語", "韓語", "韩国语", "韩语", "日本語", "日語", "日本语", "日语", "バージョン", "版")

var manyDots, manyDashes = regexp.MustCompile(`…+`), regexp.MustCompile(`-{2,}`)

// plainLetters lists the Latin letters with an accent after their plain letter.
var plainLetters = func() map[rune]string {
	letters := map[rune]string{}
	for _, line := range strings.Fields(`aàáâãäåāăąǎạảấầẩẫậắằẳẵặ cçćĉċč dďđð eèéêëēĕėęěẹẻẽếềểễệ gĝğġģǧ hĥħ iìíîïĩīĭįıǐỉị jĵ kķǩ
 lĺļľŀł nñńņňŉ oòóôõöøōŏőǒơọỏốồổỗộớờởỡợ rŕŗř sśŝşšș tţťŧț uùúûüũūŭůűųǔǖǘǚǜưụủứừửữự wŵẁẃẅ yýÿŷỳỵỷỹ zźżž`) {
		plain := []rune(line)
		for _, r := range plain[1:] {
			letters[r] = string(plain[0])
		}
	}
	letters['æ'], letters['œ'], letters['ß'], letters['þ'] = "ae", "oe", "ss", "th"
	return letters
}()

// plainText writes the same text without a difference of typography: wide
// signs, quotation marks, dashes, dots, accents and the case of letters.
func plainText(value string) string {
	value = plainSigns.Replace(strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' {
			return r - '！' + '!'
		}
		return unicode.ToLower(r)
	}, value))
	value = manyDashes.ReplaceAllString(manyDots.ReplaceAllString(value, "…"), "-")
	var out strings.Builder
	latin := false
	for _, r := range value {
		if r >= 0x300 && r <= 0x36f && latin {
			continue // an accent that is its own character
		}
		if plain, ok := plainLetters[r]; ok {
			out.WriteString(plain)
			latin = true
			continue
		}
		latin = unicode.Is(unicode.Latin, r)
		out.WriteRune(unicode.ToLower(r))
	}
	return words(out.String())
}

// matchText compares texts of one page or one match. Simplified and Traditional
// text is equal after add.
type matchText struct {
	folded    scriptFold
	knownText map[string]string
}

func newMatchText(ctx context.Context, values ...string) (matchText, error) {
	m := matchText{scriptFold{}, map[string]string{}}
	plain := make([]string, 0, len(values))
	for _, v := range values {
		plain = append(plain, plainText(v))
	}
	return m, m.folded.add(ctx, plain...)
}

func (m matchText) of(value string) string {
	text, ok := m.knownText[value]
	if !ok {
		text = m.folded.of(plainText(value))
		m.knownText[value] = text
	}
	return text
}

// index finds the same text in a list, or gives -1.
func (m matchText) index(list []string, value string) int {
	want := m.of(value)
	return slices.IndexFunc(list, func(v string) bool { return want != "" && m.of(v) == want })
}

// openGuests is the end of a title that names guests without brackets.
var openGuests = regexp.MustCompile(`(?i)\s(?:feat|ft)(?:\.|\s)\s*.+$|(?i)\sfeaturing\s.+$`)

// guestName is a guest in a title. withName can be a guest too, but a bracket
// such as "(With You)" names nobody, so it only confirms a singer.
var (
	guestName = regexp.MustCompile(`(?i)[\s(（\[［【](?:(?:feat|ft)(?:\.\s*|\s+)|featuring\s+)([^()（）\[\]［］【】]+)`)
	withName  = regexp.MustCompile(`(?i)[(（\[［【]\s*with\s+([^()（）\[\]［］【】]+)`)
)

// kindSigns stand around a kind in one title and not in the other: "Song Live"
// is "Song (Live)" and "Song - Live".
var kindSigns = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "[", "", "]", "")

// title compares two titles outside the names of guests.
func (m matchText) title(file, match string) string {
	a, b := m.of(file), m.of(match)
	switch {
	case a == "" || b == "":
		return matchFieldUnknown
	case a == b:
		return matchFieldSame
	}
	a, b = openGuests.ReplaceAllString(a, ""), openGuests.ReplaceAllString(b, "")
	if kindSigns.Replace(a) == kindSigns.Replace(b) {
		return matchFieldSimilar
	}
	a, b = bareBracket.ReplaceAllStringFunc(a, versionIn), bareBracket.ReplaceAllStringFunc(b, versionIn)
	for _, kind := range recordingKinds { // "伴奏" and "Instrumental" are one kind.
		a, b = kind.text.ReplaceAllString(a, kind.name), kind.text.ReplaceAllString(b, kind.name)
	}
	if m.otherPart(file, match) {
		return matchFieldDiffers
	}
	if m.samePart(a, b) || autoTitlePlausible(a, b) && !bracketsDiffer(a, b) || kindSigns.Replace(a) == kindSigns.Replace(b) {
		return matchFieldSimilar
	}
	return matchFieldDiffers
}

// recordingKind is a kind of recording that is not the plain studio song.
type recordingKind struct {
	name string
	text *regexp.Regexp
}

var recordingKinds = []recordingKind{
	{"instrumental", regexp.MustCompile(`\binstrumentals?\b|\binst\b|\boff[ -]vocal\b|\bkaraoke\b|伴奏|纯音乐|純音樂|卡拉ok|カラオケ`)},
	{"cover", regexp.MustCompile(`\bcover(?:ed)?\b|翻唱`)},
	{"live", regexp.MustCompile(`\blive(?:\b|\d)|\bconcert\b|现场|現場|演唱会|演唱會|音乐会|音樂會`)},
	{"remix", regexp.MustCompile(`\bremix(?:ed)?\b|混音`)},
	{"acoustic", regexp.MustCompile(`\bacoustic\b|\bunplugged\b|不插电|不插電`)},
	{"demo", regexp.MustCompile(`\bdemo\b|小样|小樣`)},
	{"reprise", regexp.MustCompile(`\breprise\b`)},
	{"sped up", regexp.MustCompile(`\bspee?d[ -]?up\b|加速版`)},
	{"slowed", regexp.MustCompile(`\bslowed\b|慢速版|降速版`)},
	{"DJ version", regexp.MustCompile(`\bdj[ -]?(?:mix|edit|ver(?:sion)?)\b|\bdj ?[\p{Han}\w]{0,12}版`)},
	{"piano version", regexp.MustCompile(`\bpiano (?:ver(?:sion)?|solo)\b|\bsolo piano\b|[钢鋼]琴(?:独奏|獨奏)?(?:版|曲)`)},
	{"Cantonese version", regexp.MustCompile(`\bcantonese(?: ver(?:sion)?\b)?|[粤粵](?:[语語]版?|版)`)},
	{"Mandarin version", regexp.MustCompile(`\bmandarin(?: ver(?:sion)?\b)?|\bchinese ver(?:sion)?\b|[国國][语語]版?|普通[话話]版?|中文版`)},
	{"Hokkien version", regexp.MustCompile(`\bhokkien(?: ver(?:sion)?\b)?|\btaiwanese ver(?:sion)?\b|[台臺][语語]版?|[闽閩]南[语語]版?`)},
	{"English version", regexp.MustCompile(`\benglish ver(?:sion)?\b|英[语語文]版`)},
	{"Japanese version", regexp.MustCompile(`\bjapanese ver(?:sion)?\b|日[语語文]版`)},
	{"Korean version", regexp.MustCompile(`\bkorean ver(?:sion)?\b|[韩韓][语語文]版`)},
	{"French version", regexp.MustCompile(`\bfrench ver(?:sion)?\b|法[语語文]版`)},
	{"Spanish version", regexp.MustCompile(`\bspanish ver(?:sion)?\b|西班牙[语語文]版`)},
}

// bareKind is a whole bracket that names a version without the word "version".
var bareKind = regexp.MustCompile(`^(?:english|japanese|korean|french|spanish|chinese|taiwanese|piano)$|^(?:[英日韩韓法][语語文]|中文|[钢鋼]琴|[粤粵国國])$`)

func kindsIn(text string) (names []string) {
	for _, kind := range recordingKinds {
		if kind.text.MatchString(plainText(text)) {
			names = append(names, kind.name)
		}
	}
	return names
}

// liveName is a name that tells of a concert, and not only a name with the word
// "live", such as "Live Forever". liveVerb is the end of "The Way We Live".
var (
	liveName = regexp.MustCompile(`\blive(?: ?\d| (?:at|in|from|on|tour|sessions?|version|album|recording)\b|\W*$)|\bconcert\b|\bunplugged\b|现场|現場|演唱会|演唱會|音乐会|音樂會`)
	liveVerb = regexp.MustCompile(`\b(?:i|we|you|they|to|people|let|and|long) live\W*$`)
)

// saidKinds reads the kinds that the name of a song or an album can confirm,
// also without brackets: "Song Live" or "合成曲 伴奏". It never gives a warning
// by itself, because such a word can belong to the name.
func saidKinds(values ...string) []string {
	names := titleKinds(values...)
	for _, value := range values {
		for _, kind := range kindsIn(value) {
			if kind != "live" && kind != "cover" {
				names = append(names, kind)
			}
		}
		text := plainText(value)
		if last := text[strings.LastIndexByte(text, ' ')+1:]; bareKind.MatchString(last) { // "Song English"
			names = append(names, kindsIn(versionOf(last))...)
		}
		if liveName.MatchString(liveVerb.ReplaceAllString(text, "")) {
			names = append(names, "live")
		}
		if strings.Contains(value, "翻唱") {
			names = append(names, "cover")
		}
	}
	return names
}

// versionIn is versionOf for a bracket, and bareBracket finds each short one.
func versionIn(bracket string) string {
	return bracket[:1] + versionOf(bracket[1:len(bracket)-1]) + bracket[len(bracket)-1:]
}

var bareBracket = regexp.MustCompile(`[(\[][^()\[\]]{1,12}[)\]]`)

// versionOf adds the word that "(English)" and "（英文）" leave out.
func versionOf(part string) string {
	part = strings.TrimSpace(part)
	if !bareKind.MatchString(part) {
		return part
	}
	switch part {
	case "粤", "粵", "国", "國":
		return part + "语版"
	}
	if part[0] < 0x80 {
		return part + " version"
	}
	return part + "版"
}

// titleKinds reads the kinds in the brackets of a title or a singer, or after a
// dash. A song can have the word "live" in its own name.
func titleKinds(values ...string) (names []string) {
	for _, value := range values {
		value = plainText(value)
		var parts []string
		for _, m := range bracketText.FindAllStringSubmatch(value, -1) {
			if !guestText.MatchString(m[1]) {
				parts = append(parts, versionOf(m[1]))
			}
		}
		if _, after, ok := strings.Cut(value, " - "); ok {
			parts = append(parts, versionOf(after))
		}
		names = append(names, kindsIn(strings.Join(parts, " / "))...)
	}
	return names
}

// kindNote says which kind of recording only one side names. The said kinds make
// no note, but they confirm the kind that the other side names.
func kindNote(file, fileSaid, match, matchSaid []string) string {
	only := func(named, confirmed []string) (names []string) {
		for _, name := range named {
			if !slices.Contains(confirmed, name) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		return names
	}
	var notes []string
	if names := only(match, append(slices.Clone(file), fileSaid...)); len(names) > 0 {
		notes = append(notes, "The file does not say: "+strings.Join(names, ", "))
	}
	if names := only(file, append(slices.Clone(match), matchSaid...)); len(names) > 0 {
		notes = append(notes, "Only the file says: "+strings.Join(names, ", "))
	}
	return strings.Join(notes, ". ")
}

// singer is one name with its known spellings; the first one is shown.
type singer []string

// guests returns the singers that a title names.
func guests(title string) []singer { return namesIn(guestName, title) }

func namesIn(pattern *regexp.Regexp, title string) (names []singer) {
	for _, m := range pattern.FindAllStringSubmatch(" "+title, -1) {
		name, _, _ := strings.Cut(m[1], " - ") // "feat. Beta - Live"
		names = append(names, artistNames(name)...)
	}
	return names
}

func (m matchText) known(s singer, others []singer) bool {
	return slices.ContainsFunc(others, func(other singer) bool { return m.sameSinger(s, other) })
}

func (m matchText) sameSinger(a, b singer) bool {
	return slices.ContainsFunc(a, func(v string) bool {
		return m.of(v) != "" && slices.ContainsFunc(b, func(w string) bool { return m.of(v) == m.of(w) })
	})
}

// joined splits a text such as "A B" or "甲和乙" into singers of the other side.
// Nothing else shows where one name ends, so the whole text must be known names.
func (m matchText) joined(s singer, others []singer) []singer {
	text := m.of(s[0])
	type step struct {
		from  int
		other singer
	}
	reached := map[int]step{0: {}}
	for at := 0; at < len(text); at++ {
		if _, ok := reached[at]; !ok {
			continue
		}
		starts := []string{text[at:]}
		if at > 0 { // Two names need a sign between them. A name can begin with 和.
			next := strings.TrimLeft(text[at:], " ")
			if starts = nil; next != text[at:] {
				starts = append(starts, next)
			}
			if after, ok := strings.CutPrefix(next, "和"); ok {
				starts = append(starts, strings.TrimLeft(after, " "))
			}
		}
		for _, rest := range starts {
			for _, other := range others {
				for _, spelling := range other {
					name := m.of(spelling)
					end := len(text) - len(rest) + len(name)
					if _, ok := reached[end]; name != "" && !ok && strings.HasPrefix(rest, name) {
						reached[end] = step{at, other}
					}
				}
			}
		}
	}
	var names []singer
	for at := len(text); at > 0; {
		last, ok := reached[at]
		if !ok {
			return nil
		}
		names, at = append(names, last.other), last.from
	}
	if len(names) < 2 {
		return nil
	}
	return names
}

// split replaces each text that the other side does not know as one singer by
// the singers in it.
func (m matchText) split(list, others []singer) (names []singer) {
	add := func(s singer) {
		if !m.known(s, names) {
			names = append(names, s)
		}
	}
	for _, s := range list {
		if m.known(s, others) {
			add(s)
			continue
		}
		inside := artistNames(s[0])
		if len(inside) == 1 { // one name, perhaps with a bracket
			inside[0] = append(slices.Clone(s), inside[0]...)
		}
		for _, part := range inside {
			if !m.known(part, others) {
				if pieces := m.joined(part, others); pieces != nil {
					for _, piece := range pieces {
						add(piece)
					}
					continue
				}
			}
			add(part)
		}
	}
	return names
}

// withParts adds the names inside each name, such as the two of "A & B".
func withParts(list []singer) []singer {
	all := slices.Clone(list)
	for _, s := range list {
		all = append(all, artistNames(s[0])...)
	}
	return all
}

// singers compares two lists of singers and the guests in the two titles. The
// note names those of only one side, and absent lists those that the file does
// not have. The other names of the match only confirm a singer of the file.
func (m matchText) singers(file []singer, title string, match []singer, matchTitle string, confirm ...singer) (state, note string, absent []string) {
	if len(file) == 0 || len(match) == 0 {
		return matchFieldUnknown, "", nil
	}
	file, match = append(slices.Clone(file), guests(title)...), append(slices.Clone(match), guests(matchTitle)...)
	left, right := m.split(file, withParts(match)), m.split(match, withParts(file))
	only := func(list, others []singer) (names []string) {
		for _, s := range list {
			if !m.known(s, others) && !m.known(s, withParts(others)) {
				names = append(names, s[0])
			}
		}
		return names
	}
	// A name that one side splits and the other does not is on both sides.
	missing := only(left, slices.Concat(right, match, namesIn(withName, matchTitle), confirm))
	inFile := slices.Concat(left, file, namesIn(withName, title))
	absent = only(right, inFile)
	switch {
	case len(missing) == 0 && len(absent) == 0:
		return matchFieldSame, "", nil
	case len(missing) == len(left), len(absent) == len(right), len(missing) > 0 && len(absent) > 0:
		return matchFieldDiffers, "", nil
	case len(absent) > 0:
		// A credited name such as "A, B & C" can be one artist. When the file has no
		// part of it, the whole name is absent and not its parts.
		absent = nil
		for _, s := range match {
			parts := m.split([]singer{s}, withParts(file))
			gone := only(parts, inFile)
			if len(gone) == len(parts) && len(gone) > 0 {
				gone = []string{s[0]}
			}
			for _, name := range gone {
				if !slices.ContainsFunc(absent, func(v string) bool { return m.known(singer{name}, withParts([]singer{{v}})) }) {
					absent = append(absent, name)
				}
			}
		}
		return matchFieldSimilar, "Not in the file: " + strings.Join(absent, ", "), absent
	}
	return matchFieldSimilar, "Only in the file: " + strings.Join(missing, ", "), nil
}
