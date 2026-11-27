package flow

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

// Unknown addresses and free text keep their old behavior until a decision.
// Decisions affect later output only, not source, saved tags or older copies.
func TestOptionalIdentifierPublication(t *testing.T) {
	for _, ext := range []string{"flac", "mp3", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, ext)
			tags := metadata().Tags
			tags["URL"] = []string{"https://example.invalid/catalogue/123"}
			tags["COMMENT"] = []string{"Catalogue reference: 456"}
			tags["LOCAL CATALOG REF"] = []string{"Exact-A", "Exact-B"}
			tags["LICENSE"] = []string{"https://example.invalid/license"}
			tags["COPYRIGHTURL"] = []string{"https://example.invalid/rights"}
			tags["LYRICS"] = []string{"These are synthetic lyrics"}
			tags["ACOUSTID_FINGERPRINT"] = []string{"synthetic"}
			if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			before, e := fileHash(src)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			got := published(t, s, j)
			for _, k := range []string{"URL", "COMMENT", "LOCAL CATALOG REF", "LICENSE", "COPYRIGHTURL"} {
				if !slices.Equal(got[k], tags[k]) {
					t.Fatalf("unclassified %s changed: %v", k, got[k])
				}
			}
			old := slices.Clone(j.Owned)
			for _, k := range []string{"TITLE", "LYRICS", "LICENSE", "ACOUSTID_FINGERPRINT", "forged key"} {
				if e = s.VerifyIdentifiers(j.ID, j.Revision, nil, map[string]string{k: "uncertain"}); e == nil {
					t.Fatalf("unsafe designation accepted for %s", k)
				}
			}
			decisions := map[string]string{"URL": "uncertain", "COMMENT": "identifier", "LOCAL CATALOG REF": "identifier"}
			chosen := map[string]Verification{"LOCAL CATALOG REF": {Evidence: "Synthetic release lists both exact references"}}
			if e = s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"URL": {Evidence: "Not certain"}}, decisions); e == nil || !strings.Contains(e.Error(), "uncertain") {
				t.Fatal("uncertain tag verified:", e)
			}
			if e = s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"LOCAL CATALOG REF": {}}, decisions); e == nil || !strings.Contains(e.Error(), "evidence") {
				t.Fatal("verification without evidence:", e)
			}
			if e = s.VerifyIdentifiers(j.ID, j.Revision, chosen, decisions); e != nil {
				t.Fatal(e)
			}
			if e = checkOwned(s.output, old); e != nil {
				t.Fatal("decision changed an older copy:", e)
			}
			if e = s.VerifyIdentifiers(j.ID, j.Revision, nil, decisions); e == nil {
				t.Fatal("stale decision accepted")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !maps.Equal(j.Approved.Designated, decisions) || !reflect.DeepEqual(j.Approved.Tags, j.Proposed.Tags) {
				t.Fatal("decision or saved tags changed")
			}
			if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			got = published(t, s, j)
			if got["URL"] != nil || got["COMMENT"] != nil || !slices.Equal(got["LOCAL CATALOG REF"], tags["LOCAL CATALOG REF"]) || fingerprints(got) != nil {
				t.Fatalf("decisions not applied: %v", got)
			}
			for _, k := range []string{"LICENSE", "COPYRIGHTURL", "LYRICS"} {
				if !slices.Equal(got[k], tags[k]) {
					t.Fatalf("protected %s changed: %v", k, got[k])
				}
			}
			if len(j.Owned) != 2 {
				t.Fatal("lyric sidecar missing")
			}
			text, e := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[1].Path))
			if e != nil || strings.TrimSpace(string(text)) != got["LYRICS"][0] {
				t.Fatal("lyric sidecar differs:", e)
			}
			// Read-back uses exact values, not only the designated raw key.
			got["LOCAL CATALOG REF"] = []string{"Exact-A", "Changed-B"}
			if !slices.Contains(j.Approved.unverified(got), "LOCAL CATALOG REF") {
				t.Fatal("changed read-back values kept verification")
			}
			if after, e := fileHash(src); e != nil || after != before {
				t.Fatal("source changed:", e)
			}
		})
	}
}

