package flow

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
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
	var approved []approvedMember
	for _, j := range tracks {
		if j.Approved != nil {
			approved = append(approved, memberEvidence(j))
		}
	}
	return approvedConflict(approved)
}

// approvedMember holds only the evidence used by the shared conflict check.
type approvedMember struct {
	Source                    string
	Approved                  *Metadata
	AcceptedRecordingIdentity *AcceptedRecordingIdentity
}

func memberEvidence(j Job) approvedMember {
	return approvedMember{j.Source, j.Approved, j.AcceptedRecordingIdentity}
}

func approvedConflict(approved []approvedMember) error {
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
		if art := j.Approved.CoverArt; art != nil && release != "" && !strings.EqualFold(art.Release, release) {
			return fmt.Errorf("artwork edition of %s contradicts the verified release of %s", j.Source, releaseFrom)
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
	if err := checkArtworkEdition(m.CoverArt, m, j.AcceptedRecordingIdentity); err != nil {
		return err
	}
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
	case j.WrongMatch:
		return errors.New("resolve the disputed recording or edition before joining a release")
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

// associationSnapshot reads the chosen tracks and, when one is a member, every
// member of its release from one read transaction. Every job is decoded, but
// only those jobs and the hashes of their saved bodies are retained.
func (s *Store) associationSnapshot(chosen []int64) ([]Job, map[int64]reviewJobBody, error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	jobs, bodies, err := listWithGroupBodiesQuery(tx, 0, "", false, chosen...)
	if err != nil {
		return nil, nil, err
	}
	if i := slices.IndexFunc(jobs, func(j Job) bool { return j.Release != nil }); i >= 0 {
		if jobs, bodies, err = listWithGroupBodiesQuery(tx, jobs[i].Release.ID, "", false, chosen...); err != nil {
			return nil, nil, err
		}
	}
	return jobs, bodies, tx.Commit()
}

// usedReleaseNumber is the highest release number saved in any job, including
// older memberships that the releases table does not record.
func usedReleaseNumber(tx *sql.Tx) (int64, error) {
	rows, err := tx.Query("SELECT body FROM jobs")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var used int64
	for rows.Next() {
		var body []byte
		if err = rows.Scan(&body); err != nil {
			return 0, err
		}
		var j struct{ Release *Membership }
		if err = json.Unmarshal(body, &j); err != nil {
			return 0, err
		}
		if j.Release != nil {
			used = max(used, j.Release.ID)
		}
	}
	return used, rows.Err()
}

// Associate plans the association of the chosen tracks for comparison from
// one snapshot.
func (s *Store) Associate(chosen []int64) (Association, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, bodies, e := s.associationSnapshot(chosen)
	if e != nil {
		return Association{}, e
	}
	a, e := associate(jobs, chosen)
	if e == nil && a.Blocked == nil {
		a.Blocked = s.checkReviewedDateEvidenceSnapshot(a.Tracks, 0, bodies)
		if a.Blocked == nil {
			a.Blocked = checkReviewedDateMembers(a.Tracks)
		}
	}
	return a, e
}

// releasePageSize is the number of tracks on one Releases page.
const releasePageSize = 100

// releaseUnreadableShown bounds the row keys named for undecodable jobs.
const releaseUnreadableShown = 100

// ReleaseGroup is the part of one release, or of the tracks in no release,
// shown on one page. Members and Completeness cover the whole group.
type ReleaseGroup struct {
	Member       bool  // false for the tracks in no release
	Release      int64 // the release number of a member group
	First, Shown int   // the 1-based place of the first shown track, and the shown count
	Members      int
	Completeness string
	// Fixed reports that no member can leave: the release has an accepted
	// Classical composer authority or an unusable composer record.
	Fixed bool
}

// Last is the 1-based place of the last shown track in its group.
func (g ReleaseGroup) Last() int { return g.First + g.Shown - 1 }

// Partial reports that other pages show other tracks of the group.
func (g ReleaseGroup) Partial() bool { return g.Shown != g.Members }

// ReleaseChoice is a chosen track that another page lists.
type ReleaseChoice struct {
	ID, Release int64
	Member      bool
	Source      string
	Page        int
}

// ReleaseListing is one page of the Releases listing. Unreadable is set when a
// saved job cannot be decoded; the listing is then refused, because a hidden
// job can be a release member.
type ReleaseListing struct {
	Page, Pages, Previous, Next int
	Tracks, Outside             int
	Groups                      []ReleaseGroup
	Elsewhere                   []ReleaseChoice
	Unlisted                    []int64
	ReleaseMissing              bool
	Unreadable                  []int64
	UnreadableTotal             int
}

type releaseKey struct {
	id, release int64
	member      bool
	source      string
}

func compareReleaseKeys(a, b releaseKey) int {
	if a.member != b.member {
		if a.member {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.release, b.release), strings.Compare(a.source, b.source), cmp.Compare(a.id, b.id))
}

// ReleasePage reads one Releases page from one read-only snapshot. Releases
// come first by number, then the tracks in no release; each group is ordered
// by source path. Replaced tracks in no release are not listed. A nonzero
// release selects the page of its first member; page is otherwise clamped to
// the listing. Chosen tracks on other pages and chosen tracks no longer listed
// are reported. Every job is decoded, but only its row key, release number and
// source path are retained. The members of each shown release are then decoded
// one release at a time for its completeness. visit receives each shown track
// in page order; the locked visitor must not call Store methods or retain jobs.
func (s *Store) ReleasePage(ctx context.Context, page int, release int64, chosen []int64, visit func(Job)) (ReleaseListing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var l ReleaseListing
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return l, err
	}
	defer tx.Rollback()
	keys, err := releaseKeys(ctx, tx, &l)
	if err != nil || l.UnreadableTotal != 0 {
		return l, err
	}
	l.Tracks = len(keys)
	l.Pages = max(1, (len(keys)+releasePageSize-1)/releasePageSize)
	if release != 0 {
		page = 1
		i := slices.IndexFunc(keys, func(k releaseKey) bool { return k.member && k.release == release })
		l.ReleaseMissing = i < 0
		if i >= 0 {
			page = i/releasePageSize + 1
		}
	}
	l.Page = min(max(page, 1), l.Pages)
	if l.Page > 1 {
		l.Previous = l.Page - 1
	}
	if l.Page < l.Pages {
		l.Next = l.Page + 1
	}
	start, end := (l.Page-1)*releasePageSize, min(l.Page*releasePageSize, len(keys))
	want := make(map[int64]bool, len(chosen))
	for _, id := range chosen {
		want[id] = true
	}
	for i, k := range keys {
		if !k.member {
			l.Outside++
		}
		if !want[k.id] {
			continue
		}
		delete(want, k.id)
		if i < start || i >= end {
			l.Elsewhere = append(l.Elsewhere, ReleaseChoice{ID: k.id, Release: k.release, Member: k.member, Source: k.source, Page: i/releasePageSize + 1})
		}
	}
	l.Unlisted = slices.Sorted(maps.Keys(want))
	for i := start; i < end; {
		k := keys[i]
		first := i
		for first > 0 && keys[first-1].member == k.member && keys[first-1].release == k.release {
			first--
		}
		last := i
		for last < len(keys) && keys[last].member == k.member && keys[last].release == k.release {
			last++
		}
		g := ReleaseGroup{Member: k.member, Release: k.release, First: i - first + 1, Shown: min(last, end) - i, Members: last - first}
		var coverage releaseCoverage
		readEnd := min(last, end)
		readStart := i
		if k.member {
			readStart, readEnd = first, last
		}
		for n := readStart; n < readEnd; n++ {
			j, err := readListedJob(ctx, tx, keys[n].id)
			if err != nil {
				return l, err
			}
			if k.member {
				coverage.add(j)
			}
			if n >= i && n < end {
				visit(j)
			}
		}
		if k.member {
			g.Completeness = coverage.summary()
			blocked, err := classicalLeaveBlock(tx, k.release)
			if err != nil {
				return l, err
			}
			g.Fixed = blocked != nil
		}
		l.Groups = append(l.Groups, g)
		i = min(last, end)
	}
	return l, tx.Commit()
}

// releaseKeys decodes every job in row order. After the first undecodable
// job it only counts and names further failures.
func releaseKeys(ctx context.Context, tx *sql.Tx, l *ReleaseListing) ([]releaseKey, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id, body FROM jobs ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []releaseKey
	for rows.Next() {
		var id int64
		var body []byte
		if err := rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		var j Job
		if unmarshalJob(body, &j) != nil || j.ID != id {
			l.UnreadableTotal++
			if len(l.Unreadable) < releaseUnreadableShown {
				l.Unreadable = append(l.Unreadable, id)
			}
			keys = nil
			continue
		}
		if l.UnreadableTotal != 0 {
			continue
		}
		if j.Release != nil {
			keys = append(keys, releaseKey{id: id, release: j.Release.ID, member: true, source: j.Source})
		} else if j.State != "replaced" {
			keys = append(keys, releaseKey{id: id, source: j.Source})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(keys, compareReleaseKeys)
	return keys, nil
}

func readListedJob(ctx context.Context, tx *sql.Tx, id int64) (Job, error) {
	var body []byte
	if err := tx.QueryRowContext(ctx, "SELECT body FROM jobs WHERE id=?", id).Scan(&body); err != nil {
		return Job{}, err
	}
	var j Job
	err := unmarshalJob(body, &j)
	return j, err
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
// The checks use one snapshot. Under the writer lock, the saved bytes of every
// covered track, the release membership and the release numbers are checked
// again, so an independent SQLite writer cannot change the group unseen.
func (s *Store) Join(chosen []int64, seen map[int64]int, confirmed bool, note string) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("record the evidence that these tracks belong to one exact release (up to 2000 characters)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, bodies, e := s.associationSnapshot(chosen)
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
	if e = s.checkReviewedDateEvidenceSnapshot(a.Tracks, 0, bodies); e != nil {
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
	return s.update(func(tx *sql.Tx) error {
		// Unchanged bytes keep the comparison and date evidence valid.
		if e := checkGroupBodies(tx, bodies, a.Release, "", false, chosen...); e != nil {
			return e
		}
		if a.Release == 0 {
			used, e := usedReleaseNumber(tx)
			if e != nil {
				return e
			}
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
	case j.Classical != nil:
		return errClassicalMembership
	}
	return nil
}

// PreviewLeave reads the displayed track and its release members from one
// snapshot. blocked explains why the track cannot leave, including an
// accepted Classical composer authority of its release. A blocked track needs
// only its own history and state.
func (s *Store) PreviewLeave(ctx context.Context, id int64) (j Job, group []Job, blocked, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Job{}, nil, nil, err
	}
	defer tx.Rollback()
	j, _, err = readJobWithBody(tx, id)
	if err != nil {
		return Job{}, nil, nil, err
	}
	if err = resolveChineseAlbumHistory(tx, &j); err != nil {
		return Job{}, nil, nil, err
	}
	if blocked = j.CanLeave(); blocked == nil {
		if blocked, err = classicalLeaveBlock(tx, j.Release.ID); err != nil {
			return Job{}, nil, nil, err
		}
	}
	if blocked == nil {
		group, err = readReleaseMembers(tx, j)
		if err != nil {
			return Job{}, nil, nil, err
		}
		slices.SortFunc(group, compareJobSource)
	}
	return j, group, blocked, tx.Commit()
}

// Leave removes a track from its release after the administrator confirmed
// it on the version rev. Only the membership changes, with one history
// event; approval, state, skip, owned files and the job message stay. The
// release keeps its number, which is never used again. The write refuses a
// track, or an approved track's destination folder group, that changed after
// these checks.
func (s *Store) Leave(id int64, rev int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, e := s.getWithBody(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; reload before removing it from its release")
	}
	if e = j.CanLeave(); e != nil {
		return e
	}
	folder := filepath.Dir(j.Source)
	var bodies map[int64]reviewJobBody
	if j.Approved != nil {
		jobs, snapshot, err := s.listWithBodies(0, folder, id)
		if err != nil {
			return err
		}
		if own := snapshot[id]; own.hash != sha256.Sum256([]byte(body)) || own.source != j.Source {
			return errors.New("a track changed during review; reload and try again")
		}
		bodies = snapshot
		prospective := j
		prospective.Release = nil
		prospective.DraftDate = nil
		// Leaving keeps the saved approval even when a new identity is under review.
		prospective.NewIdentity = ""
		if err := s.checkReviewedDateGroupSnapshot(jobs, prospective, *j.Approved, bodies); err != nil {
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
	if bodies == nil {
		// An unapproved track has no destination date group to check.
		return s.saveIfBody(&j, body)
	}
	return s.update(func(tx *sql.Tx) error { return checkJobBodies(tx, bodies, 0, folder, id) }, &j)
}

// Completeness describes how many positions of a release have approved
// members. An accepted edition inventory can supply missing position totals;
// it does not approve members or establish their membership.
func Completeness(tracks []Job) string {
	var c releaseCoverage
	for _, j := range tracks {
		c.add(j)
	}
	return c.summary()
}

type releaseCoverage struct {
	members         int
	approved        []approvedMember
	invalidSupplier bool
}

func (c *releaseCoverage) add(j Job) {
	c.members++
	if j.Approved == nil {
		return
	}
	c.approved = append(c.approved, memberEvidence(j))
	// Validate the supplier while its full saved evidence is still available.
	if !c.invalidSupplier && j.AcceptedRecordingIdentity != nil && editionSupplierProblem(j) != "" {
		c.invalidSupplier = true
	}
}

func (c *releaseCoverage) summary() string {
	discs, totals, filled := 0, map[int]int{}, map[[2]int]bool{}
	for _, j := range c.approved {
		disc, d, _ := position(j.Approved.Value("DISCNUMBER"))
		track, t, _ := position(j.Approved.Value("TRACKNUMBER"))
		discs = max(discs, d)
		if t > 0 {
			totals[disc] = t
		}
		filled[[2]int{disc, track}] = true
	}
	summary := fmt.Sprintf("%d of %d member(s) approved.", len(c.approved), c.members)
	if approvedConflict(c.approved) != nil {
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
		layout := c.completenessInventory()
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
func (c *releaseCoverage) completenessInventory() *ReleaseLayout {
	if c.invalidSupplier {
		return nil
	}
	var accepted *AcceptedRecordingIdentity
	for _, j := range c.approved {
		if j.AcceptedRecordingIdentity == nil {
			continue
		}
		if accepted != nil && !sameEditionInventory(*accepted, *j.AcceptedRecordingIdentity) {
			return nil
		}
		accepted = j.AcceptedRecordingIdentity
	}
	if accepted == nil {
		return nil
	}
	return &accepted.Inspection.Preview.Layout
}
