package flow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"sort"
	"strings"
	"time"
	"unicode"
)

const LidarrHintLimit = 1000
const lidarrHintBodyLimit = 64 << 10

// Saved report reads check the stored size before reading the value, so an
// oversized row is never loaded whole. A value within the limit is returned as
// text. A larger value becomes limit+1 zero bytes, which every reader refuses
// as oversized or mismatched. NULL stays NULL.
const (
	lidarrPathRead = "CASE WHEN octet_length(path)<=8192 THEN CAST(path AS TEXT) WHEN path IS NOT NULL THEN CAST(zeroblob(8193) AS TEXT) END"
	lidarrBodyRead = "CASE WHEN octet_length(body)<=65536 THEN CAST(body AS TEXT) WHEN body IS NOT NULL THEN CAST(zeroblob(65537) AS TEXT) END"
)

const maxSourceChangeRetries = 3
const maxMissingSourceRetries = 3

// LidarrHint is the latest report for one reported path, not an event identity.
// Every delivery requests another observation, even with identical evidence.
type LidarrHint struct {
	Invalid                        bool  `json:"-"`
	ID                             int64 `json:"-"`
	Revision                       int
	ManualRevision                 int    `json:",omitempty"`
	SourceChangeFailures           int    `json:",omitempty"`
	SourceChangeProblem            string `json:",omitempty"`
	MissingRetries                 int    `json:",omitempty"`
	MissingRetryDue                time.Time
	MissingExhausted               bool   `json:",omitempty"`
	InspectionFailure              string `json:",omitempty"`
	PriorUnsupportedProblem        string `json:",omitempty"`
	ReportedPath, Prefix, Relative string
	FileID, AlbumID                int64
	Album, ReleaseGroup            string
	Upgrade                        bool
	State, Problem                 string
	Received, Attempted, Observed  time.Time
	SourceHash                     string
}

func (h LidarrHint) legacyWAVRetry() bool {
	if h.State != "unsupported" || lidarrPath(h.ReportedPath) != nil || lidarrPath(h.Prefix) != nil {
		return false
	}
	relative, mapped := strings.CutPrefix(h.ReportedPath, h.Prefix+"/")
	return mapped && relative != "" && h.Relative == relative && path.Clean(relative) == relative &&
		strings.EqualFold(path.Ext(relative), ".wav") && h.InspectionFailure == "" &&
		!strings.Contains(h.Problem, "remove private scan copy:") && !strings.Contains(h.Problem, "remove private scan directory:") &&
		!h.MissingExhausted && h.SourceChangeFailures <= maxSourceChangeRetries &&
		(h.PriorUnsupportedProblem == "" || h.PriorUnsupportedProblem == h.Problem)
}

func (h LidarrHint) CanRetry() bool {
	return h.State == "error" || h.State == "deferred" || h.State == "observed" || h.legacyWAVRetry()
}

type LidarrReceipt struct {
	Event string
	At    time.Time
	Files int
}
type LidarrStatus struct {
	Receipt        LidarrReceipt
	ReceiptProblem string
	Hints          []LidarrHint
	Counts         map[string]int
}

func readLidarrHint(row *sql.Row) (LidarrHint, error) {
	var h LidarrHint
	var raw, rowPath string
	e := row.Scan(&h.ID, &rowPath, &raw)
	if e == nil {
		e = decodeLidarrHint(raw, &h)
	}
	if e == nil && rowPath != h.ReportedPath {
		e = errors.New("saved Lidarr report does not match its row path")
	}
	return h, e
}

// foldHintField uses the same Unicode simple folding as encoding/json.
func foldHintField(name string) string {
	var out strings.Builder
	for _, r := range name {
		least := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < least {
				least = next
			}
		}
		out.WriteRune(least)
	}
	return out.String()
}

