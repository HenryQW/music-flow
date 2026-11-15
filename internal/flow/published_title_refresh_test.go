package flow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func titleITunesResponse(t *testing.T, s *Store, title string) *fakeITunes {
	t.Helper()
	f := newFakeITunes(t)
	s.Catalogue.Base, s.Catalogue.limit = f.URL, 1000
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/lookup" || r.URL.Query().Get("id") != "20" || r.URL.Query().Get("country") != "JP" {
			t.Error("request did not use reviewed identity", r.URL)
		}
		json.NewEncoder(w).Encode(map[string]any{"results": []itunesResult{
			{WrapperType: "collection", CollectionID: 20, CollectionName: "Store edition", ArtistName: "Store album artist", TrackCount: 1},
			{WrapperType: "track", Kind: "song", TrackID: 30, CollectionID: 20, TrackName: title, ArtistName: "Store artist", CollectionName: "Store edition", DiscNumber: 1, DiscCount: 1, TrackNumber: 1, TrackCount: 1, TrackTimeMillis: 1000},
		}})
		return true
	}
	return f
}

func previewPriority(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPublishedTitlePrioritySwitchLifecycle(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, src, mb := publishedRelationshipTitle(t, s, "iTunes")
	it := titleITunesResponse(t, s, "New store <title>")
	original, history := j.Approved, j.TitleResolution
	owned, profile := j.Owned, j.Profile
	sourceHash, _ := fileHash(src)
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	before, _ := os.ReadFile(output)
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	offerTitle(t, mb, "New release <title>")
	mbCalls := mb.count()
	j = previewPriority(t, s, j)
	if j.Refresh.Resolution.Provider != "MusicBrainz" || mb.count() != mbCalls+1 || it.count() != 0 || j.Refresh.Resolution.Outcomes[1].Attempt != "unqueried" {
		t.Fatal("priority was not lazy", j.Refresh.Resolution)
	}
	if !reflect.DeepEqual(j.Approved, original) || !reflect.DeepEqual(j.TitleResolution, history) {
		t.Fatal("preview changed approval or historical identity")
	}
	for _, tc := range []struct {
		keys    []string
		note    string
		consent bool
	}{
		{[]string{"TITLE"}, "Booklet", false}, {[]string{"TITLE"}, " ", true}, {[]string{"TITLE"}, strings.Repeat("x", 2001), true},
		{nil, "Booklet", true}, {[]string{"ARTIST"}, "Booklet", true}, {[]string{"TITLE", "TITLE"}, "Booklet", true},
	} {
		if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, tc.keys, tc.note, tc.consent) == nil {
			t.Fatal("invalid consent or choice accepted")
		}
		if !reflect.DeepEqual(mustJob(t, s), j) {
			t.Fatal("rejected apply changed state")
		}
	}
	if s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Wrong action") == nil {
		t.Fatal("named action applied priority preview")
	}
	// Both the job and History must roll back if the transaction fails.
	if _, err := s.db.Exec("CREATE TRIGGER refuse_title BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet", true) == nil || !reflect.DeepEqual(mustJob(t, s), j) {
		t.Fatal("failed save changed approval")
	}
	if _, err := s.db.Exec("DROP TRIGGER refuse_title"); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Fresh <booklet> evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.State != "queued" || j.FieldSources["TITLE"] != "MusicBrainz" || j.Title.Note != "Fresh <booklet> evidence" || j.ITunesTitle != nil || !reflect.DeepEqual(j.TitleResolution, history) || !reflect.DeepEqual(j.Owned, owned) || j.Profile != profile {
		t.Fatal("switch lost current provenance or unrelated state")
	}
	for key, values := range original.Tags {
		if key != "TITLE" && !reflect.DeepEqual(values, j.Approved.Tags[key]) {
			t.Fatal("changed unrelated field", key)
		}
	}
	if bytes, _ := os.ReadFile(output); !reflect.DeepEqual(bytes, before) {
		t.Fatal("apply replaced output before validation")
	}
	snapshot := j.RefreshedTitleResolution
	s.Close()
	s = reopen()
	j = runJob(t, s)
	if j.State != "published" || !j.RelationshipRefreshable() || !reflect.DeepEqual(j.RefreshedTitleResolution, snapshot) {
		t.Fatal("restart lost title or relationship authority", j.Message)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || !reflect.DeepEqual(j.TitleResolution, history) || mb.count() != mbCalls+1 {
		t.Fatal("rebuild changed history or queried a provider")
	}
	// The nonwinning, separately reviewed iTunes identity can now win.
	it = titleITunesResponse(t, s, "New store <title>")
	s.MusicBrainz.Base, s.MusicBrainz.interval = mb.URL, 0
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	j = previewPriority(t, s, j)
	if j.Refresh.Resolution.Provider != "iTunes" || it.count() != 1 || mb.count() != mbCalls+1 {
		t.Fatal("saved nonwinning identity did not win lazily")
	}
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Fresh original credit and imported-edition instrumental title", true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || j.ITunesTitle == nil || j.Title != nil || j.FieldSources["TITLE"] != "iTunes" || !j.RelationshipRefreshable() || !reflect.DeepEqual(history, j.TitleResolution) {
		t.Fatal("iTunes switch lost provenance or historical relationship authority", j.Message)
	}
	if hash, _ := fileHash(src); hash != sourceHash {
		t.Fatal("source was modified")
	}
	snapshot = j.RefreshedTitleResolution
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Upgraded input"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.PriorityTitleRefreshable() {
		t.Fatal("source change inherited approval")
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if !j.PriorityTitleRefreshable() || !reflect.DeepEqual(j.RefreshedTitleResolution, snapshot) || !reflect.DeepEqual(history, j.TitleResolution) {
		t.Fatal("same identity lost decisions", j.CanPriorityTitleRefresh())
	}
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Other recording"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different performance"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Different performance", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.RefreshedTitleResolution != nil || j.PriorityTitleRefreshable() || j.RelationshipRefreshable() {
		t.Fatal("different identity inherited refresh authority")
	}
}

