package flow

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"go.senan.xyz/taglib"
)

// Generate a real one-second source and publish it before testing replacement.
func providerApplicationFixture(t *testing.T) (*Store, func() *Store, Job, Job, string) {
	t.Helper()
	s, reopen := testStore(t)
	j := identityApprovalReview(t, s, "application/a.flac", mbReleaseID, 1)
	tags := j.Proposed.Tags
	delete(tags, "DATE")
	tags["CUSTOM"] = []string{"retain", "order"}
	putSource(t, s, j.Source, tags)
	hash, err := rootHash(s.input, j.Source)
	if err != nil {
		t.Fatal(err)
	}
	j.SourceHash = hash
	j.RecordingSearch.SourceHash = hash
	j.RecordingSearch.Selected.SourceHash = hash
	j.RecordingSearch.Selected.ListToken = j.RecordingSearch.ResultToken()
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, saveApprovalIdentity(t, s, jobAt(t, s, j.Source)), false)
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("initial synthetic publication", err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	peer := identityApprovalReview(t, s, "application/b.flac", mbReleaseID, 2)
	if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), true, "Exact synthetic edition"); err != nil {
		t.Fatal(err)
	}
	j, peer = jobAt(t, s, j.Source), jobAt(t, s, peer.Source)
	wire := dateWire(`"date":"2024-02-29",`)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	page := observationPage(t, s, j.Release.ID)
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal(err)
	}
	return s, reopen, j, peer, wire
}

func TestProviderDateApplicationPublicationAndRestart(t *testing.T) {
	s, reopen, j, peer, wire := providerApplicationFixture(t)
	defer func() { s.Close() }()
	release := j.Release.ID
	observation := observationPage(t, s, release)
	if err := s.ObserveProviderDate(t.Context(), release, observation.Token, true); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewDateCorrection(release, "2001"); err != nil {
		t.Fatal(err)
	}
	manual := savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", release)
	correction, err := s.Correction(release)
	if err != nil || correction.Preview == nil {
		t.Fatal("manual preview", err)
	}
	manualNumber := correction.Preview.Number
	beforeOutput, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
	beforeObservation := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)
	n, err := s.PreviewProviderDate(release, 1)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ProviderDateApplication(release)
	if err != nil || page.Blocked != nil {
		t.Fatal(err, page.Blocked)
	}
	if page.Preview == nil || page.Preview.Number != n || page.Preview.Evidence.Date != "2024-02-29" || page.Preview.Evidence.Precision != "day" {
		t.Fatal("missing exact preview", page.Preview)
	}
	if err := s.ApplyProviderDate(release, n, false); err == nil {
		t.Fatal("missing apply consent accepted")
	}
	if err := s.ApplyProviderDate(release, n, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyProviderDate(release, n, true); err == nil {
		t.Fatal("replayed consent")
	}
	got := jobAt(t, s, j.Source)
	if got.State != "queued" || got.FieldSources["DATE"] != "MusicBrainz" || got.Approved.Value("DATE") != "2024-02-29" || !reflect.DeepEqual(got.Approved.Tags["CUSTOM"], []string{"retain", "order"}) || got.TrackCorrections["DATE"].Note != "" {
		t.Fatal("wrong approved change", got.State, got.FieldSources, got.TrackCorrections)
	}
	if beforePeer != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) || beforeObservation != savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release) || manual != savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", release) {
		t.Fatal("unrelated evidence or member changed")
	}
	if after, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path)); err != nil || !reflect.DeepEqual(beforeOutput, after) {
		t.Fatal("old output changed before validation", err)
	}
	s.Close()
	s = reopen()
	page, err = s.ProviderDateApplication(release)
	if err != nil || len(page.Decisions) != 1 || page.Decisions[0].Evidence.Generation != 1 || page.Decisions[0].Evidence.Response != wire || page.Decisions[0].ConsentedAt.IsZero() || page.Decisions[0].Members[0].Source != "" || len(page.Decisions[0].Members[0].Before) != 0 || !page.Decisions[0].Members[0].Applied || page.Decisions[0].Members[1].Applied {
		t.Fatal("provider provenance not retained", err, page.Decisions)
	}
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("replacement after restart", err)
	}
	got = jobAt(t, s, j.Source)
	tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, got.Owned[0].Path))
	if err != nil || got.State != "published" || !reflect.DeepEqual(tags["DATE"], []string{"2024-02-29"}) || !reflect.DeepEqual(tags["CUSTOM"], []string{"retain", "order"}) {
		t.Fatal("replacement tags", got.State, tags, err)
	}
	if hash, err := rootHash(s.input, j.Source); err != nil || hash != j.SourceHash {
		t.Fatal("source changed", err)
	}
	if err := s.ApplyDateCorrection(release, manualNumber, "2001", "Manual evidence", true, true); err == nil {
		t.Fatal("stale manual preview was accepted")
	}
	decision := savedRaw(t, s, "SELECT body FROM release_date_applications WHERE release=?", release)
	if err := s.PreviewDateCorrection(release, "2001"); err != nil {
		t.Fatal(err)
	}
	correction, err = s.Correction(release)
	if err != nil || correction.Preview == nil {
		t.Fatal(err)
	}
	if err := s.ApplyDateCorrection(release, correction.Preview.Number, "2001", "Manual evidence", true, true); err != nil {
		t.Fatal(err)
	}
	if decision != savedRaw(t, s, "SELECT body FROM release_date_applications WHERE release=?", release) || jobAt(t, s, j.Source).FieldSources["DATE"] != "manual" {
		t.Fatal("later manual correction changed provider decision")
	}
}

