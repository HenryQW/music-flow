package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ApprovalInput is the complete ordinary approval choice. Separate title,
// artist, relationship, release, lyric and instrumental decisions stay on Job.
type ApprovalInput struct {
	Metadata                                                    Metadata
	Note, IdentifierNote                                        string
	SameIdentity, KeepEvidence, KeepFingerprint, ImportComplete bool
	Profile                                                     int
}

// InitialReview is unapproved and valid only at this exact saved revision.
// Any later job save removes it. It grants no worker or release-value authority.
type InitialReview struct {
	Revision           int
	Source, SourceHash string
	Order              []string
	Input              ApprovalInput
	SeparateDraftNote  bool `json:",omitempty"`
	At                 time.Time
}

// LegacyBatchDraftNote identifies the old batch value before it can become
// ordinary approval evidence. New reviews keep these notes separate.
func (j Job) LegacyBatchDraftNote() bool {
	return j.InitialReview != nil && !j.InitialReview.SeparateDraftNote && j.DraftNote != "" && j.DraftNote == j.InitialReview.Input.Note
}

// InitialMember freezes both the reviewed state and its effective approval.
// Neither snapshot is a stored approval or a queue entry.
type InitialMember struct{ Before, After Job }

// InitialAuthority binds record presence as well as acceptance. A missing or
// unaccepted record grants no mapping authority, but later acceptance is stale.
type InitialAuthority struct {
	Present, Accepted bool
	Revision          int
	Hash              string
}

type InitialPreview struct {
	Composers map[int64]InitialAuthority
	Number    int64 `json:"-"`
	Members   []InitialMember
	Releases  map[int64]map[int64]Membership
	Order     []string
	Discovery Discovery
	At        time.Time
}

type InitialPage struct {
	Preview   *InitialPreview
	Jobs      []Job
	Discovery Discovery
	Problem   string
}

const (
	MaxInitialTracks = 1000
	// Job admission precedes job decode; selected composer admission is separate.
	MaxInitialJobs          = 1000
	MaxInitialJobBytes      = 8 << 20
	MaxInitialRecordBytes   = 512 << 10
	MaxInitialPreviewBytes  = 24 << 20
	MaxInitialComposerBytes = 8388608
)

var ErrInitialCapacity = errors.New("initial-library capacity exceeded: at most 1,000 saved jobs, 8,388,608 encoded job bytes in total and 524,288 bytes per job, including unselected jobs; use individual approvals")
var errInitialSaveSize = fmt.Errorf("%w; proposed saved jobs do not fit; select fewer reviews or use individual approvals", ErrInitialCapacity)
var errInitialRecord = errors.New("initial-library save refused: a selected job has unsupported saved data; use a service version that supports it; no changes were saved")
var errInitialSourceSize = errors.New("initial-library source exceeds the safe size; no changes were saved")
var errInitialPreviewSize = fmt.Errorf("%w; a saved preview must contain 1 to 1,000 members and fit within 25,165,824 bytes; select fewer reviews and preview again", ErrInitialCapacity)

// CheckInitialCapacity only supplies an early refusal. Initial read methods
// must recheck capacity under the same lock as their reads.
func (s *Store) CheckInitialCapacity() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkInitialCapacity()
}

func (s *Store) checkInitialCapacity() error { return checkInitialReplacement(s.db) }

// Admit distinct relevant records, including unaccepted drafts, before decoding
// any composer record. Many jobs in one release count its stored bytes once.
func (s *Store) checkInitialComposers(jobs []Job) error {
	return checkInitialComposersFrom(s.db, jobs)
}

func checkInitialComposersFrom(q interface{ QueryRow(string, ...any) *sql.Row }, jobs []Job) error {
	seen := map[int64]bool{}
	var total int64
	for _, j := range jobs {
		var releases []int64
		if j.Release != nil {
			releases = append(releases, j.Release.ID)
		}
		if j.DraftClassical != nil {
			releases = append(releases, j.DraftClassical.Release)
		}
		for _, id := range releases {
			if seen[id] {
				continue
			}
			seen[id] = true
			var size int64
			if err := q.QueryRow("SELECT coalesce(sum(octet_length(body)),0) FROM release_composers WHERE release=?", id).Scan(&size); err != nil {
				return err
			}
			total += size
			if size > maxComposerBytes || total > MaxInitialComposerBytes {
				return fmt.Errorf("%w; relevant composer records must fit within 8,388,608 encoded bytes in total and 1,048,576 bytes per release, including unaccepted drafts", ErrInitialCapacity)
			}
		}
	}
	return nil
}

// Admit only the prepared/selected jobs' distinct records before any composer
// decode. Group checks need other jobs' metadata, not their composer records.
func (s *Store) initialComposers(jobs []Job, selected map[int64]int) (map[int64]mappingAuthority, error) {
	return s.initialComposersObserved(jobs, selected, nil)
}

func (s *Store) initialComposersObserved(jobs []Job, selected map[int64]int, observations composerObservations) (map[int64]mappingAuthority, error) {
	var relevant []Job
	for _, j := range jobs {
		if _, ok := selected[j.ID]; ok {
			relevant = append(relevant, j)
		}
	}
	if err := s.checkInitialComposers(relevant); err != nil {
		return nil, err
	}
	out := map[int64]mappingAuthority{}
	for _, j := range relevant {
		if j.Release == nil {
			continue
		}
		if _, ok := out[j.Release.ID]; ok {
			continue
		}
		p, err := composerRecordObserved(s.db, j.Release.ID, observations)
		if err != nil {
			return nil, err
		}
		out[j.Release.ID] = inspectMappingAuthority(p)
	}
	return out, nil
}

func initialAuthority(composers map[int64]mappingAuthority) map[int64]InitialAuthority {
	out := map[int64]InitialAuthority{}
	for id, p := range composers {
		out[id] = InitialAuthority{Present: p.Version != 0, Accepted: !p.AcceptedAt.IsZero(), Revision: p.Revision, Hash: p.hash}
	}
	return out
}

