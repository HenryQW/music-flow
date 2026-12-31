package flow

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	partNames = `(?:(?:parts?|pts?|side|vol|volume|chapter|act|book|episode|number)\b\.? ?|\bno\. ?)`
	hanDigits = `一二两三四五六七八九十百零〇壹贰叁`
	smallHan  = `[` + hanDigits + `]+`
	smallWord = `one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve`
	// firmParts are clear in each title: "No. 2", "II", "V. Finale", "Part Two",
	// "第二", "之二", "其二", "(二)", "(下)", "下集", "故事 二" and "故事二". A Roman number
	// of one letter counts only at the end of a name, before a dot or after a word
	// such as "Part". A name ends before a bracket and " - " too, see partTexts.
	firmParts = `(?m)(?P<digits>\p{Nd}+)` +
		`|\b(?P<label>` + partNames + `)(?:(?P<named>[ivx]+)\b|(?P<word>` + smallWord + `|[a-h])\b)` +
		`|\b(?P<roman>[ivx]{2,}\b|[ivx](?:[ .!?)\]]*$|\. | ?[()\[\]:,/]| - ))` +
		`|第(?P<ordinal>` + smallHan + `)|[之其](?P<last>` + smallHan + `)(?:$|[ )\]-])|[(\[](?P<bracket>` + smallHan + `|[上中下])[)\]]` +
		`|(?P<volume>[上中下前后])(?:半部|[集篇编部卷])|\s(?P<end>` + smallHan + `|[上中下])$|(?P<keep>[^\s` + hanDigits + `])(?P<count>[二两三四五六七八九十贰叁]` + `[` + hanDigits + `]*)$`
	// looseParts can also be a word of the name: "Only One", "唯一", "天下".
	looseParts = firmParts + `|\b(?P<small>` + smallWord + `)\b|(?P<tail>` + smallHan + `|[上中下])$`
)

var (
	// The number of a weekday, such as "星期三", is no part beside another language.
	firmPart  = regexp.MustCompile(`(?m)(?:星期|礼拜|周)[一二三四五六]$|` + firmParts)
	loosePart = regexp.MustCompile(looseParts)
	// numberPart is "2" or "Two".
	numberPart = regexp.MustCompile(`(?P<digits>\p{Nd}+)|\b(?P<word>` + smallWord + `)\b`)
	// partWord is a word that only names the number beside it.
	partWord = regexp.MustCompile(`\b(?:parts?|pts?|side|vol|volume|chapter|act|book|episode|number|no|nos|op|opus)\b|部分|乐章|部曲|半部|[第之其号部集篇编章首番卷]`)
	opusWord = regexp.MustCompile(`\b(?:op|opus|bwv|kv?|hob|woo)\b\.? ?\p{Nd}|作品`)
	// A version, such as "(2009 Remaster)", names no part with its year.
	versionWords = regexp.MustCompile(`remaster|version|\bver\b|\bmix\b|\bedit\b|recorded|\bmono\b|\bstereo\b|版`)
	versionYear  = regexp.MustCompile(`\b(?:19|20)\p{Nd}{2}\b`)
	digitYear    = regexp.MustCompile(`\p{Nd}年`)
	wordYear     = regexp.MustCompile(smallHan + `年`)
	hanYear      = regexp.MustCompile(`(^|[^` + hanDigits + `])((?:一[八九]|二[〇零])[一二三四五六七八九〇零]{2})($|[^` + hanDigits + `])`)
	onlyYear     = regexp.MustCompile(`[(\[](?:19|20)\p{Nd}{2}(?: ?[-/~.] ?\p{Nd}{1,4}){0,2}[)\]]`) // a range or a date too
	onlyOpus     = regexp.MustCompile(`[(\[](?:op|opus|bwv|kv?|hob|woo)\b\.? ?\p{Nd}+[)\]]`)
	// partBracket is a bracket that begins with a part: "(Part 2: The Return)".
	partBracket = regexp.MustCompile(`([(\[]` + partNames + `(?:\p{Nd}+|[ivx]+\b|(?:` + smallWord + `|[a-h])\b))(?:(?: ?[:,;]| -) ?(?:the\b|\p{L}{4,}|\p{Han})| in [a-h]\b)[^()\[\]]*`)
	nameEnd     = regexp.MustCompile(` *([(\[]| - )`)
	thousands   = regexp.MustCompile(`(\p{Nd}),(\p{Nd}{3})\b`)
)

