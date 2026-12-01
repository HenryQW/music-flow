package flow

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// EditionSupplier retains original accepted identity, never a recipient lookup.
// An edition-only acceptance cannot supply this independently validated identity.
type EditionSupplier struct {
	ID                 int64
	Revision           int
	Source, SourceHash string
	Seconds            float64
	StoredHash         string
	RawEvidence        string
	Identity           AcceptedRecordingIdentity
}

type EditionAuthority struct {
	Members   map[int64]Membership
	Suppliers []EditionSupplier
}

type EditionRecipient struct {
	ID                 int64
	Revision           int
	Source, SourceHash string
	Seconds            float64
	Membership         Membership
}

// EditionReuse is edition evidence only. Original supplier recording evidence and
// consent remain attributed to their original sources, without resealing them.
type EditionReuse struct {
	Recipient     EditionRecipient
	Authority     EditionAuthority
	Occurrence    string
	Applicability string
	ConsentAt     time.Time
}

type AcceptedEditionReuse struct {
	EditionReuse
	ApprovedAt time.Time
}

type EditionReusePage struct {
	Job            Job
	Authority      EditionAuthority
	Token, Problem string
	Positions      []LayoutPosition
	Excluded       map[int64]string
}

func (a EditionAuthority) EvidenceJSON() string {
	b, _ := json.MarshalIndent(a, "", "  ")
	return string(b)
}
func (a AcceptedEditionReuse) EvidenceJSON() string {
	b, _ := json.MarshalIndent(a, "", "  ")
	return string(b)
}

func (j Job) canReuseEdition() error {
	if j.State != "review" || j.Approved != nil || j.ApprovedSourceHash != "" || j.ApprovalNote != "" || j.Pending != nil || j.ReplacedBy != 0 || j.Replaces != 0 || j.Release == nil || j.AcceptedRecordingIdentity != nil || j.AcceptedEditionReuse != nil || j.RetiredEditionReuse != nil {
		return errors.New("edition reuse needs a never-approved Review track already independently joined to one explicit release, with no pending or replaced work")
	}
	return nil
}

func editionRecipient(j Job) EditionRecipient {
	return EditionRecipient{j.ID, j.Revision, j.Source, j.SourceHash, j.Duration, *j.Release}
}

func sameEditionInventory(a, b AcceptedRecordingIdentity) bool {
	x, y := a.Inspection.Preview, b.Inspection.Preview
	if x.Layout.Release != y.Layout.Release || x.Layout.Media != y.Layout.Media || len(x.Layout.Positions) != len(y.Layout.Positions) {
		return false
	}
	positions := make(map[[2]int]LayoutPosition, len(x.Layout.Positions))
	for _, p := range x.Layout.Positions {
		positions[[2]int{p.Disc, p.Track}] = p
	}
	for _, q := range y.Layout.Positions {
		p, ok := positions[[2]int{q.Disc, q.Track}]
		u, up := x.Millis[p.ReleaseTrack]
		v, vp := y.Millis[q.ReleaseTrack]
		if !ok || p != q || up != vp || u != v {
			return false
		}
	}
	return true
}

// Use the stricter arrival conditions, without altering its read-only checks.
func editionSupplierProblem(j Job) string {
	a := j.AcceptedRecordingIdentity
	switch {
	case j.WrongMatch:
		return "A disputed recording or edition cannot supply authority."
	case j.State == "replaced" || j.ReplacedBy != 0:
		return "Replaced members cannot supply authority."
	case j.Approved == nil:
		return "Approval is absent. Proposed initial members supply no authority."
	case a == nil:
		return "Accepted recording identity is absent. Edition-only provenance supplies no recording authority."
	case j.SourceHash == "" || j.ApprovedSourceHash != j.SourceHash || a.Binding.Source != j.Source || a.Binding.SourceHash != j.SourceHash || a.Binding.SourceSeconds != j.Duration:
		return "Historical or incomplete source binding is not current-source authority."
	}
	for _, key := range []string{"DISCNUMBER", "TRACKNUMBER"} {
		if _, _, ok := arrivalPosition(*j.Approved, key); !ok {
			return "Approved " + key + " is invalid or ambiguous."
		}
	}
	if err := j.Approved.Validate(); err != nil {
		return "Invalid approved metadata: " + err.Error()
	}
	if err := j.checkPublishedAcceptedEvidence(); err != nil {
		return "Invalid complete accepted recording identity: " + err.Error()
	}
	return ""
}

