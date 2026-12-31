package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestAutoMatchSearch(t *testing.T) {
	for _, tc := range []struct {
		name, sourceTitle, secondTitle, want string
		track                                int
	}{
		{"corroborated", "Song", "", "matched", 3},
		{"different position", "Song", "", "exhausted", 4},
		{"live alternative", "Song (Live)", "Song", "exhausted", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			s.MusicBrainz.interval = 0
			var queries []string
			s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
				queries = append(queries, r.URL.Query().Get("term"))
				body := fmt.Sprintf(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":%q,"artistName":"Artist","collectionName":"Album","discNumber":1,"trackNumber":%d,"trackTimeMillis":100000}]}`, tc.sourceTitle, tc.track)
				if tc.secondTitle != "" && r.URL.Query().Get("term") == "Song Artist" {
					body = strings.Replace(body, `]}`, fmt.Sprintf(`,{"wrapperType":"track","kind":"song","trackId":3,"collectionId":4,"trackName":%q,"artistName":"Artist","collectionName":"Album","discNumber":1,"trackNumber":3,"trackTimeMillis":100000}]}`, tc.secondTitle), 1)
				}
				return recordingSearchResponse(body), nil
			})
			s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
				body := fmt.Sprintf(`{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":%q,"length":100000,"artist-credit":[{"name":"Artist"}]}]}`, tc.sourceTitle)
				return recordingSearchResponse(body), nil
			})
			j := Job{Duration: 100, Proposed: Metadata{Tags: map[string][]string{"TITLE": {tc.sourceTitle}, "ARTIST": {"Artist", "artist"}, "ALBUM": {"Album"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"3/12"}}}}
			before := j.Proposed.Value("TITLE")
			got, err := s.searchAutoMatch(context.Background(), j)
			if err != nil || got.Status != tc.want {
				t.Fatalf("result %+v, error %v", got, err)
			}
			if len(got.Candidates) < 2 || j.Proposed.Value("TITLE") != before {
				t.Fatalf("lost evidence or mutated job: %+v", got)
			}
			if tc.secondTitle != "" && (len(got.Candidates) != 3 || len(queries) != 2) {
				t.Fatalf("variant ambiguity lost: %+v queries %v", got, queries)
			}
			if tc.secondTitle == "" && len(queries) != 1 {
				t.Fatalf("duplicate artist searched: %v", queries)
			}
		})
	}
}

func TestAutoMatchFailuresAndCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"日本語"}, "ARTIST": {"歌手"}}}}
	s.MusicBrainz.interval = 0
	brainzCalls := 0
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		brainzCalls++
		return recordingSearchResponse(`{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"日本語","artist-credit":[{"name":"歌手"}]}]}`), nil
	})
	calls := 0
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
	})
	got, err := s.searchAutoMatch(context.Background(), j)
	if err != nil || got.Status != "retry" || !strings.Contains(got.Summary, "403") || !strings.Contains(got.Summary, "iTunes") || calls != 1 || brainzCalls != 1 || len(got.Candidates) != 1 {
		t.Fatalf("failure hidden: %+v %v calls %d", got, err, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.searchAutoMatch(ctx, j)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation ignored: %v calls %d", err, calls)
	}
}

func TestAutoMatchBracketVariants(t *testing.T) {
	if autoDropReason(autoSearchTerms{"Song (Live)", "Artist [Group]"}, "Song", "Artist") != "" {
		t.Fatal("bracket search did not retain plausible candidate")
	}
	if autoDropReason(autoSearchTerms{"Song (Live)", "Artist"}, "Other", "Artist") == "" {
		t.Fatal("unrelated candidate retained")
	}
	if autoDropReason(autoSearchTerms{"Song", "Artist"}, "Song - Live", "Artist") != "" {
		t.Fatal("dash version alternative lost")
	}
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song", "Other"}, "ARTIST": {"Artist"}}}}
	before := j.Proposed.Tags
	got, err := (&Store{}).searchAutoMatch(context.Background(), j)
	if err != nil || got.Status != "exhausted" || !reflect.DeepEqual(before, j.Proposed.Tags) {
		t.Fatalf("ambiguous source: %+v %v", got, err)
	}
}

func TestAutoMatchChineseVariantsRequireEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.MusicBrainz.interval = 0
	var terms []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		term := r.URL.Query().Get("term")
		terms = append(terms, term)
		if strings.Contains(term, "繁体") {
			return recordingSearchResponse(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"繁体 (Live)","artistName":"歌手 [甲]","collectionName":"Album"}]}`), nil
		}
		return recordingSearchResponse(`{"results":[]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Query().Get("query"), "繁体") {
			return recordingSearchResponse(`{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"繁体 (Live)","artist-credit":[{"name":"歌手 [甲]"}]}]}`), nil
		}
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	j := Job{Source: "source", SourceHash: "hash", Proposed: Metadata{Tags: map[string][]string{"TITLE": {"繁體 (Live)"}, "ARTIST": {"歌手 [甲]"}}}}
	j.SearchVariantPreview = &SearchVariantPreview{Source: j.Source, SourceHash: j.SourceHash, Fields: map[string]ChineseTitlePreview{
		"TITLE":  {Original: "繁體 (Live)", LanguageEvidence: "Chinese title"},
		"ARTIST": {Original: "歌手 [甲]", LanguageEvidence: "Chinese artist"},
	}}
	got, err := s.searchAutoMatch(context.Background(), j)
	if err != nil || got.Status != "exhausted" {
		t.Fatalf("conversion: %+v %v", got, err)
	}
	if !slices.Contains(terms, "繁体 歌手") || len(got.Candidates) != 2 {
		t.Fatalf("missing converted composite or candidates: %v %+v", terms, got)
	}
	terms = nil
	j.SourceHash = "changed"
	got, err = s.searchAutoMatch(context.Background(), j)
	if err != nil || got.Status != "exhausted" {
		t.Fatalf("stale evidence: %+v %v", got, err)
	}
	for _, term := range terms {
		if strings.Contains(term, "繁体") {
			t.Fatalf("converted without language evidence: %v", terms)
		}
	}
}

func TestAutoMatchCancellationDuringRequest(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"Song","artistName":"Artist","collectionName":"Album"}]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, r.Context().Err()
	})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}}}}
	result, err := s.searchAutoMatch(ctx, j)
	if !errors.Is(err, context.Canceled) || !slices.Contains(result.Candidates, "iTunes:US:2:1") {
		t.Fatalf("lost cancellation or earlier candidate: %+v, %v", result, err)
	}
}

func TestAutoMatchFreshLanguageAndPairedVariants(t *testing.T) {
	for _, tc := range []struct {
		name          string
		language      []string
		title, artist string
		convert       bool
	}{
		{"Chinese language", []string{"zh-Hant-TW"}, "繁體 (Live)", "張藝 [組]", true},
		{"Chinese extension", []string{"zh-Hant-TW-u-ca-chinese"}, "繁體 (Live)", "張藝 [組]", true},
		{"Chinese name", []string{"Chinese"}, "繁體 (Live)", "張藝 [組]", true},
		{"Japanese marker", []string{"zh", "ja-JP"}, "繁體 (Live)", "張藝 [組]", false},
		{"Korean marker", []string{"ko-KR"}, "繁體 (Live)", "張藝 [組]", false},
		{"kana veto", []string{"zh"}, "繁體かな (Live)", "張藝 [組]", false},
		{"hangul veto", []string{"zh"}, "繁體 (Live)", "張藝한 [組]", false},
		{"ambiguous language", []string{"zh", "en"}, "繁體 (Live)", "張藝 [組]", false},
		{"no marker", nil, "繁體 (Live)", "張藝 [組]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			s.MusicBrainz.interval = 0
			var terms []string
			s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
				terms = append(terms, r.URL.Query().Get("term"))
				return recordingSearchResponse(`{"results":[]}`), nil
			})
			s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
				return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
			})
			j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {tc.title}, "ARTIST": {tc.artist}, "LANGUAGE": tc.language}}}
			got, err := s.searchAutoMatch(t.Context(), j)
			if err != nil || got.Status != "exhausted" {
				t.Fatalf("search: %+v %v", got, err)
			}
			if slices.Contains(terms, "繁体 张艺") != tc.convert {
				t.Fatalf("combined converted and stripped pair: %v", terms)
			}
			if !tc.convert {
				for _, term := range terms {
					if strings.Contains(term, "繁体") || strings.Contains(term, "张艺") {
						t.Fatalf("converted without eligible language: %v", terms)
					}
				}
			}
			if len(terms) != len(slices.Compact(slices.Sorted(slices.Values(terms)))) {
				t.Fatalf("duplicate queries: %v", terms)
			}
		})
	}
}

