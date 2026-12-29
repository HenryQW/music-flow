package flow

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Verification is the administrator's explicit decision that one identifier
// tag holds an identifier of the accepted identity. It covers only the exact
// Values. Evidence is the written evidence and Check the automated evidence
// shown at the decision, including any contradiction that was resolved.
type Verification struct {
	Values          []string
	Evidence, Check string `json:",omitempty"`
}

// family is an identifier family. group decides which tags are one family;
// single families hold one identifier. fold marks formats whose documented
// form is case-insensitive, such as hexadecimal UUIDs and ISRC codes; other
// values, such as MusicBrainz disc identifiers, compare exactly.
type family struct {
	name, group  string
	single, fold bool
}

// identifierFamilies maps tag names, upper-cased without spaces, underscores
// or punctuation, to identifier families. TagLib reports Picard's FLAC
// comments as written in upper case, maps known MP3 TXXX descriptions and M4A
// freeform names to the underscore keys, and keeps other names, so
// MUSICBRAINZ_ALBUMID, "MusicBrainz Album Id" and "MUSICBRAINZ ALBUM ID" are
// one family.
var identifierFamilies = map[string]family{
	"MUSICBRAINZALBUMID":          {name: "MusicBrainz release", single: true, fold: true},
	"MUSICBRAINZRELEASEGROUPID":   {name: "MusicBrainz release group", single: true, fold: true},
	"MUSICBRAINZRELEASETRACKID":   {name: "MusicBrainz release track", single: true, fold: true},
	"MUSICBRAINZTRACKID":          {name: "MusicBrainz recording", single: true, fold: true},
	"MUSICBRAINZORIGINALALBUMID":  {name: "MusicBrainz original release", single: true, fold: true},
	"MUSICBRAINZARTISTID":         {name: "MusicBrainz track artist", fold: true},
	"MUSICBRAINZALBUMARTISTID":    {name: "MusicBrainz release artist", fold: true},
	"MUSICBRAINZORIGINALARTISTID": {name: "MusicBrainz original artist", fold: true},
	"MUSICBRAINZWORKID":           {name: "MusicBrainz work", fold: true},
	"MUSICBRAINZDISCID":           {name: "MusicBrainz disc"},
	"MUSICBRAINZTRMID":            {name: "MusicBrainz TRM", fold: true},
	"MUSICIPPUID":                 {name: "MusicIP PUID", fold: true},
	"ACOUSTIDID":                  {name: "AcoustID track", fold: true},
	"ISRC":                        {name: "ISRC recording code", fold: true},
	"TSRC":                        {name: "ISRC recording code", fold: true},
	"BARCODE":                     {name: "Barcode", single: true},
	"UPC":                         {name: "Barcode", single: true},
	"EAN":                         {name: "Barcode", single: true},
	"CATALOGNUMBER":               {name: "Catalogue number"},
	"CATALOGUENUMBER":             {name: "Catalogue number"},
	"CATALOG":                     {name: "Catalogue number"},
	"CATALOGNO":                   {name: "Catalogue number"},
	"LABELNO":                     {name: "Catalogue number"},
	"ASIN":                        {name: "Amazon ASIN", single: true},
	// ISWC is the International Standard Musical Work Code; ISNI is the
	// International Standard Name Identifier. Neither identifies a recording.
	"ISWC": {name: "ISWC work code"},
	"ISNI": {name: "ISNI public identity"},
	// Catalogue addresses compare exactly. Each address form stays separate
	// from bare identifiers and other forms; no provider equivalence is inferred.
	"SPOTIFYURI":        {name: "Spotify URI"},
	"SPOTIFYTRACKURI":   {name: "Spotify track URI"},
	"SPOTIFYALBUMURI":   {name: "Spotify album URI"},
	"SPOTIFYARTISTURI":  {name: "Spotify artist URI"},
	"SPOTIFYTRACKURL":   {name: "Spotify track URL"},
	"SPOTIFYALBUMURL":   {name: "Spotify album URL"},
	"SPOTIFYARTISTURL":  {name: "Spotify artist URL"},
	"DISCOGSRELEASEURL": {name: "Discogs release URL"},
	"DISCOGSMASTERURL":  {name: "Discogs master URL"},
	"DISCOGSARTISTURL":  {name: "Discogs artist URL"},
	"DISCOGSLABELURL":   {name: "Discogs label URL"},
}