func eligibleEditionSupplier(j Job) bool { return editionSupplierProblem(j) == "" }

// Caller holds Store.mu. Every independently eligible peer must agree; no peer
// wins. Hash every actual supplier source, including nonchosen peers.
func (s *Store) editionAuthority(j Job, actualBytes bool) (EditionAuthority, error) {
	return s.editionAuthorityFrom(s.db, j, actualBytes, nil)
}

func (s *Store) editionAuthorityFrom(q editionSupplierQuery, j Job, actualBytes bool, excluded map[int64]string) (EditionAuthority, error) {
	a := EditionAuthority{Members: map[int64]Membership{}}
	if err := j.canReuseEdition(); err != nil {
		return a, err
	}
	err := visitEditionSuppliers(q, j.Release.ID, func(stored editionStoredSupplier) error {
		peer := stored.Job
		a.Members[peer.ID] = *peer.Release
		if err := editionSize(a); err != nil {
			return err
		}
		if peer.ID == j.ID {
			return nil
		}
		if problem := editionSupplierProblem(peer); problem != "" {
			if excluded != nil {
				excluded[peer.ID] = problem
			}
			return nil
		}
		if peer.Pending != nil || peer.State == "queued" || peer.State == "active" {
			return errors.New("an eligible edition supplier has pending, queued or active work; let it finish before reuse")
		}
		if actualBytes {
			if err := s.checkTitleSource(peer); err != nil {
				return fmt.Errorf("edition supplier %d: %w", peer.ID, err)
			}
		}
		if len(a.Suppliers) > 0 && !sameEditionInventory(a.Suppliers[0].Identity, *peer.AcceptedRecordingIdentity) {
			return errors.New("independently eligible edition suppliers disagree on complete inventory, titles, identifiers or supplied duration presence/values; no supplier wins")
		}
		a.Suppliers = append(a.Suppliers, EditionSupplier{peer.ID, peer.Revision, peer.Source, peer.SourceHash, peer.Duration, stored.Hash, stored.RawEvidence, *peer.AcceptedRecordingIdentity})
		return editionSize(a)
	})
	if err != nil {
		return a, err
	}
	if len(a.Suppliers) == 0 {
		return a, errors.New("no independently eligible current-source approved member supplies complete accepted edition inventory")
	}
	if _, ok := a.Members[j.ID]; !ok {
		return a, errors.New("edition recipient membership is absent")
	}
	return a, editionSize(a)
}

func editionSize(a any) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if len(b) > maxRecordingObservationBytes {
		return errors.New("complete edition reuse evidence exceeds 131072 encoded bytes; earlier decision is unchanged, without truncation")
	}
	return nil
}

