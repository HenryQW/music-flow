package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func reviewedRelationships(t *testing.T, s *Store, winner string) (Job, string, *fakeMusicBrainz) {
	t.Helper()
	j, src, f := checkedTitle(t, s)
	if winner == "iTunes" {
		j = priorityCandidate(t, s, j, "Store <title>")
	}
	draft := form(j)
	if winner == "manual" {
		draft["TITLE"] = "Manual <title>"
	}
	if err := s.ReviewTitle(j.ID, j.Revision, draft, "Separate <identity> and original title", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if winner == "iTunes" {
		j = reviewPriorityITunes(t, s, j)
	}
	offerRelationships(t, f, syntheticRelationships(t), nil)
	return j, src, f
}

func previewDraftRelationships(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.RelationshipDraftFields()) != 3 {
		t.Fatal("missing independent choices", j.RelationshipPreview)
	}
	return j
}

func selectDraftRelationships(t *testing.T, s *Store, j Job, keys ...string) Job {
	t.Helper()
	if err := s.SelectRelationshipDraft(j.ID, j.Revision, j.RelationshipPreview.Revision, j.SourceHash, form(j), keys, "Booklet <original credits>", true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

// differentRelationshipReview keeps a real earlier publication and its role,
// work and nonwinning title authority while reviewing another recording.
func differentRelationshipReview(t *testing.T, s *Store, reviewed bool) (Job, string, *fakeMusicBrainz) {
	t.Helper()
	j, src, f := reviewedRelationships(t, s, "manual")
	j = selectDraftRelationships(t, s, previewDraftRelationships(t, s, j), "COMPOSER", "CONDUCTOR", "WORK")
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Earlier recording and edition", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	// These labels protect the old identity only, even when text is equal.
	j.FieldSources["COMPOSER"], j.FieldSources["WORK"], j.FieldSources["CONDUCTOR"] = "manual", "manual", "MusicBrainz"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if err := taglib.WriteTags(src, map[string][]string{
		"MUSICBRAINZ_TRACKID": {secondRecordingID}, "MUSICBRAINZ_WORKID": {workID},
		"COMPOSER": {"New imported composer"}, "CONDUCTOR": {"New imported conductor"}, "WORK": {"New imported work"},
	}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
		t.Fatal("undecided changed source used old approval")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording <identity>"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	f.respond(func(w http.ResponseWriter, req *http.Request) bool {
		if strings.Contains(req.URL.Path, "/release/") {
			r := titleRelease(t)
			r.Media[0].Tracks[0].Recording.ID = secondRecordingID
			json.NewEncoder(w).Encode(r)
		} else {
			if req.URL.Path != "/ws/2/recording/"+secondRecordingID {
				t.Error("used earlier recording", req.URL.Path)
			}
			r := syntheticRelationships(t)
			r.ID = secondRecordingID
			r.Relations[0].Work.Title = "New work <title>"
			r.Relations[0].Work.Relations[0].TargetCredit = "New composer <credit>"
			r.Relations[1].TargetCredit = "New conductor <credit>"
			json.NewEncoder(w).Encode(r)
		}
		return true
	})
	if reviewed {
		if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		draft := form(j)
		draft["TITLE"] = "New manual title"
		if err := s.ReviewTitle(j.ID, j.Revision, draft, "New source <identity> and original title", true); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
	}
	return j, src, f
}

func TestRelationshipDraftFirstPublicationAndLifecycle(t *testing.T) {
	for _, winner := range []string{"iTunes", "manual"} {
		t.Run(winner, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src, f := reviewedRelationships(t, s, winner)
			j.Proposed.Tags["MUSICBRAINZ_WORKID"] = []string{workID}
			j.Proposed.Tags["MOVEMENTNAME"] = []string{"Imported movement"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			imported, sourceHash := j.Proposed, j.SourceHash
			j = previewDraftRelationships(t, s, j)
			preview := j.RelationshipPreview
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.RelationshipPreview, preview) || len(j.RelationshipDraftFields()) != 3 {
				t.Fatal("restart lost preview")
			}
			j = selectDraftRelationships(t, s, j, "COMPOSER", "CONDUCTOR", "WORK")
			draft, resolution := j.DraftRelationships, j.DraftResolution
			if !reflect.DeepEqual(j.Proposed, imported) || j.Approved != nil || j.Work != nil || len(j.Roles) != 0 || j.State != "review" || len(j.Owned) != 0 || j.Pending != nil {
				t.Fatal("selection approved or changed imported metadata")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("selection queued work", err)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			s.MusicBrainz.Base, s.Catalogue.Base = "http://127.0.0.1:1", "http://127.0.0.1:1"
			if !reflect.DeepEqual(j.DraftRelationships, draft) {
				t.Fatal("restart lost selection")
			}
			m := shownMetadata(j)
			m.Tags["WORK"], m.Tags["CONDUCTOR"], m.Tags["GENRE"] = []string{"Injected work"}, []string{"Injected conductor"}, []string{"Injected genre"}
			if err := s.Approve(j.ID, j.Revision, m, "Exact recording and edition", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.DraftRelationships != nil || j.RelationshipPreview != nil || j.Work == nil || len(j.Roles) != 2 || j.FieldSources["TITLE"] != winner || !reflect.DeepEqual(j.TitleResolution.Outcomes, resolution.Outcomes) || j.Title != nil {
				t.Fatal("approval lost separate decisions")
			}
			if !reflect.DeepEqual(j.Work.Evidence, draft.Evidence) || j.Work.Note != draft.Note || j.Work.At != draft.At || j.Approved.Verified["MUSICBRAINZ_WORKID"].Evidence != "" {
				t.Fatal("work verified an identifier or rewrote evidence")
			}
			for key, values := range imported.Tags {
				if key != "TITLE" && key != "COMPOSER" && key != "CONDUCTOR" && key != "WORK" && !reflect.DeepEqual(j.Approved.Tags[key], values) {
					t.Fatal("changed unrelated tag", key)
				}
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil || !reflect.DeepEqual(m.Tags["COMPOSER"], []string{"作曲 <credit>", "Second composer"}) || m.Value("CONDUCTOR") != "指揮 <credit>" || m.Value("WORK") != "Work <title>" || m.Value("MUSICBRAINZ_WORKID") != "" {
				t.Fatal("first publication read-back", m.Tags, err)
			}
			if h, err := fileHash(src); err != nil || h != sourceHash {
				t.Fatal("source changed", err)
			}
			roles, work := j.Roles, j.Work
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(j.Roles, roles) || !reflect.DeepEqual(j.Work, work) {
				t.Fatal("provider-free rebuild lost evidence")
			}
			if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Synthetic upgrade"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and exact edition", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(j.Roles, roles) || !reflect.DeepEqual(j.Work, work) {
				t.Fatal("same identity lost evidence")
			}
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Different identity"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Another recording"); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err == nil {
				t.Fatal("different-identity draft was allowed")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Another recording", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Work != nil || len(j.Roles) != 0 || j.Approved.Value("WORK") != imported.Value("WORK") {
				t.Fatal("different identity inherited relationship approval")
			}
			if f.count() != 3 {
				t.Fatal("lifecycle asked provider", f.count())
			}
		})
	}
}

func TestRelationshipDraftIdentityAuthority(t *testing.T) {
	for _, identity := range []string{"first", "different"} {
		t.Run(identity, func(t *testing.T) { relationshipDraftIdentityAuthority(t, identity == "different") })
	}
}

func relationshipDraftIdentityAuthority(t *testing.T, different bool) {
	for _, reason := range []string{"unreviewed", "label", "note", "consent", "old-source", "release", "track", "recording", "structure", "position", "total", "duration", "unknown-duration", "raw-identifier", "alias-conflict", "lookup-conflict", "fingerprint", "approved", "pending", "source"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			var src string
			var f *fakeMusicBrainz
			if different {
				j, src, f = differentRelationshipReview(t, s, true)
			} else {
				j, src, f = reviewedRelationships(t, s, "manual")
			}
			calls := f.count()
			switch reason {
			case "unreviewed":
				j.DraftTitle = nil
			case "label":
				j.DraftTitle = nil
				j.DraftResolution.Outcomes[1].Eligibility = "eligible"
			case "note":
				j.DraftTitle.Note = " "
			case "consent":
				j.DraftTitle.At = time.Time{}
			case "old-source":
				j.DraftTitle.Evidence.SourceHash = "older"
			case "release":
				j.DraftTitle.Evidence.ReleaseID = mbOther
			case "track":
				j.DraftTitle.Evidence.Listed = false
			case "recording":
				j.DraftTitle.Evidence.RecordingID = mbOther
			case "structure":
				j.DraftTitle.Evidence.TitleStructure = false
			case "position":
				j.Draft["TRACKNUMBER"] = "2/2"
			case "total":
				j.DraftTitle.Evidence.Tracks = 2
			case "duration":
				j.Duration = 4.001
			case "unknown-duration":
				j.Duration = 0
			case "raw-identifier":
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording, mbRecording}
			case "alias-conflict":
				j.Proposed.Tags["MusicBrainz Track Id"] = []string{mbOther}
			case "lookup-conflict":
				j.MusicBrainz.RecordingID = mbOther
			case "fingerprint":
				j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Results: []Match{{Recordings: []string{mbOther}}}}
			case "approved":
				j.Approved, j.NewIdentity = &j.Proposed, ""
			case "pending":
				j.Pending = &Journal{}
			case "source":
				if err := os.WriteFile(src, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := mustJob(t, s)
			if _, err := s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err == nil {
				t.Fatal("untrusted identity authorized provider")
			}
			if f.count() != calls || !reflect.DeepEqual(mustJob(t, s), before) {
				t.Fatal("refusal requested provider or saved state")
			}
		})
	}
}

