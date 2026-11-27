package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Membership is the administrator's explicit decision, with written evidence,
// that a track belongs to one exact release. Folders, filenames, fingerprints,
// release groups and iTunes collections never establish it. It changes no
// approved metadata, queues nothing and touches no file; it only adds
// release-wide checks to approvals and identifier decisions.
type Membership struct {
	ID   int64
	Note string
	At   time.Time
}

// VerifiedIDs lists the explicitly verified identifiers of one family, such
// as "MusicBrainz release", in lower case.
func (m Metadata) VerifiedIDs(name string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m.Verified)) {
		f, ok := identifierFamily(k)
		if c := m.Verified[k]; ok && f.name == name && slices.Equal(c.Values, m.Tags[k]) {
			for _, v := range c.Values {
				out = append(out, strings.ToLower(strings.TrimSpace(v)))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// releaseConflict explains why the approved metadata of these tracks cannot
// describe one exact release, or returns nil. Unapproved tracks are checked at
// their approval. Members share album and album artists, hold distinct disc
// and track positions within every known disc total and the known track total
// of their disc, and agree with the verified MusicBrainz release; a verified
// release track belongs to one member only. The same recording at different
// positions stays two members.
func releaseConflict(tracks []Job) error {
	var approved []Job
	for _, j := range tracks {
		if j.Approved != nil {
			approved = append(approved, j)
		}
	}
	type known struct {
		total  int
		source string
	}
	var discs known
	totals := map[int]known{}
	at := map[[2]int]string{}
	release, releaseFrom := "", ""
	releaseTracks := map[string]string{}
	// Complete accepted inventories constrain every member, including members
	// whose outgoing position tags omit totals. Provider titles grant no credits.
	inventory := map[[2]int]LayoutPosition{}
	for _, j := range approved {
		a := j.AcceptedRecordingIdentity
		if a == nil {
			continue
		}
		if err := a.checkMetadata(*j.Approved); err != nil {
			return fmt.Errorf("%s: %w", j.Source, err)
		}
		b := a.Binding
		if release != "" && release != b.Release {
			return fmt.Errorf("accepted recording identity edition of %s contradicts release member %s", j.Source, releaseFrom)
		}
		release, releaseFrom = b.Release, j.Source
		layout := a.Inspection.Preview.Layout
		if discs.total > 0 && discs.total != layout.Media {
			return errors.New("accepted recording identity inventories disagree on the medium count")
		}
		discs = known{layout.Media, j.Source}
		for _, p := range layout.Positions {
			key := [2]int{p.Disc, p.Track}
			if prior, ok := inventory[key]; ok && (prior.Tracks != p.Tracks || prior.ReleaseTrack != p.ReleaseTrack || prior.Recording != p.Recording) {
				return errors.New("accepted recording identity inventories disagree on an exact position")
			}
			inventory[key] = p
			totals[p.Disc] = known{p.Tracks, j.Source}
		}
	}
	for _, j := range approved {
		m, first := *j.Approved, approved[0]
		for _, k := range []string{"ALBUM", "ALBUMARTIST"} {
			if !reflect.DeepEqual(m.Tags[k], first.Approved.Tags[k]) {
				return fmt.Errorf("%s of %s differs from release member %s; members of one release share it; change it for every member with Correct album and album artists on the Releases page", k, j.Source, first.Source)
			}
		}
		disc, d, _ := position(m.Value("DISCNUMBER"))
		track, t, _ := position(m.Value("TRACKNUMBER"))
		if other, ok := at[[2]int{disc, track}]; ok {
			return fmt.Errorf("TRACKNUMBER of %s repeats disc %d, track %d of release member %s; each position holds one track", j.Source, disc, track, other)
		}
		at[[2]int{disc, track}] = j.Source
		if d > 0 && discs.total > 0 && d != discs.total {
			return fmt.Errorf("DISCNUMBER of %s gives %d discs, but release member %s gives %d", j.Source, d, discs.source, discs.total)
		} else if d > 0 {
			discs = known{d, j.Source}
		}
		if k := totals[disc]; t > 0 && k.total > 0 && t != k.total {
			return fmt.Errorf("TRACKNUMBER of %s gives %d tracks on disc %d, but release member %s gives %d", j.Source, t, disc, k.source, k.total)
		} else if t > 0 {
			totals[disc] = known{t, j.Source}
		}
		for _, id := range m.VerifiedIDs("MusicBrainz release") {
			if release != "" && id != release {
				return fmt.Errorf("the verified MusicBrainz release %s of %s contradicts release %s verified for release member %s", id, j.Source, release, releaseFrom)
			}
			release, releaseFrom = id, j.Source
		}
		tracks := m.VerifiedIDs("MusicBrainz release track")
		if a := j.AcceptedRecordingIdentity; a != nil {
			tracks = append(tracks, a.Binding.ReleaseTrack)
		}
		slices.Sort(tracks)
		tracks = slices.Compact(tracks) // Identical authority channels on one member count once.
		if p, ok := inventory[[2]int{disc, track}]; ok {
			for _, id := range tracks {
				if id != p.ReleaseTrack {
					return fmt.Errorf("release-track identity of %s contradicts the accepted inventory position", j.Source)
				}
			}
			for _, id := range m.VerifiedIDs("MusicBrainz recording") {
				if id != p.Recording {
					return fmt.Errorf("recording identifier of %s contradicts the accepted inventory position", j.Source)
				}
			}
		}
		for _, id := range tracks {
			if other, ok := releaseTracks[id]; ok {
				return fmt.Errorf("the verified MusicBrainz release track %s of %s is also verified for release member %s; one release track has one position", id, j.Source, other)
			}
			releaseTracks[id] = j.Source
		}
	}
	for _, j := range approved {
		disc, _, _ := position(j.Approved.Value("DISCNUMBER"))
		track, _, _ := position(j.Approved.Value("TRACKNUMBER"))
		if discs.total > 0 && disc > discs.total {
			return fmt.Errorf("DISCNUMBER of %s is disc %d, but release member %s gives %d discs", j.Source, disc, discs.source, discs.total)
		}
		if k := totals[disc]; k.total > 0 && track > k.total {
			return fmt.Errorf("TRACKNUMBER of %s is track %d, but release member %s gives %d tracks on disc %d", j.Source, track, k.source, k.total, disc)
		}
	}
	return nil
}

func compareJobSource(a, b Job) int { return strings.Compare(a.Source, b.Source) }

// members lists the tracks of release id, by source path.
func members(jobs []Job, id int64) []Job {
	var out []Job
	for _, j := range jobs {
		if j.Release != nil && j.Release.ID == id {
			out = append(out, j)
		}
	}
	slices.SortFunc(out, compareJobSource)
	return out
}

// checkRelease refuses approved metadata m for track j when it contradicts
// the other approved members of j's release.
func checkRelease(jobs []Job, j Job, m Metadata) error {
	if j.Release == nil {
		if a := j.AcceptedRecordingIdentity; a != nil {
			return a.checkMetadata(m)
		}
		return nil
	}
	group := []Job{}
	for _, o := range members(jobs, j.Release.ID) {
		if o.ID != j.ID {
			group = append(group, o)
		}
	}
	j.Approved = &m
	return releaseConflict(append(group, j))
}

// CanJoin explains why a track cannot join a release now, or returns nil. An
// approved track joins with the approval of its current source; a track
// without approval joins only by explicit identity confirmation. Processing,
// queued, pending and replaced tracks are refused.
func (j Job) CanJoin() error {
	switch {
	case j.Release != nil:
		return fmt.Errorf("%s already belongs to release %d", j.Source, j.Release.ID)
	case j.State == "replaced":
		return fmt.Errorf("%s was replaced by another track", j.Source)
	case j.State == "active" || j.State == "queued" || j.Pending != nil:
		return fmt.Errorf("%s has queued, processing or pending publication work; let it finish first", j.Source)
	case j.Approved != nil && j.ApprovedSourceHash != j.SourceHash:
		return fmt.Errorf("%s has a source version without its own approval; review it first", j.Source)
	}
	return nil
}

// Association is a proposed membership decision: the release that the chosen
// tracks join, 0 for a new one, and every track it covers by source path.
// Blocked says why it cannot be saved.
type Association struct {
	Release int64
	Tracks  []Job
	Blocked error
}

// associate plans the association of the chosen tracks. They can join at
// most one existing release, whose current members it covers too; merging
// two releases is refused as ambiguous.
func associate(jobs []Job, chosen []int64) (Association, error) {
	var a Association
	byID := map[int64]Job{}
	for _, j := range jobs {
		byID[j.ID] = j
	}
	var picked []Job
	for _, n := range chosen {
		j, ok := byID[n]
		if !ok {
			return a, errors.New("choose listed tracks only")
		}
		if slices.ContainsFunc(picked, func(p Job) bool { return p.ID == n }) {
			return a, errors.New("choose each listed track at most once")
		}
		picked = append(picked, j)
		if j.Release != nil && a.Release != 0 && j.Release.ID != a.Release {
			return a, fmt.Errorf("the chosen tracks belong to releases %d and %d; merging releases is ambiguous and not supported", a.Release, j.Release.ID)
		}
		if j.Release != nil {
			a.Release = j.Release.ID
		}
	}
	a.Tracks = members(jobs, a.Release)
	if a.Release == 0 {
		a.Tracks = nil
	}
	joining := 0
	for _, j := range picked {
		if j.Release == nil {
			a.Tracks = append(a.Tracks, j)
			joining++
			if e := j.CanJoin(); e != nil && a.Blocked == nil {
				a.Blocked = e
			}
		}
	}
	slices.SortFunc(a.Tracks, compareJobSource)
	switch {
	case joining == 0:
		a.Blocked = errors.New("choose at least one track that is not yet a member of the release")
	case a.Blocked == nil:
		a.Blocked = releaseConflict(a.Tracks)
	}
	return a, nil
}

// Associate plans the association of the chosen tracks for comparison.
func (s *Store) Associate(chosen []int64) (Association, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, e := s.list()
	if e != nil {
		return Association{}, e
	}
	a, e := associate(jobs, chosen)
	if e == nil && a.Blocked == nil {
		a.Blocked = s.checkReviewedDateEvidence(a.Tracks, 0)
		if a.Blocked == nil {
			a.Blocked = checkReviewedDateMembers(a.Tracks)
		}
	}
	return a, e
}

// Releases reads the release members and unassociated tracks from one snapshot.
// Releases are ordered by number and tracks by source path.
func (s *Store) Releases() (groups [][]Job, unassociated []Job, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT body FROM jobs ORDER BY id DESC")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byRelease := make(map[int64][]Job)
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, nil, err
		}
		var j Job
		if err := unmarshalJob(body, &j); err != nil {
			return nil, nil, err
		}
		if j.Release != nil {
			byRelease[j.Release.ID] = append(byRelease[j.Release.ID], j)
		} else if j.State != "replaced" {
			unassociated = append(unassociated, j)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(byRelease)) {
		slices.SortFunc(byRelease[id], compareJobSource)
		groups = append(groups, byRelease[id])
	}
	slices.SortFunc(unassociated, compareJobSource)
	return groups, unassociated, nil
}

// Join saves the association of the chosen tracks after the administrator
// compared them. seen holds the revision of each covered track as compared;
// any difference, including a member that joined or left since, refuses the
// request. A new release takes a number never used before, recorded in the
// releases table in the same transaction, so a release whose members all left
// keeps its number in history.
// Unapproved tracks need confirmed identity and an unchanged source. Only the
// joining tracks change, and only their membership; their state, approved
// metadata, skips and files stay, and nothing is queued.
func (s *Store) Join(chosen []int64, seen map[int64]int, confirmed bool, note string) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("record the evidence that these tracks belong to one exact release (up to 2000 characters)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, e := s.list()
	if e != nil {
		return e
	}
	a, e := associate(jobs, chosen)
	if e != nil {
		return e
	}
	stale := len(seen) != len(a.Tracks)
	for _, j := range a.Tracks {
		if rev, ok := seen[j.ID]; !ok || rev != j.Revision {
			stale = true
		}
	}
	if stale {
		return errors.New("a track or the release changed; compare them again before associating")
	}
	if a.Blocked != nil {
		return a.Blocked
	}
	if e = s.checkReviewedDateEvidence(a.Tracks, 0); e != nil {
		return e
	}
	if e = checkReviewedDateMembers(a.Tracks); e != nil {
		return e
	}
	var joining []*Job
	for i := range a.Tracks {
		j := &a.Tracks[i]
		if j.Release != nil {
			continue
		}
		if j.Approved == nil {
			if !confirmed {
				return fmt.Errorf("confirm that the unapproved track %s is this release's recording at its listed position before it joins", j.Source)
			}
			h, e := rootHash(s.input, j.Source)
			if e != nil {
				return e
			}
			if h != j.SourceHash {
				return fmt.Errorf("source %s changed; scan and compare it again", j.Source)
			}
		}
		joining = append(joining, j)
	}
	used := 0
	for _, j := range jobs {
		if j.Release != nil {
			used = max(used, int(j.Release.ID))
		}
	}
	return s.update(func(tx *sql.Tx) error {
		if a.Release == 0 {
			// Rows are never deleted, so a number is never used twice.
			if e := tx.QueryRow("INSERT INTO releases(id) SELECT max(coalesce(max(id), 0), ?) + 1 FROM releases RETURNING id", used).Scan(&a.Release); e != nil {
				return e
			}
		}
		at := time.Now().UTC()
		for _, j := range joining {
			hadDate := j.DraftDate != nil
			j.DraftDate = nil
			j.Release = &Membership{ID: a.Release, Note: note, At: at}
			j.decision = fmt.Sprintf("Associated with release %d by the administrator, with %d other track(s). Approved metadata, state and files are unchanged; later approvals and identifier decisions must agree with the release.", a.Release, len(a.Tracks)-1)
			if j.Approved == nil {
				j.decision = fmt.Sprintf("Associated with release %d by explicit identity confirmation, with %d other track(s). Its first approval must agree with the release; a change of its source before then removes the association.", a.Release, len(a.Tracks)-1)
			}
			if hadDate {
				j.decision += " Unapproved manual release date cleared; review it for this release."
			}
		}
		return nil
	}, joining...)
}

// CanLeave explains why a track cannot leave its release now, or returns nil.
// Queued, processing and pending publication work must finish first.
func (j Job) CanLeave() error {
	switch {
	case j.Release == nil:
		return errors.New("this track belongs to no release")
	case j.State == "active" || j.State == "queued" || j.Pending != nil:
		return errors.New("this track has queued, processing or pending publication work; let it finish first")
	}
	return nil
}

// PreviewLeave reads the displayed track and its release members from one
// snapshot. A track that cannot leave needs only its own history and state.
func (s *Store) PreviewLeave(ctx context.Context, id int64) (Job, []Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Job{}, nil, err
	}
	defer tx.Rollback()
	j, _, err := readJobWithBody(tx, id)
	if err != nil {
		return Job{}, nil, err
	}
	if err := resolveChineseAlbumHistory(tx, &j); err != nil {
		return Job{}, nil, err
	}
	var group []Job
	if j.CanLeave() == nil {
		group, err = readReleaseMembers(tx, j)
		if err != nil {
			return Job{}, nil, err
		}
		slices.SortFunc(group, compareJobSource)
	}
	return j, group, tx.Commit()
}

// Leave removes a track from its release after the administrator confirmed
// it on the version rev. Only the membership changes, with one history
// event; approval, state, skip, owned files and the job message stay. The
// release keeps its number, which is never used again.
func (s *Store) Leave(id int64, rev int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; reload before removing it from its release")
	}
	if e = j.CanLeave(); e != nil {
		return e
	}
	if j.Approved != nil {
		jobs, err := s.list()
		if err != nil {
			return err
		}
		prospective := j
		prospective.Release = nil
		prospective.DraftDate = nil
		// Leaving keeps the saved approval even when a new identity is under review.
		prospective.NewIdentity = ""
		if err := s.checkReviewedDateGroup(jobs, prospective, *j.Approved); err != nil {
			return err
		}
	}
	j.decision = fmt.Sprintf("Removed from release %d by the administrator. Approved metadata, state and files are unchanged.", j.Release.ID)
	if j.DraftDate != nil {
		j.decision += " Unapproved manual release date cleared; review it for the current edition."
	}
	j.Release, j.DraftRelease = nil, nil
	j.DraftEditionReuse = nil
	j.DraftDate = nil
	return s.save(&j)
}

