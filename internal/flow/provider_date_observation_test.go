package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func providerDateFixture(t *testing.T) (*Store, func() *Store, Job, Job) {
	t.Helper()
	s, reopen := testStore(t)
	j := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "approved.flac", mbReleaseID, 1)), false)
	j.State = "skipped"
	j.Approved.Tags["DATE"] = []string{"1999"}
	j.Approved.Tags["YEAR"] = []string{"1998"}
	j.FieldSources["DATE"] = "manual"
	j.TrackCorrections = map[string]TrackCorrection{"DATE": {Before: []string{"1997"}, Values: []string{"1999"}, Note: "independent manual correction", Source: j.Source, SourceHash: j.SourceHash, At: time.Now().UTC()}}
	if err := s.output.WriteFile("library/synthetic.m4a", []byte("original owned output"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "library/synthetic.m4a", Hash: digestText("original owned output")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	peer := identityApprovalReview(t, s, "unapproved.flac", mbReleaseID, 2)
	if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), true, "Synthetic exact release association"); err != nil {
		t.Fatal(err)
	}
	j, peer = jobAt(t, s, j.Source), jobAt(t, s, peer.Source)
	if err := s.PreviewDateCorrection(j.Release.ID, "2001"); err != nil {
		t.Fatal(err)
	}
	return s, reopen, j, peer
}

func dateWire(field string) string {
	return strings.Replace(recordingInspectionLayout(3, "Observed <position>"), `"media":`, field+`"media":`, 1)
}

func observationPage(t *testing.T, s *Store, release int64) ProviderDatePage {
	t.Helper()
	p, err := s.ProviderDate(release)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func savedRaw(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var b string
	if err := s.db.QueryRow(query, args...).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProviderDateObservationPreservesDecisions(t *testing.T) {
	s, reopen, j, peer := providerDateFixture(t)
	defer func() { s.Close() }()
	release := j.Release.ID
	beforeJ := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
	preview := savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", release)
	calls := 0
	body := dateWire(`"date":"2024-02-29",`)
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/ws/2/release/"+mbReleaseID {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		return recordingSearchResponse(body), nil
	})
	p := observationPage(t, s, release)
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, false); err == nil || calls != 0 {
		t.Fatal("missing consent dispatched")
	}
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err != nil {
		t.Fatal(err)
	}
	p = observationPage(t, s, release)
	if p.Attempt.Status != "observed" || p.Attempt.Observation == nil || p.Attempt.Observation.Date != "2024-02-29" || p.Attempt.Observation.Precision != "day" || p.Attempt.Observation.Response != body || len(p.Attempt.Observation.Members) != 2 || calls != 1 {
		t.Fatalf("observation %+v calls %d", p.Attempt, calls)
	}
	prior := *p.Attempt.Observation
	for _, result := range []struct{ field, status string }{
		{"", "missing"},
		{`"date":null,`, "null"},
		{`"Date":"2024",`, "ambiguous"},
		{`"date":"2024","date":"2025",`, "ambiguous"},
		{`"date":"2024-02-30",`, "invalid"},
	} {
		body = dateWire(result.field)
		if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err == nil || !strings.Contains(err.Error(), result.status) {
			t.Fatalf("%s result: %v", result.status, err)
		}
		p = observationPage(t, s, release)
		if p.Attempt.Status != "failed" || !strings.Contains(p.Attempt.Failure, result.status) || !reflect.DeepEqual(*p.Attempt.Observation, prior) {
			t.Fatal("unusable result lost prior observation", result.status)
		}
	}
	originalSource, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil {
		t.Fatal(err)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed during request"), 0600); err != nil {
			t.Fatal(err)
		}
		return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
	})
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err == nil {
		t.Fatal("stale response accepted")
	}
	p = observationPage(t, s, release)
	if p.Attempt.Status != "failed" || !reflect.DeepEqual(*p.Attempt.Observation, prior) {
		t.Fatal("stale response lost prior observation")
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), originalSource, 0600); err != nil {
		t.Fatal(err)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err == nil {
		t.Fatal("provider failure accepted")
	}
	p = observationPage(t, s, release)
	if p.Attempt.Generation != 8 || p.Attempt.Status != "failed" || !reflect.DeepEqual(*p.Attempt.Observation, prior) {
		t.Fatal("failure lost prior observation")
	}
	if beforeJ != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) || beforePeer != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) || preview != savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", release) {
		t.Fatal("observation changed jobs or correction preview")
	}
	out, err := os.ReadFile(filepath.Join(s.OutputPath, "library/synthetic.m4a"))
	if err != nil || string(out) != "original owned output" {
		t.Fatal("owned output changed", err)
	}
	s.Close()
	s = reopen()
	p = observationPage(t, s, release)
	if p.Attempt.Status != "failed" || !reflect.DeepEqual(*p.Attempt.Observation, prior) {
		t.Fatal("restart lost failed outcome or observation")
	}
}

