package web

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

type wait struct {
	Name, Sign, Headline, Text string
	Also                       string
	Chosen                     string // what a choice does, when the headline says another thing
}

type waitKind struct {
	name, sign string
	holds      func(Page) bool
	say        func(Page) (headline, text string)
}

var waitKinds = []waitKind{
	{"identity", "icon-warning", func(p Page) bool { return p.undecidedSource() && !p.Job.WrongMatch },
		says("The source file changed after you approved this song", "Decide first: is it still the same recording and edition? The published copy stays unchanged until you approve a replacement and the app has checked it.")},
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
	{"failed", "icon-search", func(p Page) bool { return p.HasMatch() && p.AutoMatch.Failed != "" },
		says("The last search failed", "The earlier match and its warnings stay until a new search succeeds.")},
	{"chosen", "icon-match", Page.HasChoice, func(p Page) (string, string) { return choiceWords(p.Job.ReviewChoice()) }},
	{"choose", "icon-match", func(p Page) bool { return p.candidatesAre("choose") }, func(p Page) (string, string) {
		_, headline := p.candidates().headline()
		return headline, p.FileLine() + " The app cannot tell which recording it is. Listen, or compare the album."
	}},
	{"none", "icon-match", func(p Page) bool { return p.AutoMatch.Status == "exhausted" && len(p.AutoChoices) == 0 }, says(noMatch, "")},
	{"value", "icon-edit", func(p Page) bool { return p.HasMatch() && len(p.missing()) > 0 }, func(p Page) (string, string) {
		return missingWords(p.missing()), "A match was found, without a warning."
	}},
	{"match", "status-review", Page.HasMatch, func(p Page) (string, string) {
		if !p.ReadyToApprove() {
			return "A match was found, without a warning", "Look at the open points beside Approve first."
		}
		return "A match was found, without a warning", "Compare the values, then approve."
	}},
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
		return slices.Contains([]string{"stopped", "off", "later", "none"}, k.name) && k.holds(p) && (k.name != "none" || !p.HasChoice())
	})
	if state > first {
		headline, _ := waitKinds[state].say(p)
		w.Also = headline + "."
	}
	if w.Name != "chosen" && p.HasChoice() {
		headline, text := choiceWords(p.Job.ReviewChoice())
		w.Chosen = headline + " " + text
	}
	return w
}

// missing names the values that a person must enter.
func (p Page) missing() (labels []string) {
	for _, f := range p.Fields {
		if f.missing() {
			labels = append(labels, f.Label)
		}
	}
	return labels
}

func (f Field) missing() bool { return strings.TrimSpace(f.Proposed) == "" }

// missingWords has a copy in app.js, which follows the input.
func missingWords(labels []string) string {
	if len(labels) < 2 {
		return strings.Join(labels, "") + " is missing"
	}
	last := len(labels) - 1
	return strings.Join(labels[:last], ", ") + " and " + labels[last] + " are missing"
}

// MissingLine names the missing values, or nothing.
func (p Page) MissingLine() string {
	if labels := p.missing(); len(labels) > 0 {
		return missingWords(labels)
	}
	return ""
}

// OthersOpen reports open points that a value does not close.
func (p Page) OthersOpen() bool {
	return slices.ContainsFunc(p.OpenPoints(), func(o openPoint) bool { return o.Name != "missing" })
}

// FirstMissing is the field that the link beside the missing values opens.
func (p Page) FirstMissing() Field {
	if i := slices.IndexFunc(p.Fields, Field.missing); i >= 0 {
		return p.Fields[i]
	}
	return Field{}
}

func (p Page) undecidedSource() bool { return p.Job.SourceChanged() && !p.Job.Fresh() }

func (p Page) OtherIdentity() bool { return p.Job.Approved != nil && p.Job.Fresh() }

func (p Page) Editor() bool {
	return p.Job.State == "review" && (!p.Job.WrongMatch || p.Job.Fresh())
}

func (p Page) HasChoice() bool { return p.Job.ReviewChoice() != flow.ReviewChoice{} }

