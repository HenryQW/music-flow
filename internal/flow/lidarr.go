package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"
)

const LidarrHintLimit = 1000

// LidarrHint is the latest report for one reported path, not an event identity.
// Every delivery requests another observation, even with identical evidence.
type LidarrHint struct {
	ID                             int64 `json:"-"`
	Revision                       int
	ReportedPath, Prefix, Relative string
	FileID, AlbumID                int64
	Album, ReleaseGroup            string
	Upgrade                        bool
	State, Problem                 string
	Received, Attempted, Observed  time.Time
	SourceHash                     string
}

func (h LidarrHint) CanRetry() bool {
	return h.State == "error" || h.State == "deferred" || h.State == "observed"
}

type LidarrReceipt struct {
	Event string
	At    time.Time
	Files int
}
type LidarrStatus struct {
	Receipt LidarrReceipt
	Hints   []LidarrHint
	Counts  map[string]int
}

func readLidarrHint(row *sql.Row) (LidarrHint, error) {
	var h LidarrHint
	var raw string
	e := row.Scan(&h.ID, &raw)
	if e == nil {
		e = json.Unmarshal([]byte(raw), &h)
	}
	return h, e
}

func putLidarrHint(tx *sql.Tx, h LidarrHint) error {
	b, e := json.Marshal(h)
	if e != nil {
		return e
	}
	if h.ID == 0 {
		_, e = tx.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", h.ReportedPath, string(b))
	} else {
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
	return s.update(func(tx *sql.Tx) error {
		var count int
		if e := tx.QueryRow("SELECT count(*) FROM lidarr_hints").Scan(&count); e != nil {
			return e
		}
		now := time.Now().UTC()
		for _, f := range report.Files {
			old, e := readLidarrHint(tx.QueryRow("SELECT id,body FROM lidarr_hints WHERE path=?", f.Path))
			if errors.Is(e, sql.ErrNoRows) {
				count++
			} else if e != nil {
				return e
			}
			if count > LidarrHintLimit {
				return errors.New("Lidarr report storage is full; dismiss old path reports before retrying delivery")
			}
			h := LidarrHint{ID: old.ID, Revision: old.Revision + 1, ReportedPath: f.Path, Prefix: prefix, FileID: f.ID, AlbumID: report.AlbumID, Album: report.Album, ReleaseGroup: report.ReleaseGroup, Upgrade: report.Upgrade, Received: now, Attempted: old.Attempted, State: "pending"}
			relative, mapped := strings.CutPrefix(f.Path, prefix+"/")
			if !mapped {
				h.State, h.Problem = "unmapped", "Reported path is outside the saved Lidarr input prefix. No source was read."
			} else {
				h.Relative = relative
				ext := strings.ToLower(path.Ext(relative))
				if ext != ".flac" && ext != ".m4a" && ext != ".mp3" {
					h.State, h.Problem = "unsupported", "Only .flac, .m4a and .mp3 can be inspected. This file was not read or queued."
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
}

func (s *Store) LidarrStatus() (LidarrStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := LidarrStatus{Counts: map[string]int{}}
	var raw string
	e := s.db.QueryRow("SELECT body FROM lidarr_receipt WHERE id=1").Scan(&raw)
	if e == nil {
		e = json.Unmarshal([]byte(raw), &status.Receipt)
	}
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return status, e
	}
	rows, e := s.db.Query("SELECT id,body FROM lidarr_hints ORDER BY id")
	if e != nil {
		return status, e
	}
	defer rows.Close()
	for rows.Next() {
		var h LidarrHint
		if e = rows.Scan(&h.ID, &raw); e != nil {
			return status, e
		}
		if e = json.Unmarshal([]byte(raw), &h); e != nil {
			return status, e
		}
		status.Hints = append(status.Hints, h)
		status.Counts[h.State]++
	}
	return status, rows.Err()
}

func (s *Store) lidarrCurrent(h LidarrHint) error {
	current, e := readLidarrHint(s.db.QueryRow("SELECT id,body FROM lidarr_hints WHERE id=?", h.ID))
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

func (s *Store) LidarrAction(id int64, revision int, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, e := readLidarrHint(s.db.QueryRow("SELECT id,body FROM lidarr_hints WHERE id=?", id))
	if e != nil || h.Revision != revision {
		return errors.New("path report changed; reload before retrying")
	}
	if action == "dismiss" {
		_, e = s.db.Exec("DELETE FROM lidarr_hints WHERE id=?", id)
		return e
	}
	if action != "retry" || !h.CanRetry() {
		return errors.New("this path report cannot be retried; mapping and format stay fixed until another delivery")
	}
	h.Revision++
	h.State, h.Problem, h.SourceHash = "pending", "", ""
	h.Observed = time.Time{}
	return s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
}

// Drain shares Scan's admission gate. Directory traversal runs first. Each
// drain attempts at most 16 hints in 30 seconds, oldest attempt first, so busy
// paths cannot keep later reports from being tried. Errors need explicit retry.
func (s *Store) drainLidarrHints(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s.mu.Lock()
	rows, e := s.db.Query(`SELECT id,body FROM lidarr_hints
 WHERE json_extract(body,'$.State') IN ('pending','deferred')
 ORDER BY json_extract(body,'$.Attempted'),id LIMIT 16`)
	if e != nil {
		s.mu.Unlock()
		return e
	}
	var hints []LidarrHint
	for rows.Next() {
		var h LidarrHint
		var raw string
		if e = rows.Scan(&h.ID, &raw); e != nil {
			break
		}
		if e = json.Unmarshal([]byte(raw), &h); e != nil {
			break
		}
		hints = append(hints, h)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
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
		_, e = s.inspectSource(ctx, h.Relative, strings.ToLower(path.Ext(h.Relative)), &h)
		if e == nil {
			continue
		}
		s.mu.Lock()
		// A new delivery or an administrator decision owns the newer revision.
		currentErr := s.lidarrCurrent(h)
		if currentErr == nil {
			h.Revision++
			h.Attempted = time.Now().UTC()
			h.State, h.Problem = "error", boundedHintError(e)
			if errors.Is(e, errHintBusy) || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) || shutdownInterrupted(ctx, e) {
				h.State = "deferred"
			}
			e = s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
		} else if errors.Is(currentErr, errHintStale) {
			e = nil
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

func boundedHintError(e error) string {
	message := e.Error()
	if len(message) > 1024 {
		return strings.ToValidUTF8(message[:1024], "") + " [truncated]"
	}
	return message
}

var errHintBusy = errors.New("track has queued, active or journal work; source inspection is deferred")
var errHintStale = errors.New("path report changed; reload before retrying")