// savedHintFields preserves unknown fields and refuses ambiguous duplicate keys.
func savedHintFields(raw string) (map[string]json.RawMessage, error) {
	if !validJSONUnicode([]byte(raw)) {
		return nil, errors.New("saved Lidarr report contains invalid Unicode")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errors.New("invalid saved Lidarr report")
	}
	fields := make(map[string]json.RawMessage)
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("invalid saved Lidarr report field")
		}
		identity := key
		if folded := foldHintField(key); knownLidarrHintFields[folded] {
			identity = folded
		}
		if seen[identity] {
			return nil, errors.New("ambiguous saved Lidarr report field")
		}
		seen[identity] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if !json.Valid([]byte(raw)) {
		return nil, errors.New("invalid saved Lidarr report")
	}
	return fields, nil
}

var knownLidarrHintFields = func() map[string]bool {
	fields := make(map[string]bool)
	t := reflect.TypeOf(LidarrHint{})
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.Tag.Get("json") != "-" {
			fields[foldHintField(field.Name)] = true
		}
	}
	return fields
}()

func decodeLidarrHint(raw string, h *LidarrHint) error {
	if len(raw) > lidarrHintBodyLimit {
		return errors.New("saved Lidarr report exceeds the size limit")
	}
	if _, err := savedHintFields(raw); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(raw), h); err != nil {
		return err
	}
	if h.Revision < 1 || h.ReportedPath == "" {
		return errors.New("saved Lidarr report is missing required fields")
	}
	if lidarrPath(h.ReportedPath) != nil || lidarrPath(h.Prefix) != nil {
		return errors.New("saved Lidarr report has an invalid path or prefix")
	}
	relative, mapped := strings.CutPrefix(h.ReportedPath, h.Prefix+"/")
	if mapped && (h.Relative != relative || relative == "" || path.Clean(relative) != relative) || !mapped && (h.Relative != "" || h.State != "unmapped") {
		return errors.New("saved Lidarr report mapping does not match its reported path")
	}
	switch h.State {
	case "pending", "deferred", "observed", "error", "unmapped", "unsupported":
	default:
		return errors.New("invalid persisted Lidarr report state")
	}
	if h.SourceChangeFailures < 0 || h.SourceChangeFailures > maxSourceChangeRetries+1 || (h.SourceChangeFailures == maxSourceChangeRetries+1 && h.State != "error" && h.State != "unmapped" && h.State != "unsupported") {
		return errors.New("invalid persisted Lidarr source-change retry evidence")
	}
	if h.MissingRetries < 0 || h.MissingRetries > maxMissingSourceRetries || (h.MissingExhausted && (h.MissingRetries != maxMissingSourceRetries || !h.MissingRetryDue.IsZero() || (h.State != "error" && h.State != "unmapped" && h.State != "unsupported"))) {
		return errors.New("invalid persisted Lidarr missing-source retry evidence")
	}
	return nil
}

func putLidarrHint(tx *sql.Tx, h LidarrHint) error {
	b, e := json.Marshal(h)
	if e != nil {
		return e
	}
	if len(b) > lidarrHintBodyLimit {
		return errors.New("Lidarr report exceeds the size limit")
	}
	insert := false
	if h.ID == 0 {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM lidarr_hints WHERE id=0 AND path=?)", h.ReportedPath).Scan(&exists); err != nil {
			return err
		}
		insert = !exists
	}
	if insert {
		_, e = tx.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", h.ReportedPath, string(b))
	} else {
		var raw string
		if e = tx.QueryRow("SELECT "+lidarrBodyRead+" FROM lidarr_hints WHERE id=?", h.ID).Scan(&raw); e != nil {
			return e
		}
		if len(raw) > lidarrHintBodyLimit {
			return errors.New("saved Lidarr report exceeds the size limit")
		}
		fields, err := savedHintFields(raw)
		if err != nil {
			return err
		}
		for name := range fields {
			if knownLidarrHintFields[foldHintField(name)] {
				delete(fields, name)
			}
		}
		var current map[string]json.RawMessage
		if err = json.NewDecoder(bytes.NewReader(b)).Decode(&current); err != nil {
			return err
		}
		for name, value := range current {
			fields[name] = value
		}
		b, e = json.Marshal(fields)
		if e != nil {
			return e
		}
		if len(b) > lidarrHintBodyLimit {
			return errors.New("merged Lidarr report exceeds the size limit")
		}
		_, e = tx.Exec("UPDATE lidarr_hints SET body=? WHERE id=?", string(b), h.ID)
	}
	return e
}

