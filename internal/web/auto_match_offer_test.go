package web

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestSongsAreOfferedByNameAndRefusedWithAReason(t *testing.T) {
	offered := flow.Candidate{CollectionID: 2, TrackID: 1, Title: "測試樂章 (LIVE)", Artist: "合成樂隊"}
	refused := flow.Candidate{CollectionID: 2, TrackID: 2, Title: "測試樂章", Artist: "<翻唱歌手>"}
	result := flow.AutoMatchResult{Status: "exhausted", Candidates: []string{"iTunes:HK:2:1"},
		Names:      map[string]string{"iTunes:HK:2:1": "測試樂章 (LIVE) · 合成樂隊"},
		NotOffered: []string{"iTunes HK: 測試樂章 by <翻唱歌手> is not offered, because the artist differs from the source."},
		Searches: []flow.AutoMatchSearch{{Provider: "iTunes", Store: "HK", ITunes: []flow.Candidate{offered, refused},
			Reasons: map[string]string{"iTunes:HK:2:2": "the artist differs from the source"}}}}
	job := flow.Job{ID: 1, Revision: 2, State: "review", Source: "synthetic.flac"}
	templates, err := template.New("").Funcs(choiceFuncs).Funcs(template.FuncMap{"track": track, "jobURL": jobURL, "humanize": humanize}).ParseFiles("templates/auto_match.html", "templates/match_history.html", "templates/navigation.html")
	if err == nil {
		_, err = templates.Parse(`{{define "icon"}}{{end}}`)
	}
	if err != nil {
		t.Fatal(err)
	}
	var review, history bytes.Buffer
	if err = templates.ExecuteTemplate(&review, "auto-match-result", Page{Job: job, AutoMatch: result, AutoChoices: []flow.AutoMatchChoice{{Key: "iTunes:HK:2:1", Provider: "iTunes HK", Title: offered.Title, Artist: offered.Artist, Usable: true}}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`測試樂章 (LIVE)</span><span class="artist">合成樂隊</span>`, `value="iTunes:HK:2:1"`, "Found but not offered", "by &lt;翻唱歌手&gt; is not offered, because the artist differs"} {
		if !strings.Contains(review.String(), want) {
			t.Errorf("Review does not show %q", want)
		}
	}
	if err = templates.ExecuteTemplate(&history, "match-history-page", matchHistoryPage{Job: job, Entries: []flow.AutoMatchHistoryEntry{{ID: 10, Result: result}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(history.String(), "Not offered, because the artist differs from the source") != 1 || !strings.Contains(history.String(), "測試樂章 (LIVE) · 合成樂隊 · iTunes:HK:2:1") {
		t.Error("Match history does not give one reason beside the refused song")
	}
}
