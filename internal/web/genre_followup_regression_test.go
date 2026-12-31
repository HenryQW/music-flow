package web

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestGenreFollowupRenderFailure(t *testing.T) {
	templates := template.Must(template.New("page").Parse(`partial page {{index .Job.DraftGenre.Correction.Values 0}}`))
	s := &Server{templates: templates}
	w := httptest.NewRecorder()
	s.render(w, Page{HasCounts: true, Job: flow.Job{DraftGenre: &flow.FirstGenre{}}}, http.StatusOK, "")
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "partial page") {
		t.Fatalf("template failure returned status %d and body %q", w.Code, w.Body.String())
	}
}

func TestGenreFollowupEmptySavedManualValuesPage(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.DraftGenre = &flow.FirstGenre{Present: true, Correction: flow.TrackCorrection{Before: []string{"original"}, Values: []string{}, Source: j.Source, SourceHash: j.SourceHash, Note: "Synthetic manual review", At: time.Now().UTC()}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review/convert-genre?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "</html>") || !strings.Contains(w.Body.String(), "unsupported") {
		t.Fatalf("success response hid or truncated unsupported saved genre evidence: status %d, complete %v", w.Code, strings.Contains(w.Body.String(), "</html>"))
	}
	var after string
	if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != string(raw) {
		t.Fatalf("page changed saved evidence: %v", err)
	}
}