// Use tx during a write transaction: the store has one connection. Count
// unselected records from raw bytes, not typed re-encoding.
func checkInitialReplacement(q interface {
	QueryRow(string, ...any) *sql.Row
}, jobs ...*Job) error {
	var count, size, largest int64
	if err := q.QueryRow("SELECT count(*), coalesce(sum(octet_length(body)),0), coalesce(max(octet_length(body)),0) FROM jobs").Scan(&count, &size, &largest); err != nil {
		return err
	}
	if count > MaxInitialJobs || size > MaxInitialJobBytes || largest > MaxInitialRecordBytes {
		return ErrInitialCapacity
	}
	// Preview retirement can add imported evidence during save. Project that
	// transaction-local history after admitting the bodies that it reads.
	if tx, ok := q.(*sql.Tx); ok && len(jobs) != 0 {
		if err := guardImportedAlbumArtistSaves(tx, jobs...); err != nil {
			return err
		}
	}
	for _, j := range jobs {
		if err := checkPreviewRetirement(*j); err != nil {
			return err
		}
		var raw string
		if err := q.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
			return err
		}
		if _, err := checkRawEditionFields(raw, hasEditionRecord(*j)); err != nil {
			return err
		}
		// A typed save would silently remove unknown structured evidence.
		// Tag and other map keys remain valid; only selected records are saved.
		var stored Job
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&stored); err != nil {
			return errInitialRecord
		}
		b, err := json.Marshal(jobForSave(*j))
		if err != nil {
			return err
		}
		if len(b) > MaxInitialRecordBytes {
			return errInitialSaveSize
		}
		size += int64(len(b) - len(raw))
	}
	if size > MaxInitialJobBytes {
		return errInitialSaveSize
	}
	return nil
}

// InitialJob admits and reads the input for preparation under one store lock.
func (s *Store) InitialJob(id int64) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkInitialCapacity(); err != nil {
		return Job{}, err
	}
	j, err := s.initialJob(id)
	if err != nil {
		return Job{}, err
	}
	if err = s.checkInitialComposers([]Job{j}); err != nil {
		return Job{}, err
	}
	return j, nil
}

// InitialReviewView contains only admitted data for the preparation response.
// Current permits submitted edits only while the source and review are current.
type InitialReviewView struct {
	Job           Job
	ReleaseValues ReleaseReusePage
	Current       bool
}

func (s *Store) InitialReviewView(id int64, rev int, sourceHash string) (InitialReviewView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := InitialReviewView{}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if err = checkInitialReplacement(tx); err != nil {
		return p, err
	}
	var raw, source sql.NullString
	if err = tx.QueryRow("SELECT CASE WHEN octet_length(body)<=? THEN body END, CASE WHEN octet_length(source)<=? THEN source END FROM jobs WHERE id=?", MaxInitialRecordBytes, MaxInitialRecordBytes, id).Scan(&raw, &source); err != nil {
		return p, err
	}
	if !raw.Valid {
		return p, ErrInitialCapacity
	}
	j, err := decodeJob(id, raw.String)
	if err != nil {
		return p, err
	}
	if err = checkInitialComposersFrom(tx, []Job{j}); err != nil {
		return p, err
	}
	if err = tx.Commit(); err != nil {
		return p, err
	}
	if source.Valid {
		j.reviewObservation = &reviewObservation{body: raw.String, source: source.String}
	}
	p.Job = j
	if j.State == "review" && j.Approved == nil && j.Pending == nil && (j.Release != nil || j.DraftRelease != nil) {
		if j.reviewObservation != nil {
			p.ReleaseValues, err = s.reviewReleaseValuesLocked(j.ID, j.reviewObservation)
		}
		if j.reviewObservation == nil || err != nil {
			p.ReleaseValues.Problem = "Accepted release comparison incomplete. Reload before selecting."
		}
	}
	p.Current = s.checkRelationshipSource(j, rev, sourceHash, false) == nil
	return p, nil
}

// These snapshots compare observed values. They cannot detect a change that is
// restored between reads or a replacement with identical body and source bytes.
type initialRecipientSnapshot struct {
	body, source, folder [32]byte
	length               int
}

func (s *Store) initialJobs() ([]Job, error) {
	return s.initialJobsObserved(nil)
}

func (s *Store) initialJobsObserved(snapshots map[int64]initialRecipientSnapshot) ([]Job, error) {
	if err := checkInitialReplacement(s.db); err != nil {
		return nil, err
	}
	return initialJobsRead(s.db, snapshots)
}

