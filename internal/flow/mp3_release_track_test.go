package flow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

func TestMP3VerifiedReleaseTrackPublication(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	tags := metadata().Tags
	tags["MUSICBRAINZ RELEASE TRACK ID"] = []string{idTrack}
	if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	before, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetSettings(1, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	m := j.Proposed
	m.Verified = map[string]Verification{"MUSICBRAINZ RELEASE TRACK ID": {Evidence: "Synthetic release evidence"}}
	if err = s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatalf("publication %s: %s", j.State, j.Message)
	}
	got, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got["MUSICBRAINZ_RELEASETRACKID"], []string{idTrack}) {
		t.Fatalf("read-back: %v", got)
	}
	if !slices.Equal(j.Approved.Verified["MUSICBRAINZ RELEASE TRACK ID"].Values, []string{idTrack}) {
		t.Fatal("verification changed")
	}
	after, err := fileHash(src)
	if err != nil || before != after {
		t.Fatal("source changed", err)
	}
}

func TestMP3ReleaseTrackJournalRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                                                                                               string
		values                                                                                             []string
		verified, alias, bothVerified, duplicate, changed, exchanged, noEvidence, staleDecision, canonical bool
	}{
		{name: "verified", verified: true},
		{name: "unverified"},
		{name: "changed", verified: true, changed: true},
		{name: "alias", verified: true, alias: true},
		{name: "selected aliases", verified: true, alias: true, bothVerified: true},
		{name: "duplicate", verified: true, duplicate: true},
		{name: "verified exchanged", verified: true, exchanged: true},
		{name: "unverified exchanged", exchanged: true},
		{name: "missing evidence", verified: true, noEvidence: true},
		{name: "stale alias decision", verified: true, staleDecision: true},
		{name: "canonical duplicate", verified: true, canonical: true, values: []string{idTrack, idTrack}},
		{name: "canonical resolved conflict exchanged", verified: true, canonical: true, exchanged: true, values: []string{idTrack, idRecording}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "mp3")
			sourcePath, err := filepath.Rel(s.InputPath, src)
			if err != nil {
				t.Fatal(err)
			}
			key := "MUSICBRAINZ RELEASE TRACK ID"
			values := []string{idTrack}
			if tc.canonical {
				key = "MUSICBRAINZ_RELEASETRACKID"
				values = tc.values
			}
			stagedTags := metadata().Tags
			stagedTags[key] = values
			if tc.changed {
				stagedTags[key] = []string{idRecording}
			}
			if err := taglib.WriteTags(src, stagedTags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			sourceHash, err := rootHash(s.input, sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			m := metadata()
			m.Tags[key] = slices.Clone(values)
			if tc.duplicate {
				m.Tags[key] = []string{idTrack, idTrack}
			}
			if tc.alias {
				m.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{idTrack}
			}
			if tc.verified {
				evidence := "Synthetic evidence"
				if tc.noEvidence {
					evidence = ""
				}
				m.Verified = map[string]Verification{key: {Values: slices.Clone(m.Tags[key]), Evidence: evidence}}
				if tc.staleDecision || tc.bothVerified {
					m.Verified["MUSICBRAINZ_RELEASETRACKID"] = Verification{Values: []string{idTrack}, Evidence: evidence}
				}
			}
			if err := s.output.MkdirAll("library", 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.output.MkdirAll(".staging/job", 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.output.WriteFile("library/track.mp3", []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.output.WriteFile(".staging/job/audio.mp3", data, 0600); err != nil {
				t.Fatal(err)
			}
			oldHash, err := rootHash(s.output, "library/track.mp3")
			if err != nil {
				t.Fatal(err)
			}
			newHash, err := rootHash(s.output, ".staging/job/audio.mp3")
			if err != nil {
				t.Fatal(err)
			}
			old := []OwnedFile{{Path: "library/track.mp3", Hash: oldHash}}
			journal := Journal{Old: old, New: []NewFile{{"library/track.mp3", newHash, ".staging/job/audio.mp3"}}, Directory: ".staging/job"}
			j := Job{Source: sourcePath, SourceHash: sourceHash, ApprovedSourceHash: sourceHash, State: "active", Approved: &m, Owned: old, Pending: &journal}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			pendingBytes := func() string {
				t.Helper()
				var raw string
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var body map[string]json.RawMessage
				if err := json.Unmarshal([]byte(raw), &body); err != nil {
					t.Fatal(err)
				}
				return string(body["Pending"])
			}
			beforeJournal := pendingBytes()
			if beforeJournal == "" || beforeJournal == "null" {
				t.Fatal("journal bytes missing")
			}
			if tc.exchanged {
				if err := move(s.output, ".staging/job/audio.mp3", "library/track.mp3", unix.RENAME_EXCHANGE); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if tc.name == "verified" || tc.name == "verified exchanged" || (tc.alias && !tc.bothVerified) || tc.staleDecision || tc.canonical {
				if j.State != "published" || j.Pending != nil {
					t.Fatalf("recovery: %s %s", j.State, j.Message)
				}
				got := published(t, s, j)
				if !slices.Equal(got["MUSICBRAINZ_RELEASETRACKID"], values) {
					t.Fatalf("read-back: %v", got)
				}
				if !reflect.DeepEqual(j.Approved.Verified, m.Verified) {
					t.Fatalf("verification changed: %+v", j.Approved.Verified)
				}
			} else {
				if j.State != "held" || j.Pending == nil || !reflect.DeepEqual(*j.Pending, journal) {
					t.Fatalf("journal not held: %s %s", j.State, j.Message)
				}
				if after := pendingBytes(); after != beforeJournal {
					t.Fatalf("journal bytes changed: %s", after)
				}
				files := []OwnedFile{{Path: "library/track.mp3", Hash: oldHash}, {Path: ".staging/job/audio.mp3", Hash: newHash}}
				if tc.exchanged {
					files = []OwnedFile{{Path: "library/track.mp3", Hash: newHash}, {Path: ".staging/job/audio.mp3", Hash: oldHash}}
				}
				if err := checkOwned(s.output, files); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestMP3ReleaseTrackApprovalRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, originalKey, aliasKey string
		values, alias               []string
		verify, verifyAlias         bool
	}{
		{name: "unverified", values: []string{idTrack}},
		{name: "duplicate", values: []string{idTrack, idTrack}, verify: true},
		{name: "mixed", values: []string{idTrack, idRecording}, verify: true},
		{name: "same alias unverified", values: []string{idTrack}, alias: []string{idTrack}, verify: true},
		{name: "conflicting alias unverified", values: []string{idTrack}, alias: []string{idRecording}, verify: true},
		{name: "same alias verified", values: []string{idTrack}, alias: []string{idTrack}, verify: true, verifyAlias: true},
		{name: "conflicting alias verified", values: []string{idTrack}, alias: []string{idRecording}, verify: true, verifyAlias: true},
		{name: "other alias with spaced key", values: []string{idTrack}, alias: []string{idTrack}, aliasKey: "MUSICBRAINZ-RELEASETRACKID", verify: true},
		{name: "other alias with canonical key", values: []string{idTrack}, alias: []string{idTrack}, originalKey: "MUSICBRAINZ_RELEASETRACKID", aliasKey: "MUSICBRAINZ-RELEASETRACKID", verify: true},
		{name: "two unsupported aliases", values: []string{idTrack}, alias: []string{idRecording}, originalKey: "MUSICBRAINZ-RELEASETRACKID", aliasKey: "MUSICBRAINZ.RELEASETRACKID", verify: true, verifyAlias: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			originalKey, aliasKey := tc.originalKey, tc.aliasKey
			if originalKey == "" {
				originalKey = "MUSICBRAINZ RELEASE TRACK ID"
			}
			if aliasKey == "" {
				aliasKey = "MUSICBRAINZ_RELEASETRACKID"
			}
			tags := metadata().Tags
			tags[originalKey] = tc.values
			if tc.alias != nil {
				tags[aliasKey] = tc.alias
			}
			if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			before, err := fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetSettings(1, false); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if !slices.Equal(j.Proposed.Tags[originalKey], tc.values) {
				t.Fatalf("source values: %v", j.Proposed.Tags)
			}
			if tc.alias != nil && !slices.Equal(j.Proposed.Tags[aliasKey], tc.alias) {
				t.Fatalf("source alias: %v", j.Proposed.Tags)
			}
			m := j.Proposed
			if tc.verify {
				m.Verified = map[string]Verification{originalKey: {}}
				if err := s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err == nil {
					t.Fatal("verification without evidence accepted")
				}
				m.Verified[originalKey] = Verification{Evidence: "Synthetic release evidence"}
				if tc.verifyAlias {
					m.Verified[aliasKey] = Verification{Evidence: "Synthetic alias evidence"}
				}
			}
			if err := s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if tc.name == "unverified" || (tc.alias != nil && tc.verify && !tc.verifyAlias) {
				if j.State != "published" {
					t.Fatalf("unverified omission: %s %s", j.State, j.Message)
				}
				got := published(t, s, j)
				if tc.verify && !slices.Equal(got["MUSICBRAINZ_RELEASETRACKID"], tc.values) {
					t.Fatalf("verified identifier missing: %v", got)
				}
				if !tc.verify && got["MUSICBRAINZ_RELEASETRACKID"] != nil {
					t.Fatalf("unverified identifier published: %v", got)
				}
			} else if j.State != "held" || len(j.Owned) != 0 {
				t.Fatalf("ambiguous values were not held: %s %s", j.State, j.Message)
			}
			after, err := fileHash(src)
			if err != nil || before != after {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestMP3MappedSourceIdentifier(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "mp3")
	tags := metadata().Tags
	tags["MUSICBRAINZ_RELEASETRACKID"] = []string{idTrack}
	if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	before, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	m := j.Proposed
	m.Verified = map[string]Verification{"MUSICBRAINZ_RELEASETRACKID": {Evidence: "Synthetic release evidence"}}
	if err := s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatalf("publication: %s %s", j.State, j.Message)
	}
	if got := published(t, s, j); !slices.Equal(got["MUSICBRAINZ_RELEASETRACKID"], []string{idTrack}) {
		t.Fatalf("read-back: %v", got)
	}
	after, err := fileHash(src)
	if err != nil || before != after {
		t.Fatal("source changed", err)
	}
}

func TestMP3CanonicalReleaseTrackMultipleValues(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
	}{
		{name: "duplicate", values: []string{idTrack, idTrack}},
		{name: "resolved conflict", values: []string{idTrack, idRecording}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			tags := metadata().Tags
			tags["MUSICBRAINZ_RELEASETRACKID"] = tc.values
			if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			before, err := fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetSettings(1, false); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			m := j.Proposed
			if !slices.Equal(m.Tags["MUSICBRAINZ_RELEASETRACKID"], tc.values) {
				t.Fatalf("source values: %v", m.Tags)
			}
			m.Verified = map[string]Verification{"MUSICBRAINZ_RELEASETRACKID": {Evidence: "Synthetic conflict resolution"}}
			if err := s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatalf("publication: %s %s", j.State, j.Message)
			}
			if got := published(t, s, j); !slices.Equal(got["MUSICBRAINZ_RELEASETRACKID"], tc.values) {
				t.Fatalf("read-back: %v", got)
			}
			verification := j.Approved.Verified["MUSICBRAINZ_RELEASETRACKID"]
			if !slices.Equal(verification.Values, tc.values) || verification.Evidence != "Synthetic conflict resolution" {
				t.Fatalf("verification changed: %+v", verification)
			}
			if tc.name == "resolved conflict" && !strings.Contains(verification.Check, "Conflicting evidence resolved by the administrator") {
				t.Fatalf("resolution missing: %+v", verification)
			}
			after, err := fileHash(src)
			if err != nil || before != after {
				t.Fatal("source changed", err)
			}
		})
	}
}
