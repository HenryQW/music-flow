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
	if err = s.resolveChineseAlbumHistory(&j); err != nil {
		return Job{}, err
	}
	if len(body) <= MaxInitialRecordBytes && source.Valid {
		j.reviewObservation = &reviewObservation{body: body, source: source.String}
	}
	return j, nil
}

// ReviewJobs keeps List's descending decode order and admission contract while
// retaining only jobs that the Review list will display.
func (s *Store) ReviewJobs() ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT body FROM jobs ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var body string
		if err = rows.Scan(&body); err != nil {
			return nil, err
		}
		var j Job
		if err = unmarshalJob([]byte(body), &j); err != nil {
			return nil, err
		}
		if j.State == "review" {
			jobs = append(jobs, j)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return jobs, nil
}
