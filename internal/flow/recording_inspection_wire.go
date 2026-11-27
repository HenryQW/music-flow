package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// The wire is evidence only. Its base64 encoding also counts against the
// existing observation and job limits.
const maxReleaseInspectionWireBytes = 64 << 10

type ReleaseInspectionNativeEvidence struct {
	Response                                 []byte
	Source, SourceHash, Selection, Recording string
	RequestRevision, Attempt                 int
	ConsentedAt                              time.Time
}

type releaseInspectionEvidenceError struct{}

func (*releaseInspectionEvidenceError) Error() string {
	return "unsupported saved release inspection evidence"
}
func (*releaseInspectionEvidenceError) Is(target error) bool { return target == ErrEditionUnsupported }

func (p RecordingReleaseObservation) NativeText() string {
	if p.Native == nil {
		return ""
	}
	return string(p.Native.Response)
}

func (n *ReleaseInspectionNativeEvidence) UnmarshalJSON(raw []byte) error {
	if len(raw) > maxRecordingObservationBytes {
		return &releaseInspectionEvidenceError{}
	}
	type plain ReleaseInspectionNativeEvidence
	if err := readSavedMediumFormat(raw, []string{"Response", "Source", "SourceHash", "Selection", "Recording", "RequestRevision", "Attempt", "ConsentedAt"}, "", (*plain)(n)); err != nil {
		return &releaseInspectionEvidenceError{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &releaseInspectionEvidenceError{}
	}
	encoded, err := json.Marshal(n.Response)
	if err != nil {
		return &releaseInspectionEvidenceError{}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Response") && !bytes.Equal(bytes.TrimSpace(value), encoded) {
			return &releaseInspectionEvidenceError{}
		}
	}
	if len(n.Response) == 0 || len(n.Response) > maxReleaseInspectionWireBytes || n.Source == "" || n.SourceHash == "" || n.Selection == "" || !mbid.MatchString(n.Recording) || n.RequestRevision < 1 || n.Attempt < 1 || n.ConsentedAt.IsZero() {
		return &releaseInspectionEvidenceError{}
	}
	return nil
}

// Historical previews omit Native. New previews must reproduce their layout
// and supplied durations from their own response before they can be read.
func (p *RecordingReleaseObservation) UnmarshalJSON(raw []byte) error {
	type plain RecordingReleaseObservation
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &releaseInspectionEvidenceError{}
	}
	for k, v := range fields {
		if (strings.EqualFold(k, "Native") || strings.EqualFold(k, "Millis")) && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return &releaseInspectionEvidenceError{}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(p)); err != nil {
		return &releaseInspectionEvidenceError{}
	}
	if p.Native == nil {
		return nil
	}
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(RecordingReleaseObservation{}), 0) != nil || readSavedMediumFormat(raw, []string{"Number", "Title", "Layout", "At", "Native"}, "", (*plain)(p)) != nil {
		return &releaseInspectionEvidenceError{}
	}
	var layoutRaw json.RawMessage
	for k, v := range fields {
		if strings.EqualFold(k, "Layout") {
			layoutRaw = v
		}
	}
	var layoutFields struct{ Positions []json.RawMessage }
	var layoutCheck ReleaseLayout
	if readSavedMediumFormat(layoutRaw, []string{"Release", "Media", "Positions"}, "", &layoutCheck) != nil || json.Unmarshal(layoutRaw, &layoutFields) != nil {
		return &releaseInspectionEvidenceError{}
	}
	for _, pos := range layoutFields.Positions {
		var checked LayoutPosition
		if readSavedMediumFormat(pos, []string{"Disc", "Track", "Tracks", "ReleaseTrack", "Recording", "Title", "Local"}, "", &checked) != nil {
			return &releaseInspectionEvidenceError{}
		}
	}
	body := p.Native.Response
	var release mbRelease
	if !validJSONUnicode(body) || checkLayoutCollections(body) != nil || json.Unmarshal(body, &release) != nil {
		return &releaseInspectionEvidenceError{}
	}
	layout, err := release.fullLayout(p.Layout.Release)
	if err != nil || !reflect.DeepEqual(layout, p.Layout) || release.Title != p.Title || p.Number != p.Native.Attempt || p.At.IsZero() || p.At.Before(p.Native.ConsentedAt) {
		return &releaseInspectionEvidenceError{}
	}
	millis := map[string]int64{}
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			if track.Length != nil {
				millis[track.ID] = *track.Length
			}
		}
	}
	if len(millis) != len(p.Millis) {
		return &releaseInspectionEvidenceError{}
	}
	for key, value := range millis {
		if got, ok := p.Millis[key]; !ok || got != value {
			return &releaseInspectionEvidenceError{}
		}
	}
	return nil
}

