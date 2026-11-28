package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// journalJSONRange locates the exact root journal value in a serialized job.
func journalJSONRange(body string) (int, int, error) {
	dec := json.NewDecoder(strings.NewReader(body))
	if _, err := dec.Token(); err != nil {
		return 0, 0, err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, 0, err
		}
		var value json.RawMessage
		if err = dec.Decode(&value); err != nil {
			return 0, 0, err
		}
		if name, ok := key.(string); ok && strings.EqualFold(name, "Pending") {
			end := int(dec.InputOffset())
			return end - len(value), end, nil
		}
	}
	return 0, 0, errors.New("saved journal field is missing")
}

var errUnsupportedPendingJournal = errors.New("saved publication journal contains unsupported evidence")

type rawJournalReadError struct{ error }

func (e rawJournalReadError) Unwrap() error { return e.error }

// Historical journals always serialized these fields. Null is preserved for
// slices, but not for struct entries or scalars.
func checkJournalEvidence(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	require := func(fields map[string]json.RawMessage, names ...string) error {
		for _, name := range names {
			found := false
			for key := range fields {
				if strings.EqualFold(key, name) {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("missing journal field %s", name)
			}
		}
		return nil
	}
	if err := require(fields, "Old", "New", "Directory"); err != nil {
		return err
	}
	var journal struct {
		Old, New                     []json.RawMessage
		Directory, ParkedReplacement json.RawMessage
	}
	if err := json.Unmarshal(raw, &journal); err != nil {
		return err
	}
	isNull := func(value json.RawMessage) bool {
		return bytes.Equal(bytes.TrimSpace(value), []byte("null"))
	}
	if isNull(journal.Directory) {
		return errors.New("null journal directory")
	}
	if isNull(journal.ParkedReplacement) {
		return errors.New("null journal replacement mode")
	}
	for index, entries := range [][]json.RawMessage{journal.Old, journal.New} {
		for _, entry := range entries {
			if isNull(entry) {
				return errors.New("null journal entry")
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(entry, &fields); err != nil {
				return err
			}
			if err := require(fields, "Path", "Hash"); err != nil {
				return err
			}
			if index == 1 {
				if err := require(fields, "Stage"); err != nil {
					return err
				}
			}
			for _, value := range fields {
				if isNull(value) {
					return errors.New("null journal entry field")
				}
			}
		}
	}
	return nil
}

// Replace only the top-level value, leaving all other evidence untouched for
// the diagnostic. In particular, an array is replaced as a whole.
func maskPendingJournal(raw []byte) ([]byte, error) {
	return maskTopLevelField(raw, "Pending")
}

func maskTopLevelField(raw []byte, name string) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("saved journal cannot be safely isolated")
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		start := int(d.InputOffset())
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		if !strings.EqualFold(key.(string), name) {
			continue
		}
		end := int(d.InputOffset())
		for start < end && (raw[start] == ':' || raw[start] == ' ' || raw[start] == '\t' || raw[start] == '\n' || raw[start] == '\r') {
			start++
		}
		masked := append([]byte(nil), raw[:start]...)
		masked = append(masked, "null"...)
		return append(masked, raw[end:]...), nil
	}
	return nil, errors.New("saved journal cannot be safely isolated")
}

// Mask all ambiguous journal occurrences only in a diagnostic copy. All other
// root members remain present, including duplicate and case-variant keys.
func maskAmbiguousPendingJournals(raw []byte) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("saved journal cannot be safely isolated")
	}
	out := []byte{'{'}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		if strings.EqualFold(key.(string), "Pending") {
			continue
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		name, _ := json.Marshal(key)
		out = append(out, name...)
		out = append(out, ':')
		out = append(out, value...)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if len(out) > 1 {
		out = append(out, ',')
	}
	return append(out, `"Pending":null}`...), nil
}

