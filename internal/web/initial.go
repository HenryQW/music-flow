package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

// Do not queue concurrent snapshots behind a slow response. The store lock
// ends before template rendering; this separate gate lasts until all writes end.
func (s *Server) initialRequest(action func(http.ResponseWriter, *http.Request, string)) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, csrf string) {
		if !s.initialMu.TryLock() {
			http.Error(w, "Initial-library processing is busy. No change was made by this request. Retry after the current response ends.", http.StatusServiceUnavailable)
			return
		}
		defer s.initialMu.Unlock()
		if r.Method == http.MethodPost && r.URL.RawQuery != "" {
			s.initialError(w, r, "Initial-library forms require body-only fields. No change was made.", http.StatusBadRequest)
			return
		}
		if s.initialAdmission(w, r) {
			action(w, r, csrf)
		}
	}
}

func (s *Server) initialAdmission(w http.ResponseWriter, r *http.Request) bool {
	if err := s.store.CheckInitialCapacity(); err != nil {
		s.initialRefusal(w, r, err)
		return false
	}
	return true
}

func (s *Server) initialRefusal(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, flow.ErrInitialCapacity) {
		s.initialError(w, r, "Cannot check initial-library capacity. No processing was authorized by this response.", 500)
		return
	}
	// The request body is already bounded. Never reload the library, Review or
	// release values to display a capacity failure, even for malformed inputs.
	s.initialError(w, r, err.Error(), http.StatusConflict)
}

var ordinaryReviewFields = slices.Concat(
	[]string{"note", "initial_note", "match_title", "match_artist", "match_album", "initial_source", "title_order", "profile", "identifier_note", "recording_release", "complete", "keep_musicbrainz", "keep_acoustid", "store", "by", "title_note", "itunes_title_note", "itunes_artist_note", "itunes_artist_source", "relationship_source", "relationship_preview", "relationship_note", "relationship_field", "release_source", "release_token", "release_field", "classification_source", "classification_result", "classification_reference", "classification_note"},
	[]string{"accept", "classification_accept", "confirm_itunes_artist", "lrclib_consent", "qqmusic_discard"}, // Retired checkboxes from an already open ordinary review; never action authority.
	searchVariantOrdinaryFields, recordingIdentityOrdinaryFields, recordingTitleOrdinaryFields, artistOrdinaryFields, recordingRelationshipOrdinaryFields, qqMusicSelectionFields,
)

// initialReviewFields accepts the existing ordinary form, but never treats
// another action's checkbox as consent to save that separate decision.
func initialReviewFields(r *http.Request) error {
	required := append([]string{"csrf", "id", "revision", "initial_source", "title_order", "initial_note", "profile", "identifier_note"}, flow.Core...)
	for _, key := range required {
		if len(r.PostForm[key]) != 1 {
			return fmt.Errorf("review field %s is missing or repeated", key)
		}
	}
	if err := checkOrdinaryReviewFields(r.PostForm, required, false); err != nil {
		return err
	}
	for _, key := range []string{"complete", "keep_musicbrainz", "keep_acoustid"} {
		if value, present := r.PostForm[key]; present && value[0] != "yes" {
			return fmt.Errorf("invalid review confirmation %s", key)
		}
	}
	return nil
}

func checkOrdinaryReviewFields(form url.Values, required []string, recording bool) error {
	label := "review"
	if recording {
		label = "recording observation"
	}
	for key, values := range form {
		if !slices.Contains(required, key) && !slices.Contains(ordinaryReviewFields, key) && !strings.HasPrefix(key, "identifier:") && !strings.HasPrefix(key, "designation:") {
			if recording {
				return fmt.Errorf("recording observation field %s is unknown or belongs to another action", key)
			}
			return fmt.Errorf("unknown review field %s", key)
		}
		if key != "relationship_field" && key != "release_field" && key != "conditional_relationship_field" && len(values) != 1 {
			if recording {
				switch key {
				case "itunes_artist_note":
					return errors.New("iTunes artist evidence is repeated")
				case "itunes_title_note":
					return errors.New("iTunes title evidence is repeated")
				}
			}
			return fmt.Errorf("%s field %s is repeated", label, key)
		}
		for _, value := range values {
			if !utf8.ValidString(value) {
				return fmt.Errorf("%s fields must contain valid text", label)
			}
		}
	}
	return nil
}

func savedInitialInputs(j flow.Job, p *Page) {
	d := j.InitialReview
	if d == nil || d.Revision != j.Revision {
		return
	}
	input := d.Input
	p.InitialNote, p.EvidenceNote = input.Note, input.IdentifierNote
	p.ApprovalProfile = strconv.Itoa(input.Profile)
	p.KeepEvidence, p.KeepFingerprint = input.KeepEvidence, input.KeepFingerprint
	p.ImportComplete = input.ImportComplete
	p.Decisions, p.Designations = map[string]string{}, map[string]string{}
	for _, tag := range j.IdentifierTags() {
		p.Decisions[tag.Key] = "omit"
		if _, ok := input.Metadata.Verified[tag.Key]; ok {
			p.Decisions[tag.Key] = "verify"
		}
	}
	for _, tag := range j.OptionalTags() {
		p.Designations[tag.Key] = input.Metadata.Designated[tag.Key]
		if _, ok := input.Metadata.Verified[tag.Key]; ok {
			p.Designations[tag.Key] = "verify"
		}
	}
}

