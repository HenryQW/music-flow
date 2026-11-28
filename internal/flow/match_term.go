package flow

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MatchTerm transforms one local search field without saving or querying it.
func (s *Store) MatchTerm(ctx context.Context, value, operation string) (string, error) {
	if len(value) > 1024 || !utf8.ValidString(value) || strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) >= 0 {
		return "", errors.New("search term contains invalid text or exceeds 1024 bytes")
	}
	if operation == "strip-brackets" {
		return stripMatchBrackets(value), nil
	}
	config, ok := searchConversion(operation)
	if !ok {
		return "", errors.New("choose a valid search term operation")
	}
	value = words(value)
	if value == "" {
		return "", errors.New("enter a search term to convert")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return "", errors.New("metadata work is busy; try conversion again")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	before, packages, version, err := conversionIdentityFor(ctx, config)
	if err != nil {
		return "", err
	}
	converted, err := convertChineseWith(ctx, value, "/usr/bin/opencc", config.config)
	if err != nil {
		return "", err
	}
	after, packagesAfter, versionAfter, err := conversionIdentityFor(ctx, config)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return "", errors.New("converter components changed during conversion; try again")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return converted, nil
}

func stripMatchBrackets(value string) string {
	pairs := map[rune]rune{'(': ')', '（': '）', '[': ']', '［': '］', '【': '】'}
	closers := map[rune]bool{')': true, '）': true, ']': true, '］': true, '】': true}
	runes := []rune(value)
	var out []rune
	var stack []rune
	start, last := 0, 0
	invalid := false
	for i, r := range runes {
		if close, ok := pairs[r]; ok {
			if len(stack) == 0 {
				start, invalid = i, false
			}
			stack = append(stack, close)
		} else if closers[r] && len(stack) > 0 {
			if stack[len(stack)-1] != r {
				invalid = true
				continue
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 && !invalid {
				out = append(out, runes[last:start]...)
				last = i + 1
				if len(out) == 0 {
					for last < len(runes) && runes[last] == ' ' {
						last++
					}
				} else if last == len(runes) {
					for len(out) > 0 && out[len(out)-1] == ' ' {
						out = out[:len(out)-1]
					}
				} else if (runes[last] == '\n' || runes[last] == '\r') && out[len(out)-1] == ' ' {
					for len(out) > 0 && out[len(out)-1] == ' ' {
						out = out[:len(out)-1]
					}
				} else if out[len(out)-1] == ' ' && runes[last] == ' ' {
					last++
				} else if !unicode.IsSpace(out[len(out)-1]) && !unicode.IsSpace(runes[last]) {
					out = append(out, ' ')
				}
			}
		}
	}
	return string(append(out, runes[last:]...))
}