func TestRelationshipDraftSelectionAndApprovalGuards(t *testing.T) {
	for _, identity := range []string{"first", "different"} {
		t.Run(identity, func(t *testing.T) { relationshipDraftApprovalGuards(t, identity == "different") })
	}
}

func relationshipDraftApprovalGuards(t *testing.T, different bool) {
	s, _ := testStore(t)
	defer s.Close()
	var j Job
	var src string
	var f *fakeMusicBrainz
	if different {
		j, src, f = differentRelationshipReview(t, s, true)
	} else {
		j, src, f = reviewedRelationships(t, s, "iTunes")
	}
	approved, calls := j.Approved, f.count()
	j = previewDraftRelationships(t, s, j)
	for _, tc := range []struct {
		keys         []string
		note         string
		consent      bool
		rev, preview int
	}{
		{nil, "Credits", true, j.Revision, j.Revision}, {[]string{"WORK"}, "", true, j.Revision, j.Revision},
		{[]string{"WORK"}, strings.Repeat("x", 2001), true, j.Revision, j.Revision}, {[]string{"WORK"}, "Credits", false, j.Revision, j.Revision},
		{[]string{"WORK", "WORK"}, "Credits", true, j.Revision, j.Revision}, {[]string{"ARTIST"}, "Credits", true, j.Revision, j.Revision},
		{[]string{"MUSICBRAINZ_WORKID"}, "Credits", true, j.Revision, j.Revision}, {[]string{"WORK"}, "Credits", true, j.Revision - 1, j.Revision},
		{[]string{"WORK"}, "Credits", true, j.Revision, j.Revision - 1},
	} {
		if err := s.SelectRelationshipDraft(j.ID, tc.rev, tc.preview, j.SourceHash, nil, tc.keys, tc.note, tc.consent); err == nil {
			t.Fatal("invalid selection accepted", tc)
		}
		if !reflect.DeepEqual(j, mustJob(t, s)) {
			t.Fatal("failed selection changed state")
		}
	}
	j = selectDraftRelationships(t, s, j, "WORK")
	m := shownMetadata(j)
	m.Designated = map[string]string{"WORK": "uncertain"}
	if err := s.Approve(j.ID, j.Revision, m, "Identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("final designation did not protect selected tag")
	}
	m.Designated = nil
	changes := []string{"complete", "profile", "position", "source"}
	if different {
		changes = append([]string{"identity"}, changes...)
	}
	for _, change := range changes {
		note, complete, profile := "Identity", true, j.Profile
		m = shownMetadata(j)
		switch change {
		case "identity":
			note = ""
		case "complete":
			complete = false
		case "profile":
			profile = -1
		case "position":
			m.Tags["TRACKNUMBER"] = []string{"2/2"}
		case "source":
			if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Unscanned"}}, 0); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Approve(j.ID, j.Revision, m, note, false, false, false, complete, profile); err == nil {
			t.Fatal("final approval bypassed", change)
		}
		if !reflect.DeepEqual(j, mustJob(t, s)) {
			t.Fatal("failed approval changed state")
		}
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RelationshipPreview != nil || j.DraftRelationships != nil || !reflect.DeepEqual(j.Approved, approved) {
		t.Fatal("source change kept draft or changed earlier approval")
	}
	if f.count() != calls+2 {
		t.Fatal("approval asked provider")
	}
}

func TestRelationshipDraftMissingAndProtectedFields(t *testing.T) {
	for _, kind := range []string{"missing", "ambiguous", "conflict", "manual", "identifier", "uncertain"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _, f := reviewedRelationships(t, s, "manual")
			r := syntheticRelationships(t)
			switch kind {
			case "missing":
				r.Relations[0].Work.Relations = nil
			case "ambiguous":
				r.Relations = append(r.Relations, r.Relations[0])
			case "conflict":
				r.Relations[0].Work.Relations[0].Direction = "forward"
			case "manual":
				j.FieldSources = map[string]string{"COMPOSER": "manual"}
			default:
				j.Proposed.Designated = map[string]string{"COMPOSER": kind}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			offerRelationships(t, f, r, nil)
			j = previewDraftRelationships(t, s, j)
			if j.RelationshipDraftFields()[0].Offered {
				t.Fatal("protected or incomplete composer offered")
			}
			if err := s.SelectRelationshipDraft(j.ID, j.Revision, j.Revision, j.SourceHash, nil, []string{"COMPOSER"}, "Credits", true); err == nil {
				t.Fatal("ineligible composer selected")
			}
			key := "WORK"
			if kind == "ambiguous" {
				key = "CONDUCTOR"
			}
			j = selectDraftRelationships(t, s, j, key)
			m := shownMetadata(j)
			m.Designated = maps.Clone(j.Proposed.Designated)
			if err := s.Approve(j.ID, j.Revision, m, "Identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Approved.Value("COMPOSER") != "Original composer" || j.Roles["COMPOSER"].Note != "" {
				t.Fatal("missing composer erased imported value")
			}
			if kind == "manual" && j.FieldSources["COMPOSER"] != "manual" {
				t.Fatal("approval lost optional manual correction protection")
			}
			if kind == "ambiguous" && j.Approved.Value("WORK") != "Original work" {
				t.Fatal("ambiguous work erased imported value")
			}
		})
	}
}

