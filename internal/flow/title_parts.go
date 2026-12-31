package flow

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// titlePart finds the number or the part that a title names, in the text of
// plainText: "No. 2", "II", "Part Two", "第二", "之二", "(二)", "(下)" and "下集".
// A Roman number of one letter counts only at the end of a name, as in "Song I".
var titlePart = regexp.MustCompile(`(?P<digits>\p{Nd}+)` +
	`|\b(?:part|pt|side|vol|volume|chapter|act|book|episode|number|no\.) ?(?P<word>one|two|three|four|five|six|seven|eight|nine|ten|[a-h])\b` +
	`|\b(?P<roman>[ivx]{2,}\b|[ivx](?:[ .!?)\]]*$| ?[()\[\]:,/]| - ))` +
	`|第(?P<ordinal>[一二两兩三四五六七八九十]+)|之(?P<last>[一二三四五六七八九十]+)(?:$|[ )\]-])|[(\[](?P<bracket>[一二三四五六七八九十]+|[上中下])[)\]]` +
	`|(?P<volume>[上中下前後后])[集篇編编部卷]|\s(?P<end>[上中下])$`)

// partWord is a word that only names the number beside it.
var partWord = regexp.MustCompile(`\b(?:part|pt|side|vol|volume|chapter|act|book|episode|number|no|nos|op|opus)\b|[第之号號部集篇編编章首番卷]`)

// versionYear is the year of a version, such as "(2009 Remaster)". It names no part.
var (
	versionWords = regexp.MustCompile(`remaster|version|\bver\b|\bmix\b|remix|\bedit\b|\blive\b|recorded|\bmono\b|\bstereo\b|版|现场|現場|演唱`)
	versionYear  = regexp.MustCompile(`\b(?:19|20)\p{Nd}{2}\b`)
)

const lastPart = "last" // 下: the second of two parts, or the third of three

// partsOf returns the numbers and parts of a title in their order, and the title
// without them. The names of guests do not count.
func (m matchText) partsOf(title string) (parts []string, rest string) {
	text := bracketText.ReplaceAllStringFunc(romanSigns.Replace(m.of(title)), func(bracket string) string {
		inside := bracket[1 : len(bracket)-1]
		if guestText.MatchString(inside) {
			return ""
		}
		if versionWords.MatchString(inside) {
			return versionYear.ReplaceAllString(bracket, "")
		}
		return bracket
	})
	text = openGuests.ReplaceAllString(text, "")
	if name, version, ok := strings.Cut(text, " - "); ok && versionWords.MatchString(version) {
		text = name + " - " + versionYear.ReplaceAllString(version, "")
	}
	for _, found := range titlePart.FindAllStringSubmatch(text, -1) {
		for i, name := range titlePart.SubexpNames() {
			if name != "" && found[i] != "" {
				parts = append(parts, partNumber(name, found[i]))
			}
		}
	}
	rest = partWord.ReplaceAllString(titlePart.ReplaceAllString(text, " "), " ")
	return parts, strings.Join(strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune(" .,:;-()[]#", r) }), " ")
}

// partNumber writes each spelling of a number in one way.
func partNumber(kind, value string) string {
	switch kind {
	case "digits":
		if n, err := strconv.Atoi(value); err == nil {
			return strconv.Itoa(n)
		}
		return value
	case "word":
		if n := slices.Index(strings.Fields("one two three four five six seven eight nine ten"), value); n >= 0 {
			return strconv.Itoa(n + 1)
		}
		return strconv.Itoa(int(value[0]-'a') + 1) // "Part B"
	case "roman":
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
	case "下", "後", "后":
		return lastPart
	}
	n := 0
	for _, r := range value {
		digit := map[rune]int{'一': 1, '二': 2, '两': 2, '兩': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}[r]
		if r == '十' {
			n = max(n, 1) * 10
		} else {
			n += digit
		}
	}
	return strconv.Itoa(n)
}

// romanSigns are numbers with an own character.
var romanSigns = strings.NewReplacer("ⅰ", "i", "ⅱ", "ii", "ⅲ", "iii", "ⅳ", "iv", "ⅴ", "v", "ⅵ", "vi", "ⅶ", "vii", "ⅷ", "viii", "ⅸ", "ix", "ⅹ", "x",
	"①", "1", "②", "2", "③", "3", "④", "4", "⑤", "5", "⑥", "6", "⑦", "7", "⑧", "8", "⑨", "9")

// partsDiffer reports two titles of one song that name another number or part. In
// the same words, each difference counts. In other words, such as another
// language, both must name a number that the other one does not have.
func (m matchText) partsDiffer(a, b string) bool {
	left, one := m.partsOf(a)
	right, two := m.partsOf(b)
	if one == two && one != "" {
		return !slices.Equal(left, right)
	}
	within := func(all, some []string) bool {
		return !slices.ContainsFunc(some, func(v string) bool {
			return !slices.ContainsFunc(all, func(w string) bool {
				return v == w || v == lastPart && (w == "2" || w == "3") || w == lastPart && (v == "2" || v == "3")
			})
		})
	}
	return !within(left, right) && !within(right, left)
}
