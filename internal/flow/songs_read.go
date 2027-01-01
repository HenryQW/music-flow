package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"
)

// The Overview and the Songs list show a song in review in one of two states. It
// is StateSearching while automatic matching checks it, and "review" when it
// waits for a person. StateWork selects the active and the queued songs.
const (
	StateSearching = "searching"
	StateWork      = "work"
)

const DamagedMessage = "The app cannot use the saved record of this song. It changed nothing in the record. Keep a copy of the database before you repair or replace the record."

// ReviewReasons says why a song waits for a person, in the order of the pages.
var ReviewReasons = []string{ReasonReady, ReasonValue, ReasonDiffers, ReasonManual, ReasonStopped, ReasonBatch}

const (
	ReasonReady   = "ready"   // a match without a difference waits for approval, and no point is open
	ReasonValue   = "value"   // as ready, but a value is missing
	ReasonDiffers = "differs" // the match has other values than the file
	ReasonManual  = "manual"  // no usable match: a person must match or check it
	ReasonStopped = "stopped" // the search stopped without an answer
	ReasonBatch   = "batch"   // saved for the reviewed initial library
)

// SongCounts are the numbers of one moment. The numbers of States add up to
// Total, and the numbers of Reasons add up to States["review"].
type SongCounts struct {
	Total           int
	States, Reasons map[string]int
	// Review is the number of songs on the Review page.
	Review int
	// NextReview is the newest song that waits for a person, or 0. Newest is the
	// newest song in each state.
	NextReview int64
	Newest     map[string]int64
}

// songPlace is the place of one song on the path. All counts and all lists use
// it, so that a number and the list behind it follow the same rule.
type songPlace struct {
	id            int64
	state, reason string
	onReview      bool // The Review page shows it.
}

func (f JobFilter) selects(p songPlace) bool {
	return (f.State == "" || f.State == p.state || f.State == StateWork && (p.state == "active" || p.state == "queued")) &&
		(f.Reason == "" || f.Reason == p.reason)
}

func countSongs(places []songPlace) SongCounts {
	c := SongCounts{Total: len(places), States: map[string]int{}, Reasons: map[string]int{}, Newest: map[string]int64{}}
	for _, p := range places {
		c.States[p.state]++
		c.Newest[p.state] = max(c.Newest[p.state], p.id)
		if p.reason != "" {
			c.Reasons[p.reason]++
			c.NextReview = max(c.NextReview, p.id)
		}
		if p.onReview {
			c.Review++
		}
	}
	return c
}

