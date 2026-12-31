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

// A stopped retry needs attention even though the provider never completed the search.
func autoMatchActionState(status string, stopped bool) string {
	if (status == "retry" || status == "kept") && stopped {
		return "interrupted"
	}
	return status
}

// autoMatchFinished reports a result that stays useful while matching is off.
func autoMatchFinished(status string) bool {
	return status == "matched" || status == "exhausted" || status == "kept"
}

// listedMatch is a saved search result as a Review list reads it. body is the
// result of a match that can be an earlier one.
type listedMatch struct {
	token, status, witness, inputs sql.NullString
	stopped                        sql.NullBool
	body                           []byte
}

// listedMatchBody and listedMatchStatus read a listedMatch where p is the
// projection. An earlier match stays readable after its inputs changed.
const (
	listedMatchBody   = `CASE WHEN a.status='kept' OR (a.status='matched' AND p.token IS NOT a.token) THEN a.body END`
	listedMatchStatus = `CASE WHEN p.eligible=1 AND (p.token=a.token OR a.status IN ('exhausted','matched','kept')) THEN a.status END`
)

// matchState is the state of a saved result in the Review list, by the rules of
// AutoMatchStatus. A match whose file has another state now stays, but it waits
// for a new check. j is nil when the result has the inputs of the track.
func (s *Store) matchState(j *Job, enabled bool, source string, m listedMatch) string {
	status := m.status.String
	if !m.status.Valid || !enabled && !autoMatchFinished(status) {
		return ""
	}
	earlier := func() string {
		var saved AutoMatchResult
		if json.Unmarshal(m.body, &saved) != nil {
			return "interrupted"
		}
		if j != nil {
			var ok bool
			if saved, ok = saved.earlier(*j, m.token.String, ""); !ok {
				return ""
			}
		}
		// The search failed, or the file has other content: a person must look.
		if saved.Failed != "" || saved.Changed {
			return "interrupted"
		}
		return "kept"
	}
	if j != nil && !savedMatchFits(*j, enabled, m.token.String, status, m.inputs.String) {
		if enabled || status == "exhausted" {
			return ""
		}
		return earlier()
	}
	switch {
	case status == "kept":
		return earlier()
	case s.autoMatchWitnessCurrent(source, m.witness.String, status):
		return autoMatchActionState(status, m.stopped.Bool)
	case status == "matched":
		return "kept"
	}
	return ""
}

