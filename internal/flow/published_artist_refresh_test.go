package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.senan.xyz/taglib"
)

func publishedArtistFixture(t *testing.T, s *Store, both bool) Job {
	t.Helper()
	j := identityApprove(t, s, artistPriorityReview(t, s, both), false)
	path := "library/Synthetic.m4a"
	if err := os.MkdirAll(filepath.Join(s.OutputPath, "library"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.OutputPath, path), []byte("synthetic owned output"), 0600); err != nil {
		t.Fatal(err)
	}
	j.State, j.Owned = "published", []OwnedFile{{Path: path, Hash: digestText("synthetic owned output")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}

func artistITunesLiteral(artist string) string {
	// No title or album-artist dependency. This is literal provider wire data.
	return `{"results":[{"wrapperType":"collection","collectionId":20},{"wrapperType":"track","kind":"song","collectionId":20,"trackId":30,"discNumber":1,"discCount":1,"trackNumber":3,"trackCount":3,"trackTimeMillis":1000,` + artist + `}]}`
}

func artistFreshTransports(t *testing.T, s *Store, itunes, mb string, calls *[]string) {
	t.Helper()
	s.Catalogue.limit = 1000
	s.Catalogue.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		*calls = append(*calls, "iTunes")
		if r.URL.Path != "/lookup" || r.URL.Query().Get("id") != "20" || r.URL.Query().Get("country") != "JP" {
			t.Error("not exact artist authority", r.URL)
		}
		if itunes == "provider-failure" {
			return &http.Response{StatusCode: 403, Body: recordingSearchResponse("").Body}, nil
		}
		return recordingSearchResponse(itunes), nil
	})}
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		*calls = append(*calls, "MusicBrainz")
		if r.URL.Path != "/ws/2/release/"+mbReleaseID || r.URL.Query().Get("inc") != "recordings artist-credits" {
			t.Error("not exact track-credit lookup", r.URL)
		}
		if mb == "provider-failure" {
			return &http.Response{StatusCode: 403, Body: recordingSearchResponse("").Body}, nil
		}
		return recordingSearchResponse(mb), nil
	})
}

func previewArtists(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func applyArtists(s *Store, j Job, artist, representation, applicability bool) error {
	return s.ApplyPriorityArtistRefresh(j.ID, j.Revision, j.Refresh.Number, strings.Join(s.Settings().Priority, "|"), j.PriorityArtistPreviewToken(), "Independent fresh exact-edition original/performance credits", artistApplicabilityEvidence, artist, representation, applicability)
}

func overwriteArtistJob(t *testing.T, s *Store, j Job) {
	t.Helper()
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPublishedArtistPriorityRespectsLock(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := publishedArtistFixture(t, s, true)
	calls := []string{}
	artistFreshTransports(t, s, artistITunesLiteral(`"artistName":"Fresh artist"`), trackCreditWire(), &calls)
	j = previewArtists(t, s, j)
	if !j.PriorityArtistOffered() {
		t.Fatal("expected changed artist preview")
	}
	before, files := *j.Approved, recoveryFiles(t, s)
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"ARTIST": {Locked: true}}, nil); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.PriorityArtistRefreshable() || j.PriorityArtistOffered() {
		t.Fatal("locked artist must not offer refresh or application")
	}
	callsBefore := len(calls)
	if err := s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err == nil || len(calls) != callsBefore {
		t.Fatal("locked artist preview must fail without provider requests")
	}
	if err := applyArtists(s, j, true, true, true); err == nil {
		t.Fatal("locked artist preview must not apply")
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if j.PriorityArtistRefreshable() || !j.FieldPolicies["ARTIST"].Locked || !reflect.DeepEqual(before, *j.Approved) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("restart changed the locked approval or published files")
	}
}