// A retained wire belongs to the exact selected recording and its per-medium
// evidence, including when the selected review is saved inside a link.
func (p *RecordingObservation) UnmarshalJSON(raw []byte) error {
	type plain RecordingObservation
	var albumFields map[string]json.RawMessage
	if json.Unmarshal(raw, &albumFields) != nil {
		return &releaseInspectionEvidenceError{}
	}
	for k, v := range albumFields {
		if (strings.EqualFold(k, "ITunesAlbumReview") || strings.EqualFold(k, "ITunesAlbumArtistReview") || strings.EqualFold(k, "ITunesDateReview") || strings.EqualFold(k, "GenreObservation")) && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return &releaseInspectionEvidenceError{}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(p)); err != nil {
		return &releaseInspectionEvidenceError{}
	}
	if p.GenreObservation != nil {
		if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(RecordingObservation{}), 0) != nil ||
			readSavedMediumFormat(raw, []string{"Source", "SourceHash", "ListToken", "Result", "Revision", "At", "Inspection", "IdentityDraft", "GenreObservation"}, "", (*plain)(p)) != nil || checkRecordingGenreSelection(*p) != nil {
			return &releaseInspectionEvidenceError{}
		}
	}
	preview := p.Inspection.Preview
	if preview == nil || preview.Native == nil {
		return nil
	}
	if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(RecordingObservation{}), 0) != nil {
		return &releaseInspectionEvidenceError{}
	}
	if readSavedMediumFormat(raw, []string{"Source", "SourceHash", "ListToken", "Result", "Revision", "At", "Inspection"}, "", (*plain)(p)) != nil {
		return &releaseInspectionEvidenceError{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &releaseInspectionEvidenceError{}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Inspection") {
			var inspection RecordingInspection
			if readSavedMediumFormat(value, []string{"Number", "Release", "Status", "Failure", "AttemptedAt", "Preview"}, "", &inspection) != nil {
				return &releaseInspectionEvidenceError{}
			}
		}
	}
	preview = p.Inspection.Preview
	n := preview.Native
	if n.Source != p.Source || n.SourceHash != p.SourceHash || n.Selection != p.token() || n.Recording != p.Result.ID || n.RequestRevision <= p.Revision || n.Attempt > p.Inspection.Number {
		return &releaseInspectionEvidenceError{}
	}
	if n.Attempt == p.Inspection.Number && !n.ConsentedAt.Equal(p.Inspection.AttemptedAt) {
		return &releaseInspectionEvidenceError{}
	}
	var release mbRelease
	if json.Unmarshal(n.Response, &release) != nil {
		return &releaseInspectionEvidenceError{}
	}
	j := Job{Source: n.Source, SourceHash: n.SourceHash, Revision: n.RequestRevision, RecordingSearch: &RecordingSearch{Selected: p}}
	formats, err := captureMediumFormats(n.Response, j, preview, release)
	if err != nil || !reflect.DeepEqual(formats, p.MediumFormatObservation) {
		return &releaseInspectionEvidenceError{}
	}
	return nil
}

