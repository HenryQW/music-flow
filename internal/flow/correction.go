package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Correctable lists the release-shared fields that a release-wide correction
// can change. Positions, totals, identifiers, dates, artwork and lyrics belong
// to accepted identity or need exact-edition evidence, so they are excluded.
var Correctable = []string{"ALBUM", "ALBUMARTIST"}

// CorrectionPreview is one proposed release-wide correction of an explicitly
// associated release: the proposed values and the revision of every member
// when it was previewed. It changes no job or file; approval applies exactly
// these values and only while every member is at its previewed revision.
// Numbers are never reused, so an approved or replaced preview cannot be
// approved again.
type CorrectionPreview struct {
	Number, Release int64 `json:"-"`
	Tags            map[string][]string
	Mode            string `json:",omitempty"`
	Seen            map[int64]int
	Lifetimes       map[int64]int64 `json:",omitempty"`
	At              time.Time
	Pending         bool                 `json:",omitempty"`
	Interrupted     bool                 `json:",omitempty"`
	Conversion      *ChineseAlbumPreview `json:",omitempty"`
}

// Correction is the original-credit evidence of the latest release-wide
// correction applied to a track. A same-identity link or source upgrade keeps
// it with the approved values; approval of a different identity removes it.
type Correction struct {
	Release int64
	Fields  []string
	Note    string
	At      time.Time
}

// CorrectionRow is one member as a correction would affect it. Problem says
// why the member blocks the correction.
type CorrectionRow struct {
	Job                    Job
	Current, Sources       map[string]string
	Changed, Replaces      []string
	Effect, Problem        string
	Approved, CorrectsTags bool
}

// CorrectionPage is a release with its latest preview, each member's effect
// and why the preview cannot be approved, if it cannot.
type CorrectionPage struct {
	Release         int64
	Current         map[string][]string
	Preview         *CorrectionPreview
	Rows            []CorrectionRow
	Blocked         error
	AlbumArtistForm string
}

// shared is the approved value of each correctable field, which the release
// invariant keeps equal across approved members; nil without an approved
// member.
func shared(tracks []Job) map[string][]string {
	for _, j := range tracks {
		if j.Approved != nil {
			out := map[string][]string{}
			for _, k := range Correctable {
				out[k] = j.Approved.Tags[k]
			}
			return out
		}
	}
	return nil
}

// correctionRows describes the effect of tags on each member, reading sources
// and owned outputs without changing them. The store lock must be held.
func (s *Store) correctionRows(tracks []Job, tags map[string][]string, allSources bool) []CorrectionRow {
	return s.correctionRowsContext(context.Background(), tracks, tags, allSources)
}

