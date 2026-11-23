package flow

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// RecordingIdentityBinding names one position in one exact successful inspection.
// Observation binds the complete supported layout, not a physical inventory claim.
type RecordingIdentityBinding struct {
	Source, SourceHash, Observation, ListToken string
	Release, ReleaseTrack, Recording           string
	Disc, Media, Track, Tracks, Inspection     int
	SourceSeconds                              float64
	TrackMillis                                int64
	SelectedAt, InspectedAt                    time.Time
}

// RecordingIdentityDraft is never authority for processing or another field.
// Its exact evidence and independent consent times remain separate from approval.
type RecordingIdentityDraft struct {
	Binding                                        RecordingIdentityBinding
	RecordingNote, EditionReference, InventoryNote string
	RecordingAt, EditionAt                         time.Time
}

// AcceptedRecordingIdentity retains identity evidence, not field or tag authority.
// Revision is the original saved selection revision, never the processing revision.
// The complete successful inspection survives retirement of the search path.
type AcceptedRecordingIdentity struct {
	RecordingIdentityDraft
	Result     RecordingSearchResult
	Revision   int
	Inspection RecordingInspection
}

func checkRecordingIdentityNotes(recording, edition, inventory string) error {
	for _, field := range []struct{ name, value string }{{"recording evidence", recording}, {"edition reference", edition}, {"inventory evidence", inventory}} {
		if len(field.value) > 2000 || strings.TrimSpace(field.value) == "" || !utf8.ValidString(field.value) || strings.ContainsRune(field.value, 0) {
			return fmt.Errorf("recording identity %s must contain 1 to 2000 bytes of valid written evidence", field.name)
		}
	}
	return nil
}

// prospectiveRecordingIdentity never drops a saved invalid draft. Same-identity
// approval keeps original evidence without granting approval to a new source.
func (j Job) prospectiveRecordingIdentity(m Metadata) (*AcceptedRecordingIdentity, error) {
	d := j.RecordingIdentityDraft()
	if d == nil {
		if j.Fresh() {
			return nil, nil
		}
		return j.AcceptedRecordingIdentity, nil
	}
	if !j.CanLookup() || d.RecordingAt.IsZero() || d.EditionAt.IsZero() {
		return nil, errors.New("recording identity draft needs its separate prior recording and edition/inventory consents; review or explicitly discard it")
	}
	if err := checkRecordingIdentityNotes(d.RecordingNote, d.EditionReference, d.InventoryNote); err != nil {
		return nil, err
	}
	// Check the actual approval values, not superseded saved core edits.
	// Imported positions remain independent contradictions in the shared check.
	j.Draft = map[string]string{"DISCNUMBER": m.Value("DISCNUMBER"), "TRACKNUMBER": m.Value("TRACKNUMBER")}
	b, err := j.recordingIdentityBinding(d.Binding.ReleaseTrack)
	if err != nil {
		return nil, fmt.Errorf("recording identity draft is invalid: %w; review or explicitly discard it", err)
	}
	if !reflect.DeepEqual(b, d.Binding) {
		return nil, errors.New("recording identity draft source or observation binding changed; review or explicitly discard it")
	}
	p := j.RecordingObservation()
	accepted := &AcceptedRecordingIdentity{RecordingIdentityDraft: *d, Result: p.Result, Revision: p.Revision, Inspection: p.Inspection}
	if err := accepted.checkMetadata(m); err != nil {
		return nil, err
	}
	return accepted, nil
}

// EvidenceJSON is escaped by templates. It includes the complete observation,
// exact human notes and original consent times, not only an integrity hash.
func (a AcceptedRecordingIdentity) EvidenceJSON() string {
	b, _ := json.MarshalIndent(a, "", "  ")
	return string(b)
}

