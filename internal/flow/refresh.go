package flow

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Refresh is one explicit metadata-refresh preview of a published track.
// Named provider actions and reviewed title-priority resolution stay separate.
// Applying values needs another approval; failed or conflicting previews
// offer no values.
type Refresh struct {
	Number int
	// Revision binds completed previews to the decision that produced them.
	Revision          int                   `json:",omitempty"`
	Relationships     *RelationshipEvidence `json:",omitempty"`
	Resolution        *TitleResolution      `json:",omitempty"`
	Artist            *ArtistRefreshPreview `json:",omitempty"`
	SourceHash        string
	At                time.Time
	Fetched           *Selection `json:",omitempty"`
	Title             *Evidence  `json:",omitempty"`
	Provider          string     `json:",omitempty"`
	Failure, Conflict string     `json:",omitempty"`
}

// From names the preview provider. Earlier previews were iTunes-only.
func (r Refresh) From() string {
	if r.Provider == "" {
		return "iTunes"
	}
	return r.Provider
}

// RefreshField is one full field of a refresh preview. Named actions offer
// titles, track artists, direct roles or a direct work title independently.
// Reason says why a field is kept.
type RefreshField struct {
	Key, Saved, Fetched, Reason string
	Offered                     bool
}

// Only the track's own title and artists can be refreshed. Release-shared
// fields, dates, artwork and lyrics need release-wide and exact-edition
// evidence that is not implemented; positions belong to accepted identity.
var refreshable = []string{"TITLE", "ARTIST"}

// CanRefresh explains why a track cannot preview or apply a metadata refresh,
// or returns nil. Only a published track whose approval of its current source
// chose an iTunes candidate can refresh, and only from that candidate.
func (j Job) CanRefresh() error {
	if err := j.canRefreshPublished(); err != nil {
		return err
	}
	if j.ITunesRefreshSelection() == nil {
		return errors.New("the approval of this source chose no iTunes candidate, so there is no saved catalogue identity to refresh; a refresh never searches for a new one")
	}
	return nil
}

// ITunesRefreshSelection returns the saved candidate identity for this action.
func (j Job) ITunesRefreshSelection() *Selection {
	if j.ITunesTitle != nil && j.FieldSources["TITLE"] == "iTunes" && j.Approved != nil && j.ITunesTitle.Selection.Title == j.Approved.Value("TITLE") {
		return &j.ITunesTitle.Selection
	}
	if c := j.ITunesArtist; c != nil && j.FieldSources["ARTIST"] == "iTunes" && j.Approved != nil && c.Selection.Artist == j.Approved.Value("ARTIST") {
		return &c.Selection
	}
	if j.Selected != nil && j.Selected.SourceHash == j.SourceHash {
		return j.Selected
	}
	return nil
}

func (j Job) canRefreshPublished() error {
	switch {
	case j.State != "published" || j.Pending != nil:
		return errors.New("only published tracks without a pending publication can refresh metadata")
	case j.Approved == nil || j.ApprovedSourceHash != j.SourceHash:
		return errors.New("the current source has no saved approval; scan and review it first")
	}
	return nil
}

// CanTitleRefresh checks accepted provenance, not the current imported tags.
// A same-identity approval can retain evidence from an older source version.
func (j Job) CanTitleRefresh() error {
	if err := j.canRefreshPublished(); err != nil {
		return err
	}
	t := j.Title
	if t != nil && t.Origin == recordingDraftTitleOrigin {
		return errors.New("saved-inspection titles need the exact-source title-priority action, not the named identifier-check action")
	}
	if j.FieldSources["TITLE"] != "MusicBrainz" || t == nil || t.At.IsZero() || strings.TrimSpace(t.Note) == "" {
		return errors.New("the approval has no reviewed MusicBrainz title provenance; manual titles are never refreshed")
	}
	e := t.Evidence
	if e.At.IsZero() || e.SourceHash == "" || e.Failure != "" || e.Problem != "" ||
		!mbid.MatchString(e.Release) || !mbid.MatchString(e.ReleaseTrack) || !mbid.MatchString(e.Recording) ||
		j.Approved.Value("TITLE") != e.TrackTitle {
		return errors.New("the saved MusicBrainz title and provenance are inconsistent; review is required")
	}
	if problem := e.titleProblem(j.Approved.Value, j.Duration); problem != "" {
		return errors.New("the saved title evidence conflicts with the approval: " + problem)
	}
	return j.checkAcceptedTitleReference(t)
}