func TestAutoMatchDistinctArtistLimitAndProviderFallback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.MusicBrainz.interval = 0
	var itunes, brainz []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		itunes = append(itunes, r.URL.Query().Get("term"))
		return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		brainz = append(brainz, r.URL.Query().Get("query"))
		return recordingSearchResponse(`{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"Song","artist-credit":[{"name":"Artist 1"}]}]}`), nil
	})
	artists := []string{"Artist 1", "artist 1"}
	for i := 2; i <= autoMatchArtistLimit+1; i++ {
		artists = append(artists, fmt.Sprintf("Artist %d", i))
	}
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": artists}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || got.Status != "retry" || !strings.Contains(got.Summary, "iTunes") || !strings.Contains(got.Summary, "403") || !strings.Contains(got.Summary, "first 16 distinct artists") {
		t.Fatalf("missing failure or limit: %+v %v", got, err)
	}
	if len(itunes) != 1 || len(brainz) != autoMatchArtistLimit || len(got.Candidates) != 1 {
		t.Fatalf("fallback lost evidence: iTunes %v, MusicBrainz %v, result %+v", itunes, brainz, got)
	}
}

func TestAutoMatchStorageFailureIsReturned(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	storage := errors.New("synthetic storage failure")
	ctx := context.WithValue(t.Context(), providerRequestCheckKey{}, func() error { return storage })
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}}}}
	_, err := s.searchAutoMatch(ctx, j)
	if !errors.Is(err, storage) {
		t.Fatalf("storage failure hidden: %v", err)
	}
}

func TestAutoMatchSimplifiedSearchesTraditional(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.MusicBrainz.interval = 0
	var terms []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		terms = append(terms, r.URL.Query().Get("term"))
		return recordingSearchResponse(`{"results":[]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"繁体 (Live)"}, "ARTIST": {"张艺 [组]"}, "LANGUAGE": {"zh-Hans"}}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || got.Status != "exhausted" || !slices.Contains(terms, "繁體 張藝") {
		t.Fatalf("traditional paired variant missing: %+v %v, queries %v", got, err, terms)
	}
}

func TestAutoMatchMusicBrainzFailureKeepsITunesVariants(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.MusicBrainz.interval = 0
	var terms []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		terms = append(terms, r.URL.Query().Get("term"))
		return recordingSearchResponse(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"Song","artistName":"Artist","collectionName":"Album"}]}`), nil
	})
	calls := 0
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
	})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song (Live)"}, "ARTIST": {"Artist [Band]"}}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || got.Status != "retry" || !strings.Contains(got.Summary, "MusicBrainz") || !strings.Contains(got.Summary, "403") || calls != 1 || len(terms) != 2 || !slices.Contains(terms, "Song Artist") || len(got.Candidates) != 1 {
		t.Fatalf("fallback lost: %+v %v, queries %v, failures %d", got, err, terms, calls)
	}
}

func TestAutoMatchReviewedLanguageVeto(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.MusicBrainz.interval = 0
	var terms []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		terms = append(terms, r.URL.Query().Get("term"))
		return recordingSearchResponse(`{"results":[]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	j := Job{Source: "source", SourceHash: "hash", Proposed: Metadata{Tags: map[string][]string{"TITLE": {"繁體"}, "ARTIST": {"歌手"}, "LANGUAGE": {"ja_JP"}}}}
	j.SearchVariantPreview = &SearchVariantPreview{Source: j.Source, SourceHash: j.SourceHash, Fields: map[string]ChineseTitlePreview{"TITLE": {Original: "繁體", LanguageEvidence: "Chinese"}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || got.Status != "exhausted" || len(terms) != 1 || terms[0] != "繁體 歌手" {
		t.Fatalf("Japanese veto lost: %+v %v, queries %v", got, err, terms)
	}
}

func TestAutoMatchLongTitleStillTriesCleanVariant(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	var queries []string
	s.MusicBrainz.interval = 0
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		queries = append(queries, r.URL.Query().Get("query"))
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	var itunes []string
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		itunes = append(itunes, r.URL.Query().Get("term"))
		return recordingSearchResponse(`{"results":[]}`), nil
	})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song (" + strings.Repeat("x", 320) + ")"}, "ARTIST": {"Artist"}}}}
	result, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || result.Status != "exhausted" || len(queries) != 1 || !strings.Contains(queries[0], `recording:"Song"`) || len(itunes) != 2 {
		t.Fatalf("searches %v, %v, result %+v, error %v", queries, itunes, result, err)
	}
}

type syntheticSong struct {
	title, artist string
	millis        int
}

// serveSongs gives the same songs as the iTunes and the MusicBrainz answer.
func serveSongs(s *Store, songs ...syntheticSong) *[]string {
	var itunes, brainz []string
	for i, song := range songs {
		itunes = append(itunes, fmt.Sprintf(`{"wrapperType":"track","kind":"song","trackId":%d,"collectionId":2,"trackName":%q,"artistName":%q,"collectionName":"合成专辑","discNumber":1,"trackNumber":3,"trackTimeMillis":%d}`, i+1, song.title, song.artist, song.millis))
		brainz = append(brainz, fmt.Sprintf(`{"id":"11111111-1111-4111-8111-%012d","title":%q,"length":%d,"artist-credit":[{"name":%q}]}`, i+1, song.title, song.millis, song.artist))
	}
	var queries []string
	s.MusicBrainz.interval = 0
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		queries = append(queries, r.URL.Query().Get("term"))
		return recordingSearchResponse(`{"results":[` + strings.Join(itunes, ",") + `]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return recordingSearchResponse(fmt.Sprintf(`{"count":%d,"offset":0,"recordings":[%s]}`, len(brainz), strings.Join(brainz, ","))), nil
	})
	return &queries
}