func TestRelationshipDraftFailedLateAndStalePreview(t *testing.T) {
	for _, kind := range []string{"failure", "release-conflict", "recording-conflict", "late-release", "late-recording", "source-release", "source-recording", "stale-selection", "cancelled", "result-save"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src, f := reviewedRelationships(t, s, "manual")
			j = selectDraftRelationships(t, s, previewDraftRelationships(t, s, j), "WORK")
			draft := form(j)
			draft["ALBUM"] = "Saved before request"
			f.respond(func(w http.ResponseWriter, req *http.Request) bool {
				current := mustJob(t, s)
				if current.Shown("ALBUM") != draft["ALBUM"] || current.DraftRelationships != nil || len(current.RelationshipDraftFields()) != 0 {
					t.Error("old choices survived provider start")
				}
				release := strings.Contains(req.URL.Path, "/release/")
				if (kind == "late-release" && release) || (kind == "late-recording" && !release) {
					if err := s.SaveDraft(current.ID, current.Revision, map[string]string{NoteField: "Later edit"}); err != nil {
						t.Error(err)
					}
				}
				if (kind == "source-release" && release) || (kind == "source-recording" && !release) {
					if err := os.WriteFile(src, []byte("unscanned change"), 0600); err != nil {
						t.Error(err)
					}
				}
				if kind == "failure" {
					w.WriteHeader(503)
					return true
				}
				if release {
					r := titleRelease(t)
					if kind == "release-conflict" {
						r.Media[0].Tracks[0].Recording.ID = mbOther
					}
					json.NewEncoder(w).Encode(r)
				} else {
					r := syntheticRelationships(t)
					if kind == "recording-conflict" {
						r.ID = mbOther
					}
					if kind == "result-save" {
						if _, err := s.db.Exec("CREATE TRIGGER refuse_result BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
							t.Error(err)
						}
					}
					json.NewEncoder(w).Encode(r)
				}
				return true
			})
			ctx := t.Context()
			if kind == "cancelled" {
				var cancel func()
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			revision, err := s.PreviewRelationshipDraft(ctx, j.ID, j.Revision, j.SourceHash, draft)
			j = mustJob(t, s)
			wantRevision := j.Revision
			if kind == "late-release" || kind == "late-recording" {
				wantRevision-- // The concurrent save does not belong to this action.
			}
			if revision != wantRevision {
				t.Fatal("preview returned another review's revision", revision, wantRevision)
			}
			if kind == "stale-selection" {
				if err != nil {
					t.Fatal(err)
				}
				if err = s.SaveDraft(j.ID, j.Revision, nil); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err = s.SelectRelationshipDraft(j.ID, j.Revision, j.RelationshipPreview.Revision, j.SourceHash, nil, []string{"WORK"}, "Credits", true); err == nil {
					t.Fatal("stale preview selected")
				}
			} else if err == nil {
				t.Fatal("failed or late result accepted")
			}
			if len(j.RelationshipDraftFields()) != 0 || j.DraftRelationships != nil || j.Approved != nil || j.Shown("ALBUM") != draft["ALBUM"] {
				t.Fatal("failure revived values or lost edits")
			}
			if (kind == "late-release" || kind == "source-release" || kind == "release-conflict") && f.count() != 4 {
				t.Fatal("asked recording after failed release check", f.count())
			}
		})
	}
}

