package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Both providers have independent saved permission. All responses stay in memory.
func titleProviderFallbackFixture(t *testing.T, s *Store) (Job, *int) {
	t.Helper()
	j := publishedTitleIdentityFixture(t, s, 1)
	candidate := Candidate{Store: "JP", TrackID: 30, CollectionID: 20, Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000, Title: j.Approved.Value("TITLE")}
	choice := &ITunesTitleChoice{Selection: Selection{Candidate: candidate, UniqueTrack: true, SourceHash: j.SourceHash, At: time.Now()}, Note: "Independent reviewed iTunes original title", At: time.Now()}
	j.TitleResolution.Outcomes[0] = TitleOutcome{Source: "iTunes", Eligibility: "eligible", Attempt: "succeeded", ITunes: choice}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	calls := new(int)
	s.Catalogue.limit = 1000
	s.Catalogue.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		*calls++
		if r.URL.Path != "/lookup" || r.URL.Query().Get("id") != "20" || r.URL.Query().Get("country") != "JP" {
			t.Error("fallback requested a different reviewed identity", r.URL)
		}
		body, err := json.Marshal(map[string]any{"results": []itunesResult{
			{WrapperType: "collection", CollectionID: 20, CollectionName: "Album", ArtistName: "Artist", TrackCount: 3},
			{WrapperType: "track", Kind: "song", TrackID: 30, CollectionID: 20, TrackName: "Independent iTunes fallback", ArtistName: "Artist", CollectionName: "Album", DiscNumber: 1, DiscCount: 1, TrackNumber: 1, TrackCount: 3, TrackTimeMillis: 1000},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return recordingSearchResponse(string(body)), nil
	})}
	return j, calls
}

func TestPublishedTitleInvalidReleaseFallback(t *testing.T) {
	for _, tc := range []struct{ name, wire, failure string }{
		{"malformed", "{", "unexpected end of JSON input"},
		{"unsupported", strings.Replace(acceptedRelationshipWire(), `"track-offset":0`, `"track-offset":1`, 1), "fresh release layout requires an explicit numeric zero track-offset on every medium"},
		{"typed-decode", strings.Replace(acceptedRelationshipWire(), `"track-count":3`, `"track-count":"three"`, 1), "MusicBrainz returned an unreadable release layout"},
		{"invalid-identity", strings.Replace(acceptedRelationshipWire(), mbReleaseID, mbOther, 1), "release layout has invalid identifiers or text, or differs from the reviewed release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, itunesCalls := titleProviderFallbackFixture(t, s)
			mbCalls := acceptedRelationshipTransport(t, s, tc.wire, nil)
			err := s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
			if err != nil || len(*mbCalls) != 1 || *itunesCalls != 1 {
				t.Fatalf("invalid MusicBrainz data stopped independent fallback: error=%v, MusicBrainz requests=%d, iTunes requests=%d", err, len(*mbCalls), *itunesCalls)
			}
			s.Close()
			s = reopen()
			got := jobAt(t, s, j.Source)
			r := got.Refresh
			if r == nil || r.Failure != "" || r.Resolution.Provider != "iTunes" || r.Title != nil || r.Fetched == nil || r.Fetched.Title != "Independent iTunes fallback" {
				t.Fatal("fallback preview was not persisted", r)
			}
			failed := r.Resolution.Outcomes[0]
			if failed.Source != "MusicBrainz" || failed.Attempt != "failed" || failed.Eligibility != "ineligible" || failed.Failure != tc.failure || r.Resolution.Outcomes[1].Attempt != "succeeded" {
				t.Fatal("persisted fallback lost the specific provider failure", r.Resolution)
			}
			fields := got.RefreshFields()
			if len(fields) != 1 || !fields[0].Offered || fields[0].Fetched != "Independent iTunes fallback" || got.Title != nil || !reflect.DeepEqual(got.Approved, j.Approved) || !reflect.DeepEqual(got.AcceptedRecordingIdentity, j.AcceptedRecordingIdentity) {
				t.Fatal("reload lost the offered title or changed approval/identity", fields)
			}
		})
	}
}

func TestPublishedTitleInvalidReleaseFatal(t *testing.T) {
	for _, mode := range []string{"cancellation", "source-read", "changed-authority"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, itunesCalls := titleProviderFallbackFixture(t, s)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mbCalls := acceptedRelationshipTransport(t, s, "{", func(string) {
				switch mode {
				case "cancellation":
					cancel()
				case "source-read":
					if err := os.Remove(filepath.Join(s.InputPath, j.Source)); err != nil {
						t.Fatal(err)
					}
				case "changed-authority":
					if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.InventoryNote','changed without revision') WHERE id=?`, j.ID); err != nil {
						t.Fatal(err)
					}
				}
			})
			err := s.PreviewPriorityTitleRefresh(ctx, j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"))
			if err == nil || len(*mbCalls) != 1 || *itunesCalls != 0 {
				t.Fatal("fatal failure silently fell back", mode, err, *mbCalls, *itunesCalls)
			}
			switch mode {
			case "cancellation":
				if !errors.Is(err, context.Canceled) {
					t.Fatal("cancellation identity was lost", err)
				}
			case "source-read":
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("local file error was lost", err)
				}
			case "changed-authority":
				if !strings.Contains(err.Error(), "authority changed") {
					t.Fatal("changed authority failure was lost", err)
				}
			}
			got := jobAt(t, s, j.Source)
			if got.Refresh == nil || got.Refresh.Failure == "" || got.Refresh.Fetched != nil || got.Refresh.Title != nil || len(got.RefreshFields()) != 0 || !reflect.DeepEqual(got.Approved, j.Approved) {
				t.Fatal("fatal failure persisted an actionable fallback", got.Refresh)
			}
		})
	}
}

func TestReleaseLayoutLocalDispatchError(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	calls := acceptedRelationshipTransport(t, s, "{", nil)
	local := errors.New("synthetic local dispatch failure")
	ctx := context.WithValue(t.Context(), providerRequestCheckKey{}, func() error { return local })
	_, _, err := s.MusicBrainz.releaseLayout(ctx, mbReleaseID)
	if err != local || len(*calls) != 0 {
		t.Fatal("local dispatch error was converted to a response failure", err, *calls)
	}
}

func TestPublishedRelationshipInvalidReleaseRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := publishedTitleIdentityFixture(t, s, 1)
	calls := acceptedRelationshipTransport(t, s, "{", nil)
	err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision)
	if err == nil || err.Error() != "unexpected end of JSON input" || len(*calls) != 1 {
		t.Fatal("relationship parser refusal changed or requested recording relationships", err, *calls)
	}
	got := jobAt(t, s, j.Source)
	if got.Refresh == nil || got.Refresh.Failure == "" || got.Refresh.Relationships != nil || len(got.RefreshFields()) != 0 || !reflect.DeepEqual(got.Approved, j.Approved) {
		t.Fatal("relationship parser refusal offered or applied data", got.Refresh)
	}
}