// RecordLidarr accepts only the validated report and startup-validated prefix.
// Receipt and all path revisions commit together. A full report is refused if
// it would exceed the bound; existing reports are never silently evicted.
func (s *Store) RecordLidarr(report LidarrReport, prefix string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.update(func(tx *sql.Tx) error {
		var count int
		if e := tx.QueryRow("SELECT count(*) FROM lidarr_hints").Scan(&count); e != nil {
			return e
		}
		now := time.Now().UTC()
		for _, f := range report.Files {
			old, e := readLidarrHint(tx.QueryRow("SELECT id,"+lidarrPathRead+","+lidarrBodyRead+" FROM lidarr_hints WHERE path=?", f.Path))
			if errors.Is(e, sql.ErrNoRows) {
				count++
			} else if e != nil {
				return e
			}
			if count > LidarrHintLimit {
				return errors.New("Lidarr report storage is full; dismiss old path reports before retrying delivery")
			}
			// Older saved hints have the cleanup evidence only in Problem.
			legacyWAV := old.State == "unsupported" && strings.EqualFold(path.Ext(old.Relative), ".wav")
			if old.InspectionFailure == "" && (old.State == "error" || legacyWAV) && (strings.Contains(old.Problem, "remove private scan copy:") || strings.Contains(old.Problem, "remove private scan directory:")) {
				old.InspectionFailure = old.Problem
			}
			if legacyWAV && old.PriorUnsupportedProblem == "" {
				old.PriorUnsupportedProblem = old.Problem
			}
			h := LidarrHint{ID: old.ID, Revision: old.Revision + 1, ManualRevision: old.ManualRevision, ReportedPath: f.Path, Prefix: prefix, FileID: f.ID, AlbumID: report.AlbumID, Album: report.Album, ReleaseGroup: report.ReleaseGroup, Upgrade: report.Upgrade, Received: now, Attempted: old.Attempted, SourceChangeFailures: old.SourceChangeFailures, SourceChangeProblem: old.SourceChangeProblem, MissingRetries: old.MissingRetries, MissingRetryDue: old.MissingRetryDue, MissingExhausted: old.MissingExhausted, InspectionFailure: old.InspectionFailure, PriorUnsupportedProblem: old.PriorUnsupportedProblem, State: "pending"}
			if old.InspectionFailure != "" {
				h.State, h.Problem = "error", old.InspectionFailure
			} else if old.MissingExhausted {
				h.State, h.Problem = "error", "Source observation could not be completed; automatic retries exhausted, retry observation manually."
			} else if old.SourceChangeFailures > maxSourceChangeRetries {
				if h.SourceChangeProblem == "" && old.State == "error" {
					h.SourceChangeProblem = old.Problem
				}
				h.State, h.Problem = "error", sourceChangeExhaustedProblem(h.SourceChangeProblem)
			} else if old.State == "deferred" && !old.MissingRetryDue.IsZero() {
				h.State, h.Problem = old.State, old.Problem
			}
			relative, mapped := strings.CutPrefix(f.Path, prefix+"/")
			if !mapped {
				h.State, h.Problem = "unmapped", "Reported path is outside the saved Lidarr input prefix. No source was read."
				if h.InspectionFailure != "" {
					h.Problem += "; " + h.InspectionFailure
				} else if h.SourceChangeFailures > maxSourceChangeRetries {
					h.Problem += "; " + sourceChangeExhaustedProblem(h.SourceChangeProblem)
				}
			} else {
				h.Relative = relative
				ext := strings.ToLower(path.Ext(relative))
				if ext != ".flac" && ext != ".m4a" && ext != ".mp3" && ext != ".wav" {
					h.State, h.Problem = "unsupported", "Only .flac, .m4a, .mp3 and .wav can be inspected. This file was not read or queued."
					if h.InspectionFailure != "" {
						h.Problem += "; " + h.InspectionFailure
					} else if h.SourceChangeFailures > maxSourceChangeRetries {
						h.Problem += "; " + sourceChangeExhaustedProblem(h.SourceChangeProblem)
					}
				}
			}
			if e := putLidarrHint(tx, h); e != nil {
				return e
			}
		}
		b, e := json.Marshal(LidarrReceipt{Event: report.Event, At: now, Files: len(report.Files)})
		if e != nil {
			return e
		}
		_, e = tx.Exec("INSERT INTO lidarr_receipt VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(b))
		return e
	})
	if err == nil {
		s.jobsGeneration++
	}
	return err
}

func (s *Store) LidarrStatus() (LidarrStatus, error) {
	return s.lidarrStatus("")
}

// ReviewLidarrStatus reads reports for one source using each report's saved
// mapping. Old reports can use a different prefix than the current receiver.
func (s *Store) ReviewLidarrStatus(source string) (LidarrStatus, error) {
	return s.lidarrStatus("/" + source)
}

func (s *Store) lidarrStatus(sourceSuffix string) (LidarrStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := LidarrStatus{Counts: map[string]int{}}
	var raw sql.NullString
	receiptErr := s.db.QueryRow("SELECT CASE WHEN typeof(body) IN ('text','blob') AND octet_length(body)<=? THEN CAST(body AS TEXT) END FROM lidarr_receipt WHERE id=1", lidarrHintBodyLimit).Scan(&raw)
	if receiptErr == nil {
		if !raw.Valid {
			status.ReceiptProblem = "Saved Lidarr receipt is oversized or invalid; its original evidence is held for recovery."
		} else {
			var receipt LidarrReceipt
			if json.Unmarshal([]byte(raw.String), &receipt) != nil {
				status.ReceiptProblem = "Saved Lidarr receipt is oversized or invalid; its original evidence is held for recovery."
			} else {
				status.Receipt = receipt
			}
		}
	} else if errors.Is(receiptErr, sql.ErrNoRows) {
		receiptErr = nil
	}
	query := "SELECT id,CASE WHEN typeof(path) IN ('text','blob') AND octet_length(path)<=8192 THEN CAST(path AS TEXT) END,CASE WHEN typeof(body) IN ('text','blob') AND octet_length(body)<=? THEN CAST(body AS TEXT) END FROM lidarr_hints"
	args := []any{lidarrHintBodyLimit}
	if sourceSuffix != "" {
		// Every valid mapping ends with this exact path suffix. The full
		// decoder below verifies the saved prefix and relative path.
		query += " WHERE octet_length(path)<=8192 AND substr(CAST(path AS TEXT),-length(?2))=?2"
		args = append(args, sourceSuffix)
	}
	rows, e := s.db.Query(query+" ORDER BY id LIMIT 1001", args...)
	if e != nil {
		return status, e
	}
	defer rows.Close()
	for rows.Next() {
		var h LidarrHint
		var reportedPath sql.NullString
		if e = rows.Scan(&h.ID, &reportedPath, &raw); e != nil {
			return status, e
		}
		if !reportedPath.Valid || !raw.Valid || decodeLidarrHint(raw.String, &h) != nil || h.ReportedPath != reportedPath.String {
			path := reportedPath.String
			if !reportedPath.Valid {
				path = "Saved path is oversized or invalid"
			}
			h = LidarrHint{ID: h.ID, ReportedPath: path, State: "held", Invalid: true, Problem: "Saved Lidarr report is invalid; its original evidence is held for recovery."}
		}
		if sourceSuffix != "" && (h.Invalid || "/"+h.Relative != sourceSuffix) {
			continue
		}
		status.Hints = append(status.Hints, h)
		status.Counts[h.State]++
	}
	if e = rows.Err(); e != nil {
		return status, e
	}
	if e = rows.Close(); e != nil {
		return status, e
	}
	return status, receiptErr
}

func (s *Store) lidarrCurrent(h LidarrHint) error {
	current, e := readLidarrHint(s.db.QueryRow("SELECT id,"+lidarrPathRead+","+lidarrBodyRead+" FROM lidarr_hints WHERE id=?", h.ID))
	if errors.Is(e, sql.ErrNoRows) {
		return errHintStale
	}
	if e != nil {
		return e
	}
	if current.Revision != h.Revision {
		return errHintStale
	}
	return nil
}

func (s *Store) LidarrAction(id int64, revision int, action string) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if err == nil {
			s.jobsGeneration++
		}
	}()
	h, e := readLidarrHint(s.db.QueryRow("SELECT id,"+lidarrPathRead+","+lidarrBodyRead+" FROM lidarr_hints WHERE id=?", id))
	if errors.Is(e, sql.ErrNoRows) || (e == nil && h.Revision != revision) {
		return errors.New("path report changed; reload before retrying")
	}
	if e != nil {
		return e
	}
	if action == "dismiss" {
		if s.lidarrInspections[id] {
			return errors.New("path report inspection is in progress; try dismissing after it finishes")
		}
		if e = s.scanIntentNamesReport(id); e != nil {
			return e
		}
		_, e = s.db.Exec("DELETE FROM lidarr_hints WHERE id=?", id)
		return e
	}
	if action != "retry" || !h.CanRetry() {
		return errors.New("this path report cannot be retried; mapping and format stay fixed until another delivery")
	}
	legacyWAV := h.legacyWAVRetry()
	h.Revision++
	h.ManualRevision = h.Revision
	if legacyWAV {
		h.PriorUnsupportedProblem = h.Problem
		h.State, h.Problem = "pending", ""
		return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
	}
	h.State, h.Problem, h.SourceHash = "pending", "", ""
	h.SourceChangeFailures = 0
	h.SourceChangeProblem = ""
	h.InspectionFailure = ""
	h.MissingRetries, h.MissingRetryDue, h.MissingExhausted = 0, time.Time{}, false
	h.Observed = time.Time{}
	return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
}