func (j Job) ITunesRefreshable() bool { return j.CanRefresh() == nil }
func (j Job) TitleRefreshable() bool  { return j.CanTitleRefresh() == nil }
func (j Job) Refreshable() bool {
	return j.PriorityArtistRefreshable() || j.PriorityTitleRefreshable() || j.ITunesRefreshable() || j.TitleRefreshable() || j.RelationshipRefreshable()
}

// RefreshFields compares the approved values with the current preview.
func (j Job) RefreshFields() []RefreshField {
	fields := j.refreshCandidates()
	for i, f := range fields {
		if j.FieldPolicies[f.Key].Locked {
			fields[i].Offered = false
			fields[i].Reason = "Locked for this song."
		}
	}
	return fields
}

func (j Job) refreshCandidates() []RefreshField {
	if j.Approved == nil || j.Refresh == nil || j.Refresh.Failure != "" || j.Refresh.Conflict != "" || j.Refresh.Revision != j.Revision {
		return nil
	}
	if j.Refresh.From() == titlePriorityRefresh {
		if j.priorityRefreshProblem() != "" {
			return nil
		}
		r := j.Refresh.Resolution
		f := RefreshField{Key: "TITLE", Saved: j.Approved.Value("TITLE"), Fetched: r.Value}
		f.Offered = r.Provider != "saved" && f.Saved != f.Fetched
		if !f.Offered {
			f.Reason = "Kept: no changed eligible title. Equal text does not change provenance."
		}
		return []RefreshField{f}
	}
	if j.Refresh.From() == "MusicBrainz relationships" {
		return j.relationshipFields()
	}
	if j.Refresh.From() == "MusicBrainz" {
		if j.Refresh.Title == nil || j.CanTitleRefresh() != nil {
			return nil
		}
		f := RefreshField{Key: "TITLE", Saved: j.Approved.Value("TITLE"), Fetched: j.Refresh.Title.TrackTitle}
		f.Offered = f.Saved != f.Fetched
		if !f.Offered {
			f.Reason = "Unchanged."
		}
		return []RefreshField{f}
	}
	if j.Refresh.From() != "iTunes" || j.Refresh.Fetched == nil {
		return nil
	}
	var out []RefreshField
	for _, k := range Core {
		f := RefreshField{Key: k, Saved: j.Approved.Value(k), Fetched: j.Refresh.Fetched.Value(k)}
		switch source := j.FieldSources[k]; {
		case j.Classical != nil && mappedKey(k):
			f.Reason = "Kept: immutable accepted classical mapping."
		case k == "TITLE" && (!text(f.Fetched) || f.Fetched != strings.TrimSpace(f.Fetched)):
			f.Reason = "Kept: the exact iTunes title is unavailable or invalid."
		case k == "ARTIST" && source == "iTunes":
			if problem := j.refreshITunesArtistProblem(); problem != "" {
				f.Reason = "Kept: " + problem
			} else if f.Fetched != f.Saved || j.ITunesArtist == nil {
				f.Offered = true
				f.Reason = "Separate original track-artist evidence and confirmation required, including for unchanged historic text."
			} else {
				f.Reason = "Unchanged reviewed artist."
			}
		case f.Fetched == f.Saved:
			f.Reason = "Unchanged."
		case k == "DISCNUMBER" || k == "TRACKNUMBER":
			f.Reason = "Kept: positions and totals come from the accepted identity, never from a refresh."
		case !slices.Contains(refreshable, k):
			f.Reason = "Kept: a release-shared field. Release-wide and exact-edition evidence is not implemented."
		case source == "MusicBrainz":
			f.Reason = "Kept: the reviewed MusicBrainz title. Use the separate MusicBrainz title refresh."
		case source == "manual":
			f.Reason = "Kept: your manual correction."
		case source == "imported":
			f.Reason = "Kept: the imported value, not chosen from iTunes."
		case source != "iTunes":
			f.Reason = "Kept: the source of the saved value is unknown."
		case k == "TITLE" && j.ITunesTitle != nil && j.refreshITunesTitleProblem() != "":
			f.Reason = "Kept: " + j.refreshITunesTitleProblem()
		default:
			f.Offered = true
		}
		out = append(out, f)
	}
	return out
}