// reviewWarnings returns the match warning of each track in the Review list that
// has one, and the recording of each saved match. Only the tracks with a warning
// are decoded.
func reviewWarnings(tx *sql.Tx, enabled bool) (warnings, songs map[int64]string, err error) {
	warnings, songs = map[int64]string{}, map[int64]string{}
	rows, err := tx.Query(`SELECT a.job,a.token,a.body FROM review_list r JOIN auto_match_results a ON a.job=r.job
 WHERE (r.waiting IS NULL OR r.waiting IN (1,2)) AND a.status IN ('matched','kept')`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type match struct {
		id     int64
		token  string
		result AutoMatchResult
	}
	var matches []match
	for rows.Next() {
		var m match
		var body []byte
		if err = rows.Scan(&m.id, &m.token, &body); err != nil {
			return nil, nil, err
		}
		if json.Unmarshal(body, &m.result) != nil || m.result.Song == nil {
			continue
		}
		songs[m.id] = m.result.Song.ID
		if len(m.result.Song.Warnings()) > 0 {
			matches = append(matches, m)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, m := range matches {
		var body []byte
		var source string
		if err = tx.QueryRow("SELECT body,source FROM jobs WHERE id=?", m.id).Scan(&body, &source); errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, nil, err
		}
		var j Job
		if unmarshalJob(body, &j) != nil || j.ID != m.id || j.Source != source || !autoMatchEligible(j) {
			continue // The list itself reports a damaged record.
		}
		if enabled && m.token != autoMatchToken(j) && !j.HasSavedInitialReview() {
			continue // The new search hides the track.
		}
		if _, ok := m.result.earlier(j, m.token, ""); !ok {
			continue
		}
		if text := warningText(j.MatchWarnings(m.result.Song)); text != "" {
			warnings[m.id] = text
		}
	}
	return warnings, songs, nil
}

// ReviewListItem contains the fields the Review list displays. A nil Message
// hides the message, including large diagnostics from an unsearched import.
type ReviewListItem struct {
	ID                            int64
	Source, Title, Artists, Album string
	MatchState                    string  `json:"-"`
	MatchDiffers                  string  `json:"-"` // what the match has other than the file, see AutoMatchSong.Warnings
	SavedInitial                  bool    `json:",omitempty"`
	Refused                       string  `json:",omitempty"` // the recording that a person refused as the match
	Message                       *string `json:",omitempty"`
}

func reviewListItem(j *Job) ReviewListItem {
	m := &j.Proposed
	if j.Approved != nil {
		m = j.Approved
	}
	item := ReviewListItem{
		ID: j.ID, SavedInitial: j.HasSavedInitialReview(), Source: j.Source, Title: strings.Join(m.Tags["TITLE"], " / "),
		Artists: strings.Join(m.Tags["ARTIST"], ", "), Album: strings.Join(m.Tags["ALBUM"], " / "),
	}
	if r := j.RefusedMatch; r != nil && r.SourceHash == j.SourceHash {
		item.Refused = r.Recording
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

// waiting is NULL before validation, 0 outside review, 1 in review, or 2 for a saved batch review.
// Rebuilt at each open, so entries follow the current unmarshalJob validation.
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
	enabled, err := autoMatchEnabledQuery(s.db)
	if err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.job, r.waiting, CASE WHEN r.waiting IS NULL THEN j.body END, a.token, a.status, a.stopped, p.eligible, p.token, j.source, a.witness
 FROM (SELECT job,waiting FROM review_list WHERE waiting IN (1,2) UNION ALL SELECT job,waiting FROM review_list WHERE waiting IS NULL) r
 JOIN jobs j ON j.id=r.job LEFT JOIN auto_match_results a ON a.job=r.job LEFT JOIN auto_match_projection p ON p.job=r.job WHERE r.job<>? AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job)
 ORDER BY r.job DESC`, afterApproval)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var waiting sql.NullInt64
		var body []byte
		var token, status sql.NullString
		var stopped, eligible sql.NullBool
		var projectionToken, witness sql.NullString
		var source string
		if err := rows.Scan(&id, &waiting, &body, &token, &status, &stopped, &eligible, &projectionToken, &source, &witness); err != nil {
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
			if enabled && autoMatchHidden(j, token.String, status.String, stopped.Bool) {
				continue
			}
		} else if enabled {
			if eligible.Bool && !autoMatchTerminal(projectionToken.String, token.String, status.String, stopped.Bool) {
				continue
			}
		}
		// A stale terminal result opens ordinary review after retiring its result.
		if enabled && !s.autoMatchWitnessCurrent(source, witness.String, status.String) {
			if err := rows.Close(); err != nil {
				return 0, err
			}
			if err := s.retireAutoMatch(id, token.String, witness.String); err != nil {
				return 0, err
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
	next, total, _, err = s.VisitReviewList(at, visit)
	return next, total, err
}

// VisitReviewList is VisitReviewPage that also counts the tracks that are not in
// Review yet, because automatic matching did not finish them.
func (s *Store) VisitReviewList(at int64, visit func(ReviewListItem)) (next int64, total, matching int, err error) {
	next, total, matching, _, err = s.VisitReviewWarnings(at, false, visit)
	return next, total, matching, err
}

// VisitReviewWarnings is VisitReviewList that also counts the tracks with a match
// warning, and shows only these on request.
func (s *Store) VisitReviewWarnings(at int64, only bool, visit func(ReviewListItem)) (next int64, total, matching, warned int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshReviewList(); err != nil {
		return 0, 0, 0, 0, err
	}
	// One read snapshot supplies the page. It decodes entries that changed after
	// the refresh, so a corrupt job without a hold still fails the list as List does.
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer tx.Rollback()
	enabled, err := autoMatchEnabledQuery(tx)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	warnings, songs, err := reviewWarnings(tx, enabled)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	// refused moves a track whose shown match a person refused to the manual ones.
	refused := func(item *ReviewListItem) {
		switch item.MatchState {
		case "matched", "kept", "interrupted":
			if item.Refused != "" && item.Refused == songs[item.ID] {
				item.MatchState = "refused"
			}
		}
	}
	type entry struct {
		id   int64
		item *ReviewListItem // nil for a validated entry
	}
	var changed []entry
	rows, err := tx.Query(`SELECT r.job, j.body, a.token, a.status, a.stopped, j.source, a.witness, EXISTS(SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job), CASE WHEN a.status IN ('matched','kept') THEN a.body END, ` + savedMatchInputs + ` FROM jobs j JOIN review_list r ON r.job=j.id
 LEFT JOIN auto_match_results a ON a.job=r.job WHERE r.waiting IS NULL ORDER BY r.job DESC`)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer func() {
		if rows != nil {
			rows.Close()
		}
	}()
	for rows.Next() {
		var id int64
		var body []byte
		var m listedMatch
		var source string
		var held bool
		if err := rows.Scan(&id, &body, &m.token, &m.status, &m.stopped, &source, &m.witness, &held, &m.body, &m.inputs); err != nil {
			return 0, 0, 0, 0, err
		}
		var j Job
		err := unmarshalJob(body, &j)
		if held && (err != nil || j.ID != id) {
			continue // Jobs shows it. A wrong saved ID would open another job here.
		}
		if err != nil {
			return 0, 0, 0, 0, err
		}
		if j.State != "review" {
			continue
		}
		if enabled && !j.HasSavedInitialReview() && autoMatchHidden(j, m.token.String, m.status.String, m.stopped.Bool) {
			if !held { // Matching leaves a held record alone.
				matching++
			}
			continue
		}
		if _, ok := warnings[id]; only && !ok {
			continue
		}
		total++
		if (at == 0 || id <= at) && len(changed) <= 100 {
			item := reviewListItem(&j)
			if autoMatchEligible(j) && j.ID == id && j.Source == source {
				item.MatchState = s.matchState(&j, enabled, source, m)
			}
			item.MatchDiffers = warnings[id]
			refused(&item)
			changed = append(changed, entry{id, &item})
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, 0, 0, err
	}
	// REPLACE can implicitly delete a different source-conflicting job without
	// firing its delete trigger. Only current job keys count or appear on a page.
	waiting := ` FROM review_list r JOIN jobs j ON j.id=r.job LEFT JOIN auto_match_projection p ON p.job=r.job LEFT JOIN auto_match_results a ON a.job=r.job WHERE r.waiting IN (1,2)`
	if enabled {
		waiting += ` AND (r.waiting=2 OR COALESCE(p.eligible,0)=0 OR (a.token=p.token AND (a.status IN ('matched','exhausted','kept') OR a.stopped=1)))`
	}
	var filter []any
	if only {
		ids := []int64{} // "[]" and not "null" as JSON
		for id := range warnings {
			ids = append(ids, id)
		}
		list, err := json.Marshal(ids)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		waiting += ` AND r.job IN (SELECT value FROM json_each(?))`
		filter = append(filter, string(list))
	}
	var validated int
	if err := tx.QueryRow(`SELECT count(*)`+waiting, filter...).Scan(&validated); err != nil {
		return 0, 0, 0, 0, err
	}
	total += validated
	if enabled {
		var unfinished int
		if err := tx.QueryRow(`SELECT count(*) FROM review_list r JOIN jobs j ON j.id=r.job JOIN auto_match_projection p ON p.job=r.job LEFT JOIN auto_match_results a ON a.job=r.job
 WHERE r.waiting=1 AND p.eligible=1 AND NOT COALESCE(a.token=p.token AND (a.status IN ('matched','exhausted','kept') OR a.stopped=1),0)
 AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job)`).Scan(&unfinished); err != nil {
			return 0, 0, 0, 0, err
		}
		matching += unfinished
	}
	query, args := waiting, filter
	if at != 0 {
		query += ` AND r.job<=?`
		args = append(args, at)
	}
	var page []entry
	if rows, err = tx.Query(`SELECT r.job`+query+` ORDER BY r.job DESC LIMIT 101`, args...); err != nil {
		return 0, 0, 0, 0, err
	}
	for len(page) <= 100 && rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, 0, 0, 0, err
		}
		for len(changed) > 0 && changed[0].id > id && len(page) <= 100 {
			page, changed = append(page, changed[0]), changed[1:]
		}
		page = append(page, entry{id: id})
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, 0, 0, err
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
		if rows, err = tx.Query(`SELECT r.item, CASE WHEN r.item IS NULL OR (p.eligible=1 AND p.token<>a.token AND a.status IN ('exhausted','matched','kept')) THEN j.body END, `+listedMatchStatus+`, a.token, a.stopped, j.source, a.witness, `+listedMatchBody+`, CASE WHEN p.token<>a.token THEN `+savedMatchInputs+` END`+query+
			` AND r.job>=? ORDER BY r.job DESC`, args...); err != nil {
			return 0, 0, 0, 0, err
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
				return 0, 0, 0, 0, err
			}
			return 0, 0, 0, 0, sql.ErrNoRows
		}
		var m listedMatch
		var source string
		if err := rows.Scan(&summary, &body, &m.status, &m.token, &m.stopped, &source, &m.witness, &m.body, &m.inputs); err != nil {
			return 0, 0, 0, 0, err
		}
		var item ReviewListItem
		var j *Job
		if body != nil { // no summary, or a result of other inputs
			j = new(Job)
			if err := unmarshalJob(body, j); err != nil {
				return 0, 0, 0, 0, err
			}
			item = reviewListItem(j)
		}
		if summary != nil {
			if err := json.Unmarshal(summary, &item); err != nil {
				return 0, 0, 0, 0, err
			}
		}
		item.MatchState = s.matchState(j, enabled, source, m)
		item.MatchDiffers = warnings[e.id]
		refused(&item)
		visit(item)
	}
	if err := rows.Close(); err != nil {
		return 0, 0, 0, 0, err
	}
	return next, total, matching, len(warnings), tx.Commit()
}

// A refresh batch holds at most this many bodies before installing them.
const (
	reviewRefreshRows  = 64
	reviewRefreshBytes = 4 << 20
)

type reviewProjection struct {
	id         int64
	source     string
	body, item []byte
	waiting    int
	eligible   bool
	token      string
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
	rows, err := s.db.Query(`SELECT r.job, j.body, j.source FROM jobs j JOIN review_list r ON r.job=j.id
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
		if err := rows.Scan(&p.id, &p.body, &p.source); err != nil {
			return nil, false, err
		}
		*cursor = p.id
		var j Job
		if unmarshalJob(p.body, &j) != nil || j.ID != p.id {
			// The page snapshot decides about the current record.
			continue
		}
		p.eligible = j.ID == p.id && j.Source == p.source && autoMatchEligible(j)
		p.token = autoMatchToken(j)
		if j.State == "review" {
			p.waiting = 1
			if j.HasSavedInitialReview() {
				p.waiting = 2
			}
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
 AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND source=? AND CAST(body AS BLOB)=?)`, p.waiting, p.item, p.id, p.id, p.source, p.body); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO auto_match_projection(job,token,eligible) SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM jobs WHERE id=? AND source=? AND CAST(body AS BLOB)=?) ON CONFLICT(job) DO UPDATE SET token=excluded.token,eligible=excluded.eligible`, p.id, p.token, p.eligible, p.id, p.source, p.body); err != nil {
			return err
		}
	}
	return tx.Commit()
}