func (a AcceptedRecordingIdentity) checkMetadata(m Metadata) error {
	b := a.Binding
	if a.RecordingAt.IsZero() || a.EditionAt.IsZero() {
		return errors.New("accepted recording identity lacks separate consents")
	}
	if err := checkRecordingIdentityNotes(a.RecordingNote, a.EditionReference, a.InventoryNote); err != nil {
		return err
	}
	i := a.Inspection
	if b.Source == "" || b.SourceHash == "" || len(b.ListToken) != 64 || len(b.Observation) != 64 || b.SelectedAt.IsZero() || b.InspectedAt.IsZero() ||
		i.Status != "observed" || i.Failure != "" || i.AttemptedAt.IsZero() || i.Preview == nil || i.Number != b.Inspection || i.Preview.Number != b.Inspection ||
		i.Release != b.Release || i.Preview.Layout.Release != b.Release || !i.Preview.At.Equal(b.InspectedAt) || a.Result.ID != b.Recording {
		return errors.New("accepted recording identity has incomplete source or inspection evidence")
	}
	p := RecordingObservation{Source: b.Source, SourceHash: b.SourceHash, ListToken: b.ListToken, Result: a.Result, Revision: a.Revision, At: b.SelectedAt, Inspection: i}
	if recordingIdentityObservationToken(p, b.SourceSeconds) != b.Observation {
		return errors.New("accepted recording identity evidence binding changed")
	}
	if err := checkRecordingIdentityLayout(i.Preview.Layout); err != nil {
		return err
	}
	found := false
	for _, p := range i.Preview.Layout.Positions {
		if p.ReleaseTrack == b.ReleaseTrack {
			found = p.Recording == b.Recording && p.Disc == b.Disc && p.Track == b.Track && p.Tracks == b.Tracks
		}
	}
	if !found || b.Media != i.Preview.Layout.Media || b.TrackMillis <= 0 || b.TrackMillis != i.Preview.Millis[b.ReleaseTrack] || b.SourceSeconds <= 0 || !durationWithin(b.TrackMillis, b.SourceSeconds, 3000) {
		return errors.New("accepted recording identity position or duration contradicts its complete inspection")
	}
	for _, field := range []struct {
		key      string
		n, total int
	}{{"DISCNUMBER", b.Disc, b.Media}, {"TRACKNUMBER", b.Track, b.Tracks}} {
		n, total, ok := position(m.Value(field.key))
		if !ok || n != field.n || total != 0 && total != field.total {
			return fmt.Errorf("recording identity conflicts with outgoing %s", field.key)
		}
	}
	for _, family := range []struct{ name, value string }{{"MusicBrainz release", b.Release}, {"MusicBrainz release track", b.ReleaseTrack}, {"MusicBrainz recording", b.Recording}} {
		for _, id := range m.VerifiedIDs(family.name) {
			if id != family.value {
				return fmt.Errorf("accepted recording identity contradicts separately verified %s", family.name)
			}
		}
	}
	return nil
}

// RecordingIdentityDraft returns even a stale draft, so it cannot disappear from
// display or silently bypass validation when its observation is ineligible.
func (j Job) RecordingIdentityDraft() *RecordingIdentityDraft {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.IdentityDraft
	}
	return nil
}

func (j Job) recordingIdentityObservation() (*RecordingObservation, error) {
	p := j.RecordingObservation()
	if p == nil {
		return nil, errors.New("select a current saved recording before drafting its identity")
	}
	i := p.Inspection
	if p.At.IsZero() || i.AttemptedAt.IsZero() {
		return nil, errors.New("recording identity needs a saved selection and inspection generation")
	}
	if i.Status != "observed" || i.Number < 1 || i.Failure != "" || i.Preview == nil ||
		i.Preview.Number != i.Number || i.Preview.At.IsZero() || i.Release != i.Preview.Layout.Release {
		return nil, errors.New("recording identity needs the latest successful release inspection; retained older observations cannot authorize a draft")
	}
	if len(i.Preview.Millis) == 0 {
		return nil, errors.New("recording identity needs supplied release-track durations; older observations need fresh inspection")
	}
	if err := checkRecordingIdentityLayout(i.Preview.Layout); err != nil {
		return nil, err
	}
	return p, nil
}