// normalized is a tag name upper-cased without spaces, underscores or
// punctuation.
func normalized(key string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToUpper(key))
}

// identifierFamily returns the family of a tag key. Other names ending in ID,
// such as DISCOGS_RELEASE_ID or "Spotify ID", form one family per normalized
// name and compare exactly. Other tags, including generic addresses and free
// text, are outside this recognized set; their values are not searched.
func identifierFamily(key string) (family, bool) {
	if lyricContentKey(key) {
		return family{}, false
	}
	n := normalized(key)
	if f, ok := identifierFamilies[n]; ok {
		f.group = f.name
		return f, true
	}
	return family{name: "Other identifier", group: "other " + n}, strings.HasSuffix(n, "ID")
}

// fingerprint reports whether a tag holds an audio fingerprint, such as
// Picard's ACOUSTID_FINGERPRINT or MusicIP's "MusicMagic Fingerprint". It
// describes the audio rather than identity and is never written to a
// listening copy, whatever the identifier decisions.
func fingerprint(key string) bool {
	return !lyricContentKey(key) && strings.HasSuffix(normalized(key), "FINGERPRINT")
}

// fingerprints lists the fingerprint tags of tags.
func fingerprints(tags map[string][]string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(tags)) {
		if fingerprint(k) {
			out = append(out, k)
		}
	}
	return out
}

// IdentifierTag is one identifier tag offered for a verification decision.
// Verified is the verification of these exact values that the saved approval
// carries. Check is agreeing evidence and Conflict contradicting evidence.
type IdentifierTag struct {
	Key, Family     string
	Values          []string
	Verified        *Verification
	Check, Conflict string
	Designated      string
}

// identifierMetadata is the outgoing snapshot, not necessarily the current
// source. Same-identity rebuilds and links keep the saved optional values.
func (j Job) identifierMetadata() Metadata {
	if j.Approved != nil && (j.State != "review" || !j.Fresh()) {
		return *j.Approved
	}
	return j.Proposed
}

// OptionalTag shows an unrecognized raw key in the outgoing snapshot beside
// the current source. Blocked explains why a whole-tag decision is unsafe.
type OptionalTag struct {
	IdentifierTag
	Imported []string
	Blocked  string
}

func designationBlock(key string) string {
	n := normalized(key)
	if slices.Contains(Core, n) {
		return "Required core fields cannot be classified or omitted here. Correct them in Review."
	}
	if lyricContentKey(key) || strings.Contains(n, "LYRIC") {
		return "Lyrics cannot be classified or omitted here: embedded text and the lyric sidecar must agree. A mixed lyric field needs review outside this whole-tag model."
	}
	if fingerprint(key) {
		return "Audio fingerprints are never embedded and cannot be verified as identifiers."
	}
	if strings.Contains(n, "COPYRIGHT") || strings.Contains(n, "LICENSE") || strings.Contains(n, "LICENCE") || n == "RIGHTS" || n == "TERMSOFUSE" || n == "WCOP" || n == "TCOP" {
		return "A rights field cannot be classified or omitted here: this model cannot separate an identifier from required rights information. Keep the field and resolve mixed content outside this whole-tag model."
	}
	return ""
}

// OptionalTags does not inspect values for identifier semantics. The exact
// key, not a normalized alias, is the scope of an administrator designation.
func (j Job) OptionalTags() []OptionalTag {
	m := j.identifierMetadata()
	identified := map[string]IdentifierTag{}
	for _, t := range j.IdentifierTags() {
		identified[t.Key] = t
	}
	var out []OptionalTag
	for _, k := range slices.Sorted(maps.Keys(m.Tags)) {
		if _, known := identifierFamily(k); known || slices.Contains(Core, normalized(k)) || fingerprint(k) || k == "LYRICS" {
			continue
		}
		t, ok := identified[k]
		if !ok {
			t = IdentifierTag{Key: k, Values: m.Tags[k]}
		}
		out = append(out, OptionalTag{IdentifierTag: t, Imported: j.Proposed.Tags[k], Blocked: designationBlock(k)})
	}
	return out
}