// RefreshStatus counts the offered values of the current preview.
func (j Job) RefreshStatus() string {
	if j.Refresh != nil && j.Refresh.Revision != j.Revision {
		return "preview no longer current; request a new preview"
	}
	n := 0
	for _, f := range j.RefreshFields() {
		if f.Offered {
			n++
		}
	}
	switch n {
	case 0:
		return "no value offered"
	case 1:
		return "1 value offered"
	}
	return fmt.Sprintf("%d values offered", n)
}

// checkRefresh rechecks a track for a refresh step with the store lock held.
// Changed owned output holds the track, as a rebuild does.
func (s *Store) checkRefresh(j *Job, rev int, provider string) error {
	if j.Revision != rev {
		return errors.New("track changed; reload before refreshing its metadata")
	}
	var err error
	switch provider {
	case titlePriorityRefresh:
		err = j.CanPriorityTitleRefresh()
	case "iTunes":
		err = j.CanRefresh()
	case "MusicBrainz":
		err = j.CanTitleRefresh()
	case "MusicBrainz relationships":
		err = j.CanRelationshipRefresh()
	default:
		err = errors.New("choose a named iTunes or MusicBrainz refresh action")
	}
	if err != nil {
		return err
	}
	if err = s.checkPublished(j); err != nil {
		if j.Refresh != nil {
			j.Refresh.Failure = "Source or output checks failed; preview again before applying values."
			if saveErr := s.save(j); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	return nil
}

// recheckRefresh repeats the locked checks after a wait or a provider response,
// before another request can use the saved snapshot.
func (s *Store) recheckRefresh(id int64, rev int, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRefresh(&j, rev, provider); err != nil {
		return err
	}
	if provider == titlePriorityRefresh {
		if err := s.checkRefreshOrder(j); err != nil {
			return err
		}
		return j.checkPriorityTitleAuthority()
	}
	return nil
}

// checkPublished holds a published track whose owned output changed, as a
// rebuild does, and refuses a changed source.
func (s *Store) checkPublished(j *Job) error {
	if e := checkOwned(s.output, j.Owned); e != nil {
		j.State, j.Message = "held", e.Error()
		if saveErr := s.save(j); saveErr != nil {
			return saveErr
		}
		return e
	}
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it before continuing")
	}
	return nil
}

// beginRefresh retires the previous actionable preview before waiting or asking
// a provider. A later failure or concurrent decision cannot revive that preview.
func (s *Store) beginRefresh(id int64, rev int, provider string) (Job, error) {
	return s.beginRefreshOrder(id, rev, provider, "")
}

func (s *Store) beginRefreshOrder(id int64, rev int, provider, order string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, err
	}
	if provider == titlePriorityRefresh && order != strings.Join(s.settings.Priority, "|") {
		return j, errors.New("source order changed; reload before requesting a title refresh")
	}
	if err = s.checkRefresh(&j, rev, provider); err != nil {
		return j, err
	}
	n := 1
	if j.Refresh != nil {
		n = j.Refresh.Number + 1
	}
	j.Refresh = &Refresh{Number: n, Revision: j.Revision + 1, SourceHash: j.SourceHash, At: time.Now().UTC(), Provider: provider,
		Failure: provider + " refresh has no completed result. Preview again if the request stops."}
	if provider == titlePriorityRefresh {
		j.Refresh.Resolution = j.titleRefreshSources(s.settings.Priority)
	}
	j.Message = fmt.Sprintf("Metadata refresh %d requested from %s. Earlier preview values are no longer offered; the approval and files are unchanged.", n, provider)
	if (provider == "MusicBrainz relationships" || provider == titlePriorityRefresh) && j.AcceptedRecordingIdentity != nil {
		if err = checkRecordingObservationSize(j); err != nil {
			return j, err
		}
	}
	err = s.save(&j)
	return j, err
}

