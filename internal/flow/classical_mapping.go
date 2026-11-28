package flow

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// PrincipalCredit is an explicitly typed, ordered original performance credit.
// An identity is supplied by the reviewer, never inferred from a name.
type PrincipalCredit struct{ Kind, Identity, Name, Evidence string }

// ClassicalMapping binds a job's own identity review to immutable edition
// authority. AcceptedAt records processing approval, not mapping consent.
// Frozen initial proposals leave it zero. Source evidence stays historical
// across an explicitly approved same-identity link.
type ClassicalMapping struct {
	Version, AuthorityRevision, Position int
	Release                              int64
	AuthorityHash, Source, SourceHash    string
	Identity                             TitleChoice
	Performers                           []PrincipalCredit
	Tags                                 map[string][]string
	PerformerConsent, MappingConsent     time.Time
	AcceptedAt                           time.Time
}

type ClassicalMappingPage struct {
	Job       Job
	Authority ReleaseComposerRecord
	Hash      string
	Position  int
	Problem   string
}

const classicalSource = "classical mapping"

func ParsePrincipalCredits(input string) ([]PrincipalCredit, error) {
	if len(input) > 32768 {
		return nil, errors.New("principal credits exceed 32768 bytes")
	}
	input = strings.TrimSuffix(strings.ReplaceAll(input, "\r\n", "\n"), "\n")
	if strings.Count(input, "\n") >= 64 {
		return nil, errors.New("principal credits exceed 64 lines")
	}
	var out []PrincipalCredit
	for _, line := range strings.Split(input, "\n") {
		fields := strings.Split(line, "|")
		if len(fields) != 4 {
			return nil, errors.New("each principal credit needs kind | stable identity | exact name | original-credit evidence")
		}
		out = append(out, PrincipalCredit{strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1]), strings.TrimSpace(fields[2]), strings.TrimSpace(fields[3])})
	}
	return out, validatePrincipals(out)
}

func validatePrincipals(credits []PrincipalCredit) error {
	if len(credits) == 0 || len(credits) > 64 {
		return errors.New("select 1 to 64 ordered principal credits")
	}
	seen := map[string]bool{}
	for _, c := range credits {
		if (c.Kind != "performer" && c.Kind != "ensemble") || !composerText(c.Identity, 256) || strings.ContainsAny(c.Identity, " \t\n|") || seen[c.Identity] || !composerText(c.Evidence, 2000) {
			return errors.New("each principal needs an explicit performer or ensemble kind, unique stable identity and written original-credit evidence")
		}
		seen[c.Identity] = true
	}
	return nil
}

func mappingNames(credits []ComposerCredit) ([]string, error) {
	if len(credits) == 0 || len(credits) > 64 {
		return nil, errors.New("classical mapping requires 1 to 64 exact names per tag; no names were truncated")
	}
	var names []string
	for _, c := range credits {
		if c.Name == "" || c.Name != strings.TrimSpace(c.Name) || len(c.Name) > 512 || !utf8.ValidString(c.Name) || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 || slices.Contains(names, c.Name) {
			return nil, errors.New("classical names have an unsupported value or an exact-name collision; names cannot be changed, merged or split")
		}
		names = append(names, c.Name)
	}
	return names, nil
}

