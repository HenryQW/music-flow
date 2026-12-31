package web

import (
	"fmt"
	"slices"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

type wait struct {
	Name, Sign, Headline, Text string
	Also                       string
}

type waitKind struct {
	name, sign string
	holds      func(Page) bool
	say        func(Page) (headline, text string)
}

var waitKinds = []waitKind{
	{"identity", "icon-warning", func(p Page) bool { return p.undecidedSource() && !p.Job.WrongMatch },
		says("The source file changed after you approved this song", "Decide first: is it still the same recording and edition?")},
	{"wrong", "icon-warning", Page.undecidedSource,
		says("You said that the approved match is wrong", "Compare the rejected approval with the tags of the file, and record the evidence for the right one.")},
	{"different", "icon-match", Page.OtherIdentity,
		says("You review this file as another recording or edition", "The values below start from the new file. Nothing is approved.")},
	{"refused", "icon-match", func(p Page) bool { return p.MatchRefused },
		says("You refused this match", "It gives no warning now, and no value changed.")},
	{"content", "icon-warning", func(p Page) bool { return p.AutoMatch.Changed },
		says("The match belongs to earlier content of this file", "It is no proof for the present file. It stays here only until a new search succeeds.")},
	{"differs", "icon-warning", func(p Page) bool { return p.MatchWarning != "" }, func(p Page) (string, string) {
		if p.MatchWarning != "list of singers" || len(p.MissingSingers) == 0 {
			return "The match has another " + p.MatchWarning + " than your file", differsText
		}
		headline := "The match names a singer that your file does not have"
		if len(p.MissingSingers) > 1 {
			headline = "The match names singers that your file does not have"
		}
		return headline, "It can be the same recording with a missing name in your file. It can also be another recording."
	}},
	{"stopped", "icon-search", func(p Page) bool { return p.AutoMatch.Stopped }, func(p Page) (string, string) {
		if p.AutoMatch.Song != nil {
			return "The search stopped after three attempts", "The earlier match and its warnings stay until a new search succeeds."
		}
		return "The search stopped after three attempts", "No match is known."
	}},
	{"off", "icon-search", func(p Page) bool { return p.AutoMatch.Status == "retry" && p.AutoMatchOff },
		says("The search was interrupted", "")},
	{"later", "status-searching", func(p Page) bool { return p.AutoMatch.Status == "retry" }, says("The search will run again by itself", "")},
	{"waiting", "status-searching", func(p Page) bool { return p.AutoMatch.Waiting }, says("The search waits or runs now", "")},
	{"chosen", "icon-match", Page.HasChoice, says("You chose a match. Check the values, then approve.", "")},
	{"choose", "icon-match", Page.severalMatches, func(p Page) (string, string) {
		text := p.FileLine() + " The app cannot tell which recording it is. Listen, or compare the album."
		if len(p.AutoChoices) == 1 {
			return "One match is possible. Is it your file?", text
		}
		return fmt.Sprintf("%d matches are possible. Which one is your file?", len(p.AutoChoices)), text
	}},
	{"none", "icon-match", func(p Page) bool { return p.AutoMatch.Status == "exhausted" && len(p.AutoChoices) == 0 },
		says("The search found no match", "Search with other words, or enter the values by hand.")},
	{"match", "status-review", Page.HasMatch, says("A match was found, without a warning", "Compare the values, then approve. The edition is not verified.")},
	{"batch", "status-queued", Page.SavedForBatch, says("Its review is saved for the batch selection", "")},
	{"manual", "icon-match", func(Page) bool { return true }, says("This song needs a match or a check by hand", "")},
}

const differsText = "It can be another song, singer or version. It can also be another spelling or a wrong tag. Compare the values before you approve."

func says(headline, text string) func(Page) (string, string) {
	return func(Page) (string, string) { return headline, text }
}

func (p Page) Why() wait {
	if p.AutoMatchUnavailable {
		p.AutoMatch, p.AutoChoices, p.MatchWarning, p.MatchRefused = flow.AutoMatchResult{}, nil, "", false
	}
	first := slices.IndexFunc(waitKinds, func(k waitKind) bool { return k.holds(p) })
	w := wait{Name: waitKinds[first].name, Sign: waitKinds[first].sign}
	w.Headline, w.Text = waitKinds[first].say(p)
	state := slices.IndexFunc(waitKinds, func(k waitKind) bool {
		return slices.Contains([]string{"stopped", "off", "later", "none"}, k.name) && k.holds(p)
	})
	if state > first {
		headline, _ := waitKinds[state].say(p)
		w.Also = headline + "."
	}
	return w
}

func (p Page) undecidedSource() bool { return p.Job.SourceChanged() && !p.Job.Fresh() }

func (p Page) OtherIdentity() bool { return p.Job.Approved != nil && p.Job.Fresh() }

func (p Page) Editor() bool {
	return p.Job.State == "review" && (!p.Job.WrongMatch || p.Job.Fresh())
}

func (p Page) HasChoice() bool {
	return p.Job.Selection() != nil || p.Job.RecordingObservation() != nil
}

func (p Page) SavedForBatch() bool { return p.Job.HasSavedInitialReview() }

func (p Page) SearchFirst() bool {
	return p.Job.CanLookup() && !p.HasMatch() && !p.HasChoice() && len(p.AutoChoices) == 0 && !p.AutoMatch.Stopped
}

func (p Page) severalMatches() bool {
	if !p.HasMatch() {
		return len(p.AutoChoices) > 0
	}
	seen := map[string]bool{}
	return slices.ContainsFunc(p.AutoChoices, func(c flow.AutoMatchChoice) bool {
		provider, _, _ := strings.Cut(c.Key, ":")
		again := seen[provider]
		seen[provider] = true
		return again
	})
}

func (p Page) FileLine() string {
	tag := func(key, missing string) string {
		if v := strings.Join(p.Job.Proposed.Tags[key], " / "); v != "" {
			return v
		}
		return missing
	}
	length, album := "length unknown", tag("ALBUM", "")
	if p.Job.Duration > 0 {
		length = clock(int64(p.Job.Duration * 1000))
	}
	if album = "album " + album; album == "album " {
		album = "album missing"
	}
	return fmt.Sprintf("Your file: %s, %s, %s.", tag("TITLE", "title missing"), length, album)
}

func (p Page) Place() jobRow { return jobRow{State: p.Job.State} }

func (p Page) IdentifierConflict() bool {
	return slices.ContainsFunc(p.Job.IdentifierTags(), func(t flow.IdentifierTag) bool {
		return t.Designated == "" && t.Conflict != "" && p.Decisions[t.Key] == ""
	}) || slices.ContainsFunc(p.Job.OptionalTags(), func(t flow.OptionalTag) bool {
		return t.Blocked == "" && t.Conflict != "" && p.Designations[t.Key] == ""
	})
}

func (p Page) DateMissing() bool {
	return p.Job.CanReviewFirstDate() && p.Job.DraftDate == nil && len(p.Job.FirstDateTags()) == 0
}

type openPoint struct{ Name, Text, Link, Do, After string }

func (p Page) ReadyToApprove() bool { return len(p.OpenPoints()) == 0 }

// OpenPoints lists what is open before the approval. In doubt a point is open. A
// song with an open point can still be approved, but the page does not lead there.
func (p Page) OpenPoints() (open []openPoint) {
	const first = " before you approve."
	const match = "#auto-match-outcome"
	j, m := p.Job, p.AutoMatch
	add := func(holds bool, name, text, link, do, after string) {
		if holds {
			open = append(open, openPoint{name, text, link, do, after})
		}
	}
	undecided, other, chosen := p.undecidedSource(), p.OtherIdentity(), p.HasChoice()
	add(p.Error != "", "error", "The last action was not completed.", "#main", "Read the message at the top", first)
	add(undecided, "source", "The source file changed after you approved this song.", "#identity", "Decide whether it is still the same recording and edition", first)
	add(other, "other", "You review this file as another recording or edition.", "#metadata", "Compare the values with the release", first)
	add(p.AutoMatchUnavailable, "unavailable", "The app cannot read the matching results for this song.", match, "Look at what is known", first)

	compare := "Compare them or refuse the match"
	if len(p.MissingSingers) > 0 {
		compare = "Compare them, add the missing singer or refuse the match"
	}
	add(p.MatchWarning != "", "differs", "The match has another "+p.MatchWarning+" than the file. Approve publishes the values in the fields, not those of the match.", match, compare, first)
	add(p.MatchRefused && chosen, "refused", "You refused the match of the search.", "#chosen-candidates", "Make sure that the candidate that you chose is the recording in the file", first)
	add(p.MatchRefused && !chosen, "refused", "You refused the match. No match confirms these values.", "#metadata", "Compare them with the release", first)
	add(m.Changed && !p.MatchRefused, "content", "The match on this page belongs to earlier content of the file. It is no proof for the present file.", match, "Look at the match", first)
	add(m.Failed != "" || m.Stopped && p.HasMatch(), "failed", "The last search failed, so the match on this page is an earlier one.", match, "Look at the search", first)
	add(m.Waiting, "waiting", "A search for this song waits or runs now. It can change the match.", fmt.Sprintf("/review?id=%d", j.ID), "Load this page again", " to see its result.")

	unmatched := !p.HasMatch() && !chosen && !p.MatchRefused && !m.Changed && !undecided && !other
	add(unmatched && j.Approved == nil, "unmatched", "No match confirms these values.", "#metadata", "Compare them with the release", first)
	add(unmatched && j.Approved != nil, "unmatched", "You approved this song before, and this page shows no match for it.", "#metadata", "Compare the values with the release", first)
	add(p.HasMatch() && !chosen && p.severalMatches(), "several", fmt.Sprintf("%d matches are possible, and you chose none.", len(p.AutoChoices)), "#match", "Compare them with your file", first)
	p.choicePoints(add)

	add(j.ReviewSteps.ChooseITunes, "steps", "The iTunes choice was cleared.", "#lookup", "Choose the iTunes candidate again", first)
	add(j.ReviewSteps.InspectRelease, "steps", "The release inspection was cleared.", "#recording-search", "Inspect the release again", first)
	for _, f := range p.Fields {
		add(strings.TrimSpace(f.Proposed) == "", "missing", f.Label+" is missing.", "#field-"+f.Key, "Enter the value", first)
	}
	add(p.IdentifierConflict(), "identifiers", "The evidence for an identifier conflicts.", "#identifiers", "Decide about it", first)
	if p.FutureDate != "" {
		link, do, after := "#metadata", "Correct it first when it is wrong", "."
		if j.DateFromITunes() {
			link, do = fmt.Sprintf("/review/itunes-date?id=%d", j.ID), "Discard that choice or resolve the date sources again"
			after = " when it is wrong. It comes from the iTunes collection that you chose."
		} else if j.CanReviewFirstDate() {
			link, do, after = "#review-date", "Enter the right date", " when it is wrong."
		}
		add(true, "date", "The release date "+p.FutureDate+" is in the future. Approval publishes this date.", link, do, after)
	}
	add(j.DraftInstrumental != nil, "instrumental", "An earlier instrumental draft is not approved.", "#instrumental-draft-title", "Discard it", first)
	add(len(j.DraftEditionReuse) > 0 && !other && strings.TrimSpace(p.Note) == "", "edition", "The edition-only reuse needs evidence for this song.", "#edition-recording-evidence", "Write the recording or performance evidence", first)
	add(j.DraftClassification != nil && j.DraftClassification.AcceptConsent.IsZero(), "classification", "The classification draft has no acceptance consent.", "#classification-draft", "Accept or discard it", first)
	add(j.DraftRecordingGenre != nil && j.DraftGenreResolution == nil, "genre", "The saved MusicBrainz genre has no reviewed source.", "#genre-review", "Review the source priority", first)
	if c := j.DraftCoverArt; c != nil && c.Source == j.Source && c.SourceHash == j.SourceHash && j.Fresh() {
		link := fmt.Sprintf("/review/recordings/cover-art?id=%d", j.ID)
		add(c.Status != "staged", "cover", "Discard or finish the image request before approval.", link, "Review image and evidence", ".")
		add(c.Status == "staged" && c.EmbedSHA256 != c.SHA256, "cover", "Authorize embedding this exact image before approval.", link, "Review image and evidence", ".")
	}
	return open
}

func (p Page) choicePoints(add func(holds bool, name, text, link, do, after string)) {
	const first = " before you approve."
	const check = "Check that this is the same recording and edit"
	itunes, recording := p.Job.Selection(), p.Job.RecordingObservation()
	if itunes != nil {
		add(gap(itunes.Millis, p.Job.Duration) != "", "length", "The chosen iTunes candidate has another length than your file.", "#candidate-check", check, first)
		add(itunes.Listed < itunes.Total, "listed", "The storefront does not list all tracks of the chosen release.", "#candidate-check", "Check the edition", first)
		add(len(p.ITunesFieldLabels) > 0, "values", "The chosen iTunes candidate has other values: "+strings.Join(p.ITunesFieldLabels, ", ")+".", "#metadata", "Compare them with the fields", first)
	}
	if recording != nil && recording.Result.Millis != nil {
		add(gap(*recording.Result.Millis, p.Job.Duration) != "", "length", "The chosen MusicBrainz recording has another length than your file.", "#chosen-candidates", check, first)
	}
	add(itunes != nil && recording != nil, "both", "Two candidates are chosen.", "#chosen-candidates", "Make sure that both are the recording in the file", first)
	for _, c := range p.AutoChoices {
		if !c.Chosen {
			continue
		}
		var notes []string
		for _, note := range []string{c.Kind, c.Singers} {
			if note != "" {
				notes = append(notes, note)
			}
		}
		if c.TitleState == "differs" {
			notes = append(notes, "another title")
		}
		if c.ArtistState == "differs" {
			notes = append(notes, "another artist")
		}
		add(len(notes) > 0, "choice", "The chosen "+c.Provider+" candidate differs from your file: "+strings.Join(notes, ", ")+".", "#match", "Compare it with the others", first)
	}
}

func (p Page) ExtraState() string {
	j := p.Job
	var set []string
	for _, v := range []struct {
		name string
		ok   bool
	}{
		{"lyrics", j.ChosenLyrics != nil}, {"date", j.DraftDate != nil}, {"genre", j.DraftGenre != nil || j.DraftRecordingGenre != nil}, {"release values", j.DraftRelease != nil},
		{"credits", j.DraftRelationships != nil}, {"classification", j.DraftClassification != nil}, {"classical mapping", j.DraftClassical != nil},
	} {
		if v.ok {
			set = append(set, v.name)
		}
	}
	if len(set) == 0 {
		return "nothing chosen"
	}
	return "saved, not approved: " + strings.Join(set, ", ")
}

const (
	originFile = "From the file"
	originHand = "By hand"
)

func originSign(origin string) string {
	switch {
	case strings.Contains(origin, "MusicBrainz"):
		return "musicbrainz"
	case strings.Contains(origin, "iTunes"):
		return "itunes"
	case origin == originHand:
		return "hand"
	case strings.Contains(origin, "file"):
		return "file"
	}
	return "saved"
}

type reviewGroup struct {
	Reason, ID, Title string
	Rows              []jobRow
}

var reviewGroupNames = map[string][2]string{
	flow.ReasonReady:   {"matched-title", "Ready to approve"},
	flow.ReasonDiffers: {"match-differs", "Match differs"},
	flow.ReasonManual:  {"manual-review", "Needs a match or a check by hand"},
	flow.ReasonStopped: {"interrupted-matches", "Search stopped"},
	flow.ReasonBatch:   {"batch-review", "Saved for the batch selection"},
}

func (p Page) ReviewGroups() (groups []reviewGroup) {
	for _, reason := range flow.ReviewReasons {
		g := reviewGroup{Reason: reason, ID: reviewGroupNames[reason][0], Title: reviewGroupNames[reason][1]}
		for _, r := range p.JobRows {
			if r.Reason == reason {
				g.Rows = append(g.Rows, r)
			}
		}
		if len(g.Rows) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

func (r jobRow) ReviewAction() songAction {
	if r.SavedInitial {
		return songAction{jobRow: r, Action: "select-batch"}
	}
	return songAction{jobRow: r, Action: "review"}
}

func (r jobRow) ReviewAlone() songAction { return songAction{jobRow: r, Action: "review"} }
