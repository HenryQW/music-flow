package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func albumTestPriority(t *testing.T, s *Store) {
	t.Helper()
	order := s.Settings().Priority
	for i := range order {
		if order[i] == "MusicBrainz" {
			order[0], order[i] = order[i], order[0]
			break
		}
	}
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
}

func albumTestPage(t *testing.T, s *Store, release int64) ProviderAlbumPage {
	t.Helper()
	page, err := s.ProviderAlbum(release)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func albumTestSecondPublished(t *testing.T, s *Store, peer Job) Job {
	t.Helper()
	putSource(t, s, peer.Source, peer.Proposed.Tags)
	hash, err := rootHash(s.input, peer.Source)
	if err != nil {
		t.Fatal(err)
	}
	peer.SourceHash = hash
	peer.RecordingSearch.SourceHash = hash
	peer.RecordingSearch.Selected.SourceHash = hash
	peer.RecordingSearch.Selected.ListToken = peer.RecordingSearch.ResultToken()
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	peer = identityApprove(t, s, saveApprovalIdentity(t, s, jobAt(t, s, peer.Source)), false)
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("second synthetic publication", err)
	}
	peer = jobAt(t, s, peer.Source)
	if peer.State != "published" {
		t.Fatal(peer.State, peer.Message)
	}
	return peer
}