func TestProviderDateApplicationRefusesStaleAndPreservesEvidence(t *testing.T) {
	for _, kind := range []string{"member", "member-added", "source", "output", "observation", "duplicate-job", "unknown-job", "duplicate-preview", "unknown-preview", "superseded", "failed-write", "failed-job-write", "unknown-history", "duplicate-history", "capacity", "capacity-bytes", "manual", "unknown", "higher"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, peer, _ := providerApplicationFixture(t)
			defer s.Close()
			release := j.Release.ID
			if kind == "manual" || kind == "unknown" || kind == "higher" {
				j.Approved.Tags["DATE"] = []string{"1999"}
				if kind == "manual" {
					j.FieldSources["DATE"] = "manual"
					j.TrackCorrections = map[string]TrackCorrection{"DATE": {Values: []string{"1999"}, Note: "manual"}}
				} else if kind == "higher" {
					j.FieldSources["DATE"] = "iTunes"
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				// Observe again so the retained binding is current.
				page := observationPage(t, s, release)
				if err := s.ObserveProviderDate(t.Context(), release, page.Token, true); err != nil {
					t.Fatal(err)
				}
				if _, err := s.PreviewProviderDate(release, 2); err == nil {
					t.Fatal("protected provenance was replaced", kind, err)
				}
				return
			}
			n, err := s.PreviewProviderDate(release, 1)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "member":
				peer.State = "skipped"
				if err := s.save(&peer); err != nil {
					t.Fatal(err)
				}
			case "member-added":
				added := identityApprovalReview(t, s, "application/c.flac", mbReleaseID, 3)
				added.Release = j.Release
				if err := s.save(&added); err != nil {
					t.Fatal(err)
				}
			case "duplicate-job", "unknown-job":
				raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
				field := `"Revision":1,`
				if kind == "unknown-job" {
					field = `"FutureEvidence":{"keep":true},`
				}
				raw = "{" + field + raw[1:]
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("external change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := os.WriteFile(filepath.Join(s.OutputPath, j.Owned[0].Path), []byte("external change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "observation":
				raw := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)
				raw = strings.Replace(raw, `"Precision":"day"`, `"Precision":"month"`, 1)
				if _, err := s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", raw, release); err != nil {
					t.Fatal(err)
				}
			case "duplicate-preview", "unknown-preview":
				raw := savedRaw(t, s, "SELECT body FROM release_date_application_previews WHERE release=?", release)
				field := `"Version":1,`
				if kind == "unknown-preview" {
					field = `"FutureEvidence":{"keep":true},`
				}
				raw = "{" + field + raw[1:]
				if _, err := s.db.Exec("UPDATE release_date_application_previews SET body=? WHERE release=?", raw, release); err != nil {
					t.Fatal(err)
				}
			case "superseded":
				if _, err := s.PreviewProviderDate(release, 1); err != nil {
					t.Fatal(err)
				}
			case "failed-write":
				if _, err := s.db.Exec(`CREATE TRIGGER fail_provider_apply BEFORE INSERT ON release_date_applications BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "failed-job-write":
				if _, err := s.db.Exec(`CREATE TRIGGER fail_provider_job BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT,'synthetic job failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "unknown-history", "duplicate-history":
				p, err := s.loadProviderDateApplicationPreview(release)
				if err != nil {
					t.Fatal(err)
				}
				d := ProviderDateDecision{Version: 1, Preview: n, PreviewedAt: p.At, ConsentedAt: p.At, Evidence: p.Evidence}
				for _, m := range p.Evidence.Members {
					d.Members = append(d.Members, ProviderDateApplicationMember{ID: m.ID, Applied: m.Approved})
				}
				b, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				field := `"Version":1,`
				if kind == "unknown-history" {
					field = `"FutureEvidence":{"keep":true},`
				}
				if _, err := s.db.Exec("INSERT INTO release_date_applications(release,body) VALUES(?,?)", release, "{"+field+string(b[1:])); err != nil {
					t.Fatal(err)
				}
			case "capacity", "capacity-bytes":
				p, err := s.loadProviderDateApplicationPreview(release)
				if err != nil {
					t.Fatal(err)
				}
				d := ProviderDateDecision{Version: 1, Preview: n, PreviewedAt: p.At, ConsentedAt: p.At, Evidence: p.Evidence}
				for _, m := range p.Evidence.Members {
					d.Members = append(d.Members, ProviderDateApplicationMember{ID: m.ID, Applied: m.Approved})
				}
				b, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "capacity" {
					for i := 0; i < maxProviderDateApplications; i++ {
						if _, err := s.db.Exec("INSERT INTO release_date_applications(release,body) VALUES(?,?)", release, string(b)); err != nil {
							t.Fatal(err)
						}
					}
				} else {
					// Valid native responses can contain unknown fields. Fill the byte
					// budget without exceeding the record count or wire limit.
					wire := d.Evidence.Response
					encode := func(padding int) []byte {
						d.Evidence.Response = strings.Replace(wire, "{", `{"nativePadding":"`+strings.Repeat("x", padding)+`",`, 1)
						data, err := json.Marshal(d)
						if err != nil {
							t.Fatal(err)
						}
						return data
					}
					large := encode(60000)
					total := 0
					for maxProviderDateApplicationBytes-total > len(large)+len(b)+100 {
						if _, err := s.db.Exec("INSERT INTO release_date_applications(release,body) VALUES(?,?)", release, string(large)); err != nil {
							t.Fatal(err)
						}
						total += len(large)
					}
					base := encode(0)
					padding := maxProviderDateApplicationBytes - total - 100 - len(base)
					if padding < 0 || padding > 60000 {
						t.Fatal("invalid capacity fixture", padding)
					}
					last := encode(padding)
					if _, err := s.db.Exec("INSERT INTO release_date_applications(release,body) VALUES(?,?)", release, string(last)); err != nil {
						t.Fatal(err)
					}
					if decisions, size, err := s.loadProviderDateDecisions(release); err != nil || len(decisions) >= maxProviderDateApplications || size != maxProviderDateApplicationBytes-100 {
						t.Fatal("invalid byte capacity evidence", len(decisions), size, err)
					}
				}
			}
			beforeJob := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			beforeEvidence := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)
			beforePreview := savedRaw(t, s, "SELECT body FROM release_date_application_previews WHERE release=?", release)
			if kind == "capacity" || kind == "capacity-bytes" {
				if _, err := s.PreviewProviderDate(release, 1); err == nil || !strings.Contains(err.Error(), "capacity") {
					t.Fatal("full history allowed a new preview", err)
				}
				if beforePreview != savedRaw(t, s, "SELECT body FROM release_date_application_previews WHERE release=?", release) {
					t.Fatal("full history replaced the earlier preview")
				}
			}
			var beforeHistory string
			if kind == "unknown-history" || kind == "duplicate-history" {
				beforeHistory = savedRaw(t, s, "SELECT body FROM release_date_applications WHERE release=?", release)
			}
			var beforeCount int
			if err := s.db.QueryRow("SELECT COUNT(*) FROM release_date_applications WHERE release=?", release).Scan(&beforeCount); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyProviderDate(release, n, true); err == nil {
				t.Fatal("unsafe apply accepted", kind)
			}
			var afterCount int
			if err := s.db.QueryRow("SELECT COUNT(*) FROM release_date_applications WHERE release=?", release).Scan(&afterCount); err != nil {
				t.Fatal(err)
			}
			if beforeHistory != "" && beforeHistory != savedRaw(t, s, "SELECT body FROM release_date_applications WHERE release=?", release) {
				t.Fatal("damaged history was rewritten", kind)
			}
			if beforeCount != afterCount || beforeJob != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) || beforeEvidence != savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release) || beforePreview != savedRaw(t, s, "SELECT body FROM release_date_application_previews WHERE release=?", release) {
				t.Fatal("failed apply changed saved data", kind)
			}
		})
	}
}

