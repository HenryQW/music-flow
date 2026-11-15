package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"
)

func decodeJob(id int64, raw string) (Job, error) {
	var j Job
	if e := json.Unmarshal([]byte(raw), &j); e != nil {
		return j, e
	}
	if j.ID != id {
		return j, fmt.Errorf("stored job identifier %d does not match row key %d", j.ID, id)
	}
	return j, nil
}

func queueDeadline(j Job) time.Time {
	if j.Retry != nil {
		return j.Retry.Due
	}
	return time.Time{}
}

// readQueue takes the writer lock before reading. A later read-to-write
// upgrade can fail with a stale snapshot despite the database busy timeout.
// Decode complete records, including nonqueued jobs; SQL field extraction
// does not have Go's duplicate-key and case-insensitive decoding rules.
func readQueue(tx *sql.Tx, query string, queued map[int64]time.Time) error {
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
		var raw sql.NullString
		if e = rows.Scan(&id, &raw); e != nil {
			return e
		}
		delete(queued, id)
		if !raw.Valid { // Deleted row, including the old key of a key change.
			continue
		}
		j, e := decodeJob(id, raw.String)
		if e != nil {
			return e
		}
		if j.State == "queued" {
			queued[id] = queueDeadline(j)
		}
	}
	return rows.Err()
}

// initializeQueue validates all rows, including rows from before trigger
// installation. Recovery saves leave new marks for the first worker poll.
func (s *Store) initializeQueue() error {
	queued := make(map[int64]time.Time)
	e := s.update(func(tx *sql.Tx) error {
		if e := readQueue(tx, "SELECT id, body FROM jobs ORDER BY id DESC", queued); e != nil {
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

// reserveJob runs under Store.mu. Jobs remain authoritative; the projection
// contains only queued keys and deadlines. All marked rows must validate
// before selection, acknowledgement or reservation. No tentative projection
// becomes visible until the reservation and History commit together.
func (s *Store) reserveJob() (*Job, error) {
	queued := maps.Clone(s.queued)
	var job *Job
	e := s.update(func(tx *sql.Tx) error {
		if e := readQueue(tx, `SELECT c.id, j.body FROM job_changes c
			LEFT JOIN jobs j ON j.id=c.id ORDER BY c.id DESC`, queued); e != nil {
			return e
		}
		// Take the cutoff after validation. The smallest due row key wins,
		// not the earliest deadline; keep exact time.Time comparisons.
		now := time.Now()
		var id int64
		found := false
		for key, due := range queued {
			if !now.Before(due) && (!found || key < id) {
				id, found = key, true
			}
		}
		if found {
			var raw string
			if e := tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); e != nil {
				return e
			}
			j, e := decodeJob(id, raw)
			if e != nil {
				return e
			}
			if j.State != "queued" || now.Before(queueDeadline(j)) {
				return errors.New("stored job is no longer eligible for its queued reservation")
			}
			job = &j
			if job.requireSourceApproval() == nil {
				job.Attempt++
				job.State = "active"
				job.Message = "Preparing and validating a private listening copy."
			}
			if e = saveJobs(tx, job); e != nil {
				return e
			}
			delete(queued, id)
		}
		// The writer lock excludes other writes. Include our own reservation
		// in the projection before acknowledging its new trigger mark. A
		// row-wise delete avoids rewriting an empty table on idle polls.
		_, e := tx.Exec("DELETE FROM job_changes WHERE id IS NOT NULL")
		return e
	})
	if e == nil {
		s.queued = queued
	}
	return job, e
}