// The outgoing approval, not fresh source values, is the decision target.
// Links and same-identity approvals keep decisions; another identity does not.
func TestOptionalIdentifierIdentity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	tags := metadata().Tags
	tags["URL"], tags["COMMENT"] = []string{"https://example.invalid/old"}, []string{"Old reference"}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	before, e := fileHash(src)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	m := j.Proposed
	m.Designated = map[string]string{"URL": "identifier", "COMMENT": "uncertain"}
	m.Verified = map[string]Verification{"URL": {Evidence: "Old release reference"}}
	if e = s.Approve(j.ID, j.Revision, m, "Synthetic release", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	upgrade := filepath.Join(filepath.Dir(src), "03 New source.flac")
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(upgrade, data, 0600); e != nil {
		t.Fatal(e)
	}
	tags["URL"], tags["COMMENT"], tags["NEW ONLY"] = []string{"https://example.invalid/new"}, []string{"New reference"}, []string{"not outgoing"}
	if e = taglib.WriteTags(upgrade, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	upgradeHash, e := fileHash(upgrade)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.List()
	if e != nil {
		t.Fatal(e)
	}
	linked := jobs[0]
	if linked.ID == j.ID {
		linked = jobs[1]
	}
	if e = s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Same recording and exact edition"); e != nil {
		t.Fatal(e)
	}
	linked, e = s.Get(linked.ID)
	if e != nil {
		t.Fatal(e)
	}
	seen := false
	for _, tag := range linked.OptionalTags() {
		if tag.Key == "NEW ONLY" {
			t.Fatal("fresh-only key offered for the saved approval")
		}
		if tag.Key == "URL" {
			seen = true
			if tag.Values[0] != "https://example.invalid/old" || tag.Imported[0] != tags["URL"][0] || tag.Conflict == "" {
				t.Fatalf("wrong snapshot: %+v", tag)
			}
		}
	}
	if !seen {
		t.Fatal("saved URL not offered")
	}
	m = *linked.Approved
	m.Designated = map[string]string{"NEW ONLY": "uncertain"}
	if e = s.Approve(linked.ID, linked.Revision, m, "Same release", true, false, false, true, linked.Profile); e == nil {
		t.Fatal("new-source-only designation accepted")
	}
	m.Designated = linked.Approved.Designated
	m.Verified = map[string]Verification{"URL": {}}
	if e = s.Approve(linked.ID, linked.Revision, m, "Same release", true, false, false, true, linked.Profile); e == nil || !strings.Contains(e.Error(), "resolved") {
		t.Fatal("conflict kept verification:", e)
	}
	m.Verified["URL"] = Verification{Evidence: "New source address is wrong; release material confirms the saved address"}
	if e = s.Approve(linked.ID, linked.Revision, m, "Same release", true, false, false, true, linked.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
		t.Fatal(e)
	}
	linked, _ = s.Get(linked.ID)
	if linked.State != "published" || linked.Approved.Designated["COMMENT"] != "uncertain" || published(t, s, linked)["URL"][0] != "https://example.invalid/old" {
		t.Fatal("link lost saved values or decisions:", linked.Message)
	}
	// A changed value in the outgoing snapshot cannot inherit verification.
	changed := *linked.Approved
	changed.Tags = maps.Clone(changed.Tags)
	changed.Tags["URL"] = tags["URL"]
	if changed.Published()["URL"] != nil {
		t.Fatal("changed outgoing values inherited verification")
	}
	// A later source version can be explicitly reviewed as a different identity.
	tags["TITLE"] = []string{"Different recording"}
	if e = taglib.WriteTags(upgrade, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	differentHash, e := fileHash(upgrade)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	linked, _ = s.Get(linked.ID)
	if e = s.DecideIdentity(linked.ID, linked.Revision, true, nil, "Different recording and edition"); e != nil {
		t.Fatal(e)
	}
	linked, _ = s.Get(linked.ID)
	if e = s.Approve(linked.ID, linked.Revision, linked.Proposed, "New identity evidence", false, false, false, true, linked.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
		t.Fatal(e)
	}
	linked, _ = s.Get(linked.ID)
	if linked.State != "published" || len(linked.Approved.Designated) != 0 || len(linked.Approved.Verified) != 0 {
		t.Fatal("different identity inherited decisions:", linked.Message)
	}
	if got := published(t, s, linked); !slices.Equal(got["URL"], tags["URL"]) || !slices.Equal(got["COMMENT"], tags["COMMENT"]) {
		t.Fatal("different identity did not keep unclassified behavior")
	}
	if after, e := fileHash(src); e != nil || after != before {
		t.Fatal("old source changed:", e)
	}
	if after, e := fileHash(upgrade); e != nil || after != differentHash || upgradeHash == differentHash {
		t.Fatal("new source changed during publication:", e)
	}
}

// An explicit designation can hold an older pending journal at either audio
// location. No omission rewrites the journal; only exact verification releases it.
func TestOptionalIdentifierJournal(t *testing.T) {
	for _, c := range []struct {
		name               string
		exchanged, changed bool
	}{{name: "staged"}, {name: "exchanged", exchanged: true},
		{name: "staged-changed-values", changed: true}, {name: "exchanged-changed-values", exchanged: true, changed: true}} {
		t.Run(c.name, func(t *testing.T) {
			exchanged := c.exchanged
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			write := func(p, data string) string {
				t.Helper()
				if e := s.output.MkdirAll(filepath.Dir(p), 0700); e != nil {
					t.Fatal(e)
				}
				if e := s.output.WriteFile(p, []byte(data), 0600); e != nil {
					t.Fatal(e)
				}
				h, e := rootHash(s.output, p)
				if e != nil {
					t.Fatal(e)
				}
				return h
			}
			m := metadata()
			m.Tags["URL"], m.Tags["COMMENT"] = []string{"https://example.invalid/catalogue/123"}, []string{"Reference 456"}
			old := []OwnedFile{{Path: "library/track.m4a", Hash: write("library/track.m4a", "old output")}}
			staged := maps.Clone(m.Tags)
			if c.changed {
				staged["URL"] = []string{"https://example.invalid/catalogue/other"}
			}
			next := []NewFile{{"library/track.m4a", write(".staging/job/audio.m4a", audio(t, staged)), ".staging/job/audio.m4a"}}
			journal := Journal{Old: old, New: next, Directory: ".staging/job"}
			const sourceName, sourceBytes = "track.flac", "approved synthetic source"
			if e := s.input.WriteFile(sourceName, []byte(sourceBytes), 0600); e != nil {
				t.Fatal(e)
			}
			sourceHash := digestText(sourceBytes)
			j := Job{Source: sourceName, SourceHash: sourceHash, ApprovedSourceHash: sourceHash, State: "held", Approved: &m, Owned: old, Pending: &journal}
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
				files := []OwnedFile{{Path: next[0].Stage, Hash: next[0].Hash}, old[0]}
				if exchanged {
					files = []OwnedFile{{Path: next[0].Path, Hash: next[0].Hash}, {Path: next[0].Stage, Hash: old[0].Hash}}
				}
				if e := checkOwned(s.output, files); e != nil {
					t.Fatal("journal bytes changed:", e)
				}
				j = mustJob(t, s)
				if !reflect.DeepEqual(j.Pending, &journal) {
					t.Fatal("journal changed")
				}
			}
			if e := s.VerifyIdentifiers(j.ID, j.Revision, nil, map[string]string{"URL": "identifier", "COMMENT": "uncertain"}); e != nil {
				t.Fatal(e)
			}
			unchanged()
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "held" || !strings.Contains(j.Message, "URL") || !strings.Contains(j.Message, "COMMENT") {
				t.Fatal("designated tags not held:", j.Message)
			}
			unchanged()
			chosen := map[string]Verification{"URL": {Evidence: "Exact address checked"}, "COMMENT": {Evidence: "Exact reference checked"}}
			if e := s.VerifyIdentifiers(j.ID, j.Revision, chosen, map[string]string{"COMMENT": "identifier"}); e != nil {
				t.Fatal(e)
			}
			unchanged()
			if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if c.changed {
				if j.State != "held" || !strings.Contains(j.Message, "URL") {
					t.Fatal("changed staged values inherited verification:", j.Message)
				}
				unchanged()
				return
			}
			if j.State != "published" || j.Pending != nil {
				t.Fatal("verified journal did not finish:", j.Message)
			}
			got := published(t, s, j)
			if !slices.Equal(got["URL"], m.Tags["URL"]) || !slices.Equal(got["COMMENT"], m.Tags["COMMENT"]) || !reflect.DeepEqual(j.Approved.Tags, m.Tags) {
				t.Fatal("recovery changed tags")
			}
		})
	}
}