func authorityHash(p ReleaseComposerRecord) string {
	raw, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// mappingAuthority is immutable and local to one locked request or transaction.
// Integrity and full-edition checks run once; every mapping still checks its
// own source, tuple, principals, consents and exact outgoing names.
type mappingAuthority struct {
	ReleaseComposerRecord
	hash    string
	problem error
}

func inspectMappingAuthority(p ReleaseComposerRecord) mappingAuthority {
	a := mappingAuthority{ReleaseComposerRecord: p, hash: authorityHash(p)}
	if p.Version != 1 || p.AcceptedAt.IsZero() || p.ClassificationAcceptedAt.IsZero() {
		a.problem = errors.New("accepted composer authority changed or is unsupported; mapping is refused")
	} else {
		a.problem = completeComposers(p)
	}
	return a
}

// Ordinary and publication callers always inspect their current record. Only
// request-local and transaction-local callers reuse an inspected authority.
func mappingTags(p ReleaseComposerRecord, d ClassicalMapping) (map[string][]string, error) {
	return inspectMappingAuthority(p).tags(d)
}

func (p mappingAuthority) tags(d ClassicalMapping) (map[string][]string, error) {
	if p.problem != nil {
		return nil, p.problem
	}
	if p.Revision != d.AuthorityRevision || p.hash != d.AuthorityHash {
		return nil, errors.New("accepted composer authority changed or is unsupported; mapping is refused")
	}
	if d.Version != 1 || d.Position < 0 || d.Position >= len(p.Layout.Preview.Layout.Positions) || d.Source == "" || d.SourceHash == "" || d.Identity.At.IsZero() || !composerText(d.Identity.Note, 2000) || d.PerformerConsent.IsZero() || d.MappingConsent.IsZero() {
		return nil, errors.New("classical mapping lacks its exact position, source, identity or independent consents")
	}
	e, pos := d.Identity.Evidence, p.Layout.Preview.Layout.Positions[d.Position]
	if e.SourceHash != d.SourceHash || e.Release != p.Layout.Preview.Layout.Release || e.ReleaseTrack != pos.ReleaseTrack || e.Recording != pos.Recording || e.Disc != pos.Disc || e.Track != pos.Track || e.Tracks != pos.Tracks || e.Media != p.Layout.Preview.Layout.Media {
		return nil, errors.New("this job's reviewed tuple and position differ from accepted edition authority")
	}
	if err := validatePrincipals(d.Performers); err != nil {
		return nil, err
	}
	principals := make([]ComposerCredit, len(d.Performers))
	for i, c := range d.Performers {
		principals[i] = ComposerCredit{c.Identity, c.Name, c.Evidence}
	}
	tags := map[string][]string{}
	for key, credits := range map[string][]ComposerCredit{"ALBUMARTIST": p.Shared, "ARTIST": principals, "COMPOSER": p.Positions[d.Position].Composers} {
		var err error
		if tags[key], err = mappingNames(credits); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	return tags, nil
}

func mappedKey(key string) bool {
	return slices.Contains([]string{"ALBUMARTIST", "ARTIST", "COMPOSER"}, normalized(key))
}

func mappingCollisions(m Metadata) error {
	for key := range m.Tags {
		if mappedKey(key) && key != normalized(key) {
			return fmt.Errorf("%s collides with an exact classical tag; mapping cannot rename or remove it", key)
		}
	}
	for key := range m.Designated {
		if mappedKey(key) {
			return fmt.Errorf("%s has an optional-tag decision; mapping cannot override it", key)
		}
	}
	for key := range m.Verified {
		if mappedKey(key) {
			return fmt.Errorf("%s has an identifier decision; mapping cannot override it", key)
		}
	}
	return nil
}

func (s *Store) classicalPage(j Job) (ClassicalMappingPage, error) {
	p := ClassicalMappingPage{Job: j, Position: -1}
	if j.Release == nil {
		return p, errors.New("classical mapping requires explicit exact-release membership")
	}
	var err error
	p.Authority, err = s.composerRecord(j.Release.ID)
	if err != nil {
		return p, err
	}
	if p.Authority.AcceptedAt.IsZero() {
		return p, errors.New("accept complete release composer authority first; a classification draft is not authority")
	}
	p.Hash = authorityHash(p.Authority)
	if j.Classical != nil {
		p.Position = j.Classical.Position
		tags, err := mappingTags(p.Authority, *j.Classical)
		if err != nil {
			return p, err
		}
		if j.Classical.Release != j.Release.ID || !reflect.DeepEqual(tags, j.Classical.Tags) {
			return p, errors.New("accepted classical snapshot no longer agrees with its edition authority")
		}
		return p, nil
	}
	if j.Approved != nil || !j.CanLookup() {
		return p, errors.New("classical mapping supports first approval only")
	}
	c, err := j.relationshipDraftIdentity(j.Shown)
	if err != nil {
		return p, err
	}
	for i, pos := range p.Authority.Layout.Preview.Layout.Positions {
		e := c.Evidence
		if pos.ReleaseTrack == e.ReleaseTrack && pos.Recording == e.Recording && pos.Disc == e.Disc && pos.Track == e.Track {
			p.Position = i
		}
	}
	if p.Position < 0 {
		return p, errors.New("this job's reviewed tuple is not an exact accepted position")
	}
	return p, nil
}

func (s *Store) ClassicalMappingPreview(id int64) (ClassicalMappingPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return ClassicalMappingPage{}, err
	}
	p, err := s.classicalPage(j)
	if err != nil {
		p.Problem = err.Error()
	}
	return p, nil
}

// SaveClassicalMapping saves two independent consents, but no audio approval.
func (s *Store) SaveClassicalMapping(id int64, revision int, sourceHash, authority string, performers []PrincipalCredit, performerConsent, mappingConsent bool) error {
	if !performerConsent || !mappingConsent {
		return errors.New("separate principal-performer and mapping consents are both required; processing approval stays separate")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRelationshipSource(j, revision, sourceHash, false); err != nil {
		return err
	}
	p, err := s.classicalPage(j)
	if err != nil {
		return err
	}
	if p.Hash != authority {
		return errors.New("accepted composer record changed; reload the mapping")
	}
	d := &ClassicalMapping{Version: 1, Release: j.Release.ID, AuthorityRevision: p.Authority.Revision, AuthorityHash: p.Hash, Position: p.Position, Source: j.Source, SourceHash: j.SourceHash, Identity: *j.DraftTitle, Performers: slices.Clone(performers), PerformerConsent: time.Now().UTC(), MappingConsent: time.Now().UTC()}
	if d.Tags, err = mappingTags(p.Authority, *d); err != nil {
		return err
	}
	if err = j.mappingConflicts(d.Tags, j.Proposed); err != nil {
		return err
	}
	j.DraftClassical = d
	j.decision = "Classical principal credits and exact mapping saved unapproved with separate consents. No source approval, file or queue change."
	return s.save(&j)
}

func (j Job) mappingConflicts(tags map[string][]string, m Metadata) error {
	if err := mappingCollisions(m); err != nil {
		return err
	}
	// Equal text does not transfer authority or supersede an explicit decision.
	// Refuse without clearing its evidence; resolution must be a separate action.
	for key := range tags {
		if _, ok := j.Draft[key]; ok {
			return fmt.Errorf("%s mapping conflicts with an explicit manual draft, even with equal text; resolve that decision separately", key)
		}
	}
	if d := j.DraftRelease; d != nil && slices.Contains(d.Keys, "ALBUMARTIST") {
		return errors.New("mapping conflicts with the explicit release album-artist choice, even with equal text; resolve that decision separately")
	}
	if j.TrackArtistChoice() != nil {
		return errors.New("principal mapping conflicts with the explicit MusicBrainz artist choice, even with equal text; discard that choice separately")
	}
	if j.DraftITunesArtist != nil {
		return errors.New("principal mapping conflicts with the explicit provider artist choice, even with equal text; resolve that decision separately")
	}
	if d := j.RecordingRelationshipChoice(); d != nil && slices.Contains(d.Keys, "COMPOSER") {
		return errors.New("mapping conflicts with the explicit conditional composer choice, even with equal text; discard that choice separately")
	}
	if d := j.DraftRelationships; d != nil && slices.Contains(d.Keys, "COMPOSER") {
		return errors.New("mapping conflicts with the explicit relationship composer choice, even with equal text; resolve that decision separately")
	}
	return nil
}

func (s *Store) applyClassical(q holdQuery, j *Job, base *Metadata, composers map[int64]mappingAuthority, observations composerObservations) error {
	if j.Classical != nil {
		if j.Fresh() {
			return errors.New("different-identity replacement of classical mapping is not supported")
		}
		return checkMappedMetadata(*j, *base)
	}
	if j.Release == nil {
		if j.DraftClassical != nil {
			return errors.New("classical mapping lost its release membership")
		}
		return nil
	}
	p, cached := composers[j.Release.ID]
	if !cached {
		record, err := composerRecordObserved(q, j.Release.ID, observations)
		if err != nil {
			return err
		}
		p = inspectMappingAuthority(record)
	}
	if p.AcceptedAt.IsZero() {
		if j.DraftClassical != nil {
			return errors.New("classical mapping lost its accepted composer authority; review mapping again")
		}
		return nil
	}
	d := j.DraftClassical
	if j.Approved != nil || d == nil {
		return errors.New("accepted Classical release requires this job's own first-approval mapping; composer acceptance alone cannot approve audio")
	}
	identity, err := j.relationshipDraftIdentity(base.Value)
	if err != nil {
		return err
	}
	if d.Release != j.Release.ID || d.Source != j.Source || d.SourceHash != j.SourceHash || !reflect.DeepEqual(*identity, d.Identity) || !d.AcceptedAt.IsZero() {
		return errors.New("classical mapping source, membership or separately reviewed identity changed; review mapping again")
	}
	tags, err := p.tags(*d)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(tags, d.Tags) {
		return errors.New("saved classical mapping values differ from immutable authority")
	}
	if err = j.mappingConflicts(tags, *base); err != nil {
		return err
	}
	for _, key := range []string{"ARTIST", "ALBUMARTIST"} {
		if !slices.Equal(base.Tags[key], tags[key]) {
			return fmt.Errorf("%s must equal the separately reviewed classical mapping; no submitted edit was overridden", key)
		}
	}
	base.Tags = maps.Clone(base.Tags)
	for key, values := range tags {
		base.Tags[key] = slices.Clone(values)
	}
	return nil
}

func checkMappedMetadata(j Job, m Metadata) error {
	d := j.Classical
	if d == nil || d.AcceptedAt.IsZero() {
		return errors.New("classical mapping has no independent processing approval")
	}
	if err := mappingCollisions(m); err != nil {
		return err
	}
	for key, values := range d.Tags {
		if !slices.Equal(m.Tags[key], values) {
			return fmt.Errorf("%s is protected by accepted classical mapping", key)
		}
	}
	e := d.Identity.Evidence
	for _, p := range []struct {
		key      string
		n, total int
	}{{"DISCNUMBER", e.Disc, e.Media}, {"TRACKNUMBER", e.Track, e.Tracks}} {
		n, total, ok := position(m.Value(p.key))
		if !ok || n != p.n || (total != 0 && total != p.total) {
			return errors.New("accepted classical position cannot change")
		}
	}
	return nil
}

// Check all writes at the existing transaction boundary. This protects the
// same three fields across corrections, refresh, identifier and lifecycle paths.
func guardClassicalSave(tx holdQuery, jobs ...*Job) error {
	composers := map[int64]mappingAuthority{}
	readComposer := func(release int64) (mappingAuthority, error) {
		if p, ok := composers[release]; ok {
			return p, nil
		}
		p, err := composerRecordFrom(tx, release)
		if err != nil {
			return mappingAuthority{}, err
		}
		a := inspectMappingAuthority(p)
		composers[release] = a
		return a, nil
	}
	for _, j := range jobs {
		var before Job
		if j.ID != 0 {
			var raw string
			if err := tx.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &before); err != nil {
				return err
			}
		}
		cancelled := false
		if before.Classical != nil && j.Classical == nil && before.LinkPrior != nil {
			for _, other := range jobs {
				if other.ID == before.Replaces && other.State == "published" && other.ReplacedBy == 0 && reflect.DeepEqual(other.Classical, before.Classical) && j.Replaces == 0 && j.Approved == nil && j.Release == nil && before.Revision == before.LinkPrior.Revision {
					cancelled = true
				}
			}
		}
		if before.Classical != nil && !cancelled && !reflect.DeepEqual(before.Classical, j.Classical) {
			return errors.New("accepted classical snapshot cannot be changed or removed")
		}
		if before.Release != nil && (j.Release == nil || j.Release.ID != before.Release.ID) && !cancelled {
			p, err := readComposer(before.Release.ID)
			if err != nil {
				return err
			}
			if !p.AcceptedAt.IsZero() {
				moved := false
				for _, other := range jobs {
					if j.State == "replaced" && j.ReplacedBy == other.ID && other.Replaces == j.ID && reflect.DeepEqual(other.Release, before.Release) && before.Classical != nil && reflect.DeepEqual(other.Classical, before.Classical) {
						moved = true
					}
				}
				if !moved {
					return errClassicalMembership
				}
			}
		}
		if j.Classical != nil {
			if j.NewIdentity != "" || j.Approved == nil {
				return errors.New("classical mapping cannot authorize a different identity or lose its approval")
			}
			if err := checkMappedMetadata(*j, *j.Approved); err != nil {
				return err
			}
			for key := range j.Classical.Tags {
				if j.FieldSources[key] != classicalSource {
					return fmt.Errorf("%s provenance is protected by classical mapping", key)
				}
			}
			if before.Classical != nil && !reflect.DeepEqual(before.Roles["COMPOSER"], j.Roles["COMPOSER"]) {
				return errors.New("accepted classical composer evidence cannot be replaced by relationship refresh")
			}
			if j.State != "replaced" && (j.Release == nil || j.Release.ID != j.Classical.Release) {
				return errors.New("accepted classical mapping requires its release membership")
			}
		}
		if j.Approved != nil && j.Release != nil {
			p, err := readComposer(j.Release.ID)
			if err != nil {
				return err
			}
			if !p.AcceptedAt.IsZero() && j.Classical == nil {
				return errors.New("accepted Classical release requires an individual mapped approval; published conversion is not supported")
			}
			if j.Classical != nil && (j.State == "queued" || j.State == "active" || j.State == "published") {
				tags, err := p.tags(*j.Classical)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(tags, j.Classical.Tags) {
					return errors.New("classical snapshot integrity check failed")
				}
			}
		}
	}
	return nil
}

var errClassicalMembership = errors.New("accepted Classical release membership cannot be removed; different-identity conversion is not supported")

// classicalLeaveBlock explains why guardClassicalSave refuses every member
// leaving release: an accepted composer authority or an unusable composer
// record. It reads one record per release. A database error is returned as err.
func classicalLeaveBlock(q interface{ QueryRow(string, ...any) *sql.Row }, release int64) (blocked, err error) {
	p, err := composerRecordFrom(q, release)
	var decode composerDecodeError
	var invalid composerInvalidError
	switch {
	case errors.As(err, &decode) || errors.As(err, &invalid) || errors.Is(err, errComposerRecordTooLarge):
		return err, nil
	case err != nil:
		return nil, err
	case !p.AcceptedAt.IsZero():
		return errClassicalMembership, nil
	}
	return nil, nil
}

func (s *Store) checkClassicalPublication(j Job) error {
	return checkClassicalPublicationFrom(s.db, j)
}

func checkClassicalPublicationFrom(q interface{ QueryRow(string, ...any) *sql.Row }, j Job) error {
	if j.Classical == nil {
		if j.Release != nil {
			p, err := composerRecordFrom(q, j.Release.ID)
			if err != nil {
				return err
			}
			if !p.AcceptedAt.IsZero() {
				return errors.New("classical publication requires an accepted job mapping")
			}
		}
		return nil
	}
	p, err := composerRecordFrom(q, j.Classical.Release)
	if err != nil {
		return err
	}
	tags, err := mappingTags(p, *j.Classical)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(tags, j.Classical.Tags) {
		return errors.New("classical snapshot integrity check failed")
	}
	if j.Release == nil || j.Release.ID != j.Classical.Release {
		return errors.New("classical publication lost release membership")
	}
	return checkMappedMetadata(j, *j.Approved)
}
