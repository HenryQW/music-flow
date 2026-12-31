package flow

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	partNames = `(?:(?:part|pt|side|vol|volume|chapter|act|book|episode|number)\b\.? ?|\bno\. ?)`
	smallHan  = `[一二两三四五六七八九十百零〇壹贰叁]+`
	smallWord = `one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve`
	// firmParts are clear in each title: "No. 2", "II", "V. Finale", "Part Two",
	// "第二", "之二", "其二", "(二)", "(下)" and "下集". A Roman number of one letter
	// counts only at the end of a name, before a dot or after a word such as "Part".
	firmParts = `(?P<digits>\p{Nd}+)` +
		`|\b` + partNames + `(?:(?P<named>[ivx]+)\b|(?P<word>` + smallWord + `|[a-h])\b)` +
		`|\b(?P<roman>[ivx]{2,}\b|[ivx](?:[ .!?)\]]*$|\. | ?[()\[\]:,/]| - ))` +
		`|第(?P<ordinal>` + smallHan + `)|[之其](?P<last>` + smallHan + `)(?:$|[ )\]-])|[(\[](?P<bracket>` + smallHan + `|[上中下])[)\]]` +
		`|(?P<volume>[上中下前后])[集篇编部卷]|\s(?P<end>[上中下])$`
	// looseParts can also be a word of the name: "Only One", "唯一", "天下".
	looseParts = firmParts + `|\b(?P<small>` + smallWord + `)\b|(?P<tail>` + smallHan + `|[上中下])$`
)

var (
	firmPart, loosePart = regexp.MustCompile(firmParts), regexp.MustCompile(looseParts)
	// partWord is a word that only names the number beside it.
	partWord = regexp.MustCompile(`\b(?:part|pt|side|vol|volume|chapter|act|book|episode|number|no|nos|op|opus)\b|[第之其号部集篇编章首番卷]`)
	opusWord = regexp.MustCompile(`\b(?:op|opus|bwv|kv?|hob|woo)\b\.? ?\p{Nd}|作品`)
	// A version, such as "(2009 Remaster)", names no part with its year.
	versionWords = regexp.MustCompile(`remaster|version|\bver\b|\bmix\b|\bedit\b|recorded|\bmono\b|\bstereo\b|版`)
	versionYear  = regexp.MustCompile(`\b(?:19|20)\p{Nd}{2}\b`)
	onlyYear     = regexp.MustCompile(`[(\[](?:19|20)\p{Nd}{2}[)\]]`)
	thousands    = regexp.MustCompile(`(\p{Nd}),(\p{Nd}{3})\b`)
)

const lastPart = "last" // 下: the second of two parts, or the third of three

// partTexts returns a title without its guests, once with and once without the
// words of a version.
func partTexts(text string) (whole, name string) {
	version := func(part string) bool { return versionWords.MatchString(part) || len(kindsIn(versionOf(part))) > 0 }
	text = openGuests.ReplaceAllString(thousands.ReplaceAllString(text, "$1$2"), "")
	brackets := func(keep bool) string {
		return bracketText.ReplaceAllStringFunc(text, func(bracket string) string {
			inside := bracketText.FindStringSubmatch(bracket)[1]
			switch {
			case guestText.MatchString(inside), !keep && version(inside):
				return ""
			case version(inside):
				return versionYear.ReplaceAllString(bracket, "")
			}
			return bracket
		})
	}
	whole, name = brackets(true), brackets(false)
	if before, after, ok := strings.Cut(whole, " - "); ok && version(after) {
		whole = before + " - " + versionYear.ReplaceAllString(after, "")
	}
	if before, after, ok := strings.Cut(name, " - "); ok && version(after) {
		name = before
	}
	return whole, name
}

// partsIn returns the numbers and parts of a text in their order.
func partsIn(pattern *regexp.Regexp, text string) (parts []string) {
	for _, found := range pattern.FindAllStringSubmatch(text, -1) {
		for i, name := range pattern.SubexpNames() {
			if name != "" && found[i] != "" {
				parts = append(parts, partNumber(name, found[i]))
			}
		}
	}
	return parts
}

