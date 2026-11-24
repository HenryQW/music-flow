package flow

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSearchVariantPreviewIsExplicitAndReplaced(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	draft := map[string]string{"TITLE": "繁體中文", "ARTIST": "周杰倫"}
	req := SearchVariantRequest{Store: "CN", By: "artist", Direction: "t2s", Fields: map[string]SearchVariantField{
		"TITLE":  {Chinese: true, Evidence: "Booklet identifies this title as Chinese"},
		"ARTIST": {Chinese: true, Evidence: "Booklet identifies this artist as Chinese"},
	}}
	if err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, draft, req); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	p := j.SearchVariantPreview
	if p == nil || p.Direction != "t2s" || p.Revision != j.Revision || p.Title.Original != "繁體中文" || p.Title.Search != "繁体中文" || p.Other.Original != "周杰倫" || p.Other.Search != "周杰伦" || p.Fields["TITLE"].ExecutableSHA256 == "" || p.Fields["TITLE"].ConfigSHA256 != "b818534194f27c2d95f01001edb0a5ec49b9050119892cb30a0504bb202cc07c" || p.Fields["TITLE"].PhraseSHA256 != "edafc46f5c3eca61a754c78e47117e7c73995cacd6c99aadcb8a219d7ae3e53d" || p.Fields["TITLE"].CharacterSHA256 != "85291e0173e972bbca58c848fb90b3bb41c79674cb61a75645e01bd884ad5927" || f.count() != 0 || j.Approved != nil || j.Selected != nil || j.Draft != nil {
		t.Fatalf("preview changed authority or lost exact terms: %+v", j)
	}
	bad := req
	bad.Fields = map[string]SearchVariantField{"ARTIST": {Chinese: false, Evidence: "Not confirmed"}}
	if err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, draft, bad); err == nil {
		t.Fatal("missing Chinese confirmation accepted")
	}
	j = mustJob(t, s)
	if j.SearchVariantPreview != nil || j.SearchVariantRequest != nil || f.count() != 0 {
		t.Fatal("rejected replacement retained preview or queried provider")
	}
}

// The reverse direction needs its own pinned dictionaries and retains its
// provenance through explicit search consent and candidate selection.
func TestSearchVariantSimplifiedToTraditional(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	original := j
	draft := map[string]string{"TITLE": "简体中文", "ARTIST": "歌手"}
	q := Query{Store: "HK", By: "artist"}
	req := SearchVariantRequest{Store: q.Store, By: q.By, Fields: map[string]SearchVariantField{
		"TITLE":  {Chinese: true, Evidence: "Chinese title in booklet"},
		"ARTIST": {Chinese: true, Evidence: "Chinese artist in booklet"},
	}}
	for _, invalid := range []string{"", "unknown"} {
		req.Direction = invalid
		if err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, draft, req); err == nil || f.count() != 0 {
			t.Fatalf("direction %q accepted or contacted provider: %v", invalid, err)
		}
		j = mustJob(t, s)
	}
	req.Direction = "s2t"
	if err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, draft, req); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	p := j.SearchVariantPreview
	if p == nil || p.Direction != "s2t" || p.Title.Original != "简体中文" || p.Title.Search != "簡體中文" || p.Other.Original != "歌手" || p.Other.Search != "歌手" || f.count() != 0 || j.Approved != nil || j.Selected != nil || j.Draft != nil || !reflect.DeepEqual(j.Proposed, original.Proposed) {
		t.Fatal("reverse preview changed authority or lost terms")
	}
	for _, field := range p.Fields {
		if field.ConfigSHA256 != "710bb970e406d9c0a3dd33c609248686cf1c5578d064b7b7fc89e70fbb9ea75d" || field.PhraseSHA256 != "8d43128a3dded935997b7f4b7a34640dd7b8aa237ebcdb533dfdd14824898acb" || field.CharacterSHA256 != "4c7398b4ceedf9b58b5ea77cdd911bc7807c50c7491111dc9b4073c68ad5a2bb" {
			t.Fatal("reverse preview did not retain pinned component hashes")
		}
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, false); err == nil || f.count() != 0 {
		t.Fatal("reverse search accepted without provider consent")
	}
	p.Direction, p.Revision = "t2s", j.Revision+1
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, true); err == nil || f.count() != 0 {
		t.Fatal("reverse dictionaries accepted under the wrong direction")
	}
	p.Direction, p.Revision = "s2t", j.Revision+1
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if f.last().Get("term") != "簡體中文 歌手" || j.Lookup == nil || j.Lookup.Variant == nil || j.Lookup.Variant.Direction != "s2t" {
		t.Fatal("reverse search lost its terms or direction")
	}
	preview := j.Lookup.Variant
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 101); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected == nil || !reflect.DeepEqual(j.Selected.SearchVariant, preview) || j.Approved != nil {
		t.Fatal("selection lost reverse provenance or granted approval")
	}
}