func TestAutoMatchLooseTextIsOnlyACandidate(t *testing.T) {
	const second = 1000
	for _, tc := range []struct {
		name          string
		title, artist string
		language      []string
		answer        syntheticSong
		status        string
		reason        string // of a song that is not offered
	}{
		{"same text", "测试乐章", "合成乐队", nil, syntheticSong{"测试乐章", "合成乐队", 100 * second}, "matched", ""},
		{"Traditional artist", "测试", "合成乐队", nil, syntheticSong{"测试", "合成樂隊", 100 * second}, "exhausted", ""},
		{"Traditional title and artist", "测试乐章", "合成乐队", nil, syntheticSong{"測試樂章", "合成樂隊", 100 * second}, "exhausted", ""},
		{"characters that the conversion keeps apart", "测着试你什么", "合成乐队", nil, syntheticSong{"測著試妳甚麼", "合成樂隊", 100 * second}, "exhausted", ""},
		{"Simplified answer", "測試樂章", "合成樂隊", nil, syntheticSong{"测试乐章", "合成乐队", 100 * second}, "exhausted", ""},
		{"Traditional answer with a live mark", "测试乐章", "合成乐队", nil, syntheticSong{"測試樂章 (LIVE)", "合成樂隊", 100 * second}, "exhausted", ""},
		{"live mark on both sides", "测试乐章（Live）", "合成乐队", nil, syntheticSong{"測試樂章 (LIVE)", "合成樂隊", 100 * second}, "exhausted", ""},
		{"live answer for a studio file", "测试乐章", "合成乐队", nil, syntheticSong{"测试乐章 (LIVE)", "合成乐队", 100 * second}, "exhausted", ""},
		{"studio answer for a live file", "测试乐章 (Live)", "合成乐队", nil, syntheticSong{"测试乐章", "合成乐队", 100 * second}, "exhausted", ""},
		{"another recording with the same title", "测试乐章", "合成乐队", nil, syntheticSong{"測試樂章", "合成樂隊", 160 * second}, "exhausted", ""},
		{"cover version", "测试乐章", "合成乐队", nil, syntheticSong{"測試樂章", "翻唱歌手", 100 * second}, "exhausted", "the artist differs from the source"},
		{"another title", "测试乐章", "合成乐队", nil, syntheticSong{"別的歌", "合成樂隊", 100 * second}, "exhausted", "the title differs from the source"},
		{"Japanese source", "測試", "合成樂隊", []string{"ja"}, syntheticSong{"测试", "合成樂隊", 100 * second}, "exhausted", "the title differs from the source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			serveSongs(s, tc.answer)
			tags := map[string][]string{"TITLE": {tc.title}, "ARTIST": {tc.artist}, "ALBUM": {"合成专辑"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"3"}}
			if tc.language != nil {
				tags["LANGUAGE"] = tc.language
			}
			got, err := s.searchAutoMatch(t.Context(), Job{Duration: 100, Proposed: Metadata{Tags: tags}})
			if err != nil || got.Status != tc.status {
				t.Fatalf("result %+v, error %v; want %s", got, err, tc.status)
			}
			want := []string{"MusicBrainz:11111111-1111-4111-8111-000000000001", "iTunes:HK:2:1"}
			if tc.reason != "" {
				want = nil
			}
			if !slices.Equal(got.Candidates, want) {
				t.Fatalf("candidates %v, want %v", got.Candidates, want)
			}
			said := strings.Join(got.NotOffered, "\n")
			if tc.reason == "" && said != "" || tc.reason != "" && (strings.Count(said, tc.reason) != 2 || strings.Count(said, tc.answer.title) != 2) {
				t.Fatalf("reasons for songs that are not offered: %q", said)
			}
		})
	}
}

