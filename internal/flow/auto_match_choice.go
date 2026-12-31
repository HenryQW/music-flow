package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"
)

// AutoMatchChoice is one candidate of the automatic search as a person compares
// it with the file. The order of a list is a help to read it, never a decision:
// the matcher does not use it.
type AutoMatchChoice struct {
	Key, Provider, Title, Artist, Album, Remark, Link string
	MoreAlbums                                        int
	Millis                                            int64
	Usable, Chosen                                    bool
	// Kind and Singers say what the title and artist tags of the file do not
	// agree with, such as a live version or one more singer.
	Kind, Singers string
	// TitleState, ArtistState and AlbumState compare the names with the file.
	TitleState, ArtistState, AlbumState string
	albums                              []string
}

// AutoMatchChoices describes the candidates of a saved result from the provider
// lists that belong to it. The nearest length comes first, and for a live file
// the live versions come before the others.
func (s *Store) AutoMatchChoices(ctx context.Context, j Job, result AutoMatchResult) ([]AutoMatchChoice, error) {
	if len(result.Candidates) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	searches, err := s.savedAutoMatchSearches(j)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	choices := make([]AutoMatchChoice, 0, len(result.Candidates))
	for _, key := range result.Candidates {
		c := AutoMatchChoice{Key: key, Title: result.Names[key]}
		c.Provider, _, _ = strings.Cut(key, ":")
		if i := savedCandidate(searches, key); i >= 0 {
			c.describe(searches[i].AutoMatchSearch)
			c.Usable = j.canUseAutoMatch(searches[i].AutoMatchSearch, key)
		}
		if id, ok := strings.CutPrefix(key, "MusicBrainz:"); ok && mbid.MatchString(id) {
			c.Link = RecordingSearchResult{ID: id}.Link()
			o := j.RecordingObservation()
			c.Chosen = o != nil && o.Result.ID == id
		} else if selected := j.Selection(); selected != nil {
			c.Chosen = selected.UniqueTrack && key == itunesCandidateKey(selected.Store, selected.Candidate)
		}
		if result.Song != nil && key == "MusicBrainz:"+result.Song.ID && !c.Usable && c.Title == "" {
			continue // An identifier gave this match. Its names are in the comparison.
		}
		choices = append(choices, c)
	}
	compareChoices(ctx, j, choices)
	sortChoices(j, choices, func(c AutoMatchChoice) AutoMatchChoice { return c })
	return choices, nil
}

// sortChoices puts the nearest length first, and for a live file the live
// versions before the others.
func sortChoices[T any](j Job, choices []T, of func(T) AutoMatchChoice) {
	live := slices.Contains(saidKinds(slices.Concat(j.Proposed.Tags["TITLE"], j.Proposed.Tags["ALBUM"])...), "live")
	order := func(c AutoMatchChoice) (int, int64) {
		group := 0
		if live && !slices.Contains(append(saidKinds(c.Title, c.Album), kindsIn(c.Remark)...), "live") {
			group = 1
		}
		if j.MatchExcluded("DURATION") || j.Duration <= 0 {
			return group, 0
		}
		if c.Millis <= 0 {
			return group, math.MaxInt64
		}
		return group, max(c.Millis-int64(j.Duration*1000), int64(j.Duration*1000)-c.Millis)
	}
	slices.SortStableFunc(choices, func(a, b T) int {
		groupA, gapA := order(of(a))
		groupB, gapB := order(of(b))
		return cmp.Or(cmp.Compare(groupA, groupB), cmp.Compare(gapA, gapB))
	})
}

// compareChoices notes how each candidate differs from the file, and names the
// album of the file when the candidate is on it. It removes no
// candidate and changes no order.
func compareChoices(ctx context.Context, j Job, choices []AutoMatchChoice) {
	title, artists := strings.Join(j.Proposed.Tags["TITLE"], " / "), j.Proposed.Tags["ARTIST"]
	file := fileSingers(artists)
	var texts []string
	add := func(names []singer, title string) {
		for _, spellings := range slices.Concat(withParts(names), guests(title), namesIn(withName, title)) {
			texts = append(texts, spellings...)
		}
		texts = append(texts, title)
	}
	add(file, title)
	fileAlbum := j.Proposed.Value("ALBUM")
	texts = append(texts, fileAlbum)
	for _, c := range choices {
		texts = append(append(texts, c.albums...), c.Album)
		add(fileSingers([]string{c.Artist}), c.Title)
	}
	compare, err := newMatchText(ctx, texts...)
	if err != nil && ctx.Err() == nil {
		log.Printf("candidate list without Chinese conversion: %v", err)
	}
	named, said := titleKinds(append([]string{title}, artists...)...), saidKinds(append([]string{title}, j.Proposed.Tags["ALBUM"]...)...)
	for i := range choices {
		c := &choices[i]
		if at := compare.index(c.albums, fileAlbum); at >= 0 {
			c.Album, c.MoreAlbums = c.albums[at], 0
		}
		if c.Title == "" {
			continue
		}
		c.Kind = kindNote(named, said, append(titleKinds(c.Title, c.Artist), kindsIn(c.Remark)...), saidKinds(c.Title, c.Album))
		c.ArtistState, c.Singers, _ = compare.singers(file, title, fileSingers([]string{c.Artist}), c.Title)
		c.TitleState, c.AlbumState = compare.title(title, c.Title), compare.title(fileAlbum, c.Album)
	}
}