func TestPublishedArtistPriorityBothOrdersAndAtomicApplication(t *testing.T) {
	for _, mbFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(mbFirst), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := publishedArtistFixture(t, s, true)
			if mbFirst {
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			calls := []string{}
			artistFreshTransports(t, s, artistITunesLiteral(`"artistName":"Fresh store <artist>"`), strings.Replace(trackCreditWire(), "Composer <credited>", "Fresh <artist>", 1), &calls)
			before, files, historic := j, recoveryFiles(t, s), j.ArtistResolution
			j = previewArtists(t, s, j)
			provider, values := "iTunes", []string{"Fresh store <artist>"}
			if mbFirst {
				provider, values = "MusicBrainz", []string{"Fresh <artist>", "Second exact"}
			}
			if !slices.Equal(calls, []string{provider}) || j.Refresh.Artist.Provider != provider || !slices.Equal(j.Refresh.Artist.Values, values) || j.Refresh.Artist.Outcomes[1].Attempt != "unqueried" || !reflect.DeepEqual(before.Approved, j.Approved) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("priority/preview changed unrelated state", calls, j.Refresh.Artist)
			}
			if err := applyArtists(s, j, false, true, true); err == nil {
				t.Fatal("missing artist consent accepted")
			}
			if mbFirst {
				for _, consent := range [][2]bool{{false, true}, {true, false}} {
					if applyArtists(s, j, true, consent[0], consent[1]) == nil {
						t.Fatal("independent MB consent omitted")
					}
				}
			}
			for _, trigger := range []string{"BEFORE UPDATE ON jobs", "BEFORE INSERT ON history"} {
				if _, err := s.db.Exec("CREATE TRIGGER refuse_artist " + trigger + " BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
					t.Fatal(err)
				}
				raw := initialRawState(t, s)
				if applyArtists(s, j, true, true, true) == nil || !reflect.DeepEqual(raw, initialRawState(t, s)) {
					t.Fatal("failed transaction changed approval or History")
				}
				if _, err := s.db.Exec("DROP TRIGGER refuse_artist"); err != nil {
					t.Fatal(err)
				}
			}
			if err := applyArtists(s, j, true, true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "queued" || j.FieldSources["ARTIST"] != provider || !slices.Equal(j.Approved.Tags["ARTIST"], values) || j.RefreshedArtist == nil || j.RefreshedArtist.ArtistAt.IsZero() || !reflect.DeepEqual(historic, j.ArtistResolution) || !reflect.DeepEqual(before.Owned, j.Owned) || before.Profile != j.Profile || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("apply changed protected fields/evidence")
			}
			for key, value := range before.Approved.Tags {
				if key != "ARTIST" && !reflect.DeepEqual(value, j.Approved.Tags[key]) {
					t.Fatal("changed unrelated metadata", key)
				}
			}
			if !reflect.DeepEqual(before.AcceptedRecordingIdentity, j.AcceptedRecordingIdentity) || !reflect.DeepEqual(before.TitleResolution, j.TitleResolution) || before.RefreshNote != j.RefreshNote {
				t.Fatal("artist consent entered identity/title authority")
			}
			saved := j
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(saved, j) {
				t.Fatal("restart changed decision or consents")
			}
		})
	}
}