// Drain shares Scan's admission gate. Directory traversal runs first. Each
// drain attempts at most 16 hints in 30 seconds, oldest attempt first, so busy
// paths cannot keep later reports from being tried. Source changes get bounded
// retries; other errors need explicit retry.
func (s *Store) drainLidarrHints(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s.mu.Lock()
	if err := s.scanHold(); err != nil {
		s.mu.Unlock()
		return err
	}
	if err := s.holdInvalidLidarrReports(); err != nil {
		s.mu.Unlock()
		return err
	}
	rows, e := s.db.Query("SELECT id," + lidarrPathRead + "," + lidarrBodyRead + " FROM lidarr_hints ORDER BY id LIMIT 1001")
	if e != nil {
		s.mu.Unlock()
		return e
	}
	var hints []LidarrHint
	for rows.Next() {
		var h LidarrHint
		var raw, rowPath string
		if e = rows.Scan(&h.ID, &rowPath, &raw); e != nil {
			break
		}
		if e = decodeLidarrHint(raw, &h); e != nil {
			break
		}
		if h.ReportedPath != rowPath {
			e = errors.New("saved Lidarr report does not match its row path")
			break
		}
		if h.State != "pending" && h.State != "deferred" {
			continue
		}
		if !h.MissingRetryDue.IsZero() && time.Now().UTC().Before(h.MissingRetryDue) {
			continue
		}
		hints = append(hints, h)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	sort.Slice(hints, func(i, j int) bool {
		if hints[i].Attempted.Equal(hints[j].Attempted) {
			return hints[i].ID < hints[j].ID
		}
		return hints[i].Attempted.Before(hints[j].Attempted)
	})
	if len(hints) > 16 {
		hints = hints[:16]
	}
	// Admit the whole bounded batch before inspection can block. Delivery
	// preserves this scheduling progress even when it replaces every selected
	// revision. Admission changes no evidence, state or report revision.
	if e == nil && len(hints) > 0 && ctx.Err() == nil {
		now := time.Now().UTC()
		e = s.update(func(tx *sql.Tx) error {
			for i := range hints {
				hints[i].Attempted = now
				if e := putLidarrHint(tx, hints[i]); e != nil {
					return e
				}
			}
			return nil
		})
	}
	s.mu.Unlock()
	if e != nil {
		return e
	}
	for _, h := range hints {
		if ctx.Err() != nil {
			break
		}
		beforeReservation := h
		initialReservation := h.MissingRetryDue.IsZero()
		_, e = s.inspectSource(ctx, h.Relative, strings.ToLower(path.Ext(h.Relative)), &h)
		if e == nil || e == errMissingRetryExhausted {
			continue
		}
		if errors.Is(e, errScanNotInspected) && !errors.Is(e, errScanNoCopyCreated) {
			// A hold or uncertain admission refused this inspection. Keep the report; release only
			// this attempt's own first-open reservation.
			s.mu.Lock()
			releaseErr := s.releaseHeldReservation(beforeReservation, h)
			s.mu.Unlock()
			return errors.Join(e, releaseErr)
		}
		if errors.Is(e, errScanHeld) {
			// Cleanup failed. Its durable intent holds scans even when the
			// report could not record the failure.
			return e
		}
		s.mu.Lock()
		// A new delivery or an administrator decision owns the newer revision.
		currentErr := s.lidarrCurrent(h)
		if currentErr == nil {
			h.Revision++
			h.Attempted = time.Now().UTC()
			h.State, h.Problem = "error", boundedHintError(e)
			if !singleHintError(e) {
				h.InspectionFailure = h.Problem
			}
			if _, missing := e.(missingLidarrSource); missing {
				if h.MissingRetries < maxMissingSourceRetries {
					h.MissingRetryDue = laterMissingRetry(h.MissingRetryDue)
					h.State = "deferred"
					h.Problem += "; source missing, another scan will retry after " + h.MissingRetryDue.Format(time.RFC3339)
				} else {
					h.MissingRetryDue, h.MissingExhausted = time.Time{}, true
					h.Problem += "; source missing, automatic retries exhausted, retry observation manually"
				}
			} else if singleHintError(e) && (errors.Is(e, errHintBusy) || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) || shutdownInterrupted(ctx, e)) {
				h.State = "deferred"
			} else if isLidarrSourceChange(e) {
				applyLidarrSourceChange(&h, e)
			}
			_, missing := e.(missingLidarrSource)
			interrupted := singleHintError(e) && (errors.Is(e, errHintBusy) || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) || shutdownInterrupted(ctx, e))
			if !missing && (!interrupted || initialReservation) {
				h.MissingRetryDue = time.Time{}
			}
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
		} else if errors.Is(currentErr, errHintStale) {
			e = s.reconcileStaleLidarr(ctx, h, e, initialReservation)
		} else {
			e = currentErr
		}
		s.mu.Unlock()
		if e != nil {
			return e
		}
	}
	return nil
}