func TestProviderDateApplicationConcurrentPreviews(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	release := j.Release.ID
	n, err := s.PreviewProviderDate(release, 1)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var applyErr, previewErr error
	wg.Add(2)
	go func() { defer wg.Done(); <-start; applyErr = s.ApplyProviderDate(release, n, true) }()
	go func() { defer wg.Done(); <-start; _, previewErr = s.PreviewProviderDate(release, 1) }()
	close(start)
	wg.Wait()
	if (applyErr == nil) == (previewErr == nil) {
		t.Fatalf("concurrent apply and superseding preview must not both succeed or both fail: apply=%v preview=%v", applyErr, previewErr)
	}
	page, err := s.ProviderDateApplication(release)
	if err != nil {
		t.Fatal(err)
	}
	if applyErr == nil {
		if len(page.Decisions) != 1 || page.Preview != nil || jobAt(t, s, j.Source).Approved.Value("DATE") != "2024-02-29" {
			t.Fatal("successful application was not atomic")
		}
	} else {
		if page.Preview == nil || page.Preview.Number == n || len(page.Decisions) != 0 || jobAt(t, s, j.Source).Approved.Value("DATE") != "" {
			t.Fatal("superseding preview was not atomic")
		}
		if err := s.ApplyProviderDate(release, n, true); err == nil {
			t.Fatal("superseded preview applied")
		}
	}
}

