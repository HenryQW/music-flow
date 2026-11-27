package flow

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

const (
	idRelease   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	idGroup     = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	idTrack     = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	idRecording = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
)

// audio returns the bytes of a one-second synthetic M4A file with tags.
func audio(t *testing.T, tags map[string][]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "audio.m4a")
	if _, e := tool(context.Background(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", p); e != nil {
		t.Fatal(e)
	}
	if e := taglib.WriteTags(p, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

// published reads back the tags of a job's published audio.
func published(t *testing.T, s *Store, j Job) map[string][]string {
	t.Helper()
	got, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if e != nil {
		t.Fatal(e)
	}
	return got.Tags
}

// keyOf names the tag key of an identifier family as TagLib read it.
func keyOf(t *testing.T, j Job, family string) string {
	t.Helper()
	for _, tag := range j.IdentifierTags() {
		if tag.Family == family {
			return tag.Key
		}
	}
	t.Fatalf("no %s identifier in %v", family, j.Proposed.Tags)
	return ""
}

// Imported identifiers reach a listening copy only through an explicit
// verification of each one. TagLib's spellings in FLAC, MP3 and M4A sources
// are recognized, and release group, release, release track, recording and
// other identifiers stay distinct.
func TestIdentifierVerificationPerTag(t *testing.T) {
	for _, ext := range []string{"flac", "mp3", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, ext)
			tags := metadata().Tags
			for k, v := range map[string]string{"MUSICBRAINZ_ALBUMID": idRelease, "MUSICBRAINZ_RELEASEGROUPID": idGroup, "MusicBrainz Release Track Id": idTrack,
				"musicbrainz_trackid": idRecording, "isrc": "TWA000000001", "UPC": "4710000000001", "Catalog #": "CAT-001", "DISCOGS_RELEASE_ID": "123",
				"Acoustid Fingerprint": "AQAAsynthetic", "MusicMagic Fingerprint": "synthetic"} {
				tags[k] = []string{v}
			}
			if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			before, e := fileHash(src)
			if e != nil {
				t.Fatal(e)
			}
			if _, e := s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			fp := fingerprints(j.Proposed.Tags)
			if len(fp) == 0 || !strings.Contains(j.Warning, "fingerprint tags are never written") {
				t.Fatalf("fingerprint tags not read or reported: %v %q", j.Proposed.Tags, j.Warning)
			}
			families := map[string]string{}
			for _, tag := range j.IdentifierTags() {
				if tag.Conflict != "" || tag.Verified != nil {
					t.Fatalf("%s: conflict %q or verification without a decision", tag.Key, tag.Conflict)
				}
				families[tag.Family] = strings.Join(tag.Values, ";")
			}
			want := map[string]string{"MusicBrainz release": idRelease, "MusicBrainz release group": idGroup, "MusicBrainz release track": idTrack, "MusicBrainz recording": idRecording,
				"ISRC recording code": "TWA000000001", "Barcode": "4710000000001", "Catalogue number": "CAT-001", "Other identifier": "123"}
			if !maps.Equal(families, want) {
				t.Fatalf("identifier families: %v", families)
			}
			isrc, recording := keyOf(t, j, "ISRC recording code"), keyOf(t, j, "MusicBrainz recording")
			// The approval note does not verify an identifier; each needs its own evidence.
			m := j.Proposed
			m.Verified = map[string]Verification{recording: {}}
			if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e == nil || !strings.Contains(e.Error(), "identifier evidence") {
				t.Fatal("verified an identifier without evidence:", e)
			}
			m.Verified = map[string]Verification{fp[0]: {Evidence: "Fingerprint"}}
			if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e == nil || !strings.Contains(e.Error(), "not an identifier tag") {
				t.Fatal("a fingerprint was offered as an identifier:", e)
			}
			m.Verified = map[string]Verification{isrc: {Evidence: "Sleeve lists the ISRC"}, recording: {Evidence: "MusicBrainz release page"}}
			if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			if j = runJob(t, s); j.State != "published" {
				t.Fatalf("%s: %s", j.State, j.Message)
			}
			got := published(t, s, j)
			for _, tag := range j.IdentifierTags() {
				if tag.Key != isrc && tag.Key != recording && got[tag.Key] != nil {
					t.Fatalf("omitted identifier %s was published: %v", tag.Key, got[tag.Key])
				}
			}
			if got[isrc][0] != "TWA000000001" || got[recording][0] != idRecording {
				t.Fatalf("verified identifiers changed: %v", got)
			}
			if fingerprints(got) != nil || !slices.Equal(fingerprints(j.Approved.Tags), fp) {
				t.Fatalf("fingerprint published or removed from the saved approval: %v", got)
			}
			if after, e := fileHash(src); e != nil || after != before {
				t.Fatal("source changed:", e)
			}
			for _, tag := range j.IdentifierTags() {
				if !slices.Equal(j.Approved.Tags[tag.Key], tag.Values) {
					t.Fatal("an omitted identifier was removed from the saved approval")
				}
			}
		})
	}
}