// candidates is what a song has to choose from. The page of the song and its row
// in a list take the words from here, so that they cannot say different things.
type candidates struct {
	choice   flow.ReviewChoice
	keys     []string
	match    bool // The search has a match that can belong to the file.
	finished bool // The search ended without one.
}

func (p Page) candidates() candidates {
	c := candidates{choice: p.Job.ReviewChoice(), match: p.HasMatch(), finished: p.AutoMatch.Status == "exhausted"}
	for _, choice := range p.AutoChoices {
		c.keys = append(c.keys, choice.Key)
	}
	return c
}

func (r jobRow) candidates() candidates {
	c := candidates{choice: r.Choice, match: r.MatchState == "matched" || r.MatchState == "kept", finished: r.MatchState == "exhausted"}
	if c.match || c.finished {
		c.keys = r.SearchCandidates
	}
	return c
}

const noMatch = "The search found no match"

// headline names the state "chosen", "choose" or "none", or nothing when the
// candidates are not what the song waits for.
func (c candidates) headline() (state, headline string) {
	switch {
	case c.choice != flow.ReviewChoice{}:
		headline, _ = choiceWords(c.choice)
		return "chosen", headline
	case flow.SeveralCandidates(c.keys, c.match) && len(c.keys) == 1:
		return "choose", "One match is possible. Is it your file?"
	case flow.SeveralCandidates(c.keys, c.match):
		return "choose", fmt.Sprintf("%d matches are possible. Which one is your file?", len(c.keys))
	case c.finished:
		return "none", noMatch
	}
	return "", ""
}

// choiceWords says what a choice does now and at the approval.
func choiceWords(c flow.ReviewChoice) (headline, text string) {
	switch {
	case c.ITunes && c.Identity:
		return "You chose an iTunes match and a MusicBrainz match.", "They change no value. Approve saves the iTunes choice as evidence, and the reviewed identity of the MusicBrainz match."
	case c.ITunes && c.MusicBrainz:
		return "You chose an iTunes match and a MusicBrainz match.", "They change no value. Approve saves the iTunes choice as evidence. It does not use the MusicBrainz match, because its identity is not reviewed."
	case c.ITunes:
		return "You chose an iTunes match. It changes no value.", "Approve saves this choice as evidence, and publishes the values in the fields. Compare them first."
	case c.Identity:
		return "You chose a MusicBrainz match and reviewed its identity.", "It changes no value. Approve saves this identity, and publishes the values in the fields. Compare them first."
	}
	return "You chose a MusicBrainz match. The approval does not use it.", "Its identity is not reviewed, and it changes no value. Review its identity, or approve the values in the fields without it."
}

// SearchSummary is the saved sentence about the search, without the parts that the
// page says at the headline and beside the link to the match.
func (p Page) SearchSummary() string {
	summary, edition := strings.CutSuffix(p.AutoMatch.Summary, "; the edition remains unverified.")
	if !edition {
		return strings.TrimSpace(strings.TrimPrefix(summary, "Search alternatives exhausted; review the candidate evidence."))
	}
	if p.AutoMatch.Song != nil || p.AutoMatch.Status == "exhausted" {
		return ""
	}
	return summary + "."
}

// EditionNamed reports that the comparison with the match already says that nobody
// checked the edition.
func (p Page) EditionNamed() bool { return p.AutoMatch.Song != nil && !p.AutoMatchUnavailable }