// PreviewRefresh asks iTunes afresh, without the store lock, for the saved
// selection's storefront, release and track, and saves the answer as the
// preview. It never searches or selects another identity and changes no
// approved value. A provider failure or a changed position is saved instead
// of values; the answer is discarded if the track changed meanwhile.
func (s *Store) PreviewRefresh(ctx context.Context, id int64, rev int) error {
	j, e := s.beginRefresh(id, rev, "iTunes")
	if e != nil {
		return e
	}
	saved := *j.ITunesRefreshSelection()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, e := s.metadataJob(ctx)
	if e != nil {
		return e
	}
	defer done()
	if e = s.recheckRefresh(id, j.Revision, "iTunes"); e != nil {
		return e
	}
	release, err := s.Catalogue.Album(ctx, saved.Store, saved.CollectionID, true)
	var fetched Selection
	if err == nil {
		fetched, err = confirm(saved.Candidate, release)
	}
	if err != nil {
		if e = s.Catalogue.ForgetAlbum(saved.Store, saved.CollectionID); e != nil {
			return e
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.get(id)
	if e != nil {
		return e
	}
	if current.Revision != j.Revision {
		return errors.New("the track changed during the refresh, so its result was discarded; reload and try again")
	}
	j = current
	n := j.Refresh.Number
	how := fmt.Sprintf("Metadata refresh %d of iTunes track %d in release %d (%s storefront)", n, saved.TrackID, saved.CollectionID, saved.Store)
	r := &Refresh{Number: n, Revision: j.Revision, SourceHash: j.SourceHash, At: time.Now().UTC(), Provider: "iTunes"}
	// A source or output can change without a database revision.
	j.Refresh = r
	if e = s.checkPublished(&j); e != nil {
		r.Failure = "Files changed during the refresh; its result was discarded."
		j.Message = r.Failure + " " + e.Error()
		if saveErr := s.save(&j); saveErr != nil {
			return saveErr
		}
		return e
	}
	var provider *ProviderError
	switch {
	case errors.As(err, &provider):
		r.Failure = how + " failed: " + provider.Message
		j.Message = r.Failure + " Nothing is offered; the saved metadata and the published copy are unchanged."
	case err != nil:
		r.Failure = how + " failed; no values are offered. Preview again."
		j.Message = r.Failure
		if e = s.save(&j); e != nil {
			return e
		}
		return err
	case fetched.Disc != saved.Disc || fetched.Discs != saved.Discs || fetched.Track != saved.Track || fetched.Tracks != saved.Tracks:
		r.Conflict = how + ": iTunes now lists this track at another disc or track position or total. A refresh never changes the accepted identity or positions, so nothing is offered; the saved metadata and the published copy are unchanged."
		j.Message = r.Conflict
	// Lengths above the lookup's 10-second warning are contradictory evidence;
	// an unknown length on either side is not.
	case saved.Millis > 0 && fetched.Millis > 0 && max(saved.Millis-fetched.Millis, fetched.Millis-saved.Millis) > 10000:
		r.Conflict = fmt.Sprintf("%s: iTunes now gives this track a length of %s instead of %s. That contradicts the accepted identity, so nothing is offered; the saved metadata and the published copy are unchanged.", how, clock(fetched.Millis/1000), clock(saved.Millis/1000))
		j.Message = r.Conflict
	default:
		fetched.SourceHash, fetched.At = j.SourceHash, r.At
		r.Fetched = &fetched
		j.Refresh = r
		j.Message = fmt.Sprintf("%s: %s. Nothing changes before your explicit approval; the published copy is unchanged.", how, j.RefreshStatus())
	}
	j.Refresh = r
	r.Revision = j.Revision + 1
	return s.save(&j)
}

// ApplyRefresh saves the chosen offered values of the current preview as the
// approved metadata and queues normal validated publication. It needs written
// original-credit evidence. The title-priority action updates title provenance;
// manual corrections, identifiers, positions and the output profile stay.
// The published copy stays until its replacement is validated.
func (s *Store) ApplyRefresh(id int64, rev, number int, keys []string, note string) error {
	return s.applyRefresh(id, rev, number, keys, note, "iTunes")
}

// ApplyTitleRefresh applies only a selected changed title, with separate consent.
func (s *Store) ApplyTitleRefresh(id int64, rev, number int, keys []string, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm that documented original credits agree with each chosen value before applying it")
	}
	return s.applyRefresh(id, rev, number, keys, note, "MusicBrainz")
}

func (s *Store) applyRefresh(id int64, rev, number int, keys []string, note, provider string) error {
	artist := provider == "iTunes artist"
	if artist {
		provider = "iTunes"
	} else if provider == "iTunes" && slices.Contains(keys, "ARTIST") {
		return errors.New("use the separate iTunes artist refresh with its own evidence and confirmation")
	}
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("record the original-credit evidence you checked for the chosen values (up to 2000 characters)")
	}
	if len(keys) == 0 {
		return errors.New("choose at least one proposed value to apply")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if e = s.checkRefresh(&j, rev, provider); e != nil {
		return e
	}
	if j.Refresh == nil || j.Refresh.Number != number || j.Refresh.SourceHash != j.SourceHash || j.Refresh.From() != provider ||
		j.Refresh.Revision != j.Revision || j.Refresh.Failure != "" || j.Refresh.Conflict != "" || (provider == "iTunes" && j.Refresh.Fetched == nil) || (provider == "MusicBrainz" && j.Refresh.Title == nil) || (provider == "MusicBrainz relationships" && j.Refresh.Relationships == nil) {
		return errors.New("this refresh preview is no longer current; preview the refresh again")
	}
	if provider == titlePriorityRefresh {
		if e = s.checkRefreshOrder(j); e != nil {
			return e
		}
		if problem := j.priorityRefreshProblem(); problem != "" {
			return errors.New(problem)
		}
	}
	if provider == "MusicBrainz" {
		if problem := j.refreshIdentityProblem(*j.Refresh.Title, j.Title.Evidence); problem != "" {
			return errors.New(problem)
		}
	}
	if provider == "MusicBrainz relationships" {
		identity, err := j.PublishedRelationshipIdentity()
		if err != nil {
			return err
		}
		if j.Refresh.Relationships.Authority != identity.Token {
			return errors.New("the relationship lookup authority changed; preview again before approving fields")
		}
		if problem := identity.previewProblem(j, j.Refresh.Relationships.Identity); problem != "" {
			return errors.New(problem)
		}
	}
	offered := map[string]string{}
	for _, f := range j.RefreshFields() {
		if f.Offered {
			offered[f.Key] = f.Fetched
		}
	}
	m := *j.Approved
	m.Tags = maps.Clone(m.Tags)
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			return errors.New("choose each field only once")
		}
		seen[k] = true
		v, ok := offered[k]
		if !ok {
			return fmt.Errorf("%s is not an offered value of this refresh", k)
		}
		m.Tags[k] = strings.Split(v, "\n")
	}
	if e = m.Validate(); e != nil {
		return e
	}
	var applied []string
	for _, k := range Core {
		if slices.Contains(keys, k) {
			applied = append(applied, k)
		}
	}
	r := j.Refresh
	j.Approved, j.Refresh = &m, nil
	if !artist {
		j.RefreshNote = note
	}
	j.queue()
	j.Warning = m.Warnings()
	if provider == titlePriorityRefresh {
		j.RefreshedTitleResolution = r.Resolution
		j.FieldSources["TITLE"] = r.Resolution.Provider
		// Retain a separately reviewed identity-backed title when iTunes wins
		// later. Never rewrite the historical first-approval resolution.
		if j.Title == nil || j.Title.Authority == "" {
			j.Title = nil
		}
		j.ITunesTitle = nil
		if r.Resolution.Provider == "MusicBrainz" {
			c := &TitleChoice{Evidence: *r.Title, Note: note, At: time.Now().UTC()}
			for _, o := range r.Resolution.Outcomes {
				if o.Source == "MusicBrainz" && (o.MusicBrainz == nil || o.MusicBrainz.Authority != "") && j.AcceptedRecordingIdentity != nil {
					c.Authority = j.AcceptedRecordingIdentity.Reference()
				}
			}
			j.Title = c
		} else {
			j.ITunesTitle = &ITunesTitleChoice{Selection: *r.Fetched, Note: note, At: time.Now().UTC()}
		}
		j.Message = "Title priority refresh approved: TITLE from " + r.Resolution.Provider + ". Historical identity decisions and all other fields stay unchanged. The published copy stays until replacement validation. Waiting for the worker."
	} else if provider == "MusicBrainz relationships" {
		for _, k := range keys {
			if k == "WORK" {
				j.Work = &WorkChoice{Evidence: *r.Relationships, Note: note, At: time.Now().UTC()}
			} else {
				if j.Roles == nil {
					j.Roles = map[string]RoleChoice{}
				}
				j.Roles[k] = RoleChoice{Evidence: *r.Relationships, Note: note, At: time.Now().UTC()}
			}
		}
		j.Message = fmt.Sprintf("MusicBrainz relationship refresh approved: %s for release %s, release track %s, recording %s. Other metadata and corrections are unchanged. The published copy stays until replacement is validated. Waiting for the worker.", strings.Join(keys, ", "), r.Relationships.Identity.Release, r.Relationships.Identity.ReleaseTrack, r.Relationships.Identity.Recording)
	} else if provider == "MusicBrainz" {
		j.Title = &TitleChoice{Evidence: *r.Title, Note: note, At: time.Now().UTC(), Authority: j.Title.Authority}
		j.Message = fmt.Sprintf("Metadata refresh approved: TITLE from MusicBrainz release %s, release track %s, recording %s. All other metadata, identifiers and corrections are unchanged. The published copy stays until the replacement is validated. Waiting for the worker.", r.Title.Release, r.Title.ReleaseTrack, r.Title.Recording)
	} else {
		sel := r.Fetched
		if artist {
			j.ITunesArtist = &ITunesArtistChoice{Source: j.Source, Selection: *sel, Note: note, At: time.Now().UTC(), Revision: j.Revision + 1}
		}
		if slices.Contains(keys, "TITLE") {
			j.ITunesTitle = &ITunesTitleChoice{Selection: *sel, Note: note, At: time.Now().UTC()}
		}
		j.Message = fmt.Sprintf("Metadata refresh approved: %s from iTunes track %d in release %d (%s storefront); %d of %d offered values applied. Identity, positions, release-shared fields, field sources and manual corrections are unchanged. The published copy stays until the replacement is validated. Waiting for the worker.",
			strings.Join(applied, ", "), sel.TrackID, sel.CollectionID, sel.Store, len(applied), len(offered))
	}
	if (provider == "MusicBrainz relationships" || provider == titlePriorityRefresh || provider == "MusicBrainz" && j.Title.Authority != "") && j.AcceptedRecordingIdentity != nil {
		if err := checkRecordingObservationSize(j); err != nil {
			return err
		}
	}
	return s.save(&j)
}