// identifierGapTags are synthetic work/name codes and catalogue addresses.
// Expected keys are explicit so a missed family cannot hide an output leak.
func identifierGapTags() map[string][]string {
	return map[string][]string{
		"ISWC": {"T-034.524.680-1"}, "ISNI": {"0000 0001 2149 1740"},
		"SPOTIFY_URI": {"spotify:track:AbC123"}, "SPOTIFY_TRACK_URI": {"spotify:track:AbC123"},
		"SPOTIFY_ALBUM_URI": {"spotify:album:DeF456"}, "SPOTIFY_ARTIST_URI": {"spotify:artist:GhI789"},
		"SPOTIFY_TRACK_URL":   {"https://open.spotify.com/track/AbC123"},
		"SPOTIFY_ALBUM_URL":   {"https://open.spotify.com/album/DeF456"},
		"SPOTIFY_ARTIST_URL":  {"https://open.spotify.com/artist/GhI789"},
		"DISCOGS_RELEASE_URL": {"https://www.discogs.com/release/123"},
		"DISCOGS_MASTER_URL":  {"https://www.discogs.com/master/456"},
		"DISCOGS_ARTIST_URL":  {"https://www.discogs.com/artist/789"},
		"DISCOGS_LABEL_URL":   {"https://www.discogs.com/label/234"},
	}
}