// Beside another language, a number word is a part only where these find it.
var (
	// yearCount is a number of years: "七年" and "7 Years".
	yearCount = regexp.MustCompile(`[几数]` + smallHan + `年|\b(?:\p{L}+ty|hundred)[ -](?:` + smallWord + `)[ -]years?\b` +
		`|(?:^|[^\p{Nd}])(?P<digits>\p{Nd}{1,3})(?:[ -]?years?\b| ?年)|\b(?P<word>` + smallWord + `)[ -]years?\b|(?P<end>` + smallHan + `)年`)
	// hanEnd and wordEnd are a number at the end of a name: "故事 二" and "Story
	// Three". "One" is no number there: "The First One".
	hanEnd  = regexp.MustCompile(`(?:星期|礼拜|周)[一二三四五六]$|\s(?P<end>` + smallHan + `)$|[^\s` + hanDigits + `](?P<count>[二两三四五六七八九十贰叁][` + hanDigits + `]*)$`)
	wordEnd = regexp.MustCompile(`\b(?:\p{L}+ty|hundred|one)[ -](?:` + smallWord + `)$|\s(?P<word>` + strings.TrimPrefix(smallWord, "one|") + `)$`)
)

const lastPart = "last" // 下: the second of two parts, or the third of three

// partTexts returns a title without its guests, once with and once without the
// words of a version, and these words.
func partTexts(text string) (whole, name, versions string) {
	version := func(part string) bool { return versionWords.MatchString(part) || len(kindsIn(versionOf(part))) > 0 }
	text = openGuests.ReplaceAllString(thousands.ReplaceAllString(text, "$1$2"), "")
	brackets := func(keep bool) string {
		return bracketText.ReplaceAllStringFunc(text, func(bracket string) string {
			inside := bracketText.FindStringSubmatch(bracket)[1]
			switch {
			case guestText.MatchString(inside):
				return ""
			case !keep && version(inside):
				versions += " " + inside
				return ""
			case version(inside):
				return versionYear.ReplaceAllString(bracket, "")
			}
			return bracket
		})
	}
	whole, name = brackets(true), brackets(false)
	// Each text after a dash counts alone: "Song 2 - Finale - Live" is "Song 2 - Finale".
	dashes := func(text string, keep bool) string {
		list := strings.Split(text, " - ")
		out := list[0]
		for _, part := range list[1:] {
			switch {
			case !version(part):
				out += " - " + part
			case keep:
				out += " - " + versionYear.ReplaceAllString(part, "")
			default:
				versions += " " + part
			}
		}
		return out
	}
	whole, name = dashes(whole, true), dashes(name, false)
	ends := func(text string) string { return strings.TrimSpace(nameEnd.ReplaceAllString(text, "\n$1")) }
	return ends(whole), ends(name), versions
}

// partName is the word beside a number in one spelling: a volume is no part, and
// the number of an opus is not that of a piece in it.
func partName(word string) string {
	switch word {
	case "parts", "pt", "pts":
		return "part"
	case "vol":
		return "volume"
	case "no", "nos":
		return "number"
	case "opus":
		return "op"
	}
	return word
}

// restOf returns the words of a title without its parts, and the names of these.
func restOf(text string) (rest string, names []string) {
	text = loosePart.ReplaceAllString(text, "${keep}${label} ")
	for _, word := range partWord.FindAllString(text, -1) {
		if !strings.Contains("第之其", word) {
			names = append(names, partName(word))
		}
	}
	return strings.Join(strings.FieldsFunc(partWord.ReplaceAllString(text, " "), func(r rune) bool { return strings.ContainsRune(" \n.,:;-()[]#&/", r) }), " "), names
}