func (s *Store) correctionRowsContext(ctx context.Context, tracks []Job, tags map[string][]string, allSources bool) []CorrectionRow {
	fields := Correctable
	if _, date := tags["DATE"]; date {
		fields = []string{"DATE"}
	}
	var rows []CorrectionRow
	for _, j := range tracks {
		if ctx.Err() != nil {
			return rows
		}
		m := j.Proposed
		if j.Approved != nil {
			m = *j.Approved
		}
		r := CorrectionRow{Job: j, Current: map[string]string{}, Sources: map[string]string{}, Approved: j.Approved != nil}
		for _, k := range fields {
			r.Current[k] = m.Value(k)
			r.Sources[k] = "imported, not approved"
			if j.Approved != nil {
				r.Sources[k] = cmp.Or(j.FieldSources[k], "unknown")
			}
			if !reflect.DeepEqual(m.Tags[k], tags[k]) {
				r.Changed = append(r.Changed, k)
				if r.Approved && j.FieldSources[k] == "manual" {
					r.Replaces = append(r.Replaces, k)
				}
			}
		}
		r.CorrectsTags = r.Approved && r.Changed != nil
		switch {
		case !r.Approved && j.State == "skipped":
			r.Effect = "Not approved and skipped: nothing changes now. If you return it to review, its first approval must agree with the corrected release."
		case !r.Approved:
			r.Effect = "Not approved: nothing changes now. Its first approval must agree with the corrected release."
		case j.State == "active" || j.State == "queued":
			r.Problem = "queued or processing work must finish first"
		case j.Pending != nil:
			r.Problem = "a pending publication journal must recover first"
		case j.State == "held":
			r.Problem = "the track is held; resolve the hold first"
		case j.State == "review" || j.ApprovedSourceHash != j.SourceHash:
			r.Problem = "its current source version awaits review; approve or skip it first"
		}
		if j.Classical != nil && slices.Contains(fields, "ALBUMARTIST") && !slices.Equal(m.Tags["ALBUMARTIST"], tags["ALBUMARTIST"]) {
			r.Problem = "album artists are protected by accepted classical mapping"
		}
		if (r.Approved || allSources) && r.Problem == "" {
			if h, e := rootHashContext(ctx, s.input, j.Source); e != nil || h != j.SourceHash {
				r.Problem = "its source changed or is missing since the scan; scan and review it first"
			} else if r.Approved {
				if e = checkOwnedContext(ctx, s.output, j.Owned); e != nil {
					r.Problem = e.Error()
				}
			}
		}
		if r.Approved && r.Problem == "" {
			switch {
			case r.Changed == nil:
				r.Effect = "Unchanged."
			case j.State == "published":
				r.Effect = "Saved approval changes and the track is queued for a new validated copy. The published copy keeps the old values until its replacement is validated."
			case j.State == "skipped":
				r.Effect = "Saved approval changes; the track stays skipped. Any published copy keeps the old values until you return it to review and approve it."
			case j.State == "failed":
				r.Effect = "Saved approval changes; the track stays failed. Any published copy keeps the old values until Check and retry publishes a validated replacement."
			default:
				r.Problem = "its state does not allow a correction"
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// checkCorrection validates proposed values: both fields, required, within
// the tag limits.
func checkCorrection(tags map[string][]string) error {
	if len(tags) != len(Correctable) {
		return errors.New("propose both the album and the album artists")
	}
	for _, k := range Correctable {
		if strings.TrimSpace(strings.Join(tags[k], "")) == "" {
			return fmt.Errorf("%s is required", k)
		}
	}
	return validateTags(tags)
}

// latestPreview returns the current preview of a release, or nil.
func latestPreview(q interface {
	QueryRow(string, ...any) *sql.Row
}, release int64) (*CorrectionPreview, error) {
	p, _, err := latestPreviewWithBody(q, release)
	return p, err
}

func latestPreviewWithBody(q interface {
	QueryRow(string, ...any) *sql.Row
}, release int64) (*CorrectionPreview, string, error) {
	var p CorrectionPreview
	var body string
	e := q.QueryRow("SELECT id, body FROM release_previews WHERE release=? ORDER BY id DESC LIMIT 1", release).Scan(&p.Number, &body)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, "", nil
	}
	if e != nil {
		return nil, "", e
	}
	if e = json.Unmarshal([]byte(body), &p); e != nil {
		return nil, "", e
	}
	p.Release = release
	return &p, body, nil
}

// previewMembers obtains membership, body snapshots and lifetime IDs under one
// writer lock. A deleted and recreated row receives a different lifetime.
func previewMembers(tx *sql.Tx, release int64) ([]Job, map[int64]reviewJobBody, map[int64]int64, error) {
	if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
		return nil, nil, nil, err
	}
	jobs, bodies, err := listWithGroupBodiesQuery(tx, release, "", false)
	if err != nil {
		return nil, nil, nil, err
	}
	// Preserve the source-path order used by release previews and shared values.
	jobs = members(jobs, release)
	lifetimes := make(map[int64]int64, len(jobs))
	for _, j := range jobs {
		lifetime, err := jobLifetime(tx, j.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		lifetimes[j.ID] = lifetime
	}
	return jobs, bodies, lifetimes, nil
}

func checkPreviewLifetimes(tx *sql.Tx, p *CorrectionPreview, bodies map[int64]reviewJobBody) error {
	if p == nil || len(p.Lifetimes) != len(bodies) || len(p.Seen) != len(bodies) {
		return errors.New("this correction preview has no current job lifetimes; preview again")
	}
	for id := range bodies {
		var lifetime int64
		if err := tx.QueryRow("SELECT id FROM job_lifetimes WHERE job=?", id).Scan(&lifetime); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("a job was replaced after this preview; preview again")
			}
			return err
		}
		if lifetime <= 0 || p.Lifetimes[id] != lifetime {
			return errors.New("a job was replaced after this preview; preview again")
		}
	}
	return nil
}

func checkCorrectionSnapshot(tx *sql.Tx, bodies map[int64]reviewJobBody, release, number int64, previewBody string) error {
	if err := checkJobBodies(tx, bodies, release, ""); err != nil {
		return err
	}
	current, body, err := latestPreviewWithBody(tx, release)
	if err != nil {
		return err
	}
	if current == nil || current.Number != number || body != previewBody {
		return errors.New("this correction preview changed; preview the correction again")
	}
	return checkPreviewLifetimes(tx, current, bodies)
}

// ErrReleaseNoMembers distinguishes an absent release from an unreadable one.
var ErrReleaseNoMembers = errors.New("this release has no members")

// correctionPage builds the page of a release. The store lock must be held.
func (s *Store) correctionPage(jobs []Job, release int64) (CorrectionPage, error) {
	return s.correctionPageSnapshot(jobs, release, nil)
}

func (s *Store) correctionPageSnapshot(jobs []Job, release int64, bodies map[int64]reviewJobBody) (CorrectionPage, error) {
	c := CorrectionPage{Release: release}
	tracks := members(jobs, release)
	if tracks == nil {
		return c, ErrReleaseNoMembers
	}
	c.Current = shared(tracks)
	c.AlbumArtistForm = albumArtistFormSnapshot(tracks)
	var e error
	if c.Preview, e = latestPreview(s.db, release); e != nil || c.Preview == nil {
		return c, e
	}
	if c.Preview.Mode == "date" {
		return s.dateCorrectionPage(c, tracks, bodies)
	}
	if c.Preview.Mode != "" {
		c.Blocked = errors.New("unsupported correction preview mode; preview again")
		return c, nil
	}
	if c.Preview.Interrupted {
		c.Blocked = errors.New("release conversion was interrupted; preview it again")
		return c, nil
	}
	if c.Preview.Pending {
		c.Blocked = errors.New("release conversion is in progress; reload after it finishes")
		return c, nil
	}
	if p := c.Preview.Conversion; p != nil && p.Field != "ALBUM" && p.Field != "ALBUMARTIST" {
		c.Blocked = errors.New("this conversion preview uses an earlier or unsupported format; preview it again")
		return c, nil
	}
	if err := checkCorrection(c.Preview.Tags); err != nil {
		c.Blocked = errors.New("invalid correction preview; preview again")
		return c, nil
	}
	c.Rows = s.correctionRows(tracks, c.Preview.Tags, c.Preview.Conversion != nil)
	stale := len(c.Preview.Seen) != len(tracks)
	for _, j := range tracks {
		if rev, ok := c.Preview.Seen[j.ID]; !ok || rev != j.Revision {
			stale = true
		}
	}
	changes := false
	for _, r := range c.Rows {
		changes = changes || r.CorrectsTags
		if r.Problem != "" && c.Blocked == nil {
			c.Blocked = fmt.Errorf("%s: %s", r.Job.Source, r.Problem)
		}
	}
	switch {
	case stale:
		c.Blocked = errors.New("a member joined, left or changed after this preview; preview the correction again")
	case c.Current == nil:
		c.Blocked = errors.New("the release has no approved member to correct")
	case !changes:
		c.Blocked = errors.New("the proposed values equal the approved values")
	}
	return c, nil
}

// Correction returns the correction page of a release.
func (s *Store) Correction(release int64) (CorrectionPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, e := s.list()
	if e != nil {
		return CorrectionPage{}, e
	}
	return s.correctionPage(jobs, release)
}

// PreviewCorrection saves proposed album and album-artist values for every
// member of a release as its current preview, with the revision of each
// member. It changes no job, approval or file and asks no provider.
func (s *Store) PreviewCorrection(release int64, tags map[string][]string) error {
	if e := checkCorrection(tags); e != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		p, err := latestPreview(s.db, release)
		if err != nil {
			return errors.Join(e, err)
		}
		if p != nil && (p.Conversion != nil || p.Pending || p.Interrupted) {
			_, err = s.db.Exec("DELETE FROM release_previews WHERE release=? AND id=?", release, p.Number)
			return errors.Join(e, err)
		}
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	tracks, _, lifetimes, e := previewMembers(tx, release)
	if e != nil {
		return e
	}
	if len(tracks) == 0 {
		return errors.New("this release has no members")
	}
	if shared(tracks) == nil {
		return errors.New("the release has no approved member to correct")
	}
	p := CorrectionPreview{Tags: tags, Seen: map[int64]int{}, Lifetimes: lifetimes, At: time.Now().UTC()}
	for _, j := range tracks {
		p.Seen[j.ID] = j.Revision
	}
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM release_previews WHERE release=?", release); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO release_previews(release, body) VALUES(?, ?)", release, string(b)); e != nil {
		return e
	}
	return tx.Commit()
}