// Actual native tag reads, approval and publication cover omission by default
// and both choices per key. Descriptive addresses are not identifier tags.
func TestIdentifierCataloguePublication(t *testing.T) {
	for _, ext := range []string{"flac", "mp3", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, ext)
			ids := identifierGapTags()
			// TagLib uppercases these names but keeps spaces in all three formats.
			for alias, key := range map[string]string{"IS WC": "ISWC", "IS NI": "ISNI", "SPOTIFY TRACK URI": "SPOTIFY_TRACK_URI", "DISCOGS RELEASE URL": "DISCOGS_RELEASE_URL"} {
				ids[alias] = ids[key]
			}
			controls := map[string][]string{
				"URL": {"https://example.invalid/notes"}, "LICENSE": {"https://example.invalid/license"},
				"COPYRIGHTURL": {"https://example.invalid/copyright"}, "ARTISTWEBPAGE": {"https://example.invalid/artist"},
				"COMMENT": {"spotify:track:AbC123 is unstructured text"},
			}
			tags := metadata().Tags
			maps.Copy(tags, ids)
			maps.Copy(tags, controls)
			if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			before, e := fileHash(src)
			if e != nil {
				t.Fatal(e)
			}
			if _, e := s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			listed := map[string]string{}
			for _, tag := range j.IdentifierTags() {
				if !slices.Equal(tag.Values, ids[tag.Key]) || tag.Conflict != "" || tag.Check != "" || tag.Verified != nil {
					t.Fatalf("unexpected identifier decision: %+v", tag)
				}
				listed[tag.Key] = tag.Family
			}
			if len(listed) != len(ids) || listed["ISWC"] != "ISWC work code" || listed["ISNI"] != "ISNI public identity" || listed["IS WC"] != listed["ISWC"] || listed["IS NI"] != listed["ISNI"] {
				t.Fatalf("missing or incorrect identifier families: %v", listed)
			}
			for k, v := range ids {
				if listed[k] == "" || !slices.Equal(j.Proposed.Tags[k], v) {
					t.Fatalf("native source tag %s was lost: %v", k, j.Proposed.Tags[k])
				}
			}
			if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release material", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			for phase := 0; phase < 3; phase++ {
				chosen := map[string]Verification{}
				if phase > 0 {
					for i, k := range slices.Sorted(maps.Keys(ids)) {
						if i%2 == phase-1 {
							chosen[k] = Verification{Evidence: "Synthetic catalogue evidence"}
						}
					}
					if e := s.VerifyIdentifiers(j.ID, j.Revision, chosen, nil); e != nil {
						t.Fatal(e)
					}
					j = mustJob(t, s)
					if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
						t.Fatal(e)
					}
				}
				s.Close()
				s = reopen()
				if j = runJob(t, s); j.State != "published" {
					t.Fatalf("phase %d: %s: %s", phase, j.State, j.Message)
				}
				got := published(t, s, j)
				for k, v := range ids {
					_, verified := chosen[k]
					if verified && !slices.Equal(got[k], v) || !verified && got[k] != nil {
						t.Fatalf("phase %d, %s verified=%v: published %v", phase, k, verified, got[k])
					}
				}
				for k, v := range controls {
					if !slices.Equal(got[k], v) {
						t.Fatalf("descriptive tag %s changed: %v", k, got[k])
					}
				}
				if !reflect.DeepEqual(j.Approved.Tags, j.Proposed.Tags) || len(j.Approved.Verified) != len(chosen) {
					t.Fatal("saved tags or separate identifier choices changed")
				}
			}
			if after, e := fileHash(src); e != nil || after != before {
				t.Fatal("source changed:", e)
			}
		})
	}
}

// Changed exact values lose verification; address case changes are conflicts.
// Bare identifiers, address forms and entity types are never equated.
func TestIdentifierCatalogueChanges(t *testing.T) {
	for k, values := range identifierGapTags() {
		t.Run(k, func(t *testing.T) {
			m := Metadata{Tags: map[string][]string{k: values}, Verified: map[string]Verification{k: {Values: values, Evidence: "Original evidence"}}}
			changed := values[0] + "1"
			if strings.Contains(k, "SPOTIFY") {
				changed = strings.ToLower(values[0])
			} else if strings.Contains(k, "DISCOGS") {
				changed = strings.Replace(values[0], "discogs", "Discogs", 1)
			}
			j := Job{State: "review", SourceHash: "new", ApprovedSourceHash: "old", Approved: &m, Proposed: Metadata{Tags: map[string][]string{k: {changed}}}}
			tag := j.IdentifierTags()[0]
			if tag.Conflict == "" || tag.Check != "" {
				t.Fatalf("changed value not reported: %+v", tag)
			}
			if _, e := verify(j.IdentifierTags(), map[string]Verification{k: {}}); e == nil {
				t.Fatal("changed value kept its verification without resolution")
			}
			m.Tags[k] = []string{changed}
			if got := m.Published(); got[k] != nil {
				t.Fatalf("stale exact-value verification published %s: %v", k, got[k])
			}
		})
	}
	m := Metadata{Tags: map[string][]string{
		"SPOTIFY_TRACK_ID": {"AbC123"}, "SPOTIFY_TRACK_URI": {"spotify:track:Different"},
		"SPOTIFY_URI": {"spotify:track:Another"}, "SPOTIFY_TRACK_URL": {"https://open.spotify.com/track/Other"},
		"SPOTIFY_ALBUM_URI": {"spotify:album:Album"}, "DISCOGS_RELEASE_ID": {"123"}, "DISCOGS_RELEASE_URL": {"https://www.discogs.com/release/456"},
	}}
	j := Job{State: "review", Proposed: m}
	for _, tag := range j.IdentifierTags() {
		if tag.Conflict != "" || tag.Check != "" {
			t.Fatalf("inferred provider equivalence: %+v", tag)
		}
	}
	// Only spelling aliases of the same address form conflict with each other.
	m.Tags["Spotify Track Uri"] = []string{"spotify:track:different"}
	for _, tag := range j.IdentifierTags() {
		want := tag.Key == "SPOTIFY_TRACK_URI" || tag.Key == "Spotify Track Uri"
		if (tag.Conflict != "") != want {
			t.Fatalf("case-sensitive alias conflict: %+v", tag)
		}
	}
}