// releaseHeldReservation preserves a newer manual decision and restores only the matching reservation.
func (s *Store) releaseHeldReservation(before, reserved LidarrHint) error {
	current, err := readLidarrHint(s.db.QueryRow("SELECT id,"+lidarrPathRead+","+lidarrBodyRead+" FROM lidarr_hints WHERE id=?", reserved.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Revision < reserved.Revision || current.ManualRevision > reserved.Revision || current.ReportedPath != reserved.ReportedPath || current.Prefix != reserved.Prefix || current.Relative != reserved.Relative || current.MissingRetries != reserved.MissingRetries || !current.MissingRetryDue.Equal(reserved.MissingRetryDue) {
		return nil
	}
	current.MissingRetries, current.MissingRetryDue = before.MissingRetries, before.MissingRetryDue
	return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, current) })
}

// reconcileStaleLidarr runs under s.mu and preserves newer manual decisions.
func (s *Store) reconcileStaleLidarr(ctx context.Context, h LidarrHint, e error, initialReservation bool) error {
	// A delivery can overtake the first open or a cleanup failure.
	// Preserve those outcomes without accepting stale observations.
	latest, readErr := readLidarrHint(s.db.QueryRow("SELECT id,"+lidarrPathRead+","+lidarrBodyRead+" FROM lidarr_hints WHERE id=?", h.ID))
	if errors.Is(readErr, sql.ErrNoRows) {
		e = nil
	} else if readErr != nil {
		e = readErr
	} else if latest.Revision > h.Revision && latest.ManualRevision <= h.Revision && latest.Relative == h.Relative && latest.Prefix == h.Prefix && (latest.State == "pending" || latest.State == "deferred") {
		_, missing := e.(missingLidarrSource)
		if missing && latest.MissingRetries >= maxMissingSourceRetries {
			latest.Revision++
			latest.State, latest.Problem = "error", boundedHintError(e)+"; source missing, automatic retries exhausted, retry observation manually"
			latest.MissingRetryDue, latest.MissingExhausted = time.Time{}, true
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) })
		} else if missing && !latest.MissingExhausted {
			latest.Revision++
			latest.State, latest.Problem = "deferred", boundedHintError(e)+"; source missing, another scan will retry"
			latest.MissingRetryDue = laterMissingRetry(latest.MissingRetryDue)
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) })
		} else if isLidarrSourceChange(e) {
			latest.Revision++
			applyLidarrSourceChange(&latest, e)
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) })
		} else if !singleHintError(e) || !(errors.Is(e, errHintStale) || errors.Is(e, errHintBusy) || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) || shutdownInterrupted(ctx, e)) {
			latest.Revision++
			latest.State, latest.Problem = "error", boundedHintError(e)
			if !singleHintError(e) {
				latest.InspectionFailure = latest.Problem
			}
			latest.MissingRetryDue = time.Time{}
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) })
		} else if initialReservation && !h.MissingRetryDue.IsZero() && latest.MissingRetries == 0 && latest.MissingRetryDue.Equal(h.MissingRetryDue) {
			// A known interruption or stale result did not report a missing
			// input. Release only this initial open's reservation.
			latest.MissingRetryDue = time.Time{}
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) })
		} else {
			e = nil
		}
	} else {
		e = nil
	}
	return e
}

