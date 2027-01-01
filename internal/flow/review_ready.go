package flow

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MissingValues names the core fields that have no value yet. Review shows the
// file name as the title of a song without one.
func (j Job) MissingValues() (keys []string) {
	for _, k := range Core {
		if strings.TrimSpace(j.Shown(k)) == "" && !(k == "TITLE" && j.titleFromFile()) {
			keys = append(keys, k)
		}
	}
	return keys
}

func (j Job) titleFromFile() bool {
	_, drafted := j.Draft["TITLE"]
	name := path.Base(j.Source)
	name = strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name)))
	return !drafted && !j.FieldPolicies["TITLE"].Locked && j.CanLookup() && j.Source != "" && name != "" && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// NeedsCheck reports that Review shows an open point that comes from the saved
// review itself: an earlier approval, a conflict, a date in the future, or a draft
// without a decision.
// It can also report one that is settled, but it never leaves out an open one.
func (j Job) NeedsCheck(now time.Time) bool {
	c := j.DraftCoverArt
	return j.Approved != nil && (j.Fresh() || j.SourceChanged()) || j.ReviewSteps.ChooseITunes || j.ReviewSteps.InspectRelease || j.FutureDate(now) != "" ||
		j.DraftInstrumental != nil || len(j.DraftEditionReuse) > 0 ||
		j.DraftClassification != nil && j.DraftClassification.AcceptConsent.IsZero() ||
		j.DraftRecordingGenre != nil && j.DraftGenreResolution == nil ||
		c != nil && c.Source == j.Source && c.SourceHash == j.SourceHash && (c.Status != "staged" || c.EmbedSHA256 != c.SHA256) ||
		slices.ContainsFunc(j.IdentifierTags(), func(t IdentifierTag) bool { return t.Designated == "" && t.Conflict != "" }) ||
		slices.ContainsFunc(j.OptionalTags(), func(t OptionalTag) bool { return t.Blocked == "" && t.Conflict != "" })
}

// SeveralCandidates reports that a person must choose. Beside a match, one
// candidate of each service is no question.
func SeveralCandidates(keys []string, match bool) bool {
	if !match {
		return len(keys) > 0
	}
	seen := map[string]bool{}
	return slices.ContainsFunc(keys, func(key string) bool {
		provider, _, _ := strings.Cut(key, ":")
		again := seen[provider]
		seen[provider] = true
		return again
	})
}

// openNeeds are what a song still needs when its match agrees with the file.
type openNeeds struct{ choice, several, missing, check bool }

func (item ReviewListItem) openNeeds() openNeeds {
	return openNeeds{choice: item.Choice != ReviewChoice{}, missing: len(item.Missing) > 0, check: item.Check}
}

// bits is the form of the needs in review_list, without several.
func (n openNeeds) bits() (bits int) {
	for i, need := range []bool{n.choice, n.missing, n.check} {
		if need {
			bits |= 1 << i
		}
	}
	return bits
}

func (n *openNeeds) setBits(bits int) {
	n.choice, n.missing, n.check = bits&1 != 0, bits&2 != 0, bits&4 != 0
}

// reason is the only rule for a song with an agreeing match. Only a song that
// needs nothing is ready.
func (n openNeeds) reason() string {
	switch {
	case n.choice, n.several:
		return ReasonManual
	case n.missing:
		return ReasonValue
	case n.check:
		return ReasonManual
	}
	return ReasonReady
}

// ReviewReason says why the song waits for a person. It is empty when it does not.
func (s *Store) ReviewReason(id int64) (string, error) {
	places, err := s.reviewPlaces()
	if i := slices.IndexFunc(places, func(p songPlace) bool { return p.id == id }); err == nil && i >= 0 {
		return places[i].reason, nil
	}
	return "", err
}

// NextInGroup returns the next older song that waits for the same reason as the
// song id did, then the newest one of that group. Without one it follows
// NextReviewID, or with skip the next group of the Review page. group is the
// reason of the song that it returns.
func (s *Store) NextInGroup(ctx context.Context, id int64, reason string, skip bool) (next int64, group string, err error) {
	places, err := s.reviewPlaces()
	if err != nil {
		return 0, "", err
	}
	first := func(reason string, before int64) int64 {
		for _, p := range places {
			if p.reason == reason && p.id != id && (before == 0 || p.id < before) {
				return p.id
			}
		}
		return 0
	}
	if at := slices.Index(ReviewReasons, reason); at >= 0 {
		if next = first(reason, id); next != 0 {
			return next, reason, nil
		}
		groups := []string{reason}
		if skip {
			groups = append(slices.Clone(ReviewReasons[at+1:]), ReviewReasons[:at+1]...)
		}
		for _, group := range groups {
			if next = first(group, 0); next != 0 {
				return next, group, nil
			}
		}
		if skip {
			return 0, "", nil
		}
	}
	if skip {
		next, err = s.SkipReviewID(ctx, id)
	} else {
		next, err = s.NextReviewID(ctx, id)
	}
	if i := slices.IndexFunc(places, func(p songPlace) bool { return p.id == next }); i >= 0 {
		group = places[i].reason
	}
	return next, group, err
}

func (s *Store) reviewPlaces() ([]songPlace, error) {
	if err := s.refreshSongPlaces(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return readSongPlaces(s.db)
}
