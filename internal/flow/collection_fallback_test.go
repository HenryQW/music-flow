package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCollectionFallbackStopsAndRetainsEvidence(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%v", fail), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionJob(t, s)
			var stores []string
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				store := r.URL.Query().Get("country")
				stores = append(stores, store)
				if store == "CN" {
					if fail {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
					return
				}
				fmt.Fprint(w, collectionBody)
			})
			err := s.DiscoverCollectionFallback(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "20", false)
			if fail {
				if err == nil || len(stores) == 0 {
					t.Fatalf("failure did not stop: %v %v", stores, err)
				}
				for _, store := range stores {
					if store != "CN" {
						t.Fatalf("failure advanced storefront: %v", stores)
					}
				}
			} else if err != nil || !reflect.DeepEqual(stores, []string{"CN", "HK"}) {
				t.Fatalf("empty result did not advance: %v %v", stores, err)
			}
			got := mustJob(t, s)
			if got.Approved != nil || got.Selected != nil || got.State != "review" {
				t.Fatal("discovery granted authority")
			}
			if got.Lookup == nil || got.Lookup.Collection == nil || got.Lookup.Collection.Plan == nil {
				t.Fatal("missing sealed plan")
			}
			if got.Lookup.Collection.check(got.Lookup.CollectionIntegrity) != nil {
				t.Fatal("plan seal invalid")
			}
			if fail && len(got.Lookup.Candidates) != 0 {
				t.Fatal("failure accepted candidates")
			}
			if !fail && (got.Lookup.Store != "HK" || len(got.Lookup.Candidates) != 1) {
				t.Fatal("successful candidates missing")
			}
			saved := got
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(saved, mustJob(t, s)) {
				t.Fatal("restart changed evidence")
			}
		})
	}
}

func TestCollectionFallbackRejectsUnknownSavedPlanEvidence(t *testing.T) {
	original, err := json.Marshal(CollectionAttempt{Plan: []CollectionPlanStep{{Store: "CN", Status: "incomplete"}, {Store: "HK", Status: "not attempted"}, {Store: "TW", Status: "not attempted"}}})
	if err != nil {
		t.Fatal(err)
	}
	var valid CollectionAttempt
	if err = json.Unmarshal(original, &valid); err != nil {
		t.Fatal("valid plan rejected", err)
	}
	base := string(original)
	variations := []struct{ old, new string }{
		{`"Plan":[`, `"Plan":null,"plan":[`},
		{`"Store":"CN","Status":"incomplete"`, `"Store":"CN","Status":"incomplete","Future":"preserve"`},
		{`"Store":"CN","Status":"incomplete"`, `"Store":"CN","Status":"incomplete","store":"HK"`},
		{`"Store":"CN","Status":"incomplete"`, `"Store":"CN","Status":"incomplete","Failure":null`},
		{`"Source":""`, `"Source":null`},
		{`"Store":"TW","Status":"not attempted"}]`, `"Store":"TW","Status":"not attempted"},{"Store":"CN","Status":"not attempted"}]`},
		{`"Store":"TW","Status":"not attempted"}]`, `"Store":"TW","Status":"not attempted"},{"Store":"XX","Status":"not attempted"}]`},
	}
	for _, v := range variations {
		if !strings.Contains(base, v.old) {
			t.Fatalf("test mutation missing %s", v.old)
		}
		raw := strings.Replace(base, v.old, v.new, 1)
		var attempt CollectionAttempt
		if err := json.Unmarshal([]byte(raw), &attempt); !errors.Is(err, ErrEditionUnsupported) {
			t.Fatalf("unsupported plan was accepted: %s: %v", raw, err)
		}
	}
}