func laterMissingRetry(existing time.Time) time.Time {
	due := time.Now().UTC().Add(DiscoveryInterval)
	if existing.After(due) {
		return existing
	}
	return due
}

func isLidarrSourceChange(err error) bool {
	return singleHintError(err) && (errors.Is(err, errSourceChangedBeforeInspection) || errors.Is(err, errSourceChangedDuringInspection) || errors.Is(err, errSourceChangedBeforeSave) || errors.Is(err, errFileChangedDuringScan) || errors.Is(err, errSourceChangedDuringCopy))
}

func sourceChangeExhaustedProblem(problem string) string {
	if problem == "" {
		return "Source changed; automatic retries exhausted, retry observation manually."
	}
	if strings.Contains(problem, "automatic retries exhausted") {
		return problem
	}
	return problem + "; automatic retries exhausted, retry observation manually"
}

func applyLidarrSourceChange(h *LidarrHint, err error) {
	h.SourceChangeFailures++
	h.SourceChangeProblem = boundedHintError(err)
	h.MissingRetryDue = time.Time{}
	if h.SourceChangeFailures <= maxSourceChangeRetries {
		h.State, h.Problem = "deferred", h.SourceChangeProblem+"; another scan will retry"
	} else {
		h.State, h.Problem = "error", sourceChangeExhaustedProblem(h.SourceChangeProblem)
	}
}

