package flow

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// PartialIdentifierCandidates is temporary, unapproved provider evidence.
// Each position is kept separately, even when recordings repeat.
type PartialIdentifierCandidates struct {
	Identifiers  Identifiers
	SourceHash   string
	Revision     int
	ReleaseTitle string
	Positions    []PartialIdentifierPosition
}

type PartialIdentifierPosition struct {
	LayoutPosition
	Checks []Check
}

// partialIdentifierChecks uses only the saved source observations, not draft or
// selected values. Multiple imported aliases or values remain unknown.
func partialIdentifierChecks(j Job, release mbRelease, p LayoutPosition, millis int64) []Check {
	values := map[string]string{}
	shown := map[string]string{}
	metadata := j.matchFields(j.Proposed)
	for _, key := range []string{"DISCNUMBER", "TRACKNUMBER"} {
		aliasOK := true
		value, display, single := arrivalValue(metadata, func(k string) bool {
			if normalized(k) != key {
				return false
			}
			upper := strings.ToUpper(k)
			spaced := strings.TrimSuffix(key, "NUMBER") + " NUMBER"
			underscored := strings.TrimSuffix(key, "NUMBER") + "_NUMBER"
			for i := 0; i < len(k); i++ {
				if k[i] >= 0x80 {
					aliasOK = false
				}
			}
			if upper != key && upper != spaced && upper != underscored {
				aliasOK = false
			}
			return true
		})
		if n, total, valid := position(value); single && aliasOK && valid && n <= 9999 && total <= 9999 {
			values[key] = value
		}
		shown[key] = display
	}
	seconds := j.Duration
	if j.MatchExcluded("DURATION") {
		seconds = 0
	}
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds >= float64(math.MaxInt64-3000)/1000 {
		seconds = 0
	}
	if millis <= 0 || millis > math.MaxInt64-3000 {
		millis = 0
	}
	e := Evidence{Listed: true, Disc: p.Disc, Track: p.Track, Tracks: p.Tracks, Media: len(release.Media), Millis: millis}
	checks := e.Checks(func(key string) string { return values[key] }, seconds)[2:]
	checks[0].Name, checks[0].Ours = "Imported disc", shown["DISCNUMBER"]
	checks[1].Name, checks[1].Ours = "Imported track", shown["TRACKNUMBER"]
	checks[2].Name = "Saved source duration"
	checks[2].Ours, checks[2].Theirs = "Missing or invalid", "Missing or invalid"
	if seconds > 0 {
		checks[2].Ours = fmt.Sprintf("%g seconds", seconds)
	}
	if millis > 0 {
		checks[2].Theirs = fmt.Sprintf("%d milliseconds", millis)
	}
	return checks
}

func partialIdentifiers(m Metadata) (Identifiers, error) {
	var ids Identifiers
	seen := map[string]bool{}
	for key, values := range m.Tags {
		f, ok := identifierFamily(key)
		if !ok {
			continue
		}
		var target *string
		switch f.group {
		case "MusicBrainz release":
			target = &ids.Release
		case "MusicBrainz release track":
			target = &ids.ReleaseTrack
		case "MusicBrainz recording":
			target = &ids.Recording
		default:
			continue
		}
		for i := 0; i < len(key); i++ {
			if key[i] >= 0x80 {
				return Identifiers{}, errors.New("imported MusicBrainz identifier has an ambiguous tag alias")
			}
		}
		switch strings.ToUpper(key) {
		case "MUSICBRAINZ_ALBUMID", "MUSICBRAINZ ALBUM ID",
			"MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ RELEASE TRACK ID",
			"MUSICBRAINZ_TRACKID", "MUSICBRAINZ TRACK ID":
		default:
			return Identifiers{}, errors.New("imported MusicBrainz identifier has an ambiguous tag alias")
		}
		if seen[f.group] || len(values) != 1 {
			return Identifiers{}, errors.New("imported MusicBrainz identifiers have duplicate or ambiguous aliases or values")
		}
		seen[f.group] = true
		value := strings.ToLower(strings.TrimSpace(values[0]))
		if !mbid.MatchString(value) {
			return Identifiers{}, errors.New("an imported MusicBrainz identifier is invalid")
		}
		*target = value
	}
	if ids.Release == "" || (ids.ReleaseTrack == "" && ids.Recording == "") {
		return Identifiers{}, errors.New("a release identifier and a release-track or recording identifier are required")
	}
	return ids, nil
}

// PartialIdentifierInput displays the exact identifiers that a request would use.
func (j Job) PartialIdentifierInput() Identifiers {
	ids, err := partialIdentifiers(j.matchFields(j.Proposed))
	if err != nil {
		return Identifiers{Problem: err.Error()}
	}
	return ids
}

// ReviewPartialIdentifiers requests a complete fresh release layout without
// saving a selection, observation, field decision or approval.
func (s *Store) ReviewPartialIdentifiers(ctx context.Context, id int64, rev int, sourceHash string, consent bool) (PartialIdentifierCandidates, error) {
	var out PartialIdentifierCandidates
	if !consent {
		return out, errors.New("separate consent to request the MusicBrainz release is required")
	}
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && (j.Revision != rev || j.SourceHash == "" || j.SourceHash != sourceHash || !j.CanLookup()) {
		err = errors.New("review or source changed; reload before requesting candidates")
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	var ids Identifiers
	if err == nil {
		ids, err = partialIdentifiers(j.matchFields(j.Proposed))
	}
	s.mu.Unlock()
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error { return s.recheckLookup(id, j) }
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	if err = check(); err != nil {
		return out, err
	}
	release, layout, err := s.MusicBrainz.releaseLayout(ctx, ids.Release)
	if currentErr := check(); currentErr != nil {
		return out, currentErr
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil {
		return out, err
	}
	out = PartialIdentifierCandidates{Identifiers: ids, SourceHash: j.SourceHash, Revision: j.Revision, ReleaseTitle: release.Title}
	millis := make(map[string]int64)
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			if track.Length != nil {
				millis[track.ID] = *track.Length
			}
		}
	}
	for _, position := range layout.Positions {
		if (ids.ReleaseTrack == "" || ids.ReleaseTrack == position.ReleaseTrack) && (ids.Recording == "" || ids.Recording == position.Recording) {
			out.Positions = append(out.Positions, PartialIdentifierPosition{position, partialIdentifierChecks(j, release, position, millis[position.ReleaseTrack])})
		}
	}
	return out, nil
}