// SongCounts returns the present numbers for the Overview and the navigation.
func (s *Store) SongCounts() (SongCounts, error) {
	if err := s.refreshSongPlaces(); err != nil {
		return SongCounts{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	places, err := readSongPlaces(s.db)
	return countSongs(places), err
}

// VisitSongs visits up to 100 songs that match the filter, by the rules of
// VisitJobsPage. counts and matching, the number of songs that the filter
// selects, come from the same moment as the visited songs. reason and the state
// StateSearching are the last arguments of the visitor.
func (s *Store) VisitSongs(ctx context.Context, at int64, filter JobFilter, visit func(j Job, stage, matchState string, state, reason string)) (next int64, matching int, counts SongCounts, err error) {
	if err = s.refreshSongPlaces(); err != nil {
		return 0, 0, counts, err
	}
	// The search in the text can take long, so it runs before the snapshot. The
	// snapshot alone decides about the state.
	var found map[int64]bool
	if filter.Text != "" || filter.Lyrics {
		ids, err := s.matchingJobs(ctx, filter)
		if err != nil {
			return 0, 0, counts, err
		}
		found = make(map[int64]bool, len(ids))
		for _, id := range ids {
			found[id] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, counts, err
	}
	defer tx.Rollback()
	places, err := readSongPlaces(tx)
	if err != nil {
		return 0, 0, counts, err
	}
	counts = countSongs(places)
	page := []int64{} // "[]" and not "null" as JSON
	shown := map[int64]songPlace{}
	for _, p := range places {
		if !filter.selects(p) || found != nil && !found[p.id] {
			continue
		}
		matching++
		if at != 0 && p.id > at {
			continue
		}
		if len(page) < 100 {
			page, shown[p.id] = append(page, p.id), p
		} else if next == 0 {
			next = p.id
		}
	}
	only, err := json.Marshal(page)
	if err != nil {
		return 0, 0, counts, err
	}
	i := 0
	_, err = s.visitJobsUsing(tx, 0, 0, string(only), true, func(j Job, stage, matchState string) {
		p := shown[page[i]] // Both lists start at the newest row key.
		i++
		visit(j, stage, matchState, p.state, p.reason)
	})
	if err != nil {
		return 0, 0, counts, err
	}
	return next, matching, counts, tx.Commit()
}

func (s *Store) ListedSong(id int64) (j Job, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err = s.visitJobsUsing(s.db, 0, 0, fmt.Sprintf("[%d]", id), true, func(found Job, _, _ string) { j = found }); err != nil || !j.CapacityHold {
		return j, err
	}
	// A damaged record gets a hold soon, and stays damaged behind it.
	var body, source string
	if err = s.db.QueryRow("SELECT body,source FROM jobs WHERE id=?", id).Scan(&body, &source); err != nil {
		return j, err
	}
	if _, damage := listedRecord(id, source, body); damage != nil {
		j = Job{ID: id, Source: source, State: "held", Message: j.Message, CapacityHold: true, Damaged: true}
	}
	return j, nil
}

// refreshSongPlaces fills the derived Review cache in the same bounded batches as
// the matcher, so that a scan or the worker waits for one batch at most. The
// matcher fills it while matching is on; after a start, the first page completes it.
func (s *Store) refreshSongPlaces() error {
	busy, err := s.refreshReviewList()
	if err != nil || busy {
		return err // A busy cache is no failure: the snapshot reads the rest.
	}
	before := int64(math.MaxInt64)
	for {
		s.mu.Lock()
		batch, err := readUnreadMatches(s.db, before, reviewRefreshRows)
		if err == nil && len(batch) > 0 {
			before = batch[len(batch)-1].id
			err = s.installReviewWarnings(batch)
		}
		s.mu.Unlock()
		if isSQLiteBusy(err) {
			return nil
		}
		if err != nil || len(batch) == 0 {
			return err
		}
	}
}

type songQuery interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

// readSongPlaces reads the place of each song, the newest first. It reads an
// index and small derived columns, and decodes only the records that the Review
// cache does not have. Hold s.mu.
func readSongPlaces(q songQuery) ([]songPlace, error) {
	enabled, err := autoMatchEnabledQuery(q)
	if err != nil {
		return nil, err
	}
	held := map[int64]bool{}
	rows, err := q.Query("SELECT job FROM edition_capacity_holds")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		held[id] = true
	}
	if err = cmp.Or(err, rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	reviews, err := readReviewPlaces(q, enabled)
	if err != nil {
		return nil, err
	}
	// The index jobs_state holds both columns.
	if rows, err = q.Query("SELECT " + savedState + ", id FROM jobs ORDER BY 1"); err != nil {
		return nil, err
	}
	defer rows.Close()
	var places []songPlace
	var state string
	for rows.Next() {
		p := songPlace{}
		if err = rows.Scan(&state, &p.id); err != nil {
			return nil, err
		}
		p.state = state
		f := reviews[p.id]
		if state == "review" {
			if p.reason = f.reason(enabled); p.reason == "" {
				p.state = StateSearching
			}
			p.onReview = p.reason != "" && !f.damaged && !held[p.id]
		}
		if held[p.id] || f.damaged {
			p.state, p.reason = "held", ""
		}
		places = append(places, p)
	}
	slices.SortFunc(places, func(a, b songPlace) int { return cmp.Compare(b.id, a.id) })
	return places, rows.Err()
}

// reviewFacts are the saved facts that decide why a song waits.
type reviewFacts struct {
	saved, eligible  bool
	current, stopped bool // The result has the inputs of the track; the attempts ended.
	status           string
	differs, refused bool
	failed, changed  bool // The last search failed; the file has other content.
	lost             bool // An earlier match does not fit the track any more.
	damaged          bool
	needs            openNeeds
}

// reason follows the groups of the Review page. It is empty while automatic
// matching still checks the song. A page can only know from the file itself that
// a match is older than the file; both cases have the same reason here.
func (f reviewFacts) reason(enabled bool) string {
	match := f.status == "matched" || f.status == "kept"
	if enabled && !f.saved && f.eligible && !(f.current && (autoMatchFinished(f.status) || f.stopped)) {
		return ""
	}
	switch {
	case f.differs:
		return ReasonDiffers
	case f.saved:
		return ReasonBatch
	case !f.eligible, f.refused, f.lost, !f.current && !match:
		return ReasonManual
	case !enabled:
		if match && !f.changed && f.failed {
			return ReasonStopped
		}
		if match && !f.changed {
			return f.needs.reason()
		}
	case f.status == "kept" && (f.failed || f.changed), f.status == "retry" && f.stopped:
		return ReasonStopped
	case match:
		return f.needs.reason()
	}
	return ReasonManual
}

func readReviewPlaces(q songQuery, enabled bool) (map[int64]reviewFacts, error) {
	// The body of a kept match is read only when a search of it failed or the file
	// changed. The text of a value has other quotes, so the names are exact.
	const kept = `a.status='kept' AND (instr(a.body,CAST('"Failed":"' AS BLOB))>0 OR instr(a.body,CAST('"Changed":true' AS BLOB))>0)`
	const refused = `COALESCE(r.song,'')<>'' AND instr(r.item,CAST('"Refused":[' AS BLOB))>0`
	// Decode a record without a cache entry, and a match of other inputs.
	const decode = `(r.waiting IS NULL OR r.item IS NULL OR a.status IN ('matched','kept') AND (r.warning IS NULL OR p.eligible=1 AND p.token IS NOT a.token AND ?1=0))`
	rows, err := q.Query(`SELECT r.job, COALESCE(r.waiting,0)=2, COALESCE(p.eligible,0), COALESCE(p.token=a.token,0), COALESCE(a.status,''), COALESCE(a.stopped,0),
 COALESCE(r.warning,'')<>'', CASE WHEN `+refused+` THEN r.item END, COALESCE(r.song,''), CASE WHEN `+kept+` THEN a.body END,
 CASE WHEN `+decode+` THEN (SELECT body FROM jobs WHERE id=r.job) END, CASE WHEN `+decode+` THEN a.body END, CASE WHEN `+decode+` THEN a.token END, CASE WHEN `+decode+` THEN (SELECT source FROM jobs WHERE id=r.job) END, COALESCE(r.several,0), COALESCE(r.needs,0)
 FROM review_list r LEFT JOIN auto_match_projection p ON p.job=r.job LEFT JOIN auto_match_results a ON a.job=r.job
 WHERE r.waiting IN (1,2) OR r.waiting IS NULL`, enabled)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	places := map[int64]reviewFacts{}
	for rows.Next() {
		var id int64
		var f reviewFacts
		var item, result, body, match sql.RawBytes
		var song string
		var needs int
		var token, source sql.NullString
		if err = rows.Scan(&id, &f.saved, &f.eligible, &f.current, &f.status, &f.stopped, &f.differs, &item, &song, &result, &body, &match, &token, &source, &f.needs.several, &needs); err != nil {
			return nil, err
		}
		f.needs.setBits(needs)
		if item != nil {
			var saved struct{ Refused []string }
			f.refused = json.Unmarshal(item, &saved) == nil && slices.Contains(saved.Refused, song)
		}
		if result != nil {
			f.readKept(result)
		}
		if body != nil {
			j, err := listedRecord(id, source.String, string(body))
			if err != nil {
				places[id] = reviewFacts{damaged: true}
				continue
			}
			f = decodedFacts(j, enabled, token.String, match, f)
		}
		places[id] = f
	}
	return places, rows.Err()
}

func (f *reviewFacts) readKept(body []byte) {
	var saved AutoMatchResult
	if json.Unmarshal(body, &saved) != nil {
		f.failed = true
		return
	}
	f.failed, f.changed = saved.Failed != "", saved.Changed
}

// decodedFacts reads the facts from the saved records themselves, by the rules
// that fill the cache.
func decodedFacts(j Job, enabled bool, token string, body []byte, f reviewFacts) reviewFacts {
	f.saved, f.eligible = j.HasSavedInitialReview(), autoMatchEligible(j)
	f.current = token != "" && token == autoMatchToken(j)
	w := matchWarning(token, body, func() (Job, bool) { return j, true })
	f.differs, f.refused = w.warning != "", w.song != "" && slices.Contains(j.RefusedRecordings(), w.song)
	f.needs = openNeeds{j.ReviewChoice() != ReviewChoice{}, w.several, len(j.MissingValues()) > 0, j.NeedsCheck(time.Now())}
	if f.status != "matched" && f.status != "kept" {
		return f
	}
	if f.current && f.status == "matched" {
		return f
	}
	var saved AutoMatchResult
	if json.Unmarshal(body, &saved) != nil {
		f.failed = true
		return f
	}
	saved, ok := saved.earlier(j, token, "")
	f.lost, f.failed, f.changed = !ok, saved.Failed != "", saved.Changed
	return f
}