// UnsavedInput reports that this page shows text of a person that is not saved, as
// after an action that failed. Without it, only the browser knows of changes.
func (p Page) UnsavedInput() bool {
	if p.UnsavedEdits {
		return true
	}
	saved := Page{Job: p.Job, Fields: fields(p.Job, nil), Note: currentReviewNote(p.Job)}
	if o := p.Job.RecordingObservation(); o != nil {
		saved.RecordingRelease = o.Inspection.Release
	}
	savedInitialInputs(p.Job, &saved)
	if p.Job.CanLookup() {
		prefillReviewEvidence(&saved)
	}
	inputs := func(p Page) (texts []string) {
		for _, f := range p.Fields {
			texts = append(texts, f.Proposed)
		}
		texts = append(texts, p.Note, p.TitleNote, p.ITunesTitleNote, p.ITunesArtistNote, p.ClassificationReference, p.ClassificationNote, p.RelationshipNote,
			p.EvidenceNote, p.RecordingRelease, p.RecordingIdentityNote, p.RecordingEditionReference, p.RecordingInventoryNote)
		for i, text := range texts {
			texts[i] = strings.ReplaceAll(text, "\r\n", "\n")
		}
		return texts
	}
	if preview := p.Job.SearchVariantPreview; preview != nil && p.Error == "" {
		return false // The preview keeps the text.
	}
	return !slices.Equal(inputs(p), inputs(saved))
}

// ControlsSet names the values of this song that are locked or out of the search.
func (p Page) ControlsSet() string {
	var locked, out []string
	for _, f := range slices.Concat(p.Fields, p.ExtraPolicyFields) {
		if f.Policy.Locked {
			locked = append(locked, f.Label)
		}
		if f.Policy.ExcludeMatch {
			out = append(out, f.Label)
		}
	}
	var set []string
	if len(locked) > 0 {
		set = append(set, "locked: "+strings.Join(locked, ", "))
	}
	if len(out) > 0 {
		set = append(set, "out of the search: "+strings.Join(out, ", "))
	}
	if len(set) == 0 {
		return "nothing set for this song"
	}
	return strings.Join(set, "; ")
}

func (p Page) SavedForBatch() bool { return p.Job.HasSavedInitialReview() }

func (p Page) SearchFirst() bool {
	return p.Job.CanLookup() && !p.HasMatch() && !p.HasChoice() && len(p.AutoChoices) == 0 && !p.AutoMatch.Stopped
}