// Accepted identity keeps its independent decision and the exact inspection.
// Validate that history against the same original selection, without granting
// the wire any new authority.
func (a *AcceptedRecordingIdentity) UnmarshalJSON(raw []byte) error {
	type plain AcceptedRecordingIdentity
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(a)); err != nil {
		return &releaseInspectionEvidenceError{}
	}
	preview := a.Inspection.Preview
	if preview == nil || preview.Native == nil {
		return nil
	}
	if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(AcceptedRecordingIdentity{}), 0) != nil ||
		readSavedMediumFormat(raw, []string{"Binding", "RecordingNote", "EditionReference", "InventoryNote", "RecordingAt", "EditionAt", "Result", "Revision", "Inspection"}, "", (*plain)(a)) != nil {
		return &releaseInspectionEvidenceError{}
	}
	preview = a.Inspection.Preview
	n, b := preview.Native, a.Binding
	selection := RecordingObservation{Source: b.Source, SourceHash: b.SourceHash, ListToken: b.ListToken, Result: a.Result, Revision: a.Revision, At: b.SelectedAt}
	if n.Source != b.Source || n.SourceHash != b.SourceHash || n.Selection != selection.token() || n.Recording != a.Result.ID ||
		n.Recording != b.Recording || n.RequestRevision <= a.Revision || n.Attempt != a.Inspection.Number ||
		n.Attempt != b.Inspection || !n.ConsentedAt.Equal(a.Inspection.AttemptedAt) ||
		preview.Layout.Release != b.Release || !preview.At.Equal(b.InspectedAt) {
		return &releaseInspectionEvidenceError{}
	}
	return nil
}

// Look through every occurrence at the protected path before Go's decoder can
// merge duplicate parent fields or replace an earlier object with null.
func hasInspectionNative(raw []byte, paths [][]string) bool {
	for _, path := range paths {
		if len(path) == 0 {
			return true
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil {
		return false
	}
	if token == json.Delim('[') {
		for d.More() {
			var value json.RawMessage
			if d.Decode(&value) != nil {
				return false
			}
			if hasInspectionNative(value, paths) {
				return true
			}
		}
		return false
	}
	if token != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return false
		}
		if name, ok := key.(string); ok {
			var matched [][]string
			for _, path := range paths {
				if strings.EqualFold(name, path[0]) {
					matched = append(matched, path[1:])
				}
			}
			if len(matched) != 0 && hasInspectionNative(value, matched) {
				return true
			}
		}
	}
	return false
}

func unmarshalJob(raw []byte, j *Job) error {
	if err := json.Unmarshal(raw, j); err != nil {
		var albumErr *importedAlbumEvidenceError
		var artistErr *importedArtistEvidenceError
		// A prior unrelated decode error can precede an invalid album decision.
		// Diagnose the remainder before treating that decision as a safe hold.
		if errors.As(err, &albumErr) || errors.As(err, &artistErr) || hasInspectionNative(raw, importedAlbumDecisionPaths()) || hasInspectionNative(raw, importedGenreBridgePaths()) {
			clean, albumChanged, cleanErr := maskInvalidImportedAlbums(raw, importedAlbumDecisionPaths())
			if cleanErr != nil {
				return cleanErr
			}
			clean, artistChanged, cleanErr := maskInvalidImportedArtists(clean, [][]string{
				{"FirstChineseArtist"}, {"FirstChineseArtistPreview"}, {"ChineseArtistHistory", "FirstApproval"}, {"RetiredImportedArtists"},
				{"LinkPrior", "Review", "FirstChineseArtist"}, {"LinkPrior", "Review", "FirstChineseArtistPreview"}, {"LinkPrior", "Review", "ChineseArtistHistory", "FirstApproval"}, {"LinkPrior", "Review", "RetiredImportedArtists"},
			})
			if cleanErr != nil {
				return cleanErr
			}
			clean, genreChanged, cleanErr := maskInvalidImportedGenreBridges(clean)
			if cleanErr != nil {
				return cleanErr
			}
			if albumChanged || artistChanged || genreChanged {
				if !validJSONUnicode(raw) {
					return errors.New("invalid job Unicode")
				}
				if e := rejectRepeatedLayoutFields(raw, "ID", "Pending"); e != nil {
					return e
				}
				var rest Job
				if e := json.Unmarshal(clean, &rest); e != nil {
					return e
				}
				*j = rest
				return fmt.Errorf("%w: %v", &releaseInspectionEvidenceError{}, err)
			}
		}
		// Custom decision decoders can reject a retired history before the
		// common wire guard runs. Queue recovery must hold that raw evidence.
		if hasInspectionNative(raw, [][]string{{"RetiredImportedTitles"}, {"RetiredImportedArtists"}, {"LinkPrior", "Review", "RetiredImportedTitles"}, {"LinkPrior", "Review", "RetiredImportedArtists"}}) && checkInspectionJobWire(raw) != nil {
			return fmt.Errorf("%w: %v", &releaseInspectionEvidenceError{}, err)
		}
		return err
	}
	// Peer readers use these fields to determine release and mapping authority.
	// Detect duplicates after decoding so queue recovery retains the job ID.
	if err := rejectRepeatedLayoutFields(raw, "Classical", "Release"); err != nil {
		return fmt.Errorf("%w: %v", errAmbiguousClassical, err)
	}
	if err := checkInspectionJobWire(raw); err != nil {
		return err
	}
	return j.captureQQEvidence()
}