func TestProviderDateObservationRefusesStaleEvidence(t *testing.T) {
	for _, kind := range []string{"source", "output", "member", "identity", "replaced", "during-source", "during-member", "during-output"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, peer := providerDateFixture(t)
			defer s.Close()
			p := observationPage(t, s, j.Release.ID)
			calls := 0
			change := func() {
				switch strings.TrimPrefix(kind, "during-") {
				case "source":
					if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed source"), 0600); err != nil {
						t.Fatal(err)
					}
				case "output":
					if err := s.output.WriteFile("library/synthetic.m4a", []byte("external edit"), 0600); err != nil {
						t.Fatal(err)
					}
				case "member":
					s.mu.Lock()
					peer.State = "skipped"
					err := s.save(&peer)
					s.mu.Unlock()
					if err != nil {
						t.Fatal(err)
					}
				case "identity":
					s.mu.Lock()
					j.AcceptedRecordingIdentity.Binding.SourceHash = strings.Repeat("f", 64)
					err := s.save(&j)
					s.mu.Unlock()
					if err != nil {
						t.Fatal(err)
					}
				case "replaced":
					j.State = "replaced"
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
			}
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if strings.HasPrefix(kind, "during-") {
					change()
				}
				return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
			})
			if !strings.HasPrefix(kind, "during-") {
				change()
				if kind == "replaced" {
					p = observationPage(t, s, j.Release.ID)
				}
			}
			if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil {
				t.Fatal("stale request accepted")
			}
			if strings.HasPrefix(kind, "during-") && calls != 1 || !strings.HasPrefix(kind, "during-") && calls != 0 {
				t.Fatal("wrong dispatch count", calls)
			}
			got, err := s.ProviderDate(j.Release.ID)
			if err == nil && got.Attempt != nil && got.Attempt.Observation != nil {
				t.Fatal("stale response was saved")
			}
		})
	}
}