// Contradicting evidence offers no carried verification and needs written
// resolution; agreeing MusicBrainz and AcoustID results verify nothing.
func TestIdentifierConflictsNeedResolution(t *testing.T) {
	now := time.Now()
	j := Job{State: "review", SourceHash: "v1", Proposed: Metadata{Tags: map[string][]string{
		"MUSICBRAINZ_ALBUMID": {idRelease}, "MUSICBRAINZ ALBUM ID": {idGroup}, "MUSICBRAINZ_RELEASETRACKID": {idTrack},
		"MUSICBRAINZ_TRACKID": {idRecording}, "BARCODE": {"1", "2"}, "ISRC": {"A", "B"}}}}
	j.MusicBrainz = &Evidence{Number: 1, SourceHash: "v1", At: now, Identifiers: Identifiers{Release: idRelease, ReleaseTrack: idTrack, Recording: idRecording}, ReleaseID: idRelease}
	j.AcoustID = &Fingerprint{SourceHash: "v1", At: now, Results: []Match{{Recordings: []string{idGroup}}}}
	conflicts := map[string]bool{}
	for _, tag := range j.IdentifierTags() {
		conflicts[tag.Key] = tag.Conflict != ""
	}
	want := map[string]bool{"MUSICBRAINZ_ALBUMID": true, "MUSICBRAINZ ALBUM ID": true, "MUSICBRAINZ_RELEASETRACKID": true, "MUSICBRAINZ_TRACKID": true, "BARCODE": true, "ISRC": false}
	if !maps.Equal(conflicts, want) {
		t.Fatalf("conflicts: %v", conflicts)
	}
	if _, e := verify(j.IdentifierTags(), map[string]Verification{"MUSICBRAINZ_TRACKID": {}}); e == nil || !strings.Contains(e.Error(), "resolved") {
		t.Fatal("contradicted identifier verified without resolution:", e)
	}
	v, e := verify(j.IdentifierTags(), map[string]Verification{"MUSICBRAINZ_TRACKID": {Evidence: "Release material"}})
	if e != nil || !strings.HasPrefix(v["MUSICBRAINZ_TRACKID"].Check, "Conflicting evidence resolved") || len(v) != 1 {
		t.Fatalf("resolution not recorded: %v %v", v, e)
	}
	// Agreement is evidence only.
	j.Proposed.Tags = map[string][]string{"MUSICBRAINZ_TRACKID": {idRecording}}
	j.MusicBrainz.Listed, j.MusicBrainz.RecordingID = true, idRecording
	j.AcoustID.Results[0].Recordings = []string{idRecording}
	tag := j.IdentifierTags()[0]
	if tag.Conflict != "" || !strings.Contains(tag.Check, "MusicBrainz check 1") || !strings.Contains(tag.Check, "AcoustID") {
		t.Fatalf("agreeing evidence: %+v", tag)
	}
	if v, e = verify(j.IdentifierTags(), nil); e != nil || len(v) != 0 || j.Proposed.Published()["MUSICBRAINZ_TRACKID"] != nil {
		t.Fatal("agreeing evidence verified an identifier")
	}
}

