package flow

import (
	"encoding/json"
	"errors"
	"time"
)

// ReuseAutoMatchSearch restores one saved response for ordinary Review choices.
// Existing provider review evidence is never replaced.
func (s *Store) ReuseAutoMatchSearch(id int64, revision int, historyID int64, index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if j.Revision != revision || !j.CanLookup() {
		return errors.New("review changed; reload before reusing a search")
	}
	var hash string
	var raw []byte
	var at int64
	err = s.db.QueryRow(`SELECT source_hash,at,CASE WHEN octet_length(body)<=? THEN body END FROM auto_match_history WHERE id=? AND lifetime=(SELECT id FROM job_lifetimes WHERE job=?)`, autoMatchHistoryBytes, historyID, id).Scan(&hash, &at, &raw)
	if err != nil || raw == nil {
		return errors.New("saved search history is unavailable")
	}
	var result AutoMatchResult
	if err = json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if hash == "" || hash != j.SourceHash || result.MatchingToken == "" || result.MatchingToken != autoMatchToken(j) {
		return errors.New("search evidence or matching inputs changed; search again")
	}
	if index < 0 || index >= len(result.Searches) {
		return errors.New("saved search is unavailable")
	}
	search := result.Searches[index]
	if search.Failure != "" {
		return errors.New("failed searches cannot be reused")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	observed := time.Unix(0, at).UTC()
	switch search.Provider {
	case "iTunes":
		if j.Lookup != nil || j.Selected != nil {
			return errors.New("existing iTunes review evidence must remain; use the current Review list")
		}
		if len(search.ITunes) == 0 {
			return errors.New("saved search has no candidates")
		}
		for i := range search.ITunes {
			rank(search.ITunes[i:i+1], j, "artist", j.Duration)
		}
		j.Lookup = &Lookup{Number: 1, SourceHash: j.SourceHash, Store: search.Store, By: "artist", At: observed, Candidates: search.ITunes, Skipped: search.Skipped, HistoryOmitted: search.Omitted}
	case "MusicBrainz":
		if j.RecordingSearch != nil {
			return errors.New("existing MusicBrainz review evidence must remain; use the current Review list")
		}
		if len(search.Recordings) == 0 {
			return errors.New("saved search has no candidates")
		}
		j.RecordingSearch = &RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", Method: "title and artist", ResultMethod: "title and artist", Title: search.Title, Artist: search.Artist, AttemptedAt: observed, Results: search.Recordings, ResultTitle: search.Title, ResultArtist: search.Artist, ResultAt: observed, ResultRevision: j.Revision + 1, HistoryOmitted: search.Omitted}
	default:
		return errors.New("saved search provider cannot be reused")
	}
	j.decision = "Saved automatic search list opened for unapproved Review. No identity, metadata, files or queue changed."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.saveIfBody(&j, body)
}
