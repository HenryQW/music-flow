package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

var ErrEditionUnsupported = errors.New("typed save refuses unsupported structured recipient data; no record was rewritten")

func hasEditionRecord(j Job) bool {
	return j.Correction != nil || len(j.ChineseAlbumHistory) > 0 || j.LinkPrior != nil && len(j.LinkPrior.Review.ChineseAlbumHistory) > 0 || j.AcceptedITunesEdition != nil || len(j.HistoricalITunesEditions) > 0 || j.LinkPrior != nil && len(j.LinkPrior.Review.HistoricalITunesEditions) > 0 || len(j.DateCorrectionHistory) > 0 || len(j.DraftEditionReuse) > 0 || j.AcceptedEditionReuse != nil || j.RetiredEditionReuse != nil || j.DraftGenre != nil || j.DraftDate != nil || len(j.TrackCorrections) > 0 || j.LinkPrior != nil && (len(j.LinkPrior.Review.DateCorrectionHistory) > 0 || j.LinkPrior.Review.DateCorrection != nil || len(j.LinkPrior.Review.DraftEditionReuse) > 0 || j.LinkPrior.Review.DraftGenre != nil || j.LinkPrior.Review.DraftDate != nil)
}

func publishedGenreField(name string) bool {
	return strings.EqualFold(name, "PublishedChineseGenrePreview") || strings.EqualFold(name, "PublishedChineseGenreRequest") || strings.EqualFold(name, "PublishedChineseGenreHistory")
}

func recordingGenreField(name string) bool {
	for _, field := range []string{"DraftRecordingGenre", "DraftGenreResolution", "AcceptedRecordingGenre", "HistoricalRecordingGenres", "FirstChineseGenre", "ChineseGenreHistory", "PublishedChineseGenrePreview", "PublishedChineseGenreRequest", "PublishedChineseGenreHistory"} {
		if strings.EqualFold(name, field) {
			return true
		}
	}
	return false
}

// These fields contain saved correction evidence. A typed save must not
// discard evidence that the current job format does not understand.
func editionField(name string) bool {
	if recordingGenreField(name) {
		return true
	}
	for _, field := range []string{"AcceptedITunesEdition", "HistoricalITunesEditions", "DraftEditionReuse", "AcceptedEditionReuse", "RetiredEditionReuse", "DraftGenre", "DraftDate", "TrackCorrections", "DateCorrectionHistory", "CorrectionHistory", "Correction", "ChineseAlbumHistory", "QQMusicSearch", "QQMusicApproval"} {
		if strings.EqualFold(name, field) {
			return true
		}
	}
	return false
}

// Inspect every occurrence before typed decoding can overwrite or merge it.
// Only Job, LinkPrior and LinkReview are struct scopes here. Other values,
// including genuine maps and opaque edition evidence, retain their own semantics.
func checkRawEditionFields(raw string, proposed bool) (bool, error) {
	relevant, ambiguous := proposed, false
	var visit func([]byte, int) error
	visit = func(raw []byte, scope int) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token != json.Delim('{') {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return err
			}
			name := token.(string)
			folded := strings.Map(func(r rune) rune {
				smallest := r
				for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
					if next < smallest {
						smallest = next
					}
				}
				return smallest
			}, name)
			if seen[folded] {
				ambiguous = true
			}
			seen[folded] = true
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			if scope == 0 && editionField(name) || scope == 2 && (recordingGenreField(name) || strings.EqualFold(name, "HistoricalITunesEditions") || strings.EqualFold(name, "DraftEditionReuse") || strings.EqualFold(name, "DraftGenre") || strings.EqualFold(name, "DraftDate") || strings.EqualFold(name, "DateCorrection") || strings.EqualFold(name, "DateCorrectionHistory") || strings.EqualFold(name, "Correction") || strings.EqualFold(name, "CorrectionHistory") || strings.EqualFold(name, "ChineseAlbumHistory") || strings.EqualFold(name, "QQMusicSearch")) {
				relevant = true
			}
			if scope == 0 && strings.EqualFold(name, "LinkPrior") || scope == 1 && strings.EqualFold(name, "Review") {
				if err = visit(value, scope+1); err != nil {
					return err
				}
			}
		}
		_, err = d.Token()
		return err
	}
	if err := visit([]byte(raw), 0); err != nil {
		return false, err
	}
	if relevant && ambiguous {
		return true, fmt.Errorf("%w: repeated effective job or linked-review fields", ErrEditionUnsupported)
	}
	return relevant, nil
}

// Oversized jobs cannot enter the raw decoder. Inspect only bounded key names
// at the real root and LinkPrior.Review depths, including overwritten ancestors.
func storedEditionMarker(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, id int64) (bool, error) {
	return storedEditionMarkerExceptPublishedGenre(q, id, false)
}

