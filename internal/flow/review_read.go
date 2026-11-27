package flow

import (
	"context"
	"database/sql"
)

type reviewObservation struct{ body, source string }

// ReviewJob retains the existing selected-job admission contract. Small rows
// carry an exact observation for the optional bounded release comparison.
func (s *Store) ReviewJob(id int64) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	if err = checkNoEditionHold(tx, id); err != nil {
		return Job{}, err
	}
	var body string
	var source sql.NullString
	if err = tx.QueryRow("SELECT body, CASE WHEN octet_length(source)<=? THEN source END FROM jobs WHERE id=?", MaxInitialRecordBytes, id).Scan(&body, &source); err != nil {
		return Job{}, err
	}
	var j Job
	if err = unmarshalJob([]byte(body), &j); err != nil {
		return Job{}, err
	}
	if err = tx.Commit(); err != nil {
		return Job{}, err
	}
	if err = resolveChineseAlbumHistory(s.db, &j); err != nil {
		return Job{}, err
	}
	if len(body) <= MaxInitialRecordBytes && source.Valid {
		j.reviewObservation = &reviewObservation{body: body, source: source.String}
	}
	return j, nil
}

// VisitReviewPage visits up to 100 tracks awaiting review, newest first. A zero
// cursor starts at the newest track. The next cursor is the first omitted row key.
// Decode the entire snapshot in List order so a corrupt row still fails the list.
// The caller must discard visited rows on failure and must not call Store methods.
func (s *Store) VisitReviewPage(at int64, visit func(Job)) (next int64, total int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT id, body FROM jobs ORDER BY id DESC")
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id int64
		var body []byte
		if err := rows.Scan(&id, &body); err != nil {
			return 0, 0, err
		}
		var j Job
		if err := unmarshalJob(body, &j); err != nil {
			return 0, 0, err
		}
		if j.State != "review" {
			continue
		}
		total++
		if at != 0 && id > at {
			continue
		}
		if count < 100 {
			visit(j)
			count++
		} else if next == 0 {
			next = id
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	return next, total, nil
}