func TestPublishedTitlePriorityFallback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, mb := publishedRelationshipTitle(t, s, "iTunes")
	it := titleITunesResponse(t, s, "Store <title>")
	offerTitle(t, mb, "Fallback title")
	mbCalls := mb.count()
	j = previewPriority(t, s, j)
	if j.RefreshFields()[0].Offered || it.count() != 1 || mb.count() != mbCalls || j.Refresh.Resolution.Outcomes[1].Attempt != "unqueried" {
		t.Fatal("equal title queried fallback or granted provenance")
	}
	for _, mode := range []string{"failed", "invalid duration", "changed totals", "duplicate track", "missing title"} {
		t.Run(mode, func(t *testing.T) {
			it.mu.Lock()
			it.reply = func(w http.ResponseWriter, _ *http.Request) bool {
				if mode == "failed" {
					w.WriteHeader(403)
					return true
				}
				song := itunesResult{WrapperType: "track", Kind: "song", TrackID: 30, CollectionID: 20, TrackName: "Changed title", ArtistName: "Artist", CollectionName: "Album", DiscNumber: 1, DiscCount: 1, TrackNumber: 1, TrackCount: 1, TrackTimeMillis: 1000}
				switch mode {
				case "invalid duration":
					song.TrackTimeMillis = 0
				case "changed totals":
					song.TrackCount = 2
				case "missing title":
					song.TrackName = ""
				}
				rows := []itunesResult{{WrapperType: "collection", CollectionID: 20, CollectionName: "Album", ArtistName: "Artist"}, song}
				if mode == "duplicate track" {
					rows = append(rows, song)
				}
				json.NewEncoder(w).Encode(map[string]any{"results": rows})
				return true
			}
			it.mu.Unlock()
			beforeIT, beforeMB := it.count(), mb.count()
			j = previewPriority(t, s, j)
			o := j.Refresh.Resolution.Outcomes[0]
			if j.Refresh.Resolution.Provider != "MusicBrainz" || it.count() != beforeIT+1 || mb.count() != beforeMB+1 || o.Eligibility != "ineligible" || o.Failure+o.Reason == "" {
				t.Fatal("fallback lost request count or outcome", j.Refresh.Resolution)
			}
			if (mode == "failed" || mode == "duplicate track") != (o.Attempt == "failed") {
				t.Fatal("failure confused with ineligible result", o)
			}
		})
	}
	// No successful fallback leaves the saved value and approval intact.
	mb.respond(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(404); return true })
	j = previewPriority(t, s, j)
	if j.Refresh.Resolution.Provider != "saved" || j.RefreshFields()[0].Offered || j.Approved.Value("TITLE") != "Store <title>" {
		t.Fatal("all failures erased saved title")
	}
}

func TestPublishedTitlePriorityAuthority(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	base, _, mb := publishedRelationshipTitle(t, s, "iTunes")
	it := titleITunesResponse(t, s, "New title")
	for _, mode := range []string{"raw candidate", "draft only", "missing consent", "manual", "inconsistent winner", "unknown duration"} {
		t.Run(mode, func(t *testing.T) {
			b, _ := json.Marshal(base)
			var j Job
			json.Unmarshal(b, &j)
			// Keep only iTunes authority so invalid evidence cannot use a fallback.
			j.TitleResolution = nil
			switch mode {
			case "raw candidate":
				j.ITunesTitle = nil
			case "draft only":
				j.DraftITunesTitle, j.ITunesTitle = j.ITunesTitle, nil
			case "missing consent":
				j.ITunesTitle.At = time.Time{}
			case "manual":
				j.FieldSources["TITLE"] = "manual"
			case "inconsistent winner":
				j.ITunesTitle.Selection.Title = "Other"
			case "unknown duration":
				j.Duration = 0
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			beforeIT, beforeMB := it.count(), mb.count()
			if s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")) == nil || it.count() != beforeIT || mb.count() != beforeMB {
				t.Fatal("unreviewed identity queried")
			}
		})
	}
}