func TestRelationshipDraftWaitRechecks(t *testing.T) {
	for _, change := range []string{"revision", "source"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src, f := reviewedRelationships(t, s, "manual")
			j = selectDraftRelationships(t, s, previewDraftRelationships(t, s, j), "WORK")
			a, _ := s.metadataJob(t.Context())
			defer a()
			b, _ := s.metadataJob(t.Context())
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, err := s.PreviewRelationshipDraft(ctx, j.ID, j.Revision, j.SourceHash, nil)
				result <- err
			}()
			var current Job
			for {
				current = mustJob(t, s)
				if current.Revision != j.Revision {
					break
				}
				if ctx.Err() != nil {
					b()
					t.Fatal("preview did not retire previous choices")
				}
				time.Sleep(time.Millisecond)
			}
			if change == "revision" {
				if err := s.SaveDraft(current.ID, current.Revision, map[string]string{NoteField: "Later review"}); err != nil {
					b()
					t.Fatal(err)
				}
			} else if err := os.WriteFile(src, []byte("Changed while waiting"), 0600); err != nil {
				b()
				t.Fatal(err)
			}
			b()
			if err := <-result; err == nil || f.count() != 3 {
				t.Fatal("stale waiting job asked provider", err)
			}
			current = mustJob(t, s)
			if current.DraftRelationships != nil || len(current.RelationshipDraftFields()) != 0 {
				t.Fatal("wait failure revived old choices")
			}
		})
	}
}

