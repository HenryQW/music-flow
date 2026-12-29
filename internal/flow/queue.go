package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"time"
)

func decodeJob(id int64, raw string) (Job, error) {
	var j Job
	if e := unmarshalJob([]byte(raw), &j); e != nil {
		return j, e
	}
	if j.ID != id {
		return j, fmt.Errorf("stored job identifier %d does not match row key %d", j.ID, id)
	}
	return j, nil
}

func incompatiblePublishedGenreType(err error) bool {
	var typeErr *json.UnmarshalTypeError
	if !errors.As(err, &typeErr) {
		return false
	}
	fields := strings.Split(typeErr.Field, ".")
	root := fields[0]
	return strings.EqualFold(root, "PublishedChineseGenrePreview") || strings.EqualFold(root, "PublishedChineseGenreRequest") || strings.EqualFold(root, "PublishedChineseGenreHistory") ||
		len(fields) >= 3 && strings.EqualFold(root, "LinkPrior") && strings.EqualFold(fields[1], "Review") && strings.EqualFold(fields[2], "PublishedChineseGenreHistory")
}

func incompatibleProtectedType(err error) bool {
	if incompatiblePublishedGenreType(err) || errors.Is(err, ErrEditionUnsupported) || errors.Is(err, errAmbiguousClassical) {
		return true
	}
	var artworkErr *coverArtEvidenceError
	var lyricsErr *lrclibEvidenceError
	var genreErr *firstGenreEvidenceError
	var dateErr *firstDateEvidenceError
	var correctionErr *trackCorrectionEvidenceError
	var collectionErr *collectionWireDecodeError
	var mediumErr *mediumFormatEvidenceError
	var releaseLinksErr *releaseLinksEvidenceError
	var inspectionErr *releaseInspectionEvidenceError
	if errors.As(err, &artworkErr) || errors.As(err, &lyricsErr) || errors.As(err, &genreErr) || errors.As(err, &dateErr) || errors.As(err, &correctionErr) || errors.As(err, &collectionErr) || errors.As(err, &mediumErr) || errors.As(err, &releaseLinksErr) || errors.As(err, &inspectionErr) {
		return true
	}
	var typeErr *json.UnmarshalTypeError
	if !errors.As(err, &typeErr) {
		return false
	}
	root, _, _ := strings.Cut(typeErr.Field, ".")
	if strings.EqualFold(root, "AcceptedITunesEdition") || strings.EqualFold(root, "HistoricalITunesEditions") || strings.EqualFold(root, "CollectionObservation") || strings.EqualFold(root, "DateCorrectionHistory") || strings.EqualFold(root, "AcceptedReleaseDate") || strings.EqualFold(root, "HistoricalReleaseDates") || chineseAlbumArtistField(root) || strings.EqualFold(root, "AcceptedEditionReuse") || strings.EqualFold(root, "RetiredEditionReuse") || strings.EqualFold(root, "RecordingSearch") || strings.EqualFold(root, "LRCLIBSearch") || strings.EqualFold(root, "QQMusicSearch") || strings.EqualFold(root, "AcceptedRecordingIdentity") || strings.EqualFold(root, "AcceptedRecordingRelationships") || strings.EqualFold(root, "AcceptedAlbumTitle") || strings.EqualFold(root, "AcceptedAlbumArtist") {
		return true
	}
	fields := strings.Split(typeErr.Field, ".")
	if len(fields) >= 3 && strings.EqualFold(fields[0], "LinkPrior") && strings.EqualFold(fields[1], "Review") && (strings.EqualFold(fields[2], "HistoricalITunesEditions") || strings.EqualFold(fields[2], "DateCorrectionHistory") || strings.EqualFold(fields[2], "DateCorrection") || strings.EqualFold(fields[2], "RecordingSearch") || strings.EqualFold(fields[2], "LRCLIBSearch") || strings.EqualFold(fields[2], "QQMusicSearch") || strings.EqualFold(fields[2], "HistoricalReleaseDates") || chineseAlbumArtistField(fields[2])) {
		return true
	}
	for i, field := range fields {
		if strings.EqualFold(field, "SearchVariant") || strings.EqualFold(field, "SearchVariantPreview") || strings.EqualFold(field, "SearchVariantRequest") || strings.EqualFold(field, "SearchAttempt") {
			return true
		}
		if i > 0 && strings.EqualFold(fields[i-1], "Lookup") && strings.EqualFold(field, "Variant") {
			return true
		}
	}
	return false
}

