package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"reflect"
	"slices"
	"strings"
)

// Retain only the newest damaged records for each track, outside the usable reviews.
const damagedManualReviewLimit = 3
const savedEarlierReview = "The saved review stays with the earlier content."
const manualReviewFailure = "The scan could not restore the saved manual review. It kept the damaged record separately. Review this file again."

const chooseAgain = "Choose the iTunes candidate again."
const inspectAgain = "Inspect the release again."
const clearedChoice = "The iTunes choice was cleared. " + chooseAgain
const clearedInspection = "The release inspection was cleared. " + inspectAgain
const expiredReview = "No saved manual review is available for this earlier file content. Only the three most recent earlier reviews are kept. Review this file again."

// A new result may replace the scan message. Keep each unfinished action
// until its own check succeeds. These flags grant no approval or evidence.
type reviewSteps struct {
	ChooseITunes, InspectRelease bool
}

func (steps reviewSteps) withResult(result string) string {
	if steps == (reviewSteps{}) {
		return result
	}
	if steps.ChooseITunes && !strings.Contains(result, chooseAgain) {
		result += " " + chooseAgain
	}
	if steps.InspectRelease && !strings.Contains(result, inspectAgain) {
		result += " " + inspectAgain
	}
	return strings.TrimSpace(result)
}

// Keep primary edits and ordinary catalogue choices outside the job. Older
// versions can still read and save the active job without erasing these rows.
type manualReview struct {
	Source, SourceHash string
	Draft              map[string]string
	Note               string
	Lookup             *Lookup
	Selected           *Selection
	Recordings         *RecordingSearch
	// These flags explain missing decisions. They hold no evidence or consent.
	ClearedITunes, ClearedInspection bool `json:",omitempty"`
}

func manualReviewOf(j Job) manualReview {
	r := manualReview{Source: j.Source, SourceHash: j.SourceHash, Draft: j.Draft, Note: j.DraftNote}
	if j.LegacyBatchDraftNote() {
		r.Note = ""
	}
	if c := j.Selection(); c != nil && !j.hasCollectionEvidence() && c.SearchVariant == nil {
		r.Selected = c
		if l := j.Lookup; l != nil && l.SourceHash == j.SourceHash && l.Variant == nil {
			r.Lookup = l
		}
	}
	if c := j.RecordingObservation(); c != nil {
		// A choice can return. Inspection, identity, consents and field
		// decisions need a new review, even for these same bytes.
		list := *j.RecordingSearch
		list.Selected = &RecordingObservation{Source: c.Source, SourceHash: c.SourceHash, ListToken: c.ListToken, Result: c.Result, Revision: c.Revision, At: c.At}
		r.Recordings = &list
	}
	r.ClearedITunes = (j.Selected != nil || j.ReviewSteps.ChooseITunes) && r.Selected == nil
	r.ClearedInspection = r.Recordings != nil && (j.ReviewSteps.InspectRelease || j.RecordingSearch.Selected.Inspection.Number > 0)
	return r
}

// Validate on a copy. A damaged row must leave the newly scanned job intact.
func restoreManualReview(j Job, raw []byte) (Job, error) {
	var saved manualReview
	if json.Unmarshal(raw, &saved) != nil || saved.Source != j.Source || saved.SourceHash != j.SourceHash || j.SourceHash == "" {
		return j, errors.New("invalid data or file binding")
	}
	for key := range saved.Draft {
		if !slices.Contains(Core, key) {
			return j, errors.New("invalid draft field")
		}
	}
	if c := saved.Selected; c != nil && (saved.ClearedITunes || c.TrackID <= 0 || c.CollectionID <= 0 || c.Store == "") {
		return j, errors.New("invalid iTunes choice")
	}
	if len(saved.Note) > 2000 || j.setDraft(saved.Draft) != nil {
		return j, errors.New("invalid primary draft")
	}
	j.Draft, j.DraftNote, j.Lookup, j.Selected, j.RecordingSearch = saved.Draft, saved.Note, saved.Lookup, saved.Selected, saved.Recordings
	// Reject stale bindings or any extra decisions in the saved lists.
	check := manualReviewOf(j)
	check.ClearedITunes, check.ClearedInspection = saved.ClearedITunes, saved.ClearedInspection
	if !reflect.DeepEqual(check, saved) {
		return j, errors.New("invalid candidate or source binding")
	}
	j.Message += " The earlier file content is back."
	if len(j.Draft) > 0 {
		j.Message += " Restored the primary draft."
	}
	if j.DraftNote != "" {
		j.Message += " Restored the identity note."
	}
	if j.Selected != nil {
		j.Message += " Restored the iTunes choice."
	}
	if j.RecordingSearch != nil {
		j.Message += " Restored the MusicBrainz choice."
	}
	j.ReviewSteps = reviewSteps{ChooseITunes: saved.ClearedITunes, InspectRelease: saved.ClearedInspection}
	if saved.ClearedITunes {
		j.Message += " " + clearedChoice
	}
	if saved.ClearedInspection {
		j.Message += " " + clearedInspection
	}
	return j, checkRecordingObservationSize(j)
}

