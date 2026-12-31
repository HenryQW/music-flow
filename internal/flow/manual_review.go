package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
)

// Keep primary edits and ordinary catalogue choices outside the job. Older
// versions can still read and save the active job without erasing these rows.
type manualReview struct {
	Source, SourceHash string
	Draft              map[string]string
	Note               string
	Lookup             *Lookup
	Selected           *Selection
	Recordings         *RecordingSearch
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
	return r
}

// swapManualReview runs in the scan transaction, before the job and History
// writes. A restored review leaves the table so a later discard stays final.
func swapManualReview(tx *sql.Tx, before Job, j *Job) error {
	lifetime, err := jobLifetime(tx, j.ID)
	if err != nil {
		return err
	}
	r := manualReviewOf(before)
	if len(r.Draft) > 0 || r.Note != "" || r.Selected != nil || r.Recordings != nil {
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
		j.Message += " The file changed. The earlier primary draft or candidate choice stays with the earlier content."
	}
	if before.Selected != nil && r.Selected == nil {
		j.Message += " The file changed, so the earlier iTunes choice was cleared."
	}
	var raw []byte
	err = tx.QueryRow("DELETE FROM saved_manual_reviews WHERE lifetime=? AND source_hash=? RETURNING CASE WHEN octet_length(body)<=? THEN body END", lifetime, j.SourceHash, MaxInitialRecordBytes).Scan(&raw)
	if err == nil {
		var saved manualReview
		if json.Unmarshal(raw, &saved) != nil || saved.Source != j.Source || saved.SourceHash != j.SourceHash || j.SourceHash == "" {
			return errors.New("cannot verify the saved manual review for this file")
		}
		j.Draft, j.DraftNote, j.Lookup, j.Selected, j.RecordingSearch = saved.Draft, saved.Note, saved.Lookup, saved.Selected, saved.Recordings
		// Reject stale bindings or any extra decisions in the saved lists.
		if !reflect.DeepEqual(manualReviewOf(*j), saved) {
			return errors.New("the saved candidate does not belong to this file")
		}
		if err = checkRecordingObservationSize(*j); err != nil {
			return err
		}
		j.Message += " The earlier file content is back. Its primary draft and candidate choices are available again. Check them before approval."
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec("DELETE FROM saved_manual_reviews WHERE rowid IN (SELECT rowid FROM saved_manual_reviews WHERE lifetime=? ORDER BY revision DESC LIMIT -1 OFFSET ?)", lifetime, savedLists)
	return err
}