func checkRecordingIdentityLayout(layout ReleaseLayout) error {
	if !mbid.MatchString(layout.Release) || layout.Media < 1 || layout.Media > maxLayoutMedia || len(layout.Positions) == 0 || len(layout.Positions) > maxLayoutTracks {
		return errors.New("recording identity needs a complete supported observed layout")
	}
	ids, positions := map[string]bool{}, map[[2]int]bool{}
	counts, totals := map[int]int{}, map[int]int{}
	for _, pos := range layout.Positions {
		at := [2]int{pos.Disc, pos.Track}
		if pos.Disc < 1 || pos.Disc > layout.Media || pos.Track < 1 || pos.Tracks < pos.Track || pos.Tracks > maxLayoutTracks ||
			!mbid.MatchString(pos.ReleaseTrack) || !mbid.MatchString(pos.Recording) || !text(pos.Title) || ids[pos.ReleaseTrack] || positions[at] ||
			(totals[pos.Disc] != 0 && totals[pos.Disc] != pos.Tracks) {
			return errors.New("recording identity refuses incomplete positions or duplicate release-track identifiers")
		}
		ids[pos.ReleaseTrack], positions[at] = true, true
		counts[pos.Disc]++
		totals[pos.Disc] = pos.Tracks
	}
	for disc := 1; disc <= layout.Media; disc++ {
		if counts[disc] == 0 || counts[disc] != totals[disc] {
			return errors.New("recording identity needs every position on each observed medium")
		}
	}
	return nil
}

// RecordingIdentityToken changes with the selected list, selection, inspection,
// complete observed layout and durations. A later empty search grants nothing new.
func (j Job) RecordingIdentityToken() string {
	p, err := j.recordingIdentityObservation()
	if err != nil {
		return ""
	}
	return recordingIdentityObservationToken(*p, j.Duration)
}