// Each read admits the whole set before returning it, including under the writer lock.
func initialJobsRead(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, snapshots map[int64]initialRecipientSnapshot) ([]Job, error) {
	rows, err := q.Query("SELECT id, CASE WHEN octet_length(source) <= ? THEN source END, CASE WHEN octet_length(body) <= ? THEN body END FROM jobs ORDER BY id DESC", MaxInitialRecordBytes, MaxInitialRecordBytes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	var total int
	var oversizedSource bool
	for rows.Next() {
		var id int64
		var source, raw sql.NullString
		if err = rows.Scan(&id, &source, &raw); err != nil {
			return nil, err
		}
		if !raw.Valid || len(jobs) >= MaxInitialJobs || len(raw.String) > MaxInitialJobBytes-total {
			return nil, ErrInitialCapacity
		}
		total += len(raw.String)
		j, err := decodeJob(id, raw.String)
		if err != nil {
			return nil, err
		}
		if !source.Valid {
			oversizedSource = true
		} else if snapshots != nil {
			snapshots[id] = initialRecipientSnapshot{body: sha256.Sum256([]byte(raw.String)), source: sha256.Sum256([]byte(source.String)), folder: sha256.Sum256([]byte(filepath.Dir(source.String))), length: len(raw.String)}
		}
		jobs = append(jobs, j)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if oversizedSource {
		return nil, errInitialSourceSize
	}
	return jobs, nil
}

// initialRecipientRead binds the SQL source and exact body before decoding.
// The length condition prevents a concurrent enlargement from being transferred.
func initialRecipientRead(q interface {
	QueryRow(string, ...any) *sql.Row
}, id int64, snapshot initialRecipientSnapshot) (string, error) {
	var source, raw sql.NullString
	err := q.QueryRow("SELECT CASE WHEN octet_length(source) <= ? THEN source END, CASE WHEN octet_length(body) = ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, snapshot.length, id).Scan(&source, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("selected review changed or is missing; save the complete review and preview again")
	}
	if err != nil {
		return "", err
	}
	if !raw.Valid {
		return "", errors.New("selected review changed or is missing; save the complete review and preview again")
	}
	if !source.Valid {
		return "", errInitialSourceSize
	}
	if sha256.Sum256([]byte(source.String)) != snapshot.source || sha256.Sum256([]byte(raw.String)) != snapshot.body {
		return "", errors.New("selected review changed or is missing; save the complete review and preview again")
	}
	return raw.String, nil
}

// The caller holds Store.mu and has checked initial capacity.
func (s *Store) initialJob(id int64) (Job, error) {
	var raw string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); err != nil {
		return Job{}, err
	}
	return decodeJob(id, raw)
}

const (
	initialSourceSelect = `SELECT source FROM jobs
		WHERE octet_length(source) <= ?1
		AND source = json_extract(CASE WHEN octet_length(body) <= ?1 THEN body END, '$.Source') AND id IN `
	initialSourcesByID      = initialSourceSelect + `(SELECT value FROM json_each(?2)) LIMIT ?3`
	initialSourcesByPreview = initialSourceSelect + `(
		SELECT json_extract(m.value, '$.Before.ID') FROM initial_previews p,
		json_each(CASE WHEN octet_length(p.body) <= ?3 THEN
			CASE WHEN json_array_length(p.body, '$.Members') BETWEEN 1 AND ?4 THEN p.body END
		END, '$.Members') m WHERE p.id = ?2) LIMIT ?4`
)

func initialIDs(seen map[int64]int) string {
	ids := make([]int64, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	b, _ := json.Marshal(ids) // An int64 slice always encodes.
	return string(b)
}

// initialSourceHashes reads the named sources before Store.mu is taken, so
// slow source reads do not block the worker, discovery or other pages. It
// holds no database connection while hashing. The digests are only reusable
// observations: an unread or changed file is hashed again under the lock,
// where admission and every approval check still run.
func (s *Store) initialSourceHashes(query string, args ...any) context.Context {
	ctx := context.Background()
	// This unlocked read only avoids source reads that locked admission refuses.
	if checkInitialReplacement(s.db) != nil {
		return ctx
	}
	paths, err := initialSourcePaths(s.db, query, args...)
	if err != nil {
		return ctx
	}
	hashes := earlyHashes{root: s.input, files: make(map[string]earlyHash, len(paths))}
	for _, p := range paths {
		if hash, info, err := scanHash(ctx, s.input, p); err == nil {
			hashes.files[p] = earlyHash{hash, info}
		}
	}
	return context.WithValue(ctx, earlyHashesKey{}, hashes)
}

func initialSourcePaths(db *sql.DB, query string, args ...any) ([]string, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	remaining := MaxInitialJobBytes
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if len(p) > remaining {
			return nil, ErrInitialCapacity
		}
		remaining -= len(p)
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

func (j Job) CanPrepareInitial() bool {
	return j.Classical == nil && j.State == "review" && j.Approved == nil && j.ApprovedSourceHash == "" && j.ApprovalNote == "" &&
		j.Pending == nil && len(j.Owned) == 0 && j.PublishedStem == "" && j.Replaces == 0 && j.ReplacedBy == 0 && j.LinkPrior == nil && j.Attempt == 0 && j.SkippedSourceHash == ""
}

// HasSavedInitialReview reports whether the prepared review belongs to this job revision and source.
func (j *Job) HasSavedInitialReview() bool {
	d := j.InitialReview
	return d != nil && j.CanPrepareInitial() && d.Revision == j.Revision && d.Source == j.Source && d.SourceHash == j.SourceHash
}

// PrepareInitial saves all normal approval inputs, not an approval. Actual
// source and ordinary approval checks run now and again at final consent.
func (s *Store) PrepareInitial(id int64, rev int, source string, order []string, input ApprovalInput, consent bool) error {
	if !consent {
		return errors.New("confirm saving this complete review unapproved; processing consent is separate")
	}
	if !utf8.ValidString(input.Note) || !utf8.ValidString(input.IdentifierNote) || len(input.IdentifierNote) > 2000 {
		return errors.New("review evidence must be valid text of at most 2000 bytes")
	}
	ctx := s.initialSourceHashes(initialSourcesByID, MaxInitialRecordBytes, initialIDs(map[int64]int{id: rev}), MaxInitialTracks)
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.initialJobs()
	if err != nil {
		return err
	}
	j, err := s.initialJob(id)
	if err != nil {
		return err
	}
	if !j.CanPrepareInitial() || j.Revision != rev || source == "" || source != j.SourceHash {
		return errors.New("this source or review changed, or this track is not eligible for first-approval processing")
	}
	if !slices.Equal(order, s.settings.Priority) {
		return errors.New("source order changed; review with the current order")
	}
	// Construct from a separate database read: construction must not mutate
	// the drafts or evidence kept in the unapproved review.
	candidate, err := s.initialJob(id)
	if err != nil {
		return err
	}
	composers, err := s.initialComposers(jobs, map[int64]int{id: rev})
	if err != nil {
		return err
	}
	if err = s.constructInitial(ctx, &candidate, input, jobs, composers, false, nil); err != nil {
		return err
	}
	if j.FirstChineseGenre != nil {
		next, e := s.advanceFirstChineseGenre(j, *j.FirstChineseGenre, genreConversionInitial, nil, true)
		if e != nil {
			return e
		}
		j.FirstChineseGenre, j.genreConversionTransition = &next, true
	}
	if j.LegacyBatchDraftNote() {
		j.DraftNote = ""
	}
	values := map[string]string{}
	for _, key := range Core {
		values[key] = input.Metadata.Value(key)
	}
	if err = j.setDraft(values); err != nil {
		return err
	}
	j.InitialReview = &InitialReview{Revision: rev + 1, Source: j.Source, SourceHash: j.SourceHash, Order: slices.Clone(order), Input: input, SeparateDraftNote: true, At: time.Now().UTC()}
	j.decision = "Complete first-approval review saved unapproved. No processing or file changes."
	return s.update(func(tx *sql.Tx) error {
		if err := s.checkEditionSupplierSnapshot(tx, j); err != nil {
			return err
		}
		return checkInitialReplacement(tx, &j)
	}, &j)
}

func (s *Store) constructInitial(ctx context.Context, j *Job, input ApprovalInput, jobs []Job, composers map[int64]mappingAuthority, deferDateGroupCheck bool, observations composerObservations) error {
	if !j.CanPrepareInitial() {
		return errors.New("this track is not eligible for first-approval processing")
	}
	if strings.TrimSpace(input.Note) == "" {
		return errors.New("record the evidence used for this manual identity decision (up to 2000 characters)")
	}
	// Accepted classification is individual-approval only.
	if j.DraftClassification != nil {
		return errClassificationDraft
	}
	if err := s.constructApprovalObserved(ctx, j, j.Revision, input.Metadata, input.Note, input.SameIdentity, input.KeepEvidence, input.KeepFingerprint, input.ImportComplete, input.Profile, jobs, composers, deferDateGroupCheck, nil, observations, nil); err != nil {
		return err
	}
	// This is only a proposal. Normalize only the new processing acceptance;
	// all identity, principal, mapping and release consent times stay exact.
	if j.Classical != nil {
		j.Classical.AcceptedAt = time.Time{}
	}
	if j.AcceptedEditionReuse != nil {
		j.AcceptedEditionReuse.ApprovedAt = time.Time{}
	}
	return nil
}

func initialReleases(jobs []Job, selected []InitialMember) map[int64]map[int64]Membership {
	out := map[int64]map[int64]Membership{}
	for _, row := range selected {
		if r := row.Before.Release; r != nil {
			if _, saved := out[r.ID]; saved {
				continue
			}
			group := map[int64]Membership{}
			for _, member := range members(jobs, r.ID) {
				group[member.ID] = *member.Release
			}
			out[r.ID] = group
		}
	}
	return out
}

// initialCandidates rechecks saved inputs against current approved authority,
// then validates the complete proposed set. Proposed members must never supply
// accepted release values to another member.
func (s *Store) initialCandidates(jobs []Job, seen map[int64]int, composers map[int64]mappingAuthority) ([]InitialMember, error) {
	return s.initialCandidatesObserved(context.Background(), jobs, seen, composers, nil, nil)
}

func (s *Store) initialCandidatesObserved(ctx context.Context, jobs []Job, seen map[int64]int, composers map[int64]mappingAuthority, snapshots map[int64]initialRecipientSnapshot, observations composerObservations) ([]InitialMember, error) {
	if len(seen) == 0 || len(seen) > MaxInitialTracks {
		return nil, fmt.Errorf("select 1 to %d saved reviews", MaxInitialTracks)
	}
	var rows []InitialMember
	for _, j := range jobs {
		rev, selected := seen[j.ID]
		if !selected {
			continue
		}
		if j.DraftClassification != nil {
			return nil, fmt.Errorf("%s: %w", j.Source, errClassificationDraft)
		}
		d := j.InitialReview
		if j.Revision != rev || !j.HasSavedInitialReview() {
			return nil, fmt.Errorf("%s: selected review changed; save the complete review and preview again", j.Source)
		}
		if !slices.Equal(d.Order, s.settings.Priority) {
			return nil, errors.New("source order changed; save the complete reviews and preview again")
		}
		if snapshots != nil && sha256.Sum256([]byte(j.Source)) != snapshots[j.ID].source {
			return nil, errors.New("selected review source does not match the saved job; preview again")
		}
		var candidate Job
		var err error
		if snapshots == nil {
			candidate, err = s.initialJob(j.ID)
		} else {
			var raw string
			raw, err = initialRecipientRead(s.db, j.ID, snapshots[j.ID])
			if err == nil {
				candidate, err = decodeJob(j.ID, raw)
			}
		}
		if err != nil {
			return nil, err
		}
		// Check dates once against the complete combined selection below.
		if err = s.constructInitial(ctx, &candidate, d.Input, jobs, composers, true, observations); err != nil {
			return nil, fmt.Errorf("%s: %w", j.Source, err)
		}
		rows = append(rows, InitialMember{Before: j, After: candidate})
	}
	if len(rows) != len(seen) {
		return nil, errors.New("a selected track is missing; nothing was approved")
	}
	combined := slices.Clone(jobs)
	for _, row := range rows {
		for i := range combined {
			if combined[i].ID == row.Before.ID {
				combined[i] = row.After
			}
		}
	}
	if err := s.checkInitialReviewedDates(combined, rows); err != nil {
		return nil, err
	}
	checkedReleases := map[int64]bool{}
	for _, row := range rows {
		// The complete combined release needs one consistency check, not one per
		// member. Unassociated tracks still need their individual fresh folder check.
		if r := row.Before.Release; r != nil {
			if checkedReleases[r.ID] {
				continue
			}
			checkedReleases[r.ID] = true
		}
		// Keep Fresh and folder semantics from Before. Supply only the prospective
		// identity from After, alongside the existing prospective metadata.
		before := row.Before
		before.AcceptedRecordingIdentity = row.After.AcceptedRecordingIdentity
		if err := checkApprovalGroup(combined, before, *row.After.Approved); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func (s *Store) checkInitialReviewedDates(combined []Job, rows []InitialMember) error {
	groups := make(map[reviewedDateGroupKey][]Job)
	for _, j := range combined {
		if j.Approved != nil && j.State != "replaced" {
			key := dateGroupKey(j)
			groups[key] = append(groups[key], j)
		}
	}
	checked := make(map[reviewedDateGroupKey]bool)
	for _, row := range rows {
		if strings.TrimSpace(row.After.Approved.Value("DATE")) == "" {
			continue
		}
		key := dateGroupKey(row.Before)
		group := groups[key]
		if !checked[key] {
			// Include every saved marker, even an unexpected one on a fresh job.
			if err := s.checkReviewedDateEvidenceBounded(group, 0, nil, MaxInitialRecordBytes); err != nil {
				return err
			}
			checked[key] = true
		}
		if err := checkReviewedDateValues(group, row.Before, *row.After.Approved); err != nil {
			return err
		}
	}
	return nil
}

// The snapshot compares observed bytes; an edit restored before the writer read,
// or recreation of the same ID with identical bytes, cannot be detected.
type initialPreviewSnapshot struct {
	body   [32]byte
	length int
}

func (s *Store) initialPreview() (*InitialPreview, error) {
	return s.initialPreviewObserved(nil)
}

func (s *Store) initialPreviewObserved(snapshot *initialPreviewSnapshot) (*InitialPreview, error) {
	p := &InitialPreview{}
	var raw sql.NullString
	err := s.db.QueryRow("SELECT id, CASE WHEN octet_length(body) <= ? THEN body END FROM initial_previews ORDER BY id DESC LIMIT 1", MaxInitialPreviewBytes).Scan(&p.Number, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !raw.Valid {
		return nil, errInitialPreviewSize
	}
	// json_each keeps duplicate keys and decodes escaped names. EqualFold
	// matches encoding/json's Unicode field matching, unlike SQLite NOCASE.
	// Check every matching array before decoding any typed member: Go reads
	// repeated fields in order, even when a later field replaces their value.
	rows, err := s.db.Query("SELECT key, CASE WHEN type='array' THEN json_array_length(value) ELSE 0 END FROM json_each(?)", raw.String)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := 0
	for rows.Next() {
		var key sql.NullString
		var count int
		if err = rows.Scan(&key, &count); err != nil {
			return nil, err
		}
		if strings.EqualFold(key.String, "Members") {
			if members != 0 {
				return nil, fmt.Errorf("%w; saved preview has repeated Members fields", errInitialPreviewSize)
			}
			if count < 1 || count > MaxInitialTracks {
				return nil, errInitialPreviewSize
			}
			members = count
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if members == 0 {
		return nil, errInitialPreviewSize
	}
	if err = checkInitialInspectionWires([]byte(raw.String)); err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw.String), p); err != nil {
		return nil, err
	}
	seen := make(map[int64]bool, len(p.Members))
	for _, row := range p.Members {
		if seen[row.Before.ID] || row.Before.ID != row.After.ID {
			return nil, errors.New("saved initial-library preview has repeated or mismatched job identifiers; preview again")
		}
		seen[row.Before.ID] = true
	}
	if snapshot != nil {
		*snapshot = initialPreviewSnapshot{body: sha256.Sum256([]byte(raw.String)), length: len(raw.String)}
	}
	return p, nil
}

// PreviewInitial freezes only explicitly selected saved reviews. New arrivals
// never join it, and a stale selected review can never be silently omitted.
func (s *Store) PreviewInitial(seen map[int64]int) (int64, error) {
	ctx := context.Background()
	if len(seen) != 0 && len(seen) <= MaxInitialTracks {
		ctx = s.initialSourceHashes(initialSourcesByID, MaxInitialRecordBytes, initialIDs(seen), MaxInitialTracks)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(seen) == 0 || len(seen) > MaxInitialTracks {
		return 0, fmt.Errorf("select 1 to %d saved reviews", MaxInitialTracks)
	}
	jobs, err := s.initialJobs()
	if err != nil {
		return 0, err
	}
	composers, err := s.initialComposers(jobs, seen)
	if err != nil {
		return 0, err
	}
	rows, err := s.initialCandidatesObserved(ctx, jobs, seen, composers, nil, nil)
	if err != nil {
		return 0, err
	}
	p := InitialPreview{Members: rows, Composers: initialAuthority(composers), Releases: initialReleases(jobs, rows), Order: slices.Clone(s.settings.Priority), Discovery: s.discovery, At: time.Now().UTC()}
	raw, err := encodeInitial(p)
	if err != nil {
		return 0, err
	}
	err = s.update(func(tx *sql.Tx) error {
		if err := checkFrozenInitialRecords(tx); err != nil {
			return err
		}
		for _, row := range p.Members {
			if err := s.checkEditionSupplierSnapshot(tx, row.Before); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM initial_previews"); err != nil {
			return err
		}
		res, err := tx.Exec("INSERT INTO initial_previews(body) VALUES(?)", string(raw))
		if err != nil {
			return err
		}
		p.Number, err = res.LastInsertId()
		if err != nil {
			return err
		}
		return checkInitialReplacement(tx, initialApprovals(p.Members, p.Number)...)
	})
	if err != nil {
		return 0, err
	}
	return p.Number, nil
}

// A new preview must not erase unsupported frozen evidence.
func checkFrozenInitialRecords(tx *sql.Tx) error {
	rows, err := tx.Query("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM initial_previews", MaxInitialPreviewBytes)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw sql.NullString
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if !raw.Valid {
			return errInitialPreviewSize
		}
		if err := checkInitialInspectionWires([]byte(raw.String)); err != nil {
			return err
		}
	}
	return rows.Err()
}

// initialJSON retains at most the admitted preview bytes. Encode one member at
// a time: Encoder.Encode on the whole preview would allocate it before Write.
// Each member comes from a size-checked record, with no provider requests.
type initialJSON struct{ bytes.Buffer }

func (b *initialJSON) Write(p []byte) (int, error) {
	if len(p) > MaxInitialPreviewBytes-b.Len() {
		return 0, errInitialPreviewSize
	}
	return b.Buffer.Write(p)
}

func encodeInitial(p InitialPreview) ([]byte, error) {
	b := &initialJSON{*bytes.NewBuffer(make([]byte, 0, MaxInitialPreviewBytes))}
	b.Write([]byte(`{"Members":[`))
	enc := json.NewEncoder(b)
	for i := range p.Members {
		if i > 0 {
			if _, err := b.Write([]byte(",")); err != nil {
				return nil, err
			}
		}
		if err := enc.Encode(p.Members[i]); err != nil {
			return nil, err
		}
	}
	header, err := json.Marshal(map[string]any{"Composers": p.Composers, "Releases": p.Releases, "Order": p.Order, "Discovery": p.Discovery, "At": p.At})
	if err != nil {
		return nil, err
	}
	if _, err = b.Write([]byte("],")); err != nil {
		return nil, err
	}
	if _, err = b.Write(header[1:]); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// checkInitialState checks the saved database state only. Display never reads
// sources or constructs new approvals. Final consent runs every approval check.
func (s *Store) checkInitialState(p *InitialPreview, jobs []Job, composers map[int64]mappingAuthority) error {
	if !slices.Equal(p.Order, s.settings.Priority) {
		return errors.New("source order changed; save the reviews and preview again")
	}
	current := make(map[int64]*Job, len(jobs))
	for i := range jobs {
		current[jobs[i].ID] = &jobs[i]
	}
	if !initialEqual(p.Composers, initialAuthority(composers)) {
		return errors.New("release composer authority presence, acceptance or exact record changed; preview again")
	}
	for _, row := range p.Members {
		if len(row.Before.DraftEditionReuse) > 0 {
			d, err := decodeEditionReuse(row.Before.DraftEditionReuse)
			if err != nil {
				return err
			}
			a, err := s.editionAuthority(row.Before, false)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(a, d.Authority) {
				return errors.New("edition suppliers or complete evidence changed; preview again")
			}
		}
		j := current[row.Before.ID]
		if j != nil && j.DraftClassification != nil {
			return fmt.Errorf("%s: %w", j.Source, errClassificationDraft)
		}
		if j == nil || !initialEqual(j, row.Before) {
			return errors.New("selected review changed or is missing; save the complete review and preview again")
		}
	}
	return nil
}

// Compare one durable member at a time. Empty optional fields compare the same
// after reload, without allocating two complete encoded copies of the library.
func initialEqual(a, b any) bool {
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && bytes.Equal(x, y)
}

// Check membership before reading current composer evidence. A newly joined
// release was not observed by the saved preview and must not be called stale.
func (s *Store) savedInitialComposers(p *InitialPreview, jobs []Job, observations composerObservations) (map[int64]mappingAuthority, error) {
	seen := map[int64]int{}
	releases := map[int64]*Membership{}
	for _, row := range p.Members {
		seen[row.Before.ID] = row.Before.Revision
		releases[row.Before.ID] = row.Before.Release
	}
	for _, j := range jobs {
		if before, ok := releases[j.ID]; ok && !reflect.DeepEqual(before, j.Release) {
			return nil, errors.New("release membership changed; preview again")
		}
	}
	if !reflect.DeepEqual(p.Releases, initialReleases(jobs, p.Members)) {
		return nil, errors.New("release membership changed; preview again")
	}
	composers, err := s.initialComposersObserved(jobs, seen, observations)
	if errors.As(err, new(composerDecodeError)) || errors.As(err, new(composerInvalidError)) {
		return nil, fmt.Errorf("%w: %w", errInitialComposerChanged, err)
	}
	return composers, err
}

func (s *Store) checkInitial(ctx context.Context, p *InitialPreview, jobs []Job, snapshots map[int64]initialRecipientSnapshot, observations composerObservations) ([]InitialMember, error) {
	composers, err := s.savedInitialComposers(p, jobs, observations)
	if err != nil {
		return nil, err
	}
	if err = s.checkInitialState(p, jobs, composers); err != nil {
		return nil, err
	}
	seen := map[int64]int{}
	for _, row := range p.Members {
		seen[row.Before.ID] = row.Before.Revision
	}
	rows, err := s.initialCandidatesObserved(ctx, jobs, seen, composers, snapshots, observations)
	if err != nil {
		return nil, err
	}
	if len(rows) != len(p.Members) {
		return nil, errors.New("selected review count changed; preview again")
	}
	for i := range rows {
		if !initialEqual(rows[i], p.Members[i]) {
			return nil, errors.New("selected review decisions or effective metadata changed; preview again")
		}
	}
	return rows, nil
}

func (s *Store) Initial() (InitialPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := InitialPage{Discovery: s.discovery}
	var err error
	if p.Jobs, err = s.initialJobs(); err != nil {
		return p, err
	}
	if p.Preview, err = s.initialPreview(); err != nil {
		return p, err
	}
	if p.Preview != nil {
		var composers map[int64]mappingAuthority
		composers, err = s.savedInitialComposers(p.Preview, p.Jobs, nil)
		if err == nil {
			err = s.checkInitialState(p.Preview, p.Jobs, composers)
		}
		if err == nil {
			err = checkInitialReplacement(s.db, initialApprovals(p.Preview.Members, p.Preview.Number)...)
		}
		if errors.Is(err, ErrInitialCapacity) {
			return InitialPage{}, err
		}
		if err != nil {
			p.Problem = err.Error()
		}
	}
	return p, nil
}

// checkInitialGroups compares the exact bodies and sources of all observed and
// current peers in the selected releases and unassociated folders. SQL and body
// paths both count, so a mismatched source cannot conceal an entering peer.
// An unchanged peer whose SQL and body sources disagree gets the membership
// refusal of ordinary approval, not a stale-review refusal.
func checkInitialGroups(q interface{ QueryRow(string, ...any) *sql.Row }, before, current []Job, old, now map[int64]initialRecipientSnapshot, rows []InitialMember) error {
	releases := make(map[int64]bool)
	folders := make(map[[32]byte]bool)
	for _, row := range rows {
		if row.Before.Release != nil {
			releases[row.Before.Release.ID] = true
		} else {
			folders[sha256.Sum256([]byte(filepath.Dir(row.Before.Source)))] = true
		}
	}
	relevant := func(j Job, snapshot initialRecipientSnapshot) bool {
		if j.Release != nil {
			return releases[j.Release.ID]
		}
		return folders[sha256.Sum256([]byte(filepath.Dir(j.Source)))] || folders[snapshot.folder]
	}
	changed := errors.New("a track changed during review; preview again")
	check := func(jobs []Job, own, other map[int64]initialRecipientSnapshot) error {
		for _, j := range jobs {
			if snapshot := own[j.ID]; relevant(j, snapshot) && snapshot != other[j.ID] {
				return changed
			}
		}
		return nil
	}
	if err := check(before, old, now); err != nil {
		return err
	}
	if err := check(current, now, old); err != nil {
		return err
	}
	// Every relevant peer is now unchanged, so current covers the observed set.
	for _, j := range current {
		if snapshot := now[j.ID]; relevant(j, snapshot) && sha256.Sum256([]byte(j.Source)) != snapshot.source {
			// The writer-locked read admitted this source within its size limit.
			var source string
			if err := q.QueryRow("SELECT source FROM jobs WHERE id=?", j.ID).Scan(&source); err != nil {
				return err
			}
			return fmt.Errorf("job %d source %q: %w", j.ID, source, errJobMembership)
		}
	}
	return nil
}

// ApplyInitial commits selected approvals, queue states, History and preview
// consumption together. The normal worker independently validates each output.
func (s *Store) ApplyInitial(number int64, consent bool) error {
	if !consent {
		return errors.New("confirm processing only the exact saved selection")
	}
	ctx := s.initialSourceHashes(initialSourcesByPreview, MaxInitialRecordBytes, number, MaxInitialPreviewBytes, MaxInitialTracks)
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshots := make(map[int64]initialRecipientSnapshot)
	jobs, err := s.initialJobsObserved(snapshots)
	if err != nil {
		return err
	}
	var previewSnapshot initialPreviewSnapshot
	p, err := s.initialPreviewObserved(&previewSnapshot)
	if err != nil {
		return err
	}
	if p == nil || p.Number != number {
		return errors.New("this initial-library preview is no longer current; preview again")
	}
	observations := make(composerObservations)
	rows, err := s.checkInitial(ctx, p, jobs, snapshots, observations)
	if err != nil {
		return err
	}
	updated := initialApprovals(rows, number)
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		if err := s.checkLyricPrioritySettings(tx); err != nil {
			return err
		}
		for _, row := range p.Members {
			if err := s.checkEditionSupplierSnapshot(tx, row.Before); err != nil {
				return err
			}
		}
		if err := checkInitialReplacement(tx, updated...); err != nil {
			return err
		}
		for _, row := range p.Members {
			if err := checkNoEditionHoldWithSourceLimit(tx, row.Before.ID, MaxInitialRecordBytes); err != nil {
				return err
			}
			if _, err := initialRecipientRead(tx, row.Before.ID, snapshots[row.Before.ID]); err != nil {
				return err
			}
		}
		currentSnapshots := make(map[int64]initialRecipientSnapshot)
		currentJobs, err := initialJobsRead(tx, currentSnapshots)
		if err != nil {
			return err
		}
		if err := checkInitialGroups(tx, jobs, currentJobs, snapshots, currentSnapshots, rows); err != nil {
			return err
		}
		var latest int64
		var raw sql.NullString
		err = tx.QueryRow("SELECT id, CASE WHEN octet_length(body) = ? THEN body END FROM initial_previews ORDER BY id DESC LIMIT 1", previewSnapshot.length).Scan(&latest, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("this initial-library preview is no longer current; preview again")
		}
		if err != nil {
			return err
		}
		if latest != number || !raw.Valid || sha256.Sum256([]byte(raw.String)) != previewSnapshot.body {
			return errors.New("this initial-library preview is no longer current; preview again")
		}
		for release, observed := range observations {
			var raw sql.NullString
			err := tx.QueryRow("SELECT CASE WHEN octet_length(body) = ? THEN body END FROM release_composers WHERE release=?", observed.length, release).Scan(&raw)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			present := !errors.Is(err, sql.ErrNoRows)
			if present != observed.present || (present && (!raw.Valid || sha256.Sum256([]byte(raw.String)) != observed.hash)) {
				// The diagnostic guard reads distinct old and new releases. Admit
				// their current sizes under the writer lock before it decodes them.
				var relevant []Job
				for i, row := range p.Members {
					relevant = append(relevant, Job{Release: row.Before.Release}, Job{Release: updated[i].Release})
				}
				if err := checkInitialComposersFrom(tx, relevant); err != nil {
					return err
				}
				// Preserve accepted-mapping diagnostics when the reads fit. Keep
				// the cause if changed composer evidence is no longer valid.
				if err := guardClassicalSave(tx, updated...); err != nil {
					if errors.As(err, new(composerDecodeError)) || errors.As(err, new(composerInvalidError)) {
						return fmt.Errorf("%w: %w", errInitialComposerChanged, err)
					}
					return err
				}
				return errInitialComposerChanged
			}
		}
		result, err := tx.Exec("DELETE FROM initial_previews WHERE id=?", latest)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return errors.New("this initial-library preview is no longer current; preview again")
		}
		return nil
	}, updated...)
}

// Add the final message and processing time to private copies. Whole-second
// UTC precision gives the same encoded size at preview, display and final apply.
// Only the final apply copies are saved; frozen pointers are never changed.
func initialApprovals(rows []InitialMember, number int64) []*Job {
	at := time.Now().UTC().Truncate(time.Second)
	updated := make([]*Job, 0, len(rows))
	for _, row := range rows {
		j := row.After
		if row.Before.Classical == nil && j.Classical != nil {
			mapping := *j.Classical
			mapping.AcceptedAt = at
			j.Classical = &mapping
		}
		if row.Before.AcceptedEditionReuse == nil && j.AcceptedEditionReuse != nil {
			edition := *j.AcceptedEditionReuse
			edition.ApprovedAt = at
			j.AcceptedEditionReuse = &edition
		}
		j.Message += fmt.Sprintf(" Reviewed initial-library selection %d approved.", number)
		updated = append(updated, &j)
	}
	return updated
}

// InitialSelected lets ordinary forms mark exact frozen members, not new jobs.
func (p InitialPage) Selected(id int64, rev int) bool {
	if p.Preview != nil {
		for _, row := range p.Preview.Members {
			if row.Before.ID == id && row.Before.Revision == rev {
				return true
			}
		}
	}
	return false
}

// Evidence shows the exact retained decisions, separate from outgoing values.
func (m InitialMember) Evidence() string {
	j := m.Before
	b, _ := json.MarshalIndent(map[string]any{
		"complete unapproved review":                                           j.InitialReview,
		"manual core drafts":                                                   j.Draft,
		"identifier values and checks at review":                               j.IdentifierTags(),
		"optional values at review":                                            j.OptionalTags(),
		"MusicBrainz check at review":                                          j.MusicBrainz,
		"unapproved recording observation":                                     j.RecordingSearch,
		"proposed accepted recording identity":                                 m.After.AcceptedRecordingIdentity,
		"proposed independent iTunes edition eligibility, not field authority": m.After.AcceptedITunesEdition,
		"historical iTunes edition evidence, not authority":                    m.After.HistoricalITunesEditions,
		"proposed accepted MusicBrainz album title":                            m.After.AcceptedAlbumTitle,
		"proposed accepted MusicBrainz album artist":                           m.After.AcceptedAlbumArtist,
		"AcoustID check at review":                                             j.AcoustID,
		"iTunes discovery and numeric attempt":                                 j.Lookup,
		"iTunes text search attempt":                                           j.SearchAttempt,
		"chosen candidate":                                                     j.Selected,
		"iTunes collection observation, not edition authority":                 j.CollectionObservation,
		"title decision":                                                       j.DraftTitle,
		"iTunes title decision":                                                j.DraftITunesTitle,
		"unapproved Chinese title conversion":                                  j.FirstChineseTitle,
		"unapproved Chinese genre conversion":                                  j.FirstChineseGenre,
		"approved Chinese genre conversion history":                            j.ChineseGenreHistory,
		"published Chinese genre conversion history":                           j.PublishedChineseGenreHistory,
		"unapproved Chinese artist conversion":                                 j.FirstChineseArtist,
		"unapproved Chinese album artist conversion":                           j.FirstChineseAlbumArtist,
		"unapproved Chinese album title conversion":                            j.FirstChineseAlbumTitle,
		"historical album title evidence, not authority":                       m.After.HistoricalAlbumTitles,
		"proposed accepted Chinese album title conversion":                     m.After.AcceptedChineseAlbumTitle,
		"historical album artist evidence, not authority":                      m.After.HistoricalAlbumArtists,
		"proposed accepted Chinese album artist conversion":                    m.After.AcceptedChineseAlbumArtist,
		"proposed protected artist correction":                                 m.After.TrackCorrections["ARTIST"],
		"proposed Chinese artist history":                                      m.After.ChineseArtistHistory,
		"proposed protected title correction":                                  m.After.TrackCorrections["TITLE"],
		"proposed Chinese title history":                                       m.After.ChineseTitleHistory,
		"iTunes artist decision":                                               j.DraftITunesArtist,
		"conditional MusicBrainz artist choice":                                j.TrackArtistChoice(),
		"artist resolution and complete retained observation":                  m.After.ArtistResolution,
		"title resolution":                                                     m.After.TitleResolution,
		"relationship decisions":                                               j.DraftRelationships,
		"conditional relationship selections":                                  j.RecordingRelationshipChoice(),
		"proposed accepted conditional relationships":                          m.After.AcceptedRecordingRelationships,
		"release membership":                                                   j.Release,
		"release value decision":                                               j.DraftRelease,
		"unapproved edition-only reuse":                                        j.DraftEditionReuse,
		"proposed accepted edition-only reuse":                                 m.After.AcceptedEditionReuse,
		"reviewed lyric choice, which may not win priority":                    j.ChosenLyrics,
		"proposed accepted lyric ranking":                                      m.After.Approved.LyricRanking,
		"proposed accepted QQ Music evidence":                                  m.After.QQMusicApproval,
		"proposed accepted LRCLIB lyric evidence":                              m.After.Approved.LRCLIBLyrics,
		"instrumental decision":                                                j.DraftInstrumental,
		"unapproved DATE decision":                                             j.DraftDate,
		"proposed protected DATE correction":                                   m.After.TrackCorrections["DATE"],
		"historical DATE correction evidence, not authority":                   m.After.DateCorrectionHistory,
		"unapproved GENRE decision":                                            j.DraftGenre,
		"unapproved MusicBrainz recording genre decision":                      j.DraftRecordingGenre,
		"unapproved genre source priority resolution":                          j.DraftGenreResolution,
		"proposed retained MusicBrainz genre evidence":                         m.After.AcceptedRecordingGenre,
		"historical MusicBrainz genre evidence, not authority":                 m.After.HistoricalRecordingGenres,
		"proposed protected GENRE correction":                                  m.After.TrackCorrections["GENRE"],
		"classical mapping proposal":                                           j.DraftClassical,
		"retained MusicBrainz check":                                           m.After.MusicBrainz,
		"retained AcoustID check":                                              m.After.AcoustID,
		"effective identifier verification":                                    m.After.Approved.Verified,
		"effective optional decisions":                                         m.After.Approved.Designated,
	}, "", "  ")
	return string(b)
}
