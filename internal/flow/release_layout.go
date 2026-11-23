package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	maxLayoutMembers     = 100
	maxLayoutMedia       = 100
	maxLayoutTracks      = 1000
	maxLayoutBytes       = 1 << 20
	maxLayoutMemberBytes = 512 << 10
)

// ReleaseLayout is an observation, not accepted identity, credits or metadata.
// Repeated recordings remain separate release-track positions.
type ReleaseLayout struct {
	Release   string
	Media     int
	Positions []LayoutPosition
}
type LayoutPosition struct {
	Disc, Track, Tracks            int
	ReleaseTrack, Recording, Title string
	Local                          int64 // Associated member at this imported position; not verified identity.
}
type LayoutMember struct {
	ID                 int64
	Revision           int
	Source, SourceHash string
	Disc, Track        int
}
type LayoutBinding struct {
	Release, Anchor int64
	Identity        TitleChoice
	Duration        float64
	Members         []LayoutMember
}
type LayoutCapture struct {
	Binding LayoutBinding
	Layout  ReleaseLayout
	At      time.Time
}
type LayoutRecord struct {
	Number      int
	AttemptedAt time.Time
	Failure     string
	Preview     *LayoutCapture
	Positions   map[int]PositionRelationshipRecord `json:",omitempty"`
}
type ReleaseLayoutPage struct {
	Release, Anchor       int64
	Binding               LayoutBinding
	Token, Problem, Stale string
	Record                LayoutRecord
	Positions             []PositionRelationshipPage
}

// fullLayout checks the entire observed list, not the old per-track
// TitleStructure flag. Pregaps, data tracks and partial offsets are unsupported.
func (r mbRelease) fullLayout(id string) (ReleaseLayout, error) {
	out := ReleaseLayout{Release: r.ID, Media: len(r.Media)}
	if r.ID != id || !r.valid() {
		return out, errors.New("release layout has invalid identifiers or text, or differs from the reviewed release")
	}
	if len(r.Media) == 0 || len(r.Media) > maxLayoutMedia {
		return out, errors.New("release layout must contain 1 to 100 media")
	}
	count := 0
	for _, m := range r.Media {
		if (len(m.Pregap) != 0 && string(m.Pregap) != "null") ||
			len(m.DataTracks) != 0 || m.DataTrackCount != 0 || m.DataTrackOffset != 0 || m.TrackOffset != 0 {
			return out, errors.New("release layout has unsupported pregap, data tracks or offsets; no layout was saved")
		}
		count += len(m.Tracks)
		if count > maxLayoutTracks || m.TrackCount > maxLayoutTracks {
			return out, errors.New("release layout exceeds 1000 track positions")
		}
	}
	if !r.titleStructure() {
		return out, errors.New("release layout is incomplete or has duplicate media, track positions or release-track identifiers")
	}
	for _, m := range r.Media {
		for _, t := range m.Tracks {
			out.Positions = append(out.Positions, LayoutPosition{Disc: m.Position, Track: t.Position, Tracks: m.TrackCount, ReleaseTrack: t.ID, Recording: t.Recording.ID, Title: t.Title})
		}
	}
	slices.SortFunc(out.Positions, func(a, b LayoutPosition) int {
		if a.Disc != b.Disc {
			return a.Disc - b.Disc
		}
		return a.Track - b.Track
	})
	return out, nil
}

// releaseLayoutResponseError marks invalid provider data only after transport
// succeeds. Other callers retain their existing error and refusal behavior.
type releaseLayoutResponseError struct{ error }

func (e *releaseLayoutResponseError) Unwrap() error { return e.error }

// Fresh layout capture uses the documented release lookup through the existing
// transport. It neither reads nor writes the per-track title cache.
func (c *MusicBrainz) releaseLayout(ctx context.Context, id string) (mbRelease, ReleaseLayout, error) {
	r, layout, _, err := c.releaseLayoutResponse(ctx, id)
	return r, layout, err
}

func (c *MusicBrainz) releaseLayoutResponse(ctx context.Context, id string) (mbRelease, ReleaseLayout, []byte, error) {
	r, layout, body, err := c.releaseLayoutResponseBounded(ctx, id, 0)
	if err != nil {
		return r, layout, nil, err
	}
	return r, layout, body, nil
}

