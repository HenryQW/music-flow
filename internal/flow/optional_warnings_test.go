package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestWarningsOptionalWhitespace(t *testing.T) {
	for _, key := range []string{"GENRE", "DATE", "LYRICS"} {
		for _, tc := range []struct {
			name    string
			values  []string
			missing bool
		}{
			{"empty values", []string{"", ""}, true},
			{"whitespace", []string{"  ", "\n\t"}, true},
			{"real value", []string{"", " value ", " "}, false},
		} {
			t.Run(key+"/"+tc.name, func(t *testing.T) {
				m := Metadata{Tags: map[string][]string{
					"GENRE": {"genre"}, "DATE": {"2020"}, "LYRICS": {"lyrics"},
				}, ArtworkSHA256: artworkHash([]byte("art")), ArtworkBytes: 3}
				m.Tags[key] = append([]string(nil), tc.values...)
				warning := m.Warnings()
				want := "No optional fields are missing."
				if tc.missing {
					want = "Optional fields missing: " + strings.ToLower(key) + "."
				}
				if !strings.HasPrefix(warning, want) {
					t.Errorf("Warnings() = %q, want prefix %q", warning, want)
				}
				if !reflect.DeepEqual(m.Tags[key], tc.values) {
					t.Errorf("Warnings() changed %s: got %q, want %q", key, m.Tags[key], tc.values)
				}
			})
		}
	}
}