func (c *AutoMatchChoice) describe(search AutoMatchSearch) {
	for _, i := range search.ITunes {
		if itunesCandidateKey(search.Store, i) == c.Key {
			c.ofITunes(search.Store, i)
			return
		}
	}
	for _, r := range search.Recordings {
		if "MusicBrainz:"+r.ID == c.Key {
			c.ofRecording(r)
			return
		}
	}
}

func (c *AutoMatchChoice) ofITunes(store string, i Candidate) {
	c.Provider, c.Title, c.Artist, c.Album, c.Millis, c.Link = "iTunes "+store, i.Title, i.Artist, i.Album, i.Millis, i.TrackURL
}

func (c *AutoMatchChoice) ofRecording(r RecordingSearchResult) {
	c.Title, c.Artist, c.Remark = r.Title, r.Artist, r.Disambiguation
	if r.Video && !strings.Contains(strings.ToLower(r.Disambiguation), "video") {
		c.Remark = strings.TrimPrefix(c.Remark+", video", ", ")
	}
	if r.Millis != nil {
		c.Millis = *r.Millis
	}
	if len(r.Albums) > 0 {
		c.albums, c.Album, c.MoreAlbums = r.Albums, r.Albums[0], len(r.Albums)-1+r.MoreAlbums
	}
}

// savedCandidate returns the first saved list that holds the candidate one time.
func savedCandidate(searches []savedSearch, key string) int {
	return slices.IndexFunc(searches, func(search savedSearch) bool {
		if search.Failure != "" {
			return false
		}
		return slices.ContainsFunc(search.ITunes, func(c Candidate) bool { return itunesCandidateKey(search.Store, c) == key }) ||
			slices.ContainsFunc(search.Recordings, func(r RecordingSearchResult) bool { return "MusicBrainz:"+r.ID == key })
	})
}

// canUseAutoMatch reports whether an explicit choice can open the list and take
// the candidate from it.
func (j Job) canUseAutoMatch(search AutoMatchSearch, key string) bool {
	if !j.CanLookup() {
		return false
	}
	if search.Provider == "MusicBrainz" {
		return j.requireManualDateDiscard() == nil
	}
	if j.hasCollectionEvidence() {
		return false // A saved numeric collection keeps its own list.
	}
	for _, c := range search.ITunes {
		if itunesCandidateKey(search.Store, c) == key {
			same := 0
			for _, other := range search.ITunes {
				if other.TrackID == c.TrackID {
					same++
				}
			}
			return same == 1 && c.TrackID > 0 && c.CollectionID > 0
		}
	}
	return false
}

// savedSearch is one provider list and the time of its search.
type savedSearch struct {
	AutoMatchSearch
	at time.Time
}

// savedAutoMatchSearches returns the provider lists of this source version with
// the present matching inputs. Review shows the candidates of the last search or
// those that stayed, see replaces: of the last search that finished, or else of
// the one with the most candidates. Hold s.mu.
func (s *Store) savedAutoMatchSearches(j Job) (searches []savedSearch, err error) {
	if j.SourceHash == "" {
		return nil, nil
	}
	var last int64
	for _, order := range []string{"", "json_extract(text,'$.Status')<>'retry' DESC,CASE WHEN json_extract(text,'$.Status')='retry' THEN json_array_length(text,'$.Candidates') END DESC,"} {
		var id, at int64
		var raw []byte
		err := s.db.QueryRow(`SELECT id,at,text FROM (SELECT id,at,CASE WHEN json_valid(CAST(body AS TEXT)) THEN CAST(body AS TEXT) ELSE '{}' END AS text FROM auto_match_history
 WHERE lifetime=(SELECT id FROM job_lifetimes WHERE job=?) AND source_hash=? AND octet_length(body)<=?)
 WHERE json_array_length(text,'$.Candidates')>0 AND (json_extract(text,'$.MatchingToken')=? OR json_extract(text,'$.Status')<>'matched' AND json_extract(text,'$.Inputs')=?)
 ORDER BY `+order+`id DESC LIMIT 1`, j.ID, j.SourceHash, autoMatchHistoryBytes, autoMatchToken(j), autoMatchInputs(j)).Scan(&id, &at, &raw)
		if errors.Is(err, sql.ErrNoRows) || err == nil && id == last {
			break
		}
		if err != nil {
			return nil, err
		}
		var result AutoMatchResult
		if err = json.Unmarshal(raw, &result); err != nil {
			return nil, err
		}
		last = id
		for _, search := range result.Searches {
			searches = append(searches, savedSearch{search, time.Unix(0, at).UTC()})
		}
	}
	return searches, nil
}

