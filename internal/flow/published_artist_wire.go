package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// Distinguish an unreadable response from provider failure and local refusal.
// This boundary is opt-in and does not widen the shared title/identity parser.
type artistResponseError struct{ cause error }

func (e *artistResponseError) Error() string { return "Malformed artist response: " + e.cause.Error() }

type artistITunesWire struct {
	Saved     Selection
	Presence  string
	Selection *Selection
}
type artistITunesWireKey struct{}

func (c *ITunes) artistLookup(ctx context.Context, saved Selection) (artistITunesWire, error) {
	wire := &artistITunesWire{Saved: saved}
	_, err := c.get(context.WithValue(ctx, artistITunesWireKey{}, wire), "/lookup", albumQuery(saved.Store, saved.CollectionID), true)
	return *wire, err
}

// Parse the exact selected song without requiring a title or album credit.
// Empty, null and omitted artist fields are observations, not network failures.
func (w *artistITunesWire) parse(body []byte) error {
	bad := func(err error) error { return &artistResponseError{err} }
	if !validJSONUnicode(body) {
		return bad(errors.New("iTunes artist data must contain valid Unicode"))
	}
	if err := rejectRepeatedLayoutFields(body, "results"); err != nil {
		return bad(err)
	}
	var raw struct{ Results json.RawMessage }
	if err := json.Unmarshal(body, &raw); err != nil {
		return bad(err)
	}
	var selected *itunesResult
	var presence string
	collections := 0
	seen := map[int64]bool{}
	_, err := layoutArray(raw.Results, 201, "iTunes collection results", func(entry json.RawMessage) error {
		if err := rejectRepeatedLayoutFields(entry, "wrapperType", "kind", "trackId", "collectionId", "artistName", "discNumber", "discCount", "trackNumber", "trackCount", "trackTimeMillis"); err != nil {
			return err
		}
		var r itunesResult
		if err := json.Unmarshal(entry, &r); err != nil {
			return err
		}
		if r.CollectionID != w.Saved.CollectionID {
			return nil
		}
		if r.TrackID > 0 {
			if seen[r.TrackID] {
				return errors.New("iTunes repeats a track identifier")
			}
			seen[r.TrackID] = true
		}
		if r.WrapperType == "collection" {
			collections++
		}
		if r.TrackID != w.Saved.TrackID {
			return nil
		}
		if r.WrapperType != "track" || r.Kind != "song" {
			return errors.New("selected iTunes identity is not a song")
		}
		var artist struct {
			Name json.RawMessage `json:"artistName"`
		}
		if err := json.Unmarshal(entry, &artist); err != nil {
			return err
		}
		switch {
		case len(artist.Name) == 0:
			presence = "missing"
		case strings.TrimSpace(string(artist.Name)) == "null":
			presence = "null"
		case r.ArtistName == "":
			presence = "empty"
		default:
			if !text(r.ArtistName) {
				return errors.New("iTunes artist text is invalid")
			}
			presence = "supplied"
		}
		selected = &r
		return nil
	})
	if err != nil {
		return bad(err)
	}
	if collections > 1 {
		return bad(errors.New("iTunes repeats the selected collection"))
	}
	w.Presence = "absent"
	if collections == 0 || selected == nil {
		return nil
	}
	w.Presence = presence
	// Keep the exact returned identity and position evidence even when its
	// artist is missing, null or empty. Presence never becomes consent.
	r := selected
	w.Selection = &Selection{Candidate: Candidate{Store: w.Saved.Store, TrackID: r.TrackID, CollectionID: r.CollectionID, Artist: r.ArtistName, Title: r.TrackName, Album: r.CollectionName, Disc: r.DiscNumber, Discs: r.DiscCount, Track: r.TrackNumber, Tracks: r.TrackCount, Millis: r.TrackTimeMillis}, UniqueTrack: true}
	return nil
}

func (c *MusicBrainz) artistTrackCredit(ctx context.Context, release, track string) (mbRelease, ReleaseLayout, *TrackCreditEvidence, error) {
	key := "/ws/2/release/" + release + "?" + url.Values{"inc": {"recordings artist-credits"}, "fmt": {"json"}}.Encode()
	body, err := c.get(ctx, key)
	if err != nil {
		return mbRelease{}, ReleaseLayout{}, nil, err
	}
	r, layout, credit, err := parseTrackCreditRelease(body, release, track)
	if err != nil {
		err = &artistResponseError{err}
	}
	return r, layout, credit, err
}