// Diagnose invalid imported genre bridges without changing the saved evidence.
func importedGenreBridgePaths() [][]string {
	return [][]string{{"FirstChineseGenre"}, {"ChineseGenreHistory"}, {"LinkPrior", "Review", "FirstChineseGenre"}, {"LinkPrior", "Review", "ChineseGenreHistory"}}
}

func maskInvalidImportedGenreBridges(raw []byte) ([]byte, bool, error) {
	return maskInvalidImportedDecisions(raw, importedGenreBridgePaths(), func(raw []byte) bool {
		if !hasInspectionNative(raw, [][]string{{"ImportedReview"}}) {
			return false
		}
		var bridge FirstChineseGenreBridge
		var evidence *recordingGenreEvidenceError
		return errors.As(json.Unmarshal(raw, &bridge), &evidence)
	})
}

// Mask only invalid imported decisions in a diagnostic copy. Keep every other
// field and occurrence so unrelated decode failures still stop recovery.
func maskInvalidImportedArtists(raw []byte, paths [][]string) ([]byte, bool, error) {
	return maskInvalidImportedDecisions(raw, paths, func(raw []byte) bool {
		var decision FirstChineseArtist
		var evidence *importedArtistEvidenceError
		return errors.As(json.Unmarshal(raw, &decision), &evidence)
	})
}

func maskInvalidImportedAlbums(raw []byte, paths [][]string) ([]byte, bool, error) {
	return maskInvalidImportedDecisions(raw, paths, func(raw []byte) bool {
		var evidence *importedAlbumEvidenceError
		var decision FirstChineseAlbumTitle
		if errors.As(json.Unmarshal(raw, &decision), &evidence) {
			return true
		}
		var history HistoricalAlbumTitleDecision
		return errors.As(json.Unmarshal(raw, &history), &evidence)
	})
}

func maskInvalidImportedDecisions(raw []byte, paths [][]string, invalid func([]byte) bool, replacement ...[]byte) ([]byte, bool, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, false, err
		}
		changed := false
		for i, item := range items {
			masked, didChange, err := maskInvalidImportedDecisions(item, paths, invalid, replacement...)
			if err != nil {
				return nil, false, err
			}
			if didChange && len(paths) > 0 && len(paths[0]) == 0 && bytes.Equal(masked, []byte("null")) {
				// Retired histories contain values, not pointers; null would fail
				// their decoder before the rest of the job can be checked.
				masked = []byte("{}")
			}
			items[i], changed = masked, changed || didChange
		}
		if !changed {
			return raw, false, nil
		}
		encoded, err := json.Marshal(items)
		return encoded, true, err
	}
	if len(paths) > 0 && len(paths[0]) == 0 {
		if invalid(raw) {
			if len(replacement) != 0 {
				return replacement[0], true, nil
			}
			return []byte("null"), true, nil
		}
		return raw, false, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return raw, false, nil
	}
	var out bytes.Buffer
	out.WriteByte('{')
	changed, first := false, true
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, false, err
		}
		name := key.(string)
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, false, err
		}
		var rest [][]string
		for _, path := range paths {
			if strings.EqualFold(name, path[0]) {
				rest = append(rest, path[1:])
			}
		}
		if len(rest) > 0 {
			masked, didChange, err := maskInvalidImportedDecisions(value, rest, invalid, replacement...)
			if err != nil {
				return nil, false, err
			}
			value, changed = masked, changed || didChange
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		encoded, _ := json.Marshal(name)
		out.Write(encoded)
		out.WriteByte(':')
		out.Write(value)
	}
	if _, err := d.Token(); err != nil {
		return nil, false, err
	}
	out.WriteByte('}')
	return out.Bytes(), changed, nil
}