// syntheticSearchVariant isolates lookup behavior from installed conversion tools.
func syntheticSearchVariant(t *testing.T, s *Store, j Job, q Query, draft map[string]string) Job {
	t.Helper()
	copy := j
	if err := copy.setDraft(draft); err != nil {
		t.Fatal(err)
	}
	other := map[string]string{"artist": "ARTIST", "album": "ALBUM"}[q.By]
	original := copy.Shown("TITLE")
	p := &SearchVariantPreview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Store: q.Store, By: q.By, Direction: "t2s", Draft: draft,
		Title: SearchVariantTerm{Original: original, Search: "简体"}, Other: SearchVariantTerm{Original: copy.Shown(other), Search: copy.Shown(other)},
		Fields: map[string]ChineseTitlePreview{"TITLE": {Source: j.Source, SourceHash: j.SourceHash, Original: original, Converted: "简体", LanguageEvidence: "Chinese title", ExecutableSHA256: "synthetic", ConfigSHA256: chineseConfigSHA256, PhraseSHA256: chinesePhraseSHA256, CharacterSHA256: chineseCharacterSHA256}}, At: time.Now().UTC()}
	j.SearchVariantPreview = p
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestSearchVariantRequiresMatchingPreviewAndKeepsResultProvenance(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	q := Query{Store: "HK", By: "artist"}
	draft := map[string]string{"TITLE": "繁體"}
	j = syntheticSearchVariant(t, s, j, q, draft)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, false); err == nil {
		t.Fatal("search accepted without confirmation")
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": "different"}, q, true); err == nil {
		t.Fatal("search accepted changed draft")
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, Query{Store: "TW", By: "artist"}, true); err == nil {
		t.Fatal("search accepted changed storefront")
	}
	if f.count() != 0 {
		t.Fatal("refused search reached provider")
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if f.last().Get("term") != "简体 周杰倫" || j.SearchVariantPreview != nil || j.Lookup.Variant == nil || j.SearchAttempt.Variant == nil || j.Selected != nil || j.Approved != nil {
		t.Fatal("search did not use only previewed terms")
	}
	kept := j.Lookup.Variant
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(503); return true }
	f.mu.Unlock()
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "TW", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.SearchAttempt.Variant != nil || j.SearchAttempt.Status != "failed" || !reflect.DeepEqual(j.Lookup.Variant, kept) || len(j.Lookup.Candidates) == 0 {
		t.Fatal("failed retry changed retained result provenance")
	}
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, _ *http.Request) bool { fmt.Fprint(w, `{"results":[]}`); return true }
	f.mu.Unlock()
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "TW", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.SearchAttempt.Variant != nil || j.SearchAttempt.Status != "empty" || !reflect.DeepEqual(j.Lookup.Variant, kept) || len(j.Lookup.Candidates) == 0 {
		t.Fatal("empty retry changed retained result provenance")
	}
}

func TestSearchVariantRetainsNumericSealOnEmptyAndRejectsChangedSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, collectionBody)
		} else {
			fmt.Fprint(w, `{"results":[]}`)
		}
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	seal := j.Lookup.Integrity
	q := Query{Store: "HK", By: "artist", Fresh: true}
	j = syntheticSearchVariant(t, s, j, q, nil)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Lookup.Integrity != seal || j.checkCollectionEvidence() != nil || j.SearchAttempt.Status != "empty" || j.Lookup.Variant != nil || len(j.Lookup.Candidates) != 1 {
		t.Fatal("empty search changed retained numeric evidence")
	}
	j = syntheticSearchVariant(t, s, j, q, nil)
	if err := os.WriteFile(s.InputPath+"/"+j.Source, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err == nil {
		t.Fatal("changed source accepted")
	}
}

func TestSearchVariantInvalidationAndCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	q := Query{Store: "HK", By: "artist"}
	j = syntheticSearchVariant(t, s, j, q, nil)
	j.Message = "An independent review decision"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if j.SearchVariantPreview != nil {
		t.Fatal("review decision kept an old preview")
	}
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err == nil {
		t.Fatal("stale preview accepted")
	}
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, q); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	kept := j.Lookup
	j = syntheticSearchVariant(t, s, j, q, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.LookupSearchVariant(ctx, j.ID, j.Revision, nil, q, true); err == nil {
		t.Fatal("cancelled search accepted")
	}
	got := mustJob(t, s)
	if got.SearchVariantPreview != nil || got.SearchAttempt.Status != "incomplete" || got.SearchAttempt.Variant == nil || !reflect.DeepEqual(got.Lookup, kept) || f.count() != 1 {
		t.Fatal("cancelled search lost result provenance or dispatched")
	}
}

func TestSearchVariantLinkCancellationRestoresDraftPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, target := linkPair(t, s)
	draft := map[string]string{"TITLE": "繁體中文", "ARTIST": "周杰倫", NoteField: "Unsaved identity note"}
	req := SearchVariantRequest{Store: "CN", By: "artist", Direction: "t2s", Fields: map[string]SearchVariantField{
		"TITLE": {Chinese: true, Evidence: "Booklet identifies this title as Chinese"},
	}}
	if err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, draft, req); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := j.SearchVariantPreview
	if before == nil || before.Draft["TITLE"] != "繁體中文" {
		t.Fatal("missing preview draft")
	}
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.SearchVariantPreview != nil {
		t.Fatal("linked job retained incoming search preview")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if restored.SearchVariantPreview == nil || !reflect.DeepEqual(restored.SearchVariantPreview.Draft, before.Draft) || restored.SearchVariantPreview.Revision != restored.Revision {
		t.Fatal("cancelling the link lost the unapproved search draft or its current revision")
	}
}

func TestSearchVariantRefusesSavedInitialReviewWithoutLosingChoices(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	input := initialInput(j)
	input.Note = "Saved identity evidence"
	input.IdentifierNote = "Saved identifier evidence"
	j = prepareInitial(t, s, j, input)
	before := j
	draft := map[string]string{"TITLE": "繁體中文", "ARTIST": "Synthetic artist"}
	for _, chinese := range []bool{false, true} {
		req := SearchVariantRequest{Store: "CN", By: "artist", Direction: "t2s", Fields: map[string]SearchVariantField{"TITLE": {Chinese: chinese, Evidence: "Booklet identifies this title as Chinese"}}}
		err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, draft, req)
		if err == nil || !strings.Contains(err.Error(), "saved complete review") {
			t.Errorf("saved complete review must block preview: %v", err)
		}
		after := jobAt(t, s, j.Source)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("preview changed the saved complete review or its choices")
		}
	}
}

func TestSearchVariantCannotReplaceConcurrentInitialReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() {
		result <- s.PreviewSearchVariant(ctx, j.ID, j.Revision, map[string]string{"TITLE": "繁體中文", "ARTIST": "Synthetic artist"}, SearchVariantRequest{
			Store: "CN", By: "artist", Direction: "t2s", Fields: map[string]SearchVariantField{"TITLE": {Chinese: true, Evidence: "Chinese booklet"}},
		})
	}()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("preview did not reach the controlled conversion")
	}
	current := jobAt(t, s, j.Source)
	saved := prepareInitial(t, s, current, initialInput(current))
	close(ctx.release)
	if err := <-result; err == nil {
		t.Fatal("in-flight preview replaced a newer saved review")
	}
	after := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(after, saved) || after.InitialReview == nil || after.SearchVariantPreview != nil {
		t.Fatal("in-flight preview changed the saved review")
	}
}