// partNumber writes each spelling of a number in one way.
func partNumber(kind, value string) string {
	switch kind {
	case "digits":
		if n, err := strconv.Atoi(value); err == nil {
			return strconv.Itoa(n)
		}
		return value
	case "word", "small":
		if n := slices.Index(strings.Split(smallWord, "|"), value); n >= 0 {
			return strconv.Itoa(n + 1)
		}
		return strconv.Itoa(int(value[0]-'a') + 1) // "Part B"
	case "roman", "named":
		value = strings.TrimRight(value, " .,:;!?/-()[]")
		n := 0
		for i := range value {
			digit := map[byte]int{'i': 1, 'v': 5, 'x': 10}
			if i+1 < len(value) && digit[value[i]] < digit[value[i+1]] {
				n -= digit[value[i]]
			} else {
				n += digit[value[i]]
			}
		}
		return strconv.Itoa(n)
	}
	switch value {
	case "上", "前":
		return "1"
	case "中":
		return "2"
	case "下", "后":
		return lastPart
	}
	n, digit := 0, 0
	for _, r := range value {
		switch r {
		case '十':
			n, digit = n+max(digit, 1)*10, 0
		case '百':
			n, digit = n+max(digit, 1)*100, 0
		default:
			digit = map[rune]int{'一': 1, '壹': 1, '二': 2, '贰': 2, '两': 2, '三': 3, '叁': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}[r]
		}
	}
	return strconv.Itoa(n + digit)
}

// romanSigns are numbers with an own character.
var romanSigns = strings.NewReplacer("ⅰ", "i", "ⅱ", "ii", "ⅲ", "iii", "ⅳ", "iv", "ⅴ", "v", "ⅵ", "vi", "ⅶ", "vii", "ⅷ", "viii", "ⅸ", "ix", "ⅹ", "x",
	"①", "1", "②", "2", "③", "3", "④", "4", "⑤", "5", "⑥", "6", "⑦", "7", "⑧", "8", "⑨", "9")

// partsDiffer reports two titles of one song that name another number or part. In
// the same words, each difference counts. In other words, such as another
// language, both must name a number that the other one does not have.
func (m matchText) partsDiffer(a, b string) bool {
	// The plain text folds 後 and 編 only with the converter.
	folded := func(v string) string {
		return strings.NewReplacer("後", "后", "編", "编", "號", "号", "兩", "两", "貳", "贰", "參", "叁").Replace(romanSigns.Replace(m.of(v)))
	}
	a, b = folded(a), folded(b)
	// A year that only one title has in brackets is the year of the recording.
	if onlyYear.MatchString(a) != onlyYear.MatchString(b) {
		a, b = onlyYear.ReplaceAllString(a, ""), onlyYear.ReplaceAllString(b, "")
	}
	left, one := partTexts(a)
	right, two := partTexts(b)
	rest := func(text string) string {
		text = partWord.ReplaceAllString(loosePart.ReplaceAllString(text, " "), " ")
		return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" .,:;-()[]#", r) }), " ")
	}
	if one, two = rest(one), rest(two); one == two && one != "" {
		return !slices.Equal(partsIn(loosePart, left), partsIn(loosePart, right))
	}
	// Number 14 of all sonatas can be number 2 of its opus.
	if opusWord.MatchString(left) != opusWord.MatchString(right) {
		return false
	}
	within := func(all, some []string) bool {
		return !slices.ContainsFunc(some, func(v string) bool {
			return !slices.ContainsFunc(all, func(w string) bool {
				return v == w || v == lastPart && (w == "2" || w == "3") || w == lastPart && (v == "2" || v == "3")
			})
		})
	}
	first, second := partsIn(firmPart, left), partsIn(firmPart, right)
	return !within(first, second) && !within(second, first)
}