func independentSavedEvidenceMarker(tx *sql.Tx, id int64) (bool, error) {
	found, err := storedSearchVariantMarkerExceptPublishedGenre(tx, id, true)
	if err != nil || found {
		return found, err
	}
	return storedEditionMarkerExceptPublishedGenre(tx, id, true)
}

func checkHeldGenreIdentity(id int64, raw string) error {
	if err := rejectRepeatedLayoutFields([]byte(raw), "ID"); err != nil {
		return errors.New("held genre evidence has an ambiguous job identifier")
	}
	var identity struct{ ID int64 }
	if err := json.Unmarshal([]byte(raw), &identity); err != nil {
		return err
	}
	if identity.ID != id {
		return fmt.Errorf("stored job identifier %d does not match row key %d", identity.ID, id)
	}
	return nil
}

// A saved legacy Lookup.At can be held independently of valid genre evidence.
// Ignore only that exact timestamp in a bounded diagnostic, never in saved data.
func checkIndependentLookupRemainder(raw string, cause error) error {
	var evidence struct{ Lookup json.RawMessage }
	if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
		return err
	}
	var fields struct{ At, Variant json.RawMessage }
	if err := json.Unmarshal(evidence.Lookup, &fields); err != nil {
		return cause
	}
	variant := bytes.TrimSpace(fields.Variant)
	if len(variant) == 0 || bytes.Equal(variant, []byte("null")) {
		return cause
	}
	var at time.Time
	var timeErr *time.ParseError
	if err := json.Unmarshal(fields.At, &at); !errors.As(err, &timeErr) {
		return cause
	}
	if err := checkEligibilityMarkerValues([]byte(raw)); err != nil {
		return err
	}
	strict := func(data []byte, value any) error {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		return decoder.Decode(value)
	}
	var remainingLookup Lookup
	lookup := struct {
		*Lookup
		At json.RawMessage `json:"At"`
	}{Lookup: &remainingLookup}
	if err := strict(evidence.Lookup, &lookup); err != nil {
		return err
	}
	var remaining Job
	job := struct {
		*Job
		Lookup json.RawMessage `json:"Lookup"`
	}{Job: &remaining}
	return strict([]byte(raw), &job)
}

// queuedJob keeps what selection needs, so that waiting work is not decoded again.
type queuedJob struct {
	due       time.Time
	journal   bool // an interrupted publication to finish
	publishes bool // processing would start a new publication
}

func queueEntry(j Job) queuedJob {
	return queuedJob{due: queueDeadline(j), journal: j.Pending != nil, publishes: j.Pending == nil && j.requireSourceApproval() == nil}
}

func queueDeadline(j Job) time.Time {
	if j.Retry != nil {
		return j.Retry.Due
	}
	return time.Time{}
}

// checkProfileHoldSafety establishes row identity and journal safety before
// a damaged profile is isolated without blocking independently safe work.
func checkProfileHoldSafety(tx *sql.Tx, id int64, raw string, j Job) error {
	if !validJSONUnicode([]byte(raw)) || rejectRepeatedLayoutFields([]byte(raw), "ID", "Source") != nil {
		return errors.New("cannot safely identify job with damaged saved output profile")
	}
	var source string
	if err := tx.QueryRow("SELECT source FROM jobs WHERE id=?", id).Scan(&source); err != nil {
		return err
	}
	if j.Source != source {
		return errors.New("saved job source does not match its row key")
	}
	return guardDuplicateJournal(tx, &j)
}