func editionToken(j Job, a EditionAuthority) string {
	b, err := json.Marshal(struct {
		Recipient EditionRecipient
		Authority EditionAuthority
	}{editionRecipient(j), a})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

var ErrEditionRecipientCapacity = errors.New("edition recipient exceeds 524288 stored bytes; preview, save and approval are refused; explicit discard remains separate")

type approvalRecipientSnapshot struct {
	id     int64
	source string
	body   [32]byte
	length int
}

// Admit actual stored bytes before transferring or decoding a recipient body.
// Ordinary approvals without edition evidence keep their existing behavior.
func (s *Store) editionRecipientJob(id int64, editionAction bool) (Job, error) {
	return s.editionRecipientJobObserved(id, editionAction, nil)
}

// The admission checks and decoded body use one SQLite read snapshot. It ends
// before approval reads source files or acquires the writer lock.
func (s *Store) editionRecipientJobObserved(id int64, editionAction bool, snapshot *approvalRecipientSnapshot) (Job, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	j, err := editionRecipientJobFrom(tx, id, editionAction, snapshot)
	if err != nil {
		return Job{}, err
	}
	if err = tx.Commit(); err != nil {
		return Job{}, err
	}
	return j, nil
}

func editionRecipientJobFrom(q holdQuery, id int64, editionAction bool, snapshot *approvalRecipientSnapshot) (Job, error) {
	if err := checkNoEditionHold(q, id); err != nil {
		return Job{}, err
	}
	var raw sql.NullString
	var source string
	if err := q.QueryRow("SELECT source, CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, id).Scan(&source, &raw); err != nil {
		return Job{}, err
	}
	if raw.Valid {
		var j Job
		err := unmarshalJob([]byte(raw.String), &j)
		if err == nil {
			if !editionAction && snapshot == nil && len(raw.String) <= MaxInitialRecordBytes && len(source) <= MaxInitialRecordBytes {
				j.reviewObservation = &reviewObservation{body: raw.String, source: source}
			}
			if snapshot != nil {
				*snapshot = approvalRecipientSnapshot{id: id, source: source, body: sha256.Sum256([]byte(raw.String)), length: len(raw.String)}
			}
		}
		return j, err
	}
	if !editionAction {
		// Read bounded keys only, including every linked-review ancestor.
		present, err := storedEditionMarker(q, id)
		if err != nil {
			return Job{}, err
		}
		if present {
			return Job{}, ErrEditionRecipientCapacity
		}
		// Match get's second hold check. Read the source and body together
		// from the same snapshot used for the oversized marker check.
		if err := checkNoEditionHold(q, id); err != nil {
			return Job{}, err
		}
		var body string
		if err := q.QueryRow("SELECT source, body FROM jobs WHERE id=?", id).Scan(&source, &body); err != nil {
			return Job{}, err
		}
		var j Job
		if err := unmarshalJob([]byte(body), &j); err != nil {
			return Job{}, err
		}
		if !editionAction && snapshot == nil && len(body) <= MaxInitialRecordBytes && len(source) <= MaxInitialRecordBytes {
			j.reviewObservation = &reviewObservation{body: body, source: source}
		}
		if snapshot != nil {
			*snapshot = approvalRecipientSnapshot{id: id, source: source, body: sha256.Sum256([]byte(body)), length: len(body)}
		}
		return j, nil
	}
	return Job{}, ErrEditionRecipientCapacity
}

// ApprovalJob gives the ordinary form caller the same current-byte admission
// as the final approval consumer, without changing unrelated no-edition paths.
func (s *Store) ApprovalJob(id int64) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.editionRecipientJob(id, false)
}

func (s *Store) EditionReuse(id int64) (EditionReusePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.editionRecipientJob(id, true)
	p := EditionReusePage{Job: j}
	if err != nil {
		return p, err
	}
	p.Excluded = map[int64]string{}
	p.Authority, err = s.editionAuthorityFrom(s.db, j, true, p.Excluded)
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	if err != nil {
		p.Problem = err.Error()
		return p, nil
	}
	p.Token = editionToken(j, p.Authority)
	p.Positions = p.Authority.Suppliers[0].Identity.Inspection.Preview.Layout.Positions
	if len(j.DraftEditionReuse) > 0 {
		d, err := decodeEditionReuse(j.DraftEditionReuse)
		if err == nil {
			err = d.checkRecipient(j, shownEditionMetadata(j))
		}
		if err == nil && !reflect.DeepEqual(d.Authority, p.Authority) {
			err = errors.New("saved edition authority changed; explicitly discard and review again")
		}
		if err != nil {
			p.Problem = err.Error()
		}
	}
	return p, nil
}

func shownEditionMetadata(j Job) Metadata {
	m := j.Proposed
	m.Tags = make(map[string][]string, len(j.Proposed.Tags))
	for k, v := range j.Proposed.Tags {
		m.Tags[k] = v
	}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	return m
}