func TestCollectionFallbackProtectsParentAndIndependentJournal(t *testing.T) {
	for _, scenario := range []string{"parent", "safe", "pending"} {
		t.Run(scenario, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionJob(t, s)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
			if err := s.DiscoverCollectionFallback(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "20", false); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			raw := recoveryBody(t, s, j.ID)
			if scenario == "parent" {
				raw = raw[:len(raw)-1] + `,"lookup":null}`
			} else {
				old := `"Store":"CN","Status":"candidates"`
				if !strings.Contains(raw, old) {
					t.Fatal("plan fixture missing")
				}
				raw = strings.Replace(raw, old, `"Store":"CN","Status":"candidates","Future":"preserve"`, 1)
				if scenario == "pending" {
					if !strings.Contains(raw, `"Pending":null`) {
						t.Fatal("pending fixture missing")
					}
					raw = strings.Replace(raw, `"Pending":null`, `"Pending":{"Directory":".staging/synthetic"}`, 1)
				}
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if scenario == "parent" {
				if err := s.Action(j.ID, j.Revision, "skip"); err == nil || recoveryBody(t, s, j.ID) != raw {
					t.Fatalf("ambiguous plan was rewritten: %v", err)
				}
			} else {
				s.Close()
				s = reopen()
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("restart rewrote plan")
				}
				err := s.checkOtherPublications(99999)
				if scenario == "safe" && err != nil {
					t.Fatalf("unrelated publication blocked despite no journal: %v", err)
				}
				if scenario == "pending" && err == nil {
					t.Fatal("pending journal was ignored")
				}
			}
		})
	}
}

func TestCollectionFallbackPreservesEarlierCandidatesOnFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	fail := false
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, collectionBody)
	})
	if err := s.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", "20", false); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	fail = true
	if err := s.DiscoverCollectionFallback(t.Context(), before.ID, before.Revision, before.CollectionDiscoveryToken(), JapaneseStores, "20", true); err == nil {
		t.Fatal("failure accepted")
	}
	after := mustJob(t, s)
	if after.Lookup.Store != before.Lookup.Store || !reflect.DeepEqual(after.Lookup.Candidates, before.Lookup.Candidates) || after.Lookup.Integrity != before.Lookup.Integrity || after.Selected != nil || after.Approved != nil {
		t.Fatal("failure changed earlier candidates or granted authority")
	}
	if after.Lookup.Collection == nil || after.Lookup.Collection.Plan[0].Status != "failed" || after.Lookup.Collection.Plan[1].Status != "not attempted" {
		t.Fatal("failure evidence missing")
	}
}

func TestCollectionFallbackApprovedEvidenceAndNativeSize(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	if err := s.DiscoverCollectionFallback(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "20", false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	txBefore, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkNativeEditionSize(txBefore, j.ID, strings.Repeat("x", MaxInitialRecordBytes+1)); err == nil {
		t.Fatal("oversized review update was accepted")
	}
	if err := txBefore.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.TitleResolution == nil || j.TitleResolution.Collection == nil || len(j.TitleResolution.Collection.Plan) == 0 {
		t.Fatal("approved plan missing")
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw[:len(raw)-1]+`,"titleresolution":null}`, j.ID); err != nil {
		t.Fatal(err)
	}
	ambiguous := recoveryBody(t, s, j.ID)
	preview := fmt.Sprintf(`{"Members":[{"Before":%s,"After":%s}]}`, raw, ambiguous)
	if err := checkInitialInspectionWires([]byte(preview)); err == nil {
		t.Error("initial snapshot accepted ambiguous approved plan")
	}
	if err := s.Action(j.ID, j.Revision, "cancel"); err == nil || recoveryBody(t, s, j.ID) != ambiguous {
		t.Errorf("approved plan was rewritten: %v", err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := checkNativeEditionSize(tx, j.ID, strings.Repeat("x", MaxInitialRecordBytes+1)); err == nil {
		t.Fatal("oversized native update was accepted")
	}
}

func TestCollectionFallbackStopsWhenSourceChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	var stores []string
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		stores = append(stores, r.URL.Query().Get("country"))
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
	})
	err := s.DiscoverCollectionFallback(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "20", false)
	if err == nil || !reflect.DeepEqual(stores, []string{"CN"}) {
		t.Fatalf("stale source advanced or accepted: %v %v", stores, err)
	}
	got := mustJob(t, s)
	if got.Approved != nil || got.Selected != nil || got.Lookup == nil || got.Lookup.Collection == nil || got.Lookup.Collection.Plan[0].Status != "incomplete" || got.Lookup.Collection.Plan[1].Status != "not attempted" {
		t.Fatal("stale source changed authority or attempt boundary")
	}
}

