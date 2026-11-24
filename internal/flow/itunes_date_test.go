package flow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestITunesEditionDateWrapper(t *testing.T) {
	wrapper := `"wrapperType":"collection",`
	add := func(field string) string {
		return strings.Replace(twoSongCollection, wrapper, wrapper+field, 1)
	}
	cases := []struct {
		name, wire, timestamp, day string
	}{
		{"valid leap day", add(`"releaseDate":"2020-02-29T00:00:00Z",`), "2020-02-29T00:00:00Z", "2020-02-29"},
		{"missing", twoSongCollection, "", ""},
		{"song only", strings.Replace(twoSongCollection, `"trackId":30,`, `"releaseDate":"2020-02-29T00:00:00Z","trackId":30,`, 1), "", ""},
		{"null", add(`"releaseDate":null,`), "", ""},
		{"wrong type", add(`"releaseDate":42,`), "", ""},
		{"duplicate", add(`"releaseDate":"2020-02-29T00:00:00Z","releaseDate":"2020-02-29T00:00:00Z",`), "", ""},
		{"alias", add(`"ReleaseDate":"2020-02-29T00:00:00Z",`), "", ""},
		{"alias duplicate", add(`"releaseDate":"2020-02-29T00:00:00Z","ReleaseDate":"2020-02-29T00:00:00Z",`), "", ""},
		{"invalid day", add(`"releaseDate":"2021-02-29T00:00:00Z",`), "", ""},
		{"zero year", add(`"releaseDate":"0000-01-01T00:00:00Z",`), "", ""},
		{"offset", add(`"releaseDate":"2020-02-29T00:00:00+00:00",`), "", ""},
		{"non-midnight", add(`"releaseDate":"2020-02-29T01:00:00Z",`), "2020-02-29T01:00:00Z", "2020-02-29"},
		{"observed collection timestamp", add(`"releaseDate":"2020-02-07T08:00:00Z",`), "2020-02-07T08:00:00Z", "2020-02-07"},
		{"same-day song time", strings.Replace(add(`"releaseDate":"2020-02-07T08:00:00Z",`), `"trackId":31,`, `"releaseDate":"2020-02-07T12:00:00Z","trackId":31,`, 1), "2020-02-07T08:00:00Z", "2020-02-07"},
		{"contradictory song day", strings.Replace(add(`"releaseDate":"2020-02-07T08:00:00Z",`), `"trackId":31,`, `"releaseDate":"2020-02-08T00:00:00Z","trackId":31,`, 1), "", ""},
		{"ambiguous song offset", strings.Replace(add(`"releaseDate":"2020-02-07T08:00:00Z",`), `"trackId":31,`, `"releaseDate":"2020-02-07T12:00:00+01:00","trackId":31,`, 1), "", ""},
		{"fraction", add(`"releaseDate":"2020-02-29T00:00:00.000Z",`), "", ""},
		{"escaped timestamp", add(`"releaseDate":"2020-02-29T00:00:00\u005a",`), "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var root struct {
				Results []itunesResult `json:"results"`
			}
			if err := json.Unmarshal([]byte(twoSongCollection), &root); err != nil {
				t.Fatal(err)
			}
			c, ok := candidate(root.Results[1], "HK")
			if !ok {
				t.Fatal("invalid test candidate")
			}
			selection := Selection{Candidate: c, CollectionAlbum: c.Album, AlbumArtist: "Album artist", Total: 2}
			e := &ITunesEditionEligibility{Collection: ITunesCollectionObservation{Retained: &ITunesCollectionSnapshot{Selection: selection, Wire: collectionWireBytes(tc.wire)}}}
			timestamp, day, err := itunesEditionDate(e)
			if tc.timestamp == "" {
				if err == nil {
					t.Fatalf("accepted %q as %q", timestamp, day)
				}
				return
			}
			if err != nil || timestamp != tc.timestamp || day != tc.day {
				t.Fatalf("got timestamp %q, day %q, error %v", timestamp, day, err)
			}
		})
	}
	if _, _, err := itunesEditionDate(nil); err == nil {
		t.Fatal("accepted missing edition")
	}
}
