package flow

import (
	"math"
	"testing"
	"time"
)

func TestDurationEvidenceAndITunesEndpoints(t *testing.T) {
	for _, trial := range []struct {
		name     string
		seconds  float64
		millis   int64
		eligible bool
		check    string
	}{
		{"literal lower endpoint", 1.001, 4001, true, "agrees"},
		{"literal upper endpoint", 4.001, 1001, true, "agrees"},
		{"literal lower outside", 1.000, 4001, false, "conflicts"},
		{"literal upper outside", 4.002, 1001, false, "conflicts"},
		{"submillisecond inside", 1.0011, 4001, true, "agrees"},
		{"submillisecond outside", 1.0009, 4001, false, "conflicts"},
		{"below whole lower endpoint", math.Nextafter(1, 0), 4000, false, "conflicts"},
		{"below fractional lower endpoint", math.Nextafter(1.001, 0), 4001, false, "conflicts"},
		{"above fractional upper endpoint", math.Nextafter(4.001, math.Inf(1)), 1001, false, "conflicts"},
		{"inside fractional lower endpoint", math.Nextafter(1.001, math.Inf(1)), 4001, true, "agrees"},
		{"inside fractional upper endpoint", math.Nextafter(4.001, 0), 1001, true, "agrees"},
		{"unknown source", 0, 1000, false, "unknown"},
		{"unknown provider", 1, 0, false, "unknown"},
		{"both unknown", 0, 0, false, "unknown"},
		{"negative source", -1, 1000, false, "unknown"},
		{"negative provider", 1, -1, false, "unknown"},
		{"not a number", math.NaN(), 1000, false, "unknown"},
		{"positive infinity", math.Inf(1), 1000, false, "conflicts"},
		{"negative infinity", math.Inf(-1), 1000, false, "unknown"},
		{"upper endpoint overflow", float64(math.MaxInt64) / 1000, math.MaxInt64, false, "conflicts"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			m := Metadata{Tags: map[string][]string{"TITLE": {"Title"}, "ARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"}}}
			e := Evidence{Identifiers: Identifiers{Release: mbReleaseID, ReleaseTrack: mbTrack, Recording: mbRecording}, SourceHash: "source", At: at, ReleaseID: mbReleaseID, RecordingID: mbRecording,
				Listed: true, Disc: 1, Media: 1, Track: 1, Tracks: 1, Millis: trial.millis, TitleStructure: true, TrackTitle: "Title"}
			checks := e.Checks(m.Value, trial.seconds)
			if got := checks[len(checks)-1]; got.Name != "Source duration" || got.Result != trial.check {
				t.Errorf("MusicBrainz duration result=%s, want %s", got.Result, trial.check)
			}
			if problem := e.titleProblem(m.Value, trial.seconds); (problem == "") != trial.eligible {
				t.Errorf("MusicBrainz title eligibility=%t, want %t: %s", problem == "", trial.eligible, problem)
			}
			// Do not give iTunes a separate MusicBrainz conflict that could mask
			// an incorrect iTunes duration decision.
			j := Job{SourceHash: "source", Duration: trial.seconds, Proposed: m, Selected: &Selection{Candidate: Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Title: "Original title", Artist: "Original artist", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: trial.millis}, SourceHash: "source", At: at, UniqueTrack: true}}
			for _, field := range []struct{ name, problem string }{{"title", j.ITunesTitleProblem()}, {"artist", j.ITunesArtistProblem()}} {
				if (field.problem == "") != trial.eligible {
					t.Errorf("iTunes %s eligibility=%t, want %t: %s", field.name, field.problem == "", trial.eligible, field.problem)
				}
			}
		})
	}
}