// Descriptions are content labels, not identifier or fingerprint suffixes.
func TestQualifiedLyricPublication(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "mp3") // This container preserves qualified TagLib lyric properties.
	tags := metadata().Tags
	content := []string{"USLT:ENG", "SYLT:ENG", "LYRICS:ID", "LYRICS:FINGERPRINT", "USLT:FINGERPRINT"}
	for _, key := range content {
		tags[key] = []string{"Synthetic content for " + key}
	}
	tags["LOCAL_TRACK_ID"], tags["LOCAL_FINGERPRINT"] = []string{"Omit ID"}, []string{"Omit fingerprint"}
	tags["COMMENT"], tags["LYRICIST"] = []string{"Keep unknown text"}, []string{"Credit only"}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	before, e := fileHash(src)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	for _, key := range content {
		if j.Proposed.Value(key) == "" || slices.Contains(j.Proposed.Unverified(), key) || fingerprint(key) {
			t.Fatal("lyric description treated as identifier or fingerprint", key)
		}
		for _, decision := range []string{"identifier", "uncertain"} {
			m := j.Proposed
			m.Designated = map[string]string{key: decision}
			if e = s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); e == nil {
				t.Fatal("qualified content designation accepted", key, decision)
			}
		}
		m := j.Proposed
		m.Verified = map[string]Verification{key: {Evidence: "Not an identifier"}}
		if e = s.Approve(j.ID, j.Revision, m, "Synthetic identity", false, false, false, true, j.Profile); e == nil {
			t.Fatal("qualified content verification accepted", key)
		}
	}
	if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
		t.Fatal("refused lyric decisions changed the review")
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	for phase := 0; phase < 2; phase++ {
		j = runJob(t, s)
		if j.State != "published" || !j.Approved.LyricContentProtected {
			t.Fatal(j.Message)
		}
		got := published(t, s, j)
		for _, key := range append(content, "COMMENT", "LYRICIST") {
			if !slices.Equal(got[key], j.Proposed.Tags[key]) {
				t.Fatal("publication changed lyric content or ordinary text", key, got[key])
			}
		}
		if got["LOCAL_TRACK_ID"] != nil || got["LOCAL_FINGERPRINT"] != nil {
			t.Fatal("non-lyric identifier or fingerprint protection weakened")
		}
		if phase == 0 {
			// An unrelated decision must neither omit content nor reinterpret it.
			if e = s.VerifyIdentifiers(j.ID, j.Revision, nil, nil); e != nil {
				t.Fatal(e)
			}
			if e = checkOwned(s.output, j.Owned); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
		}
	}
	if after, e := fileHash(src); e != nil || after != before {
		t.Fatal("source changed", e)
	}
}