// Keep raw drafts so malformed/null/unknown/oversized saved decisions cannot
// disappear during decode. Explicit discard can remove even invalid evidence.
func decodeEditionReuse(raw json.RawMessage) (*EditionReuse, error) {
	if len(raw) > maxRecordingObservationBytes {
		return nil, errors.New("saved edition reuse exceeds 131072 encoded bytes; explicitly discard it")
	}
	if !validJSONUnicode(raw) {
		return nil, errors.New("invalid saved edition reuse: invalid JSON Unicode")
	}
	if err := uniqueEditionJSON(json.NewDecoder(bytes.NewReader(raw)), "", 0); err != nil {
		return nil, fmt.Errorf("invalid saved edition reuse: %w", err)
	}
	var d EditionReuse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("invalid saved edition reuse: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("invalid saved edition reuse: trailing evidence")
	}
	if err := d.checkFrozen(); err != nil {
		return nil, err
	}
	return &d, nil
}

// Match encoding/json struct-field folding, as reviewJSONBounds does. The
// supported draft schema has two map fields: Members uses integer identities;
// Millis uses exact string keys. Do not fold these keys as struct fields.
func uniqueEditionJSON(dec *json.Decoder, field string, depth int) error {
	if depth > 64 {
		return errors.New("edition evidence nesting exceeds 64 levels")
	}
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := t.(json.Delim); ok {
		seen := map[string]bool{}
		for dec.More() {
			next := ""
			if delim == '{' {
				key, err := dec.Token()
				if err != nil {
					return err
				}
				k, ok := key.(string)
				if !ok {
					return errors.New("invalid object key")
				}
				switch field {
				case "MEMBERS":
					id, err := strconv.ParseInt(k, 10, 64)
					if err != nil {
						return errors.New("invalid edition member identifier")
					}
					k = strconv.FormatInt(id, 10)
				case "MILLIS":
					// Duration-map keys remain exact, including Unicode and case.
				default:
					k = strings.Map(func(r rune) rune {
						smallest := r
						for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
							if folded < smallest {
								smallest = folded
							}
						}
						return smallest
					}, k)
					next = k
				}
				if seen[k] {
					return errors.New("repeated effective edition evidence field or member identifier")
				}
				seen[k] = true
			}
			if err := uniqueEditionJSON(dec, next, depth+1); err != nil {
				return err
			}
		}
		_, err = dec.Token()
	}
	return err
}

func (d EditionReuse) checkFrozen() error {
	r := d.Recipient
	if r.ID < 1 || r.Revision < 1 || r.Source == "" || r.SourceHash == "" || r.Seconds <= 0 || math.IsNaN(r.Seconds) || math.IsInf(r.Seconds, 0) || r.Membership.ID < 1 || r.Membership.At.IsZero() || strings.TrimSpace(r.Membership.Note) == "" ||
		d.ConsentAt.IsZero() || strings.TrimSpace(d.Applicability) == "" || len(d.Applicability) > 2000 || !utf8.ValidString(d.Applicability) || strings.ContainsRune(d.Applicability, 0) || len(d.Authority.Suppliers) == 0 {
		return errors.New("saved edition reuse lacks complete source, actual-edition applicability evidence or independent consent; explicitly discard and review again")
	}
	if !reflect.DeepEqual(d.Authority.Members[r.ID], r.Membership) {
		return errors.New("saved edition reuse recipient membership is invalid")
	}
	seen := map[int64]bool{}
	for _, peer := range d.Authority.Suppliers {
		a := peer.Identity
		membership, ok := d.Authority.Members[peer.ID]
		if peer.ID == r.ID || seen[peer.ID] || !ok || membership.ID != r.Membership.ID || membership.At.IsZero() || peer.Revision < 1 ||
			peer.Source != a.Binding.Source || peer.SourceHash != a.Binding.SourceHash || peer.Seconds != a.Binding.SourceSeconds {
			return errors.New("saved edition supplier attribution or membership is invalid")
		}
		seen[peer.ID] = true
		stored, member, err := readEditionSupplier(peer.ID, peer.RawEvidence, r.Membership.ID)
		if err != nil {
			return fmt.Errorf("saved raw edition supplier evidence: %w", err)
		}
		original := stored.Job
		if !member || stored.RawEvidence != peer.RawEvidence || original.ID != peer.ID || len(peer.StoredHash) != sha256.Size*2 || original.Revision != peer.Revision || original.Source != peer.Source || original.SourceHash != peer.SourceHash || original.Duration != peer.Seconds || original.Release == nil || *original.Release != membership || original.Pending != nil || original.State == "queued" || original.State == "active" || !eligibleEditionSupplier(original) || !reflect.DeepEqual(original.AcceptedRecordingIdentity, &peer.Identity) {
			return errors.New("saved raw supplier evidence contradicts its complete original attribution")
		}
		if !sameEditionInventory(d.Authority.Suppliers[0].Identity, a) {
			return errors.New("saved edition supplier inventories disagree")
		}
	}
	_, err := d.position()
	if err != nil {
		return err
	}
	return editionSize(d)
}