var errLidarrCleanupRecorded = errors.New("Lidarr cleanup failure recorded")
var errLidarrCleanupPersistence = errors.New("could not persist Lidarr cleanup failure")

// recordLidarrCleanupFailure runs under s.mu, which also protects removal.
func (s *Store) recordLidarrCleanupFailure(h LidarrHint, failure error) error {
	latest, err := readLidarrHint(s.db.QueryRow("SELECT id,"+lidarrPathRead+","+lidarrBodyRead+" FROM lidarr_hints WHERE id=?", h.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("Lidarr report was dismissed before its cleanup failure could be recorded")
	}
	if err != nil {
		return err
	}
	latest.Revision++
	latest.InspectionFailure = boundedHintError(failure)
	if latest.State == "unmapped" || latest.State == "unsupported" {
		latest.Problem += "; " + latest.InspectionFailure
	} else {
		latest.State, latest.Problem = "error", latest.InspectionFailure
	}
	latest.MissingRetryDue = time.Time{}
	return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) })
}

func boundedHintError(e error) string {
	message := e.Error()
	if len(message) > 1024 {
		// Put each cleanup failure first so a long preceding error cannot
		// truncate the evidence that private staging could not be removed.
		var cleanup []string
		var collect func(error)
		collect = func(err error) {
			if err == nil || len(cleanup) == 2 {
				return
			}
			if c, ok := err.(scanCleanupError); ok {
				msg := c.Error()
				if len(msg) > 350 {
					msg = strings.ToValidUTF8(msg[:350], "") + " [truncated]"
				}
				cleanup = append(cleanup, msg)
				return
			}
			if joined, ok := err.(interface{ Unwrap() []error }); ok {
				for _, child := range joined.Unwrap() {
					collect(child)
				}
			} else {
				collect(errors.Unwrap(err))
			}
		}
		collect(e)
		if len(cleanup) != 0 {
			message = strings.Join(cleanup, "; ") + "; " + message
		}
		return strings.ToValidUTF8(message[:1024], "") + " [truncated]"
	}
	return message
}

