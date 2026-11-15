package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

const maxTrackCreditEntries = 64

// TrackCreditEntry preserves catalogue credit syntax, not a performer or role.
// Artist is a catalogue identity only, never an outgoing identifier decision.
type TrackCreditEntry struct {
	Name, Joinphrase string
	Artist           struct{ ID string }
}

type TrackCreditEvidence struct {
	Position LayoutPosition
	Status   string // missing, null, empty, or supplied; never provider failure.
	Entries  []TrackCreditEntry
}

// Validate every credit collection before mbRelease or credit slice allocation.
// The old identity inspection deliberately keeps only flattened credit text.
func checkTrackCredit(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "missing", nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return "null", nil
	}
	n, err := layoutArray(raw, maxTrackCreditEntries, "artist-credit entries", func(entry json.RawMessage) error {
		if err := rejectRepeatedLayoutFields(entry, "name", "joinphrase", "artist"); err != nil {
			return err
		}
		var v struct {
			Name, Joinphrase *string
			Artist           json.RawMessage
		}
		if err := json.Unmarshal(entry, &v); err != nil {
			return errors.New("artist-credit entry must contain readable name, joinphrase and artist")
		}
		if v.Name == nil || strings.TrimSpace(*v.Name) == "" || !text(*v.Name) || v.Joinphrase == nil || (*v.Joinphrase != "" && !text(*v.Joinphrase)) {
			return errors.New("artist-credit requires an exact nonempty credited name and explicit joinphrase, each at most 1024 bytes without control characters")
		}
		if err := rejectRepeatedLayoutFields(v.Artist, "id"); err != nil {
			return err
		}
		var artist struct{ ID string }
		if err := json.Unmarshal(v.Artist, &artist); err != nil || !mbid.MatchString(artist.ID) {
			return errors.New("artist-credit requires one valid nested artist identifier")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "empty", nil
	}
	return "supplied", nil
}

// Walk raw bounded objects first. Also check release and recording credits,
// because the existing inventory decoder models those collections too.
func walkTrackCredits(body []byte, visit func(string, string, json.RawMessage)) error {
	var release struct {
		Credit json.RawMessage `json:"artist-credit"`
		Media  json.RawMessage
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return err
	}
	if _, err := checkTrackCredit(release.Credit); err != nil {
		return err
	}
	_, err := layoutArray(release.Media, maxLayoutMedia, "media", func(raw json.RawMessage) error {
		var medium struct{ Tracks json.RawMessage }
		if err := json.Unmarshal(raw, &medium); err != nil {
			return err
		}
		_, err := layoutArray(medium.Tracks, maxLayoutTracks, "track positions", func(raw json.RawMessage) error {
			var track struct {
				ID        string
				Credit    json.RawMessage `json:"artist-credit"`
				Recording json.RawMessage
			}
			if err := json.Unmarshal(raw, &track); err != nil {
				return err
			}
			status, err := checkTrackCredit(track.Credit)
			if err != nil {
				return err
			}
			var recording struct {
				Credit json.RawMessage `json:"artist-credit"`
			}
			if err := json.Unmarshal(track.Recording, &recording); err != nil {
				return err
			}
			if _, err := checkTrackCredit(recording.Credit); err != nil {
				return err
			}
			visit(track.ID, status, track.Credit)
			return nil
		})
		return err
	})
	return err
}

func parseTrackCreditRelease(body []byte, release, track string) (mbRelease, ReleaseLayout, *TrackCreditEvidence, error) {
	var r mbRelease
	if !validJSONUnicode(body) {
		return r, ReleaseLayout{}, nil, errors.New("artist-credit release must contain valid Unicode text")
	}
	if err := checkLayoutCollections(body); err != nil {
		return r, ReleaseLayout{}, nil, err
	}
	var selected json.RawMessage
	var status string
	if err := walkTrackCredits(body, func(id, state string, raw json.RawMessage) {
		if id == track {
			selected, status = raw, state
		}
	}); err != nil {
		return r, ReleaseLayout{}, nil, err
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return r, ReleaseLayout{}, nil, errors.New("MusicBrainz returned an unreadable artist-credit release")
	}
	layout, err := r.fullLayout(release)
	if err != nil {
		return r, layout, nil, err
	}
	var credit *TrackCreditEvidence
	for _, p := range layout.Positions {
		if p.ReleaseTrack == track {
			credit = &TrackCreditEvidence{Position: p, Status: status}
		}
	}
	if credit == nil {
		return r, layout, nil, errors.New("exact release-track occurrence is absent from fresh inventory")
	}
	if status == "supplied" {
		err = json.Unmarshal(selected, &credit.Entries)
	}
	return r, layout, credit, err
}

// One fresh exact release through the existing bounded, paced transport.
// No cache, recording request, search, role parsing or fallback credit exists.
func (c *MusicBrainz) releaseTrackCredit(ctx context.Context, release, track string) (mbRelease, ReleaseLayout, *TrackCreditEvidence, error) {
	key := "/ws/2/release/" + release + "?" + url.Values{"inc": {"recordings artist-credits"}, "fmt": {"json"}}.Encode()
	body, err := c.get(ctx, key)
	if err != nil {
		return mbRelease{}, ReleaseLayout{}, nil, err
	}
	return parseTrackCreditRelease(body, release, track)
}