func (m Metadata) identifierFamily(key string) (family, bool) {
	if lyricContentKey(key) {
		return family{}, false
	}
	if f, ok := identifierFamily(key); ok {
		return f, true
	}
	if m.Designated[key] != "" {
		return family{name: "Administrator-designated " + m.Designated[key], group: "raw " + key}, true
	}
	return family{}, false
}

// designate adds or updates explicit decisions. Missing entries preserve the
// existing decision; they do not make a designated key unrecognized again.
func (m *Metadata) designate(chosen map[string]string) error {
	if e := m.checkLyricContent(); e != nil {
		return e
	}
	out := map[string]string{}
	maps.Copy(out, m.Designated)
	for _, k := range slices.Sorted(maps.Keys(chosen)) {
		if _, ok := m.Tags[k]; !ok {
			return fmt.Errorf("%s is not a raw tag of the outgoing metadata", k)
		}
		if reason := designationBlock(k); reason != "" {
			return fmt.Errorf("%s: %s", k, reason)
		}
		if _, known := identifierFamily(k); known {
			return fmt.Errorf("%s is already a recognized identifier; use its verification decision", k)
		}
		if chosen[k] != "identifier" && chosen[k] != "uncertain" {
			return fmt.Errorf("choose identifier or uncertain for %s", k)
		}
		out[k] = chosen[k]
	}
	m.Designated = out
	return nil
}

// checkLyricContent refuses contradictory saved decisions and old approvals
// whose former suffix filters could have omitted content. Do not reinterpret
// their output policy or erase their decisions during an unrelated edit.
func (m Metadata) checkLyricContent() error {
	for _, tag := range m.lyricPolicyTags() {
		if tag.Reason != "" {
			return safetyHold{fmt.Errorf("lyric content %s has a legacy identifier/fingerprint policy or decision; manual review is required before publication or identifier changes. Saved metadata, files and any journal are unchanged; use the separate lyric policy preview only after any pending journal is safely archived", tag.Key)}
		}
	}
	return nil
}

// withIdentifierMetadata supplies proposed decisions to the existing
// verification rules without changing the imported or approved snapshot.
func (j Job) withIdentifierMetadata(m Metadata) Job {
	if j.Approved != nil && (j.State != "review" || !j.Fresh()) {
		j.Approved = &m
	} else {
		j.Proposed = m
	}
	return j
}

