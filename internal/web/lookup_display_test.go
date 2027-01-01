package web

import (
	"encoding/json"
	"html"
	"net/http"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestSavedLookupDisplayPreservesRawEvidence(t *testing.T) {
	negative := "Lookup -9223372036854775808 in the iTunes HK storefront failed: provider failure"
	if got := lookupMessage(negative); got != "Lookup in the iTunes HK storefront failed: provider failure" {
		t.Fatalf("negative lookup number remained visible: %q", got)
	}
	f := recordingIdentityWebFixture(t)
	old := "Lookup 999 in the iTunes HK storefront by title and artist failed: provider <error> & detail"
	j := f.job
	j.Message = old
	j.Lookup = &flow.Lookup{Number: 999, SourceHash: j.SourceHash, Failure: old, Attempts: []flow.LookupAttempt{{Store: "TW", Status: "failed"}}}
	j.DraftArtistResolution = &flow.ArtistResolution{Provider: "manual", Outcomes: []flow.ArtistOutcome{{Source: "iTunes", Attempt: "succeeded", Failure: old}}}
	j.DraftResolution = &flow.TitleResolution{Provider: "manual", Outcomes: []flow.TitleOutcome{{Source: "iTunes", Attempt: "succeeded", Failure: old}}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(1, '2026-01-01T00:00:00Z', 0, 'review', ?, 1, ?, '')", old, j.SourceHash); err != nil {
		t.Fatal(err)
	}
	formatted := "Lookup in the iTunes HK storefront by title and artist failed: provider &lt;error&gt; &amp; detail"
	for _, path := range []string{"/jobs", "/review?id=1", "/history?id=1"} {
		w := f.request("GET", path, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), formatted) || strings.Contains(w.Body.String(), "provider <error>") {
			t.Fatalf("%s omitted safe lookup display: %d", path, w.Code)
		}
		if !strings.Contains(w.Body.String(), "This saved lookup or selection message is not verified against the retained candidates.") {
			t.Fatalf("%s did not qualify the saved lookup message", path)
		}
		if path == "/history?id=1" && (!strings.Contains(w.Body.String(), "Original saved lookup message") || !strings.Contains(w.Body.String(), html.EscapeString(old))) {
			t.Fatal("history lost the exact saved lookup message")
		}
		if path == "/review?id=1" {
			raw := html.EscapeString(j.DraftArtistResolution.EvidenceJSON())
			if !strings.Contains(w.Body.String(), raw) || !strings.Contains(w.Body.String(), "Raw evidence may contain old lookup numbers and storefront attempts") || strings.Count(w.Body.String(), formatted) < 4 {
				t.Fatal("review did not preserve raw artist evidence and format each lookup outcome")
			}
			if !strings.Contains(w.Body.String(), html.EscapeString(old)) || !strings.Contains(w.Body.String(), "Recorded search attempts and failures are not verified against the saved candidates.") {
				t.Fatal("review omitted raw title failure or the unverified attempt warning")
			}
			if strings.Count(w.Body.String(), "iTunes attempt status is not verified against the saved candidates.") < 2 || strings.Count(w.Body.String(), "Recorded iTunes lookup or selection failures are not verified against the saved candidates.") < 2 {
				t.Fatal("review claimed verified iTunes status or mislabeled selection failures")
			}
		}
	}
	var after, event string
	if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow("SELECT message FROM history WHERE job=1").Scan(&event); err != nil {
		t.Fatal(err)
	}
	if after != string(body) || event != old {
		t.Fatal("display changed saved job or history")
	}
	for _, unchanged := range []string{"Other Lookup 999 in the iTunes HK storefront", "Lookup x in the iTunes HK storefront", "Lookup 10 in another service", "Numeric iTunes collection attempt 999", "Candidate chosen from lookup x: iTunes", "Candidate chosen from lookup 9 without a colon"} {
		if lookupMessage(unchanged) != unchanged {
			t.Fatalf("changed unrelated message %q", unchanged)
		}
	}
}

func TestSavedSelectionMessageAndLookupFailureKeepTheirContext(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Message = "Candidate chosen from the saved numeric collection: iTunes track 30 in release 20 (HK storefront)."
	failure := "Lookup 765 in the iTunes HK storefront failed: provider <failure>"
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash, Failure: failure}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(1, '2026-01-01T00:00:00Z', 0, 'review', ?, 1, ?, '')", j.Message, j.SourceHash); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/jobs", "/review?id=1", "/history?id=1"} {
		w := f.request("GET", path, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "This saved lookup or selection message is not verified against the retained candidates.") {
			t.Errorf("%s omitted the selection attribution warning: %d", path, w.Code)
		}
		if path == "/review?id=1" && (!strings.Contains(w.Body.String(), "Original saved lookup failure") || !strings.Contains(w.Body.String(), html.EscapeString(failure))) {
			t.Error("review did not retain the exact saved lookup failure")
		}
	}
}

func TestSavedHistoricalSelectionOmitsUnsealedNumber(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Message = "Candidate chosen from lookup 999: iTunes track 30 in release 20 (HK storefront)."
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(1, '2026-01-01T00:00:00Z', 0, 'review', ?, 1, ?, '')", j.Message, j.SourceHash); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/jobs", "/review?id=1", "/history?id=1"} {
		w := f.request("GET", path, "", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Candidate chosen from the saved lookup: iTunes track 30") || !strings.Contains(w.Body.String(), "Original saved lookup message") || !strings.Contains(w.Body.String(), html.EscapeString(j.Message)) {
			t.Errorf("%s did not qualify and preserve the saved selection: %d", path, w.Code)
		}
	}
}

func TestSavedOptionalWarningDisplayKeepsEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for _, old := range []string{
		"No optional fields are missing. Provider and language checks have not run.",
		"Optional fields missing: genre, artwork. Provider and language checks have not run. Identifiers without verification are omitted from the listening copy: ISRC.",
	} {
		j := f.job
		j.Warning = old
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
			t.Fatal(err)
		}
		w := f.request("GET", "/review?id=1", "", "")
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "Provider and language checks have not run.") || !strings.Contains(w.Body.String(), "This note does not say if a service or a language is suitable for this song.") {
			t.Fatalf("saved warning misrepresented: %d", w.Code)
		}
		if strings.Contains(old, "ISRC") && !strings.Contains(w.Body.String(), "Identifiers without verification are omitted from the listening copy: ISRC.") {
			t.Fatal("identifier warning omitted")
		}
		var after string
		if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&after); err != nil || after != string(body) {
			t.Fatal("display changed saved evidence", err)
		}
	}
}
