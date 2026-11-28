package flow

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestMatchTermBrackets(t *testing.T) {
	s := &Store{}
	for _, tc := range []struct{ input, want string }{
		{"Song (Live [2020]) Mix", "Song Mix"},
		{"一（现场【版本】）二［extra］三", "一 二 三"},
		{"A[one]B", "A B"},
		{"(only)", ""},
		{"A (unfinished [nested]", "A (unfinished [nested]"},
		{"A (wrong [pair) still] B", "A (wrong [pair) still] B"},
		{"A ) literal", "A ) literal"},
		{"Artist (note)\nOther [note]", "Artist\nOther"},
		{"(one) (two)", ""},
	} {
		got, err := s.MatchTerm(context.Background(), tc.input, "strip-brackets")
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestMatchTermValidationAndCapacity(t *testing.T) {
	s := &Store{slots: make(chan struct{}, 1)}
	for _, tc := range []struct{ value, operation string }{
		{string([]byte{0xff}), "strip-brackets"},
		{"bad\x00text", "strip-brackets"},
		{strings.Repeat("a", 1025), "strip-brackets"},
		{"text", "unknown"},
		{" \n ", "s2t"},
	} {
		if _, err := s.MatchTerm(context.Background(), tc.value, tc.operation); err == nil {
			t.Errorf("accepted %q with %q", tc.value, tc.operation)
		}
	}
	s.slots <- struct{}{}
	if _, err := s.MatchTerm(context.Background(), "简体", "s2t"); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("full capacity: %v", err)
	}
}

func TestMatchTermPinnedChineseConversion(t *testing.T) {
	if _, err := os.Stat("/usr/bin/opencc"); os.IsNotExist(err) {
		t.Skip("pinned OpenCC runtime is not installed")
	}
	s := &Store{slots: make(chan struct{}, 1)}
	for _, tc := range []struct{ operation, input, want string }{
		{"s2t", "简体中文\n艺术家", "簡體中文 藝術家"},
		{"t2s", "繁體中文\n藝術家", "繁体中文 艺术家"},
	} {
		got, err := s.MatchTerm(context.Background(), tc.input, tc.operation)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.operation, got, err, tc.want)
		}
	}
}