// checkProfileDiagnosticKeys rejects unsafe names at any depth. Duplicate
// fields and nesting are checked before decoding this diagnostic value.
func checkProfileDiagnosticKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	var visit func(any) error
	visit = func(value any) error {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if strings.ContainsRune(key, 0) {
					return errUnsafeJSONKey
				}
				if err := visit(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range value {
				if err := visit(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return visit(value)
}

// diagnoseNonIntegerProfile validates the whole record with only its
// unrepresentable profile masked in memory. The diagnostic is never saved.
func diagnoseNonIntegerProfile(id int64, raw string, cause error) (Job, error) {
	if id <= 0 {
		return Job{}, errors.New("cannot safely identify job with damaged saved output profile")
	}
	if len(raw) > MaxInitialRecordBytes || !json.Valid([]byte(raw)) || !validJSONUnicode([]byte(raw)) {
		return Job{}, cause
	}
	var typeErr *json.UnmarshalTypeError
	var typed Job
	if err := json.Unmarshal([]byte(raw), &typed); !errors.As(err, &typeErr) || !strings.EqualFold(typeErr.Field, "Profile") {
		return Job{}, cause
	}
	if err := checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0); err != nil {
		return Job{}, err
	}
	if err := checkProfileDiagnosticKeys([]byte(raw)); err != nil {
		return Job{}, err
	}
	masked, changed, err := maskInvalidImportedDecisions([]byte(raw), [][]string{{"Profile"}}, func(value []byte) bool {
		var profile int
		return json.Unmarshal(value, &profile) != nil
	})
	if err != nil {
		return Job{}, err
	}
	if !changed {
		return Job{}, cause
	}
	j, err := decodeJob(id, string(masked))
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

// readHeldJobState accepts only an unambiguous, supported saved state.
func readHeldJobState(raw []byte) (string, error) {
	bad := errors.New("cannot safely read held job state")
	if !validJSONUnicode(raw) || rejectRepeatedLayoutFields(raw, "State") != nil {
		return "", bad
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", bad
	}
	for key := range fields {
		if strings.EqualFold(key, "State") && key != "State" {
			return "", bad
		}
	}
	var state string
	if value, ok := fields["State"]; !ok || json.Unmarshal(value, &state) != nil {
		return "", bad
	}
	switch state {
	case "queued", "active", "review", "held", "published", "failed", "skipped", "replaced":
		return state, nil
	default:
		return "", bad
	}
}

// readHeldProfileDiagnostic is only for read-only independence checks. It
// validates the original row and its membership and journal before decoding a
// diagnostic Job. The diagnostic must never be saved.
func readHeldProfileDiagnostic(id int64, source, raw string, hold, cause sql.NullString, original error) (Job, error) {
	if !hold.Valid || !cause.Valid || checkHoldHash(hold.String) != nil || checkHoldCause(cause.String) != nil || hold.String != editionBodyDigest(raw) || id <= 0 || len(raw) > MaxInitialRecordBytes || !json.Valid([]byte(raw)) || !validJSONUnicode([]byte(raw)) {
		return Job{}, original
	}
	if err := checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0); err != nil {
		return Job{}, err
	}
	if err := checkProfileDiagnosticKeys([]byte(raw)); err != nil {
		return Job{}, err
	}
	var identity struct {
		ID     int64
		Source string
	}
	if err := json.Unmarshal([]byte(raw), &identity); err != nil || identity.ID != id || source == "" || identity.Source != source {
		return Job{}, errors.New("held job identifier or source does not match its row")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return Job{}, err
	}
	if _, err := readHeldJobState([]byte(raw)); err != nil {
		return Job{}, err
	}
	for key, value := range fields {
		switch {
		case strings.EqualFold(key, "Release"):
			var membership Membership
			if checkEditionRawEvidence(value, reflect.TypeOf(Membership{}), 0) != nil || readSavedMediumFormat(value, []string{"ID", "Note", "At"}, "", &membership) != nil || membership.ID < 1 || strings.TrimSpace(membership.Note) == "" || membership.At.IsZero() {
				return Job{}, errors.New("cannot safely read held release membership")
			}
		case strings.EqualFold(key, "Pending"):
			if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				if _, err := journalDirectory(string(value)); err != nil {
					return Job{}, fmt.Errorf("cannot safely read held journal: %w", err)
				}
			}
		}
	}
	return diagnoseNonIntegerProfile(id, raw, original)
}

// readQueue takes the writer lock before reading. A later read-to-write
// upgrade can fail with a stale snapshot despite the database busy timeout.
// Decode complete records, including nonqueued jobs; SQL field extraction
// does not have Go's duplicate-key and case-insensitive decoding rules.
func readQueue(tx *sql.Tx, query string, queued map[int64]queuedJob) error {
	if _, e := tx.Exec("DELETE FROM job_changes WHERE 0"); e != nil {
		return e
	}
	rows, e := tx.Query(query)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw, hold sql.NullString
		if e = rows.Scan(&id, &raw, &hold); e != nil {
			return e
		}
		delete(queued, id)
		if !raw.Valid { // Deleted row, including the old key of a key change.
			continue
		}
		if hold.Valid && hold.String != editionBodyDigest(raw.String) {
			continue // Jobs shows the changed hold; both records stay as they are.
		}
		_, journalErr := checkRawPendingJournal(tx, id, raw.String)
		if journalErr != nil {
			if !errors.Is(journalErr, errUnsupportedPendingJournal) {
				return journalErr
			}
			if !hold.Valid {
				// The diagnostic masks Pending in memory. Save only the hold,
				// never an event derived from that projected job.
				if _, err := saveEditionCapacityHold(tx, id, raw.String, journalErr); err != nil {
					return err
				}
			}
			continue
		}
		if hold.Valid {
			if hold.String == editionBodyDigest(raw.String) {
				// A profile hold must not hide an unrelated decoding or identity error.
				if len(raw.String) <= MaxInitialRecordBytes && checkSavedProfileRecord([]byte(raw.String), "saved job") != nil {
					j, err := decodeJob(id, raw.String)
					if err != nil {
						// The diagnostic checks identity, journal and all other fields.
						// It must not turn an unrelated failure into a safe hold.
						j, err = diagnoseNonIntegerProfile(id, raw.String, err)
						if err != nil {
							return err
						}
						if err = checkProfileHoldSafety(tx, id, raw.String, j); err != nil {
							return err
						}
						continue
					}
					if err = checkProfileHoldSafety(tx, id, raw.String, j); err != nil {
						return err
					}
				}
				// Recheck old holds whose imported genre bridge could have hidden
				// invalid identity, journal or unrelated fields during decoding.
				if len(raw.String) <= MaxInitialRecordBytes {
					_, changed, err := maskInvalidImportedGenreBridges([]byte(raw.String))
					if err != nil {
						return err
					}
					if changed {
						j, err := decodeJob(id, raw.String)
						var inspection *releaseInspectionEvidenceError
						if err == nil {
							return errors.New("invalid imported genre evidence unexpectedly decoded")
						}
						if !errors.As(err, &inspection) {
							return err
						}
						if j.ID != id {
							return fmt.Errorf("stored job identifier %d does not match row key %d", j.ID, id)
						}
					}
				}
				// Older holds may have been created before genre evidence and
				// unrelated decode errors were checked together.
				genreDecode, err := checkQueuePublishedGenreDecode(tx, id, raw.String)
				if err != nil {
					return err
				}
				if genreDecode {
					if err := checkHeldGenreIdentity(id, raw.String); err != nil {
						return err
					}
				}
				if len(raw.String) <= MaxInitialRecordBytes && !genreDecode && validJSONUnicode([]byte(raw.String)) {
					_, heldErr := decodeJob(id, raw.String)
					if heldErr != nil {
						found, _ := checkPublishedGenreWire([]byte(raw.String))
						if found {
							if err := checkHeldGenreIdentity(id, raw.String); err != nil {
								return err
							}
							var timeErr *time.ParseError
							var importedErr *importedAlbumArtistWireError
							if errors.As(heldErr, &importedErr) {
								// Only the imported credit may be masked. The diagnostic
								// independently checks genre, identity and other evidence.
								if err := checkImportedHeldRemainder(id, raw.String); err != nil {
									return err
								}
							} else if errors.As(heldErr, &timeErr) {
								independent, err := independentSavedEvidenceMarker(tx, id)
								if err != nil {
									return err
								}
								if !independent {
									return heldErr
								}
								if err := checkIndependentLookupRemainder(raw.String, heldErr); err != nil {
									return err
								}
							} else {
								// A protected error can precede another unrelated error.
								// Do not accept the hold without isolating that error.
								return heldErr
							}
						}
					}
				}
				continue
			}
		}
		j, e := decodeJob(id, raw.String)
		if e != nil {
			// A bad profile must not conceal another decoding failure behind a hold.
			if checkSavedProfileRecord([]byte(raw.String), "saved job") != nil {
				j, diagnosticErr := diagnoseNonIntegerProfile(id, raw.String, e)
				if diagnosticErr != nil {
					return diagnosticErr
				}
				if err := checkProfileHoldSafety(tx, id, raw.String, j); err != nil {
					return err
				}
				// History requires an integer profile. Do not invent one for this
				// hold; the hash-bound hold itself records the reason.
				if _, err := saveEditionCapacityHold(tx, id, raw.String, checkSavedProfileRecord([]byte(raw.String), j.Source)); err != nil {
					return err
				}
				continue
			}
			protected := incompatibleProtectedType(e)
			var timeErr *time.ParseError
			var correctionErr *trackCorrectionEvidenceError
			genreDecode := false
			if incompatiblePublishedGenreType(e) || errors.As(e, &timeErr) || errors.As(e, &correctionErr) {
				var diagnosticErr error
				genreDecode, diagnosticErr = checkQueuePublishedGenreDecode(tx, id, raw.String)
				if diagnosticErr != nil {
					return diagnosticErr
				}
				if genreDecode {
					protected = true
				} else if errors.As(e, &timeErr) && len(raw.String) <= MaxInitialRecordBytes && validJSONUnicode([]byte(raw.String)) {
					found, _ := checkPublishedGenreWire([]byte(raw.String))
					if found {
						independent, err := independentSavedEvidenceMarker(tx, id)
						if err != nil {
							return err
						}
						if !independent {
							return e
						}
						if err := checkHeldGenreIdentity(id, raw.String); err != nil {
							return err
						}
						if err := checkIndependentLookupRemainder(raw.String, e); err != nil {
							return err
						}
					}
				}
			}
			if !protected && errors.As(e, &timeErr) {
				var markerErr error
				protected, markerErr = storedSearchVariantMarker(tx, id)
				if markerErr != nil {
					return markerErr
				}
				if !protected && errors.As(e, &timeErr) {
					protected, markerErr = storedEditionMarker(tx, id)
					if markerErr != nil {
						return markerErr
					}
				}
			}
			if !protected {
				return e
			}
			// A preceding type error can hide a later invalid or duplicate ID.
			// Decode the row identifier independently before accepting the hold.
			var identity struct{ ID int64 }
			if identityErr := json.Unmarshal([]byte(raw.String), &identity); identityErr != nil {
				return identityErr
			}
			if identity.ID != id || !genreDecode && j.ID != id {
				return fmt.Errorf("stored job identifier %d does not match row key %d", identity.ID, id)
			}
			reason := fmt.Errorf("cannot decode saved edition, search or recording evidence, or another field in the same job; actions that need all saved jobs may also be unavailable: %w", e)
			if e = holdEditionCapacity(tx, Job{ID: id}, raw.String, reason); e != nil {
				return e
			}
			continue
		}
		if profileErr := checkSavedProfile([]byte(raw.String), j); profileErr != nil {
			// Isolate only an unambiguous row with a fully decoded remainder.
			if err := checkProfileHoldSafety(tx, id, raw.String, j); err != nil {
				return err
			}
			if err := holdEditionCapacity(tx, j, raw.String, profileErr); err != nil {
				return err
			}
			continue
		}
		if err := guardDuplicateJournal(tx, &j); err != nil {
			if !errors.Is(err, errAmbiguousJournal) && !errors.Is(err, errAmbiguousClassical) && !errors.Is(err, errUnsafeJSONKey) {
				return err
			}
			if err = holdEditionCapacity(tx, j, raw.String, editionHoldReason(err, nil)); err != nil {
				return err
			}
			continue
		}
		if j.State == "queued" {
			queued[id] = queueEntry(j)
		}
	}
	return rows.Err()
}

