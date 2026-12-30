package flow

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Allow for provider pacing across both catalogues, including all paired script variants.
const autoMatchTimeout = 10 * time.Minute

// Six title and artist variants per credit, two providers, plus identity checks.
const maxAutoMatchAttempts = 6*autoMatchArtistLimit*2 + 12

// autoMatchIdentifiers reads current source tags, including incomplete tuples.
// Conflicting aliases cannot supply identity evidence.
func autoMatchIdentifiers(m Metadata) (Identifiers, error) {
	var ids Identifiers
	seen := map[string]bool{}
	for key, values := range m.Tags {
		family, ok := identifierFamily(key)
		if !ok {
			continue
		}
		var dst *string
		switch family.group {
		case "MusicBrainz release":
			dst = &ids.Release
		case "MusicBrainz release track":
			dst = &ids.ReleaseTrack
		case "MusicBrainz recording":
			dst = &ids.Recording
		default:
			continue
		}
		switch strings.ToUpper(key) {
		case "MUSICBRAINZ_ALBUMID", "MUSICBRAINZ ALBUM ID", "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ RELEASE TRACK ID", "MUSICBRAINZ_TRACKID", "MUSICBRAINZ TRACK ID":
		default:
			return Identifiers{}, errors.New("ambiguous imported MusicBrainz identifier alias")
		}
		if seen[family.group] || len(values) != 1 {
			return Identifiers{}, errors.New("duplicate or ambiguous imported MusicBrainz identifiers")
		}
		seen[family.group] = true
		*dst = strings.ToLower(strings.TrimSpace(values[0]))
		if !mbid.MatchString(*dst) {
			return Identifiers{}, errors.New("invalid imported MusicBrainz identifier")
		}
	}
	return ids, nil
}

