package flow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSearchVariantLinkRejectsOversizedSavedSearch(t *testing.T) {
	for _, attempt := range []bool{false, true} {
		t.Run(map[bool]string{false: "result", true: "attempt"}[attempt], func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, old := linkPair(t, s)
			preview := &SearchVariantPreview{Source: j.Source, SourceHash: j.SourceHash, Store: "JP", By: "artist", At: time.Now().UTC(), Title: SearchVariantTerm{Original: "繁體中文", Search: "繁体中文"}, Fields: map[string]ChineseTitlePreview{"TITLE": {Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Synthetic Chinese booklet", Source: j.Source, SourceHash: j.SourceHash}}}
			if attempt {
				j.SearchAttempt = &TextSearchAttempt{Number: 3, Store: "JP", By: "artist", Status: "candidates returned", Variant: preview, VariantRelated: true, At: time.Now().UTC()}
			} else {
				j.Lookup.Variant = preview
			}
			encoded, err := json.Marshal(jobForSave(j))
			if err != nil {
				t.Fatal(err)
			}
			count := (MaxInitialRecordBytes - len(encoded) - 250) / (len(idRecording) + 3)
			if count <= 0 {
				t.Fatal("unexpected fixture size")
			}
			j.AcoustID.Results[0].Recordings = make([]string, count)
			for i := range j.AcoustID.Results[0].Recordings {
				j.AcoustID.Results[0].Recordings[i] = idRecording
			}
			if err := checkRecordingObservationSize(j); err != nil {
				t.Fatal("incoming job exceeds its bound", err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			before := j
			if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same recording and edition"); err == nil || !strings.Contains(err.Error(), "524288") {
				t.Fatalf("link did not reject an oversized saved search: %v", err)
			}
			if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, before) {
				t.Fatal("refused link changed the incoming review")
			}
		})
	}
}