// swapManualReview runs in the scan transaction, before the job and History
// writes. A restored review leaves the table so a later discard stays final.
func swapManualReview(tx *sql.Tx, before Job, j *Job) error {
	lifetime, err := jobLifetime(tx, j.ID)
	if err != nil {
		return err
	}
	r := manualReviewOf(before)
	hasReview := len(r.Draft) > 0 || r.Note != "" || r.Selected != nil || r.Recordings != nil
	if hasReview || r.ClearedITunes {
		body, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if len(body) > MaxInitialRecordBytes {
			return errSearchVariantCapacity
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO saved_manual_reviews(lifetime,source_hash,revision,body) VALUES(?,?,?,?)", lifetime, before.SourceHash, before.Revision, body); err != nil {
			return err
		}
		j.Message += " The file changed."
		if hasReview {
			j.Message += " " + savedEarlierReview
		}
		if r.ClearedITunes {
			j.Message += " The earlier iTunes choice was cleared."
		}
		if r.ClearedInspection {
			j.Message += " The earlier release inspection was cleared."
		}
	}
	var raw []byte
	err = tx.QueryRow("SELECT CASE WHEN octet_length(body)<=? THEN body END FROM saved_manual_reviews WHERE lifetime=? AND source_hash=?", MaxInitialRecordBytes, lifetime, j.SourceHash).Scan(&raw)
	if err == nil {
		if restored, problem := restoreManualReview(*j, raw); problem == nil {
			*j = restored
		} else {
			// Keep the original bytes, including an oversized row, out of the active list.
			if _, err = tx.Exec(`INSERT INTO damaged_manual_reviews(lifetime,source_hash,revision,body)
 SELECT lifetime,source_hash,revision,body FROM saved_manual_reviews WHERE lifetime=? AND source_hash=?`, lifetime, j.SourceHash); err != nil {
				return err
			}
			if _, err = tx.Exec(`DELETE FROM damaged_manual_reviews WHERE rowid IN (
 SELECT rowid FROM damaged_manual_reviews WHERE lifetime=? ORDER BY rowid DESC LIMIT -1 OFFSET ?)`, lifetime, damagedManualReviewLimit); err != nil {
				return err
			}
			log.Printf("job %d: cannot restore saved manual review: %v", j.ID, problem)
			j.Message += " " + manualReviewFailure
		}
		if _, err = tx.Exec("DELETE FROM saved_manual_reviews WHERE lifetime=? AND source_hash=?", lifetime, j.SourceHash); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	} else {
		// The scan of the next content records whether it kept a review for
		// the content it replaced. A visit alone does not establish that.
		var saved bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM history h WHERE job=? AND source=?
 AND instr((SELECT CASE WHEN source<>h.source THEN message END FROM history WHERE job=h.job AND id>h.id ORDER BY id LIMIT 1),?)>0)`, j.ID, j.SourceHash, savedEarlierReview).Scan(&saved); err != nil {
			return err
		}
		if saved {
			j.Message += " " + expiredReview
		}
	}
	// A notice about a cleared choice is useful only while there is space.
	// Include rows written by earlier versions. Never parse a damaged or oversized body.
	_, err = tx.Exec(`DELETE FROM saved_manual_reviews WHERE rowid IN (
 SELECT rowid FROM saved_manual_reviews WHERE lifetime=?
 ORDER BY CASE WHEN octet_length(body)>? THEN 0 WHEN json_valid(CAST(body AS TEXT)) THEN
  json_extract(CAST(body AS TEXT),'$.ClearedITunes') IS 1
  AND coalesce(json_extract(CAST(body AS TEXT),'$.Draft'),'{}')='{}'
  AND json_extract(CAST(body AS TEXT),'$.Note')=''
  AND json_type(CAST(body AS TEXT),'$.Recordings')='null'
  AND json_type(CAST(body AS TEXT),'$.Selected')='null'
 ELSE 0 END, revision DESC LIMIT -1 OFFSET ?)`, lifetime, MaxInitialRecordBytes, savedLists)
	return err
}
