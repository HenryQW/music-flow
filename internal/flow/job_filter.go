package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
)

// JobFilter limits the Jobs list to one state, to a text, or to both. Lyrics
// keeps only the published tracks that can get timed lyrics.
type JobFilter struct {
	State, Text string
	Lyrics      bool
}

// WithoutText is the filter that stays when a person searches again.
func (f JobFilter) WithoutText() JobFilter {
	f.Text = ""
	return f
}

// Shows reports that a track in this state can still be in the list.
func (f JobFilter) Shows(j Job) bool {
	return (f.State == "" || f.State == j.State) && (!f.Lyrics || j.TimedLyricsPossible())
}

// savedState reads the state of a saved job. The index jobs_state holds it, so
// that a count does not read each job. SQLite uses the index only for this
// exact text.
const savedState = `COALESCE(json_extract(CASE WHEN json_valid(body) THEN body END, '$.State'), '')`

const jobStateIndex = `CREATE INDEX IF NOT EXISTS jobs_state ON jobs(` + savedState + `)`

// jobState is the state that the Jobs list shows for a row of jobs.
const jobState = `CASE WHEN jobs.id IN (SELECT job FROM edition_capacity_holds) THEN 'held' ELSE ` + savedState + ` END`

// JobCounts returns the number of saved jobs in each state.
func (s *Store) JobCounts() (map[string]int, error) {
	// The few held jobs leave the count of their saved state.
	const held = ` FROM jobs WHERE id IN (SELECT job FROM edition_capacity_holds)`
	rows, err := s.db.Query(`SELECT ` + savedState + `, count(*) FROM jobs GROUP BY 1
 UNION ALL SELECT ` + savedState + `, -count(*)` + held + ` GROUP BY 1
 UNION ALL SELECT 'held', count(*)` + held)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err = rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		if counts[state] += n; counts[state] == 0 {
			delete(counts, state)
		}
	}
	return counts, rows.Err()
}

// VisitJobsFiltered is VisitJobsPage for the jobs that match the filter.
func (s *Store) VisitJobsFiltered(ctx context.Context, at int64, filter JobFilter, visit func(Job, string, string)) (int64, error) {
	if filter == (JobFilter{}) {
		return s.VisitJobsPage(at, visit)
	}
	ids, err := s.matchingJobs(ctx, filter)
	if err != nil {
		return 0, err
	}
	only, err := json.Marshal(ids)
	if err != nil {
		return 0, err
	}
	return s.visitJobsIn(at, 100, string(only), visit)
}

// matchingJobs finds the text in the source path and in the title, artist and
// album that the file, the draft or the approval holds.
func (s *Store) matchingJobs(ctx context.Context, filter JobFilter) ([]int64, error) {
	term := strings.ToLower(strings.TrimSpace(filter.Text))
	if len(term) > 256 {
		return nil, errors.New("the search text is too long")
	}
	tags := "NULL"
	if term != "" {
		tags = "json_extract(CASE WHEN json_valid(body) THEN body END, '$.Proposed.Tags', '$.Draft', '$.Approved.Tags')"
	}
	lyrics := "NULL"
	if filter.Lyrics {
		// A list with a bracket in a value. Few plain lyrics have one, so few tracks are decoded.
		lyrics = "CASE WHEN " + jobState + "='published' AND json_extract(CASE WHEN json_valid(body) THEN body END, '$.Approved.Tags.LYRICS') LIKE '%[%[%]%]%' THEN body END"
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, source, "+tags+", "+lyrics+" FROM jobs WHERE ?1='' OR "+jobState+"=?1", filter.State)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{} // "[]" and not "null" as JSON
	found := map[int64][]string{}
	var texts []string
	for rows.Next() {
		var id int64
		var source string
		var body sql.NullString
		var timed []byte
		if err = rows.Scan(&id, &source, &body, &timed); err != nil {
			return nil, err
		}
		if filter.Lyrics {
			var j Job
			if timed == nil || unmarshalJob(timed, &j) != nil || !j.TimedLyricsPossible() {
				continue
			}
		}
		ids = append(ids, id)
		values := []string{source}
		var saved []map[string]any
		if body.Valid && json.Unmarshal([]byte(body.String), &saved) == nil {
			for _, tags := range saved {
				for _, key := range []string{"TITLE", "ARTIST", "ALBUM"} {
					switch v := tags[key].(type) {
					case string: // a draft
						values = append(values, v)
					case []any:
						for _, one := range v {
							if name, ok := one.(string); ok {
								values = append(values, name)
							}
						}
					}
				}
			}
		}
		found[id] = values
		texts = append(texts, values...)
	}
	if err = rows.Err(); err != nil || term == "" {
		return ids, err
	}
	match := foldedSearch(ctx, term, texts)
	return slices.DeleteFunc(ids, func(id int64) bool { return !slices.ContainsFunc(found[id], match) }), nil
}

// foldedSearch returns a test for text that holds term. Simplified and
// Traditional spellings of the same text are equal. When the converter does not
// work, the test still finds the exact spelling.
func foldedSearch(ctx context.Context, term string, texts []string) func(string) bool {
	term = strings.ToLower(term)
	folded := scriptFold{}
	if han(term) {
		if err := folded.add(ctx, append([]string{term}, texts...)...); err != nil && ctx.Err() == nil {
			log.Printf("search without Chinese conversion: %v", err)
		}
	}
	simplified := folded.of(term)
	return func(value string) bool {
		return strings.Contains(strings.ToLower(value), term) || strings.Contains(strings.ToLower(folded.of(value)), simplified)
	}
}