func TestProviderDateObservationRejectsSupersededAndRestartedResponses(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprint(restart), func(t *testing.T) {
			s, reopen, j, _ := providerDateFixture(t)
			defer func() { s.Close() }()
			p := observationPage(t, s, j.Release.ID)
			entered, unblock := make(chan struct{}), make(chan struct{})
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					close(entered)
					<-unblock
					return recordingSearchResponse(dateWire(`"date":"1999",`)), nil
				}
				return recordingSearchResponse(dateWire(`"date":"2024-02",`)), nil
			})
			oldDone := make(chan error, 1)
			oldStore := s
			go func() { oldDone <- oldStore.ObserveProviderDate(context.Background(), j.Release.ID, p.Token, true) }()
			<-entered
			if restart {
				s.Close()
				s = reopen()
				p = observationPage(t, s, j.Release.ID)
				if !p.Interrupted || p.Attempt.Status != "pending" {
					t.Fatal("pending request not interrupted after restart")
				}
			} else {
				p = observationPage(t, s, j.Release.ID)
			}
			newDone := make(chan error, 1)
			if restart {
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					return recordingSearchResponse(dateWire(`"date":"2024-02",`)), nil
				})
			}
			go func() { newDone <- s.ObserveProviderDate(context.Background(), j.Release.ID, p.Token, true) }()
			deadline := time.After(5 * time.Second)
			for {
				if q := observationPage(t, s, j.Release.ID); q.Attempt.Generation == 2 {
					break
				}
				select {
				case <-deadline:
					t.Fatal("new generation not reserved")
				default:
					time.Sleep(time.Millisecond)
				}
			}
			close(unblock)
			if err := <-oldDone; err == nil {
				t.Fatal("late response accepted")
			}
			if err := <-newDone; err != nil {
				t.Fatal(err)
			}
			got := observationPage(t, s, j.Release.ID)
			if got.Attempt.Generation != 2 || got.Attempt.Observation.Date != "2024-02" || got.Attempt.Observation.Precision != "month" {
				t.Fatal("new response replaced", got.Attempt)
			}
		})
	}
}

func TestProviderDateObservationRejectsDamagedSavedEvidence(t *testing.T) {
	s, _, j, _ := providerDateFixture(t)
	defer s.Close()
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
	})
	p := observationPage(t, s, j.Release.ID)
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	original := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
	for name, broken := range map[string]string{
		"null":             strings.Replace(original, `"Status":"observed"`, `"Status":null`, 1),
		"duplicate":        strings.Replace(original, `"Version":1`, `"Version":1,"Version":1`, 1),
		"unsupported":      strings.Replace(original, `"Version":1`, `"Version":2`, 1),
		"unknown":          strings.Replace(original, `"Version":1`, `"Version":1,"extra":1`, 1),
		"oversized":        original + strings.Repeat(" ", maxProviderDateRecordBytes),
		"malformed":        `{`,
		"null-observation": strings.Replace(original, `"Observation":{`, `"Observation":null,"discarded":{`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", broken, j.Release.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ProviderDate(j.Release.ID); err == nil {
				t.Fatal("damaged evidence read")
			}
			if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil {
				t.Fatal("damaged evidence rewritten")
			}
			if got := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID); got != broken {
				t.Fatal("damaged evidence was changed")
			}
		})
	}
	if calls != 1 {
		t.Fatal("damaged evidence dispatched a request", calls)
	}
}

func TestProviderDateRechecksPacingAndRetry(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprint(retry), func(t *testing.T) {
			s, _, j, peer := providerDateFixture(t)
			defer s.Close()
			p := observationPage(t, s, j.Release.ID)
			calls := 0
			change := func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				peer.State = "skipped"
				if err := s.save(&peer); err != nil {
					t.Fatal(err)
				}
			}
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if retry && calls == 1 {
					change()
					return &http.Response{StatusCode: 503, Header: http.Header{}, Body: http.NoBody}, nil
				}
				return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
			})
			if retry {
				if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil || calls != 1 {
					t.Fatal("retry ignored member change", err, calls)
				}
				return
			}
			s.MusicBrainz.next = time.Now().Add(time.Second)
			done := make(chan error, 1)
			go func() { done <- s.ObserveProviderDate(context.Background(), j.Release.ID, p.Token, true) }()
			deadline := time.After(5 * time.Second)
			for {
				if q := observationPage(t, s, j.Release.ID); q.Attempt != nil {
					break
				}
				select {
				case <-deadline:
					t.Fatal("request not reserved")
				default:
					time.Sleep(time.Millisecond)
				}
			}
			change()
			if err := <-done; err == nil || calls != 0 {
				t.Fatal("pacing ignored member change", err, calls)
			}
		})
	}
}