func storedEditionMarkerExceptPublishedGenre(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, id int64, excludePublishedGenre bool) (bool, error) {
	rows, err := q.Query(`WITH fields AS (SELECT id,parent,key FROM json_tree((SELECT body FROM jobs WHERE id=?)))
 SELECT CASE WHEN octet_length(c.key)<=256 THEN c.key END,
 CASE WHEN octet_length(p.key)<=256 THEN p.key END,
 CASE WHEN octet_length(g.key)<=256 THEN g.key END,p.parent IS NULL
 FROM fields c JOIN fields p ON p.id=c.parent
 LEFT JOIN fields g ON g.id=p.parent LEFT JOIN fields r ON r.id=g.parent
 WHERE p.parent IS NULL OR (r.id IS NOT NULL AND r.parent IS NULL)`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, parent, grand sql.NullString
		var root bool
		if err = rows.Scan(&key, &parent, &grand, &root); err != nil {
			return false, err
		}
		if (!excludePublishedGenre || !publishedGenreField(key.String)) && (root && editionField(key.String) || !root && strings.EqualFold(grand.String, "LinkPrior") && strings.EqualFold(parent.String, "Review") && (recordingGenreField(key.String) || strings.EqualFold(key.String, "HistoricalITunesEditions") || strings.EqualFold(key.String, "DraftEditionReuse") || strings.EqualFold(key.String, "DraftGenre") || strings.EqualFold(key.String, "DraftDate") || strings.EqualFold(key.String, "DateCorrection") || strings.EqualFold(key.String, "DateCorrectionHistory") || strings.EqualFold(key.String, "Correction") || strings.EqualFold(key.String, "CorrectionHistory") || strings.EqualFold(key.String, "ChineseAlbumHistory") || strings.EqualFold(key.String, "QQMusicSearch"))) {
			return true, rows.Close()
		}
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	return false, rows.Close()
}

func firstChineseConversionField(name string) bool {
	return strings.EqualFold(name, "FirstChineseTitle") || strings.EqualFold(name, "FirstChinesePreview") || strings.EqualFold(name, "FirstChineseRequest") || strings.EqualFold(name, "ChineseTitleHistory") || strings.EqualFold(name, "RetiredImportedTitles") || strings.EqualFold(name, "RetiredImportedArtists") || strings.EqualFold(name, "FirstChineseArtist") || strings.EqualFold(name, "FirstChineseArtistPreview") || strings.EqualFold(name, "FirstChineseArtistRequest") || strings.EqualFold(name, "ChineseArtistHistory")
}

func chineseAlbumTitleField(name string) bool {
	return strings.EqualFold(name, "HistoricalAlbumTitles") || strings.EqualFold(name, "FirstChineseAlbumTitle") || strings.EqualFold(name, "FirstChineseAlbumTitlePreview") || strings.EqualFold(name, "FirstChineseAlbumTitleRequest") || strings.EqualFold(name, "AcceptedChineseAlbumTitle")
}

func chineseAlbumArtistField(name string) bool {
	return firstChineseConversionField(name) || chineseAlbumTitleField(name) || strings.EqualFold(name, "HistoricalAlbumArtists") || strings.EqualFold(name, "FirstChineseAlbumArtist") || strings.EqualFold(name, "FirstChineseAlbumArtistPreview") || strings.EqualFold(name, "FirstChineseAlbumArtistRequest") || strings.EqualFold(name, "AcceptedChineseAlbumArtist")
}

func hasRecordingGenreEvidence(j Job) bool {
	return j.PublishedChineseGenrePreview != nil || j.PublishedChineseGenreRequest != nil || len(j.PublishedChineseGenreHistory) > 0 || j.LinkPrior != nil && len(j.LinkPrior.Review.PublishedChineseGenreHistory) > 0 || j.FirstChineseGenre != nil || len(j.ChineseGenreHistory) > 0 || j.LinkPrior != nil && (j.LinkPrior.Review.FirstChineseGenre != nil || len(j.LinkPrior.Review.ChineseGenreHistory) > 0) || j.DraftRecordingGenre != nil || j.DraftGenreResolution != nil || j.AcceptedRecordingGenre != nil || len(j.HistoricalRecordingGenres) > 0 || j.LinkPrior != nil && (j.LinkPrior.Review.DraftRecordingGenre != nil || j.LinkPrior.Review.DraftGenreResolution != nil || len(j.LinkPrior.Review.HistoricalRecordingGenres) > 0)
}

func hasRecordingEvidence(j Job) bool {
	if j.FirstChineseArtist != nil || j.FirstChineseArtistPreview != nil || j.FirstChineseArtistRequest != nil || len(j.ChineseArtistHistory) > 0 || j.LinkPrior != nil && (j.LinkPrior.Review.FirstChineseArtist != nil || j.LinkPrior.Review.FirstChineseArtistPreview != nil || len(j.LinkPrior.Review.ChineseArtistHistory) > 0) {
		return true
	}
	return len(j.RetiredImportedArtists) > 0 || j.LinkPrior != nil && len(j.LinkPrior.Review.RetiredImportedArtists) > 0 || j.FirstChineseTitle != nil || j.FirstChinesePreview != nil || j.FirstChineseRequest != nil || len(j.ChineseTitleHistory) > 0 || len(j.RetiredImportedTitles) > 0 || j.LinkPrior != nil && (len(j.LinkPrior.Review.RetiredImportedTitles) > 0 || j.LinkPrior.Review.FirstChineseTitle != nil || j.LinkPrior.Review.FirstChinesePreview != nil || len(j.LinkPrior.Review.ChineseTitleHistory) > 0) || hasRecordingGenreEvidence(j) || j.CollectionObservation != nil || j.AcceptedITunesEdition != nil || len(j.HistoricalITunesEditions) > 0 || j.LinkPrior != nil && len(j.LinkPrior.Review.HistoricalITunesEditions) > 0 || len(j.HistoricalReleaseDates) > 0 || j.AcceptedReleaseDate != nil || len(j.HistoricalAlbumTitles) > 0 || j.FirstChineseAlbumTitle != nil || j.FirstChineseAlbumTitlePreview != nil || j.FirstChineseAlbumTitleRequest != nil || j.AcceptedChineseAlbumTitle != nil || len(j.HistoricalAlbumArtists) > 0 || j.FirstChineseAlbumArtist != nil || j.FirstChineseAlbumArtistPreview != nil || j.FirstChineseAlbumArtistRequest != nil || j.AcceptedChineseAlbumArtist != nil || j.RecordingSearch != nil || j.LRCLIBSearch != nil || j.QQMusicSearch != nil || j.AcceptedRecordingIdentity != nil || j.AcceptedRecordingRelationships != nil || j.AcceptedAlbumTitle != nil || j.AcceptedAlbumArtist != nil ||
		j.LinkPrior != nil && (len(j.LinkPrior.Review.HistoricalReleaseDates) > 0 || j.LinkPrior.Review.RecordingSearch != nil || j.LinkPrior.Review.LRCLIBSearch != nil || j.LinkPrior.Review.QQMusicSearch != nil || len(j.LinkPrior.Review.HistoricalAlbumTitles) > 0 || j.LinkPrior.Review.FirstChineseAlbumTitle != nil || j.LinkPrior.Review.FirstChineseAlbumTitlePreview != nil || len(j.LinkPrior.Review.HistoricalAlbumArtists) > 0 || j.LinkPrior.Review.FirstChineseAlbumArtist != nil || j.LinkPrior.Review.FirstChineseAlbumArtistPreview != nil)
}

func hasSearchVariantEvidence(j Job) bool {
	review := func(lookup *Lookup, selected *Selection, attempt *TextSearchAttempt, preview *SearchVariantPreview) bool {
		return attempt != nil || preview != nil || lookup != nil && (lookup.Variant != nil || lookup.Collection != nil && len(lookup.Collection.Plan) != 0) || selected != nil && selected.SearchVariant != nil
	}
	hasPlan := func(r *TitleResolution) bool { return r != nil && r.Collection != nil && len(r.Collection.Plan) != 0 }
	if j.SearchVariantRequest != nil || review(j.Lookup, j.Selected, j.SearchAttempt, j.SearchVariantPreview) || hasPlan(j.DraftResolution) || hasPlan(j.TitleResolution) || hasPlan(j.RefreshedTitleResolution) {
		return true
	}
	if j.LinkPrior != nil {
		r := j.LinkPrior.Review
		return review(r.Lookup, r.Selected, r.SearchAttempt, r.SearchVariantPreview) || hasPlan(r.DraftResolution)
	}
	return false
}

// Inspect search and recording fields in Job and its saved link review. JSON
// keys use Go's Unicode case folding, including duplicate and unsupported values.
func storedSearchVariantMarker(tx holdQuery, id int64) (bool, error) {
	return storedSearchVariantMarkerExceptPublishedGenre(tx, id, false)
}

func storedSearchVariantMarkerExceptPublishedGenre(tx holdQuery, id int64, excludePublishedGenre bool) (bool, error) {
	rows, err := tx.Query(`WITH fields AS (SELECT id,parent,key,type FROM json_tree((SELECT body FROM jobs WHERE id=?)))
 SELECT CASE WHEN octet_length(c.key)<=256 THEN c.key END,
 CASE WHEN octet_length(p.key)<=256 THEN p.key END,
 CASE WHEN octet_length(g.key)<=256 THEN g.key END,
 CASE WHEN octet_length(h.key)<=256 THEN h.key END,
 c.type, p.parent IS NULL, g.id IS NOT NULL AND g.parent IS NULL,
 h.id IS NOT NULL AND h.parent IS NULL, i.id IS NOT NULL AND i.parent IS NULL
 FROM fields c JOIN fields p ON p.id=c.parent
 LEFT JOIN fields g ON g.id=p.parent LEFT JOIN fields h ON h.id=g.parent
 LEFT JOIN fields i ON i.id=h.parent
 WHERE c.key IS NOT NULL
 AND (p.parent IS NULL OR g.parent IS NULL OR h.parent IS NULL OR i.parent IS NULL)`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, parent, grand, great sql.NullString
		var valueType string
		var depth1, depth2, depth3, depth4 bool
		if err = rows.Scan(&key, &parent, &grand, &great, &valueType, &depth1, &depth2, &depth3, &depth4); err != nil {
			return false, err
		}
		is := strings.EqualFold
		if valueType == "null" && !firstChineseConversionField(key.String) && !chineseAlbumTitleField(key.String) {
			continue
		}
		rootField := is(key.String, "SearchAttempt") || is(key.String, "SearchVariantPreview") || is(key.String, "SearchVariantRequest")
		recordingGenre := recordingGenreField(key.String) && (!excludePublishedGenre || !publishedGenreField(key.String))
		recordingField := recordingGenre || is(key.String, "AcceptedITunesEdition") || is(key.String, "HistoricalITunesEditions") || is(key.String, "CollectionObservation") || is(key.String, "AcceptedReleaseDate") || is(key.String, "HistoricalReleaseDates") || chineseAlbumArtistField(key.String) || (is(key.String, "RecordingSearch") || is(key.String, "LRCLIBSearch") || is(key.String, "QQMusicSearch")) || is(key.String, "AcceptedRecordingIdentity") || is(key.String, "AcceptedRecordingRelationships") || is(key.String, "AcceptedAlbumTitle") || is(key.String, "AcceptedAlbumArtist")
		linkedRecording := recordingGenre || is(key.String, "HistoricalITunesEditions") || is(key.String, "HistoricalReleaseDates") || chineseAlbumArtistField(key.String) || (is(key.String, "RecordingSearch") || is(key.String, "LRCLIBSearch") || is(key.String, "QQMusicSearch"))
		childField := is(parent.String, "Lookup") && is(key.String, "Variant") || is(parent.String, "Selected") && is(key.String, "SearchVariant")
		if (rootField || recordingField) && depth1 || (rootField || linkedRecording) && depth3 && is(parent.String, "Review") && is(grand.String, "LinkPrior") ||
			childField && (depth2 || depth4 && is(grand.String, "Review") && is(great.String, "LinkPrior")) {
			return true, rows.Close()
		}
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	return false, rows.Close()
}

// Locate fallback plans even if duplicate ancestors hide them from typed decoding.
// Keep four-rune non-ASCII keys for the Unicode-aware comparison below.
func storedCollectionPlanMarker(tx holdQuery, id int64) (bool, error) {
	rows, err := tx.Query(`WITH fields AS (SELECT id,parent,key FROM json_tree((SELECT body FROM jobs WHERE id=?)))
 SELECT CASE WHEN octet_length(c.key)<=256 THEN c.key END,
 CASE WHEN octet_length(p.key)<=256 THEN p.key END,
 CASE WHEN octet_length(g.key)<=256 THEN g.key END,
 CASE WHEN octet_length(h.key)<=256 THEN h.key END,
 CASE WHEN octet_length(i.key)<=256 THEN i.key END,
 h.parent IS NULL,j.parent IS NULL
 FROM fields c JOIN fields p ON p.id=c.parent JOIN fields g ON g.id=p.parent
 JOIN fields h ON h.id=g.parent LEFT JOIN fields i ON i.id=h.parent LEFT JOIN fields j ON j.id=i.parent
 WHERE (c.key COLLATE NOCASE = 'Plan' OR (length(c.key)=4 AND octet_length(c.key)>4))
 AND (h.parent IS NULL OR j.parent IS NULL)`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, parent, grand, great, ancestor sql.NullString
		var root, linked sql.NullBool
		if err := rows.Scan(&key, &parent, &grand, &great, &ancestor, &root, &linked); err != nil {
			return false, err
		}
		is := strings.EqualFold
		rootResolution := is(grand.String, "Lookup") || is(grand.String, "DraftResolution") || is(grand.String, "TitleResolution") || is(grand.String, "RefreshedTitleResolution")
		linkedResolution := is(grand.String, "Lookup") || is(grand.String, "DraftResolution")
		if is(key.String, "Plan") && is(parent.String, "Collection") && (root.Valid && root.Bool && rootResolution || linked.Valid && linked.Bool && linkedResolution && is(great.String, "Review") && is(ancestor.String, "LinkPrior")) {
			return true, rows.Close()
		}
	}
	return false, rows.Err()
}

// Guard both sides of a whole-job rewrite. A competing action may clear the
// proposed draft, while a first save after discard has no current edition field.
// Explicit discard uses native field-only updates and does not enter this guard.
func guardEditionSaves(tx *sql.Tx, jobs ...*Job) error {
	return checkEditionSaveGuards(tx, correctionNoteCapture(tx), jobs...)
}

func correctionNoteCapture(tx *sql.Tx) func(Job) error {
	return func(before Job) error {
		lifetime, err := jobLifetime(tx, before.ID)
		if err != nil {
			return err
		}
		return retainCorrectionNote(tx, lifetime, before, before.Correction, time.Now().UTC())
	}
}

func checkEditionSaveGuards(tx holdQuery, captureCorrection func(Job) error, jobs ...*Job) error {
	for _, j := range jobs {
		if j.ID == 0 {
			continue
		}
		if err := checkNoEditionHold(tx, j.ID); err != nil {
			return err
		}
		var raw sql.NullString
		if err := tx.QueryRow("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, j.ID).Scan(&raw); err != nil {
			return err
		}
		search, err := storedSearchVariantMarker(tx, j.ID)
		if err != nil {
			return err
		}
		plan, err := storedCollectionPlanMarker(tx, j.ID)
		if err != nil {
			return err
		}
		search = search || plan || hasSearchVariantEvidence(*j) || hasRecordingEvidence(*j)
		if !raw.Valid {
			// Keep stale large-row saves from dropping or bypassing a lock.
			var saved string
			if err := tx.QueryRow(`SELECT coalesce(json_extract(body,'$.FieldPolicies'),'{}') FROM jobs WHERE id=?`, j.ID).Scan(&saved); err != nil {
				return err
			}
			var before Job
			if err := json.Unmarshal([]byte(saved), &before.FieldPolicies); err != nil {
				return err
			}
			if len(before.FieldPolicies) > 0 || len(j.FieldPolicies) > 0 {
				if err := tx.QueryRow(`SELECT json_extract(body,'$.Revision') FROM jobs WHERE id=?`, j.ID).Scan(&before.Revision); err != nil {
					return err
				}
				if err := guardFieldPolicyEdit(before, *j); err != nil {
					return err
				}
			}
			relevant := hasEditionRecord(*j) || search
			if !relevant {
				var err error
				relevant, err = storedEditionMarker(tx, j.ID)
				if err != nil {
					return err
				}
			}
			if relevant {
				return ErrEditionRecipientCapacity
			}
			continue
		}
		if _, err := checkFirstChineseTitleWire([]byte(raw.String)); err != nil {
			return err
		}
		if hasInspectionNative([]byte(raw.String), [][]string{{"RetiredImportedTitles"}, {"RetiredImportedArtists"}, {"LinkPrior", "Review", "RetiredImportedTitles"}, {"LinkPrior", "Review", "RetiredImportedArtists"}}) {
			if err := checkInspectionJobWire([]byte(raw.String)); err != nil {
				return err
			}
		}
		publishedGenre, err := checkPublishedGenreWire([]byte(raw.String))
		if err != nil {
			return err
		}
		relevant, err := checkRawEditionFields(raw.String, hasEditionRecord(*j) || search || publishedGenre)
		if err != nil {
			return err
		}
		// Retain existing decoding failures for genuinely unrelated records.
		var before Job
		if err = json.Unmarshal([]byte(raw.String), &before); err != nil {
			return err
		}
		if err = guardFieldPolicyEdit(before, *j); err != nil {
			return err
		}
		if err = before.captureQQEvidence(); err != nil {
			return err
		}
		if j.qqEvidenceSnapshotKnown {
			if j.qqEvidenceSnapshot != before.qqEvidenceSnapshot {
				return errors.New("QQ Music evidence changed; reload and try again")
			}
		} else if before.QQMusicSearch != nil || before.QQMusicApproval != nil || before.LinkPrior != nil && before.LinkPrior.Review.QQMusicSearch != nil {
			return errors.New("QQ Music evidence was not read; reload and try again")
		}
		if !relevant {
			continue
		}
		// A separate manual DATE decision must survive identity, membership,
		// source and link transitions unless it is explicitly discarded or
		// promoted by its own first approval.
		if d := before.DraftDate; d != nil && !j.discardFirstDate {
			kept := reflect.DeepEqual(d, j.DraftDate)
			moved := j.DraftDate == nil && j.LinkPrior != nil && reflect.DeepEqual(d, j.LinkPrior.Review.DraftDate)
			c, promoted := j.TrackCorrections["DATE"]
			promoted = promoted && j.DraftDate == nil && j.Approved != nil && j.ApprovedSourceHash == d.Correction.SourceHash && j.Source == d.Correction.Source && j.FieldSources["DATE"] == "manual" && reflect.DeepEqual(c, d.Correction) && slices.Equal(j.Approved.Tags["DATE"], c.Values)
			kept = kept || moved || promoted
			if !kept {
				return errors.New("discard the separate manual DATE decision before changing its review")
			}
		}
		if before.LinkPrior != nil && before.LinkPrior.Review.DraftDate != nil {
			d := before.LinkPrior.Review.DraftDate
			kept := j.LinkPrior != nil && reflect.DeepEqual(d, j.LinkPrior.Review.DraftDate)
			kept = kept || j.LinkPrior == nil && reflect.DeepEqual(d, j.DraftDate)
			if !kept {
				return errors.New("linked manual DATE evidence cannot be dropped")
			}
		}
		if !reflect.DeepEqual(before.FirstChineseGenre, j.FirstChineseGenre) && !j.genreConversionTransition {
			return errors.New("genre conversion evidence cannot change outside an authorized transition")
		}
		if before.LinkPrior != nil && before.LinkPrior.Review.FirstChineseGenre != nil {
			prior := before.LinkPrior.Review.FirstChineseGenre
			kept := j.LinkPrior != nil && reflect.DeepEqual(prior, j.LinkPrior.Review.FirstChineseGenre)
			restored := j.LinkPrior == nil && j.genreConversionTransition && reflect.DeepEqual(prior, j.FirstChineseGenre)
			if !kept && !restored {
				return errors.New("linked genre conversion evidence cannot be dropped")
			}
		}
		cancelPublishedGenre := before.LinkPrior != nil && j.LinkPrior == nil && reflect.DeepEqual(j.PublishedChineseGenreHistory, before.LinkPrior.Review.PublishedChineseGenreHistory)
		if before.LinkPrior != nil {
			if j.LinkPrior != nil && !reflect.DeepEqual(before.LinkPrior.Review.PublishedChineseGenreHistory, j.LinkPrior.Review.PublishedChineseGenreHistory) {
				return errors.New("linked published genre evidence cannot be changed")
			}
			if j.LinkPrior == nil && !cancelPublishedGenre {
				return errors.New("linked published genre evidence cannot be dropped")
			}
		}
		if !cancelPublishedGenre {
			if len(j.PublishedChineseGenreHistory) < len(before.PublishedChineseGenreHistory) {
				return errors.New("published genre conversion history cannot be dropped")
			}
			for i, d := range before.PublishedChineseGenreHistory {
				if !reflect.DeepEqual(d, j.PublishedChineseGenreHistory[i]) {
					return errors.New("published genre conversion history cannot be changed")
				}
			}
		}
		cancelTitleHistory := before.LinkPrior != nil && j.LinkPrior == nil && reflect.DeepEqual(j.ChineseTitleHistory, before.LinkPrior.Review.ChineseTitleHistory)
		// Link cancellation restores the incoming review; the target remains a
		// separate job with its own evidence. Other saves must retain both histories.
		cancelImportedTitles := before.LinkPrior != nil && j.LinkPrior == nil && reflect.DeepEqual(j.RetiredImportedTitles, before.LinkPrior.Review.RetiredImportedTitles)
		cancelImportedArtists := before.LinkPrior != nil && j.LinkPrior == nil && reflect.DeepEqual(j.RetiredImportedArtists, before.LinkPrior.Review.RetiredImportedArtists)
		if before.LinkPrior != nil {
			if j.LinkPrior != nil && (!reflect.DeepEqual(before.LinkPrior.Review.RetiredImportedTitles, j.LinkPrior.Review.RetiredImportedTitles) || !reflect.DeepEqual(before.LinkPrior.Review.RetiredImportedArtists, j.LinkPrior.Review.RetiredImportedArtists)) || j.LinkPrior == nil && (!cancelImportedTitles || !cancelImportedArtists) {
				return errors.New("linked imported credit history cannot be dropped")
			}
		}
		if !cancelImportedTitles {
			for _, d := range before.RetiredImportedTitles {
				if !slices.ContainsFunc(j.RetiredImportedTitles, func(v FirstChineseTitle) bool { return reflect.DeepEqual(d, v) }) && !(j.LinkPrior != nil && slices.ContainsFunc(j.LinkPrior.Review.RetiredImportedTitles, func(v FirstChineseTitle) bool { return reflect.DeepEqual(d, v) })) {
					return errors.New("imported title credit history cannot be dropped")
				}
			}
		}
		if !cancelImportedArtists {
			for _, d := range before.RetiredImportedArtists {
				if !slices.ContainsFunc(j.RetiredImportedArtists, func(v FirstChineseArtist) bool { return reflect.DeepEqual(d, v) }) && !(j.LinkPrior != nil && slices.ContainsFunc(j.LinkPrior.Review.RetiredImportedArtists, func(v FirstChineseArtist) bool { return reflect.DeepEqual(d, v) })) {
					return errors.New("imported artist credit history cannot be dropped")
				}
			}
		}
		if !cancelTitleHistory {
			for _, d := range before.ChineseTitleHistory {
				if !slices.ContainsFunc(j.ChineseTitleHistory, func(v ChineseTitleDecision) bool { return reflect.DeepEqual(d, v) }) && !(j.LinkPrior != nil && slices.ContainsFunc(j.LinkPrior.Review.ChineseTitleHistory, func(v ChineseTitleDecision) bool { return reflect.DeepEqual(d, v) })) {
					return errors.New("approved Chinese title history cannot be dropped")
				}
			}
		}
		cancelGenreHistory := before.LinkPrior != nil && j.LinkPrior == nil && reflect.DeepEqual(j.ChineseGenreHistory, before.LinkPrior.Review.ChineseGenreHistory)
		if !cancelGenreHistory {
			for _, d := range before.ChineseGenreHistory {
				if !slices.ContainsFunc(j.ChineseGenreHistory, func(v FirstChineseGenreBridge) bool { return reflect.DeepEqual(d, v) }) && !(j.LinkPrior != nil && slices.ContainsFunc(j.LinkPrior.Review.ChineseGenreHistory, func(v FirstChineseGenreBridge) bool { return reflect.DeepEqual(d, v) })) {
					return errors.New("approved Chinese genre history cannot be dropped")
				}
			}
		}
		if d := before.DraftRecordingGenre; d != nil && !j.discardRecordingGenre {
			kept := reflect.DeepEqual(d, j.DraftRecordingGenre) || j.AcceptedRecordingGenre != nil && reflect.DeepEqual(*d, j.AcceptedRecordingGenre.Decision) || j.LinkPrior != nil && reflect.DeepEqual(d, j.LinkPrior.Review.DraftRecordingGenre)
			if !kept {
				return errors.New("discard the separate recording genre decision before replacing its evidence")
			}
		}
		if r := before.DraftGenreResolution; r != nil && !j.discardRecordingGenre && !j.replaceGenreResolution {
			kept := reflect.DeepEqual(r, j.DraftGenreResolution) || j.AcceptedRecordingGenre != nil && reflect.DeepEqual(*r, j.AcceptedRecordingGenre.Resolution) || j.LinkPrior != nil && reflect.DeepEqual(r, j.LinkPrior.Review.DraftGenreResolution)
			if !kept {
				return errors.New("genre priority consent cannot be silently replaced")
			}
		}
		// Cancellation restores the incoming source's saved review. The target
		// remains a separate job and retains its own accepted evidence.
		cancel := before.LinkPrior != nil && j.LinkPrior == nil && j.AcceptedRecordingGenre == nil && reflect.DeepEqual(j.HistoricalRecordingGenres, before.LinkPrior.Review.HistoricalRecordingGenres) && reflect.DeepEqual(j.DraftRecordingGenre, before.LinkPrior.Review.DraftRecordingGenre)
		if d := before.AcceptedRecordingGenre; d != nil && !cancel {
			kept := reflect.DeepEqual(d, j.AcceptedRecordingGenre) || slices.ContainsFunc(j.HistoricalRecordingGenres, func(v RecordingGenreApproval) bool { return reflect.DeepEqual(*d, v) })
			if !kept {
				return errors.New("approved recording genre evidence cannot be dropped")
			}
		}
		if !cancel {
			for _, d := range before.HistoricalRecordingGenres {
				kept := slices.ContainsFunc(j.HistoricalRecordingGenres, func(v RecordingGenreApproval) bool { return reflect.DeepEqual(d, v) }) || j.LinkPrior != nil && slices.ContainsFunc(j.LinkPrior.Review.HistoricalRecordingGenres, func(v RecordingGenreApproval) bool { return reflect.DeepEqual(d, v) })
				if !kept {
					return errors.New("historical recording genre evidence cannot be dropped")
				}
			}
		}
		if d := before.ITunesGenreReview(); d != nil && !j.discardITunesGenre {
			kept := reflect.DeepEqual(d, j.ITunesGenreReview())
			if j.LinkPrior != nil && j.LinkPrior.Review.RecordingSearch != nil && j.LinkPrior.Review.RecordingSearch.Selected != nil {
				kept = kept || reflect.DeepEqual(d, j.LinkPrior.Review.RecordingSearch.Selected.ITunesGenreReview)
			}
			kept = kept || j.AcceptedITunesEdition != nil && reflect.DeepEqual(d, j.AcceptedITunesEdition.GenreReview)
			if !kept {
				return errors.New("discard the separate iTunes genre decision before replacing its evidence")
			}
		}
		if d := before.ITunesDateReview(); d != nil && !j.discardITunesDate {
			keep := func(v *ITunesDateReview) bool {
				if v == nil || d.Seal != v.Seal || d.reference() != v.reference() {
					return false
				}
				return j.replaceITunesDateResolution || reflect.DeepEqual(d.Resolution, v.Resolution)
			}
			kept := keep(j.ITunesDateReview())
			if j.LinkPrior != nil && j.LinkPrior.Review.RecordingSearch != nil && j.LinkPrior.Review.RecordingSearch.Selected != nil {
				kept = kept || keep(j.LinkPrior.Review.RecordingSearch.Selected.ITunesDateReview)
			}
			if j.AcceptedITunesEdition != nil {
				kept = kept || keep(j.AcceptedITunesEdition.DateReview)
			}
			if !kept {
				return errors.New("discard the separate iTunes date decision before replacing its evidence")
			}
		}
		if d := before.ITunesAlbumReview(); d != nil && !j.discardITunesAlbum {
			kept := sameITunesAlbumConsent(d, j.ITunesAlbumReview())
			if j.LinkPrior != nil && j.LinkPrior.Review.RecordingSearch != nil && j.LinkPrior.Review.RecordingSearch.Selected != nil {
				kept = kept || sameITunesAlbumConsent(d, j.LinkPrior.Review.RecordingSearch.Selected.ITunesAlbumReview)
			}
			if j.AcceptedITunesEdition != nil {
				kept = kept || sameITunesAlbumConsent(d, j.AcceptedITunesEdition.AlbumReview)
			}
			if !kept {
				return errors.New("discard the separate iTunes album decision before replacing its evidence")
			}
		}
		if d := before.ITunesAlbumArtistReview(); d != nil && !j.discardITunesAlbumArtist {
			kept := sameITunesAlbumArtistConsent(d, j.ITunesAlbumArtistReview())
			if j.LinkPrior != nil && j.LinkPrior.Review.RecordingSearch != nil && j.LinkPrior.Review.RecordingSearch.Selected != nil {
				kept = kept || sameITunesAlbumArtistConsent(d, j.LinkPrior.Review.RecordingSearch.Selected.ITunesAlbumArtistReview)
			}
			if j.AcceptedITunesEdition != nil {
				kept = kept || sameITunesAlbumArtistConsent(d, j.AcceptedITunesEdition.AlbumArtistReview)
			}
			if !kept {
				return errors.New("discard the separate iTunes album artist decision before replacing its evidence")
			}
		}
		if d := before.ITunesEditionDraft(); d != nil && !j.discardITunesEdition {
			kept := reflect.DeepEqual(d, j.ITunesEditionDraft())
			if j.LinkPrior != nil && j.LinkPrior.Review.RecordingSearch != nil && j.LinkPrior.Review.RecordingSearch.Selected != nil {
				kept = kept || reflect.DeepEqual(d, j.LinkPrior.Review.RecordingSearch.Selected.ITunesEditionDraft)
			}
			kept = kept || j.AcceptedITunesEdition != nil && d.Binding == j.AcceptedITunesEdition.Binding && d.Reference == j.AcceptedITunesEdition.Reference && d.Note == j.AcceptedITunesEdition.Note && d.ConsentAt.Equal(j.AcceptedITunesEdition.ConsentAt)
			if !kept {
				return errors.New("discard the separate iTunes eligibility decision before replacing its review")
			}
		}
		if !validJSONUnicode([]byte(raw.String)) {
			return fmt.Errorf("%w: invalid Unicode in saved job", ErrEditionUnsupported)
		}
		if err = checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(Job{}), 0); err != nil {
			return err
		}
		if err = checkCorrectionWire([]byte(raw.String)); err != nil {
			return err
		}
		if err = checkEligibilityMarkerValues([]byte(raw.String)); err != nil {
			return err
		}
		dec := json.NewDecoder(strings.NewReader(raw.String))
		dec.DisallowUnknownFields()
		if err = dec.Decode(new(Job)); err != nil {
			return fmt.Errorf("%w: %v", ErrEditionUnsupported, err)
		}
		if hasRecordingGenreEvidence(*j) {
			if err = checkRecordingObservationSize(*j); err != nil {
				return err
			}
			candidate, e := json.Marshal(jobForSave(*j))
			if e != nil {
				return e
			}
			if err = checkInspectionJobWire(candidate); err != nil {
				return err
			}
		}
		if err = checkEditionSaveSize(*j); err != nil {
			return err
		}
		// Capture the stored note only after all raw-evidence checks pass.
		// The surrounding save transaction holds the SQLite writer lock.
		if captureCorrection != nil && before.Correction != nil && !reflect.DeepEqual(before.Correction, j.Correction) {
			if err = captureCorrection(before); err != nil {
				return err
			}
		}
	}
	return nil
}

// Native field-only updates preserve unknown evidence. Refuse an oversized
// result when the saved record contains edition, search or recording evidence.
func checkNativeEditionSize(tx *sql.Tx, id int64, raw string) error {
	if len(raw) <= MaxInitialRecordBytes {
		return nil
	}
	relevant, err := storedEditionMarker(tx, id)
	if err != nil {
		return err
	}
	if relevant {
		return ErrEditionRecipientCapacity
	}
	search, err := storedSearchVariantMarker(tx, id)
	if err != nil {
		return err
	}
	if search {
		return errSearchVariantCapacity
	}
	plan, err := storedCollectionPlanMarker(tx, id)
	if err != nil {
		return err
	}
	if plan {
		return ErrEditionRecipientCapacity
	}
	return nil
}

func checkEditionSaveSize(j Job) error {
	j = jobForSave(j)
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if len(b) > MaxInitialRecordBytes {
		return ErrEditionRecipientCapacity
	}
	// An active job must also fit the exact restart transition. Its pending
	// journal, when present, stays in that recovery record.
	if j.State == "active" {
		j.State = "queued"
		j.Message = "Recovered after interruption; saved approval is unchanged."
		b, err = json.Marshal(jobForSave(j))
		if err != nil {
			return err
		}
		if len(b) > MaxInitialRecordBytes {
			return ErrEditionRecipientCapacity
		}
	}
	return nil
}