// projectPendingCollectionPlan replaces an unsupported fallback plan only after
// the attempt's parent passes the same checks with a valid plan. The copy is
// used solely to diagnose the journal; the original record is never written.
func projectPendingCollectionPlan(raw []byte) ([]byte, bool, error) {
	paths := [][]string{
		{"Lookup", "Collection"},
		{"DraftResolution", "Collection"},
		{"TitleResolution", "Collection"},
		{"RefreshedTitleResolution", "Collection"},
		{"LinkPrior", "Review", "Lookup", "Collection"},
		{"LinkPrior", "Review", "DraftResolution", "Collection"},
	}
	var project func([]byte, []string) ([]byte, bool, error)
	project = func(value []byte, path []string) ([]byte, bool, error) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(value, &fields) != nil || fields == nil {
			return value, false, nil
		}
		key := ""
		for name := range fields {
			if strings.EqualFold(name, path[0]) {
				key = name
				break
			}
		}
		if key == "" {
			return value, false, nil
		}
		if len(path) > 1 {
			child, changed, err := project(fields[key], path[1:])
			if err != nil || !changed {
				return value, changed, err
			}
			fields[key] = child
			out, err := json.Marshal(fields)
			return out, true, err
		}
		var attempt CollectionAttempt
		if json.Unmarshal(fields[key], &attempt) == nil {
			return value, false, nil
		}
		var collection map[string]json.RawMessage
		if json.Unmarshal(fields[key], &collection) != nil || collection == nil {
			return value, false, nil
		}
		planKey := ""
		for name := range collection {
			if strings.EqualFold(name, "Plan") {
				planKey = name
				break
			}
		}
		if planKey == "" {
			return value, false, nil
		}
		plan := bytes.TrimSpace(collection[planKey])
		if len(plan) > 0 && plan[0] == '{' {
			if err := checkEditionRawEvidence(plan, reflect.TypeOf(CollectionPlanStep{}), 0); err != nil {
				return nil, false, err
			}
		} else if len(plan) > 0 && plan[0] == '[' {
			var steps []json.RawMessage
			if err := json.Unmarshal(plan, &steps); err != nil {
				return nil, false, err
			}
			for _, step := range steps {
				step = bytes.TrimSpace(step)
				if len(step) > 0 && step[0] == '[' {
					return nil, false, errors.New("nested collection plan cannot be safely isolated")
				}
				if err := checkEditionRawEvidence(step, reflect.TypeOf(CollectionPlanStep{}), 0); err != nil {
					return nil, false, err
				}
			}
		}
		delete(collection, planKey)
		collection["Plan"] = json.RawMessage(`[{"Store":"CN","Status":"empty"},{"Store":"HK","Status":"empty"},{"Store":"TW","Status":"empty"}]`)
		projected, err := json.Marshal(collection)
		if err != nil {
			return nil, false, err
		}
		if json.Unmarshal(projected, &attempt) != nil {
			return value, false, nil
		}
		fields[key] = projected
		out, err := json.Marshal(fields)
		return out, true, err
	}
	changed := false
	for _, path := range paths {
		var projected bool
		var err error
		raw, projected, err = project(raw, path)
		if err != nil {
			return nil, false, err
		}
		changed = changed || projected
	}
	return raw, changed, nil
}