func TestProviderDateNeedsEachApprovedIdentityAndPreservesOtherJournal(t *testing.T) {
	s, _, j, peer := providerDateFixture(t)
	defer s.Close()
	other := Job{Source: "pending.flac", SourceHash: digestText("pending"), State: "held", Proposed: metadata(), Pending: &Journal{Directory: "job-retained"}}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID)
	p := observationPage(t, s, j.Release.ID)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
	})
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != before {
		t.Fatal("unrelated pending journal changed")
	}
	if err := s.Approve(peer.ID, peer.Revision, shownMetadata(peer), "Separate synthetic processing approval", false, false, false, true, peer.Profile); err != nil {
		t.Fatal(err)
	}
	peer = jobAt(t, s, peer.Source)
	if peer.AcceptedRecordingIdentity != nil {
		t.Fatal("fixture unexpectedly accepted a recording identity")
	}
	peer.State = "skipped"
	peer.Approved.Tags["DATE"] = []string{"1999"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	p = observationPage(t, s, j.Release.ID)
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil || calls != 1 {
		t.Fatal("approved member without identity dispatched", err, calls)
	}
}

type cancelAfterSourceContext struct {
	context.Context
	checks int
}

func (c *cancelAfterSourceContext) Err() error {
	c.checks++
	if c.checks > 3 {
		return context.Canceled
	}
	return nil
}

func TestProviderDateOwnedHashHonorsCancellation(t *testing.T) {
	s, _, j, _ := providerDateFixture(t)
	defer s.Close()
	ctx := &cancelAfterSourceContext{Context: context.Background()}
	rows := s.correctionRowsContext(ctx, []Job{j}, map[string][]string{"DATE": j.Approved.Tags["DATE"]}, true)
	if len(rows) != 1 || rows[0].Problem == "" {
		t.Fatalf("owned output hash ignored cancellation after source read: %+v", rows)
	}
}

func TestProviderDateRequestSnapshotReceivesDeadline(t *testing.T) {
	s, _, j, _ := providerDateFixture(t)
	defer s.Close()
	jobs, _, err := s.dateSnapshot(context.Background(), j.Release.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	checked := false
	stop := errors.New("stop before provider dispatch")
	_, err = s.requestProviderDate(context.Background(), jobs, true, func(ctx context.Context) error {
		checked = true
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 25*time.Second || time.Until(deadline) <= 0 {
			t.Error("snapshot check lacks the MusicBrainz request deadline")
		}
		return stop
	})
	if !checked || !errors.Is(err, stop) {
		t.Fatalf("snapshot check not enforced: %v", err)
	}
}

func TestProviderDateEmptyReleaseKeepsEvidenceAcrossRestart(t *testing.T) {
	s, reopen, j, peer := providerDateFixture(t)
	defer func() { s.Close() }()
	p := observationPage(t, s, j.Release.ID)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
	})
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	before := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
	preview := savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", j.Release.ID)
	if err := s.Leave(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave(peer.ID, peer.Revision); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	p = observationPage(t, s, j.Release.ID)
	if len(p.Members) != 0 || p.Token != "" || p.Attempt == nil || p.Attempt.Observation == nil || p.Attempt.Observation.Date != "2024" {
		t.Fatal("historical evidence unavailable", p)
	}
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, "", true); !errors.Is(err, ErrReleaseNoMembers) {
		t.Fatal("empty release accepted request", err)
	}
	if savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != before || savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", j.Release.ID) != preview || calls != 1 {
		t.Fatal("empty release changed retained evidence or requested provider")
	}
}