// Ordinary job reads preserve opaque fields. Refuse legacy artwork at the
// metadata paths even when a job does not require strict evidence decoding.
func rejectLegacyArtwork(raw []byte) error {
	if hasInspectionNative(raw, [][]string{{"Proposed", "Artwork"}, {"Approved", "Artwork"}, {"InitialReview", "Input", "Metadata", "Artwork"}}) {
		return errors.New(`json: unknown field "Artwork"`)
	}
	return nil
}

func checkInspectionJobWire(raw []byte) error {
	if err := rejectLegacyArtwork(raw); err != nil {
		return err
	}
	if _, err := checkFirstChineseTitleWire(raw); err != nil {
		return &releaseInspectionEvidenceError{}
	}
	publishedGenre, err := checkPublishedGenreWire(raw)
	if err != nil {
		return &releaseInspectionEvidenceError{}
	}
	selected := []string{"RecordingSearch", "Selected", "Inspection", "Preview", "Native"}
	linked := []string{"LinkPrior", "Review", "RecordingSearch", "Selected", "Inspection", "Preview", "Native"}
	accepted := []string{"AcceptedRecordingIdentity", "Inspection", "Preview", "Native"}
	supplier := []string{"AcceptedEditionReuse", "Authority", "Suppliers", "Identity", "Inspection", "Preview", "Native"}
	retired := []string{"RetiredEditionReuse", "Authority", "Suppliers", "Identity", "Inspection", "Preview", "Native"}
	eligibility := [][]string{{"PublishedChineseGenrePreview"}, {"PublishedChineseGenreRequest"}, {"PublishedChineseGenreHistory"}, {"LinkPrior", "Review", "PublishedChineseGenreHistory"}, {"FirstChineseGenre"}, {"LinkPrior", "Review", "FirstChineseGenre"}, {"ChineseGenreHistory"}, {"LinkPrior", "Review", "ChineseGenreHistory"}, {"DraftRecordingGenre"}, {"DraftGenreResolution"}, {"AcceptedRecordingGenre"}, {"HistoricalRecordingGenres"}, {"LinkPrior", "Review", "DraftRecordingGenre"}, {"LinkPrior", "Review", "DraftGenreResolution"}, {"LinkPrior", "Review", "HistoricalRecordingGenres"}, {"RecordingSearch", "Selected", "GenreObservation"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "GenreObservation"}, {"AcceptedITunesEdition"}, {"HistoricalITunesEditions"}, {"LinkPrior", "Review", "HistoricalITunesEditions"}, {"RecordingSearch", "Selected", "ITunesDateReview"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesDateReview"}, {"RecordingSearch", "Selected", "ITunesGenreReview"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesGenreReview"}, {"RecordingSearch", "Selected", "ITunesEditionDraft"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesEditionDraft"}, {"RecordingSearch", "Selected", "ITunesAlbumArtistReview"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesAlbumArtistReview"}}
	eligibility = append(eligibility, importedArtistPaths()...)
	eligibility = append(eligibility, importedAlbumPaths()...)
	paths := append(eligibility, firstChineseTitleWirePaths()...)
	paths = append(paths, collectionPlanPaths()...)
	paths = append(paths, importedAlbumArtistPaths()...)
	paths = append(paths, selected, linked, accepted, supplier, retired)
	if !publishedGenre && !hasInspectionNative(raw, paths) {
		return nil
	}
	if len(raw) > MaxInitialRecordBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(Job{}), 0) != nil || checkEligibilityMarkerValues(raw) != nil || checkImportedArtistNulls(raw, importedArtistPaths()) != nil || checkImportedArtistNulls(raw, importedAlbumPaths()) != nil {
		return &releaseInspectionEvidenceError{}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(new(Job)) != nil {
		return &releaseInspectionEvidenceError{}
	}
	return nil
}

