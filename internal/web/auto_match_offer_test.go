package web

import (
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
	f := recordingIdentityWebFixture(t)
	f.saveAutoMatch(t, result)
	page := func(path string) string { return f.request("GET", path, "", "").Body.String() }
	review := page("/review?id=1")
	for _, want := range []string{`測試樂章 (LIVE)</span><span class="artist">合成樂隊</span>`, `value="iTunes:HK:2:1"`, "Found but not offered", "by &lt;翻唱歌手&gt; is not offered, because the artist differs"} {
		if !strings.Contains(review, want) {
			t.Errorf("Review does not show %q", want)
		}
	}
	history := page("/match-history?id=1")
	if strings.Count(history, "Not offered, because the artist differs from the source") != 1 || !strings.Contains(history, "測試樂章 (LIVE) · 合成樂隊 · iTunes:HK:2:1") {
		t.Error("Match history does not give one reason beside the refused song")
	}
}