// Alternate spellings of one unknown identifier family are one family, and
// only case-insensitive formats ignore case: UUIDs and ISRC codes, not
// MusicBrainz disc identifiers or unknown identifiers such as Spotify's.
func TestIdentifierAliasesAndCase(t *testing.T) {
	conflicts := func(j Job) map[string]bool {
		out := map[string]bool{}
		for _, tag := range j.IdentifierTags() {
			out[tag.Key] = tag.Conflict != ""
		}
		return out
	}
	j := Job{State: "review", SourceHash: "v1", Proposed: Metadata{Tags: map[string][]string{
		"DISCOGS_RELEASE_ID": {"123"}, "Discogs Release Id": {"124"}, "SPOTIFY_ID": {"4uLU6hMCjMI75M1A2tKUQC"}, "Spotify ID": {"4ulu6hmcjmi75m1a2tkuqc"},
		"MUSICBRAINZ_DISCID": {"lwHl8fGzJyLXQR33ug60E8jhf4k-"}, "MusicBrainz Disc Id": {"LWHL8FGZJYLXQR33UG60E8JHF4K-"},
		"MUSICBRAINZ_ALBUMID": {idRelease}, "MusicBrainz Album Id": {strings.ToUpper(idRelease)}, "ISRC": {"TWA000000001"}, "TSRC": {"twa000000001"}}}}
	want := map[string]bool{"DISCOGS_RELEASE_ID": true, "Discogs Release Id": true, "SPOTIFY_ID": true, "Spotify ID": true, "MUSICBRAINZ_DISCID": true, "MusicBrainz Disc Id": true,
		"MUSICBRAINZ_ALBUMID": false, "MusicBrainz Album Id": false, "ISRC": false, "TSRC": false}
	if got := conflicts(j); !maps.Equal(got, want) {
		t.Fatalf("conflicts: %v", got)
	}
	for _, tag := range j.IdentifierTags() {
		if tag.Key == "Discogs Release Id" && (tag.Family != "Other identifier" || tag.Values[0] != "124") {
			t.Fatalf("original key or value lost: %+v", tag)
		}
	}
	// A case-only change in a changed source contradicts a carried
	// verification of a case-sensitive identifier only.
	saved := Metadata{Tags: map[string][]string{"MUSICBRAINZ_DISCID": {"lwHl8fGzJyLXQR33ug60E8jhf4k-"}, "MUSICBRAINZ_TRACKID": {idRecording}}}
	saved.Verified = map[string]Verification{"MUSICBRAINZ_DISCID": {Values: saved.Tags["MUSICBRAINZ_DISCID"]}, "MUSICBRAINZ_TRACKID": {Values: saved.Tags["MUSICBRAINZ_TRACKID"]}}
	j = Job{State: "review", SourceHash: "v2", ApprovedSourceHash: "v1", Approved: &saved, Proposed: Metadata{Tags: map[string][]string{
		"MUSICBRAINZ_DISCID": {"LWHL8FGZJYLXQR33UG60E8JHF4K-"}, "MUSICBRAINZ_TRACKID": {strings.ToUpper(idRecording)}}}}
	if got := conflicts(j); !maps.Equal(got, map[string]bool{"MUSICBRAINZ_DISCID": true, "MUSICBRAINZ_TRACKID": false}) {
		t.Fatalf("case-only changes: %v", got)
	}
	if _, e := verify(j.IdentifierTags(), map[string]Verification{"MUSICBRAINZ_DISCID": {}}); e == nil {
		t.Fatal("a case-changed disc identifier kept its verification silently")
	}
	if v, e := verify(j.IdentifierTags(), map[string]Verification{"MUSICBRAINZ_TRACKID": {}}); e != nil || v["MUSICBRAINZ_TRACKID"].Values[0] != idRecording {
		t.Fatalf("UUID verification not carried: %v %v", v, e)
	}
}