// checkPendingGenreHistoryRemainder keeps prior corrections and other decision
// fields visible when the genre diagnostic removes a whole history. Only the
// genre previews are projected away in this read-only check.
func checkPendingGenreHistoryRemainder(raw []byte) error {
	var job struct {
		PublishedChineseGenreHistory json.RawMessage
		LinkPrior                    json.RawMessage
	}
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	histories := []json.RawMessage{job.PublishedChineseGenreHistory}
	if len(job.LinkPrior) != 0 && !bytes.Equal(bytes.TrimSpace(job.LinkPrior), []byte("null")) {
		var link struct{ Review json.RawMessage }
		if err := json.Unmarshal(job.LinkPrior, &link); err != nil {
			return err
		}
		if len(link.Review) != 0 && !bytes.Equal(bytes.TrimSpace(link.Review), []byte("null")) {
			var review struct{ PublishedChineseGenreHistory json.RawMessage }
			if err := json.Unmarshal(link.Review, &review); err != nil {
				return err
			}
			histories = append(histories, review.PublishedChineseGenreHistory)
		}
	}
	for _, history := range histories {
		history = bytes.TrimSpace(history)
		if len(history) == 0 {
			continue
		}
		if history[0] != '[' && history[0] != '{' {
			// A scalar cannot contain correction evidence. It remains part of
			// the unsupported genre history in the original saved record.
			continue
		}
		var entries []json.RawMessage
		if history[0] == '{' {
			entries = []json.RawMessage{history}
		} else if err := json.Unmarshal(history, &entries); err != nil {
			return err
		}
		for _, entry := range entries {
			entry = bytes.TrimSpace(entry)
			if len(entry) == 0 || entry[0] == '[' {
				return errors.New("nested genre history cannot be safely isolated")
			}
			if entry[0] != '{' {
				continue
			}
			if err := checkEditionRawEvidence(entry, reflect.TypeOf(PublishedChineseGenreDecision{}), 0); err != nil {
				return err
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(entry, &fields); err != nil {
				return err
			}
			for key, value := range fields {
				switch {
				case strings.EqualFold(key, "Preview"):
					fields[key] = json.RawMessage(`{}`)
				case strings.EqualFold(key, "PriorCorrection") && !bytes.Equal(bytes.TrimSpace(value), []byte("null")):
					var err error
					fields[key], err = genreDiagnosticCopy(value, "correction")
					if err != nil {
						return err
					}
				}
			}
			projected, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			strict := json.NewDecoder(bytes.NewReader(projected))
			strict.DisallowUnknownFields()
			var decision PublishedChineseGenreDecision
			if err := strict.Decode(&decision); err != nil {
				return err
			}
			encoded, err := json.Marshal(decision)
			if err != nil {
				return err
			}
			var before, after any
			original := json.NewDecoder(bytes.NewReader(projected))
			original.UseNumber()
			reencoded := json.NewDecoder(bytes.NewReader(encoded))
			reencoded.UseNumber()
			if original.Decode(&before) != nil || reencoded.Decode(&after) != nil || !preservesPublishedValues(before, after) {
				return fmt.Errorf("%w: published genre history would lose non-genre evidence", ErrEditionUnsupported)
			}
		}
	}
	return nil
}

// projectLinkedGenreUnknown isolates one unsupported bridge field only for a
// journal diagnostic. Its known fields must still form a valid bridge.
func projectLinkedGenreUnknown(raw []byte) ([]byte, bool, error) {
	var job, link, review, bridge map[string]json.RawMessage
	field := func(object map[string]json.RawMessage, wanted string) (string, json.RawMessage) {
		for key, value := range object {
			if strings.EqualFold(key, wanted) {
				return key, value
			}
		}
		return "", nil
	}
	if json.Unmarshal(raw, &job) != nil {
		return raw, false, nil
	}
	linkKey, linkRaw := field(job, "LinkPrior")
	if json.Unmarshal(linkRaw, &link) != nil {
		return raw, false, nil
	}
	reviewKey, reviewRaw := field(link, "Review")
	if json.Unmarshal(reviewRaw, &review) != nil {
		return raw, false, nil
	}
	bridgeKey, original := field(review, "FirstChineseGenre")
	if json.Unmarshal(original, &bridge) != nil || bridge == nil {
		return raw, false, nil
	}
	if len(original) > maxRecordingObservationBytes {
		return raw, false, nil
	}
	typ := reflect.TypeOf(FirstChineseGenreBridge{})
	unknown := ""
	for name := range bridge {
		known := false
		for i := 0; i < typ.NumField(); i++ {
			if strings.EqualFold(name, typ.Field(i).Name) {
				known = true
				break
			}
		}
		if !known {
			if unknown != "" {
				return raw, false, nil
			}
			unknown = name
		}
	}
	if unknown == "" {
		return raw, false, nil
	}
	delete(bridge, unknown)
	clean, err := json.Marshal(bridge)
	if err != nil {
		return nil, false, err
	}
	var checked FirstChineseGenreBridge
	if json.Unmarshal(clean, &checked) != nil {
		return raw, false, nil
	}
	review[bridgeKey] = clean
	if link[reviewKey], err = json.Marshal(review); err != nil {
		return nil, false, err
	}
	if job[linkKey], err = json.Marshal(link); err != nil {
		return nil, false, err
	}
	clean, err = json.Marshal(job)
	return clean, err == nil, err
}

// Check the raw journal before any typed rewrite. A diagnostic masks only the
// journal and independently unsupported evidence in memory.
func checkRawPendingJournal(q holdQuery, id int64, raw string) (Job, error) {
	return checkRawPendingJournalWithSourceLimit(q, id, raw, 0)
}

func checkRawPendingJournalWithSourceLimit(q holdQuery, id int64, raw string, sourceLimit int) (Job, error) {
	readSource := func() (string, error) {
		var source string
		if sourceLimit == 0 {
			err := q.QueryRow("SELECT source FROM jobs WHERE id=?", id).Scan(&source)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				err = rawJournalReadError{err}
			}
			return source, err
		}
		var bounded sql.NullString
		if err := q.QueryRow("SELECT CASE WHEN octet_length(source) <= ? THEN source END FROM jobs WHERE id=?", sourceLimit, id).Scan(&bounded); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", err
			}
			return "", rawJournalReadError{err}
		}
		return bounded.String, nil
	}
	var heldHash string
	err := q.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", id).Scan(&heldHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Job{}, rawJournalReadError{err}
	}
	if err == nil && heldHash != editionBodyDigest(raw) {
		return Job{}, errors.New("held job body does not match its saved digest")
	}
	// A later alias can conceal an earlier unsupported journal from typed decode.
	// Refuse that ambiguous record rather than isolating an unproven identity.
	ambiguousUnsupported := false
	if rejectRepeatedLayoutFields([]byte(raw), "Pending") != nil {
		if id <= 0 || !validJSONUnicode([]byte(raw)) {
			return Job{}, errors.New("cannot safely identify job with ambiguous publication journals")
		}
		if err := rejectRepeatedLayoutFields([]byte(raw), "ID", "Source"); err != nil {
			return Job{}, err
		}
		var identity struct {
			ID     int64
			Source string
		}
		if err := json.Unmarshal([]byte(raw), &identity); err != nil {
			return Job{}, err
		}
		source, err := readSource()
		if err != nil {
			return Job{}, err
		}
		if identity.ID != id || source == "" || identity.Source != source {
			return Job{}, errors.New("saved job identifier or source does not match its row key")
		}
		d := json.NewDecoder(strings.NewReader(raw))
		if token, err := d.Token(); err != nil {
			return Job{}, err
		} else if token != json.Delim('{') {
			return Job{}, errors.New("saved job must be an object")
		}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return Job{}, err
			}
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return Job{}, err
			}
			if !strings.EqualFold(key.(string), "Pending") || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				continue
			}
			var journal Journal
			strict := json.NewDecoder(bytes.NewReader(value))
			strict.DisallowUnknownFields()
			if strict.Decode(&journal) != nil || checkEditionRawEvidence(value, reflect.TypeOf(Journal{}), 0) != nil || checkJournalEvidence(value) != nil {
				ambiguousUnsupported = true
			}
		}
	}
	var fields struct{ Pending json.RawMessage }
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return Job{}, err
	}
	if !ambiguousUnsupported && (len(fields.Pending) == 0 || bytes.Equal(bytes.TrimSpace(fields.Pending), []byte("null"))) {
		return Job{}, nil
	}
	var journal Journal
	decoder := json.NewDecoder(bytes.NewReader(fields.Pending))
	decoder.DisallowUnknownFields()
	strictErr := decoder.Decode(&journal)
	rawErr := checkEditionRawEvidence(fields.Pending, reflect.TypeOf(Journal{}), 0)
	nullErr := checkJournalEvidence(fields.Pending)
	if !ambiguousUnsupported && strictErr == nil && rawErr == nil && nullErr == nil && validJSONUnicode([]byte(raw)) {
		return Job{}, nil
	}
	if len(raw) > MaxInitialRecordBytes || !validJSONUnicode([]byte(raw)) {
		return Job{}, errors.New("saved journal cannot be safely isolated")
	}
	if id <= 0 {
		return Job{}, errors.New("saved job identifier must be positive")
	}
	if _, err := readHeldJobState([]byte(raw)); err != nil {
		return Job{}, err
	}
	if err := rejectRepeatedLayoutFields([]byte(raw), "ID", "Source"); err != nil {
		return Job{}, err
	}
	var masked []byte
	if ambiguousUnsupported {
		masked, err = maskAmbiguousPendingJournals([]byte(raw))
	} else {
		if err = rejectRepeatedLayoutFields([]byte(raw), "Pending"); err != nil {
			return Job{}, err
		}
		masked, err = maskPendingJournal([]byte(raw))
	}
	if err != nil {
		return Job{}, errors.New("saved journal cannot be safely isolated")
	}
	if err = checkEditionRawEvidence(masked, reflect.TypeOf(Job{}), 0); err != nil {
		return Job{}, err
	}
	if err = checkProfileDiagnosticKeys(masked); err != nil {
		return Job{}, err
	}
	masked, _, err = projectLinkedGenreUnknown(masked)
	if err != nil {
		return Job{}, err
	}
	placeholder, err := json.Marshal(ImportedAlbumArtistCredit{Order: []string{"held"}})
	if err != nil {
		return Job{}, err
	}
	masked, imported, err := scrubHeldImported(masked, importedAlbumArtistPaths(), placeholder, 0)
	if err != nil {
		return Job{}, err
	}
	// Replace only malformed imported album snapshots in the diagnostic copy.
	// Parent decisions and history remain subject to their normal checks.
	epoch := uint64(0)
	stamp := time.Unix(1, 0).UTC()
	albumPlaceholder := ImportedAlbumTitle{Source: "held", SourceHash: "held", Title: "held", Note: "held", NonMixedNote: "other", IdentityReference: "held", ReviewRevision: 1, Order: []string{"held"}, PriorityEpoch: &epoch, TitleAt: stamp, NonMixedAt: stamp}
	albumPlaceholder.Seal = albumPlaceholder.reference()
	albumJSON, err := json.Marshal(albumPlaceholder)
	if err != nil {
		return Job{}, err
	}
	var albumPaths [][]string
	for _, path := range importedAlbumDecisionPaths() {
		if path[len(path)-1] == "HistoricalAlbumTitles" {
			albumPaths = append(albumPaths, append(append([]string{}, path...), "Conversion", "Imported"))
		} else {
			albumPaths = append(albumPaths, append(append([]string{}, path...), "Imported"))
		}
	}
	masked, album, err := maskInvalidImportedDecisions(masked, albumPaths, func(value []byte) bool {
		if !bytes.HasPrefix(bytes.TrimSpace(value), []byte("{")) {
			return false
		}
		// Reject unrelated wire errors before replacing the invalid snapshot.
		type plain ImportedAlbumTitle
		strict := json.NewDecoder(bytes.NewReader(value))
		strict.DisallowUnknownFields()
		if strict.Decode(new(plain)) != nil || checkOptionalSnapshot(value, "Stale") != nil {
			return false
		}
		var snapshot ImportedAlbumTitle
		return json.Unmarshal(value, &snapshot) != nil
	}, albumJSON)
	if err != nil {
		return Job{}, err
	}
	pending := bytes.TrimSpace(fields.Pending)
	if album && !ambiguousUnsupported && !bytes.HasPrefix(pending, []byte("{")) && !bytes.HasPrefix(pending, []byte("[")) {
		return Job{}, errors.New("saved journal must be an object or array")
	}
	if err = checkEditionRawEvidence(masked, reflect.TypeOf(Job{}), 0); err != nil {
		return Job{}, err
	}
	genreFound, genreErr := checkPublishedGenreWire(masked)
	independentGenre := genreFound && genreErr != nil
	if independentGenre {
		if err := checkPendingGenreHistoryRemainder(masked); err != nil {
			return Job{}, err
		}
		masked, err = genreDiagnosticCopy(masked, "job")
		if err != nil {
			return Job{}, err
		}
	}
	masked, _, err = projectPendingCollectionPlan(masked)
	if err != nil {
		return Job{}, err
	}
	if err = checkProfileDiagnosticKeys(masked); err != nil {
		return Job{}, err
	}
	if imported || album {
		if err = checkInspectionJobWire(masked); err != nil {
			return Job{}, err
		}
	}
	j, err := decodeJob(id, string(masked))
	if err != nil {
		return Job{}, err
	}
	strict := json.NewDecoder(bytes.NewReader(masked))
	strict.DisallowUnknownFields()
	if err = strict.Decode(new(Job)); err != nil {
		return Job{}, err
	}
	source, err := readSource()
	if err != nil {
		return Job{}, err
	}
	if source == "" || j.Source != source {
		return Job{}, errors.New("saved job source does not match its row key")
	}
	if err = checkSavedProfile(masked, j); err != nil {
		return Job{}, err
	}
	if ambiguousUnsupported {
		if j.State != "held" && !independentGenre {
			return Job{}, errors.New("ambiguous publication journals contain unsupported evidence")
		}
		return j, fmt.Errorf("%w: ambiguous duplicate publication journals contain unsupported evidence", errUnsupportedPendingJournal)
	}
	return j, fmt.Errorf("%w: %v", errUnsupportedPendingJournal, errors.Join(strictErr, rawErr, nullErr))
}