func (d EditionReuse) position() (LayoutPosition, error) {
	if len(d.Authority.Suppliers) > 0 {
		for _, p := range d.Authority.Suppliers[0].Identity.Inspection.Preview.Layout.Positions {
			if p.ReleaseTrack == d.Occurrence {
				return p, nil
			}
		}
	}
	return LayoutPosition{}, errors.New("choose one explicit supported edition release-track occurrence")
}

// Check contradictions only. Agreeing tags, membership, durations and catalogue
// observations never become independent recording evidence or identifier consent.
func (d EditionReuse) checkRecipient(j Job, m Metadata) error {
	if err := d.checkFrozen(); err != nil {
		return err
	}
	r := d.Recipient
	if j.ID != r.ID || j.Source != r.Source || j.SourceHash != r.SourceHash || j.Duration != r.Seconds || j.Release == nil || !reflect.DeepEqual(*j.Release, r.Membership) {
		return errors.New("edition reuse belongs to another source version or membership; explicitly discard it")
	}
	p, _ := d.position()
	inventory := d.Authority.Suppliers[0].Identity.Inspection.Preview
	millis, supplied := inventory.Millis[p.ReleaseTrack]
	if !supplied {
		return errors.New("edition reuse selected occurrence has no supplied duration")
	}
	if millis <= 0 {
		return errors.New("edition reuse selected occurrence has an invalid supplied duration")
	}
	if !durationWithin(millis, r.Seconds, 3000) {
		return errors.New("edition reuse selected-occurrence duration conflicts with this source by more than 3 seconds")
	}
	for index, metadata := range []Metadata{j.Proposed, m} {
		for _, f := range []struct {
			key      string
			n, total int
		}{{"DISCNUMBER", p.Disc, inventory.Layout.Media}, {"TRACKNUMBER", p.Track, p.Tracks}} {
			v, shown, single := arrivalValue(metadata, func(k string) bool { return normalized(k) == f.key })
			if shown == "Missing" {
				if index == 0 {
					continue
				} // Missing imported values are unknown, not agreement.
				return fmt.Errorf("edition reuse effective %s is missing", f.key)
			}
			if !single {
				return fmt.Errorf("edition reuse imported/effective %s is incomplete or ambiguous", f.key)
			}
			n, total, ok := position(v)
			if !ok {
				return fmt.Errorf("edition reuse imported/effective %s is invalid", f.key)
			}
			if n != f.n || total != 0 && total != f.total {
				return fmt.Errorf("edition reuse conflicts with imported/effective %s", f.key)
			}
		}
		for _, f := range []struct{ name, value string }{{"MusicBrainz release", inventory.Layout.Release}, {"MusicBrainz release track", p.ReleaseTrack}, {"MusicBrainz recording", p.Recording}} {
			count := 0
			for k, values := range metadata.Tags {
				family, ok := identifierFamily(k)
				if !ok || family.name != f.name {
					continue
				}
				count++
				if count > 1 || len(values) != 1 {
					return fmt.Errorf("edition reuse imported %s is incomplete or ambiguous", f.name)
				}
				value := strings.ToLower(strings.TrimSpace(values[0]))
				if !mbid.MatchString(value) {
					return fmt.Errorf("edition reuse imported %s is invalid", f.name)
				}
				if value != f.value {
					return fmt.Errorf("edition reuse conflicts with imported %s", f.name)
				}
			}
			for _, id := range metadata.VerifiedIDs(f.name) {
				if id != f.value {
					return fmt.Errorf("edition reuse conflicts with verified %s", f.name)
				}
			}
		}
	}
	// Match recordingIdentityBinding: retained current results can contradict,
	// but missing, stale, undated or unlinked fingerprints prove nothing.
	if f := j.AcoustID; f != nil && f.SourceHash == j.SourceHash && !f.At.IsZero() {
		if ids := f.Recordings(); len(ids) > 0 && !slices.Contains(ids, p.Recording) {
			return errors.New("edition reuse conflicts with current fingerprint evidence")
		}
	}
	if selected := j.RecordingObservation(); selected != nil && selected.Result.ID != p.Recording {
		return errors.New("edition reuse conflicts with the independently selected recording")
	}
	if identity := j.RecordingIdentityDraft(); identity != nil {
		b := identity.Binding
		if b.Release != inventory.Layout.Release || b.ReleaseTrack != p.ReleaseTrack || b.Recording != p.Recording {
			return errors.New("edition reuse conflicts with the independently selected recording occurrence")
		}
	}
	for _, e := range []*Evidence{j.MusicBrainz, titleEvidence(j.DraftTitle)} {
		if e == nil || e.SourceHash != j.SourceHash || e.At.IsZero() {
			continue
		}
		for _, pair := range [][2]string{{e.Release, inventory.Layout.Release}, {e.ReleaseID, inventory.Layout.Release}, {e.ReleaseTrack, p.ReleaseTrack}, {e.Recording, p.Recording}, {e.RecordingID, p.Recording}} {
			if pair[0] != "" && pair[0] != pair[1] {
				return errors.New("edition reuse conflicts with current independently saved MusicBrainz evidence")
			}
		}
		if e.Disc > 0 && e.Disc != p.Disc || e.Track > 0 && e.Track != p.Track || e.Media > 0 && e.Media != inventory.Layout.Media || e.Tracks > 0 && e.Tracks != p.Tracks || e.Millis > 0 && !durationWithin(e.Millis, r.Seconds, 3000) || e.Failure == "" && e.ReleaseID == inventory.Layout.Release && e.ReleaseTrack == p.ReleaseTrack && !e.Listed {
			return errors.New("edition reuse conflicts with current saved occurrence, position or duration evidence")
		}
	}
	return nil
}