// initializeQueue validates all rows, including rows from before trigger
// installation. Recovery saves leave new marks for the first worker poll.
func (s *Store) initializeQueue() error {
	queued := make(map[int64]queuedJob)
	e := s.update(func(tx *sql.Tx) error {
		if e := readQueue(tx, "SELECT j.id, j.body, h.body_hash FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id ORDER BY j.id DESC", queued); e != nil {
			return e
		}
		_, e := tx.Exec("DELETE FROM job_changes")
		return e
	})
	if e == nil {
		s.queued = queued
	}
	return e
}

// retryJournalOwner grants queue priority only to one unambiguous, saved
// automatic retry. The normal publication guards remain authoritative.
func (s *Store) retryJournalOwner(tx *sql.Tx) (int64, time.Time, bool, error) {
	err := s.checkOtherPublicationsIn(tx, 0)
	var block publicationJournalBlock
	if err == nil {
		return 0, time.Time{}, false, nil
	}
	if !errors.As(err, &block) {
		var conflict publicationGuardConflict
		if errors.As(err, &conflict) {
			return 0, time.Time{}, false, nil
		}
		return 0, time.Time{}, false, err
	}
	var raw, source string
	if err = tx.QueryRow(publicationWaitRecord, block.id, MaxInitialRecordBytes).Scan(&raw, &source); errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	} else if err != nil {
		return 0, time.Time{}, false, err
	}
	if !validJSONUnicode([]byte(raw)) ||
		checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0) != nil ||
		checkProfileDiagnosticKeys([]byte(raw)) != nil {
		return 0, time.Time{}, false, nil
	}
	j, err := decodeJob(block.id, raw)
	if err != nil || source == "" || j.Source != source || j.Pending == nil || j.Retry == nil ||
		j.Retry.Count < 1 || j.Retry.Count > len(publicationRetryWaits) || j.Retry.Due.IsZero() || j.Retry.Cause == "" ||
		j.Retry.Due.After(time.Now().Add(publicationRetryWaits[len(publicationRetryWaits)-1])) ||
		(j.State != "queued" && j.State != "active") || checkSavedProfile([]byte(raw), j) != nil || j.requireSourceApproval() != nil {
		return 0, time.Time{}, false, nil
	}
	if diagnostic, err := checkRawPendingJournal(tx, j.ID, raw); err != nil {
		var read rawJournalReadError
		if errors.As(err, &read) {
			return 0, time.Time{}, false, err
		}
		return 0, time.Time{}, false, nil
	} else if diagnostic.ID != 0 {
		return 0, time.Time{}, false, nil
	}
	// An active retry is authoritative only while this store owns its exact
	// reserved bytes. A stale active row follows the existing recovery path.
	if j.State == "active" {
		p, ok := s.processing[j.ID]
		if !ok || p.attempt != j.Attempt || p.publication == nil || p.publication.journalBody != raw {
			return 0, time.Time{}, false, nil
		}
	}
	if admitJournal(j.Owned, *j.Pending) != nil {
		return 0, time.Time{}, false, nil
	}
	if err = s.checkOtherPublicationsIn(tx, j.ID); err != nil {
		var conflict publicationGuardConflict
		if errors.As(err, &conflict) {
			return 0, time.Time{}, false, nil
		}
		return 0, time.Time{}, false, err
	}
	return j.ID, j.Retry.Due, true, nil
}