// A generic approval, like one saved before identifier verification, omits
// every identifier but keeps it saved. Verification afterwards applies at a
// rebuild, carries to a confirmed same identity without new evidence, and a
// contradicting linked source needs an explicit decision.
func TestIdentifierVerificationLifecycle(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	tags := metadata().Tags
	tags["MUSICBRAINZ_TRACKID"], tags["ISRC"] = []string{idRecording}, []string{"TWA000000001"}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Release material", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if got := published(t, s, j); got["MUSICBRAINZ_TRACKID"] != nil || got["ISRC"] != nil || !strings.Contains(j.Warning, "ISRC, MUSICBRAINZ_TRACKID") {
		t.Fatalf("unverified identifiers published or not reported: %v %q", got, j.Warning)
	}
	if e := s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"MUSICBRAINZ_TRACKID": {}}, nil); e == nil {
		t.Fatal("verified without evidence")
	}
	if e := s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"MUSICBRAINZ_TRACKID": {Evidence: "MusicBrainz release page"}}, nil); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.State != "published" || !strings.Contains(j.Message, "Rebuild applies") {
		t.Fatalf("decision changed the published copy: %s %s", j.State, j.Message)
	}
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if got := published(t, s, j); got["MUSICBRAINZ_TRACKID"][0] != idRecording || got["ISRC"] != nil || j.Approved.Value("ISRC") == "" {
		t.Fatalf("rebuild after verification: %v", got)
	}
	// A changed source confirmed as the same identity carries the verification.
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	tags["COMMENT"] = []string{"upgrade"}
	if e = taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	m := *j.Approved
	m.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {}}
	if e = s.Approve(j.ID, j.Revision, m, "Same release", true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); j.Approved.Verified["MUSICBRAINZ_TRACKID"].Evidence != "MusicBrainz release page" || published(t, s, j)["MUSICBRAINZ_TRACKID"] == nil {
		t.Fatalf("same-identity verification not carried: %v", j.Approved.Verified)
	}
	// A linked source whose recording identifier disagrees needs a decision.
	upgrade := filepath.Join(filepath.Dir(src), "03 Track (upgrade).flac")
	if e = os.WriteFile(upgrade, data, 0600); e != nil {
		t.Fatal(e)
	}
	tags["MUSICBRAINZ_TRACKID"] = []string{idTrack}
	if e = taglib.WriteTags(upgrade, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.List()
	linked := jobs[0]
	if e = s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Same recording and edition"); e != nil {
		t.Fatal(e)
	}
	linked, _ = s.Get(linked.ID)
	if tag := linked.IdentifierTags()[1]; tag.Key != "MUSICBRAINZ_TRACKID" || tag.Verified == nil || !strings.Contains(tag.Conflict, idTrack) {
		t.Fatalf("linked conflict not shown: %+v", tag)
	}
	m = *linked.Approved
	m.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {}}
	if e = s.Approve(linked.ID, linked.Revision, m, "Same recording", true, false, false, true, linked.Profile); e == nil || !strings.Contains(e.Error(), "resolved") {
		t.Fatal("contradicted verification carried silently:", e)
	}
	m.Verified = nil
	if e = s.Approve(linked.ID, linked.Revision, m, "Same recording", true, false, false, true, linked.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal(e)
	}
	if linked, _ = s.Get(linked.ID); linked.State != "published" || published(t, s, linked)["MUSICBRAINZ_TRACKID"] != nil {
		t.Fatalf("omitted identifier published: %s", linked.Message)
	}
}

