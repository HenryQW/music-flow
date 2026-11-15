package flow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReleaseComposerRecordBoundaries(t *testing.T) {
	array := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("{},", n), ",") + "]" }
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{
		{"bytes exact", `{"note":"` + strings.Repeat("x", maxComposerBytes-len(`{"note":""}`)) + `"}`, true},
		{"bytes over", strings.Repeat(" ", maxComposerBytes+1), false},
		{"shared exact", `{"Shared":` + array(256) + `}`, true},
		{"shared over", `{"Shared":` + array(257) + `}`, false},
		{"composer exact", `{"Positions":{"0":{"Composers":` + array(32) + `}}}`, true},
		{"composer over", `{"Positions":{"0":{"Composers":` + array(33) + `}}}`, false},
		{"position array exact", `{"Preview":{"Layout":{"Positions":` + array(1000) + `}}}`, true},
		{"position array over", `{"Preview":{"Layout":{"Positions":` + array(1001) + `}}}`, false},
		{"members over", `{"Preview":{"Binding":{"Members":` + array(101) + `}}}`, false},
		{"relations over", `{"Positions":{"0":{"Observation":{"Evidence":{"Works":` + array(257) + `}}}}}`, false},
		{"media over", `{"Preview":{"Layout":{"Media":101}}}`, false},
		{"field fold", `{"Positions":{},"Poſitions":{}}`, false},
		{"nested fold", `{"Positions":{"0":{"Composers":[],"Compo\u017fers":[]}}}`, false},
		{"single fold over", `{"Poſitions":{"0":{"Compoſers":` + array(33) + `}}}`, false},
		{"single fold valid", `{"Poſitions":{"0":{"Compoſers":` + array(32) + `}}}`, true},
		{"key fold", `{"Rank":1,"RanK":2}`, false},
		{"integer alias", `{"Positions":{"0":{},"00":{}}}`, false},
		{"integer plus", `{"Positions":{"+1":{}}}`, false},
		{"integer negative zero", `{"Positions":{"-0":{}}}`, false},
		{"integer over", `{"Positions":{"1000":{}}}`, false},
		{"integer exact", `{"Positions":{"999":{}}}`, true},
		{"repeated integer", `{"Positions":{"1":{},"\u0031":{}}}`, false},
		{"qualifier exact keys", `{"attribute-values":{"s":"one","ſ":"two"}}`, true},
		{"qualifier repeated keys", `{"attribute-values":{"s":"one","s":"two"}}`, false},
		{"trailing", `{} {}`, false},
		{"nesting", strings.Repeat("[", 66) + strings.Repeat("]", 66), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := reviewJSONBounds([]byte(tc.raw)); (err == nil) != tc.valid {
				t.Fatal("unexpected bound result", err)
			}
		})
	}
	// Both stored record readers must run the boundary before typed decoding.
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	for _, table := range []string{"release_layouts", "release_composers"} {
		original := ""
		if err := s.db.QueryRow("SELECT body FROM "+table+" WHERE release=?", j.Release.ID).Scan(&original); err != nil {
			t.Fatal(err)
		}
		for _, body := range []string{`{"Version":1,"Revision":1,"Positions":{"0":{},"00":{}}}`, `{"Version":1,"Revision":1,"Positions":{},"Poſitions":{}}`, strings.Repeat("x", maxComposerBytes+1)} {
			if _, err := s.db.Exec("UPDATE "+table+" SET body=? WHERE release=?", body, j.Release.ID); err != nil {
				t.Fatal(err)
			}
			if table == "release_layouts" {
				if p, err := s.layoutRecord(j.Release.ID); err == nil || p.Preview != nil || p.Positions != nil {
					t.Fatal("layout decoded unchecked record", err)
				}
			} else {
				if p, err := s.composerRecord(j.Release.ID); err == nil || p.Revision != 0 || p.Positions != nil {
					t.Fatal("composer decoded unchecked record", err)
				}
			}
		}
		if _, err := s.db.Exec("UPDATE "+table+" SET body=? WHERE release=?", original, j.Release.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE release_composers SET body='{"Version":1,"Revision":1,"Positions":null}' WHERE release=?`, j.Release.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.composerRecord(j.Release.ID); err == nil || !strings.Contains(err.Error(), "lacks its layout or position record") {
		t.Fatal("incomplete saved state reached mutation", err)
	}
}

func TestReleaseComposerTextBoundaries(t *testing.T) {
	line := "person:a | Exact 同名 | Evidence"
	credits, err := ParseComposerCredits(line + "\r\nperson:b | Exact 同名 | Other person\r\n")
	if err != nil || len(credits) != 2 || credits[0].Name != credits[1].Name || credits[0].Identity == credits[1].Identity {
		t.Fatal("ordinary browser multiline credits failed", credits, err)
	}
	if !composerText("Page 1\r\nPage 2", 2000) || composerText("Page 1\rPage 2", 2000) || composerText("nul\x00", 2000) || composerText(string([]byte{255}), 2000) {
		t.Fatal("multiline evidence boundary failed")
	}
	for _, tc := range []struct {
		name   string
		credit ComposerCredit
		valid  bool
	}{
		{"exact", ComposerCredit{strings.Repeat("i", 256), strings.Repeat("n", 512), strings.Repeat("e", 2000)}, true},
		{"identity over", ComposerCredit{strings.Repeat("i", 257), "name", "evidence"}, false},
		{"name over", ComposerCredit{"id", strings.Repeat("n", 513), "evidence"}, false},
		{"evidence over", ComposerCredit{"id", "name", strings.Repeat("e", 2001)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateComposerCredits([]ComposerCredit{tc.credit}, 32); (err == nil) != tc.valid {
				t.Fatal(err)
			}
		})
	}
	var lines []string
	for i := 0; i < 32; i++ {
		b, _ := json.Marshal(i)
		lines = append(lines, string(b)+" | Name | Evidence")
	}
	if _, err := ParseComposerCredits(strings.Join(lines, "\r\n") + "\r\n"); err != nil {
		t.Fatal("32 browser lines refused", err)
	}
	if _, err := ParseComposerCredits(strings.Join(append(lines, line), "\n")); err == nil {
		t.Fatal("33 lines accepted")
	}
	if _, err := ParseComposerCredits(line + "\n" + line); err == nil {
		t.Fatal("duplicate identity accepted")
	}
}
