package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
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

// ReviewListItem contains the fields the Review list displays. A nil Message
// hides the message, including large diagnostics from an unsearched import.
type ReviewListItem struct {
	ID                            int64
	Source, Title, Artists, Album string
	Message                       *string `json:",omitempty"`
}

func reviewListItem(j *Job) ReviewListItem {
	m := &j.Proposed
	if j.Approved != nil {
		m = j.Approved
	}
	item := ReviewListItem{
		ID: j.ID, Source: j.Source, Title: strings.Join(m.Tags["TITLE"], " / "),
		Artists: strings.Join(m.Tags["ARTIST"], ", "), Album: strings.Join(m.Tags["ALBUM"], " / "),
	}
	if j.Approved != nil || j.Lookup != nil {
		message := j.Message
		item.Message = &message
	}
	return item
}

// This bounds derived storage only. A larger display still opens from its job.
const maxReviewListItemBytes = 64 << 10

func (item ReviewListItem) cacheBytes() ([]byte, error) {
	size := len(item.Source) + len(item.Title) + len(item.Artists) + len(item.Album)
	if item.Message != nil {
		size += len(*item.Message)
	}
	if size > maxReviewListItemBytes {
		return nil, nil
	}
	b, err := json.Marshal(item)
	if len(b) > maxReviewListItemBytes {
		return nil, nil
	}
	return b, err
}

// Entries contain only derived list data. Rebuild after each open so older
// databases and changes to unmarshalJob always use the current validation.
const reviewListSchema = `
 BEGIN IMMEDIATE;
 CREATE TABLE IF NOT EXISTS review_list(job INTEGER PRIMARY KEY, waiting INTEGER, item BLOB);
 CREATE INDEX IF NOT EXISTS review_list_waiting ON review_list(waiting, job);
 CREATE TRIGGER IF NOT EXISTS review_list_insert AFTER INSERT ON jobs BEGIN
  INSERT INTO review_list(job) VALUES(NEW.id) ON CONFLICT(job) DO UPDATE SET waiting=NULL,item=NULL;
 END;
 CREATE TRIGGER IF NOT EXISTS review_list_update AFTER UPDATE OF body, id ON jobs BEGIN
  DELETE FROM review_list WHERE job=OLD.id;
  INSERT INTO review_list(job) VALUES(NEW.id) ON CONFLICT(job) DO UPDATE SET waiting=NULL,item=NULL;
 END;
 CREATE TRIGGER IF NOT EXISTS review_list_delete AFTER DELETE ON jobs BEGIN
  DELETE FROM review_list WHERE job=OLD.id;
 END;
 DELETE FROM review_list;
 INSERT INTO review_list(job) SELECT id FROM jobs;
 COMMIT;`