func TestDurationRankingEndpoints(t *testing.T) {
	for _, trial := range []struct {
		name          string
		seconds       float64
		first, second int64
	}{
		{"three-second inclusive endpoint", 1.001, 4002, 4001},
		{"below three-second whole endpoint", math.Nextafter(1, 0), 4000, 1000},
		{"below three-second fractional endpoint", math.Nextafter(1.001, 0), 4001, 1001},
		{"above three-second fractional endpoint", math.Nextafter(4.001, math.Inf(1)), 1001, 4001},
		{"ten-second inclusive endpoint", 1.001, 12001, 11001},
		{"below ten-second whole endpoint", math.Nextafter(1, 0), 11000, 10000},
		{"below ten-second fractional endpoint", math.Nextafter(1.001, 0), 11001, 10001},
		{"above ten-second fractional endpoint", math.Nextafter(11.001, math.Inf(1)), 1001, 2001},
	} {
		t.Run(trial.name, func(t *testing.T) {
			j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Title"}, "ARTIST": {"Artist"}}}}
			found := []Candidate{{TrackID: 1, Title: "Title", Artist: "Artist", Millis: trial.first}, {TrackID: 2, Title: "Title", Artist: "Artist", Millis: trial.second}}
			rank(found, j, "artist", trial.seconds)
			if found[0].TrackID != 2 {
				t.Fatalf("duration tiers ranked outside candidate first: %v", found)
			}
		})
	}
}

func TestDurationRankingPreservesOtherSemantics(t *testing.T) {
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Title"}, "ARTIST": {"Artist"}}}}
	for _, seconds := range []float64{0, 1} {
		found := []Candidate{{TrackID: 1, Title: "Title", Artist: "Artist", Millis: 10000}, {TrackID: 2, Title: "Title", Artist: "Artist", Millis: 0}}
		rank(found, j, "artist", seconds)
		if found[0].TrackID != 2 {
			t.Fatal("discovery ranking changed its existing zero-duration hint behavior")
		}
	}
	for _, seconds := range []float64{1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		found := []Candidate{{TrackID: 1, Title: "Title", Artist: "Artist", Millis: 1000}, {TrackID: 2, Title: "Title", Artist: "Artist", Millis: 1000}}
		rank(found, j, "artist", seconds)
		if found[0].TrackID != 1 {
			t.Fatal("equal-duration tiers lost stable ordering")
		}
	}
	found := []Candidate{{TrackID: 1, Title: "Other title", Artist: "Artist", Millis: 1000}, {TrackID: 2, Title: "Title", Artist: "Artist", Millis: 20000}}
	rank(found, j, "artist", 1)
	if found[0].TrackID != 2 {
		t.Fatal("duration tiers replaced higher-priority text matching")
	}
}

func TestDurationEndpointArithmetic(t *testing.T) {
	for _, trial := range []struct {
		name    string
		millis  int64
		seconds float64
		limit   int64
		want    bool
	}{
		{"upper overflow", math.MaxInt64, float64(math.MaxInt64) / 1000, 3000, false},
		{"lower overflow", math.MinInt64, float64(math.MinInt64) / 1000, 3000, false},
		{"last safe upper endpoint", math.MaxInt64 - 3000, float64(math.MaxInt64) / 1000, 3000, true},
		{"last safe lower endpoint", math.MinInt64 + 3000, float64(math.MinInt64) / 1000, 3000, true},
		{"one beyond safe upper", math.MaxInt64 - 2999, float64(math.MaxInt64) / 1000, 3000, false},
		{"one beyond safe lower", math.MinInt64 + 2999, float64(math.MinInt64) / 1000, 3000, false},
		{"ten-second upper overflow", math.MaxInt64, float64(math.MaxInt64) / 1000, 10000, false},
		{"ten-second lower overflow", math.MinInt64, float64(math.MinInt64) / 1000, 10000, false},
		{"not a number", 1000, math.NaN(), 3000, false},
		{"positive infinity", 1000, math.Inf(1), 3000, false},
		{"negative infinity", 1000, math.Inf(-1), 3000, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if got := durationWithin(trial.millis, trial.seconds, trial.limit); got != trial.want {
				t.Fatalf("duration agreement=%t, want %t", got, trial.want)
			}
		})
	}
}
