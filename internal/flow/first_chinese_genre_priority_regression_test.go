package flow

import (
	"slices"
	"strings"
	"testing"
)

func TestGenreRetryRejectsRestoredPriority(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveGenre(t, s, genreFixture(t, s))
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true); err == nil || !strings.Contains(err.Error(), "conversion did not change") {
		t.Fatal("fixture did not fail conversion", err)
	}
	j = jobAt(t, s, j.Source)
	order := s.Settings().Priority
	changed := slices.Clone(order)
	changed[0], changed[1] = changed[1], changed[0]
	if err := s.SetPriority(changed); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	before := recoveryBody(t, s, j.ID)
	err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true)
	if err == nil || strings.Contains(err.Error(), "conversion did not change") || recoveryBody(t, s, j.ID) != before {
		t.Fatal("restored priority revived retry", err)
	}
}