func TestPublishedArtistPriorityAbsenceMalformedFailureAndFallback(t *testing.T) {
	credit := `"artist-credit":[{"name":"Composer <credited>","joinphrase":" feat. ","artist":{"id":"` + mbOther + `","name":"Canonical name is not credit"}},{"name":"Second exact","joinphrase":"","artist":{"id":"` + mbRecording + `"}}]`
	cases := []struct{ name, wire, attempt, presence string }{
		{"missing", strings.Replace(trackCreditWire(), credit+",", "", 1), "succeeded", "missing"},
		{"null", strings.Replace(trackCreditWire(), credit, `"artist-credit":null`, 1), "succeeded", "null"},
		{"empty", strings.Replace(trackCreditWire(), credit, `"artist-credit":[]`, 1), "succeeded", "empty"},
		{"malformed", strings.Replace(trackCreditWire(), `"joinphrase":" feat. "`, `"joinphrase":null`, 1), "malformed", "unknown"},
		{"provider", "provider-failure", "failed", "unknown"},
		{"duplicate names", strings.Replace(trackCreditWire(), `"name":"Second exact"`, `"name":"Composer <credited>"`, 1), "succeeded", "supplied"},
		{"duplicate IDs", strings.Replace(trackCreditWire(), `"id":"`+mbRecording+`"}}]`, `"id":"`+mbOther+`"}}]`, 1), "succeeded", "supplied"},
		{"final join", strings.Replace(trackCreditWire(), `"name":"Second exact","joinphrase":""`, `"name":"Second exact","joinphrase":" and "`, 1), "succeeded", "supplied"},
		{"incomplete inventory", strings.Replace(trackCreditWire(), `"track-count":3`, `"track-count":4`, 1), "malformed", "unknown"},
		{"sibling invalid", strings.Replace(trackCreditWire(), `"name":"First only"`, `"name":null`, 1), "malformed", "unknown"},
		{"duration conflict", strings.Replace(trackCreditWire(), `"length":1000`, `"length":9999`, 1), "succeeded", "supplied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedArtistFixture(t, s, true)
			order := s.Settings().Priority
			order[0], order[1] = order[1], order[0]
			if err := s.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			calls := []string{}
			artistFreshTransports(t, s, artistITunesLiteral(`"artistName":"Fallback"`), tc.wire, &calls)
			j = previewArtists(t, s, j)
			o := j.Refresh.Artist.Outcomes[0]
			if !slices.Equal(calls, []string{"MusicBrainz", "iTunes"}) || j.Refresh.Artist.Provider != "iTunes" || o.Attempt != tc.attempt || o.Presence != tc.presence || o.Eligibility != "ineligible" {
				t.Fatal("fallback hid distinct failure/absence", calls, o)
			}
			if tc.attempt == "failed" || tc.attempt == "malformed" {
				if o.Failure == "" {
					t.Fatal("missing exact higher source failure")
				}
			}
			if err := applyArtists(s, j, true, false, false); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.RefreshedArtist.Preview.Outcomes[0].Attempt != tc.attempt {
				t.Fatal("application lost higher source outcome")
			}
		})
	}
	for _, tc := range []struct{ name, field, presence, attempt string }{
		{"missing", "", "missing", "succeeded"}, {"null", `"artistName":null`, "null", "succeeded"}, {"empty", `"artistName":""`, "empty", "succeeded"}, {"absent track", `"artistName":"x"`, "absent", "succeeded"}, {"malformed", `"artistName":{}`, "unknown", "malformed"}, {"duplicate", `"artistName":"x","ARTISTNAME":"other"`, "unknown", "malformed"},
		{"provider failure", "provider-failure", "unknown", "failed"},
	} {
		t.Run("itunes/"+tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedArtistFixture(t, s, true)
			calls := []string{}
			wire := artistITunesLiteral(tc.field)
			if tc.field == "provider-failure" {
				wire = tc.field
			}
			if tc.field == "" {
				wire = strings.Replace(wire, `,}]}`, `}]}`, 1)
			}
			if tc.name == "absent track" {
				wire = strings.Replace(wire, `"trackId":30`, `"trackId":31`, 1)
			}
			artistFreshTransports(t, s, wire, strings.Replace(trackCreditWire(), "Composer <credited>", "Fresh artist", 1), &calls)
			j = previewArtists(t, s, j)
			o := j.Refresh.Artist.Outcomes[0]
			if !slices.Equal(calls, []string{"iTunes", "MusicBrainz"}) || j.Refresh.Artist.Provider != "MusicBrainz" || o.Presence != tc.presence || o.Attempt != tc.attempt {
				t.Fatal("iTunes absent/malformed collapsed", calls, o)
			}
		})
	}
}

func TestPublishedArtistPriorityUnchangedAndNoSuccessKeepApproval(t *testing.T) {
	for _, provider := range []string{"iTunes", "MusicBrainz", "none"} {
		t.Run(provider, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedArtistFixture(t, s, true)
			if provider == "MusicBrainz" {
				j.Approved.Tags["ARTIST"] = []string{"Composer <credited>", "Second exact"}
				j.FieldSources["ARTIST"] = "imported"
				overwriteArtistJob(t, s, j)
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			wire, mb := artistITunesLiteral(`"artistName":"Independent store artist"`), trackCreditWire()
			if provider == "none" {
				wire, mb = artistITunesLiteral(`"artistName":null`), "provider-failure"
			}
			calls := []string{}
			artistFreshTransports(t, s, wire, mb, &calls)
			before := j
			j = previewArtists(t, s, j)
			if j.PriorityArtistOffered() || !reflect.DeepEqual(j.Approved, before.Approved) || !reflect.DeepEqual(j.FieldSources, before.FieldSources) || j.RefreshedArtist != nil {
				t.Fatal("unchanged/failure changed provenance")
			}
			if provider != "none" && (len(calls) != 1 || j.Refresh.Artist.Provider != provider) {
				t.Fatal("unchanged list did not stop lookup", calls)
			}
			raw := initialRawState(t, s)
			if applyArtists(s, j, true, true, true) == nil || !reflect.DeepEqual(raw, initialRawState(t, s)) {
				t.Fatal("unchanged array created decision")
			}
		})
	}
}