// releaseLayoutResponseBounded retains native bytes on a validation failure.
// A positive limit is checked before decoding any provider collections.
func (c *MusicBrainz) releaseLayoutResponseBounded(ctx context.Context, id string, limit int) (mbRelease, ReleaseLayout, []byte, error) {
	var r mbRelease
	key := "/ws/2/release/" + id + "?" + url.Values{"inc": {"recordings artist-credits"}, "fmt": {"json"}}.Encode()
	body, err := c.get(ctx, key)
	if err != nil {
		return r, ReleaseLayout{}, nil, err
	}
	if limit > 0 && len(body) > limit {
		return r, ReleaseLayout{}, nil, &releaseLayoutResponseError{errors.New("MusicBrainz release response exceeds the retained evidence limit")}
	}
	if err := checkLayoutCollections(body); err != nil {
		return r, ReleaseLayout{}, body, &releaseLayoutResponseError{err}
	}
	if json.Unmarshal(body, &r) != nil {
		return r, ReleaseLayout{}, body, &releaseLayoutResponseError{errors.New("MusicBrainz returned an unreadable release layout")}
	}
	layout, err := r.fullLayout(id)
	if err != nil {
		return r, layout, body, &releaseLayoutResponseError{err}
	}
	return r, layout, body, nil
}

// Check modeled fields and collection counts before full typed decoding.
// RawMessage keeps each collection as bounded response bytes. The fresh path
// requires the explicit numeric offset emitted by the pinned upstream serializer;
// cached title evidence keeps its existing decoding rules.
func checkLayoutCollections(body []byte) error {
	if err := rejectRepeatedLayoutFields(body, "id", "title", "artist-credit", "media"); err != nil {
		return err
	}
	var release struct{ Media json.RawMessage }
	if err := json.Unmarshal(body, &release); err != nil {
		return errors.New("MusicBrainz returned an unreadable release layout")
	}
	tracks := 0
	_, err := layoutArray(release.Media, maxLayoutMedia, "media", func(raw json.RawMessage) error {
		if err := rejectRepeatedLayoutFields(raw, "position", "track-count", "track-offset", "pregap", "data-tracks", "data-track-count", "data-track-offset", "tracks"); err != nil {
			return err
		}
		var medium struct {
			Tracks     json.RawMessage
			Offset     *int `json:"track-offset"`
			Pregap     json.RawMessage
			DataTracks json.RawMessage `json:"data-tracks"`
		}
		if err := json.Unmarshal(raw, &medium); err != nil {
			return errors.New("MusicBrainz returned an unreadable medium")
		}
		if medium.Offset == nil || *medium.Offset != 0 {
			return errors.New("fresh release layout requires an explicit numeric zero track-offset on every medium")
		}
		if len(medium.Pregap) != 0 && string(medium.Pregap) != "null" {
			return errors.New("release layout has an unsupported pregap")
		}
		if len(medium.DataTracks) != 0 && string(medium.DataTracks) != "null" {
			if _, err := layoutArray(medium.DataTracks, 0, "data tracks (unsupported)", nil); err != nil {
				return err
			}
		}
		n, err := layoutArray(medium.Tracks, maxLayoutTracks-tracks, "track positions", func(raw json.RawMessage) error {
			if err := rejectRepeatedLayoutFields(raw, "id", "title", "position", "length", "artist-credit", "recording"); err != nil {
				return err
			}
			var track struct{ Recording json.RawMessage }
			if err := json.Unmarshal(raw, &track); err != nil {
				return err
			}
			// Missing/null recordings still fail the existing typed validation.
			if len(track.Recording) == 0 || string(track.Recording) == "null" {
				return nil
			}
			return rejectRepeatedLayoutFields(track.Recording, "id", "title", "artist-credit")
		})
		tracks += n
		return err
	})
	return err
}