func TestProviderDateHistorySurvivesFailureSupersessionRestartAndEmptyRelease(t *testing.T) {
	s, reopen, j, peer := providerDateFixture(t)
	defer func() { s.Close() }()
	release := j.Release.ID
	preview := savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", release)
	p := observationPage(t, s, release)
	body := dateWire(`"date":"2022",`)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err != nil {
		t.Fatal(err)
	}
	first := *observationPage(t, s, release).Attempt.Observation
	body = dateWire(`"date":"2023-01",`)
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err != nil {
		t.Fatal(err)
	}
	second := *observationPage(t, s, release).Attempt.Observation
	readHistory := func() []ProviderDateEvidence {
		t.Helper()
		var a struct{ History []ProviderDateEvidence }
		if err := json.Unmarshal([]byte(savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)), &a); err != nil {
			t.Fatal(err)
		}
		return a.History
	}
	if got := readHistory(); len(got) != 1 || !reflect.DeepEqual(got[0], first) {
		t.Fatalf("first success was not retained: %+v", got)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err == nil {
		t.Fatal("failed request succeeded")
	}
	if got := readHistory(); len(got) != 1 || !reflect.DeepEqual(got[0], first) || !reflect.DeepEqual(*observationPage(t, s, release).Attempt.Observation, second) {
		t.Fatal("failed request changed saved observations")
	}
	badWire := strings.Replace(dateWire(`"date":"2023",`), "Observed", "Observed\xff", 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(badWire), nil })
	if err := s.ObserveProviderDate(t.Context(), release, p.Token, true); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatal("invalid native response was accepted", err)
	}
	if got := readHistory(); len(got) != 1 || !reflect.DeepEqual(got[0], first) || !reflect.DeepEqual(*observationPage(t, s, release).Attempt.Observation, second) {
		t.Fatal("invalid native response changed saved observations")
	}
	entered, unblock := make(chan struct{}), make(chan struct{})
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			close(entered)
			<-unblock
			return recordingSearchResponse(dateWire(`"date":"2000",`)), nil
		}
		return recordingSearchResponse(dateWire(`"date":"2024-03-02",`)), nil
	})
	oldDone := make(chan error, 1)
	go func() { oldDone <- s.ObserveProviderDate(context.Background(), release, p.Token, true) }()
	<-entered
	newDone := make(chan error, 1)
	go func() { newDone <- s.ObserveProviderDate(context.Background(), release, p.Token, true) }()
	deadline := time.After(5 * time.Second)
	for observationPage(t, s, release).Attempt.Generation < 6 {
		select {
		case <-deadline:
			t.Fatal("new request not reserved")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(unblock)
	if err := <-oldDone; err == nil {
		t.Fatal("superseded response accepted")
	}
	if err := <-newDone; err != nil {
		t.Fatal(err)
	}
	if got := readHistory(); len(got) != 2 || !reflect.DeepEqual(got[0], first) || !reflect.DeepEqual(got[1], second) {
		t.Fatal("supersession changed retained evidence", got)
	}
	if observationPage(t, s, release).Attempt.Observation.Date != "2024-03-02" {
		t.Fatal("newest response missing")
	}
	s.Close()
	s = reopen()
	if got := readHistory(); len(got) != 2 || !reflect.DeepEqual(got[0], first) || !reflect.DeepEqual(got[1], second) {
		t.Fatal("restart lost history")
	}
	j, peer = jobAt(t, s, j.Source), jobAt(t, s, peer.Source)
	if err := s.Leave(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave(peer.ID, peer.Revision); err != nil {
		t.Fatal(err)
	}
	p = observationPage(t, s, release)
	if len(p.Members) != 0 || p.Token != "" || p.Attempt.Observation.Date != "2024-03-02" || len(readHistory()) != 2 {
		t.Fatal("empty release lost evidence")
	}
	if savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", release) != preview {
		t.Fatal("correction preview changed")
	}
}

func TestProviderDateHistoryRefusesDamageAndCapacityWithoutRewrite(t *testing.T) {
	s, _, j, _ := providerDateFixture(t)
	defer s.Close()
	p := observationPage(t, s, j.Release.ID)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
	})
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	original := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
	for name, history := range map[string]string{
		"null": `null`, "null item": `[null]`, "empty item": `[{}]`, "wrong type": `{}`, "duplicate history": `[],"history":[]`, "oversized": `[` + strings.Repeat(" ", maxProviderDateRecordBytes) + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			broken := strings.TrimSuffix(original, "}") + `,"History":` + history + `}`
			if _, err := s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", broken, j.Release.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ProviderDate(j.Release.ID); err == nil {
				t.Fatal("damaged history read")
			}
			if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil {
				t.Fatal("damaged history rewritten")
			}
			if savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != broken {
				t.Fatal("damaged history changed")
			}
		})
	}
	var a map[string]json.RawMessage
	if err := json.Unmarshal([]byte(original), &a); err != nil {
		t.Fatal(err)
	}
	var observation ProviderDateEvidence
	if err := json.Unmarshal(a["Observation"], &observation); err != nil {
		t.Fatal(err)
	}
	history := make([]ProviderDateEvidence, maxLayoutMembers)
	for i := range history {
		history[i] = observation
		history[i].Generation = int64(i + 1)
	}
	observation.Generation = int64(maxLayoutMembers + 1)
	a["Generation"], _ = json.Marshal(observation.Generation)
	a["Observation"], _ = json.Marshal(observation)
	one, _ := json.Marshal(history[:1])
	for name, rawHistory := range map[string]string{
		"unknown-field":          strings.Replace(string(one), `"Generation":1,`, `"Generation":1,"Unknown":true,`, 1),
		"duplicate-field":        strings.Replace(string(one), `"Generation":1,`, `"Generation":1,"Generation":1,`, 1),
		"unsupported-generation": strings.Replace(string(one), `"Generation":1,`, `"Generation":0,`, 1),
		"null-member-field":      strings.Replace(string(one), `"SourceHash":"`+observation.Members[0].SourceHash+`"`, `"SourceHash":null`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			a["History"] = json.RawMessage(rawHistory)
			broken, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", string(broken), j.Release.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = s.ProviderDate(j.Release.ID); err == nil {
				t.Fatal("damaged history read")
			}
			if err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil {
				t.Fatal("damaged history rewritten")
			}
			if savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != string(broken) {
				t.Fatal("damaged history changed")
			}
		})
	}
	// More than the history count limit must not be normalized or rewritten.
	tooMany := append(slices.Clone(history), observation)
	observation.Generation++
	a["Generation"], _ = json.Marshal(observation.Generation)
	a["Observation"], _ = json.Marshal(observation)
	a["History"], _ = json.Marshal(tooMany)
	oversized, err := json.Marshal(a)
	if err != nil || len(oversized) > maxProviderDateRecordBytes {
		t.Fatal("invalid count fixture", err)
	}
	if _, err = s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", string(oversized), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProviderDate(j.Release.ID); err == nil {
		t.Fatal("oversized history accepted")
	}
	if err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil {
		t.Fatal("oversized history rewritten")
	}
	if savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != string(oversized) {
		t.Fatal("oversized history changed")
	}

	observation.Generation--
	a["Generation"], _ = json.Marshal(observation.Generation)
	a["Observation"], _ = json.Marshal(observation)
	a["History"], _ = json.Marshal(history)
	full, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", string(full), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "capacity") {
		t.Fatalf("expected capacity refusal: %v", err)
	}
	if got := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID); got != string(full) || calls != 1 {
		t.Fatal("capacity refusal changed evidence or dispatched")
	}

	// Each native response is valid and under its own limit, but there is not
	// enough space to reserve another maximum-sized response in this record.
	large := make([]ProviderDateEvidence, 11)
	for i := range large {
		large[i] = history[i]
		large[i].Response += strings.Repeat(" ", maxReleaseInspectionWireBytes-len(large[i].Response))
	}
	observation.Generation = 12
	a["Generation"], _ = json.Marshal(observation.Generation)
	a["Observation"], _ = json.Marshal(observation)
	a["History"], _ = json.Marshal(large)
	full, err = json.Marshal(a)
	if err != nil || len(full) > maxProviderDateRecordBytes {
		t.Fatal("invalid size-capacity fixture", err, len(full))
	}
	if _, err = s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", string(full), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "capacity") {
		t.Fatalf("expected byte capacity refusal: %v", err)
	}
	if got := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID); got != string(full) || calls != 1 {
		t.Fatal("byte capacity refusal changed evidence or dispatched")
	}
}