func TestPublishedArtistPriorityAuthoritiesAndStartRefusals(t *testing.T) {
	for _, why := range []string{"manual equal", "correction equal", "classical", "classification", "no approval", "pending", "no output", "old iTunes source", "old iTunes hash", "title only", "identity only", "invalid lower MB consent", "invalid lower MB inventory", "invalid lower iTunes consent", "unsealed choice", "absent representation", "absent applicability", "source bytes", "output bytes", "order"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedArtistFixture(t, s, true)
			var mb *ArtistOutcome
			for i := range j.ArtistResolution.Outcomes {
				if j.ArtistResolution.Outcomes[i].Source == "MusicBrainz" {
					mb = &j.ArtistResolution.Outcomes[i]
				}
			}
			order := strings.Join(s.Settings().Priority, "|")
			switch why {
			case "manual equal":
				j.FieldSources["ARTIST"] = "manual"
			case "correction equal":
				j.TrackCorrections = map[string]TrackCorrection{"ARTIST": {Values: j.Approved.Tags["ARTIST"], At: time.Now()}}
			case "classical":
				j.Classical = &ClassicalMapping{}
			case "classification":
				j.DraftClassification = &ClassificationDraft{}
			case "no approval":
				j.ApprovedSourceHash = ""
			case "pending":
				j.Pending = &Journal{}
			case "no output":
				j.Owned = nil
			case "old iTunes source":
				j.ITunesArtist.Source = "older.flac"
				j.ArtistResolution = nil
			case "old iTunes hash":
				j.ITunesArtist.Selection.SourceHash = "old"
				j.ArtistResolution = nil
			case "title only":
				j.ITunesTitle = &ITunesTitleChoice{Selection: j.ITunesArtist.Selection, At: time.Now(), Note: "Title only"}
				j.ITunesArtist = nil
				j.ArtistResolution = nil
			case "identity only":
				j.ITunesArtist = nil
				j.ArtistResolution = nil
			case "invalid lower MB consent":
				mb.MusicBrainz.ArtistAt = time.Time{}
			case "invalid lower MB inventory":
				mb.Observation.Inventory.Millis["00000001-0000-4000-8000-000000000000"] = 9999
			case "invalid lower iTunes consent":
				j.ITunesArtist.At = time.Time{}
				orderValues := s.Settings().Priority
				orderValues[0], orderValues[1] = orderValues[1], orderValues[0]
				if err := s.SetPriority(orderValues); err != nil {
					t.Fatal(err)
				}
				order = strings.Join(orderValues, "|")
			case "unsealed choice":
				mb.MusicBrainz.Seal = "bad"
			case "absent representation":
				mb.MusicBrainz.RepresentationAt = time.Time{}
			case "absent applicability":
				mb.MusicBrainz.ApplicabilityAt = time.Time{}
			case "source bytes":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output bytes":
				if err := os.WriteFile(filepath.Join(s.OutputPath, j.Owned[0].Path), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "order":
				order = "wrong"
			}
			overwriteArtistJob(t, s, j)
			raw := initialRawState(t, s)
			calls := []string{}
			artistFreshTransports(t, s, artistITunesLiteral(`"artistName":"Fresh"`), trackCreditWire(), &calls)
			if err := s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, order); err == nil || len(calls) != 0 || !reflect.DeepEqual(raw, initialRawState(t, s)) {
				t.Fatal("unsafe admission changed state or sent", err, calls)
			}
		})
	}
	// The artist-specific decision, not title or raw selected candidate, owns
	// the request even when those other identities disagree.
	s, _ := testStore(t)
	defer s.Close()
	j := publishedArtistFixture(t, s, true)
	j.ITunesTitle = &ITunesTitleChoice{Selection: Selection{Candidate: Candidate{TrackID: 999, CollectionID: 888, Store: "US", Title: j.Approved.Value("TITLE")}}}
	j.FieldSources["TITLE"] = "iTunes"
	j.Selected = &j.ITunesTitle.Selection
	overwriteArtistJob(t, s, j)
	calls := []string{}
	artistFreshTransports(t, s, artistITunesLiteral(`"artistName":"Artist-specific"`), trackCreditWire(), &calls)
	j = previewArtists(t, s, j)
	if !slices.Equal(calls, []string{"iTunes"}) || j.Refresh.Artist.Outcomes[0].Selection.TrackID != 30 {
		t.Fatal("used title or raw candidate authority")
	}
}