// Repeated modeled fields can hide unsupported values, merge incomplete objects,
// or retain oversized arrays. Refuse them before full typed decoding.
// EqualFold matches encoding/json's field lookup, including Unicode folds.
func rejectRepeatedLayoutFields(raw []byte, names ...string) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return errors.New("release layout must contain readable objects")
	}
	seen := make([]bool, len(names))
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return err
		}
		for i, name := range names {
			if strings.EqualFold(key.(string), name) {
				if seen[i] {
					return fmt.Errorf("release layout has a repeated %s field", name)
				}
				seen[i] = true
			}
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func layoutArray(raw json.RawMessage, limit int, name string, visit func(json.RawMessage) error) (int, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('[') {
		return 0, fmt.Errorf("release layout %s must be an array", name)
	}
	n := 0
	for d.More() {
		if n == limit {
			return n, fmt.Errorf("release layout exceeds the %s collection limit", name)
		}
		var item json.RawMessage
		if err := d.Decode(&item); err != nil {
			return n, err
		}
		n++
		if visit != nil {
			if err := visit(item); err != nil {
				return n, err
			}
		}
	}
	_, err = d.Token()
	return n, err
}

func layoutToken(b LayoutBinding) string {
	raw, _ := json.Marshal(b)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// layoutBinding runs under the store lock. Limits apply before job bodies are
// decoded. Only explicit membership and separately reviewed current identity
// can authorize the request; imported positions are labelled observations.
func (s *Store) layoutBinding(release, anchor int64, sources bool) (LayoutBinding, error) {
	b := LayoutBinding{Release: release, Anchor: anchor}
	var count, size, largest int
	err := s.db.QueryRow(`SELECT count(*), coalesce(sum(length(CAST(body AS BLOB))),0), coalesce(max(length(CAST(body AS BLOB))),0) FROM jobs WHERE json_extract(body,'$.Release.ID')=?`, release).Scan(&count, &size, &largest)
	if err != nil {
		return b, err
	}
	if count < 1 || count > maxLayoutMembers || size > 8<<20 || largest > maxLayoutMemberBytes {
		return b, errors.New("release layout requires 1 to 100 local members, at most 8388608 saved bytes in total and 524288 bytes per member")
	}
	rows, err := s.db.Query(`SELECT body FROM jobs WHERE json_extract(body,'$.Release.ID')=? ORDER BY id`, release)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	found := false
	knownReleases := map[string]int64{}
	for rows.Next() {
		var raw string
		var j Job
		if err = rows.Scan(&raw); err != nil {
			return b, err
		}
		if err = unmarshalJob([]byte(raw), &j); err != nil {
			return b, err
		}
		if j.State == "queued" || j.State == "active" || j.State == "replaced" || j.Pending != nil {
			return b, errors.New("release members must have no queued, active, replaced or pending work")
		}
		if sources {
			if err = s.checkTitleSource(j); err != nil {
				return b, fmt.Errorf("release member %d: %w", j.ID, err)
			}
		}
		identity, identityErr := j.relationshipDraftIdentity(j.Shown)
		if j.ID == anchor {
			if identityErr != nil {
				return b, identityErr
			}
			b.Identity, b.Duration, found = *identity, j.Duration, true
		} else if identityErr != nil {
			identity, identityErr = j.RelationshipIdentity()
		}
		// A peer can contradict this release without supplying capture authority.
		// Unknown and stale identities do not become required review inputs.
		if identityErr == nil {
			knownReleases[identity.Evidence.Release] = j.ID
		}
		if j.Approved != nil && j.SourceHash != "" && j.ApprovedSourceHash == j.SourceHash {
			for _, id := range j.Approved.VerifiedIDs("MusicBrainz release") {
				knownReleases[id] = j.ID
			}
		}
		disc, _, discOK := position(j.Proposed.Value("DISCNUMBER"))
		track, _, trackOK := position(j.Proposed.Value("TRACKNUMBER"))
		if !discOK || !trackOK {
			return b, errors.New("each local member needs valid imported disc and track positions for this comparison")
		}
		b.Members = append(b.Members, LayoutMember{j.ID, j.Revision, j.Source, j.SourceHash, disc, track})
	}
	if err = rows.Err(); err != nil {
		return b, err
	}
	if !found {
		return b, errors.New("the reviewed track is no longer a member of this release")
	}
	for id, member := range knownReleases {
		if id != b.Identity.Evidence.Release {
			return b, fmt.Errorf("release member %d has an applicable reviewed or verified release identity that conflicts with the requesting member; review membership first", member)
		}
	}
	return b, nil
}

func (s *Store) layoutRecord(release int64) (LayoutRecord, error) {
	var p LayoutRecord
	var raw sql.NullString
	err := s.db.QueryRow("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_layouts WHERE release=?", maxLayoutBytes, release).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if !raw.Valid {
		return p, errors.New("saved release layout exceeds the byte limit")
	}
	if err = reviewJSONBounds([]byte(raw.String)); err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(raw.String), &p)
	return p, err
}

// ReleaseLayoutPreview reads saved evidence only. It checks saved membership and
// revisions, but does not read source files or grant approval authority.
func (s *Store) ReleaseLayoutPreview(release, anchor int64) (ReleaseLayoutPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := ReleaseLayoutPage{Release: release, Anchor: anchor}
	var err error
	p.Record, err = s.layoutRecord(release)
	if err != nil {
		return p, err
	}
	p.Binding, err = s.layoutBinding(release, anchor, false)
	if err != nil {
		p.Problem = err.Error()
	} else {
		p.Token = layoutToken(p.Binding)
	}
	if p.Record.Preview != nil {
		if p.Record.Failure != "" {
			p.Stale = "The latest layout request failed or is incomplete. Earlier evidence is read-only; capture a new layout first."
		}
		saved := p.Record.Preview.Binding
		current, e := s.layoutBinding(release, saved.Anchor, false)
		if e != nil || !reflect.DeepEqual(saved, current) {
			p.Stale = "Saved layout is stale: membership, review, identity or source version changed. It cannot authorize acceptance."
		}
		capture := positionCaptureToken(p.Record)
		for i, position := range p.Record.Preview.Layout.Positions {
			row := PositionRelationshipPage{Position: position, Index: i, Record: p.Record.Positions[i]}
			if p.Stale == "" && p.Problem == "" && anchor == saved.Anchor {
				row.Token = positionRequestToken(capture, i, row.Record.Number)
			}
			p.Positions = append(p.Positions, row)
		}
	}
	return p, nil
}

// saveLayout and its generic History event commit together. Jobs and their
// revisions stay unchanged: this observation supplies no approval input.
func (s *Store) saveLayout(release, anchor int64, p LayoutRecord, message string) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(raw) > maxLayoutBytes {
		return errors.New("release layout record exceeds 1048576 encoded bytes; earlier preview was kept")
	}
	if err := reviewJSONBounds(raw); err != nil {
		return err
	}
	var body sql.NullString
	if err := s.db.QueryRow("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM jobs WHERE id=?", maxLayoutMemberBytes, anchor).Scan(&body); err != nil {
		return err
	}
	if !body.Valid {
		return errors.New("release layout audit member exceeds 524288 saved bytes; request-start record and earlier preview are unchanged")
	}
	var j Job
	if err := unmarshalJob([]byte(body.String), &j); err != nil {
		return err
	}
	j.decision = fmt.Sprintf("Release %d layout request %d: %s No approval, metadata, files or queue changed.", release, p.Number, message)
	return s.update(func(tx *sql.Tx) error {
		var auditBytes int
		err := tx.QueryRow(`SELECT length(CAST(state AS BLOB))+length(CAST(message AS BLOB))+length(CAST(source AS BLOB))+length(CAST(outputs AS BLOB)) FROM history WHERE job=? ORDER BY id DESC LIMIT 1`, anchor).Scan(&auditBytes)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if auditBytes > maxLayoutMemberBytes {
			return errors.New("release layout audit history exceeds 524288 saved bytes; earlier record was kept")
		}
		if _, err := tx.Exec("INSERT INTO release_layouts(release,body) VALUES(?,?) ON CONFLICT(release) DO UPDATE SET body=excluded.body", release, string(raw)); err != nil {
			return err
		}
		return record(tx, &j)
	})
}