func (p Page) candidatesAre(state string) bool {
	found, _ := p.candidates().headline()
	return found == state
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

type openPoint struct {
	Name, Text, Link, Do, After string
	Key                         string   // the field of a value
	Agrees                      []string // the values of the field that close the point
	Closed                      bool     // The value is right. The page keeps the point for when a person changes it.
}

// approvalRefusal says in plain words which damaged record stops an approval.
func approvalRefusal(err error) string {
	var record *flow.UnreadableRecordError
	if !errors.As(err, &record) {
		return err.Error()
	}
	log.Printf("approval refused: saved job %d: %v", record.ID, record.Err)
	return fmt.Sprintf("This song is not approved, and nothing changed. The app cannot use the saved record of %q (saved job %d). It must read the record of every song to know which songs belong to the same release. Keep a copy of the database before you repair or replace that record. Then approve this song again. The service log names the cause.", record.Source, record.ID)
}

func (p Page) ReadyToApprove() bool { return len(p.OpenPoints()) == 0 }

// OpenPoints lists what is open before the approval. In doubt a point is open. A
// song with an open point can still be approved, but the page does not lead there.
func (p Page) OpenPoints() []openPoint {
	return slices.DeleteFunc(p.ApprovalPoints(), func(o openPoint) bool { return o.Closed })
}

// ApprovalPoints are the open points, and one closed point for each value that is there.
func (p Page) ApprovalPoints() (open []openPoint) {
	const first = " before you approve."
	const match = "#auto-match-outcome"
	j, m := p.Job, p.AutoMatch
	add := func(holds bool, name, text, link, do, after string) {
		if holds {
			open = append(open, openPoint{Name: name, Text: text, Link: link, Do: do, After: after})
		}
	}
	undecided, other, chosen := p.undecidedSource(), p.OtherIdentity(), p.HasChoice()
	add(p.Error != "", "error", "The last action was not completed.", "#main", "Read the message at the top", first)
	add(undecided, "source", "When you approve, you confirm that the file is still the same recording and edition.", "#identity", "Record another recording or edition", " instead if it is not.")
	add(other, "other", "You review this file as another recording or edition.", "#metadata", "Compare the values with the release", first)
	add(p.AutoMatchUnavailable, "unavailable", "The app cannot read the matching results for this song.", match, "Look at what is known", first)

	if damaged := p.BlockingRecords; len(damaged) > 0 {
		songs := fmt.Sprintf("%q", damaged[0].Source)
		if len(damaged) > 1 {
			songs = fmt.Sprintf("%d songs, for example %s", len(damaged), songs)
		}
		add(true, "damaged", "The app will refuse this approval, because it cannot use the saved record of "+songs+".", fmt.Sprintf("/review?id=%d", damaged[0].ID), "See what you can do", first)
	}

	compare := "Compare them or refuse the match"
	if len(p.MissingSingers) > 0 {
		compare = "Compare them, add the missing singer or refuse the match"
	}
	add(p.MatchWarning != "", "differs", "The match has another "+p.MatchWarning+" than the file. Approve publishes the values in the fields, not those of the match.", match, compare, first)
	add(p.MatchRefused && chosen, "refused", "You refused the match of the search.", "#chosen-candidates", "Make sure that the candidate that you chose is the recording in the file", first)
	add(p.MatchRefused && !chosen, "refused", "You refused the match. No match confirms these values.", "#metadata", "Compare them with the release", first)
	add(m.Changed && !p.MatchRefused, "content", "The match on this page belongs to earlier content of the file. It is no proof for the present file.", match, "Look at the match", first)
	add(m.Failed != "" || m.Stopped && p.HasMatch(), "failed", "The last search failed, so the match on this page is an earlier one.", match, "Look at the search", first)
	add(m.Waiting, "waiting", "The search has no result yet. It can change the match.", match, "Wait for it", first)

	unmatched := !p.HasMatch() && !chosen && !p.MatchRefused && !m.Changed && !undecided && !other
	add(unmatched && j.Approved == nil, "unmatched", "No match confirms these values.", "#metadata", "Compare them with the release", first)
	add(unmatched && j.Approved != nil, "unmatched", "You approved this song before, and this page shows no match for it.", "#metadata", "Compare the values with the release", first)
	add(p.HasMatch() && p.candidatesAre("choose"), "several", fmt.Sprintf("%d matches are possible, and you chose none.", len(p.AutoChoices)), "#match", "Compare them with your file", first)
	p.choicePoints(add)

	add(j.ReviewSteps.ChooseITunes, "steps", "The iTunes choice was cleared.", "#lookup", "Choose the iTunes candidate again", first)
	add(j.ReviewSteps.InspectRelease, "steps", "The release inspection was cleared.", "#recording-search", "Inspect the release again", first)
	for _, f := range p.Fields {
		open = append(open, openPoint{Name: "missing", Text: f.Label + " is missing.", Link: "#field-" + f.Key, Do: "Enter the value", After: first, Key: f.Key, Closed: !f.missing()})
		for _, v := range p.FolderValues {
			if v.Key != f.Key {
				continue
			}
			agrees := []string{v.Value}
			if !j.Fresh() { // An approved value can stay.
				agrees = append(agrees, j.Approved.Value(f.Key))
			}
			open = append(open, openPoint{Name: "folder", Text: fmt.Sprintf("%s must be %q, as in the approved song %q in this folder.", f.Label, strings.ReplaceAll(v.Value, "\n", " / "), v.Source),
				Link: "#field-" + f.Key, Do: "Check the value", After: first, Key: f.Key, Agrees: agrees, Closed: slices.Contains(agrees, f.Proposed)})
		}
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
	add(recording != nil && recording.IdentityDraft == nil, "identity", "The approval does not use the MusicBrainz match that you chose. Its identity is not reviewed.", "#recording-observation", "Review its identity", ", or approve the values without it.")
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
	originFile    = "From the file"
	originHand    = "By hand"
	originMissing = "Missing"
)

func originSign(origin string) string {
	switch {
	case strings.Contains(origin, "MusicBrainz"):
		return "musicbrainz"
	case strings.Contains(origin, "iTunes"):
		return "itunes"
	case origin == originHand:
		return "hand"
	case origin == originMissing:
		return "none"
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
	flow.ReasonValue:   {"missing-value", "Needs a value"},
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