func TestPublishedArtistPriorityStaleAtEveryBoundary(t *testing.T) {
	for _, boundary := range []string{"admission", "dispatch", "pacing", "retry", "response", "apply"} {
		for _, mutation := range []string{"order", "source", "output", "consent", "release", "revision"} {
			t.Run(boundary+"/"+mutation, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := publishedArtistFixture(t, s, false)
				synctest.Test(t, func(t *testing.T) {
					s.slots = make(chan struct{}, 2)
					calls := 0
					s.MusicBrainz.dispatch = make(chan struct{}, 1)
					s.MusicBrainz.interval = 0
					s.MusicBrainz.next = time.Time{}
					mutate := func() {
						current := jobAt(t, s, j.Source)
						switch mutation {
						case "order":
							order := s.Settings().Priority
							order[0], order[1] = order[1], order[0]
							if err := s.SetPriority(order); err != nil {
								t.Fatal(err)
							}
						case "source":
							if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned"), 0600); err != nil {
								t.Fatal(err)
							}
						case "output":
							if err := os.WriteFile(filepath.Join(s.OutputPath, j.Owned[0].Path), []byte("external"), 0600); err != nil {
								t.Fatal(err)
							}
						case "consent":
							current.ArtistResolution.Outcomes[1].MusicBrainz.ApplicabilityNote = "Changed without revision"
							overwriteArtistJob(t, s, current)
						case "release":
							current.Release = &Membership{ID: 17, At: time.Now(), Note: "Changed association"}
							overwriteArtistJob(t, s, current)
						case "revision":
							current.Revision++
							overwriteArtistJob(t, s, current)
						}
					}
					recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
						calls++
						if boundary == "retry" {
							mutate()
							return &http.Response{StatusCode: 500, Body: recordingSearchResponse("").Body}, nil
						}
						if boundary == "response" {
							mutate()
						}
						return recordingSearchResponse(strings.Replace(trackCreditWire(), "Composer <credited>", "Fresh", 1)), nil
					})
					if boundary == "admission" {
						s.slots <- struct{}{}
						s.slots <- struct{}{}
					}
					if boundary == "dispatch" {
						s.MusicBrainz.dispatch <- struct{}{}
					}
					if boundary == "pacing" {
						s.MusicBrainz.next = time.Now().Add(time.Second)
					}
					var err error
					done := make(chan struct{})
					go func() {
						err = s.PreviewPriorityArtistRefresh(context.Background(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
						close(done)
					}()
					if boundary == "admission" || boundary == "dispatch" || boundary == "pacing" {
						synctest.Wait()
						mutate()
						if boundary == "admission" {
							<-s.slots
							<-s.slots
						}
						if boundary == "dispatch" {
							<-s.MusicBrainz.dispatch
						}
					}
					<-done
					if boundary == "apply" {
						if err != nil {
							t.Fatal(err)
						}
						current := jobAt(t, s, j.Source)
						mutate()
						err = applyArtists(s, current, true, true, true)
					}
					if err == nil || calls > 1 || boundary != "apply" && jobAt(t, s, j.Source).Refresh.Artist.Complete {
						t.Fatal("stale authority admitted or saved late result", err, calls)
					}
					if boundary == "admission" || boundary == "dispatch" || boundary == "pacing" {
						if calls != 0 {
							t.Fatal("stale request sent", calls)
						}
					}
					current := jobAt(t, s, j.Source)
					if !reflect.DeepEqual(current.Approved, j.Approved) || current.RefreshedArtist != nil {
						t.Fatal("stale consent changed approval")
					}
				})
			})
		}
	}
}

func TestPublishedArtistPriorityOversizedITunesSelection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := publishedArtistFixture(t, s, true)
	if err := j.CanPriorityArtistRefresh(); err != nil {
		t.Fatal("fixture needs valid independently reviewed artist authority", err)
	}
	// Both unused text fields are valid strings. Their complete selection
	// exceeds the evidence limit, while the projected job still fits.
	wire := artistITunesLiteral(`"artistName":"Fresh valid artist","trackName":"` + strings.Repeat("t", 65536) + `","collectionName":"` + strings.Repeat("a", 65536) + `"`)
	calls := 0
	var incomplete []string
	s.Catalogue.limit = 1000
	s.Catalogue.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/lookup" || r.URL.Query().Get("id") != "20" || r.URL.Query().Get("country") != "JP" {
			t.Error("request did not use the independent artist identity", r.URL)
		}
		incomplete = initialRawState(t, s)
		return recordingSearchResponse(wire), nil
	})}
	err := s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
	if err == nil || !strings.Contains(err.Error(), "131072") {
		t.Fatal("oversized fresh iTunes selection did not receive the evidence-size refusal", err)
	}
	current := jobAt(t, s, j.Source)
	if calls != 1 || current.Refresh == nil || current.Refresh.Artist.Complete || current.Refresh.Failure == "" || !reflect.DeepEqual(j.Approved, current.Approved) || !reflect.DeepEqual(incomplete, initialRawState(t, s)) {
		t.Fatal("size refusal changed the incomplete preview, approval or History", calls)
	}
}