func TestProviderDateApplicationUpdatesAllApprovedMembers(t *testing.T) {
	s, _, first, second, wire := providerApplicationFixture(t)
	defer s.Close()
	delete(second.Proposed.Tags, "DATE")
	putSource(t, s, second.Source, second.Proposed.Tags)
	hash, err := rootHash(s.input, second.Source)
	if err != nil {
		t.Fatal(err)
	}
	second.SourceHash = hash
	second.RecordingSearch.SourceHash = hash
	second.RecordingSearch.Selected.SourceHash = hash
	second.RecordingSearch.Selected.ListToken = second.RecordingSearch.ResultToken()
	if err := s.save(&second); err != nil {
		t.Fatal(err)
	}
	second = identityApprove(t, s, saveApprovalIdentity(t, s, jobAt(t, s, second.Source)), false)
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("second synthetic publication", err)
	}
	second = jobAt(t, s, second.Source)
	if second.State != "published" {
		t.Fatal(second.State, second.Message)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	page := observationPage(t, s, first.Release.ID)
	if err := s.ObserveProviderDate(t.Context(), first.Release.ID, page.Token, true); err != nil {
		t.Fatal(err)
	}
	n, err := s.PreviewProviderDate(first.Release.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyProviderDate(first.Release.ID, n, true); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{first.Source, second.Source} {
		j := jobAt(t, s, source)
		if j.State != "queued" || j.Approved.Value("DATE") != "2024-02-29" || j.FieldSources["DATE"] != "MusicBrainz" {
			t.Fatal("approved member not updated", source, j.State)
		}
	}
	p, err := s.ProviderDateApplication(first.Release.ID)
	if err != nil || len(p.Decisions) != 1 || len(p.Decisions[0].Members) != 2 || !p.Decisions[0].Members[0].Applied || !p.Decisions[0].Members[1].Applied {
		t.Fatal("incomplete application evidence", err)
	}
}