// firstChineseTitleWirePaths protects conversion evidence across links and restart.
func firstChineseTitleWirePaths() [][]string {
	return [][]string{
		{"FirstChineseTitle"}, {"FirstChinesePreview"}, {"FirstChineseRequest"}, {"ChineseTitleHistory"}, {"RetiredImportedTitles"},
		{"LinkPrior", "Review", "FirstChineseTitle"}, {"LinkPrior", "Review", "FirstChinesePreview"}, {"LinkPrior", "Review", "FirstChineseRequest"}, {"LinkPrior", "Review", "ChineseTitleHistory"}, {"LinkPrior", "Review", "RetiredImportedTitles"},
	}
}

// collectionPlanPaths identifies saved fallback attempts before and after approval.
func collectionPlanPaths() [][]string {
	return [][]string{
		{"Lookup", "Collection", "Plan"}, {"DraftResolution", "Collection", "Plan"},
		{"TitleResolution", "Collection", "Plan"}, {"RefreshedTitleResolution", "Collection", "Plan"},
		{"LinkPrior", "Review", "Lookup", "Collection", "Plan"}, {"LinkPrior", "Review", "DraftResolution", "Collection", "Plan"},
	}
}

// checkInitialTitleWire checks every frozen member before typed decoding.
func checkInitialTitleWire(raw []byte) error {
	var paths [][]string
	for _, path := range firstChineseTitleWirePaths() {
		for _, side := range []string{"Before", "After"} {
			paths = append(paths, append([]string{"Members", side}, path...))
		}
	}
	if !hasInspectionNative(raw, paths) {
		return nil
	}
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(InitialPreview{}), 0) != nil {
		return ErrEditionUnsupported
	}
	var envelope struct {
		Members []struct{ Before, After json.RawMessage }
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return ErrEditionUnsupported
	}
	for _, member := range envelope.Members {
		for _, job := range []json.RawMessage{member.Before, member.After} {
			if len(job) == 0 {
				return ErrEditionUnsupported
			}
			if _, err := checkFirstChineseTitleWire(job); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkInitialInspectionWires(raw []byte) error {
	var protectedPaths [][]string
	for _, path := range append(append(importedArtistPaths(), importedAlbumPaths()...), importedAlbumArtistPaths()...) {
		for _, side := range []string{"Before", "After"} {
			protectedPaths = append(protectedPaths, append([]string{"Members", side}, path...))
		}
	}
	if hasInspectionNative(raw, protectedPaths) && (!validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(InitialPreview{}), 0) != nil) {
		return &releaseInspectionEvidenceError{}
	}
	if err := checkInitialTitleWire(raw); err != nil {
		return &releaseInspectionEvidenceError{}
	}
	var envelope struct{ Members []json.RawMessage }
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	for _, member := range envelope.Members {
		paths := [][]string{
			{"Before", "RecordingSearch", "Selected", "GenreObservation"},
			{"After", "RecordingSearch", "Selected", "GenreObservation"},
			{"Before", "LinkPrior", "Review", "RecordingSearch", "Selected", "GenreObservation"},
			{"After", "LinkPrior", "Review", "RecordingSearch", "Selected", "GenreObservation"},
			{"Before", "RecordingSearch", "Selected", "Inspection", "Preview", "Native"},
			{"After", "RecordingSearch", "Selected", "Inspection", "Preview", "Native"},
			{"Before", "LinkPrior", "Review", "RecordingSearch", "Selected", "Inspection", "Preview", "Native"},
			{"After", "LinkPrior", "Review", "RecordingSearch", "Selected", "Inspection", "Preview", "Native"},
			{"Before", "AcceptedITunesEdition"},
			{"After", "AcceptedITunesEdition"},
			{"Before", "HistoricalITunesEditions"},
			{"After", "HistoricalITunesEditions"},
			{"Before", "LinkPrior", "Review", "HistoricalITunesEditions"},
			{"After", "LinkPrior", "Review", "HistoricalITunesEditions"},
			{"Before", "RecordingSearch", "Selected", "ITunesEditionDraft"},
			{"After", "RecordingSearch", "Selected", "ITunesEditionDraft"},
			{"Before", "RecordingSearch", "Selected", "ITunesDateReview"},
			{"After", "RecordingSearch", "Selected", "ITunesDateReview"},
			{"Before", "LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesDateReview"},
			{"After", "LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesDateReview"},
			{"Before", "RecordingSearch", "Selected", "ITunesAlbumArtistReview"},
			{"After", "RecordingSearch", "Selected", "ITunesAlbumArtistReview"},
			{"Before", "LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesAlbumArtistReview"},
			{"After", "LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesAlbumArtistReview"},
			{"Before", "AcceptedRecordingIdentity", "Inspection", "Preview", "Native"},
			{"After", "AcceptedRecordingIdentity", "Inspection", "Preview", "Native"},
			{"Before", "AcceptedEditionReuse", "Authority", "Suppliers", "Identity", "Inspection", "Preview", "Native"},
			{"After", "AcceptedEditionReuse", "Authority", "Suppliers", "Identity", "Inspection", "Preview", "Native"},
			{"Before", "RetiredEditionReuse", "Authority", "Suppliers", "Identity", "Inspection", "Preview", "Native"},
			{"After", "RetiredEditionReuse", "Authority", "Suppliers", "Identity", "Inspection", "Preview", "Native"},
		}
		for _, path := range [][]string{{"PublishedChineseGenrePreview"}, {"PublishedChineseGenreRequest"}, {"PublishedChineseGenreHistory"}, {"LinkPrior", "Review", "PublishedChineseGenreHistory"}, {"FirstChineseGenre"}, {"LinkPrior", "Review", "FirstChineseGenre"}, {"ChineseGenreHistory"}, {"LinkPrior", "Review", "ChineseGenreHistory"}, {"DraftRecordingGenre"}, {"DraftGenreResolution"}, {"AcceptedRecordingGenre"}, {"HistoricalRecordingGenres"}, {"LinkPrior", "Review", "DraftRecordingGenre"}, {"LinkPrior", "Review", "DraftGenreResolution"}, {"LinkPrior", "Review", "HistoricalRecordingGenres"}} {
			paths = append(paths, append([]string{"Before"}, path...), append([]string{"After"}, path...))
		}
		for _, path := range append(importedArtistPaths(), importedAlbumArtistPaths()...) {
			paths = append(paths, append([]string{"Before"}, path...), append([]string{"After"}, path...))
		}
		for _, field := range []string{"FirstChineseAlbumTitle", "FirstChineseAlbumTitlePreview", "FirstChineseAlbumTitleRequest", "AcceptedChineseAlbumTitle", "HistoricalAlbumTitles"} {
			for _, parent := range []string{"Before", "After"} {
				paths = append(paths, []string{parent, field}, []string{parent, "LinkPrior", "Review", field})
			}
		}
		for _, plan := range append(collectionPlanPaths(), firstChineseTitleWirePaths()...) {
			paths = append(paths, append([]string{"Before"}, plan...), append([]string{"After"}, plan...))
		}
		var candidate struct{ Before, After json.RawMessage }
		if json.Unmarshal(member, &candidate) != nil {
			if !hasInspectionNative(member, paths) {
				continue
			}
			return &releaseInspectionEvidenceError{}
		}
		// Scan every parent occurrence before the typed decoder can replace one.
		publishedGenre := false
		d := json.NewDecoder(bytes.NewReader(member))
		if token, err := d.Token(); err == nil && token == json.Delim('{') {
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				var value json.RawMessage
				if err := d.Decode(&value); err != nil {
					return err
				}
				if name, ok := key.(string); ok && (strings.EqualFold(name, "Before") || strings.EqualFold(name, "After")) {
					if err := rejectLegacyArtwork(value); err != nil {
						return err
					}
					found, err := checkPublishedGenreWire(value)
					if err != nil {
						return &releaseInspectionEvidenceError{}
					}
					publishedGenre = publishedGenre || found
				}
			}
		}
		if !publishedGenre && !hasInspectionNative(member, paths) {
			continue
		}
		if checkEditionRawEvidence(member, reflect.TypeOf(InitialMember{}), 0) != nil {
			return &releaseInspectionEvidenceError{}
		}
		var pair struct{ Before, After json.RawMessage }
		d = json.NewDecoder(bytes.NewReader(member))
		d.DisallowUnknownFields()
		if d.Decode(&pair) != nil || len(pair.Before) == 0 || len(pair.After) == 0 {
			return &releaseInspectionEvidenceError{}
		}
		if err := checkInspectionJobWire(pair.Before); err != nil {
			return err
		}
		if err := checkInspectionJobWire(pair.After); err != nil {
			return err
		}
	}
	return nil
}

