package flow

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ArrivalComparison is display evidence, never saved or passed to Join or approval.
type ArrivalComparison struct {
	ID                  int64
	Source, Explanation string
	Checks              []ArrivalCheck
}

type ArrivalCheck struct {
	Name, Ours, Theirs, Result, Reason string
}

// ArrivalComparisons reads only the explicit association's saved snapshot.
// associate includes nonmembers only after explicit choice. No caller changes
// or transaction changes are needed; templates alone consume this evidence.
func (a Association) ArrivalComparisons() []ArrivalComparison {
	var authority *AcceptedRecordingIdentity
	var inventory map[[2]int]LayoutPosition
	eligible, excluded := 0, 0
	contradictory := false
	if a.Release != 0 {
		for _, j := range a.Tracks {
			if j.Release == nil || j.Release.ID != a.Release || j.State == "replaced" || j.ReplacedBy != 0 {
				continue
			}
			accepted := j.AcceptedRecordingIdentity
			if j.Approved == nil || j.SourceHash == "" || j.ApprovedSourceHash != j.SourceHash || accepted == nil ||
				accepted.Binding.Source != j.Source || accepted.Binding.SourceHash != j.SourceHash || accepted.Binding.SourceSeconds != j.Duration {
				excluded++
				continue
			}
			_, _, discOK := arrivalPosition(*j.Approved, "DISCNUMBER")
			_, _, trackOK := arrivalPosition(*j.Approved, "TRACKNUMBER")
			if !discOK || !trackOK || j.checkPublishedAcceptedEvidence() != nil {
				excluded++
				continue
			}
			eligible++
			layout := accepted.Inspection.Preview.Layout
			if authority == nil {
				authority = accepted
				inventory = make(map[[2]int]LayoutPosition, len(layout.Positions)) // Validated, at most 1000 positions.
				for _, p := range layout.Positions {
					inventory[[2]int{p.Disc, p.Track}] = p
				}
				continue
			}
			prior := authority.Inspection.Preview
			if layout.Release != prior.Layout.Release || layout.Media != prior.Layout.Media || len(layout.Positions) != len(inventory) {
				contradictory = true
			}
			for _, p := range layout.Positions {
				q, ok := inventory[[2]int{p.Disc, p.Track}]
				millis, supplied := accepted.Inspection.Preview.Millis[p.ReleaseTrack]
				priorMillis, priorSupplied := prior.Millis[q.ReleaseTrack]
				if !ok || p.Tracks != q.Tracks || p.ReleaseTrack != q.ReleaseTrack || p.Recording != q.Recording || p.Title != q.Title ||
					supplied != priorSupplied || millis != priorMillis {
					contradictory = true
				}
			}
		}
	}
	problem := ""
	switch {
	case a.Release == 0:
		problem = "No existing release was selected. A newly assembled release supplies no accepted inventory."
	case authority == nil:
		problem = "No current-source approved member supplies a complete valid accepted identity bound to its exact source path and hash."
	case contradictory:
		problem = "Eligible approved peers disagree on the release or complete saved inventory, including supplied lengths. No peer wins."
	}
	// Arrivals are nonmembers, so one member-only occupancy index serves all
	// of them. Keep out-of-inventory positions for the existing Unknown display.
	// Entries cannot exceed the number of members in this loaded snapshot.
	var occupied map[[2]int]int
	uncertain := false
	if problem == "" {
		occupied = make(map[[2]int]int)
		for _, peer := range a.Tracks {
			if peer.Release == nil || peer.Release.ID != a.Release || peer.State == "replaced" || peer.ReplacedBy != 0 {
				continue
			}
			m := peer.Proposed
			if peer.Approved != nil {
				m = *peer.Approved
			}
			d, _, dok := arrivalPosition(m, "DISCNUMBER")
			t, _, tok := arrivalPosition(m, "TRACKNUMBER")
			if !dok || !tok {
				uncertain = true
			} else {
				occupied[[2]int{d, t}]++
			}
		}
	}
	var out []ArrivalComparison
	for _, j := range a.Tracks {
		if j.Release != nil || j.Approved != nil {
			continue
		}
		out = append(out, ArrivalComparison{ID: j.ID, Source: j.Source,
			Explanation: fmt.Sprintf("%d eligible approved member(s); %d member(s) excluded from inventory authority. %s", eligible, excluded, problem),
			Checks:      compareArrival(j, authority, inventory, occupied, uncertain, problem)})
	}
	return out
}

// Repeated aliases remain ambiguous even when their text is identical.
// Display allocation stays bounded independently of raw tag size and count.
func arrivalValue(m Metadata, match func(string) bool) (value, shown string, ok bool) {
	keys, count := 0, 0
	var key string
	for k, values := range m.Tags {
		if match(k) {
			keys++
			count += len(values)
			if len(values) == 1 {
				key, value = k, values[0]
			}
		}
	}
	if keys == 0 {
		return "", "Missing", false
	}
	if keys != 1 || count != 1 {
		return "", fmt.Sprintf("%d tag key(s), %d value(s); one unambiguous value is required", keys, count), false
	}
	return value, fmt.Sprintf("%s: %q", arrivalText(key), arrivalText(value)), true
}

