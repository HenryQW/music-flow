package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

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
	j, err := decodeJob(id, body)
	if err == nil && source.Valid {
		j, err = listedRecord(id, source.String, body)
	}
	if err != nil {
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

// listedMatch is a saved search result as a Review list reads it. body is a
// result that finished.
type listedMatch struct {
	token, status, witness, inputs sql.NullString
	stopped                        sql.NullBool
	body                           []byte
}

// listedMatchBody and listedMatchStatus read a listedMatch where p is the
// projection. An earlier match stays readable after its inputs changed.
const (
	listedMatchBody   = `CASE WHEN a.status IN ('exhausted','matched','kept') THEN a.body END`
	listedMatchStatus = `CASE WHEN p.eligible=1 AND (p.token=a.token OR a.status IN ('exhausted','matched','kept')) THEN a.status END`
)

// listedCandidates names the candidates of a saved result for a list, without the
// searches and without the job. AutoMatchChoices describes the same ones.
func listedCandidates(body []byte) []string {
	var saved struct{ Candidates []string }
	if len(body) == 0 || json.Unmarshal(body, &saved) != nil {
		return nil
	}
	return saved.Candidates
}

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
		if !enabled && saved.Changed {
			return "changed"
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

// listedWarning is the match warning of a track in the Review list, or nothing,
// and the recording of its saved match. review_list keeps both until the track or
// its match changes, so a visit reads no saved match for its count.
type listedWarning struct {
	warning, song string
	several       bool // A person must choose one of the candidates.
}

// matchWarning compares a saved match with its track. job gives the track, and is
// called only for a match that has a warning.
func matchWarning(token string, body []byte, job func() (Job, bool)) (w listedWarning) {
	var result AutoMatchResult
	if len(body) == 0 || json.Unmarshal(body, &result) != nil || result.Song == nil {
		return w
	}
	w.song, w.several = result.Song.ID, SeveralCandidates(result.Candidates, true)
	if len(result.Song.Warnings()) == 0 {
		return w
	}
	j, ok := job()
	if !ok || !autoMatchEligible(j) {
		return w
	}
	if _, ok = result.earlier(j, token, ""); ok {
		w.warning = j.MatchWarning(result.Song)
	}
	return w
}

// unreadMatch is a saved match whose warning review_list does not have yet.
type unreadMatch struct {
	id            int64
	token, source string
	body, job     []byte
	listedWarning
}

// readUnreadMatches compares at most limit matches from the newest one before the
// cursor. No limit is -1. The plus sign keeps the order of the row keys: with the
// index on waiting, each batch would sort the whole list.
func readUnreadMatches(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, before int64, limit int) (list []unreadMatch, err error) {
	rows, err := q.Query(`SELECT r.job,a.token,a.body,j.source,j.body FROM review_list r JOIN auto_match_results a ON a.job=r.job JOIN jobs j ON j.id=r.job
 WHERE +r.waiting IN (1,2) AND r.warning IS NULL AND a.status IN ('matched','kept') AND r.job<? ORDER BY r.job DESC LIMIT ?`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	size := 0
	for (limit < 0 || size < reviewRefreshBytes) && rows.Next() {
		var m unreadMatch
		if err := rows.Scan(&m.id, &m.token, &m.body, &m.source, &m.job); err != nil {
			return nil, err
		}
		m.listedWarning = matchWarning(m.token, m.body, func() (Job, bool) {
			var j Job
			err := unmarshalJob(m.job, &j) // The list itself reports a damaged record.
			return j, err == nil && j.ID == m.id && j.Source == m.source
		})
		size += len(m.body) + len(m.job)
		if limit < 0 {
			m.body, m.job = nil, nil // Nobody installs these.
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// refreshReviewWarnings installs the warnings that review_list does not have, in
// bounded batches, by the rules of refreshReviewList. Hold s.mu.
func (s *Store) refreshReviewWarnings() error {
	before := int64(math.MaxInt64)
	for {
		batch, err := readUnreadMatches(s.db, before, reviewRefreshRows)
		if err != nil || len(batch) == 0 {
			return err
		}
		before = batch[len(batch)-1].id
		if err := s.installReviewWarnings(batch); isSQLiteBusy(err) {
			return nil // The page snapshot compares the others.
		} else if err != nil {
			return err
		}
	}
}

func (s *Store) installReviewWarnings(batch []unreadMatch) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range batch {
		if _, err := tx.Exec(`UPDATE review_list SET warning=?, song=?, several=? WHERE job=? AND waiting IS NOT NULL AND warning IS NULL
 AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND source=? AND CAST(body AS BLOB)=?)
 AND EXISTS(SELECT 1 FROM auto_match_results WHERE job=? AND token=? AND CAST(body AS BLOB)=?)`, m.warning, m.song, m.several, m.id, m.id, m.source, m.job, m.id, m.token, m.body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReviewListItem contains the fields the Review list displays. A nil Message
// hides the message, including large diagnostics from an unsearched import.
type ReviewListItem struct {
	ID                            int64
	Source, Title, Artists, Album string
	MatchState                    string       `json:"-"`
	MatchDiffers                  string       `json:"-"` // what the match has other than the file, see AutoMatchSong.Warnings
	SavedInitial                  bool         `json:",omitempty"`
	Refused                       []string     `json:",omitempty"` // the recordings that a person refused as the match
	Missing                       []string     `json:",omitempty"` // see Job.MissingValues
	Check                         bool         `json:",omitempty"` // see Job.NeedsCheck
	Message                       *string      `json:",omitempty"`
	Damaged                       bool         `json:"-"`
	Reason                        string       `json:"-"`
	SearchCandidates              []string     `json:"-"`
	Choice                        ReviewChoice `json:",omitzero"`
}

// ReviewChoice says which candidates a person chose, and if the identity of the
// MusicBrainz one is reviewed. The approval uses it only then.
type ReviewChoice struct{ ITunes, MusicBrainz, Identity bool }

func (j Job) ReviewChoice() ReviewChoice {
	o := j.RecordingObservation()
	return ReviewChoice{ITunes: j.Selection() != nil, MusicBrainz: o != nil, Identity: o != nil && o.IdentityDraft != nil}
}

func (item ReviewListItem) reason() string {
	switch {
	case item.MatchDiffers != "":
		return ReasonDiffers
	case item.SavedInitial:
		return ReasonBatch
	case item.MatchState == "matched", item.MatchState == "kept":
		needs := item.openNeeds()
		needs.several = SeveralCandidates(item.SearchCandidates, true)
		return needs.reason()
	case item.MatchState == "interrupted":
		return ReasonStopped
	}
	return ReasonManual
}

const importReviewMessage = "Import completion is not established. Confirm completed import, recording, edition, original credits and track position before approval."

const recordingChosenMessage = "MusicBrainz recording chosen. Check the recording and edition before approval."

// ReviewMessage keeps scan notices and manual decisions on all three pages.
// Omit the routine import reminder and unrelated diagnostics from compact rows.
func (j Job) ReviewMessage(compact bool) string {
	result := j.reviewResult(compact)
	if rest, ok := strings.CutPrefix(result, changedSource); ok {
		result = changedSourceShown + rest
	}
	return j.ReviewSteps.withResult(result)
}

const changedSourceShown = "The source file changed after you approved this song. If it is still the same recording and edition, confirm that, and the saved values go with it. If it is a different recording or edition, record that, and choose which of your saved corrections to keep. The published copy stays unchanged until you approve a replacement and the app has checked it."

// ReviewNotice is the saved message without the sentences that the page of the song
// says itself: at its headline, or beside the decision.
func (j Job) ReviewNotice() string {
	notice := strings.TrimPrefix(j.ReviewMessage(false), importReviewMessage)
	if j.RecordingObservation() != nil {
		notice = strings.TrimPrefix(notice, recordingChosenMessage)
	}
	if j.SourceChanged() && !j.Fresh() && !j.WrongMatch {
		notice = strings.TrimPrefix(notice, changedSourceShown)
	}
	return strings.TrimSpace(notice)
}

func (j Job) reviewResult(compact bool) string {
	// A recording choice has its own History entry. It does not replace the
	// stored import or provider record when it supersedes a failure on screen.
	if selection := j.RecordingObservation(); j.Approved == nil && selection != nil {
		failed := j.Lookup != nil && j.Lookup.Failure != "" && strings.HasPrefix(j.Message, j.Lookup.Failure) &&
			!j.Lookup.FailedAt.IsZero() && selection.At.After(j.Lookup.FailedAt)
		if selection.Revision == j.Revision || failed || strings.HasSuffix(j.Message, manualReviewFailure) {
			return recordingChosenMessage
		}
	}
	if !compact || j.Approved != nil || j.Lookup != nil {
		return j.Message
	}
	if strings.HasPrefix(j.Message, importReviewMessage) {
		return strings.TrimSpace(strings.TrimPrefix(j.Message, importReviewMessage))
	}
	if len(j.Draft) != 0 || j.DraftNote != "" || j.Selected != nil || j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.Message
	}
	return ""
}

// EarlierITunesFailure is for display only. A later recording choice does
// not change any iTunes evidence or its eligibility for approval.
func (j Job) EarlierITunesFailure() bool {
	if j.ITunesSelectionLatest() {
		return true
	}
	r := j.RecordingObservation()
	return r != nil && j.Lookup != nil && !j.Lookup.FailedAt.IsZero() && r.At.After(j.Lookup.FailedAt)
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
	item.Refused, item.Choice = j.RefusedRecordings(), j.ReviewChoice()
	item.Missing, item.Check = j.MissingValues(), j.NeedsCheck(time.Now())
	if message := j.ReviewMessage(true); message != "" {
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
// needs comes from the item, see openNeeds.bits.
// warning, song and several are a listedWarning; warning is NULL before the comparison.
// Rebuilt at each open, so entries follow the current unmarshalJob validation.
const reviewListSchema = `
 BEGIN IMMEDIATE;
 DROP TABLE IF EXISTS review_list;
 CREATE TABLE review_list(job INTEGER PRIMARY KEY, waiting INTEGER, item BLOB, needs INTEGER, warning TEXT, song TEXT, several INTEGER);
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
 INSERT INTO review_list(job) SELECT id FROM jobs;
 COMMIT;`

// NextReviewID returns the newest waiting track outside capacity recovery.
func (s *Store) NextReviewID(ctx context.Context, afterApproval int64) (int64, error) {
	return s.nextReviewID(ctx, afterApproval, math.MaxInt64)
}

// SkipReviewID returns the next older waiting track after the skipped one. After
// the oldest it starts again from the newest.
func (s *Store) SkipReviewID(ctx context.Context, skipped int64) (int64, error) {
	return s.nextReviewID(ctx, skipped, skipped)
}

// Read uncached states from the same snapshot, without loading cached display data.
func (s *Store) nextReviewID(ctx context.Context, except, before int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.refreshReviewList(); err != nil {
		return 0, err
	}
	enabled, err := autoMatchEnabledQuery(s.db)
	if err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.job, r.waiting, CASE WHEN r.waiting IS NULL THEN j.body END, j.source, a.token, a.status, a.stopped, p.eligible, p.token
 FROM (SELECT job,waiting FROM review_list WHERE waiting IN (1,2) UNION ALL SELECT job,waiting FROM review_list WHERE waiting IS NULL) r
 JOIN jobs j ON j.id=r.job LEFT JOIN auto_match_results a ON a.job=r.job LEFT JOIN auto_match_projection p ON p.job=r.job WHERE r.job<>? AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job)
 ORDER BY r.job<? DESC, r.job DESC`, except, before)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var waiting sql.NullInt64
		var body []byte
		var source string
		var token, status sql.NullString
		var stopped, eligible sql.NullBool
		var projectionToken sql.NullString
		if err := rows.Scan(&id, &waiting, &body, &source, &token, &status, &stopped, &eligible, &projectionToken); err != nil {
			return 0, err
		}
		if !waiting.Valid {
			j, err := listedRecord(id, source, string(body))
			if err != nil || j.State != "review" {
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
		return id, nil // The page itself checks the state of the file.
	}
	return 0, rows.Err()
}

// waitingReviews selects the validated cache entries of the tracks in Review. A song
// on hold is not one of them: it stands with the songs on hold.
func waitingReviews(enabled bool) string {
	// REPLACE can implicitly delete a different source-conflicting job without
	// firing its delete trigger. Only current job keys count or appear on a page.
	waiting := ` FROM review_list r JOIN jobs j ON j.id=r.job LEFT JOIN auto_match_projection p ON p.job=r.job LEFT JOIN auto_match_results a ON a.job=r.job WHERE r.waiting IN (1,2) AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job)`
	if enabled {
		waiting += ` AND (r.waiting=2 OR COALESCE(p.eligible,0)=0 OR (a.token=p.token AND (a.status IN ('matched','exhausted','kept') OR a.stopped=1)))`
	}
	return waiting
}

// ReviewTotal returns the number of tracks in Review for the navigation. It is
// SongCounts().Review, without the time for the reasons.
func (s *Store) ReviewTotal() (int, error) {
	busy, err := s.refreshReviewList()
	if err != nil {
		return 0, err
	}
	total, unread := 0, busy
	if !busy {
		total, unread, err = s.cachedReviewTotal()
	}
	if err != nil || !unread {
		return total, err
	}
	counts, err := s.SongCounts() // It decodes the records that the cache does not have.
	return counts.Review, err
}

func (s *Store) cachedReviewTotal() (total int, unread bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	enabled, err := autoMatchEnabledQuery(s.db)
	if err != nil {
		return 0, false, err
	}
	err = s.db.QueryRow(`SELECT count(*), EXISTS(SELECT 1 FROM review_list u JOIN jobs k ON k.id=u.job WHERE u.waiting IS NULL)`+waitingReviews(enabled)).Scan(&total, &unread)
	return total, unread, err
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
	busy, err := s.refreshReviewList()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if !busy { // Wait only one time for another writer.
		if err := s.refreshReviewWarnings(); err != nil {
			return 0, 0, 0, 0, err
		}
	}
	// One read snapshot supplies the page. It decodes entries that changed after
	// the refresh.
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer tx.Rollback()
	enabled, err := autoMatchEnabledQuery(tx)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	list, err := readUnreadMatches(tx, math.MaxInt64, -1)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	unread, unreadWarned := map[int64]listedWarning{}, []int64{} // "[]" and not "null" as JSON
	for _, m := range list {
		if unread[m.id] = m.listedWarning; m.warning != "" {
			unreadWarned = append(unreadWarned, m.id)
		}
	}
	// compared adds what the match says. A track whose shown match a person refused
	// moves to the manual ones.
	compared := func(item *ReviewListItem, w listedWarning) {
		item.MatchDiffers = w.warning
		switch item.MatchState {
		case "matched", "kept", "interrupted":
			if slices.Contains(item.Refused, w.song) {
				item.MatchState = "refused"
			}
		}
		item.Reason = item.reason()
	}
	type entry struct {
		id   int64
		item *ReviewListItem // nil for a validated entry
	}
	var changed []entry
	damaged := 0
	rows, err := tx.Query(`SELECT r.job, j.body, a.token, a.status, a.stopped, j.source, a.witness, EXISTS(SELECT 1 FROM edition_capacity_holds h WHERE h.job=r.job), ` + listedMatchBody + `, ` + savedMatchInputs + ` FROM jobs j JOIN review_list r ON r.job=j.id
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
		j, err := listedRecord(id, source, string(body))
		if err != nil { // Songs shows it. A wrong saved ID would open another job here.
			if !held && at == 0 && damaged < 100 {
				damaged++
				visit(ReviewListItem{ID: id, Source: source, Damaged: true})
			}
			continue
		}
		if j.State != "review" || held {
			continue
		}
		if enabled && !j.HasSavedInitialReview() && autoMatchHidden(j, m.token.String, m.status.String, m.stopped.Bool) {
			matching++
			continue
		}
		w := matchWarning(m.token.String, m.body, func() (Job, bool) { return j, true })
		if w.warning != "" {
			warned++
		} else if only {
			continue
		}
		total++
		if (at == 0 || id <= at) && len(changed) <= 100 {
			item := reviewListItem(&j)
			if autoMatchEligible(j) {
				item.MatchState, item.SearchCandidates = s.matchState(&j, enabled, source, m), listedCandidates(m.body)
			}
			compared(&item, w)
			changed = append(changed, entry{id, &item})
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, 0, 0, 0, err
	}
	waiting := waitingReviews(enabled)
	const warns = `(COALESCE(r.warning,'')<>'' OR r.job IN (SELECT value FROM json_each(?)))`
	ids, err := json.Marshal(unreadWarned)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	var validated, differs int
	if err := tx.QueryRow(`SELECT count(*), COALESCE(sum(`+warns+`),0)`+waiting, string(ids)).Scan(&validated, &differs); err != nil {
		return 0, 0, 0, 0, err
	}
	warned += differs
	var filter []any
	if only {
		waiting += ` AND ` + warns
		filter, validated = append(filter, string(ids)), differs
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
		if rows, err = tx.Query(`SELECT r.item, CASE WHEN r.item IS NULL OR (p.eligible=1 AND p.token<>a.token AND a.status IN ('exhausted','matched','kept')) THEN j.body END, `+listedMatchStatus+`, a.token, a.stopped, j.source, a.witness, `+listedMatchBody+`, CASE WHEN p.token<>a.token THEN `+savedMatchInputs+` END, COALESCE(r.warning,''), COALESCE(r.song,'')`+query+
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
		var w listedWarning
		if err := rows.Scan(&summary, &body, &m.status, &m.token, &m.stopped, &source, &m.witness, &m.body, &m.inputs, &w.warning, &w.song); err != nil {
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
		item.MatchState, item.SearchCandidates = s.matchState(j, enabled, source, m), listedCandidates(m.body)
		if found, ok := unread[e.id]; ok {
			w = found
		}
		compared(&item, w)
		visit(item)
	}
	if err := rows.Close(); err != nil {
		return 0, 0, 0, 0, err
	}
	return next, total, matching, warned, tx.Commit()
}

// A refresh batch holds at most this many bodies before installing them.
const (
	reviewRefreshRows  = 64
	reviewRefreshBytes = 4 << 20
)

type reviewProjection struct {
	needs      int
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
// decodes the remaining pending entries instead, and busy is true.
func (s *Store) refreshReviewList() (busy bool, err error) {
	cursor := int64(math.MaxInt64)
	for {
		batch, done, err := s.readReviewBatch(&cursor)
		if err != nil {
			return false, err
		}
		if len(batch) > 0 {
			if err := s.installReviewBatch(batch); err != nil {
				if isSQLiteBusy(err) {
					return true, nil
				}
				return false, err
			}
		}
		if done {
			return false, nil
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
		j, err := listedRecord(p.id, p.source, string(p.body))
		if err != nil {
			// The page snapshot decides about the current record.
			continue
		}
		p.eligible = autoMatchEligible(j)
		p.token = autoMatchToken(j)
		if j.State == "review" {
			p.waiting = 1
			if j.HasSavedInitialReview() {
				p.waiting = 2
			}
			item := reviewListItem(&j)
			p.needs = item.openNeeds().bits()
			if p.item, err = item.cacheBytes(); err != nil {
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
		if _, err := tx.Exec(`UPDATE review_list SET waiting=?, item=?, needs=?, warning=NULL, song=NULL WHERE job=? AND waiting IS NULL
 AND EXISTS(SELECT 1 FROM jobs WHERE id=? AND source=? AND CAST(body AS BLOB)=?)`, p.waiting, p.item, p.needs, p.id, p.id, p.source, p.body); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO auto_match_projection(job,token,eligible) SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM jobs WHERE id=? AND source=? AND CAST(body AS BLOB)=?) ON CONFLICT(job) DO UPDATE SET token=excluded.token,eligible=excluded.eligible`, p.id, p.token, p.eligible, p.id, p.source, p.body); err != nil {
			return err
		}
	}
	return tx.Commit()
}