func TestRelationshipDraftRollbackAndLinkCancellation(t *testing.T) {
	for _, identity := range []string{"first", "different"} {
		for _, phase := range []string{"preview", "select", "approve", "discard", "identity"} {
			for _, table := range []string{"jobs", "history"} {
				t.Run(identity+"/"+phase+"/"+table, func(t *testing.T) {
					if phase == "identity" && identity == "first" {
						return
					}
					s, _ := testStore(t)
					defer s.Close()
					var j Job
					var f *fakeMusicBrainz
					if identity == "different" {
						j, _, f = differentRelationshipReview(t, s, true)
					} else {
						j, _, f = reviewedRelationships(t, s, "manual")
					}
					if phase != "preview" {
						j = previewDraftRelationships(t, s, j)
					}
					if phase == "approve" || phase == "discard" || phase == "identity" {
						j = selectDraftRelationships(t, s, j, "WORK")
					}
					before, calls := j, f.count()
					history, err := s.History(j.ID)
					if err != nil {
						t.Fatal(err)
					}
					op := "UPDATE"
					if table == "history" {
						op = "INSERT"
					}
					if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_relationship BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); err != nil {
						t.Fatal(err)
					}
					switch phase {
					case "preview":
						_, err = s.PreviewRelationshipDraft(t.Context(), j.ID, j.Revision, j.SourceHash, form(j))
					case "select":
						err = s.SelectRelationshipDraft(j.ID, j.Revision, j.Revision, j.SourceHash, form(j), []string{"WORK"}, "Credits", true)
					case "approve":
						err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile)
					case "discard":
						err = s.DiscardRelationshipDraft(j.ID, j.Revision, j.SourceHash, form(j), true)
					case "identity":
						err = s.DecideIdentity(j.ID, j.Revision, false, nil, "")
					}
					after, _ := s.History(j.ID)
					if err == nil || !strings.Contains(err.Error(), "synthetic failure") || !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, after) || f.count() != calls {
						t.Fatal("failed transaction changed state or requested provider", err)
					}
				})
			}
		}
	}
	for _, selected := range []bool{false, true} {
		t.Run(fmt.Sprint("link-selected=", selected), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, _, _ := reviewedRelationships(t, s, "manual")
			j = previewDraftRelationships(t, s, j)
			if selected {
				j = selectDraftRelationships(t, s, j, "WORK")
			}
			prior := j
			_, old := linkPair(t, s)
			if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same edition and recording"); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			linked, old, blocked, err := s.LinkCancellation(j.ID)
			if err != nil || blocked != nil {
				t.Fatal(err, blocked)
			}
			if linked.DraftRelationships != nil || linked.RelationshipPreview != nil {
				t.Fatal("link retained new draft")
			}
			if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			prior.Revision = j.Revision
			if !selected {
				prior.RelationshipPreview.Revision = j.Revision
			}
			if !reflect.DeepEqual(prior, j) {
				t.Fatal("cancellation did not restore exact review")
			}
			if !selected {
				j = selectDraftRelationships(t, s, j, "WORK")
			}
			if err := s.DiscardRelationshipDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.DraftRelationships != nil || j.RelationshipPreview != nil || j.Approved != nil {
				t.Fatal("discard retained draft or approved")
			}
		})
	}
}
