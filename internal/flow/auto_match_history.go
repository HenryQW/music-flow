package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
)

const (
	autoMatchHistoryPageSize = 20
	autoMatchHistoryBytes    = 8 << 20
	// Leave room in the review job for the source and existing decisions.
	autoMatchHistoryListBytes = 128 << 10
)

// boundedAutoMatchHistory preserves complete records and reports omitted evidence.
func boundedAutoMatchHistory(result AutoMatchResult) ([]byte, error) {
	searches := result.Searches
	result.Searches = nil
	base, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	size := len(base) + 32
	fits := size <= autoMatchHistoryBytes
	for _, search := range searches {
		encoded, err := json.Marshal(search)
		if err != nil {
			return nil, err
		}
		size += len(encoded) + 1
		if len(encoded) > autoMatchHistoryListBytes || size > autoMatchHistoryBytes {
			fits = false
			break
		}
	}
	if fits {
		result.Searches = searches
		return json.Marshal(result)
	}
	result.HistoryTruncated = true
	if len(base) > 1<<20 {
		result.Summary = clip(result.Summary)
		result.Attempts = append([]string(nil), result.Attempts[:min(len(result.Attempts), maxAutoMatchAttempts)]...)
		result.Candidates = append([]string(nil), result.Candidates[:min(len(result.Candidates), 128)]...)
		for i := range result.Attempts {
			result.Attempts[i] = clip(result.Attempts[i])
		}
		for i := range result.Candidates {
			result.Candidates[i] = clip(result.Candidates[i])
		}
	}
	base, err = json.Marshal(result)
	if err != nil {
		return nil, err
	}
	// Account for JSON array punctuation and the omission counters as well.
	remaining := autoMatchHistoryBytes - len(base) - 128
	for _, original := range searches {
		search := original
		search.ITunes, search.Recordings = nil, nil
		search.Omitted = len(original.ITunes) + len(original.Recordings)
		metadata, err := json.Marshal(search)
		if err != nil {
			return nil, err
		}
		limit := min(remaining, autoMatchHistoryListBytes)
		if len(metadata)+128 > limit {
			result.OmittedSearches++
			continue
		}
		used := len(metadata) + 128
		for _, candidate := range original.ITunes {
			encoded, err := json.Marshal(candidate)
			if err != nil {
				return nil, err
			}
			if used+len(encoded)+1 <= limit {
				search.ITunes = append(search.ITunes, candidate)
				search.Omitted--
				used += len(encoded) + 1
			}
		}
		for _, candidate := range original.Recordings {
			encoded, err := json.Marshal(candidate)
			if err != nil {
				return nil, err
			}
			if used+len(encoded)+1 <= limit {
				search.Recordings = append(search.Recordings, candidate)
				search.Omitted--
				used += len(encoded) + 1
			}
		}
		result.Searches = append(result.Searches, search)
		remaining -= used
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(body) > autoMatchHistoryBytes {
		return nil, errors.New("bounded automatic match history exceeds its limit")
	}
	return body, nil
}

// AutoMatchHistoryEntry is one accepted automatic-matching attempt for a source revision.
type AutoMatchHistoryEntry struct {
	ID         int64
	SourceHash string
	Revision   int
	At         time.Time
	Result     AutoMatchResult
	Oversized  bool
}

// AutoMatchHistory returns saved attempts, newest first, before an exclusive cursor.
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
	var entries []AutoMatchHistoryEntry
	remaining := autoMatchHistoryBytes
	cursor := before - 1
	if before == 0 {
		cursor = math.MaxInt64
	}
	for len(entries) < autoMatchHistoryPageSize {
		var entry AutoMatchHistoryEntry
		var at int64
		var size int64
		var body []byte
		err := s.db.QueryRow(`SELECT id,source_hash,revision,at,octet_length(body),
 CASE WHEN octet_length(body)<=? THEN body END FROM auto_match_history
 WHERE lifetime=(SELECT id FROM job_lifetimes WHERE job=?) AND id<=? ORDER BY id DESC LIMIT 1`, remaining, id, cursor).Scan(&entry.ID, &entry.SourceHash, &entry.Revision, &at, &size, &body)
		if errors.Is(err, sql.ErrNoRows) {
			return job, entries, false, nil
		}
		if err != nil {
			return Job{}, nil, false, err
		}
		if size > int64(remaining) && size <= autoMatchHistoryBytes {
			return job, entries, true, nil
		}
		if size > autoMatchHistoryBytes {
			entry.Oversized = true
		} else {
			if err := json.Unmarshal(body, &entry.Result); err != nil {
				return Job{}, nil, false, err
			}
			remaining -= int(size)
		}
		entry.At = time.Unix(0, at).UTC()
		entries = append(entries, entry)
		cursor = entry.ID - 1
	}
	var older bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM auto_match_history WHERE lifetime=(SELECT id FROM job_lifetimes WHERE job=?) AND id<=?)`, id, cursor).Scan(&older)
	return job, entries, older, err
}