// Older snapshots must not silently lose explicitly verified content or
// resurrect content that the old suffix or designation rules omitted.
func TestQualifiedLyricLegacyDecisionsHeld(t *testing.T) {
	for _, policy := range []string{"identifier", "uncertain", "verified", "verified-id", "stale-verification", "implicit-id", "implicit-fingerprint"} {
		for _, arrangement := range []string{"no-journal", "staged", "exchanged"} {
			t.Run(policy+"/"+arrangement, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := linkPair(t, s)
				key := "USLT:ENG"
				m := j.Approved
				switch policy {
				case "identifier", "uncertain":
					m.Designated = map[string]string{key: policy}
				case "verified", "stale-verification":
					m.Designated = map[string]string{key: "identifier"}
					value := "Saved lyric text"
					if policy == "stale-verification" {
						value = "Earlier lyric text"
					}
					m.Verified[key] = Verification{Values: []string{"", value}, Evidence: "Legacy decision"}
				case "verified-id":
					key = "LYRICS:ID"
					m.Verified[key] = Verification{Values: []string{"", "Saved lyric text"}, Evidence: "Legacy verification"}
				case "implicit-id":
					key = "LYRICS:ID"
				case "implicit-fingerprint":
					key = "USLT:FINGERPRINT"
				}
				m.Tags[key] = []string{"", "Saved lyric text"}
				files := []OwnedFile{{Path: j.Owned[0].Path, Hash: j.Owned[0].Hash}}
				if arrangement != "no-journal" {
					stage := ".staging/legacy/audio.m4a"
					if e := s.output.MkdirAll(filepath.Dir(stage), 0700); e != nil {
						t.Fatal(e)
					}
					if e := s.output.WriteFile(stage, []byte("Legacy output with omitted content"), 0600); e != nil {
						t.Fatal(e)
					}
					h, e := rootHash(s.output, stage)
					if e != nil {
						t.Fatal(e)
					}
					j.Pending = &Journal{Old: j.Owned, New: []NewFile{{Path: j.Owned[0].Path, Hash: h, Stage: stage}}, Directory: ".staging/legacy"}
					if arrangement == "exchanged" {
						if e = move(s.output, stage, j.Owned[0].Path, unix.RENAME_EXCHANGE); e != nil {
							t.Fatal(e)
						}
						files = []OwnedFile{{Path: j.Owned[0].Path, Hash: h}, {Path: stage, Hash: j.Owned[0].Hash}}
					} else {
						files = append(files, OwnedFile{Path: stage, Hash: h})
					}
				}
				if e := s.save(&j); e != nil {
					t.Fatal(e)
				}
				before := jobAt(t, s, j.Source)
				history, e := s.History(j.ID)
				if e != nil {
					t.Fatal(e)
				}
				if e = s.VerifyIdentifiers(j.ID, j.Revision, nil, nil); e == nil || !strings.Contains(e.Error(), "manual review") {
					t.Fatal("legacy lyric decision silently cleared or reinterpreted", e)
				}
				after, e := s.History(j.ID)
				if e != nil || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
					t.Fatal("refused legacy decision changed state or History", e)
				}
				if j.Pending != nil {
					if _, e = s.stagedUnverified(*j.Pending, *j.Approved); e == nil || !strings.Contains(e.Error(), "manual review") {
						t.Fatal("legacy pending journal became actionable", e)
					}
				}
				if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
					t.Fatal(e)
				}
				if ran, e := s.ProcessOne(t.Context()); e != nil || !ran {
					t.Fatal("worker", e)
				}
				j = jobAt(t, s, j.Source)
				if j.State != "held" || !strings.Contains(j.Message, "manual review") || !reflect.DeepEqual(j.Approved, before.Approved) || !reflect.DeepEqual(j.Pending, before.Pending) || !reflect.DeepEqual(j.Owned, before.Owned) {
					t.Fatal("legacy policy was not held intact", j.Message)
				}
				if e = checkOwned(s.output, files); e != nil {
					t.Fatal("held publication changed files", e)
				}
				if h, e := rootHash(s.input, j.Source); e != nil || h != j.SourceHash {
					t.Fatal("source changed", e)
				}
				if j.Pending == nil {
					j.State = "review"
					if e = s.save(&j); e != nil {
						t.Fatal(e)
					}
					before = jobAt(t, s, j.Source)
					if e = s.Approve(j.ID, j.Revision, *j.Approved, "Same identity", true, false, false, true, j.Profile); e == nil || !strings.Contains(e.Error(), "manual review") {
						t.Fatal("same-identity approval reinterpreted the legacy policy", e)
					}
					if !reflect.DeepEqual(before, jobAt(t, s, j.Source)) {
						t.Fatal("refused same-identity approval changed saved decisions")
					}
				}
			})
		}
	}
}