// Album evidence is protected both on a job and in a saved link review.
func importedAlbumPaths() [][]string {
	var paths [][]string
	for _, field := range []string{"FirstChineseAlbumTitle", "FirstChineseAlbumTitlePreview", "FirstChineseAlbumTitleRequest", "AcceptedChineseAlbumTitle", "HistoricalAlbumTitles"} {
		paths = append(paths, []string{field}, []string{"LinkPrior", "Review", field})
	}
	return paths
}

func importedAlbumDecisionPaths() [][]string {
	var paths [][]string
	for _, field := range []string{"FirstChineseAlbumTitle", "FirstChineseAlbumTitlePreview", "AcceptedChineseAlbumTitle", "HistoricalAlbumTitles"} {
		paths = append(paths, []string{field}, []string{"LinkPrior", "Review", field})
	}
	return paths
}

// Imported conversion evidence remains protected in jobs and frozen previews.
func importedArtistPaths() [][]string {
	return [][]string{
		{"FirstChineseArtist"}, {"FirstChineseArtistPreview"},
		{"LinkPrior", "Review", "FirstChineseArtist"}, {"LinkPrior", "Review", "FirstChineseArtistPreview"},
		{"FirstChineseArtist", "ImportedCredit"}, {"FirstChineseArtistPreview", "ImportedCredit"},
		{"ChineseArtistHistory", "FirstApproval"}, {"RetiredImportedArtists"},
		{"LinkPrior", "Review", "FirstChineseArtist", "ImportedCredit"},
		{"LinkPrior", "Review", "FirstChineseArtistPreview", "ImportedCredit"},
		{"LinkPrior", "Review", "ChineseArtistHistory", "FirstApproval"}, {"LinkPrior", "Review", "RetiredImportedArtists"},
	}
}