func recordingIdentityObservationToken(p RecordingObservation, duration float64) string {
	b, err := json.Marshal(struct {
		Selection  string
		Inspection RecordingInspection
		Duration   float64
	}{p.token(), p.Inspection, duration})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (j Job) RecordingIdentityDiscardToken() string {
	p := j.RecordingIdentityDraft()
	if p == nil {
		return ""
	}
	b, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type RecordingIdentityPosition struct {
	LayoutPosition
	Millis   int64
	Supplied bool
}

// RecordingIdentityPositions offers actual saved positions, never a guessed
// occurrence. Unknown durations stay visible but cannot pass draft validation.
func (j Job) RecordingIdentityPositions() []RecordingIdentityPosition {
	p, err := j.recordingIdentityObservation()
	if err != nil {
		return nil
	}
	var out []RecordingIdentityPosition
	for _, pos := range p.Inspection.Preview.Layout.Positions {
		if pos.Recording == p.Result.ID {
			millis, supplied := p.Inspection.Preview.Millis[pos.ReleaseTrack]
			out = append(out, RecordingIdentityPosition{LayoutPosition: pos, Millis: millis, Supplied: supplied})
		}
	}
	return out
}

func (j Job) RecordingIdentityProblem() string {
	_, err := j.recordingIdentityObservation()
	if err != nil {
		return err.Error()
	}
	if j.Duration <= 0 || math.IsNaN(j.Duration) || math.IsInf(j.Duration, 0) {
		return "recording identity needs a known source duration"
	}
	return ""
}

func (j Job) recordingIdentityBinding(track string) (RecordingIdentityBinding, error) {
	var b RecordingIdentityBinding
	p, err := j.recordingIdentityObservation()
	if err != nil {
		return b, err
	}
	if problem := j.RecordingIdentityProblem(); problem != "" {
		return b, errors.New(problem)
	}
	var chosen *LayoutPosition
	for _, pos := range p.Inspection.Preview.Layout.Positions {
		if pos.ReleaseTrack == track {
			copy := pos
			chosen = &copy
		}
	}
	if chosen == nil || chosen.Recording != p.Result.ID {
		return b, errors.New("recording identity position must be one saved release track referencing the selected recording")
	}
	millis := p.Inspection.Preview.Millis[track]
	if millis <= 0 || !durationWithin(millis, j.Duration, 3000) {
		return b, errors.New("recording identity needs a known release-track duration within 3 seconds of the source; older observations need fresh inspection")
	}
	layout := p.Inspection.Preview.Layout
	b = RecordingIdentityBinding{Source: j.Source, SourceHash: j.SourceHash, Observation: j.RecordingIdentityToken(), ListToken: p.ListToken,
		Release: layout.Release, ReleaseTrack: track, Recording: p.Result.ID, Disc: chosen.Disc, Media: layout.Media, Track: chosen.Track, Tracks: chosen.Tracks,
		Inspection: p.Inspection.Number, SourceSeconds: j.Duration, TrackMillis: millis, SelectedAt: p.At, InspectedAt: p.Inspection.Preview.At}
	for _, field := range []struct {
		key      string
		n, total int
	}{{"DISCNUMBER", b.Disc, b.Media}, {"TRACKNUMBER", b.Track, b.Tracks}} {
		for index, value := range []string{j.Proposed.Value(field.key), j.Shown(field.key)} {
			if index == 0 && value == "" {
				continue
			}
			n, total, ok := position(value)
			if !ok || n != field.n || (total != 0 && total != field.total) {
				return b, fmt.Errorf("recording identity conflicts with imported or reviewed %s", field.key)
			}
		}
	}
	for _, field := range []struct{ key, value string }{
		{"MUSICBRAINZ_ALBUMID", b.Release}, {"MUSICBRAINZ_RELEASETRACKID", b.ReleaseTrack}, {"MUSICBRAINZ_TRACKID", b.Recording},
	} {
		family, _ := identifierFamily(field.key)
		for key, values := range j.Proposed.Tags {
			f, _ := identifierFamily(key)
			if f.group == family.group && len(values) > 0 && !family.same(values, []string{field.value}) {
				return b, fmt.Errorf("recording identity conflicts with imported identifier %s", key)
			}
		}
	}
	check := func(e *Evidence) bool {
		if e == nil || e.SourceHash != j.SourceHash || e.At.IsZero() {
			return false
		}
		for _, pair := range [][2]string{{e.Release, b.Release}, {e.ReleaseID, b.Release}, {e.ReleaseTrack, b.ReleaseTrack}, {e.Recording, b.Recording}, {e.RecordingID, b.Recording}} {
			if pair[0] != "" && pair[0] != pair[1] {
				return true
			}
		}
		return (e.Disc > 0 && e.Disc != b.Disc) || (e.Media > 0 && e.Media != b.Media) ||
			(e.Track > 0 && e.Track != b.Track) || (e.Tracks > 0 && e.Tracks != b.Tracks) ||
			(e.Millis > 0 && !durationWithin(e.Millis, j.Duration, 3000)) ||
			(e.Failure == "" && e.ReleaseID == b.Release && e.ReleaseTrack == b.ReleaseTrack && !e.Listed)
	}
	if check(j.MusicBrainz) || (j.DraftTitle != nil && check(&j.DraftTitle.Evidence)) {
		return b, errors.New("recording identity conflicts with applicable MusicBrainz check or separately reviewed title identity")
	}
	if f := j.AcoustID; f != nil && f.SourceHash == j.SourceHash && !f.At.IsZero() {
		if ids := f.Recordings(); len(ids) > 0 && !slices.Contains(ids, b.Recording) {
			return b, errors.New("recording identity conflicts with current fingerprint evidence")
		}
	}
	return b, nil
}

// SetRecordingIdentityDraft saves valid core edits with one independently
// evidenced draft or its explicit discard. It sends no provider request.
func (s *Store) SetRecordingIdentityDraft(id int64, rev int, token, track string, draft map[string]string, save bool,
	recordingNote, editionReference, inventoryNote string, recordingConsent, editionConsent, discardConsent bool) (int, error) {
	if save {
		if !recordingConsent || !editionConsent {
			return rev, errors.New("recording identity and exact edition/inventory need separate consents")
		}
		if err := checkRecordingIdentityNotes(recordingNote, editionReference, inventoryNote); err != nil {
			return rev, err
		}
	} else if !discardConsent {
		return rev, errors.New("recording identity discard needs its separate explicit consent")
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := j.requireManualDateDiscard(); err != nil {
			return err
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		if save {
			if j.RecordingIdentityDraft() != nil {
				return errors.New("explicitly discard the recording identity draft before replacement")
			}
			if len(token) != 64 || token != j.RecordingIdentityToken() {
				return errors.New("recording identity observation changed; choose from the current inspection")
			}
			binding, err := j.recordingIdentityBinding(track)
			if err != nil {
				return err
			}
			if err = s.recordingIdentityRelease(*j, binding); err != nil {
				return err
			}
			now := time.Now().UTC()
			j.RecordingSearch.Selected.IdentityDraft = &RecordingIdentityDraft{Binding: binding, RecordingNote: recordingNote, EditionReference: editionReference,
				InventoryNote: inventoryNote, RecordingAt: now, EditionAt: now}
			j.decision = "Recording identity draft saved UNAPPROVED with independent recording and edition/inventory evidence and separate consents. Ordinary or reviewed-initial-library approval must revalidate this exact draft before promotion. No metadata, identifier, membership, files or queue changed."
		} else {
			if j.RecordingIdentityDraft() == nil || len(token) != 64 || token != j.RecordingIdentityDiscardToken() {
				return errors.New("recording identity draft changed; reload before explicit discard")
			}
			j.discardConditionalTitleConversion()
			j.RecordingSearch.Selected.IdentityDraft, j.RecordingSearch.Selected.TitleChoice, j.RecordingSearch.Selected.AlbumTitleChoice, j.RecordingSearch.Selected.RelationshipObservation, j.RecordingSearch.Selected.RelationshipChoice, j.RecordingSearch.Selected.TrackCreditObservation, j.RecordingSearch.Selected.TrackArtistChoice, j.RecordingSearch.Selected.AlbumArtistChoice, j.RecordingSearch.Selected.DateChoice = nil, nil, nil, nil, nil, nil, nil, nil, nil
			j.RecordingSearch.Selected.GenreObservation = nil
			j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
			j.retireRecordingAlbumTitleConversion()
			j.decision = "Unapproved recording identity draft explicitly discarded. Core edits saved unapproved; no metadata, identifier, membership, files or queue changed."
		}
		j.DraftDate = nil
		j.DraftEditionReuse = nil
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

// Explicit local membership can contradict a tuple but never authorize it.
// Only current-source peer approvals supply these verified constraints.
func (s *Store) recordingIdentityRelease(j Job, b RecordingIdentityBinding) error {
	if j.Release == nil {
		return nil
	}
	rows, err := s.db.Query("SELECT body FROM jobs WHERE json_extract(body,'$.Release.ID')=? AND id<>?", j.Release.ID, j.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var peer Job
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = unmarshalJob([]byte(raw), &peer); err != nil {
			return err
		}
		if peer.Approved == nil || peer.ApprovedSourceHash == "" || peer.ApprovedSourceHash != peer.SourceHash {
			continue
		}
		if a := peer.AcceptedRecordingIdentity; a != nil {
			if err := a.checkMetadata(*peer.Approved); err != nil {
				return err
			}
			if a.Binding.Release != b.Release {
				return errors.New("recording identity conflicts with a release member's accepted edition")
			}
			if a.Binding.ReleaseTrack == b.ReleaseTrack {
				return errors.New("recording identity repeats a release track accepted for another member")
			}
		}
		for _, release := range peer.Approved.VerifiedIDs("MusicBrainz release") {
			if release != b.Release {
				return errors.New("recording identity conflicts with a release member's verified edition")
			}
		}
		if slices.Contains(peer.Approved.VerifiedIDs("MusicBrainz release track"), b.ReleaseTrack) {
			return errors.New("recording identity repeats a release track verified for another member")
		}
	}
	return rows.Err()
}