func TestPublishedTitlePriorityCancellation(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
		t.Run(provider, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src, _ := publishedRelationshipTitle(t, s, "iTunes")
			titleITunesResponse(t, s, "Changed title")
			j = previewPriority(t, s, j)
			if !j.RefreshFields()[0].Offered {
				t.Fatal("test needs an earlier actionable preview")
			}
			sourceHash, _ := fileHash(src)
			output := filepath.Join(s.OutputPath, j.Owned[0].Path)
			outputHash, _ := fileHash(output)
			for _, position := range []int{0, 1} {
				for _, stop := range []string{"cancel", "deadline"} {
					name := "first/" + stop
					if position == 1 {
						name = "last/" + stop
					}
					t.Run(name, func(t *testing.T) {
						j := mustJob(t, s)
						order := s.Settings().Priority
						if order[position] != provider {
							order[0], order[1] = order[1], order[0]
						}
						if err := s.SetPriority(order); err != nil {
							t.Fatal(err)
						}
						ctx, cancel := context.WithTimeout(t.Context(), time.Second)
						defer cancel()
						want := context.DeadlineExceeded
						if stop == "cancel" {
							want = context.Canceled
						}
						sent := map[string]int{}
						client := func(source string) *http.Client {
							return &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
								sent[source]++
								if source == provider {
									if stop == "cancel" {
										cancel()
									}
									<-r.Context().Done()
									return nil, r.Context().Err()
								}
								return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
							})}
						}
						s.MusicBrainz.client, s.Catalogue.client = client("MusicBrainz"), client("iTunes")
						err := s.PreviewPriorityTitleRefresh(ctx, j.ID, j.Revision, strings.Join(order, "|"))
						if !errors.Is(err, want) || sent[provider] != 1 || sent[order[1-position]] != position {
							t.Fatalf("cancellation lost, retried or queried fallback: sent %v, error %v", sent, err)
						}
						got := mustJob(t, s)
						if got.Refresh.Failure == "" || len(got.RefreshFields()) != 0 || got.Revision != j.Revision+1 || strings.Contains(got.Message, "completed") {
							t.Fatal("cancelled preview saved completion or kept earlier values", got.Refresh, got.Message)
						}
						if !reflect.DeepEqual(got.Approved, j.Approved) || !reflect.DeepEqual(got.TitleResolution, j.TitleResolution) || !reflect.DeepEqual(got.Owned, j.Owned) || got.State != "published" {
							t.Fatal("cancelled preview changed approval, identity or ownership")
						}
					})
				}
			}
			if got, err := fileHash(src); err != nil || got != sourceHash {
				t.Fatal("cancellation changed source bytes", err)
			}
			if got, err := fileHash(output); err != nil || got != outputHash {
				t.Fatal("cancellation changed output bytes", err)
			}
		})
	}
}

func TestPublishedTitlePriorityStaleAndPacing(t *testing.T) {
	for _, when := range []string{"displayed order", "before apply", "during request", "during retry", "during pacing", "metadata wait"} {
		t.Run(when, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _, mb := publishedRelationshipTitle(t, s, "iTunes")
			it := titleITunesResponse(t, s, "Changed title")
			order := s.Settings().Priority
			shown := strings.Join(order, "|")
			change := func() {
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Error(err)
				}
			}
			beforeMB := mb.count()
			switch when {
			case "displayed order":
				change()
			case "before apply":
				j = previewPriority(t, s, j)
				change()
				if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Fresh evidence", true) == nil {
					t.Fatal("stale order applied")
				}
				return
			case "during request", "during retry":
				reply := it.reply
				it.reply = func(w http.ResponseWriter, r *http.Request) bool {
					change()
					if when == "during retry" {
						w.WriteHeader(500)
						return true
					}
					return reply(w, r)
				}
			case "during pacing":
				s.Catalogue.limit, s.Catalogue.window = 1, time.Second
				s.Catalogue.calls = []time.Time{time.Now()}
				result := make(chan error, 1)
				go func() { result <- s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, shown) }()
				// Dispatch holds the request while the occupied rate window clears.
				deadline := time.Now().Add(2 * time.Second)
				for {
					waiting := len(s.Catalogue.dispatch) != 0
					if waiting {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("request did not enter rate wait")
					}
					time.Sleep(time.Millisecond)
				}
				change()
				if err := <-result; err == nil || it.count() != 0 || mb.count() != beforeMB {
					t.Fatal("paced stale request sent", err)
				}
				return
			case "metadata wait":
				first, _ := s.metadataJob(t.Context())
				defer first()
				second, _ := s.metadataJob(t.Context())
				defer second()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
				defer cancel()
				if s.PreviewPriorityTitleRefresh(ctx, j.ID, j.Revision, shown) == nil || it.count() != 0 {
					t.Fatal("metadata limit bypassed")
				}
				if got := mustJob(t, s); got.Refresh.Failure == "" || len(got.RefreshFields()) != 0 {
					t.Fatal("stopped preview remained actionable")
				}
				return
			}
			if s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, shown) == nil {
				t.Fatal("changed order accepted")
			}
			want := 0
			if when == "during request" || when == "during retry" {
				want = 1
			}
			if it.count() != want || mb.count() != beforeMB || !reflect.DeepEqual(mustJob(t, s).Approved, j.Approved) {
				t.Fatal("stale result saved or another source queried")
			}
		})
	}
}
