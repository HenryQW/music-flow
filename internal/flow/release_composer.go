package flow

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const maxComposerBytes = 1 << 20

// ComposerCredit uses a reviewer-specified stable identity, never a name as a key.
// Evidence identifies the person and explains any credited-name variant.
type ComposerCredit struct{ Identity, Name, Evidence string }
type ComposerPosition struct {
	Composers            []ComposerCredit
	Material, Assessment string
}
type ComposerAssessment struct{ Edition, Inventory, Coverage, Classification, Reason string }

// ReleaseComposerRecord is independent of jobs and layout refresh. Accepted
// records are immutable edition authority, not approval of any source or job.
type ReleaseComposerRecord struct {
	Version, Revision                    int
	Layout                               LayoutRecord
	Positions                            map[int]ComposerPosition
	Shared                               []ComposerCredit
	Assessment                           ComposerAssessment
	ClassificationAcceptedAt, AcceptedAt time.Time
}
type ReleaseComposerPage struct {
	Release, Anchor int64
	Record          ReleaseComposerRecord
	Layout          LayoutRecord
	Token, Problem  string
}

func composerText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsAny(strings.ReplaceAll(s, "\r\n", ""), "\x00\r")
}

// ParseComposerCredits accepts an explicit order and explicit identity evidence.
// Names and catalogue response order never supply identity or shared order.
func ParseComposerCredits(text string) ([]ComposerCredit, error) {
	if len(text) > 32768 {
		return nil, errors.New("position composers exceed 32768 bytes")
	}
	text = strings.TrimSuffix(text, "\n")
	if strings.Count(text, "\n") >= 32 {
		return nil, errors.New("position composers exceed 32 lines or 32768 bytes")
	}
	var out []ComposerCredit
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Split(line, "|")
		if len(fields) != 3 {
			return nil, errors.New("each composer line needs stable identity | exact credited name | identity and name evidence")
		}
		out = append(out, ComposerCredit{strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1]), strings.TrimSpace(fields[2])})
	}
	return out, validateComposerCredits(out, 32)
}
func validateComposerCredits(credits []ComposerCredit, limit int) error {
	if len(credits) == 0 || len(credits) > limit {
		return errors.New("composer list is empty or exceeds its collection limit")
	}
	seen := map[string]bool{}
	for _, c := range credits {
		if !composerText(c.Identity, 256) || strings.ContainsAny(c.Identity, " \t\n|") || !composerText(c.Name, 512) || strings.ContainsAny(c.Name, "\n|") || !composerText(c.Evidence, 2000) || seen[c.Identity] {
			return errors.New("each composer needs a unique stable identity, nonempty name and written identity/name evidence within the limits")
		}
		seen[c.Identity] = true
	}
	return nil
}

func (s *Store) composerRecord(release int64) (ReleaseComposerRecord, error) {
	return composerRecordFrom(s.db, release)
}

func composerRecordFrom(q interface{ QueryRow(string, ...any) *sql.Row }, release int64) (ReleaseComposerRecord, error) {
	return composerRecordObserved(q, release, nil)
}

// The observation binds the exact bounded bytes, including absence, to the
// first read. Repeated conditional reads must see the same record.
type composerObservation struct {
	present bool
	length  int
	hash    [32]byte
}

type composerObservations map[int64]composerObservation

var errInitialComposerChanged = errors.New("release composer record changed; preview again")

var errComposerRecordTooLarge = errors.New("saved composer record exceeds 1048576 bytes")

// composerDecodeError retains the message and identity of a decoding failure.
type composerDecodeError struct{ err error }

func (e composerDecodeError) Error() string { return e.err.Error() }
func (e composerDecodeError) Unwrap() error { return e.err }

// composerInvalidError marks a decoded record that cannot be used as evidence.
type composerInvalidError struct{ err error }

func (e composerInvalidError) Error() string { return e.err.Error() }
func (e composerInvalidError) Unwrap() error { return e.err }