// A journal staged before identifier verification is held, never rewritten,
// discarded or published, until its staged identifiers are verified,
// whether or not its audio was already exchanged into the library.
func TestStagedJournalWithUnverifiedIdentifiers(t *testing.T) {
	for _, c := range []struct {
		name                            string
		exchanged, fingerprint, changed bool
	}{{name: "staged"}, {name: "exchanged", exchanged: true},
		{name: "staged-fingerprint", fingerprint: true}, {name: "exchanged-fingerprint", exchanged: true, fingerprint: true},
		{name: "staged-changed-address", changed: true}, {name: "exchanged-changed-address", exchanged: true, changed: true}} {
		exchanged := c.exchanged
		t.Run(c.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			write := func(p, v string) string {
				t.Helper()
				if e := s.output.MkdirAll(filepath.Dir(p), 0700); e != nil {
					t.Fatal(e)
				}
				if e := s.output.WriteFile(p, []byte(v), 0600); e != nil {
					t.Fatal(e)
				}
				h, e := rootHash(s.output, p)
				if e != nil {
					t.Fatal(e)
				}
				return h
			}
			m := metadata()
			ids := identifierGapTags()
			ids["MUSICBRAINZ_ALBUMID"] = []string{idRelease}
			maps.Copy(m.Tags, ids)
			m.Tags["URL"] = []string{"https://example.invalid/notes"}
			chosen := map[string]Verification{}
			for k, v := range ids {
				chosen[k] = Verification{Values: v, Evidence: "Release material"}
			}
			if c.fingerprint {
				// A fingerprint stays held even when every identifier is verified.
				m.Tags["Acoustid Fingerprint"] = []string{"AQAAsynthetic"}
				m.Verified = chosen
			}
			staged := maps.Clone(m.Tags)
			if c.changed {
				staged["SPOTIFY_TRACK_URI"] = []string{strings.ToLower(ids["SPOTIFY_TRACK_URI"][0])}
			}
			old := []OwnedFile{{Path: "library/track.m4a", Hash: write("library/track.m4a", "old audio")}}
			next := []NewFile{{"library/track.m4a", write(".staging/job/audio.m4a", audio(t, staged)), ".staging/job/audio.m4a"}}
			journal := Journal{Old: old, New: next, Directory: ".staging/job"}
			const sourceName, sourceBytes = "track.flac", "approved synthetic source"
			if e := s.input.WriteFile(sourceName, []byte(sourceBytes), 0600); e != nil {
				t.Fatal(e)
			}
			sourceHash := digestText(sourceBytes)
			j := Job{Source: sourceName, SourceHash: sourceHash, ApprovedSourceHash: sourceHash, State: "active", Approved: &m, Owned: old, Pending: &journal}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			if exchanged {
				if e := move(s.output, next[0].Stage, next[0].Path, unix.RENAME_EXCHANGE); e != nil {
					t.Fatal(e)
				}
			}
			unchanged := func() {
				t.Helper()
				files := []OwnedFile{{Path: next[0].Stage, Hash: next[0].Hash}, {Path: old[0].Path, Hash: old[0].Hash}}
				if exchanged {
					files = []OwnedFile{{Path: next[0].Path, Hash: next[0].Hash}, {Path: next[0].Stage, Hash: old[0].Hash}}
				}
				if e := checkOwned(s.output, files); e != nil {
					t.Fatal("held journal changed files:", e)
				}
			}
			s.Close()
			s = reopen()
			if j = runJob(t, s); j.State != "held" || j.Pending == nil {
				t.Fatalf("unverified staged identifier not held: %s %s", j.State, j.Message)
			}
			if !c.fingerprint {
				for k := range ids {
					if !strings.Contains(j.Message, k) {
						t.Fatalf("journal did not report unverified %s: %s", k, j.Message)
					}
				}
			}
			unchanged()
			if c.fingerprint {
				if !strings.Contains(j.Message, "(audio fingerprint, never published)") {
					t.Fatalf("fingerprint hold not explained: %s", j.Message)
				}
				if e := s.VerifyIdentifiers(j.ID, j.Revision, chosen, nil); e != nil {
					t.Fatal(e)
				}
				if j = mustJob(t, s); !strings.Contains(j.Message, "stays held") || !slices.Equal(fingerprints(j.Approved.Tags), []string{"Acoustid Fingerprint"}) {
					t.Fatalf("verification released a fingerprint or dropped saved metadata: %s", j.Message)
				}
				if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
					t.Fatal(e)
				}
				if j = runJob(t, s); j.State != "held" || j.Pending == nil {
					t.Fatalf("staged fingerprint published: %s", j.Message)
				}
				unchanged()
				return
			}
			// Omitting the identifier keeps the hold.
			if e := s.VerifyIdentifiers(j.ID, j.Revision, nil, nil); e != nil {
				t.Fatal(e)
			}
			if j = mustJob(t, s); j.State != "held" || !strings.Contains(j.Message, "stays held") {
				t.Fatalf("omission: %s", j.Message)
			}
			if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			if j = runJob(t, s); j.State != "held" || j.Pending == nil {
				t.Fatalf("omitted identifier published: %s", j.Message)
			}
			unchanged()
			// Verifying a code does not verify the other codes or addresses.
			if e := s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"ISWC": chosen["ISWC"]}, nil); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			if j = runJob(t, s); j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, "SPOTIFY_TRACK_URI") {
				t.Fatalf("partial verification released journal: %s", j.Message)
			}
			unchanged()
			if e := s.VerifyIdentifiers(j.ID, j.Revision, chosen, nil); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if !reflect.DeepEqual(j.Approved.Tags, m.Tags) {
				t.Fatal("journal recovery changed saved tags")
			}
			if c.changed {
				if j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, "SPOTIFY_TRACK_URI") {
					t.Fatalf("different address case passed exact verification: %s", j.Message)
				}
				unchanged()
				return
			}
			if j.State != "published" || j.Pending != nil {
				t.Fatalf("verified journal not published: %s", j.Message)
			}
			got := published(t, s, j)
			for k, v := range staged {
				if !slices.Equal(got[k], v) {
					t.Fatalf("journal changed %s: %v", k, got[k])
				}
			}
		})
	}
}