func titleEvidence(c *TitleChoice) *Evidence {
	if c == nil {
		return nil
	}
	return &c.Evidence
}

func (s *Store) SaveEditionReuse(id int64, rev int, source, token, occurrence, note string, consent bool) error {
	if !consent {
		return errors.New("edition-only reuse requires separate explicit consent")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.editionRecipientJob(id, true)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.SourceHash != source {
		return errors.New("edition review or source changed; reload before saving")
	}
	if len(j.DraftEditionReuse) > 0 {
		return errors.New("explicitly discard the saved edition reuse before replacement")
	}
	a, err := s.editionAuthority(j, true)
	if err != nil {
		return err
	}
	if token == "" || token != editionToken(j, a) {
		return errors.New("edition authority or membership changed; reload before saving")
	}
	d := EditionReuse{editionRecipient(j), a, occurrence, note, time.Now().UTC()}
	if err = d.checkRecipient(j, shownEditionMetadata(j)); err != nil {
		return err
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	j.DraftEditionReuse, err = json.Marshal(d)
	if err != nil {
		return err
	}
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	j.decision = "Edition-only reuse saved UNAPPROVED with original supplier evidence and separate source-bound applicability consent. No recording identity, metadata, identifiers, membership, files or queue changed. Processing approval remains separate."
	return s.update(func(tx *sql.Tx) error { return s.checkEditionSupplierSnapshot(tx, j) }, &j)
}

func (j Job) EditionReuseDiscardToken() string {
	if len(j.DraftEditionReuse) == 0 {
		return ""
	}
	return editionDiscardToken(j, fmt.Sprintf("%x", sha256.Sum256(j.DraftEditionReuse)), len(j.DraftEditionReuse))
}

func (j Job) EditionReuseDraftEvidence() string {
	if len(j.DraftEditionReuse) > maxRecordingObservationBytes {
		return "Oversized saved edition evidence remains stored unchanged. Display and approval are refused; explicit discard remains available."
	}
	return string(j.DraftEditionReuse)
}

func (s *Store) DiscardEditionReuse(id int64, rev int, source, token string, consent bool) error {
	if !consent {
		return errors.New("edition-only discard requires separate explicit consent")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.update(func(tx *sql.Tx) error {
		if err := checkNoEditionHold(tx, id); err != nil {
			return err
		}
		r, err := editionRecoveryFrom(tx, id)
		if err != nil {
			return err
		}
		if r.Job.Revision != rev || r.Job.SourceHash != source || token == "" || token != r.Token {
			return errors.New("saved edition reuse or recovery provenance changed; reload before discard")
		}
		if err = s.checkTitleSource(r.Job); err != nil {
			return err
		}
		if err = checkOwned(s.output, r.Job.Owned); err != nil {
			return err
		}
		body, args := r.replacement()
		var raw sql.NullString
		query := "SELECT CASE WHEN octet_length(" + body + ") <= ? THEN " + body + " END FROM jobs WHERE id=?"
		params := append(append(append([]any{}, args...), MaxInitialRecordBytes), args...)
		params = append(params, id)
		if err = tx.QueryRow(query, params...).Scan(&raw); err != nil {
			return err
		}
		if !raw.Valid {
			return ErrEditionRecipientCapacity
		}
		if !validJSONUnicode([]byte(raw.String)) {
			return errors.New("remaining recovery record has invalid Unicode; no field was changed")
		}
		var j Job
		if err = unmarshalJob([]byte(raw.String), &j); err != nil {
			return err
		}
		// Only the bounded post-removal record is decoded. Unknown fields stay
		// in the native update. Recovery refuses any classical snapshot without
		// approval, as guardClassicalSave does; it cannot change membership,
		// approved metadata or classical fields through this field-only operation.
		check := j
		check.Revision = rev
		if err = checkRecordingObservationSize(check); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE jobs SET body="+body+" WHERE id=?", append(args, id)...); err != nil {
			return err
		}
		j.decision = "Unapproved edition-only reuse explicitly discarded. Complete review invalidated; unrelated and unknown fields preserved. No approval, metadata, membership, files or queue changed."
		return record(tx, &j)
	})
}

func (s *Store) prospectiveEditionReuse(j Job, m Metadata) (*AcceptedEditionReuse, error) {
	if len(j.DraftEditionReuse) == 0 {
		if j.Fresh() {
			return nil, nil
		}
		if j.AcceptedEditionReuse != nil {
			if err := j.AcceptedEditionReuse.checkFrozen(); err != nil {
				return nil, err
			}
		}
		return j.AcceptedEditionReuse, nil
	}
	if err := j.canReuseEdition(); err != nil {
		return nil, err
	}
	d, err := decodeEditionReuse(j.DraftEditionReuse)
	if err != nil {
		return nil, err
	}
	if err = d.checkRecipient(j, m); err != nil {
		return nil, err
	}
	a, err := s.editionAuthority(j, true)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(a, d.Authority) {
		return nil, errors.New("edition supplier set, revisions, full evidence or release membership changed; explicitly discard and review again")
	}
	return &AcceptedEditionReuse{*d, time.Now().UTC()}, nil
}

// Keep invalid raw decisions actionable only for explicit discard. This size
// check never silently replaces or truncates them, even for nonwinning paths.
func checkEditionReuseSize(j Job) error {
	if len(j.DraftEditionReuse) > 0 {
		if _, err := decodeEditionReuse(j.DraftEditionReuse); err != nil {
			return err
		}
	}
	for _, record := range []*AcceptedEditionReuse{j.AcceptedEditionReuse, j.RetiredEditionReuse} {
		if record != nil {
			if err := editionSize(record); err != nil {
				return err
			}
		}
	}
	return nil
}