func TestCollectionFallbackLinkStore(t *testing.T) {
	cases := []struct {
		name, input, store string
		want               []string
	}{
		{"outside order", "https://music.apple.com/gb/album/20", "GB", []string{"CN", "HK", "TW", "GB"}},
		{"already in order", "https://music.apple.com/hk/album/20", "HK", []string{"CN", "HK", "TW"}},
		{"number", "20", "GB", []string{"CN", "HK", "TW"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionJob(t, s)
			var calls []string
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Query().Get("country"))
				fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
			})
			if err := s.DiscoverCollectionFallbackInput(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, tc.input, tc.store, false); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if !reflect.DeepEqual(calls, tc.want) || got.Lookup.Collection.check(got.Lookup.CollectionIntegrity) != nil || got.Approved != nil || got.Selected != nil {
				t.Fatalf("unexpected calls or authority: %v", calls)
			}
			var planned []string
			for _, step := range got.Lookup.Collection.Plan {
				planned = append(planned, step.Store)
			}
			if !reflect.DeepEqual(planned, tc.want) {
				t.Fatalf("plan = %v", planned)
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(got, mustJob(t, s)) {
				t.Fatal("restart changed plan")
			}
		})
	}
}

func TestCollectionLinkedFallbackStopsBeforeExtraStore(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%v", fail), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			var calls []string
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Query().Get("country"))
				if fail {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				fmt.Fprint(w, collectionBody)
			})
			err := s.DiscoverCollectionFallbackInput(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "https://music.apple.com/gb/album/20", "GB", false)
			if (err != nil) != fail {
				t.Fatalf("unexpected result: %v", err)
			}
			for _, store := range calls {
				if store != "CN" {
					t.Fatalf("continued after result: %v", calls)
				}
			}
			got := mustJob(t, s)
			if len(got.Lookup.Collection.Plan) != 4 || got.Lookup.Collection.Plan[3].Status != "not attempted" {
				t.Fatal("extra storefront not retained as unattempted")
			}
		})
	}
}

func TestCollectionLinkedFallbackFinalResult(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%v", fail), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionJob(t, s)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("country") != "GB" {
					fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
					return
				}
				if fail {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				fmt.Fprint(w, collectionBody)
			})
			err := s.DiscoverCollectionFallbackInput(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "https://music.apple.com/gb/album/20", "GB", false)
			if (err != nil) != fail {
				t.Fatalf("unexpected result: %v", err)
			}
			got := mustJob(t, s)
			last := got.Lookup.Collection.Plan[3]
			if (!fail && (last.Status != "candidates" || got.Lookup.Store != "GB" || len(got.Lookup.Candidates) != 1)) || (fail && last.Status != "failed") {
				t.Fatalf("unexpected final outcome: %+v", last)
			}
			if got.Selected != nil || got.Approved != nil || got.Lookup.Collection.check(got.Lookup.CollectionIntegrity) != nil {
				t.Fatal("invalid evidence or authority")
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(got, mustJob(t, s)) {
				t.Fatal("restart changed result")
			}
		})
	}
}

func TestCollectionLinkedFallbackRejectsChangedSourceAtFinalStore(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	var calls []string
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		store := r.URL.Query().Get("country")
		calls = append(calls, store)
		if store != "GB" {
			fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
			return
		}
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		fmt.Fprint(w, collectionBody)
	})
	err := s.DiscoverCollectionFallbackInput(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), SimplifiedChineseStores, "https://music.apple.com/gb/album/20", "GB", false)
	got := mustJob(t, s)
	if err == nil || !reflect.DeepEqual(calls, []string{"CN", "HK", "TW", "GB"}) || got.Selected != nil || got.Approved != nil || len(got.Lookup.Candidates) != 0 || got.Lookup.Collection.Plan[3].Status != "incomplete" {
		t.Fatalf("changed source accepted final response: calls=%v error=%v", calls, err)
	}
}