func (s *Store) checkLayoutRequest(b LayoutBinding, number int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkLayout(b, number)
}
func (s *Store) checkLayout(b LayoutBinding, number int) error {
	p, err := s.layoutRecord(b.Release)
	if err != nil {
		return err
	}
	if p.Number != number {
		return errors.New("a newer release layout request replaced this request")
	}
	current, err := s.layoutBinding(b.Release, b.Anchor, true)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(b, current) {
		return errors.New("release membership, review, identity or source changed; request a new layout")
	}
	return nil
}

// CaptureReleaseLayout explicitly requests one fresh release lookup (with the
// client's existing bounded transient retry). Old evidence survives failures.
func (s *Store) CaptureReleaseLayout(ctx context.Context, release, anchor int64, number int, token string, consent bool) error {
	if !consent {
		return errors.New("separate release layout consent is required")
	}
	if release < 1 || anchor < 1 || number < 0 || len(token) != 64 {
		return errors.New("invalid release layout request")
	}
	s.mu.Lock()
	b, err := s.layoutBinding(release, anchor, true)
	var p LayoutRecord
	if err == nil {
		p, err = s.layoutRecord(release)
	}
	if err == nil && (p.Number != number || token != layoutToken(b)) {
		err = errors.New("release layout form is stale; reload and review the exact members and identity")
	}
	if err == nil {
		p.Number++
		p.AttemptedAt, p.Failure = time.Now().UTC(), "Layout request is incomplete. Earlier preview is kept; request again if interrupted."
		err = s.saveLayout(release, anchor, p, "started; earlier preview retained.")
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	number = p.Number
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error { return s.checkLayoutRequest(b, number) })
	done, err := s.metadataJob(ctx)
	var layout ReleaseLayout
	if err == nil {
		defer done()
		var r mbRelease
		r, layout, err = s.MusicBrainz.releaseLayout(ctx, b.Identity.Evidence.Release)
		if err == nil {
			fresh := evidence(r, b.Identity.Evidence.Identifiers)
			old := b.Identity.Evidence
			positions := func(key string) string {
				if key == "DISCNUMBER" {
					return fmt.Sprintf("%d/%d", old.Disc, old.Media)
				}
				return fmt.Sprintf("%d/%d", old.Track, old.Tracks)
			}
			if fresh.ReleaseID != old.Release || !fresh.Listed || fresh.RecordingID != old.Recording || fresh.Disc != old.Disc || fresh.Track != old.Track || fresh.Media != old.Media || fresh.Tracks != old.Tracks || conflicts(fresh.Checks(positions, b.Duration)) != 0 || fresh.Millis <= 0 {
				err = errors.New("fresh release layout differs from the separately reviewed identity or totals")
			}
		}
		if err == nil {
			for _, m := range b.Members {
				i := slices.IndexFunc(layout.Positions, func(p LayoutPosition) bool { return p.Disc == m.Disc && p.Track == m.Track })
				if i < 0 || layout.Positions[i].Local != 0 {
					err = errors.New("local imported positions are absent from the catalogue or duplicated; review membership first")
					break
				}
				layout.Positions[i].Local = m.ID
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, readErr := s.layoutRecord(release)
	if readErr != nil {
		return readErr
	}
	if current.Number != number {
		return errors.New("newer layout request exists; late result was discarded")
	}
	if checkErr := s.checkLayout(b, number); checkErr != nil {
		err = checkErr
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		current.Preview = &LayoutCapture{Binding: b, Layout: layout, At: time.Now().UTC()}
		current.Positions = nil
		current.Failure = ""
		if saveErr := s.saveLayout(release, anchor, current, "saved UNAPPROVED layout evidence only."); saveErr == nil {
			return nil
		} else {
			err = saveErr
		}
	}
	// The request-start record keeps the earlier preview if encoding or the successful-save
	// transaction failed. Never store an unsupported or stale result.
	p.Failure = err.Error()
	if len(p.Failure) > 2000 {
		p.Failure = "Release layout request failed; earlier preview was kept."
	}
	if saveErr := s.saveLayout(release, anchor, p, "failed; earlier preview retained."); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}