// Completeness describes how many positions of a release have approved
// members. An accepted edition inventory can supply missing position totals;
// it does not approve members or establish their membership.
func Completeness(tracks []Job) string {
	discs, totals, filled := 0, map[int]int{}, map[[2]int]bool{}
	approved := 0
	for _, j := range tracks {
		if j.Approved == nil {
			continue
		}
		approved++
		disc, d, _ := position(j.Approved.Value("DISCNUMBER"))
		track, t, _ := position(j.Approved.Value("TRACKNUMBER"))
		discs = max(discs, d)
		if t > 0 {
			totals[disc] = t
		}
		filled[[2]int{disc, track}] = true
	}
	summary := fmt.Sprintf("%d of %d member(s) approved.", approved, len(tracks))
	if releaseConflict(tracks) != nil {
		return summary + " Approved members conflict, so completeness of the release is unknown."
	}
	expected := 0
	for disc := 1; disc <= discs; disc++ {
		expected += totals[disc]
		if totals[disc] == 0 {
			discs = 0
		}
	}
	basis := ""
	if discs == 0 {
		layout := completenessInventory(tracks)
		if layout == nil {
			return summary + " Disc or track totals are unknown, so completeness of the release is unknown."
		}
		discs = layout.Media
		expected = len(layout.Positions)
		totals = map[int]int{}
		for _, p := range layout.Positions {
			totals[p.Disc] = p.Tracks
		}
		basis = " Based on an accepted edition inventory."
	}
	var missing []string
	for disc := 1; disc <= discs; disc++ {
		for track := 1; track <= totals[disc]; track++ {
			if !filled[[2]int{disc, track}] {
				missing = append(missing, fmt.Sprintf("disc %d track %d", disc, track))
			}
		}
	}
	if missing == nil {
		return summary + fmt.Sprintf(" All %d positions on %d disc(s) have an approved member.", expected, discs) + basis
	}
	present := expected - len(missing)
	if len(missing) > 10 {
		missing = append(missing[:10], "…")
	}
	return summary + fmt.Sprintf(" %d of %d positions on %d disc(s) have an approved member; missing %s.", present, expected, discs, strings.Join(missing, ", ")) + basis
}

// completenessInventory uses only current, independently accepted identity
// evidence. Every accepted inventory must agree and every approved position
// must remain consistent with it. This is a read-only display calculation.
func completenessInventory(tracks []Job) *ReleaseLayout {
	var accepted *AcceptedRecordingIdentity
	for _, j := range tracks {
		if j.Approved == nil || j.AcceptedRecordingIdentity == nil {
			continue
		}
		if editionSupplierProblem(j) != "" {
			return nil
		}
		if accepted != nil && !sameEditionInventory(*accepted, *j.AcceptedRecordingIdentity) {
			return nil
		}
		accepted = j.AcceptedRecordingIdentity
	}
	if accepted == nil || releaseConflict(tracks) != nil {
		return nil
	}
	return &accepted.Inspection.Preview.Layout
}