func TestPublishedArtistPriorityCancellationCapacityAndFinalWrite(t *testing.T) {
	for _, mode := range []string{"cancel", "current capacity", "projected capacity", "response capacity", "observation capacity", "start write", "final write"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedArtistFixture(t, s, false)
			calls := 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			if mode == "current capacity" {
				j.Message = strings.Repeat("x", MaxInitialRecordBytes)
				overwriteArtistJob(t, s, j)
			}
			if mode == "projected capacity" {
				raw, _ := json.Marshal(j)
				j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(raw)-1000)}
				overwriteArtistJob(t, s, j)
			}
			if mode == "response capacity" {
				var err error
				j, err = s.beginArtistRefresh(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(j)
				j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(raw)-1500)}
				overwriteArtistJob(t, s, j)
			}
			if mode == "start write" {
				if _, err := s.db.Exec("CREATE TRIGGER refuse_artist BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			state := initialRawState(t, s)
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if mode == "final write" {
					if _, err := s.db.Exec("CREATE TRIGGER refuse_artist BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
						t.Fatal(err)
					}
				}
				wire := strings.Replace(trackCreditWire(), "Composer <credited>", "Fresh", 1)
				if mode == "response capacity" {
					var root map[string]any
					if err := json.Unmarshal([]byte(wire), &root); err != nil {
						t.Fatal(err)
					}
					tracks := root["media"].([]any)[0].(map[string]any)["tracks"].([]any)
					for _, track := range tracks {
						track.(map[string]any)["title"] = strings.Repeat("a", 1024)
					}
					raw, _ := json.Marshal(root)
					wire = string(raw)
				}
				if mode == "observation capacity" {
					wire = recordingInspectionLayout(200, strings.Repeat("x", 1024))
				}
				if mode == "final write" || mode == "response capacity" || mode == "observation capacity" {
					state = initialRawState(t, s)
				}
				return recordingSearchResponse(wire), nil
			})
			err := s.PreviewPriorityArtistRefresh(ctx, j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
			if err == nil {
				t.Fatal("failure hidden", mode)
			}
			current := jobAt(t, s, j.Source)
			if !reflect.DeepEqual(j.Approved, current.Approved) || current.RefreshedArtist != nil {
				t.Fatal("failure changed approved values")
			}
			if mode == "start write" || mode == "final write" || mode == "response capacity" || mode == "observation capacity" {
				if !reflect.DeepEqual(state, initialRawState(t, s)) {
					t.Fatal("refusal lost the complete saved state or History", mode)
				}
			}
			if mode == "observation capacity" && !strings.Contains(err.Error(), "131072") {
				t.Fatal("did not exercise complete observation byte limit", err)
			}
			if mode == "response capacity" && !strings.Contains(err.Error(), "524288") {
				t.Fatal("did not exercise complete projected job limit", err)
			}
			if mode == "start write" || mode == "current capacity" || mode == "projected capacity" {
				if calls != 0 {
					t.Fatal("capacity admitted network")
				}
			}
			if mode == "cancel" && (calls != 0 || current.Refresh.Failure == "" || current.Refresh.Artist.Complete) {
				t.Fatal("local cancellation became provider evidence")
			}
		})
	}
}

