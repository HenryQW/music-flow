package flow

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestGenreCorrectionExactIndependentReplacement(t *testing.T) {
	for _, before := range [][]string{nil, {"Pop", "Rock; literal", "流行"}} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := linkPair(t, s)
			if before != nil {
				j.Approved.Tags["GENRE"] = before
			}
			j.Approved.Tags["CUSTOM"] = []string{"", "Keep exact"}
			j.Roles = map[string]RoleChoice{"COMPOSER": {Note: "Independent role"}}
			j.Work = &WorkChoice{Note: "Independent work"}
			j.TrackCorrections = map[string]TrackCorrection{"TITLE": {Values: j.Approved.Tags["TITLE"], Note: "Original credits"}}
			j.Refresh, j.LyricRefresh, j.RelationshipPreview = &Refresh{Number: 2}, &LyricChoice{}, &RelationshipPreview{}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			want := j
			want.Approved = new(Metadata)
			*want.Approved = *j.Approved
			want.Approved.Tags = cloneTags(j.Approved.Tags)
			want.FieldSources = maps.Clone(j.FieldSources)
			files := recoveryFiles(t, s)
			note := "My descriptive listening judgement <independent of credits>"
			values := []string{"Classical"}
			if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": values}, note, true, true); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			c := got.TrackCorrections["GENRE"]
			if !slices.Equal(c.Before, before) || !slices.Equal(c.Values, values) || c.Source != j.Source || c.SourceHash != j.SourceHash || c.Note != note || c.At.IsZero() {
				t.Fatal("lost exact genre evidence", c)
			}
			want.Approved.Tags["GENRE"], want.FieldSources["GENRE"] = values, "manual"
			want.Warning = want.Approved.Warnings()
			want.TrackCorrections = maps.Clone(j.TrackCorrections)
			want.TrackCorrections["GENRE"] = c
			want.State, want.Revision, want.Message = "queued", got.Revision, got.Message
			want.Refresh, want.LyricRefresh, want.RelationshipPreview = nil, nil, nil
			if got.Revision != j.Revision+1 || !reflect.DeepEqual(want, got) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("genre correction changed collateral data or files")
			}
			h, err := s.History(j.ID)
			if err != nil || !strings.HasPrefix(h[len(h)-1].Message, "Direct correction approved: GENRE.") || strings.Contains(h[len(h)-1].Message, note) {
				t.Fatal("missing atomic generic History", err)
			}
		})
	}
}