// NextReviewID returns the newest waiting track outside capacity recovery. Read
// uncached states from the same snapshot, without loading cached display data.
func (s *Store) NextReviewID(ctx context.Context, afterApproval int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshReviewList(); err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.job, r.waiting, CASE WHEN r.waiting IS NULL THEN j.body END
 FROM (SELECT job,waiting FROM review_list WHERE waiting=1 UNION ALL SELECT job,waiting FROM review_list WHERE waiting IS NULL) r
 JOIN jobs j ON j.id=r.job WHERE r.job<>? AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job)
 ORDER BY r.job DESC`, afterApproval)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var waiting sql.NullBool
		var body []byte
		if err := rows.Scan(&id, &waiting, &body); err != nil {
			return 0, err
		}
		if !waiting.Valid {
			var j Job
			if err := unmarshalJob(body, &j); err != nil {
				return 0, err
			}
			if j.State != "review" {
				continue
			}
		}
		return id, nil
	}
	return 0, rows.Err()
}

// VisitReviewPage visits up to 100 tracks awaiting review, newest first. A zero
// cursor starts at the newest track. The next cursor is the first omitted row key.
// The caller must discard visited rows on failure and must not call Store methods.
func (s *Store) VisitReviewPage(at int64, visit func(ReviewListItem)) (next int64, total int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshReviewList(); err != nil {
		return 0, 0, err
	}
	// One read snapshot supplies the page. It decodes entries that changed after
	// the refresh, so a corrupt job still fails the list as List does.
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	type entry struct {
		id   int64
		item *ReviewListItem // nil for a validated entry
	}
	var changed []entry
	rows, err := tx.Query(`SELECT r.job, j.body FROM jobs j JOIN review_list r ON r.job=j.id
 WHERE r.waiting IS NULL ORDER BY r.job DESC`)
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if rows != nil {
			rows.Close()
		}
	}()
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
		if (at == 0 || id <= at) && len(changed) <= 100 {
			item := reviewListItem(&j)
			changed = append(changed, entry{id, &item})
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	// REPLACE can implicitly delete a different source-conflicting job without
	// firing its delete trigger. Only current job keys count or appear on a page.
	const waiting = ` FROM review_list r JOIN jobs j ON j.id=r.job WHERE r.waiting=1`
	var validated int
	if err := tx.QueryRow(`SELECT count(*)` + waiting).Scan(&validated); err != nil {
		return 0, 0, err
	}
	total += validated
	query, args := waiting, []any{}
	if at != 0 {
		query += ` AND r.job<=?`
		args = append(args, at)
	}
	var page []entry
	if rows, err = tx.Query(`SELECT r.job`+query+` ORDER BY r.job DESC LIMIT 101`, args...); err != nil {
		return 0, 0, err
	}
	for len(page) <= 100 && rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, 0, err
		}
		for len(changed) > 0 && changed[0].id > id && len(page) <= 100 {
			page, changed = append(page, changed[0]), changed[1:]
		}
		page = append(page, entry{id: id})
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	for len(changed) > 0 && len(page) <= 100 {
		page, changed = append(page, changed[0]), changed[1:]
	}
	if len(page) > 100 {
		next, page = page[100].id, page[:100]
	}
	if len(page) > 0 {
		// Validated entries between the oldest displayed key and the cursor are
		// exactly the validated entries on this page.
		args = append(args, page[len(page)-1].id)
		if rows, err = tx.Query(`SELECT r.item, CASE WHEN r.item IS NULL THEN j.body END`+query+
			` AND r.job>=? ORDER BY r.job DESC`, args...); err != nil {
			return 0, 0, err
		}
	}
	for _, e := range page {
		if e.item != nil {
			visit(*e.item)
			continue
		}
		var summary, body []byte
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return 0, 0, err
			}
			return 0, 0, sql.ErrNoRows
		}
		if err := rows.Scan(&summary, &body); err != nil {
			return 0, 0, err
		}
		var item ReviewListItem
		if summary == nil {
			var j Job
			if err := unmarshalJob(body, &j); err != nil {
				return 0, 0, err
			}
			item = reviewListItem(&j)
		} else if err := json.Unmarshal(summary, &item); err != nil {
			return 0, 0, err
		}
		visit(item)
	}
	if err := rows.Close(); err != nil {
		return 0, 0, err
	}
	return next, total, tx.Commit()
}

// A refresh batch holds at most this many bodies before installing them.
const (
	reviewRefreshRows  = 64
	reviewRefreshBytes = 4 << 20
)

type reviewProjection struct {
	id         int64
	body, item []byte
	waiting    bool
}

// refreshReviewList validates changed entries newest first. It reads bodies
// without the writer lock, then installs each bounded batch in a short write
// transaction. A projection is installed only while its job still has the
// decoded body; other entries stay pending for the page snapshot. The cache is
// optional: when another SQLite writer holds the lock, the page snapshot
// decodes the remaining pending entries instead.
func (s *Store) refreshReviewList() error {
	cursor := int64(math.MaxInt64)
	for {
		batch, done, err := s.readReviewBatch(&cursor)
		if err != nil {
			return err
		}
		if len(batch) > 0 {
			if err := s.installReviewBatch(batch); isSQLiteBusy(err) {
				return nil
			} else if err != nil {
				return err
			}
		}
		if done {
			return nil
		}
	}
}

func (s *Store) readReviewBatch(cursor *int64) (batch []reviewProjection, done bool, err error) {
	rows, err := s.db.Query(`SELECT r.job, j.body FROM jobs j JOIN review_list r ON r.job=j.id
 WHERE r.waiting IS NULL AND r.job<? ORDER BY r.job DESC`, *cursor)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	size := 0
	for size < reviewRefreshBytes && len(batch) < reviewRefreshRows {
		if !rows.Next() {
			return batch, true, rows.Err()
		}
		var p reviewProjection
		if err := rows.Scan(&p.id, &p.body); err != nil {
			return nil, false, err
		}
		*cursor = p.id
		var j Job
		if unmarshalJob(p.body, &j) != nil {
			// The page snapshot reports the current error, if it remains.
			return batch, true, nil
		}
		if p.waiting = j.State == "review"; p.waiting {
			if p.item, err = reviewListItem(&j).cacheBytes(); err != nil {
				return nil, false, err
			}
		}
		batch = append(batch, p)
		size += len(p.body) + len(p.item)
	}
	return batch, false, rows.Close()
}

// isSQLiteBusy reports SQLITE_BUSY and its extended codes, which SQLite returns
// when another connection holds a conflicting lock.
func isSQLiteBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&255 == sqlite3.SQLITE_BUSY
}

func (s *Store) installReviewBatch(batch []reviewProjection) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range batch {
		if _, err := tx.Exec(`UPDATE review_list SET waiting=?, item=? WHERE job=? AND waiting IS NULL
 AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND CAST(body AS BLOB)=?)`, p.waiting, p.item, p.id, p.id, p.body); err != nil {
			return err
		}
	}
	return tx.Commit()
}