func TestProviderAlbumConsentAtomicApplicationAndRestart(t *testing.T) {
	s, reopen, first, second, wire := providerApplicationFixture(t)
	defer func() { s.Close() }()
	second = albumTestSecondPublished(t, s, second)
	first = jobAt(t, s, first.Source)
	third := identityApprovalReview(t, s, "application/c.flac", mbReleaseID, 3)
	if err := s.Join([]int64{first.ID, third.ID}, revisions(first, second, third), true, "Exact synthetic edition"); err != nil {
		t.Fatal(err)
	}
	first, second, third = jobAt(t, s, first.Source), jobAt(t, s, second.Source), jobAt(t, s, third.Source)
	release := first.Release.ID
	calls := 0
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/ws/2/release/"+mbReleaseID {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		return recordingSearchResponse(wire), nil
	})
	page := albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err == nil || calls != 0 {
		t.Fatal("unresolved higher-priority provider allowed a request", err, calls)
	}
	albumTestPriority(t, s)
	page = albumTestPage(t, s, release)
	if page.RequestBlocked != nil {
		t.Fatal(page.RequestBlocked)
	}
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, false); err == nil || calls != 0 {
		t.Fatal("request without consent", err, calls)
	}
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil || calls != 1 {
		t.Fatal("observe", err, calls)
	}
	page = albumTestPage(t, s, release)
	if page.Latest == nil || page.Latest.Status != "observed" || page.Latest.Title != "Release <observation>" || string(page.Latest.Response) != wire || len(page.Latest.Members) != 3 {
		t.Fatal("observation", page.Latest)
	}
	attempt := page.Latest.Number
	for _, consents := range [][2]bool{{false, true}, {true, false}} {
		if _, err := s.PreviewProviderAlbum(release, attempt, "Original sleeve", "Complete non-mixed performance", consents[0], consents[1]); err == nil {
			t.Fatal("missing review consent accepted")
		}
	}
	if _, err := s.PreviewProviderAlbum(release, attempt, "", "Complete non-mixed performance", true, true); err == nil {
		t.Fatal("missing written original-title evidence accepted")
	}
	if _, err := s.PreviewProviderAlbum(release, attempt, "Original sleeve", "", true, true); err == nil {
		t.Fatal("missing written non-mixed evidence accepted")
	}
	earlier, err := s.PreviewProviderAlbum(release, attempt, "Earlier sleeve", "Earlier non-mixed evidence", true, true)
	if err != nil {
		t.Fatal("earlier preview", err)
	}
	earlierRaw := savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", earlier)
	preview, err := s.PreviewProviderAlbum(release, attempt, "Original sleeve", "Complete non-mixed performance", true, true)
	if err != nil {
		t.Fatal("preview", err)
	}
	if err = s.ApplyProviderAlbum(release, earlier, true); err == nil {
		t.Fatal("superseded preview applied")
	}
	if err = s.ApplyProviderAlbum(release, preview, false); err == nil {
		t.Fatal("application without consent")
	}
	beforeFirst := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
	beforeSecond := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID)
	beforeThird := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", third.ID)
	beforeDate := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)
	beforePreview := savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", preview)
	outputFirst, err := os.ReadFile(filepath.Join(s.OutputPath, first.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	outputSecond, err := os.ReadFile(filepath.Join(s.OutputPath, second.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_second_album BEFORE UPDATE ON jobs WHEN NEW.id=%d BEGIN SELECT RAISE(ABORT,'synthetic second member failure'); END`, second.ID)
	if _, err := s.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyProviderAlbum(release, preview, true); err == nil {
		t.Fatal("injected second-member failure did not roll back")
	}
	if beforeFirst != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) || beforeSecond != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID) || beforeThird != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", third.ID) || beforePreview != savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", preview) || earlierRaw != savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", earlier) {
		t.Fatal("failed multi-member application changed saved data")
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_second_album"); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyProviderAlbum(release, preview, true); err != nil {
		t.Fatal("apply", err)
	}
	if err = s.ApplyProviderAlbum(release, preview, true); err == nil {
		t.Fatal("application replay accepted")
	}
	for _, old := range []Job{first, second} {
		got := jobAt(t, s, old.Source)
		if got.State != "queued" || got.FieldSources["ALBUM"] != "MusicBrainz" || got.Approved.Value("ALBUM") != "Release <observation>" || !reflect.DeepEqual(got.Approved.Tags["ALBUMARTIST"], old.Approved.Tags["ALBUMARTIST"]) || !reflect.DeepEqual(got.Approved.Tags["CUSTOM"], old.Approved.Tags["CUSTOM"]) {
			t.Fatal("wrong applied member", got.Source, got.State, got.FieldSources)
		}
	}
	if beforeThird != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", third.ID) || beforeDate != savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release) {
		t.Fatal("unapproved member or unrelated DATE evidence changed")
	}
	for i, old := range []Job{first, second} {
		before := [][]byte{outputFirst, outputSecond}[i]
		if after, err := os.ReadFile(filepath.Join(s.OutputPath, old.Owned[0].Path)); err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal("old output changed before processing", err)
		}
	}
	s.Close()
	s = reopen()
	page = albumTestPage(t, s, release)
	if len(page.Previews) != 2 || page.Previews[0].TitleNote != "Earlier sleeve" || earlierRaw != savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", earlier) || len(page.Decisions) != 1 || page.Decisions[0].Review.TitleNote != "Original sleeve" || page.Decisions[0].Review.NonMixedNote != "Complete non-mixed performance" || string(page.Decisions[0].Review.Attempt.Response) != wire || !page.Decisions[0].Members[0].Applied || !page.Decisions[0].Members[1].Applied || page.Decisions[0].Members[2].Applied {
		t.Fatal("application evidence did not survive restart", page.Decisions)
	}
	for _, old := range []Job{first, second} {
		if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
			t.Fatal("synthetic replacement after restart", err)
		}
		got := jobAt(t, s, old.Source)
		tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, got.Owned[0].Path))
		if err != nil || got.State != "published" || !reflect.DeepEqual(tags["ALBUM"], []string{"Release <observation>"}) {
			t.Fatal("replacement tags", got.Source, got.State, tags, err)
		}
		if hash, err := rootHash(s.input, old.Source); err != nil || hash != old.SourceHash {
			t.Fatal("synthetic source changed", err)
		}
	}
	firstDecision := savedRaw(t, s, "SELECT body FROM release_album_applications WHERE release=?", release)
	newWire := strings.Replace(wire, `"title":"Release <observation>"`, `"title":"Later original title"`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(newWire), nil })
	page = albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal("repeat observation", err)
	}
	page = albumTestPage(t, s, release)
	next, err := s.PreviewProviderAlbum(release, page.Latest.Number, "Later release sleeve", "Entire release is not mixed", true, true)
	if err != nil {
		t.Fatal("repeat preview", err)
	}
	if err := s.ApplyProviderAlbum(release, next, true); err != nil {
		t.Fatal("repeat application", err)
	}
	page = albumTestPage(t, s, release)
	if len(page.Previews) != 3 || len(page.Decisions) != 2 || firstDecision != savedRaw(t, s, "SELECT body FROM release_album_applications WHERE release=? ORDER BY id LIMIT 1", release) {
		t.Fatal("repeat refresh lost previous evidence")
	}
}

func TestProviderAlbumProtectsManualAndEqualProvenance(t *testing.T) {
	s, _, j, _, wire := providerApplicationFixture(t)
	defer s.Close()
	release := j.Release.ID
	tags := map[string][]string{"ALBUM": {"Manual release title"}, "ALBUMARTIST": j.Approved.Tags["ALBUMARTIST"]}
	if err := s.PreviewCorrection(release, tags); err != nil {
		t.Fatal(err)
	}
	correction, err := s.Correction(release)
	if err != nil || correction.Preview == nil {
		t.Fatal(err)
	}
	if err = s.ApplyCorrection(release, correction.Preview.Number, tags, "Written manual original-credit evidence"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("manual synthetic publication", err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.FieldSources["ALBUM"] != "manual" {
		t.Fatal("manual provenance missing", j.State, j.FieldSources)
	}
	albumTestPriority(t, s)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	page := albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page = albumTestPage(t, s, release)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if _, err := s.PreviewProviderAlbum(release, page.Latest.Number, "Original sleeve", "Release is not mixed", true, true); err == nil || !strings.Contains(err.Error(), "manual") {
		t.Fatal("manual correction replaced", err)
	}
	equalWire := strings.Replace(wire, `"title":"Release <observation>"`, `"title":"Manual release title"`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(equalWire), nil })
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page = albumTestPage(t, s, release)
	if _, err := s.PreviewProviderAlbum(release, page.Latest.Number, "Original sleeve", "Release is not mixed", true, true); err == nil {
		t.Fatal("equal text was treated as new provider provenance")
	}
	if before != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) || jobAt(t, s, j.Source).FieldSources["ALBUM"] != "manual" {
		t.Fatal("manual evidence changed")
	}
}

func TestProviderAlbumRejectsUnsafeEvidence(t *testing.T) {
	for _, kind := range []string{"identity", "alias", "duplicate", "unknown", "hold", "journal", "layout"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, _, wire := providerApplicationFixture(t)
			defer s.Close()
			albumTestPriority(t, s)
			release := j.Release.ID
			calls := 0
			if kind != "layout" {
				if kind == "duplicate" || kind == "unknown" {
					raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
					field := `"Revision":1,`
					if kind == "unknown" {
						field = `"FutureEvidence":{"keep":true},`
					}
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", "{"+field+raw[1:], j.ID); err != nil {
						t.Fatal(err)
					}
				} else {
					switch kind {
					case "identity":
						j.AcceptedRecordingIdentity = nil
					case "alias":
						j.Approved.Tags["Album"] = []string{"hidden extra title"}
					case "hold":
						j.State = "held"
					case "journal":
						j.Pending = &Journal{}
					}
					b, err := json.Marshal(j)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if kind == "layout" {
				wire = strings.Replace(wire, `"recording":{"id":"`+mbOther+`"`, `"recording":{"id":"`+mbRecording+`"`, 1)
			}
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				return recordingSearchResponse(wire), nil
			})
			page := albumTestPage(t, s, release)
			err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true)
			if err == nil || kind != "layout" && calls != 0 || kind == "layout" && calls != 1 {
				t.Fatal("unsafe evidence admitted", kind, err, calls)
			}
			if kind == "layout" {
				page = albumTestPage(t, s, release)
				if page.Latest == nil || page.Latest.Status != "failed" {
					t.Fatal("invalid layout did not retain failure", page.Latest)
				}
			}
		})
	}
}

func TestProviderAlbumRejectsStaleApplication(t *testing.T) {
	for _, kind := range []string{"source", "output", "member", "priority", "priority-raw"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, peer, wire := providerApplicationFixture(t)
			defer s.Close()
			albumTestPriority(t, s)
			release := j.Release.ID
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
			page := albumTestPage(t, s, release)
			if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
				t.Fatal(err)
			}
			page = albumTestPage(t, s, release)
			preview, err := s.PreviewProviderAlbum(release, page.Latest.Number, "Original sleeve", "Release is not mixed", true, true)
			if err != nil {
				t.Fatal(err)
			}
			before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			switch kind {
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("synthetic source changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := os.WriteFile(filepath.Join(s.OutputPath, j.Owned[0].Path), []byte("external edit"), 0600); err != nil {
					t.Fatal(err)
				}
			case "member":
				peer.State = "skipped"
				if err := s.save(&peer); err != nil {
					t.Fatal(err)
				}
			case "priority-raw":
				raw := savedRaw(t, s, "SELECT body FROM settings WHERE id=?", 1)
				if _, err := s.db.Exec("UPDATE settings SET body=? WHERE id=1", `{"Priority":["MusicBrainz"],`+raw[1:]); err != nil {
					t.Fatal(err)
				}
			case "priority":
				order := s.Settings().Priority
				changed := append([]string(nil), order...)
				changed[0], changed[1] = changed[1], changed[0]
				if err := s.SetPriority(changed); err != nil {
					t.Fatal(err)
				}
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.ApplyProviderAlbum(release, preview, true); err == nil {
				t.Fatal("stale application accepted", kind)
			}
			if before != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) {
				t.Fatal("stale application changed approved job")
			}
		})
	}
}

func TestProviderAlbumRetainsAbsentFailureAndLateResult(t *testing.T) {
	s, _, j, peer, wire := providerApplicationFixture(t)
	defer s.Close()
	albumTestPriority(t, s)
	release := j.Release.ID
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	page := albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page = albumTestPage(t, s, release)
	first := page.Latest.Number
	preview, err := s.PreviewProviderAlbum(release, first, "Original sleeve", "Release is not mixed", true, true)
	if err != nil {
		t.Fatal(err)
	}
	absentWire := strings.Replace(wire, `"title":"Release <observation>",`, "", 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(absentWire), nil })
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal("absent title", err)
	}
	page = albumTestPage(t, s, release)
	if page.Latest == nil || page.Latest.Status != "absent" || len(page.Attempts) != 2 || page.Blocked == nil || page.RequestBlocked != nil {
		t.Fatal("absent outcome or old preview state", page.Latest, page.Blocked, page.RequestBlocked)
	}
	if err := s.ApplyProviderAlbum(release, preview, true); err == nil {
		t.Fatal("earlier preview remained applicable after absent result")
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err == nil {
		t.Fatal("provider failure reported success")
	}
	page = albumTestPage(t, s, release)
	if page.Latest == nil || page.Latest.Status != "failed" || len(page.Attempts) != 3 || page.Attempts[0].Status != "observed" {
		t.Fatal("provider failure lost prior evidence", page.Attempts)
	}
	started, complete := make(chan struct{}), make(chan struct{})
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		close(started)
		<-complete
		return recordingSearchResponse(wire), nil
	})
	result := make(chan error, 1)
	go func() { result <- s.ObserveProviderAlbum(t.Context(), release, page.Token, true) }()
	<-started
	peer.State = "skipped"
	if err := s.save(&peer); err != nil {
		close(complete)
		t.Fatal(err)
	}
	close(complete)
	if err := <-result; err == nil {
		t.Fatal("late response after membership change accepted")
	}
	page = albumTestPage(t, s, release)
	if page.Latest == nil || page.Latest.Status != "failed" || page.Attempts[0].Status != "observed" || len(page.Attempts) != 4 {
		t.Fatal("late failure or earlier history lost", page.Attempts)
	}
	if _, err := s.PreviewProviderAlbum(release, first, "Original sleeve", "Release is not mixed", true, true); err == nil {
		t.Fatal("superseded observation accepted")
	}
}