// autoMatchAudio compares the confident recordings of the fingerprint with the
// imported recording identifier, which can be empty. An answer with no
// confident recording is no contradiction, because the AcoustID coverage is
// partial. More than one confident recording can agree with the imported one, but
// identifies no recording: only the release layout can then confirm it.
func autoMatchAudio(f *Fingerprint, imported string) (id, reason string, blocked bool) {
	if f.Failure != "" {
		return "", "the current fingerprint lookup failed: " + f.Failure, true
	}
	var ids, weak []string
	for _, match := range f.Results {
		if math.IsNaN(match.Score) || math.IsInf(match.Score, 0) || match.Score < 0 || match.Score > 1 {
			return "", "the fingerprint returned an invalid score", true
		}
		if match.Score < automationMinScore {
			for _, id := range match.Recordings {
				if id = strings.ToLower(id); mbid.MatchString(id) {
					// Round down, so that no weak score looks like a confident one.
					weak = append(weak, fmt.Sprintf("%s (score %.3f)", id, math.Floor(match.Score*1000)/1000))
				}
			}
			continue
		}
		for _, raw := range match.Recordings {
			id := strings.ToLower(raw)
			if !mbid.MatchString(id) {
				return "", "the fingerprint returned an invalid recording identifier", true
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	found := strings.Join(ids, ", ")
	switch {
	case len(ids) == 0 && len(weak) > 0:
		names := strings.Join(weak[:min(len(weak), 5)], ", ")
		if len(weak) > 5 {
			names += fmt.Sprintf(" and %d more", len(weak)-5)
		}
		return "", "the fingerprint has no confident recording match, only weaker ones: " + names + "; this does not contradict other evidence", false
	case len(ids) == 0:
		return "", "the fingerprint has no confident recording match; this does not contradict other evidence", false
	case len(ids) == 1 && (imported == "" || imported == ids[0]):
		return ids[0], "the fingerprint supports recording " + found, false
	case len(ids) == 1:
		return ids[0], "the fingerprint contradicts the imported recording identifier " + imported + ": it supports recording " + found, true
	case slices.Contains(ids, imported):
		return "", fmt.Sprintf("the fingerprint supports %d recordings, and the imported recording %s is one of them; this agrees with other evidence, but identifies no recording", len(ids), imported), false
	case imported == "":
		return "", "the fingerprint has multiple confident recording matches: " + found, true
	default:
		return "", "the fingerprint contradicts the imported recording identifier " + imported + ": it has multiple confident recording matches: " + found, true
	}
}

func autoMatchCatalogue(j Job, ids Identifiers, e Evidence) string {
	if e.ReleaseID != ids.Release || !e.Listed || e.RecordingID != ids.Recording {
		return "the release, release track and recording do not agree"
	}
	if !e.TitleStructure || e.Media < 1 || e.Media > maxLayoutMedia {
		return "the release layout is incomplete or ambiguous"
	}
	r := mbRelease{}
	r.Media = slices.Grow(r.Media, e.Media)[:e.Media]
	p := LayoutPosition{Disc: e.Disc, Track: e.Track, Tracks: e.Tracks}
	for _, check := range partialIdentifierChecks(j, r, p, e.Millis) {
		if check.Result != "agrees" {
			return fmt.Sprintf("%s %s: source %q, catalogue %q", check.Name, check.Result, check.Ours, check.Theirs)
		}
	}
	return "release track and recording agree at the imported position and duration"
}

// autoMatchFingerprint preserves the caller's provider boundary through the
// audio snapshot and the request. It retains no fingerprint or job evidence.
func (s *Store) autoMatchFingerprint(ctx context.Context, j Job) (*Fingerprint, error) {
	parent, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return nil, err
	}
	for _, path := range []string{s.InputPath, s.OutputPath} {
		root, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		if rel, err := filepath.Rel(root, parent); err != nil || filepath.IsLocal(rel) {
			return nil, errors.New("the fingerprint temporary directory must be outside the media roots")
		}
	}
	seconds, fingerprint, err := s.fingerprintSource(ctx, j, parent)
	if err != nil {
		return nil, err
	}
	if err := checkProviderRequest(ctx); err != nil {
		return nil, err
	}
	duration := int(math.Round(seconds))
	matches, err := s.AcoustID.Lookup(ctx, duration, fingerprint)
	if err != nil {
		return nil, err
	}
	return &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Seconds: duration, Results: matches}, nil
}

// identifyAutoMatch returns discovery evidence only. The caller owns scheduling
// and persistence; this stage never changes a job, fields or publication.
func (s *Store) identifyAutoMatch(ctx context.Context, j Job) (AutoMatchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, autoMatchTimeout)
	defer cancel()
	done, err := s.metadataJob(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return AutoMatchResult{}, ctx.Err()
		}
		return AutoMatchResult{}, err
	}
	defer done()
	var attempts []string
	witness, err := s.automationFileWitness(j.Source)
	if err != nil {
		return AutoMatchResult{}, err
	}
	hash, info, err := scanHash(ctx, s.input, j.Source)
	if err != nil {
		return AutoMatchResult{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if j.SourceHash == "" || hash != j.SourceHash || !ok || fileWitness(info, st) != witness {
		return AutoMatchResult{Status: "retry", Summary: "The source changed since its last scan."}, nil
	}
	previousCheck, _ := ctx.Value(providerRequestCheckKey{}).(func() error)
	checkSource := func() error {
		if previousCheck != nil {
			if err := previousCheck(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := s.automationFileWitness(j.Source)
		if err != nil {
			return err
		}
		if current != witness {
			return errors.New("the source changed during automatic matching")
		}
		return nil
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, checkSource)
	ids, idsErr := autoMatchIdentifiers(j.matchFields(j.Proposed))
	blocked := idsErr != nil
	if idsErr != nil {
		attempts = append(attempts, "Embedded identifiers: "+idsErr.Error())
	}
	catalogueOK := false
	var catalogue *Evidence // the release of the embedded identifiers, once it agrees
	providerFailed := false
	if idsErr == nil && ids.Release != "" && ids.ReleaseTrack != "" && ids.Recording != "" {
		var e Evidence
		if saved := j.MusicBrainz; saved != nil && saved.SourceHash == j.SourceHash && !saved.At.IsZero() && saved.Failure == "" && saved.Identifiers == ids {
			e = *saved
		} else {
			r, err := s.MusicBrainz.Release(ctx, ids.Release, false)
			if err != nil {
				var provider *ProviderError
				if !errors.As(err, &provider) {
					return AutoMatchResult{}, err
				}
				providerFailed = true
				attempts = append(attempts, "MusicBrainz release lookup: "+clip(err.Error()))
			} else {
				e = evidence(r, ids)
			}
		}
		if e.ReleaseID != "" {
			reason := autoMatchCatalogue(j, ids, e)
			catalogueOK = reason == "release track and recording agree at the imported position and duration"
			attempts = append(attempts, "Embedded tuple: "+reason)
			if catalogueOK {
				catalogue = &e
			} else {
				blocked = true
			}
		}
	} else if idsErr == nil {
		attempts = append(attempts, "Embedded identifiers: the release, release track and recording tuple is incomplete")
	}
	var audioID string
	audioAvailable := !j.fingerprintExcluded() && currentFingerprint(j)
	f := j.AcoustID
	if !j.fingerprintExcluded() && !audioAvailable && f != nil {
		attempts = append(attempts, "The saved fingerprint is missing or belongs to a different source version.")
		if s.AcoustID == nil || !s.AcoustID.Ready() {
			blocked = true
		}
	}
	if !j.fingerprintExcluded() && (!audioAvailable || f.Failure != "") && s.AcoustID != nil && s.AcoustID.Ready() {
		audioAvailable = false
		f, err = s.autoMatchFingerprint(ctx, j)
		if err != nil {
			var provider *ProviderError
			if !errors.As(err, &provider) {
				return AutoMatchResult{}, err
			}
			providerFailed = true
			attempts = append(attempts, "Fingerprint lookup: "+clip(err.Error()))
		} else {
			audioAvailable = true
		}
	}
	if audioAvailable {
		var reason string
		var audioBlocks bool
		audioID, reason, audioBlocks = autoMatchAudio(f, ids.Recording)
		attempts = append(attempts, "AcoustID: "+clip(reason))
		blocked = blocked || audioBlocks
	}
	if err := checkSource(); err != nil {
		return AutoMatchResult{}, err
	}
	if !blocked && !providerFailed && (catalogueOK || audioID != "") {
		id := audioID
		if id == "" {
			id = ids.Recording
		}
		song, err := s.matchedSong(ctx, j, id, catalogue)
		if err != nil {
			var provider *ProviderError
			if !errors.As(err, &provider) {
				return AutoMatchResult{}, err
			}
			// Without its names nobody can see a match with a wrong singer.
			return AutoMatchResult{Status: "retry", Summary: "Recording " + id + " matched, but its title and artist could not be read: " + clip(err.Error()), Attempts: attempts}, nil
		}
		if err := checkSource(); err != nil {
			return AutoMatchResult{}, err
		}
		if song.Partial != "" {
			attempts = append(attempts, "MusicBrainz recording: "+song.Partial)
		}
		return AutoMatchResult{Status: "matched", Summary: "Recording " + id + " matched; the edition remains unverified.", Attempts: attempts, Candidates: []string{"MusicBrainz:" + id}, Song: song}, nil
	}
	result, err := s.searchAutoMatch(ctx, j)
	result.Attempts = append(attempts, result.Attempts...)
	if err != nil {
		return result, err
	}
	if err := checkSource(); err != nil {
		return result, err
	}
	var independentIDs []string
	if audioID != "" {
		independentIDs = append(independentIDs, audioID)
	}
	if catalogueOK && !slices.Contains(independentIDs, ids.Recording) {
		independentIDs = append(independentIDs, ids.Recording)
	}
	var recordingCandidates []string
	for _, candidate := range result.Candidates {
		if strings.HasPrefix(candidate, "MusicBrainz:") {
			recordingCandidates = append(recordingCandidates, strings.TrimPrefix(candidate, "MusicBrainz:"))
		}
	}
	for _, independentID := range independentIDs {
		if len(recordingCandidates) > 0 {
			if slices.Contains(recordingCandidates, independentID) {
				result.Attempts = append(result.Attempts, "Text search includes the independently supported recording "+independentID+".")
			} else {
				result.Attempts = append(result.Attempts, "Text search recording candidates do not include the independently supported recording "+independentID+".")
			}
		}
	}
	// Text candidates remain observations unless a unique independent ID agrees.
	// A contradiction or failed evidence check always needs review.
	if result.Status == "matched" {
		result.Status = "exhausted"
		result.Summary = "Text candidates need recording identity review; the edition remains unverified."
	}
	if providerFailed && result.Status == "exhausted" {
		result.Status = "retry"
		result.Summary = "Identity evidence could not be checked; the provider request can be retried."
	}
	return result, nil
}