// reserveMissingRetry runs under s.mu after the job and hint checks, before
// the input open. A crash or later delivery cannot erase the reservation.
func (s *Store) reserveMissingRetry(ctx context.Context, h *LidarrHint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if h.MissingRetryDue.IsZero() {
		// Reserve the first open as well, so an interrupted result cannot
		// trigger an immediate reopen after restart or redelivery.
		h.MissingRetryDue = time.Now().UTC().Add(DiscoveryInterval)
		return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, *h) })
	}
	if h.MissingRetries >= maxMissingSourceRetries {
		h.Revision++
		h.State, h.Problem = "error", "Source observation could not be completed; automatic retries exhausted, retry observation manually."
		h.MissingRetryDue, h.MissingExhausted = time.Time{}, true
		if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, *h) }); err != nil {
			return err
		}
		return errMissingRetryExhausted
	}
	h.MissingRetries++
	h.MissingRetryDue = time.Now().UTC().Add(DiscoveryInterval)
	return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, *h) })
}

func singleHintError(err error) bool {
	for err != nil {
		if _, joined := err.(interface{ Unwrap() []error }); joined {
			return false
		}
		err = errors.Unwrap(err)
	}
	return true
}

// missingLidarrSource marks only an absent confined input open. A joined error
// is not this type and therefore cannot hide another failure.
type missingLidarrSource struct{ error }

func (e missingLidarrSource) Unwrap() error { return e.error }

var errMissingRetryExhausted = errors.New("missing-source retries exhausted")
var errHintBusy = errors.New("track has queued, active or journal work; source inspection is deferred")
var errSourceChangedBeforeInspection = errors.New("source changed before inspection")
var errSourceChangedDuringInspection = errors.New("source changed during inspection")
var errSourceChangedBeforeSave = errors.New("source changed before scan save; the result was discarded")
var errHintStale = errors.New("path report changed; reload before retrying")