func TestPublishedArtistPriorityNativePublicationAndLifecycle(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	// Replace only this test's synthetic input before any identity/artist consent.
	j := identityApprovalReview(t, s, "native.flac", mbReleaseID, 3)
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", path); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(path, j.Proposed.Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	j.SourceHash, _ = fileHash(path)
	j.RecordingSearch.SourceHash = j.SourceHash
	j.RecordingSearch.Selected.SourceHash = j.SourceHash
	j.RecordingSearch.Selected.ListToken = j.RecordingSearch.ResultToken()
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = reviewedTrackArtists(t, s, observeTrackCredit(t, s, saveApprovalIdentity(t, s, j)))
	j = identityApprove(t, s, j, false)
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	hash, _ := fileHash(path)
	historic := j.ArtistResolution
	calls := []string{}
	artistFreshTransports(t, s, artistITunesLiteral(`"artistName":"unused"`), strings.Replace(trackCreditWire(), "Composer <credited>", "Fresh exact name", 1), &calls)
	j = previewArtists(t, s, j)
	if err := applyArtists(s, j, true, true, true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !slices.Equal(m.Tags["ARTIST"], []string{"Fresh exact name", "Second exact"}) {
		t.Fatal("native read-back changed ordered array", err, m.Tags["ARTIST"])
	}
	decision := j.RefreshedArtist
	if err = s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if !reflect.DeepEqual(decision, j.RefreshedArtist) || !reflect.DeepEqual(historic, j.ArtistResolution) || len(calls) != 1 {
		t.Fatal("rebuild changed evidence or queried")
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(decision, j.RefreshedArtist) {
		t.Fatal("restart lost decision")
	}
	if now, _ := fileHash(path); now != hash {
		t.Fatal("publication altered source")
	}
	// An explicitly reviewed same-identity source upgrade retains evidence,
	// but never rebinds historical artist consent to its new source hash.
	if err = taglib.WriteTags(path, map[string][]string{"TITLE": {"Synthetic upgraded bytes"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err = s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and exact edition upgrade", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.PriorityArtistRefreshable() || !reflect.DeepEqual(decision, j.RefreshedArtist) || !reflect.DeepEqual(historic, j.ArtistResolution) {
		t.Fatal("upgrade rebound historical artist authority", j.CanPriorityArtistRefresh())
	}
	// A new path can keep historical decisions, but cannot inherit lookup authority.
	other := filepath.Join(s.InputPath, "linked.flac")
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(other, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	newJob := jobAt(t, s, "linked.flac")
	if err = s.Link(newJob.ID, newJob.Revision, j.ID, j.Revision, "Same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	linked := jobAt(t, s, newJob.Source)
	if !reflect.DeepEqual(linked.RefreshedArtist, decision) {
		t.Fatal("link lost current provenance")
	}
	if err = s.CancelLink(linked.ID, linked.Revision, j.ID, linked.LinkPrior.TargetRevision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	newJob = jobAt(t, s, newJob.Source)
	if newJob.RefreshedArtist != nil || !reflect.DeepEqual(j.RefreshedArtist, decision) {
		t.Fatal("exact cancellation changed provenance")
	}
	if err = s.Link(newJob.ID, newJob.Revision, j.ID, j.Revision, "Same recording and edition again"); err != nil {
		t.Fatal(err)
	}
	linked = jobAt(t, s, newJob.Source)
	if err = s.Approve(linked.ID, linked.Revision, *linked.Approved, "Separate approval of linked source", true, false, false, true, linked.Profile); err != nil {
		t.Fatal(err)
	}
	// Process exactly the linked member; the previous owner remains replaced.
	if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
		t.Fatal(ran, err)
	}
	linked = jobAt(t, s, newJob.Source)
	if linked.PriorityArtistRefreshable() || !reflect.DeepEqual(linked.RefreshedArtist, decision) || linked.State != "published" {
		t.Fatal("old-version link gained artist lookup authority", linked.CanPriorityArtistRefresh(), linked.Message)
	}
	if err = taglib.WriteTags(other, map[string][]string{"TITLE": {"Changed source"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	linked = jobAt(t, s, linked.Source)
	if err = s.DecideIdentity(linked.ID, linked.Revision, true, nil, "Different performance"); err != nil {
		t.Fatal(err)
	}
	linked = jobAt(t, s, linked.Source)
	if err = s.Approve(linked.ID, linked.Revision, shownMetadata(linked), "New identity approval", false, false, false, true, linked.Profile); err != nil {
		t.Fatal(err)
	}
	linked = jobAt(t, s, linked.Source)
	if linked.RefreshedArtist != nil || linked.ArtistResolution != nil || linked.ITunesArtist != nil {
		t.Fatal("different identity inherited artist authority")
	}
}

func TestPublishedArtistPriorityITunesBoundaries(t *testing.T) {
	for _, boundary := range []string{"dispatch", "pacing", "retry", "response"} {
		for _, change := range []string{"source", "nonwinning consent"} {
			t.Run(boundary+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := publishedArtistFixture(t, s, true)
				synctest.Test(t, func(t *testing.T) {
					s.slots, s.Catalogue.dispatch = make(chan struct{}, 2), make(chan struct{}, 1)
					s.Catalogue.limit, s.Catalogue.calls = 1000, nil
					calls := 0
					mutate := func() {
						if change == "source" {
							if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned"), 0600); err != nil {
								t.Error(err)
							}
						} else {
							current := jobAt(t, s, j.Source)
							current.ArtistResolution.Outcomes[1].MusicBrainz.ArtistAt = time.Time{}
							overwriteArtistJob(t, s, current)
						}
					}
					s.Catalogue.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
						calls++
						if boundary == "retry" || boundary == "response" {
							mutate()
						}
						r := recordingSearchResponse(artistITunesLiteral(`"artistName":"Fresh"`))
						if boundary == "retry" {
							r.StatusCode = 500
						}
						return r, nil
					})}
					if boundary == "dispatch" {
						s.Catalogue.dispatch <- struct{}{}
					}
					if boundary == "pacing" {
						s.Catalogue.limit, s.Catalogue.window, s.Catalogue.calls = 1, time.Second, []time.Time{time.Now()}
					}
					done := make(chan error, 1)
					go func() {
						done <- s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
					}()
					if boundary == "dispatch" || boundary == "pacing" {
						synctest.Wait()
						mutate()
						if boundary == "dispatch" {
							<-s.Catalogue.dispatch
						}
					}
					if err := <-done; err == nil || calls > 1 {
						t.Fatal("stale iTunes request/late result", err, calls)
					}
					if (boundary == "dispatch" || boundary == "pacing") && calls != 0 {
						t.Fatal("iTunes overtook final source check")
					}
					if current := jobAt(t, s, j.Source); current.Refresh.Artist.Complete || !reflect.DeepEqual(current.Approved, j.Approved) {
						t.Fatal("iTunes stale result changed approval")
					}
				})
			})
		}
	}
}

func TestPublishedArtistPriorityReleasePeerChanges(t *testing.T) {
	for _, associated := range []bool{false, true} {
		t.Run(fmt.Sprint(associated), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := publishedArtistFixture(t, s, false)
			if associated {
				j.Release = &Membership{ID: 17, Note: "Independently associated", At: time.Now().UTC()}
			}
			peer := Job{Source: "peer.flac", State: "review", SourceHash: "synthetic peer", Proposed: j.Proposed, Release: j.Release}
			if err := s.save(&j, &peer); err != nil {
				t.Fatal(err)
			}
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if associated {
					peer.Release = nil
				} else {
					peer.Source = "Other/peer.flac"
				}
				overwriteArtistJob(t, s, peer)
				return recordingSearchResponse(trackCreditWire()), nil
			})
			if err := s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err == nil || calls != 1 {
				t.Fatal("late peer membership change accepted", err, calls)
			}
			if current := jobAt(t, s, j.Source); current.Refresh.Artist.Complete || !reflect.DeepEqual(current.Approved, j.Approved) {
				t.Fatal("peer change saved stale evidence")
			}
		})
	}
}

func TestPublishedArtistPriorityLateResponseAfterExactLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := publishedArtistFixture(t, s, false)
	other := Job{Source: "new.flac", State: "review", SourceHash: digestText("new synthetic bytes"), Duration: 1, Proposed: j.Proposed}
	if err := os.WriteFile(filepath.Join(s.InputPath, other.Source), []byte("new synthetic bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	original := j.ArtistResolution
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		current := jobAt(t, s, j.Source)
		if err := s.Link(other.ID, other.Revision, j.ID, current.Revision, "Independently confirmed same recording and exact edition"); err != nil {
			t.Fatal(err)
		}
		linked := jobAt(t, s, other.Source)
		if err := s.CancelLink(linked.ID, linked.Revision, j.ID, linked.LinkPrior.TargetRevision, true); err != nil {
			t.Fatal(err)
		}
		return recordingSearchResponse(trackCreditWire()), nil
	})
	if err := s.PreviewPriorityArtistRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err == nil || calls != 1 {
		t.Fatal("cancelled link revived late request", err, calls)
	}
	current := jobAt(t, s, j.Source)
	if current.State != "published" || current.Refresh.Artist.Complete || !reflect.DeepEqual(original, current.ArtistResolution) || !reflect.DeepEqual(j.Approved, current.Approved) {
		t.Fatal("exact cancellation changed authority or accepted a late response")
	}
}
