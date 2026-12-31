package flow

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
)

// RefusedMatch is the recording that a person refused as the match of the file.
// It belongs to one version of the source.
type RefusedMatch struct {
	Recording, SourceHash string
	At                    time.Time
}

// MatchRefused reports a match that a person refused for this source version.
func (j Job) MatchRefused(song *AutoMatchSong) bool {
	return song != nil && slices.Contains(j.RefusedRecordings(), song.ID)
}

// RefusedRecordings are the recordings that a person refused as the match of this
// source version, oldest first.
func (j Job) RefusedRecordings() (ids []string) {
	for _, r := range j.refusals() {
		if r.SourceHash == j.SourceHash {
			ids = append(ids, r.Recording)
		}
	}
	return ids
}

// refusals returns each saved refusal, oldest first.
func (j Job) refusals() []RefusedMatch {
	list := slices.Clone(j.RefusedMatches)
	if j.RefusedMatch != nil {
		list = append(list, *j.RefusedMatch)
	}
	return list
}

// setRefusal removes the refusal of one recording for this source version, and
// adds it again as the last one on request.
func (j *Job) setRefusal(recording string, refuse bool) {
	list := slices.DeleteFunc(j.refusals(), func(r RefusedMatch) bool {
		return r.Recording == recording && r.SourceHash == j.SourceHash
	})
	if refuse {
		list = append(list, RefusedMatch{Recording: recording, SourceHash: j.SourceHash, At: time.Now().UTC()})
	}
	j.RefusedMatches, j.RefusedMatch = nil, nil
	if n := len(list); n > 0 {
		j.RefusedMatch = &list[n-1]
		if n > 1 {
			j.RefusedMatches = list[:n-1]
		}
	}
}

// FileIdentifiers names the MusicBrainz identifiers in the tags of the file. A
// match never adds one. named reports that one of them is the given recording.
func (j Job) FileIdentifiers(recording string) (names []string, named bool) {
	for _, name := range []string{"MusicBrainz recording", "MusicBrainz release", "MusicBrainz release track"} {
		for key, values := range j.Proposed.Tags {
			if f, ok := identifierFamily(key); ok && f.group == name && len(values) > 0 {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
				named = named || name == "MusicBrainz recording" && f.same(values, []string{recording})
			}
		}
	}
	return names, named
}

// MissingSingers returns the singers of the match that neither the file nor the
// saved review fields name.
func (j Job) MissingSingers(song *AutoMatchSong) (names []string) {
	if song == nil || j.MatchRefused(song) {
		return nil
	}
	fields := strings.Split(j.Draft["ARTIST"], "\n")
	for _, f := range song.Fields {
		for _, name := range f.Missing {
			if !slices.ContainsFunc(fields, func(v string) bool { return same(v, name) }) {
				names = append(names, name)
			}
		}
	}
	return names
}

// MatchWarnings returns the warnings of the match that a person did not answer:
// the match is not refused, and the saved review fields do not hold its value.
func (j Job) MatchWarnings(song *AutoMatchSong) []string {
	if song == nil || j.MatchRefused(song) {
		return nil
	}
	open := AutoMatchSong{ID: song.ID}
	for _, f := range song.Fields {
		draft, edited := "", false
		if f.Name == "Title" || f.Name == "Artist" {
			draft, edited = j.Draft[strings.ToUpper(f.Name)]
		}
		// The field must keep the singers of the file beside the added ones.
		lines := strings.Split(draft, "\n")
		if edited && f.answeredBy(draft) {
			kinds := titleKinds(lines...)
			if !slices.ContainsFunc(f.Unsaid, func(kind string) bool { return !slices.Contains(kinds, kind) }) {
				continue
			}
			// The match can be a live version with a plain title. The same title in the
			// field says nothing about that, so this part of the warning stays.
			f.State, f.Note, f.Missing = matchFieldSimilar, "", nil
		}
		lost := slices.ContainsFunc(j.Proposed.Tags["ARTIST"], func(name string) bool {
			return !slices.ContainsFunc(lines, func(v string) bool { return same(v, name) })
		})
		if len(f.Missing) > 0 && edited && !lost && len(j.MissingSingers(song)) == 0 {
			f.Note = ""
		}
		open.Fields = append(open.Fields, f)
	}
	return open.Warnings()
}