// SupersedeCorrectionPreview retires only the current preview of this release.
// It also prevents an in-flight reservation from completing after a rejected form.
func (s *Store) SupersedeCorrectionPreview(release int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := latestPreview(s.db, release)
	if err != nil || p == nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM release_previews WHERE release=? AND id=?", release, p.Number)
	return err
}

// ApplyCorrection approves the current preview of a release with written
// original-credit evidence. number and tags must be exactly the preview's, and
// every member must be at its previewed revision. Every approved member
// receives the changed values as manual corrections in one transaction;
// published members are queued for normal validated publication, skipped and
// failed members keep their state, and unapproved members do not change.
// Changed or missing owned output holds a published member and refuses the
// whole correction; a skipped or failed member keeps its state.
func (s *Store) ApplyCorrection(release, number int64, tags map[string][]string, note string) error {
	return s.applyCorrection(release, number, tags, note, "")
}

func (s *Store) applyCorrection(release, number int64, tags map[string][]string, note string, conversionField string) error {
	conversion := conversionField != ""
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("record the original-credit evidence for the corrected values (up to 2000 characters)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, bodies, e := s.listWithBodies(release, "")
	if e != nil {
		return e
	}
	observedPreview, previewBody, e := latestPreviewWithBody(s.db, release)
	if e != nil {
		return e
	}
	c, e := s.correctionPage(jobs, release)
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(observedPreview, c.Preview) {
		return errors.New("this correction preview changed; preview the correction again")
	}
	if c.Preview == nil || c.Preview.Number != number {
		return errors.New("this correction preview is no longer current; preview the correction again")
	}
	if c.Preview.Mode != "" || c.Preview.Pending || (c.Preview.Conversion != nil) != conversion {
		return errors.New("this preview requires its own conversion approval")
	}
	if conversion {
		tags = c.Preview.Tags
		p := c.Preview.Conversion
		if err := validateChineseAlbumSnapshot(p); err != nil {
			return fmt.Errorf("invalid album conversion preview: %w", err)
		}
		if err := validateCurrentChineseAlbumConverter(p); err != nil {
			return fmt.Errorf("invalid album conversion preview: %w", err)
		}
		if conversionField == "ALBUMARTIST" {
			if err := rejectAlbumArtistAliases(members(jobs, release)); err != nil {
				return err
			}
		}
		body, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if len(body) > MaxInitialRecordBytes {
			return errors.New("album conversion snapshot exceeds its size limit")
		}
		original := map[string][]string{"ALBUM": p.OriginalAlbum, "ALBUMARTIST": p.AlbumArtists}
		expected := map[string][]string{"ALBUM": slices.Clone(original["ALBUM"]), "ALBUMARTIST": slices.Clone(original["ALBUMARTIST"])}
		expected[p.Field][p.Index] = p.Converted
		if p.Field != conversionField || p.Release != release || !reflect.DeepEqual(p.Members, c.Preview.Seen) || !reflect.DeepEqual(c.Current, original) || !reflect.DeepEqual(tags, expected) {
			return errors.New("the release conversion preview is no longer current or belongs to another field")
		}
	}
	if !reflect.DeepEqual(c.Preview.Tags, tags) {
		return errors.New("the submitted values differ from the preview; preview the correction again")
	}
	if c.Blocked != nil {
		var held []*Job
		for i := range c.Rows {
			j := &c.Rows[i].Job
			if j.State != "published" || j.Pending != nil {
				continue
			}
			if e := checkOwned(s.output, j.Owned); e != nil {
				j.State, j.Message = "held", e.Error()
				held = append(held, j)
			}
		}
		if held != nil && !conversion {
			if e = s.update(func(tx *sql.Tx) error { return checkCorrectionSnapshot(tx, bodies, release, number, previewBody) }, held...); e != nil {
				return e
			}
		}
		return c.Blocked
	}
	var changed []string
	for _, k := range Correctable {
		if !reflect.DeepEqual(c.Current[k], tags[k]) {
			changed = append(changed, k)
		}
	}
	approved := 0
	for _, r := range c.Rows {
		if r.Approved {
			approved++
		}
	}
	at := time.Now().UTC()
	var updated []*Job
	var after []Job
	prior := map[int64]*Correction{}
	for i := range c.Rows {
		j := &c.Rows[i].Job
		if j.Approved != nil {
			if conversion && (!slices.Equal(j.Approved.Tags["ALBUM"], c.Preview.Conversion.OriginalAlbum) || !slices.Equal(j.Approved.Tags["ALBUMARTIST"], c.Preview.Conversion.AlbumArtists)) {
				return errors.New("an approved member has different release values; preview again")
			}
			if conversion {
				if len(j.ChineseAlbumHistory) >= maxChineseTitleHistory {
					return errors.New("album conversion history is full")
				}
				decision := ChineseAlbumDecision{Snapshot: number, Member: j.ID, Source: j.Source, SourceHash: j.SourceHash, Revision: j.Revision, PriorCorrection: j.Correction, PriorFieldSource: j.FieldSources[conversionField], OriginalCreditEvidence: note, AcceptedAt: at}
				if e = validateChineseAlbumDecision(c.Preview.Conversion, decision); e != nil {
					return fmt.Errorf("invalid album conversion history: %w", e)
				}
				j.ChineseAlbumHistory = append(slices.Clone(j.ChineseAlbumHistory), decision)
			}
			m := *j.Approved
			m.Tags = maps.Clone(m.Tags)
			j.FieldSources = maps.Clone(j.FieldSources)
			if j.FieldSources == nil {
				j.FieldSources = map[string]string{}
			}
			for _, k := range changed {
				m.Tags[k] = slices.Clone(tags[k])
				if !conversion {
					j.repinManualField(m, k)
				}
				j.FieldSources[k] = "manual"
			}
			if e = m.Validate(); e != nil {
				return e
			}
			j.Approved, j.Warning, j.Retry = &m, m.Warnings(), nil
			prior[j.ID] = j.Correction
			j.Correction = &Correction{Release: release, Fields: changed, Note: note, At: at}
			text := fmt.Sprintf("Release-wide correction of release %d approved: %s saved as manual corrections for %d approved member(s).", release, strings.Join(changed, ", "), approved)
			switch j.State {
			case "published":
				j.queue()
				j.Message = text + " Identity, positions, identifiers and other metadata are unchanged. The published copy stays until the replacement is validated. Waiting for the worker."
			case "skipped":
				j.Message = text + " The track stays skipped; any published copy keeps the old values until you return it to review and approve it."
			default:
				j.Message = text + " The track stays " + j.State + "; any published copy keeps the old values until Check and retry publishes a validated replacement."
			}
			if conversion {
				if e = checkRecordingObservationSize(*j); e != nil {
					return fmt.Errorf("album conversion was not saved: %w", e)
				}
			}
			updated = append(updated, j)
		}
		after = append(after, *j)
	}
	if e = releaseConflict(after); e != nil {
		return e
	}
	return s.update(func(tx *sql.Tx) error {
		if err := checkCorrectionSnapshot(tx, bodies, release, number, previewBody); err != nil {
			return err
		}
		// Keep every note in the ledger; the job body keeps only the latest.
		for _, j := range updated {
			if err := recordCorrectionNotes(tx, *j, prior[j.ID], number, at); err != nil {
				return err
			}
		}
		if conversion {
			body, err := json.Marshal(c.Preview.Conversion)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT INTO chinese_album_snapshots(id, body) VALUES(?, ?)", number, string(body)); err != nil {
				return err
			}
		}
		_, e := tx.Exec("DELETE FROM release_previews WHERE release=? AND id=?", release, number)
		return e
	}, updated...)
}
