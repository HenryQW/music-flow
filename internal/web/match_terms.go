package web

import (
	"net/http"
	"unicode/utf8"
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
