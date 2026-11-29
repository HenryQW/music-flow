package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// QQMusicRecoveryError reports that the provider cooldown needs manual recovery.
type QQMusicRecoveryError struct{ *ProviderError }

func (e *QQMusicRecoveryError) Error() string { return e.ProviderError.Error() }
func (e *QQMusicRecoveryError) Unwrap() error { return e.ProviderError }

// SearchQQMusic asks only with explicit consent and saves unapproved evidence.
func (s *Store) SearchQQMusic(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string, consent bool, terms ...map[string]string) (int, error) {
	if !consent {
		return rev, errors.New("confirm the QQ Music search before sending title and artist")
	}
	var title, artist string
	j, err := s.beginReviewModeWithReader(id, rev, draft, func(j *Job) error {
		if j.Approved != nil || j.SourceHash == "" || j.SourceHash != sourceHash {
			return errors.New("QQ Music search needs the current source before first approval")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		title, artist = j.Shown("TITLE"), j.Shown("ARTIST")
		if len(terms) > 0 {
			title, artist = searchTerm(terms[0], "TITLE", title), searchTerm(terms[0], "ARTIST", artist)
		}
		if j.MatchExcluded("TITLE") {
			title = ""
		}
		if j.MatchExcluded("ARTIST") {
			artist = ""
		}
		title, artist = words(title), words(artist)
		if len(title) > 300 || len(artist) > 300 || (title != "" && !text(title)) || (artist != "" && !text(artist)) || (title == "" && artist == "") || (!j.MatchExcluded("TITLE") && title == "") || (!j.MatchExcluded("ARTIST") && artist == "") {
			return errors.New("QQ Music search needs title and artist of 1 to 300 bytes each")
		}
		p := QQMusicSearch{Source: j.Source, SourceHash: j.SourceHash}
		if j.QQMusicSearch != nil {
			if j.QQMusicSearch.Source != j.Source || j.QQMusicSearch.SourceHash != j.SourceHash {
				return errors.New("saved QQMusic evidence belongs to a different source; no search was sent")
			}
			p = *j.QQMusicSearch
		}
		p.Number++
		p.Status = "incomplete"
		p.Failure = ""
		p.Title = title
		p.Artist = artist
		p.AttemptedAt = time.Now().UTC()
		j.QQMusicSearch = &p
		j.decision = "QQ Music candidate search started; review remains unapproved."
		return checkRecordingObservationSize(*j)
	}, false, true, func(id int64) (Job, string, error) {
		return s.qqMusicGetWithBody(id, MaxInitialRecordBytes, MaxInitialRecordBytes)
	})
	if err != nil {
		return rev, err
	}
	rev = j.Revision
	body, err := json.Marshal(j)
	if err != nil {
		return rev, err
	}
	savedBody := string(body)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	checkLocked := func() error {
		current, err := s.currentQQMusicExactBody(id, j.Source, savedBody)
		if err != nil {
			return err
		}
		if current.Approved != nil || current.Source != j.Source {
			return errors.New("review source or approval changed; result discarded")
		}
		return s.checkTitleSource(current)
	}
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := checkLocked(); err != nil {
			return &QQMusicDispatchRefusal{Err: err}
		}
		return nil
	}
	guard := func() (func(), error) {
		s.mu.Lock()
		if err := checkLocked(); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		// Reserve SQLite's writer before the final comparison. A separate
		// connection cannot change approval or source before dispatch.
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		fail := func(err error) (func(), error) {
			tx.Rollback()
			s.mu.Unlock()
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM job_changes WHERE 0"); err != nil {
			return fail(err)
		}
		if err = checkQQMusicDispatch(ctx, tx, id, j.Source, savedBody); err != nil {
			return fail(err)
		}
		return func() { tx.Rollback(); s.mu.Unlock() }, nil
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, qqMusicDispatchGuardKey{}, guard)
	done, err := s.metadataJob(ctx)
	var results []QQMusicResult
	if err == nil {
		defer done()
		if err = check(); err == nil {
			results, err = s.QQMusic.search(ctx, title, artist)
		}
	}
	var refusal *QQMusicDispatchRefusal
	var storage *QQMusicStorageError
	if errors.As(err, &refusal) || errors.As(err, &storage) {
		if contextErr := ctx.Err(); contextErr != nil && !errors.Is(err, contextErr) {
			err = errors.Join(contextErr, err)
		}
		return rev, err
	}
	contextErr := ctx.Err()
	if contextErr == nil {
		if errors.Is(err, context.Canceled) {
			contextErr = context.Canceled
		} else if errors.Is(err, context.DeadlineExceeded) {
			contextErr = context.DeadlineExceeded
		}
	}
	var recovery *QQMusicRecoveryError
	if errors.As(err, &recovery) && contextErr != nil && !errors.Is(err, contextErr) {
		err = errors.Join(contextErr, err)
	}
	resultError := func(readErr error) error {
		if recovery != nil {
			return errors.Join(readErr, err)
		}
		return readErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.currentQQMusicExactBody(id, j.Source, savedBody)
	if e != nil {
		return rev, resultError(e)
	}
	if current.Source != j.Source || current.Approved != nil {
		return rev, resultError(errors.New("review source or approval changed; result discarded"))
	}
	if e = s.checkTitleSource(current); e != nil {
		return rev, resultError(e)
	}
	p := current.QQMusicSearch
	if contextErr != nil && recovery == nil {
		err = errors.Join(contextErr, err)
	}
	if err != nil {
		p.Status = "failed"
		p.Failure = "The search did not complete. Earlier results are retained."
		var provider *ProviderError
		if errors.As(err, &provider) {
			p.Failure = provider.Message
		}
		if errors.Is(contextErr, context.Canceled) {
			p.Failure = "The search was canceled. " + p.Failure
		} else if errors.Is(contextErr, context.DeadlineExceeded) {
			p.Failure = "The search timed out. " + p.Failure
		}
	} else if len(results) == 0 {
		p.Status = "empty"
	} else {
		p.Status = "results"
		p.Results = results
		p.ResultTitle = title
		p.ResultArtist = artist
		p.ResultAt = time.Now().UTC()
		p.ResultRevision = current.Revision + 1
	}
	current.decision = "QQ Music candidate search attempt: " + p.Status + ". Discovery only; no approval or processing."
	if e = checkRecordingObservationSize(current); e != nil {
		return rev, resultError(e)
	}
	if e = s.saveIfBody(&current, savedBody); e != nil {
		return rev, resultError(e)
	}
	if contextErr != nil || recovery != nil {
		return current.Revision, err
	}
	return current.Revision, nil
}

// qqDispatchBoundsError also prevents a later unbounded reread after refusal.
type qqDispatchBoundsError struct{ error }

func (e *qqDispatchBoundsError) Unwrap() error { return e.error }

// checkQQMusicDispatch runs after SQLite reserves the writer.
func checkQQMusicDispatch(ctx context.Context, tx *sql.Tx, id int64, expectedSource, savedBody string) error {
	if err := checkQQMusicBoundedHold(ctx, tx, id, max(len(expectedSource), MaxInitialRecordBytes), max(len(savedBody), MaxInitialRecordBytes)); err != nil {
		return err
	}
	var source, body sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT CASE WHEN octet_length(source) = ? THEN source END,
		CASE WHEN octet_length(body) = ? THEN body END FROM jobs WHERE id=?`, len(expectedSource), len(savedBody), id).Scan(&source, &body); err != nil {
		return err
	}
	if !source.Valid || !body.Valid || source.String != expectedSource || body.String != savedBody {
		return errors.New("the review changed during the lookup; reload and try again")
	}
	return nil
}

// A read or writer transaction pins all size, hold and raw journal reads to
// the same snapshot. A separate writer cannot replace a row between them.
func checkQQMusicBoundedHold(ctx context.Context, tx *sql.Tx, id int64, sourceLimit, bodyLimit int) error {
	var sourceBytes, bodyBytes sql.NullInt64
	var err error
	if err = tx.QueryRowContext(ctx, "SELECT octet_length(source), octet_length(body) FROM jobs WHERE id=?", id).Scan(&sourceBytes, &bodyBytes); err != nil {
		return err
	}
	if !bodyBytes.Valid || bodyBytes.Int64 > int64(bodyLimit) {
		return &qqDispatchBoundsError{errors.New("saved job body exceeds the safe QQ Music size or is missing; search refused before hold and journal checks")}
	}
	if !sourceBytes.Valid || sourceBytes.Int64 > int64(sourceLimit) {
		if err = checkNoEditionHoldWithSourceLimit(tx, id, sourceLimit); err != nil {
			return &qqDispatchBoundsError{err}
		}
		return &qqDispatchBoundsError{errors.New("saved job source exceeds the safe QQ Music size or is missing; search refused")}
	}
	if err = checkNoEditionHold(tx, id); err != nil {
		return err
	}
	return nil
}

// qqMusicGetWithBody bounds the initial observation and all its hold and
// journal checks within one SQLite read snapshot.
func (s *Store) qqMusicGetWithBody(id int64, sourceLimit, bodyLimit int) (Job, string, error) {
	var j Job
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return j, "", err
	}
	defer tx.Rollback()
	if err = checkQQMusicBoundedHold(context.Background(), tx, id, sourceLimit, bodyLimit); err != nil {
		return j, "", err
	}
	var body, source sql.NullString
	if err = tx.QueryRow(`SELECT CASE WHEN octet_length(body) <= ? THEN body END, CASE WHEN octet_length(source) <= ? THEN source END FROM jobs WHERE id=?`, bodyLimit, sourceLimit, id).Scan(&body, &source); err != nil {
		return j, "", err
	}
	if !body.Valid || !source.Valid {
		return j, "", &qqDispatchBoundsError{errors.New("saved job body exceeds the safe QQ Music size or is missing; search refused before hold and journal checks")}
	}
	if err = unmarshalJob([]byte(body.String), &j); err != nil {
		return j, "", err
	}
	j.reviewObservation = &reviewObservation{body: body.String, source: source.String}
	return j, body.String, nil
}

// QQMusicReviewJob reads a review for the QQ Music route without transferring oversized rows.
func (s *Store) QQMusicReviewJob(id int64) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, _, err := s.qqMusicGetWithBody(id, MaxInitialRecordBytes, MaxInitialRecordBytes)
	if err != nil {
		return j, err
	}
	if err = resolveChineseAlbumHistory(s.db, &j); err != nil {
		return Job{}, err
	}
	return j, nil
}

// IsQQMusicBoundedRead reports a refusal to read an oversized saved review.
func IsQQMusicBoundedRead(err error) bool {
	var bounded *qqDispatchBoundsError
	return errors.As(err, &bounded)
}

func (s *Store) currentQQMusicExactBody(id int64, source, expected string) (Job, error) {
	j, body, err := s.qqMusicGetWithBody(id, max(len(source), MaxInitialRecordBytes), max(len(expected), MaxInitialRecordBytes))
	if err != nil {
		return j, err
	}
	if body != expected || !j.CanLookup() {
		return j, errors.New("the review changed during the lookup; reload and try again")
	}
	if j.hasCollectionEvidence() {
		if err := j.checkCollectionEvidence(); err != nil {
			return j, err
		}
	}
	return j, nil
}