func arrivalText(s string) string {
	if len(s) <= 256 {
		return s
	}
	for i := range s {
		if i >= 256 {
			return s[:i] + "… (display shortened)"
		}
	}
	return s
}

func arrivalPosition(m Metadata, key string) (n, total int, ok bool) {
	value, _, single := arrivalValue(m, func(k string) bool { return normalized(k) == key })
	if !single {
		return 0, 0, false
	}
	return position(value)
}

func compareArrival(j Job, accepted *AcceptedRecordingIdentity, inventory map[[2]int]LayoutPosition, occupancy map[[2]int]int, uncertain bool, problem string) []ArrivalCheck {
	checks := make([]ArrivalCheck, 0, 7)
	add := func(name, ours, theirs string, known, agrees bool, reason string) {
		result := "unknown"
		if problem != "" {
			theirs, reason = "Unknown", problem
		} else if known {
			result = "conflicts"
			if agrees {
				result = "agrees"
			}
		}
		checks = append(checks, ArrivalCheck{name, ours, theirs, result, reason})
	}
	disc, discs, discOK := arrivalPosition(j.Proposed, "DISCNUMBER")
	track, tracks, trackOK := arrivalPosition(j.Proposed, "TRACKNUMBER")
	p, listed := inventory[[2]int{disc, track}]
	listed = listed && discOK && trackOK
	release, media := "", 0
	if accepted != nil {
		release, media = accepted.Binding.Release, accepted.Binding.Media
	}
	identifier := func(name, family, theirs string, known bool) {
		value, shown, single := arrivalValue(j.Proposed, func(k string) bool {
			f, ok := identifierFamily(k)
			return ok && f.name == family
		})
		value = strings.TrimSpace(value)
		valid := single && len(value) == 36
		if valid {
			value = strings.ToLower(value)
			valid = mbid.MatchString(value)
		}
		reason := "Saved imported identifier only; agreement does not verify identity or permit embedding."
		if !valid {
			reason = "Imported identifier is missing, malformed, repeated or multi-valued."
		} else if !known {
			reason = "A unique valid imported position in the accepted inventory is required."
		}
		add(name, shown, theirs, valid && known, value == theirs, reason)
	}
	identifier("Imported release identifier", "MusicBrainz release", release, accepted != nil)
	for _, f := range []struct {
		name, key string
		total     int
		valid     bool
	}{
		{"Imported disc and total", "DISCNUMBER", discs, discOK},
		{"Imported track and total", "TRACKNUMBER", tracks, trackOK && discOK},
	} {
		_, shown, _ := arrivalValue(j.Proposed, func(k string) bool { return normalized(k) == f.key })
		known, same := false, false
		theirs, reason := "Unknown", "Position or total is missing, malformed, repeated or multi-valued."
		if f.valid && accepted != nil {
			if f.key == "DISCNUMBER" {
				theirs = fmt.Sprintf("%d medium/media; imported disc must be listed", media)
				known, same = disc > media || f.total != 0, disc <= media && f.total == media
			} else if listed {
				theirs = fmt.Sprintf("%d/%d on disc %d", p.Track, p.Tracks, p.Disc)
				known, same = f.total != 0, track == p.Track && f.total == p.Tracks
			} else if disc > media || discOK && trackOK && !listed {
				theirs, known = "Position not listed in the complete accepted inventory", true
			}
			if known {
				reason = "Compare only the saved imported position and total; this is not edition membership evidence."
			}
		}
		add(f.name, shown, theirs, known, same, reason)
	}
	identifier("Imported release-track identifier", "MusicBrainz release track", p.ReleaseTrack, listed)
	identifier("Imported recording identifier", "MusicBrainz recording", p.Recording, listed)
	millis := int64(0)
	if accepted != nil && listed {
		millis = accepted.Inspection.Preview.Millis[p.ReleaseTrack]
	}
	lengthKnown := listed && millis > 0 && j.Duration > 0 && !math.IsNaN(j.Duration) && !math.IsInf(j.Duration, 0)
	theirs := "Unknown catalogued length"
	if millis > 0 {
		theirs = strconv.FormatInt(millis, 10) + " milliseconds"
	}
	add("Measured length at imported position", strconv.FormatFloat(j.Duration, 'g', -1, 64)+" seconds (saved measurement)", theirs,
		lengthKnown, durationWithin(millis, j.Duration, 3000), "Known lengths use the inclusive 3000-millisecond rule, without rounding. Missing or invalid lengths stay Unknown.")
	occupied := occupancy[[2]int{disc, track}]
	add("Position occupied by another member", fmt.Sprintf("Disc %d, track %d", disc, track), fmt.Sprintf("%d non-replaced member(s) at this saved position", occupied),
		listed && (occupied > 0 || !uncertain), occupied == 0, "Uses saved approved positions, or imported positions for unapproved members. An ambiguous member position prevents a free-position agreement.")
	return checks
}