// partsIn returns the numbers and parts of a text in their order.
func partsIn(pattern *regexp.Regexp, text string) (parts []string) {
	for _, found := range pattern.FindAllStringSubmatch(text, -1) {
		for i, name := range pattern.SubexpNames() {
			if name != "" && name != "keep" && name != "label" && found[i] != "" {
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
			digit = digit*10 + map[rune]int{'一': 1, '壹': 1, '二': 2, '贰': 2, '两': 2, '三': 3, '叁': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}[r]
		}
	}
	return strconv.Itoa(n + digit)
}

// romanSigns are numbers with an own character.
var romanSigns = strings.NewReplacer("ⅰ", "i", "ⅱ", "ii", "ⅲ", "iii", "ⅳ", "iv", "ⅴ", "v", "ⅵ", "vi", "ⅶ", "vii", "ⅷ", "viii", "ⅸ", "ix", "ⅹ", "x",
	"①", "1", "②", "2", "③", "3", "④", "4", "⑤", "5", "⑥", "6", "⑦", "7", "⑧", "8", "⑨", "9")

var hanNumbers = strings.NewReplacer("〇", "0", "零", "0", "一", "1", "二", "2", "三", "3", "四", "4", "五", "5", "六", "6", "七", "7", "八", "8", "九", "9")

// partPair prepares two titles for a comparison of their parts.
func (m matchText) partPair(a, b string) (string, string) {
	// The plain text folds 後 and 編 only with the converter.
	folded := func(v string) string {
		v = strings.NewReplacer("後", "后", "編", "编", "號", "号", "兩", "两", "貳", "贰", "參", "叁").Replace(romanSigns.Replace(m.of(v)))
		return hanYear.ReplaceAllStringFunc(v, func(year string) string { // "一九九二" is 1992
			return hanNumbers.Replace(year)
		})
	}
	a, b = folded(a), folded(b)
	if digitYear.MatchString(a) != digitYear.MatchString(b) { // "七年" and "7年"
		digits := func(v string) string {
			return wordYear.ReplaceAllStringFunc(v, func(year string) string {
				return partNumber("end", strings.TrimSuffix(year, "年")) + "年"
			})
		}
		a, b = digits(a), digits(b)
	}
	// A year that only one title has in brackets is the year of the recording.
	// The number of the work, such as "(Op. 66)", is no part either.
	for _, extra := range []*regexp.Regexp{onlyYear, onlyOpus} {
		if extra.MatchString(a) != extra.MatchString(b) {
			a, b = extra.ReplaceAllString(a, ""), extra.ReplaceAllString(b, "")
		}
	}
	return a, b
}

// sameWords reports two names that differ at most in their parts, and whether
// the parts of the texts a and b differ then.
func sameWords(nameA, nameB, a, b string) (same, differ bool) {
	one, names := restOf(nameA)
	two, others := restOf(nameB)
	if one != two {
		return false, false
	}
	// "第一章" and "Chapter 1" name one part in two languages.
	named := len(names) > 0 && len(others) > 0 && han(names[0]) == han(others[0])
	return true, !slices.Equal(partsIn(loosePart, a), partsIn(loosePart, b)) || named && !slices.Equal(names, others)
}

// otherPart reports two titles of the same words with another number or part:
// "Song (Part 2)" and "Song". Versions do not count here.
func (m matchText) otherPart(a, b string) bool {
	a, b = m.partPair(a, b)
	_, a, _ = partTexts(partBracket.ReplaceAllString(a, "$1"))
	_, b, _ = partTexts(partBracket.ReplaceAllString(b, "$1"))
	if _, differ := sameWords(a, b, a, b); differ {
		return true
	}
	return shortDiffer(a, b)
}

// shortDiffer compares two names of partTexts without the names after a dash:
// "Song - Finale" hides no part of "Song (Part 2)".
func shortDiffer(a, b string) bool {
	short := func(text string) string {
		list := strings.Split(text, "\n - ")
		return strings.Join(append(list[:1:1], slices.DeleteFunc(list[1:], func(v string) bool { return !firmPart.MatchString(v) })...), "\n - ")
	}
	a, b = short(a), short(b)
	_, differ := sameWords(a, b, a, b)
	return differ
}

// samePart reports two titles that write the same part in two ways: "Song, Part
// II" and "Song (Part 2)". Their versions must agree as in other titles.
func (m matchText) samePart(a, b string) bool {
	a, b = m.partPair(a, b)
	_, one, left := partTexts(a)
	_, two, right := partTexts(b)
	same, differ := sameWords(one, two, one, two)
	// "Song Two" is "Song 2". "Only One" is not "Only I": a word does not prove the
	// same part as a Roman number.
	equal := func(pattern *regexp.Regexp) bool {
		parts := partsIn(pattern, one)
		return len(parts) > 0 && slices.Equal(parts, partsIn(pattern, two))
	}
	if !same || differ || !equal(firmPart) && !equal(numberPart) {
		return false
	}
	// One title can leave its version out, and one version its year. Two versions
	// must agree: "Song 2 - Live" is not "Song 2 - Reprise - Live".
	words := func(text string) []string {
		list := bracketWord.FindAllString(versionYear.ReplaceAllString(text, ""), -1)
		slices.Sort(list)
		return slices.Compact(list)
	}
	year, otherYear := versionYear.FindAllString(left, -1), versionYear.FindAllString(right, -1)
	if len(year) > 0 && len(otherYear) > 0 && !slices.Equal(year, otherYear) {
		return false
	}
	return left == "" || right == "" || slices.Equal(words(left), words(right))
}

// partsDiffer reports two titles of one song that name another number or part. In
// the same words, each difference counts. In other words, such as another
// language, both must name a number that the other one does not have.
func (m matchText) partsDiffer(a, b string) bool {
	a, b = m.partPair(a, b)
	left, one, _ := partTexts(a)
	right, two, _ := partTexts(b)
	if same, differ := sameWords(one, two, left, right); same {
		return differ
	}
	// The release title "Song II" hides no name of the recording "Song - Finale".
	if shortDiffer(one, two) {
		return true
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
	if !within(first, second) && !within(second, first) {
		return true
	}
	other := func(first, second []string) bool {
		return len(first) > 0 && len(second) > 0 && !slices.Equal(first, second)
	}
	if other(partsIn(yearCount, left), partsIn(yearCount, right)) {
		return true
	}
	// Only the names: the text of a version can end in a number word too.
	one, _, _ = strings.Cut(one, "\n")
	two, _, _ = strings.Cut(two, "\n")
	return other(partsIn(hanEnd, one), partsIn(wordEnd, two)) || other(partsIn(wordEnd, one), partsIn(hanEnd, two))
}