// A protected marker may not be rewritten from null, including inside arrays.
func checkImportedArtistNulls(raw []byte, paths [][]string) error {
	for _, path := range paths {
		if err := checkImportedArtistNullPath(raw, path); err != nil {
			return err
		}
	}
	return nil
}

func checkImportedArtistNullPath(raw []byte, path []string) error {
	raw = bytes.TrimSpace(raw)
	if len(path) == 0 {
		if bytes.Equal(raw, []byte("null")) {
			return errors.New("null imported artist evidence")
		}
		if len(raw) > 0 && raw[0] == '[' {
			var entries []json.RawMessage
			if json.Unmarshal(raw, &entries) != nil {
				return errors.New("invalid imported artist evidence")
			}
			for _, entry := range entries {
				if bytes.Equal(bytes.TrimSpace(entry), []byte("null")) {
					return errors.New("null imported artist evidence")
				}
			}
		}
		return nil
	}
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '[' {
		var entries []json.RawMessage
		if json.Unmarshal(raw, &entries) != nil {
			return errors.New("invalid imported artist evidence")
		}
		for _, entry := range entries {
			if err := checkImportedArtistNullPath(entry, path); err != nil {
				return err
			}
		}
		return nil
	}
	if raw[0] != '{' {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return errors.New("invalid imported artist evidence")
	}
	for key, value := range fields {
		if strings.EqualFold(key, path[0]) {
			if err := checkImportedArtistNullPath(value, path[1:]); err != nil {
				return err
			}
		}
	}
	return nil
}
