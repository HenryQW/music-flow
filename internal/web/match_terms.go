package web

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

var matchInputs = map[string]string{
	"TITLE": "match_title", "ARTIST": "match_artist", "ALBUM": "match_album",
}

// matchTerms returns a complete set only when the submitted inputs can be shown safely.
// Missing query inputs use the corresponding core draft, as with older forms.
func matchTerms(r *http.Request) map[string]string {
	present := false
	terms := make(map[string]string, len(matchInputs))
	for key, input := range matchInputs {
		values, ok := r.PostForm[input]
		if ok {
			present = true
		} else {
			values = r.PostForm[key]
		}
		if len(values) != 1 || !utf8.ValidString(values[0]) {
			return nil
		}
		terms[key] = values[0]
	}
	if !present {
		return nil
	}
	return terms
}

func hasMatchInputs(r *http.Request) bool {
	for _, name := range matchInputs {
		if r.PostForm.Has(name) {
			return true
		}
	}
	return false
}

// Saved attempts predate structured query storage. Only replay complete,
// unambiguous provider queries. Diagnostic messages stay read-only.
type attemptQuery struct{ Provider, Store, Title, Artist string }

func (p Page) AttemptQuery(description string) *attemptQuery {
	if !p.Job.CanLookup() || len(description) > 1024 || (len(description) == 1024 && strings.HasSuffix(description, "…")) {
		return nil
	}
	provider, terms, ok := strings.Cut(description, ": ")
	if !ok || strings.Count(terms, " / ") != 1 {
		return nil
	}
	title, artist, _ := strings.Cut(terms, " / ")
	if title == "" && artist == "" {
		return nil
	}
	q := &attemptQuery{Provider: "MusicBrainz", Title: title, Artist: artist}
	if provider == "MusicBrainz" {
		return q
	}
	for _, store := range flow.Stores {
		if provider == "iTunes "+store.Code {
			q.Provider, q.Store = "iTunes", store.Code
			return q
		}
	}
	return nil
}