func (observations composerObservations) record(release int64, raw sql.NullString) error {
	if observations == nil {
		return nil
	}
	next := composerObservation{present: raw.Valid, length: len(raw.String)}
	if raw.Valid {
		next.hash = sha256.Sum256([]byte(raw.String))
	}
	if before, ok := observations[release]; ok {
		if before != next {
			return errInitialComposerChanged
		}
		return nil
	}
	var total int
	for _, item := range observations {
		total += item.length
	}
	if total+next.length > MaxInitialComposerBytes {
		return fmt.Errorf("%w; relevant composer records must fit within 8,388,608 encoded bytes in total and 1,048,576 bytes per release, including unaccepted drafts", ErrInitialCapacity)
	}
	observations[release] = next
	return nil
}

// changedFrom compares each observed record with its first observation. It
// transfers only a body with the observed byte length.
func (observations composerObservations) changedFrom(q interface{ QueryRow(string, ...any) *sql.Row }) (bool, error) {
	for release, observed := range observations {
		var raw sql.NullString
		err := q.QueryRow("SELECT CASE WHEN octet_length(body) = ? THEN body END FROM release_composers WHERE release=?", observed.length, release).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		present := err == nil
		if present != observed.present || (present && (!raw.Valid || sha256.Sum256([]byte(raw.String)) != observed.hash)) {
			return true, nil
		}
	}
	return false, nil
}