// publicationConflict returns the saved evidence that prevents a new
// publication, except the journal of a publication that is running now.
func (s *Store) publicationConflict(q publicationQuery) (*publicationGuardConflict, error) {
	err := s.checkOtherPublicationsIn(q, 0)
	var block publicationJournalBlock
	if errors.As(err, &block) {
		if p := s.processing[block.id].publication; p != nil && p.journalBody != "" {
			err = s.checkOtherPublicationsIn(q, block.id)
		}
	}
	var conflict publicationGuardConflict
	if errors.As(err, &conflict) {
		return &conflict, nil
	}
	return nil, err
}

// PublicationBlock names the job whose saved evidence keeps approved work queued.
type PublicationBlock struct {
	JobID  int64
	Reason string
}

func (s *Store) PublicationBlock() (*PublicationBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conflict, err := s.publicationConflict(s.db)
	if conflict == nil {
		return nil, err
	}
	return &PublicationBlock{JobID: conflict.id, Reason: conflict.Error()}, nil
}

func (j *Job) prepareReservation() {
	if j.requireSourceApproval() == nil {
		j.Attempt++
		j.State = "active"
		j.Message = "Preparing and validating a private listening copy."
	}
}

// reserveJob runs under Store.mu. Jobs remain authoritative; the projection
// contains only queued keys and deadlines. All marked rows must validate
// before selection, acknowledgement or reservation. No tentative projection
// becomes visible until the reservation and History commit together.
func (s *Store) reserveJob() (*Job, error) {
	queued := maps.Clone(s.queued)
	var job *Job
	var held bool
	e := s.update(func(tx *sql.Tx) error {
		if e := readQueue(tx, `SELECT c.id, j.body, h.body_hash FROM job_changes c
			LEFT JOIN jobs j ON j.id=c.id LEFT JOIN edition_capacity_holds h ON h.job=c.id ORDER BY c.id DESC`, queued); e != nil {
			return e
		}
		// Take the cutoff after validation. The smallest due row key wins,
		// not the earliest deadline; keep exact time.Time comparisons.
		now := time.Now()
		var owner int64
		var due time.Time
		var deferQueue, ready bool
		var conflict *publicationGuardConflict
		for id, waiting := range queued {
			if _, busy := s.processing[id]; !busy && !now.Before(waiting.due) {
				ready = true
				break
			}
		}
		if ready {
			var err error
			owner, due, deferQueue, err = s.retryJournalOwner(tx)
			if err != nil {
				return err
			}
			if conflict, err = s.publicationConflict(tx); err != nil {
				return err
			}
		}
		for {
			var id int64
			found := false
			if deferQueue {
				if _, queuedOwner := queued[owner]; queuedOwner && !now.Before(due) {
					_, busy := s.processing[owner]
					id, found = owner, !busy
				}
			} else {
				// Jobs with a journal go first. New publications stay queued while
				// publicationConflict reports evidence; other work continues.
				for key, waiting := range queued {
					if _, busy := s.processing[key]; busy || now.Before(waiting.due) || waiting.publishes && conflict != nil {
						continue
					}
					first := queued[id]
					if !found || waiting.journal && !first.journal || waiting.journal == first.journal && key < id {
						id, found = key, true
					}
				}
			}
			if !found {
				break
			}
			var raw string
			if e := tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); e != nil {
				return e
			}
			j, e := decodeJob(id, raw)
			if e != nil {
				return e
			}
			if e = checkSavedProfile([]byte(raw), j); e != nil {
				return e
			}
			original := j
			if j.State != "queued" || now.Before(queueDeadline(j)) {
				return errors.New("stored job is no longer eligible for its queued reservation")
			}
			j.prepareReservation()
			job = &j
			job.reservedFrom = raw
			if e = saveJobs(tx, job); e != nil {
				if !requiresEditionHold(e) {
					return e
				}
				failure := editionHoldReason(e, nil)
				if e = holdEditionCapacity(tx, original, raw, failure); e != nil {
					return e
				}
				held = true
				delete(queued, id)
				job = nil
				continue
			}
			if j.State == "active" {
				if e = tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&job.observedBody); e != nil {
					return e
				}
			}
			delete(queued, id)
			if j.State == "queued" {
				queued[id] = queueEntry(j)
			}
			break
		}
		// The writer lock excludes other writes. Include our own reservation
		// in the projection before acknowledging its new trigger mark. A
		// row-wise delete avoids rewriting an empty table on idle polls.
		_, e := tx.Exec("DELETE FROM job_changes WHERE id IS NOT NULL")
		return e
	})
	if e == nil {
		s.queued = queued
		if held {
			s.jobsGeneration++
		}
	}
	return job, e
}
