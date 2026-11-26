package flow

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

func TestMP3JournalOtherReleaseTrackKey(t *testing.T) {
	const key = "MUSICBRAINZ-RELEASETRACKID"
	for _, tc := range []struct {
		name                                                          string
		exchanged, selected, present, omittedAlias, mapped, different bool
	}{
		{name: "missing staged", selected: true},
		{name: "missing exchanged", selected: true, exchanged: true},
		{name: "exact staged", selected: true, present: true},
		{name: "exact with omitted alias", selected: true, present: true, omittedAlias: true},
		{name: "mapped is not exact", selected: true, present: true, mapped: true},
		{name: "different value", selected: true, present: true, different: true},
		{name: "omitted staged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen, j := mp3ReviewJournal(t, false, false)
			defer func() { s.Close() }()
			src := filepath.Join(s.InputPath, j.Source)
			m := metadata()
			m.Tags[key] = []string{idTrack}
			if tc.omittedAlias {
				m.Tags["MUSICBRAINZ RELEASE TRACK ID"] = []string{idRecording}
			}
			if err := taglib.WriteTags(src, m.Tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			var err error
			j.SourceHash, err = fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			j.ApprovedSourceHash = j.SourceHash
			j.Approved = &m
			j.Proposed = m
			if tc.present {
				staged := filepath.Join(s.OutputPath, j.Pending.New[0].Stage)
				stageKey := key
				if tc.mapped {
					stageKey = "MUSICBRAINZ_RELEASETRACKID"
				}
				stageValue := idTrack
				if tc.different {
					stageValue = idRecording
				}
				stagedTags := metadata().Tags
				stagedTags[stageKey] = []string{stageValue}
				if err := taglib.WriteTags(staged, stagedTags, taglib.Clear); err != nil {
					t.Fatal(err)
				}
				got, err := taglib.ReadTags(staged)
				if err != nil || !reflect.DeepEqual(got[stageKey], []string{stageValue}) {
					t.Fatalf("synthetic exact key: %v %v", got, err)
				}
				j.Pending.New[0].Hash, err = rootHash(s.output, j.Pending.New[0].Stage)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if tc.exchanged {
				if err := move(s.output, j.Pending.New[0].Stage, j.Pending.New[0].Path, unix.RENAME_EXCHANGE); err != nil {
					t.Fatal(err)
				}
			}
			files := recoveryFiles(t, s)
			chosen := map[string]Verification{}
			if tc.selected {
				chosen[key] = Verification{Evidence: "Synthetic release evidence"}
			}
			if err := s.VerifyIdentifiers(j.ID, j.Revision, chosen, nil); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			approved := *j.Approved
			if tc.selected {
				decision := approved.Verified[key]
				if !reflect.DeepEqual(decision.Values, []string{idTrack}) || decision.Evidence != "Synthetic release evidence" || (tc.omittedAlias && !strings.Contains(decision.Check, "Conflicting evidence resolved by the administrator")) {
					t.Fatalf("verification not retained: %+v", decision)
				}
			}
			raw := recoveryBody(t, s, j.ID)
			pending := pendingJSON(t, raw)
			_, _, _, _ = s.JournalRecovery(j.ID)
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("preview changed raw job or files")
			}
			if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
				t.Fatal(err)
			}
			if err := s.SetSettings(0, false); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if tc.selected && (!tc.present || tc.mapped || tc.different) {
				if j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, key+" (approved value missing") {
					t.Fatalf("missing approved identifier published or not explained: %s %s", j.State, j.Message)
				}
				if pendingJSON(t, recoveryBody(t, s, j.ID)) != pending || !reflect.DeepEqual(*j.Approved, approved) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("hold changed journal, decision, source or output")
				}
				raw = recoveryBody(t, s, j.ID)
				if err := s.SetSettings(0, true); err != nil {
					t.Fatal(err)
				}
				_, tags, blocked, err := s.JournalRecovery(j.ID)
				if err != nil || (tc.exchanged && blocked == nil) || (!tc.exchanged && (blocked != nil || len(tags) == 0)) {
					t.Fatalf("review: tags=%v blocked=%v error=%v", tags, blocked, err)
				}
				if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("held review changed raw job or files")
				}
			} else {
				if j.State != "published" || j.Pending != nil {
					t.Fatalf("recovery: %s %s", j.State, j.Message)
				}
				if !reflect.DeepEqual(*j.Approved, approved) {
					t.Fatal("recovery changed approval")
				}
			}
		})
	}
}