func TestProviderDateExplicitEmptyHistoryIsNotSilentlyRewritten(t *testing.T) {
	s, _, j, _ := providerDateFixture(t)
	defer s.Close()
	p := observationPage(t, s, j.Release.ID)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(dateWire(`"date":"2024",`)), nil
	})
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	raw := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	fields["History"] = json.RawMessage(`[]`)
	changed, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE release_date_observations SET body=? WHERE release=?", string(changed), j.Release.ID); err != nil {
		t.Fatal(err)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})
	err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true)
	if err == nil {
		t.Fatal("missing date was accepted")
	}
	after := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
	if !strings.Contains(after, `"History":[]`) && after != string(changed) {
		t.Fatal("explicit empty saved history disappeared during failed request")
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(dateWire(`"date":"2025",`)), nil
	})
	if err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	p = observationPage(t, s, j.Release.ID)
	if p.Attempt.Observation.Date != "2025" || len(p.Attempt.History) != 1 || p.Attempt.History[0].Date != "2024" {
		t.Fatal("successful request lost evidence after explicit empty history")
	}
}

func TestProviderDateHistorySurvivesUnrelatedOversizedJob(t *testing.T) {
	s, _, j, peer := providerDateFixture(t)
	defer s.Close()
	p := observationPage(t, s, j.Release.ID)
	calls := 0
	body := dateWire(`"date":"2024",`)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(body), nil
	})
	if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	saved := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
	other := identityApprovalReview(t, s, "unrelated.flac", mbReleaseID, 3)
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	fields["Message"], _ = json.Marshal(strings.Repeat("x", MaxInitialRecordBytes))
	changed, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	for name, broken := range map[string]string{
		"oversized":              string(changed),
		"unsupported membership": strings.TrimSuffix(raw, "}") + `,"Release":{"ID":1,"Note":null}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", broken, other.ID); err != nil {
				t.Fatal(err)
			}
			got, err := s.ProviderDate(j.Release.ID)
			if err != nil || !got.MembershipUnknown || got.Attempt == nil || got.Attempt.Observation == nil || got.Attempt.Observation.Response != body || got.Token != "" || len(got.Members) != 0 {
				t.Fatalf("retained observation unavailable or request not disabled: %v", err)
			}
			if err = s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err == nil || calls != 1 || savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != saved {
				t.Fatal("uncertain membership dispatched or rewrote evidence", err)
			}
		})
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, other.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Leave(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	if err = s.Leave(peer.ID, peer.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(changed), other.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.ProviderDate(j.Release.ID)
	if err != nil || !got.MembershipUnknown || got.Token != "" || got.Attempt == nil || got.Attempt.Observation == nil || got.Attempt.Observation.Response != body {
		t.Fatal("uncertain empty-release evidence unavailable", err)
	}
}

type cancelDuringDateSnapshot struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *cancelDuringDateSnapshot) Err() error {
	c.checks++
	if c.checks == 3 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestProviderDateSavedMemberChecksHonorCancellation(t *testing.T) {
	s, _, j, peer := providerDateFixture(t)
	defer s.Close()
	beforeJ := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
	preview := savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", j.Release.ID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checked := &cancelDuringDateSnapshot{Context: ctx, cancel: cancel}
	_, _, err := s.dateSnapshot(checked, j.Release.ID, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("saved member validation did not stop on cancellation: %v", err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != beforeJ || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != beforePeer || savedRaw(t, s, "SELECT body FROM release_previews WHERE release=?", j.Release.ID) != preview {
		t.Fatal("canceled saved member validation changed evidence")
	}
}