// same compares two value sets of family f, ignoring case and surrounding
// space only for case-insensitive formats.
func (f family) same(a, b []string) bool {
	norm := func(v []string) []string {
		out := slices.Clone(v)
		for i, s := range out {
			if f.fold {
				out[i] = strings.ToLower(strings.TrimSpace(s))
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(norm(a), norm(b))
}

// IdentifierTags lists the identifier tags that the next decision covers: the
// imported tags of a fresh review, else the saved approval. A changed source
// whose own value differs, two tags of one family that differ, several values
// in a single family, and current MusicBrainz or AcoustID results for this
// source version that disagree are contradicting evidence.
func (j Job) IdentifierTags() []IdentifierTag {
	m := j.identifierMetadata()
	saved := j.Approved != nil && (j.State != "review" || !j.Fresh())
	families := func(tags map[string][]string) map[string][]string {
		out := map[string][]string{}
		for _, k := range slices.Sorted(maps.Keys(tags)) {
			if f, ok := m.identifierFamily(k); ok {
				out[f.group] = append(out[f.group], k)
			}
		}
		return out
	}
	ours, theirs := families(m.Tags), families(j.Proposed.Tags)
	var out []IdentifierTag
	for _, k := range slices.Sorted(maps.Keys(m.Tags)) {
		f, ok := m.identifierFamily(k)
		if !ok {
			continue
		}
		v := m.Tags[k]
		t := IdentifierTag{Key: k, Family: f.name, Values: v, Designated: m.Designated[k]}
		if c, ok := m.Verified[k]; ok && slices.Equal(c.Values, v) {
			t.Verified = &c
		}
		var conflicts []string
		for _, other := range ours[f.group] {
			if other != k && !f.same(m.Tags[other], v) {
				conflicts = append(conflicts, fmt.Sprintf("Tag %s of the same family holds %s.", other, strings.Join(m.Tags[other], "; ")))
			}
		}
		if f.single && len(v) > 1 && !f.same(v[:1], v) {
			conflicts = append(conflicts, fmt.Sprintf("It holds %d different values for one identifier.", len(v)))
		}
		// A changed source of a saved approval is evidence about the same identity.
		if saved && j.SourceHash != j.ApprovedSourceHash {
			for _, other := range theirs[f.group] {
				if !f.same(j.Proposed.Tags[other], v) {
					conflicts = append(conflicts, fmt.Sprintf("The new source holds %s in %s.", strings.Join(j.Proposed.Tags[other], "; "), other))
				}
			}
		}
		check, conflict := j.evidenceFor(f, v)
		t.Check, t.Conflict = check, strings.TrimSpace(strings.Join(append(conflicts, conflict), " "))
		out = append(out, t)
	}
	return out
}

// evidenceFor compares one identifier with the MusicBrainz and AcoustID
// results for the current source version, which apply only to the
// identifiers they were asked about.
func (j Job) evidenceFor(f family, v []string) (check, conflict string) {
	name := f.name
	if e := j.MusicBrainz; e != nil && !e.At.IsZero() && e.SourceHash == j.SourceHash {
		n := fmt.Sprintf("MusicBrainz check %d", e.Number)
		switch {
		case name == "MusicBrainz release" && f.same(v, []string{e.Release}):
			if e.Release == e.ReleaseID {
				check = n + " found this release."
			} else {
				conflict = fmt.Sprintf("%s returned release %s.", n, e.ReleaseID)
			}
		case name == "MusicBrainz release track" && f.same(v, []string{e.ReleaseTrack}):
			if e.Listed {
				check = fmt.Sprintf("%s lists this release track at disc %d, track %d.", n, e.Disc, e.Track)
			} else {
				conflict = n + " does not list this release track on the imported release."
			}
		case name == "MusicBrainz recording" && f.same(v, []string{e.Recording}) && e.Listed:
			if e.Recording == e.RecordingID {
				check = n + " links the imported release track to this recording."
			} else {
				conflict = fmt.Sprintf("%s links the imported release track to recording %s.", n, e.RecordingID)
			}
		}
	}
	if a := j.AcoustID; name == "MusicBrainz recording" && a != nil && !a.At.IsZero() && a.SourceHash == j.SourceHash {
		ids := a.Recordings()
		switch {
		case len(ids) == 0:
		case len(v) == 1 && slices.Contains(ids, strings.ToLower(strings.TrimSpace(v[0]))):
			check = strings.TrimSpace(check + fmt.Sprintf(" AcoustID returned this recording among %d; similar audio is not proof.", len(ids)))
		default:
			conflict = strings.TrimSpace(conflict + fmt.Sprintf(" AcoustID returned %d recording(s), and this identifier is not among them.", len(ids)))
		}
	}
	return check, conflict
}

// verify returns the verifications of the chosen tags; every other
// identifier is omitted from listening copies. A chosen tag needs written
// evidence unless the saved approval verified its exact values and nothing
// contradicts them. Values always come from the tags, never the request.
func verify(tags []IdentifierTag, chosen map[string]Verification) (map[string]Verification, error) {
	out := map[string]Verification{}
	for _, k := range slices.Sorted(maps.Keys(chosen)) {
		i := slices.IndexFunc(tags, func(t IdentifierTag) bool { return t.Key == k })
		if i < 0 {
			return nil, fmt.Errorf("%s is not an identifier tag of this metadata", k)
		}
		t, evidence := tags[i], strings.TrimSpace(chosen[k].Evidence)
		switch {
		case t.Designated == "uncertain":
			return nil, fmt.Errorf("%s is uncertain and must be omitted; designate it as an identifier before verifying its exact values", k)
		case t.Verified != nil && t.Conflict == "":
			out[k] = *t.Verified
			continue
		case evidence == "" && t.Conflict != "":
			return nil, fmt.Errorf("record how you resolved the conflicting evidence before verifying %s (%s)", k, t.Family)
		case evidence == "":
			return nil, fmt.Errorf("record the identifier evidence before verifying %s (%s)", k, t.Family)
		case len(evidence) > 2000:
			return nil, errors.New("identifier evidence can have up to 2000 characters")
		}
		check := t.Check
		if t.Conflict != "" {
			check = strings.TrimSpace("Conflicting evidence resolved by the administrator: " + t.Conflict + " " + t.Check)
		}
		out[k] = Verification{Values: t.Values, Evidence: evidence, Check: check}
	}
	return out, nil
}

// unverified lists the identifier tags of tags without a verification of
// their exact values in m.
func (m Metadata) unverified(tags map[string][]string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(tags)) {
		if _, ok := m.identifierFamily(k); ok {
			if c, ok := m.Verified[k]; m.Designated[k] == "uncertain" || !ok || !slices.Equal(c.Values, tags[k]) {
				out = append(out, k)
			}
		}
	}
	return out
}

// Unverified lists the identifier tags that listening copies omit.
func (m Metadata) Unverified() []string { return m.unverified(m.Tags) }

// Published is the tags written to a listening copy: all tags except
// fingerprints, uncertain tags and recognized or designated identifiers
// without a verification of their exact values. Publication checks the saved
// lyric-content policy before using this projection; it cannot repair legacy decisions.
func (m Metadata) Published() map[string][]string {
	out := maps.Clone(m.Tags)
	for _, k := range append(m.Unverified(), fingerprints(m.Tags)...) {
		delete(out, k)
	}
	return out
}

// mp3ReleaseTrackReadback applies only the observed TagLib MP3 spelling.
// The returned copy is used solely to check output; saved decisions stay exact.
func (m Metadata) mp3ReleaseTrackReadback() (Metadata, error) {
	// Only selected output tags can collide. Keep saved tags and decisions intact.
	m.Tags = m.Published()
	m.Verified = maps.Clone(m.Verified)
	for key := range m.Verified {
		if _, selected := m.Tags[key]; !selected {
			delete(m.Verified, key)
		}
	}
	const original = "MUSICBRAINZ RELEASE TRACK ID"
	const mapped = "MUSICBRAINZ_RELEASETRACKID"
	values, present := m.Tags[original]
	aliases := make(map[string]bool)
	for key := range m.Tags {
		if normalized(key) == normalized(original) {
			aliases[key] = true
		}
	}
	if len(aliases) > 1 {
		return m, safetyHold{fmt.Errorf("ambiguous MP3 release-track identifier keys: %s", strings.Join(slices.Sorted(maps.Keys(aliases)), ", "))}
	}
	if !present {
		return m, nil
	}
	v, verified := m.Verified[original]
	if !verified || strings.TrimSpace(v.Evidence) == "" || m.Designated[original] == "uncertain" || !slices.Equal(v.Values, values) {
		return m, nil
	}
	if len(values) != 1 {
		return m, safetyHold{errors.New("MP3 release-track identifier must contain exactly one verified value")}
	}
	m.Verified[mapped] = v
	return m, nil
}

// mp3ReleaseTrackTags refuses unexpected aliases in the observed MP3 output.
func (m Metadata) mp3ReleaseTrackTags(tags map[string][]string) error {
	const original = "MUSICBRAINZ RELEASE TRACK ID"
	const mapped = "MUSICBRAINZ_RELEASETRACKID"
	allowed := make(map[string]bool)
	for key := range m.Published() {
		if normalized(key) == normalized(original) {
			if key == original {
				key = mapped
			}
			allowed[key] = true
		}
	}
	for key := range tags {
		if normalized(key) == normalized(original) && !allowed[key] {
			return safetyHold{fmt.Errorf("ambiguous MP3 release-track read-back: %s", key)}
		}
	}
	return nil
}

// errUnverified holds a journal whose staged audio or identifier decisions
// need review before publication.
var errUnverified = safetyHold{errors.New("the publication journal needs identifier or fingerprint review")}

// stagedUnverified lists the tags of the staged audio of a journal, wherever
// an interrupted publication left it, that a listening copy must not hold:
// fingerprints, which no decision allows, and identifiers without a
// verification in m. Nothing is rewritten or discarded. TagLib reads only by
// name, so it inspects a private snapshot with the journal hash, never a path
// that can change after its check. Audio with no copy that matches the
// journal is refused, so publication cannot use bytes that were not checked.
func (s *Store) stagedUnverified(j Journal, m Metadata) ([]string, error) {
	return s.stagedMetadata(j, m, nil)
}

func (s *Store) stagedMetadata(j Journal, m Metadata, approval *Job) ([]string, error) {
	if e := m.checkLyricContent(); e != nil {
		return nil, e
	}
	dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), "check-")
	if e != nil {
		return nil, e
	}
	defer func() {
		// Remove only an empty directory. Unexpected entries remain for inspection.
		if err := os.Remove(dir); err != nil {
			logPrivateStagingRemoval("check", dir, err)
		}
	}()
	var out []string
	for _, f := range j.New {
		if ext := filepath.Ext(f.Path); ext == ".lrc" || ext == ".txt" {
			continue
		}
		checked := false
		var integrity, technical error
		for _, p := range []string{f.Stage, f.Path} {
			snapshot := filepath.Join(dir, "audio"+filepath.Ext(p))
			h, created, e := copySourceTracked(context.Background(), s.output, p, snapshot)
			var got Metadata
			if checked = e == nil && h == f.Hash; checked {
				got, e = inspectStaged(snapshot)
			}
			if created != nil {
				if err := removeCreated(snapshot, created); err != nil {
					logPrivateStagingRemoval("check", dir, err)
				}
			}
			if !checked {
				var hold safetyHold
				if e != nil && !errors.As(e, &hold) {
					technical = errors.Join(technical, e)
				} else {
					integrity = errors.Join(integrity, e)
				}
				continue
			}
			if e != nil {
				return nil, e
			}
			if m.CoverArt != nil {
				var identity *AcceptedRecordingIdentity
				if approval != nil {
					identity = approval.AcceptedRecordingIdentity
				}
				if err := checkArtworkEdition(m.CoverArt, m, identity); err != nil {
					return nil, safetyHold{err}
				}
			}
			if m.CoverArt != nil && (!coverArtEmbeddingAllowed(m.CoverArt) || m.ArtworkSHA256 != m.CoverArt.EmbedSHA256 || got.ArtworkSHA256 != m.CoverArt.EmbedSHA256 || got.ArtworkBytes != m.ArtworkBytes) {
				return nil, safetyHold{errors.New("staged artwork differs from the authorized artwork digest")}
			}
			if approval != nil && approval.Classical != nil {
				if err := checkMappedMetadata(*approval, got); err != nil {
					return nil, safetyHold{fmt.Errorf("staged classical metadata differs from approval: %w", err)}
				}
			}
			for _, k := range fingerprints(got.Tags) {
				out = append(out, k+" (audio fingerprint, never published)")
			}
			checkedMetadata := m
			if filepath.Ext(f.Path) == ".mp3" {
				// These checks report a reviewable hold, not an inspection failure.
				// Keep checking the hash-matched snapshot and all journal entries.
				if e = m.mp3ReleaseTrackTags(got.Tags); e != nil {
					out = append(out, e.Error())
				}
				checkedMetadata, e = m.mp3ReleaseTrackReadback()
				if e != nil {
					out = append(out, e.Error())
				}
			}
			// A decision verified after staging must be present in the staged copy;
			// otherwise a retry would publish without the approved identifier.
			published := m.Published()
			if approval != nil && approval.Work != nil && !slices.Equal(got.Tags["WORK"], published["WORK"]) {
				return nil, safetyHold{errors.New("staged WORK differs from the approved musical work or its output policy")}
			}
			for _, key := range slices.Sorted(maps.Keys(published)) {
				if _, ok := m.identifierFamily(key); !ok {
					continue
				}
				readKey := key
				if filepath.Ext(f.Path) == ".mp3" && key == "MUSICBRAINZ RELEASE TRACK ID" {
					readKey = "MUSICBRAINZ_RELEASETRACKID"
				}
				if actual, found := got.Tags[readKey]; !found || !slices.Equal(actual, published[key]) {
					out = append(out, key+" (approved value missing or different in staged audio)")
				}
			}
			out = append(out, checkedMetadata.unverified(got.Tags)...)
			break
		}
		if !checked {
			if technical != nil {
				return nil, fmt.Errorf("cannot check the staged audio of the publication journal %s: %w", f.Path, technical)
			}
			problem := fmt.Errorf("the staged audio of the publication journal changed or is missing: %s; no file was changed", f.Path)
			return nil, safetyHold{errors.Join(problem, integrity)}
		}
	}
	return out, nil
}