func (s *Server) prepareInitial(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		s.initialError(w, r, "Choose a current track. Submitted fields remain read-only.", 400)
		return
	}
	before, err := s.store.InitialJob(n)
	if errors.Is(err, flow.ErrInitialCapacity) {
		s.initialRefusal(w, r, err)
		return
	}
	if err != nil {
		s.initialError(w, r, "The track is missing or cannot be read. Submitted fields remain read-only.", 400)
		return
	}
	// Keep bounded job admission first, including growth after route admission.
	// Validate the complete shape before restoring any editable controls.
	if err := initialReviewFields(r); err != nil {
		s.initialError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	p := Page{}
	rev, revErr := strconv.Atoi(r.PostForm.Get("revision"))
	profile, profileErr := strconv.Atoi(r.PostForm.Get("profile"))
	input := flow.ApprovalInput{Metadata: flow.Metadata{Tags: map[string][]string{}}, Note: r.PostForm.Get("initial_note"), IdentifierNote: r.PostForm.Get("identifier_note"), Profile: profile,
		ImportComplete: r.PostForm.Get("complete") == "yes", KeepEvidence: r.PostForm.Get("keep_musicbrainz") == "yes", KeepFingerprint: r.PostForm.Get("keep_acoustid") == "yes"}
	values := submitted(r)
	for _, key := range flow.Core {
		input.Metadata.Tags[key] = strings.Split(values[key], "\n")
	}
	input.Metadata.Verified, input.Metadata.Designated, err = decisions(r, before, &p)
	for _, tag := range before.OptionalTags() {
		if tag.Blocked == "" && (len(r.PostForm["designation:"+tag.Key]) != 1 || r.PostForm.Get("designation:"+tag.Key) == "") {
			err = fmt.Errorf("choose an explicit optional-tag decision for %s", tag.Key)
		}
	}
	if revErr != nil {
		err = errors.New("invalid review version")
	}
	if profileErr != nil {
		err = errors.New("select a supported output profile")
	}
	if before.DraftArtistResolution != nil && (len(r.PostForm[flow.ArtistOrderField]) != 1 || r.PostForm.Get(flow.ArtistOrderField) != strings.Join(before.DraftArtistResolution.Order, "|")) {
		err = errors.New("artist source order is missing or changed; explicitly resolve artists before saving a complete review")
	}
	if err == nil {
		err = s.store.PrepareInitial(n, rev, r.PostForm.Get("initial_source"), strings.Split(r.PostForm.Get("title_order"), "|"), input, true)
	}
	if errors.Is(err, flow.ErrInitialCapacity) {
		s.initialRefusal(w, r, err)
		return
	}
	expected := rev
	if err == nil {
		expected++
	}
	view, getErr := s.store.InitialReviewView(n, expected, before.SourceHash)
	if errors.Is(getErr, flow.ErrInitialCapacity) {
		s.initialRefusal(w, r, getErr)
		return
	}
	if getErr != nil {
		s.initialError(w, r, "Cannot read the review response. The complete review may already have been saved unapproved. Check Review before trying again.", 500)
		return
	}
	current := view.Job
	p = s.reviewFields(Page{Title: "Review", CSRF: csrf, Job: current, ReleaseValues: view.ReleaseValues}, nil)
	// Never transfer rejected edits to a concurrent review. Preserve every
	// submitted value read-only, including repeated and separate draft fields.
	p.InitialInputs = initialSubmitted(r)
	p.KeepEvidence, p.KeepFingerprint, p.ImportComplete = false, false, false
	s.recordingIdentityInputs(r, before, &p, expected)
	if current.Revision == expected && before.Revision == rev && before.SourceHash == r.PostForm.Get("initial_source") && view.Current {
		p.Fields = fields(current, values)
		p.sourceSummary()
		p.InitialNote, p.ApprovalProfile = input.Note, r.PostForm.Get("profile")
		p.TitleNote, p.ITunesTitleNote, p.ITunesArtistNote = r.PostForm.Get("title_note"), r.PostForm.Get("itunes_title_note"), r.PostForm.Get("itunes_artist_note")
		p.RelationshipNote = r.PostForm.Get("relationship_note")
		p.RecordingRelease = r.PostForm.Get("recording_release")
		p.ClassificationResult, p.ClassificationReference, p.ClassificationNote = r.PostForm.Get("classification_result"), r.PostForm.Get("classification_reference"), r.PostForm.Get("classification_note")
		p.Chosen = append(slices.Clone(r.PostForm["relationship_field"]), r.PostForm["release_field"]...)
		_, _, _ = decisions(r, current, &p)
	}
	recordingTitleInputs(r, &p)
	status := 200
	if err != nil {
		p.Error, status = err.Error(), 400
	} else {
		p.Notice = "Complete review saved UNAPPROVED. Nothing was queued. Separate draft controls below were not applied by this action. Open Reviewed initial library to select saved reviews and give separate processing consent."
	}
	s.render(w, p, status, "")
}