// UseAutoMatchCandidate chooses one candidate of the automatic search, as the
// button of a list in Review does. A candidate outside the list that is open now
// first opens its own saved list; that has the effects of a new search.
func (s *Store) UseAutoMatchCandidate(ctx context.Context, id int64, rev int, key string, draft map[string]string) (int, error) {
	unavailable := errors.New("this candidate is no longer available; reload the review or search again")
	var track int64
	var pick string
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		searches, err := s.savedAutoMatchSearches(*j)
		if err != nil {
			return err
		}
		i := savedCandidate(searches, key)
		if i < 0 || !j.canUseAutoMatch(searches[i].AutoMatchSearch, key) {
			return unavailable
		}
		if err = s.checkTitleSource(*j); err != nil {
			return err
		}
		search, at := searches[i].AutoMatchSearch, searches[i].at
		if search.Provider == "MusicBrainz" {
			recording := strings.TrimPrefix(key, "MusicBrainz:")
			if j.RecordingSearch == nil || !j.RecordingPickCurrent(j.RecordingSearch.ResultToken()+":"+recording) {
				j.openSavedRecordings(search, at)
			}
			pick = j.RecordingSearch.ResultToken() + ":" + recording
			return checkRecordingObservationSize(*j)
		}
		for _, c := range search.ITunes {
			if itunesCandidateKey(search.Store, c) == key {
				track = c.TrackID
			}
		}
		if l := j.Lookup; l == nil || l.SourceHash != j.SourceHash || !uniqueCandidate(l.Candidates, search.Store, key) {
			j.openSavedITunes(search, at)
		}
		j.Message = fmt.Sprintf("Candidate of the automatic search in the iTunes %s storefront. Check its values, or enter the fields manually.", search.Store)
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	if pick != "" {
		return s.SelectRecordingResult(id, j.Revision, pick, nil)
	}
	return j.Revision, s.selectCandidate(ctx, id, j.Revision, nil, track, true)
}

// uniqueCandidate reports whether an open list can choose exactly this candidate.
func uniqueCandidate(list []Candidate, store, key string) bool {
	found := slices.IndexFunc(list, func(c Candidate) bool { return c.Store == store && itunesCandidateKey(store, c) == key })
	if found < 0 {
		return false
	}
	count := 0
	for _, c := range list {
		if c.TrackID == list[found].TrackID {
			count++
		}
	}
	return count == 1
}

// openSavedITunes makes a saved list the open one, as the search itself would.
func (j *Job) openSavedITunes(search AutoMatchSearch, at time.Time) {
	for i := range search.ITunes {
		rank(search.ITunes[i:i+1], *j, "artist", j.Duration)
	}
	number := 1
	if j.Lookup != nil {
		number = j.Lookup.Number + 1
	}
	if j.SearchAttempt != nil && j.SearchAttempt.Number >= number {
		number = j.SearchAttempt.Number + 1
	}
	j.Lookup = &Lookup{Number: number, SourceHash: j.SourceHash, Store: search.Store, By: "artist", At: at, Candidates: search.ITunes, Skipped: search.Skipped, HistoryOmitted: search.Omitted}
}

func (j *Job) openSavedRecordings(search AutoMatchSearch, at time.Time) {
	number := 1
	if j.RecordingSearch != nil {
		number = j.RecordingSearch.Number + 1
		j.retireRecordingChoices()
	}
	j.RecordingSearch = &RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, Number: number, Status: "results", Method: "title and artist", ResultMethod: "title and artist", Title: search.Title, Artist: search.Artist, AttemptedAt: at, Results: search.Recordings, ResultTitle: search.Title, ResultArtist: search.Artist, ResultAt: at, ResultRevision: j.Revision + 1, HistoryOmitted: search.Omitted}
}

// retireRecordingChoices clears the choices that belong to an earlier list.
func (j *Job) retireRecordingChoices() {
	j.discardConditionalTitleConversion()
	j.DraftEditionReuse = nil
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
	j.DraftDate = nil
	j.retireRecordingAlbumTitleConversion()
}
