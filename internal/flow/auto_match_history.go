package flow

import (
	"encoding/json"
	"errors"
	"time"
)

const autoMatchHistoryPageSize = 20

// AutoMatchHistoryEntry is the exact completed result accepted for one source revision.
type AutoMatchHistoryEntry struct {
	ID         int64
	SourceHash string
	Revision   int
	At         time.Time
	Result     AutoMatchResult
}

// AutoMatchHistory returns completed results, newest first, before an exclusive cursor.
func (s *Store) AutoMatchHistory(id, before int64) (Job, []AutoMatchHistoryEntry, bool, error) {
	if id <= 0 || before < 0 {
		return Job{}, nil, false, errors.New("invalid match history cursor")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job, err := s.get(id)
	if err != nil {
		return Job{}, nil, false, err
	}
	rows, err := s.db.Query(`SELECT id,source_hash,revision,at,body FROM auto_match_history
 WHERE lifetime=(SELECT id FROM job_lifetimes WHERE job=?) AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?`, id, before, before, autoMatchHistoryPageSize+1)
	if err != nil {
		return Job{}, nil, false, err
	}
	defer rows.Close()
	var entries []AutoMatchHistoryEntry
	for rows.Next() {
		var entry AutoMatchHistoryEntry
		var at int64
		var body []byte
		if err := rows.Scan(&entry.ID, &entry.SourceHash, &entry.Revision, &at, &body); err != nil {
			return Job{}, nil, false, err
		}
		if err := json.Unmarshal(body, &entry.Result); err != nil {
			return Job{}, nil, false, err
		}
		entry.At = time.Unix(0, at).UTC()
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return Job{}, nil, false, err
	}
	older := len(entries) > autoMatchHistoryPageSize
	if older {
		entries = entries[:autoMatchHistoryPageSize]
	}
	return job, entries, older, nil
}