// inspectStaged reads the tags of a staged snapshot. A test replaces it to
// change journal paths during the inspection.
var inspectStaged = readMetadata

// CanVerify explains why the identifier decisions of an approved track cannot
// change outside review, or returns nil.
func (j Job) CanVerify() error {
	switch {
	case j.Approved == nil || j.ApprovedSourceHash != j.SourceHash:
		return errors.New("the current source has no saved approval; identifiers are decided with its approval in Review")
	case j.State != "published" && j.State != "held" && j.State != "failed":
		return errors.New("only published, held or failed tracks can change identifier decisions; reviews decide them with the approval, and queued or processing work must finish first")
	case len(j.IdentifierTags()) == 0 && len(j.OptionalTags()) == 0:
		return errors.New("the approved metadata has no tags to review")
	}
	return nil
}

// Verifiable reports whether CanVerify allows identifier decisions.
func (j Job) Verifiable() bool { return j.CanVerify() == nil }

// VerifyIdentifiers saves explicit decisions for the identifier tags of an
// approved track, such as one approved before identifier verification
// existed. chosen holds the verified tags with their evidence; every other
// identifier is omitted from later copies. designated adds or updates exact
// raw-key identifier or uncertain decisions. No file changes and nothing is
// queued: Rebuild applies the decisions, and a held publication journal
// continues with Check and retry only once its staged copy is fully verified.
func (s *Store) VerifyIdentifiers(id int64, rev int, chosen map[string]Verification, designated map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, e := s.getWithBody(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; reload before deciding its identifiers")
	}
	if e = j.CanVerify(); e != nil {
		return e
	}
	m := *j.Approved
	if e = m.designate(designated); e != nil {
		return e
	}
	tags := j.withIdentifierMetadata(m).IdentifierTags()
	verified, e := verify(tags, chosen)
	if e != nil {
		return e
	}
	m.Verified = verified
	jobs, e := s.list()
	if e != nil {
		return e
	}
	if e = checkRelease(jobs, j, m); e != nil {
		return e
	}
	j.Approved = &m
	j.Warning = m.Warnings()
	j.Message = fmt.Sprintf("Identifier decisions saved: %d verified, %d omitted from later listening copies.", len(verified), len(tags)-len(verified))
	if j.Pending == nil {
		j.Message += " The published copy is unchanged; Rebuild applies these decisions."
		return s.save(&j)
	}
	held, e := s.stagedUnverified(*j.Pending, m)
	if e != nil {
		return e
	}
	if held != nil {
		j.Message += fmt.Sprintf(" The publication journal stays held: %s. Review the identifier decisions; a missing approved value needs Archive held journal, then Rebuild.", strings.Join(held, ", "))
	} else {
		j.Message += " The staged copy passed the identifier and fingerprint checks; select Check and retry to finish publication."
	}
	if _, e = checkRawPendingJournal(s.db, j.ID, body); e != nil {
		return e
	}
	return s.saveIfBody(&j, body)
}