// Only canonical single integers can identify a frozen selection or index.
func initialNumber(values url.Values, key string, minimum int64) (int64, error) {
	v := values[key]
	if len(v) == 1 {
		n, err := strconv.ParseInt(v[0], 10, 64)
		if err == nil && n >= minimum && strconv.FormatInt(n, 10) == v[0] {
			return n, nil
		}
	}
	return 0, fmt.Errorf("invalid or repeated %s", key)
}

// Errors depend only on the bounded request, never on a saved preview. A link
// carries the exact submitted number; its GET must not fall back to the latest.
func (s *Server) initialError(w http.ResponseWriter, r *http.Request, problem string, status int) {
	number, _ := initialNumber(r.PostForm, "preview", 1)
	s.render(w, Page{Error: problem, InitialInputs: initialSubmitted(r), InitialNumber: number}, status, "initial-error")
}

func (s *Server) initialPage(w http.ResponseWriter, r *http.Request, csrf string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	detail := r.URL.Path == "/initial/member"
	var number, index int64
	if err == nil && (detail || len(query) != 0) {
		number, err = initialNumber(query, "preview", 1)
	}
	if err == nil && detail {
		index, err = initialNumber(query, "member", 0)
	}
	for key := range query {
		if key != "preview" && !(detail && key == "member") {
			err = errors.New("unknown selection link field")
		}
	}
	if err != nil {
		http.Error(w, "Invalid exact selection link.", http.StatusBadRequest)
		return
	}
	initial, err := s.store.Initial()
	if errors.Is(err, flow.ErrInitialCapacity) {
		s.initialRefusal(w, r, err)
		return
	}
	if err != nil {
		http.Error(w, "Cannot read reviewed initial-library processing.", 500)
		return
	}
	if number != 0 && (initial.Preview == nil || initial.Preview.Number != number) {
		http.Error(w, "This exact selection is absent, replaced or consumed. No newer selection is shown.", http.StatusConflict)
		return
	}
	p := Page{Title: "Reviewed initial library", CSRF: csrf, Initial: initial}
	if detail {
		if index >= int64(len(initial.Preview.Members)) {
			http.Error(w, "This member is outside the exact saved selection.", http.StatusBadRequest)
			return
		}
		p.Title, p.InitialMember, p.InitialIndex = "Initial member", &initial.Preview.Members[index], index
	}
	s.render(w, p, 200, "")
}

func (s *Server) previewInitial(w http.ResponseWriter, r *http.Request, csrf string) {
	seen := map[int64]int{}
	var number int64
	var err error
	for key, values := range r.PostForm {
		if key == "csrf" && len(values) == 1 {
			continue
		}
		if key != "member" {
			err = errors.New("unknown or repeated preview field")
			break
		}
		for _, value := range values {
			pair := strings.Split(value, ":")
			if len(pair) != 2 {
				err = errors.New("invalid selected review")
				break
			}
			id, idErr := strconv.ParseInt(pair[0], 10, 64)
			rev, revErr := strconv.Atoi(pair[1])
			if _, duplicate := seen[id]; duplicate || idErr != nil || revErr != nil || id < 1 || rev < 1 {
				err = errors.New("invalid or repeated selected review")
				break
			}
			seen[id] = rev
		}
	}
	if len(r.PostForm["csrf"]) != 1 {
		err = errors.New("request token is missing or repeated")
	}
	if err == nil {
		number, err = s.store.PreviewInitial(seen)
	}
	if err != nil {
		if errors.Is(err, flow.ErrInitialCapacity) {
			s.initialRefusal(w, r, err)
		} else {
			s.initialError(w, r, err.Error(), 400)
		}
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/initial?preview=%d#initial-preview", number), 303)
}

func (s *Server) applyInitial(w http.ResponseWriter, r *http.Request, csrf string) {
	number, err := initialNumber(r.PostForm, "preview", 1)
	for key, values := range r.PostForm {
		if !slices.Contains([]string{"csrf", "preview"}, key) || len(values) != 1 {
			err = errors.New("unknown or repeated processing consent field")
		}
	}
	if len(r.PostForm["csrf"]) != 1 {
		err = errors.New("request token is missing or repeated")
	}
	if err == nil && len(r.PostForm["preview"]) != 1 {
		err = errors.New("choose the exact saved preview")
	}
	if err == nil {
		err = s.store.ApplyInitial(number, true)
	}
	if err != nil {
		if errors.Is(err, flow.ErrInitialCapacity) {
			s.initialRefusal(w, r, err)
		} else {
			s.initialError(w, r, err.Error(), 400)
		}
		return
	}
	http.Redirect(w, r, "/jobs?notice="+url.QueryEscape(fmt.Sprintf("Reviewed initial-library selection %d approved and queued.", number)), 303)
}

func initialSubmitted(r *http.Request) map[string][]string {
	inputs := map[string][]string{}
	for key, values := range r.PostForm {
		if key != "csrf" {
			inputs[key] = values
		}
	}
	return inputs
}