func composerRecordObserved(q interface{ QueryRow(string, ...any) *sql.Row }, release int64, observations composerObservations) (ReleaseComposerRecord, error) {
	var p ReleaseComposerRecord
	var raw sql.NullString
	err := q.QueryRow("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM release_composers WHERE release=?", maxComposerBytes, release).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, observations.record(release, sql.NullString{})
	}
	if err != nil {
		return p, err
	}
	if !raw.Valid {
		return p, errComposerRecordTooLarge
	}
	if err = observations.record(release, raw); err != nil {
		return p, err
	}
	if err = reviewJSONBounds([]byte(raw.String)); err != nil {
		return p, composerDecodeError{err}
	}
	d := json.NewDecoder(strings.NewReader(raw.String))
	d.DisallowUnknownFields()
	if err = d.Decode(&p); err != nil {
		return p, composerDecodeError{err}
	}
	if p.Version != 1 || p.Revision < 1 {
		return p, composerInvalidError{errors.New("unsupported composer record version or revision")}
	}
	if p.Layout.Preview == nil || p.Positions == nil {
		return p, composerInvalidError{errors.New("saved composer review lacks its layout or position record")}
	}
	return p, nil
}
func composerToken(layout LayoutRecord, p ReleaseComposerRecord) string {
	raw, _ := json.Marshal(struct {
		Layout LayoutRecord
		Review ReleaseComposerRecord
	}{layout, p})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// The saved successful layout is the only inventory input. There is no manual
// bypass for unsupported or failed layouts. Source bytes are checked on writes.
func (s *Store) composerCurrent(release, anchor int64, layout LayoutRecord, sources bool) error {
	if layout.Preview == nil || layout.Failure != "" || layout.Preview.Binding.Anchor != anchor {
		return errors.New("capture a complete supported layout with this separately reviewed anchor first")
	}
	var approved int
	if err := s.db.QueryRow(`SELECT count(*) FROM jobs WHERE json_extract(body,'$.Release.ID')=? AND json_type(body,'$.Approved') IS NOT NULL AND json_type(body,'$.Approved')!='null'`, release).Scan(&approved); err != nil {
		return err
	}
	if approved != 0 {
		return errors.New("composer review requires no current approved members")
	}
	b, err := s.layoutBinding(release, anchor, sources)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(b, layout.Preview.Binding) {
		return errors.New("composer review is stale: membership, revisions, source or identity changed; capture and start a new review")
	}
	return nil
}
func (s *Store) ReleaseComposerPreview(release, anchor int64) (ReleaseComposerPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := ReleaseComposerPage{Release: release, Anchor: anchor}
	var err error
	p.Record, err = s.composerRecord(release)
	if err != nil {
		return p, err
	}
	p.Layout, err = s.layoutRecord(release)
	if err != nil {
		p.Problem = "Current layout cannot be read: " + err.Error()
		return p, nil
	}
	if err = s.composerCurrent(release, anchor, p.Layout, false); err != nil {
		p.Problem = err.Error()
	}
	if p.Problem == "" && p.Record.Revision > 0 && !reflect.DeepEqual(p.Record.Layout, p.Layout) {
		p.Problem = "Saved composer evidence is historical: the layout or position observations changed. An unaccepted review needs an explicit restart."
	}
	if p.Record.AcceptedAt.IsZero() {
		p.Token = composerToken(p.Layout, p.Record)
	}
	return p, nil
}

// ComposerEdit describes one small draft action. Acceptance is a separate method.
type ComposerEdit struct {
	Action               string
	Position, Rank       int
	Composers            []ComposerCredit
	Material, Assessment string
	Credit               ComposerCredit
	ReleaseAssessment    ComposerAssessment
}

func (s *Store) EditReleaseComposers(release, anchor int64, revision int, token string, edit ComposerEdit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, layout, err := s.checkComposerMutation(release, anchor, revision, token)
	if err != nil {
		return err
	}
	if edit.Action == "start" {
		p = ReleaseComposerRecord{Version: 1, Revision: p.Revision, Layout: layout, Positions: map[int]ComposerPosition{}}
	} else {
		if p.Revision == 0 || !reflect.DeepEqual(p.Layout, layout) {
			return errors.New("start a new review of the exact current layout first")
		}
		switch edit.Action {
		case "position":
			if edit.Position < 0 || edit.Position >= len(layout.Preview.Layout.Positions) {
				return errors.New("choose an exact saved position")
			}
			if err := validateComposerCredits(edit.Composers, 32); err != nil {
				return err
			}
			if !composerText(edit.Material, 2000) || !composerText(edit.Assessment, 2000) {
				return errors.New("position material and complete-credit assessment each need 1 to 2000 bytes")
			}
			next := ComposerPosition{edit.Composers, edit.Material, edit.Assessment}
			if !reflect.DeepEqual(p.Positions[edit.Position], next) {
				p.Shared, p.Assessment = nil, ComposerAssessment{}
			}
			p.Positions[edit.Position] = next
		case "shared":
			if err := validateComposerCredits([]ComposerCredit{edit.Credit}, 1); err != nil {
				return err
			}
			found := false
			for _, pos := range p.Positions {
				for _, c := range pos.Composers {
					if c.Identity == edit.Credit.Identity {
						found = true
					}
				}
			}
			if !found {
				return errors.New("shared identity is not explicitly reviewed at any position")
			}
			p.Shared = slices.DeleteFunc(p.Shared, func(c ComposerCredit) bool { return c.Identity == edit.Credit.Identity })
			if len(p.Shared) >= 256 || edit.Rank < 1 || edit.Rank > len(p.Shared)+1 {
				return errors.New("choose an explicit shared position from 1 to list length plus one, at most 256")
			}
			p.Shared = slices.Insert(p.Shared, edit.Rank-1, edit.Credit)
			p.Assessment = ComposerAssessment{}
		case "remove":
			old := len(p.Shared)
			p.Shared = slices.DeleteFunc(p.Shared, func(c ComposerCredit) bool { return c.Identity == edit.Credit.Identity })
			if old == len(p.Shared) {
				return errors.New("shared identity is not selected")
			}
			p.Assessment = ComposerAssessment{}
		case "assessment":
			a := edit.ReleaseAssessment
			if a.Classification != "Classical" && a.Classification != "Non-classical" && a.Classification != "Uncertain" {
				return errors.New("select Classical, Non-classical or Uncertain separately")
			}
			for _, text := range []string{a.Edition, a.Inventory, a.Coverage, a.Reason} {
				if !composerText(text, 2000) {
					return errors.New("edition, inventory, coverage and classification reasoning each need 1 to 2000 bytes")
				}
			}
			p.Assessment = a
		default:
			return errors.New("unknown composer draft action")
		}
	}
	p.Revision++
	return s.saveComposers(release, anchor, p, "draft saved; no authority accepted")
}
func (s *Store) checkComposerMutation(release, anchor int64, revision int, token string) (ReleaseComposerRecord, LayoutRecord, error) {
	p, err := s.composerRecord(release)
	if err != nil {
		return p, LayoutRecord{}, err
	}
	layout, err := s.layoutRecord(release)
	if err != nil {
		return p, layout, err
	}
	if release < 1 || anchor < 1 || revision != p.Revision || len(token) != 64 || token != composerToken(layout, p) {
		return p, layout, errors.New("composer form is stale; reload the exact saved review")
	}
	if !p.AcceptedAt.IsZero() {
		return p, layout, errors.New("accepted composer authority is immutable; it cannot be edited or replaced")
	}
	err = s.composerCurrent(release, anchor, layout, true)
	return p, layout, err
}
func completeComposers(p ReleaseComposerRecord) error {
	if p.Layout.Preview == nil || len(p.Positions) != len(p.Layout.Preview.Layout.Positions) {
		return errors.New("review composers for every position, including positions without local tracks")
	}
	identities := map[string]bool{}
	for i := range p.Layout.Preview.Layout.Positions {
		pos := p.Positions[i]
		if err := validateComposerCredits(pos.Composers, 32); err != nil {
			return fmt.Errorf("position %d: %w", i+1, err)
		}
		if !composerText(pos.Material, 2000) || !composerText(pos.Assessment, 2000) {
			return fmt.Errorf("position %d lacks precise release-material evidence or completeness assessment", i+1)
		}
		for _, c := range pos.Composers {
			identities[c.Identity] = true
		}
	}
	if err := validateComposerCredits(p.Shared, 256); err != nil {
		return err
	}
	if len(identities) != len(p.Shared) {
		return errors.New("shared list must explicitly select every distinct position composer exactly once")
	}
	for _, c := range p.Shared {
		if !identities[c.Identity] {
			return errors.New("shared list includes an extra identity")
		}
	}
	a := p.Assessment
	if a.Classification != "Classical" {
		return errors.New("only an explicit Classical assessment can accept classical composer authority; Non-classical and Uncertain stay drafts")
	}
	for _, text := range []string{a.Edition, a.Inventory, a.Coverage, a.Reason} {
		if !composerText(text, 2000) {
			return errors.New("exact-edition material, inventory, all-position composer completeness and classification evidence are required")
		}
	}
	return nil
}
func (s *Store) AcceptReleaseComposers(release, anchor int64, revision int, token, classification string, classificationConsent, consent bool) error {
	if !classificationConsent {
		return errors.New("separate final classification and completeness consent is required")
	}
	if !consent {
		return errors.New("separate final composer acceptance consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, layout, err := s.checkComposerMutation(release, anchor, revision, token)
	if err != nil {
		return err
	}
	if p.Revision == 0 || !reflect.DeepEqual(p.Layout, layout) {
		return errors.New("composer evidence is stale; review the current layout and observations")
	}
	if classification != p.Assessment.Classification {
		return errors.New("final classification differs from the separately saved assessment")
	}
	if err := completeComposers(p); err != nil {
		return err
	}
	p.AcceptedAt = time.Now().UTC()
	p.ClassificationAcceptedAt = p.AcceptedAt
	p.Revision++
	return s.saveComposers(release, anchor, p, "human-reviewed classical composer authority accepted; not mapped metadata or source approval")
}
func (s *Store) saveComposers(release, anchor int64, p ReleaseComposerRecord, message string) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := reviewJSONBounds(raw); err != nil {
		return err
	}
	// layoutBinding has already bounded the anchor before decoding.
	j, err := s.get(anchor)
	if err != nil {
		return err
	}
	j.decision = fmt.Sprintf("Release %d composer review revision %d: %s. No jobs, classification drafts, metadata, files or queue changed.", release, p.Revision, message)
	return s.update(func(tx *sql.Tx) error {
		var size int
		err := tx.QueryRow(`SELECT octet_length(state)+octet_length(message)+octet_length(source)+octet_length(outputs) FROM history WHERE job=? ORDER BY id DESC LIMIT 1`, anchor).Scan(&size)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if size > maxLayoutMemberBytes {
			return errors.New("composer audit history exceeds 524288 bytes")
		}
		if _, err := tx.Exec("INSERT INTO release_composers(release,body) VALUES(?,?) ON CONFLICT(release) DO UPDATE SET body=excluded.body", release, string(raw)); err != nil {
			return err
		}
		return record(tx, &j)
	})
}