// TagLib reads by name, so a staged path can be exchanged between its hash
// check and the tag inspection. The inspection sees the journal's bytes, and
// clean tags swapped in for that moment cannot release the hold.
func TestStagedIdentifierCheckIgnoresSwappedPath(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	write := func(p, v string) string {
		t.Helper()
		if e := s.output.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := s.output.WriteFile(p, []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
		h, e := rootHash(s.output, p)
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	m := metadata()
	clean := audio(t, m.Tags)
	m.Tags["MUSICBRAINZ_ALBUMID"] = []string{idRelease}
	old := []OwnedFile{{Path: "library/track.m4a", Hash: write("library/track.m4a", "old audio")}}
	next := []NewFile{{"library/track.m4a", write(".staging/job/audio.m4a", audio(t, m.Tags)), ".staging/job/audio.m4a"}}
	write(".staging/job/clean.m4a", clean)
	j := Job{Source: "track.flac", SourceHash: "v1", ApprovedSourceHash: "v1", State: "active", Approved: &m, Owned: old, Pending: &Journal{Old: old, New: next, Directory: ".staging/job"}}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	swap := func() {
		if e := move(s.output, next[0].Stage, ".staging/job/clean.m4a", unix.RENAME_EXCHANGE); e != nil {
			t.Fatal(e)
		}
	}
	defer func(f func(string) (Metadata, error)) { inspectStaged = f }(inspectStaged)
	swaps := 0
	inspectStaged = func(p string) (Metadata, error) {
		swaps++
		swap()
		defer swap()
		return readMetadata(p)
	}
	if j = runJob(t, s); swaps != 1 || j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, "MUSICBRAINZ_ALBUMID") {
		t.Fatalf("swapped tags released the hold: swaps=%d %s %s", swaps, j.State, j.Message)
	}
	if e := checkOwned(s.output, []OwnedFile{{Path: next[0].Stage, Hash: next[0].Hash}, old[0]}); e != nil {
		t.Fatal("held journal changed files:", e)
	}
	// Audio without a copy that matches the journal is refused, not left
	// for a later exchange to publish unchecked.
	if e := s.output.Remove(next[0].Stage); e != nil {
		t.Fatal(e)
	}
	if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); swaps != 1 || j.State != "held" || !strings.Contains(j.Message, "staged audio of the publication journal changed or is missing") {
		t.Fatalf("unchecked staged audio not held: %s %s", j.State, j.Message)
	}
	if e := checkOwned(s.output, old); e != nil {
		t.Fatal(e)
	}
}