// The saved lists of a search must say for each song why it is no candidate.
func TestAutoMatchNamesSongsThatAreNotOffered(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	songs := []syntheticSong{{"測試樂章", "合成樂隊", 100000}, {"測試樂章", "翻唱歌手", 100000}}
	for i := range 20 {
		songs = append(songs, syntheticSong{fmt.Sprintf("Other song %d", i), "Other artist", 200000})
	}
	queries := serveSongs(s, songs...)
	j := Job{Duration: 100, Proposed: Metadata{Tags: map[string][]string{"TITLE": {"测试乐章"}, "ARTIST": {"合成乐队"}}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || len(got.Candidates) != 2 || got.Names["iTunes:HK:2:1"] != "測試樂章 · 合成樂隊" {
		t.Fatalf("result %+v, error %v", got, err)
	}
	if !slices.Equal(*queries, []string{"测试乐章 合成乐队"}) {
		t.Fatalf("a comparison changed the search terms: %v", *queries)
	}
	// Only songs with the title or the length of the file are named one by one.
	if len(got.NotOffered) != 3 || strings.Contains(strings.Join(got.NotOffered, "\n"), "Other song") || !strings.Contains(got.NotOffered[2], "not offered: 40.") {
		t.Fatalf("not offered: %q", got.NotOffered)
	}
	body, err := boundedAutoMatchHistory(got)
	if err != nil {
		t.Fatal(err)
	}
	var saved AutoMatchResult
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	for _, search := range saved.Searches {
		for i, c := range search.ITunes {
			if (search.WhyNotOffered(c) == "") != (i == 0) {
				t.Fatalf("iTunes song %d: %q", i, search.WhyNotOffered(c))
			}
		}
		for i, r := range search.Recordings {
			if (search.WhyNotOffered(r) == "") != (i == 0) {
				t.Fatalf("recording %d: %q", i, search.WhyNotOffered(r))
			}
		}
	}
}

// Many near misses of one provider must not hide those of the other one.
func TestAutoMatchSharesTheListOfSongsThatAreNotOffered(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	var songs []syntheticSong
	for i := range 20 {
		songs = append(songs, syntheticSong{"Song", fmt.Sprintf("Other artist %d", i), 100000})
	}
	serveSongs(s, songs...)
	j := Job{Duration: 100, Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil {
		t.Fatal(err)
	}
	said := strings.Join(got.NotOffered, "\n")
	if strings.Count(said, "iTunes ") != 10 || strings.Count(said, "MusicBrainz: ") != 10 || !strings.HasSuffix(strings.SplitN(got.NotOffered[len(got.NotOffered)-1], ". Match", 2)[0], ": 20") {
		t.Fatalf("places are not shared: %q", got.NotOffered)
	}
	// One provider alone uses all places.
	s.MusicBrainz.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	j.Proposed.Tags["ARTIST"] = []string{"Artist B"}
	if got, err = s.searchAutoMatch(t.Context(), j); err != nil || strings.Count(strings.Join(got.NotOffered, "\n"), "iTunes ") != 20 {
		t.Fatalf("free places are not used: %q, %v", got.NotOffered, err)
	}
}

func TestAutoMatchTwoProviderFailures(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	refuse := dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
	})
	s.Catalogue.client.Transport, s.MusicBrainz.client.Transport = refuse, refuse
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Synthetic"}, "ARTIST": {"Artist"}}}}
	got, err := s.searchAutoMatch(t.Context(), j)
	if err != nil || !strings.Contains(got.Summary, "MusicBrainz") || !strings.Contains(got.Summary, "iTunes") || strings.Contains(got.Summary, ".;") {
		t.Fatalf("%s: %v", got.Summary, err)
	}
}