func TestGenreCorrectionRefusalsAndAtomicRollback(t *testing.T) {
	for _, reason := range []string{"consent", "identity", "note", "long-note", "invalid-note", "stale", "source", "missing-source", "output", "missing-output", "unowned", "no-approval", "approval", "approval-note", "hash", "review", "queued", "active", "held", "failed", "skipped", "replaced", "journal", "mixed-title", "mixed-artist", "unchanged", "empty-set", "multi-value", "empty", "blank", "padded", "unicode-padding", "newline", "carriage-return", "tab", "control", "invalid-unicode", "overlong", "alias", "ambiguous-alias", "source-alias", "designation", "uncertain", "designation-alias", "verified", "verified-alias", "field-source-alias", "job-limit", "current-preview-limit", "job-save", "history-save", "edition-unknown", "edition-nested-unknown"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := linkPair(t, s)
			tags := map[string][]string{"GENRE": {"New literal; genre / 描述"}}
			note, identity, consent := "Independent descriptive judgement", true, true
			switch reason {
			case "consent":
				consent = false
			case "identity":
				identity = false
			case "note":
				note = " \n "
			case "long-note":
				note = strings.Repeat("x", 2001)
			case "invalid-note":
				note = string([]byte{0xff})
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-source":
				if err := os.Remove(filepath.Join(s.InputPath, j.Source)); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := s.output.WriteFile(j.Owned[0].Path, []byte("external"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-output":
				if err := s.output.Remove(j.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
			case "unowned":
				j.Owned = nil
			case "no-approval":
				j.Approved = nil
			case "approval":
				j.ApprovedSourceHash = "previous"
			case "approval-note":
				j.ApprovalNote = " "
			case "hash":
				j.SourceHash, j.ApprovedSourceHash = "", ""
			case "review", "queued", "active", "held", "failed", "skipped", "replaced":
				j.State = reason
			case "journal":
				j.Pending = &Journal{Directory: ".staging/keep"}
			case "mixed-title":
				tags["TITLE"] = []string{"New title"}
			case "mixed-artist":
				tags["ARTIST"] = []string{"New artist"}
			case "unchanged":
				j.Approved.Tags["GENRE"] = tags["GENRE"]
			case "empty-set":
				tags["GENRE"] = nil
			case "multi-value":
				tags["GENRE"] = []string{"One", "Two"}
			case "empty":
				tags["GENRE"] = []string{""}
			case "blank":
				tags["GENRE"] = []string{" "}
			case "padded":
				tags["GENRE"] = []string{" padded"}
			case "unicode-padding":
				tags["GENRE"] = []string{"padded\u2003"}
			case "newline":
				tags["GENRE"] = []string{"first\nsecond"}
			case "carriage-return":
				tags["GENRE"] = []string{"first\rsecond"}
			case "tab":
				tags["GENRE"] = []string{"tab\tvalue"}
			case "control":
				tags["GENRE"] = []string{"bad\x00value"}
			case "invalid-unicode":
				tags["GENRE"] = []string{string([]byte{0xff})}
			case "overlong":
				tags["GENRE"] = []string{strings.Repeat("x", 65537)}
			case "alias":
				j.Approved.Tags["Genre"] = []string{"Do not erase"}
			case "ambiguous-alias":
				j.Approved.Tags["GENRE"], j.Approved.Tags["G E_N-R.E"] = []string{"One"}, []string{"Other"}
			case "source-alias":
				j.Proposed.Tags["Genre"] = []string{"New source alias"}
			case "designation", "uncertain":
				j.Approved.Designated = map[string]string{"GENRE": "uncertain"}
				if reason == "designation" {
					j.Approved.Designated["GENRE"] = "identifier"
				}
			case "designation-alias":
				j.Approved.Designated = map[string]string{"Genre": "uncertain"}
			case "verified", "verified-alias":
				key := "GENRE"
				if reason == "verified-alias" {
					key = "Genre"
				}
				j.Approved.Tags[key] = []string{"Keep"}
				j.Approved.Verified[key] = Verification{Values: []string{"Keep"}, Evidence: "Independent identifier"}
			case "field-source-alias":
				j.FieldSources["Genre"] = "manual"
			case "edition-unknown", "edition-nested-unknown":
				j.AcceptedEditionReuse = &AcceptedEditionReuse{}
			}
			j.Refresh, j.LyricRefresh = &Refresh{Number: 3}, &LyricChoice{}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if reason == "job-limit" || reason == "current-preview-limit" {
				path := "$.DraftNote"
				if reason == "current-preview-limit" {
					path = "$.Refresh.Failure"
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,?,?) WHERE id=?", path, strings.Repeat("x", MaxInitialRecordBytes), j.ID); err != nil {
					t.Fatal(err)
				}
			}
			if reason == "edition-unknown" || reason == "edition-nested-unknown" {
				path := "$.FutureEvidence"
				if reason == "edition-nested-unknown" {
					path = "$.AcceptedEditionReuse.FutureEvidence"
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,?,json(?)) WHERE id=?", path, `{"keep":["exact",1]}`, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			if reason == "job-save" || reason == "history-save" {
				op, table := "UPDATE", "jobs"
				if reason == "history-save" {
					op, table = "INSERT", "history"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_genre BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'synthetic genre failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
			}
			rev := j.Revision
			if reason == "stale" {
				rev--
			}
			before, files, queue := initialRawState(t, s), recoveryFiles(t, s), maps.Clone(s.queued)
			err := s.CorrectTrack(j.ID, rev, tags, note, identity, consent)
			if err == nil {
				t.Fatal("unsafe genre correction accepted")
			}
			if (reason == "job-limit" || reason == "current-preview-limit") && !strings.Contains(err.Error(), "current track artist-credit observation job exceeds 524288 encoded bytes") {
				t.Fatal("did not reach current record capacity refusal", err)
			}
			if strings.HasSuffix(reason, "-save") && !strings.Contains(err.Error(), "synthetic genre failure") {
				t.Fatal("did not reach failed write", err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || !reflect.DeepEqual(queue, s.queued) {
				t.Fatal("refusal changed records, History, previews, queue or files", err)
			}
		})
	}
}

func TestGenreCorrectionNativePublicationAndIdentityBoundaries(t *testing.T) {
	for _, profile := range []int{0, 1} {
		t.Run(Profiles[profile].Format, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			cover := filepath.Join(t.TempDir(), "cover.png")
			if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=8x8", "-frames:v", "1", cover); err != nil {
				t.Fatal(err)
			}
			art, err := os.ReadFile(cover)
			if err != nil {
				t.Fatal(err)
			}
			if err = taglib.WriteImage(src, art); err != nil {
				t.Fatal(err)
			}
			if err = taglib.WriteTags(src, map[string][]string{"MUSICBRAINZ_TRACKID": {idRecording}, "CUSTOM": {"Exact retained optional value"}}, 0); err != nil {
				t.Fatal(err)
			}
			// Both absence and complete multi-value replacement reach native output.
			if profile == 1 {
				if err := taglib.WriteTags(src, map[string][]string{"GENRE": {"Rock", "Pop", "流行"}}, 0); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			m := j.Proposed
			m.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Values: []string{idRecording}, Evidence: "Independent synthetic identifier evidence"}}
			if err := s.Approve(j.ID, j.Revision, m, "Independent synthetic recording and edition", false, false, false, true, profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			original, files := j, recoveryFiles(t, s)
			if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": {"Classical"}}, "My own descriptive listening judgement", true, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			decision := j.TrackCorrections
			if j.Warning != j.Approved.Warnings() {
				t.Fatal("genre correction kept stale optional-field warnings", j.Warning)
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("queued correction changed files")
			}
			// A native failure cannot expose a replacement or rewrite old bytes.
			path := os.Getenv("PATH")
			t.Setenv("PATH", t.TempDir())
			j = runJob(t, s)
			if j.State != "failed" {
				t.Fatal("native failure did not stop replacement")
			}
			if err := checkOwned(s.output, original.Owned); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", path)
			if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			check := func() {
				t.Helper()
				if j.State != "published" || j.PublishedStem != original.PublishedStem || !reflect.DeepEqual(j.TrackCorrections, decision) {
					t.Fatal("publication lost evidence or stem", j.Message)
				}
				if j.Warning != j.Approved.Warnings() {
					t.Fatal("published genre has stale optional-field warnings", j.Warning)
				}
				m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil {
					t.Fatal(err)
				}
				if m.ArtworkSHA256 != artworkHash(art) || m.ArtworkBytes != len(art) || !reflect.DeepEqual(j.Approved.Verified, original.Approved.Verified) {
					t.Fatal("native replacement changed artwork or identifier decisions")
				}
				for key, values := range j.Approved.Published() {
					if !slices.Equal(m.Tags[key], values) {
						t.Fatal("native tags differ", key, m.Tags[key], values)
					}
				}
				for key, values := range original.Approved.Tags {
					if key != "GENRE" && !slices.Equal(j.Approved.Tags[key], values) {
						t.Fatal("changed unrelated approval", key)
					}
				}
				if j.Approved.ArtworkSHA256 != original.Approved.ArtworkSHA256 || j.Approved.ArtworkBytes != original.Approved.ArtworkBytes || j.Approved.Lyrics != original.Approved.Lyrics || j.Classical != nil || j.DraftClassification != nil || j.Roles != nil || j.Work != nil {
					t.Fatal("genre created authority or lost content")
				}
			}
			check()
			if h, err := fileHash(src); err != nil || h != original.SourceHash {
				t.Fatal("source changed", err)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			check()
			if err := s.SetSettings(profile, false); err != nil {
				t.Fatal(err)
			}
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			check()
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Upgraded synthetic source"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and exact edition upgrade", true, false, false, true, profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			check()
			if j.SourceHash == j.TrackCorrections["GENRE"].SourceHash {
				t.Fatal("upgrade rebound evidence")
			}
			if err := taglib.WriteTags(src, map[string][]string{"GENRE": {"Different identity import"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording and edition"); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			old := j.Owned
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent new identity", false, false, false, true, profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if len(j.TrackCorrections) != 0 || j.FieldSources["GENRE"] == "manual" || j.Approved.Value("GENRE") != "Different identity import" {
				t.Fatal("different identity inherited genre")
			}
			if err := checkOwned(s.output, old); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGenreCorrectionLinkCancellationAndQueuedCancel(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, old := linkPair(t, s)
	if err := s.CorrectTrack(old.ID, old.Revision, map[string][]string{"GENRE": {"Classical"}}, "Descriptive judgement only", true, true); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	decision, files := old.TrackCorrections, recoveryFiles(t, s)
	if err := s.Action(old.ID, old.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if old.State != "skipped" || !reflect.DeepEqual(decision, old.TrackCorrections) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("queued cancellation lost evidence or touched output")
	}
	old = setState(t, s, old.Source, "published")
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if !reflect.DeepEqual(j.TrackCorrections, decision) {
		t.Fatal("link lost genre evidence")
	}
	if err := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if j.TrackCorrections != nil || !reflect.DeepEqual(old.TrackCorrections, decision) {
		t.Fatal("link cancellation crossed evidence boundary")
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same identity again"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and exact edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.TrackCorrections, decision) || j.FieldSources["GENRE"] != "manual" || j.Approved.Value("GENRE") != "Classical" || j.TrackCorrections["GENRE"].Source == j.Source {
		t.Fatal("linked approval rebound genre provenance")
	}
}

func TestGenreCorrectionKeepsAcceptedEditionEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = identityApprove(t, s, chooseEdition(t, s, j), false)
	j.State = "published"
	j.Owned = []OwnedFile{{Path: "library/edition.m4a", Hash: digestText("synthetic owned bytes")}}
	if err := s.output.WriteFile(j.Owned[0].Path, []byte("synthetic owned bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	evidence := j.AcceptedEditionReuse
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": {"Descriptive genre"}}, "Independent listening judgement", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.AcceptedEditionReuse, evidence) {
		t.Fatal("genre rewrote accepted edition evidence")
	}
	// An unknown structured field must refuse the typed rewrite, not vanish.
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.AcceptedEditionReuse.Authority.FutureEvidence',json(?)) WHERE id=?", `{"keep":[1,"exact"]}`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := initialRawState(t, s)
	err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": {"Another description"}}, "New independent judgement", true, true)
	if err == nil || !strings.Contains(err.Error(), "unsupported") || !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("unknown edition evidence disappeared", err)
	}
}

func TestGenreCorrectionPreservesAcceptedClassicalMapping(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	acceptMappingAuthority(t, s, j)
	j = publishMapping(t, s, approveMapping(t, s, saveMapping(t, s, j)))
	before := j
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": {"Classical"}}, "Descriptive judgement, not classification consent", true, true); err != nil {
		t.Fatal(err)
	}
	j = publishMapping(t, s, j)
	if !reflect.DeepEqual(j.Classical, before.Classical) || !reflect.DeepEqual(j.Roles, before.Roles) || !reflect.DeepEqual(j.Work, before.Work) || !reflect.DeepEqual(j.AcceptedRecordingIdentity, before.AcceptedRecordingIdentity) {
		t.Fatal("genre changed accepted authority")
	}
	for _, key := range []string{"ARTIST", "ALBUMARTIST", "COMPOSER", "WORK", "CONDUCTOR"} {
		if !slices.Equal(j.Approved.Tags[key], before.Approved.Tags[key]) || j.FieldSources[key] != before.FieldSources[key] {
			t.Fatal("genre changed mapped credit", key)
		}
	}
}