// answeredBy reports a saved review field that holds the value of the match: one
// of its titles, or all its singers in any order. When in doubt the warning stays,
// because a person can still refuse the match.
func (f AutoMatchField) answeredBy(draft string) bool {
	holds := func(list []string, v string) bool {
		return slices.ContainsFunc(list, func(w string) bool { return same(v, w) })
	}
	lines := strings.Split(draft, "\n")
	if f.Name == "Title" {
		titles := append([]string{f.Match}, f.Values...)
		// "Song (Live)" names the kind that the catalogue has only in its remark.
		return holds(titles, draft) || len(f.Unsaid) > 0 && holds(titles, withoutKind(draft))
	}
	missing := func(v string) bool { return !holds(lines, v) }
	if same(strings.Join(lines, " / "), f.Match) { // The whole credit in one line.
		missing = func(v string) bool { return !strings.Contains(strings.ToLower(f.Match), strings.ToLower(v)) }
	} else if len(lines) != len(f.Values) {
		return false
	}
	return len(f.Values) > 0 && !slices.ContainsFunc(f.Values, missing)
}

// withoutKind removes a last bracket that names only a kind of recording. A
// bracket with a number stays, because it can name another song.
func withoutKind(title string) string {
	title = strings.TrimSpace(title)
	at := bracketText.FindAllStringIndex(title, -1)
	if len(at) == 0 || at[len(at)-1][1] != len(title) {
		return title
	}
	last := title[at[len(at)-1][0]:]
	if len(titleKinds(last)) == 0 || strings.ContainsFunc(last, unicode.IsNumber) {
		return title
	}
	return strings.TrimSpace(strings.TrimSuffix(title, last))
}

// MatchWarning is MatchWarnings as one text for "another ... than the file".
func (j Job) MatchWarning(song *AutoMatchSong) string { return warningText(j.MatchWarnings(song)) }

// currentMatch returns the match that Review shows for the track, or only one of
// the present file content when the match must give a value. Hold s.mu.
func (s *Store) currentMatch(j Job, recording string, present bool) (*AutoMatchSong, error) {
	var token string
	var raw []byte
	changed := errors.New("the match changed; reload the review")
	if err := s.db.QueryRow("SELECT token,body FROM auto_match_results WHERE job=?", j.ID).Scan(&token, &raw); err != nil {
		return nil, changed
	}
	var result AutoMatchResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	result, ok := result.earlier(j, token, "")
	if !ok || present && result.Changed || result.Song.ID != recording {
		return nil, changed
	}
	return result.Song, nil
}

// UseMatchSingers adds the missing singers of the match to the artist field, as
// if the administrator typed them. It approves nothing.
func (s *Store) UseMatchSingers(id int64, rev int, draft map[string]string, recording string) error {
	_, e := s.beginReview(id, rev, draft, func(j *Job) error {
		song, e := s.currentMatch(*j, recording, true)
		if e != nil {
			return e
		}
		if j.FieldPolicies["ARTIST"].Locked {
			return errors.New("the artist field is locked; unlock it first")
		}
		// The submitted field can hold a name that the saved draft does not.
		shown := strings.TrimSpace(j.Shown("ARTIST"))
		var lines []string
		if shown != "" {
			lines = strings.Split(shown, "\n")
		}
		count := len(lines)
		for _, name := range j.MissingSingers(song) {
			if !slices.ContainsFunc(lines, func(v string) bool { return same(v, name) }) {
				lines = append(lines, name)
			}
		}
		if len(lines) == count {
			return errors.New("the artist field already names all singers of the match")
		}
		return j.setDraft(map[string]string{"ARTIST": strings.Join(lines, "\n")})
	})
	return e
}

// RefuseMatch records that the match is another recording, or takes that back.
// Other refusals stay: the matcher can find an earlier recording again.
// It changes no field, identifier or file.
func (s *Store) RefuseMatch(id int64, rev int, draft map[string]string, recording string, refuse bool) error {
	_, e := s.beginReview(id, rev, draft, func(j *Job) error {
		if !refuse {
			if !slices.Contains(j.RefusedRecordings(), recording) {
				return errors.New("this match is not refused; reload the review")
			}
			j.setRefusal(recording, false)
			j.decision = "Match with recording " + recording + " is no longer refused."
			return nil
		}
		if _, e := s.currentMatch(*j, recording, false); e != nil {
			return e
		}
		j.setRefusal(recording, true)
		j.decision = "Match with recording " + recording + " refused in Review. No field, identifier or file changed."
		return nil
	})
	return e
}
