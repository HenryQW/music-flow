package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// TracklistEvidence presents two independent observations without pairing rows.
type TracklistEvidence struct {
	Source, SourceHash, Recording, Release, ReleaseTitle                              string
	RecordingSearchStatus                                                             string
	RecordingSelectedAt, RecordingListAt, RecordingSearchAttemptAt, ReleaseObservedAt time.Time
	ReleaseAttempt                                                                    int
	Store, CollectionTitle                                                            string
	CollectionID, SongID                                                              int64
	CollectionObservedAt                                                              time.Time
	CollectionRevision                                                                int
	MusicBrainz                                                                       []TracklistRow
	ITunes                                                                            []TracklistRow
}

type TracklistRow struct {
	Order, Disc, Track int
	Title, Duration    string
}

// TracklistReview reads saved evidence and checks the actual source bytes. It
// neither changes saved state nor makes provider requests.
func (s *Store) TracklistReview(id int64) (TracklistEvidence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return TracklistEvidence{}, err
	}
	if err = s.checkTitleSource(j); err != nil {
		return TracklistEvidence{}, err
	}
	return tracklistEvidence(j)
}

func tracklistEvidence(j Job) (TracklistEvidence, error) {
	var out TracklistEvidence
	p := j.RecordingObservation()
	if p == nil {
		return out, errors.New("Current saved MusicBrainz recording selection is missing or stale.")
	}
	i := p.Inspection
	if p.At.IsZero() || i.AttemptedAt.IsZero() || i.Status != "observed" || i.Failure != "" || i.Number < 1 || i.Preview == nil || i.Preview.Number != i.Number || i.Preview.At.IsZero() || i.Release != i.Preview.Layout.Release {
		return out, errors.New("The latest MusicBrainz release inspection is missing, stale or unsuccessful.")
	}
	if err := checkRecordingIdentityLayout(i.Preview.Layout); err != nil {
		return out, errors.New("The saved MusicBrainz layout is incomplete or ambiguous.")
	}
	if !j.CollectionObservationCurrent() {
		return out, errors.New("The saved iTunes collection observation is missing or stale for the selected song.")
	}
	obs, snap := j.CollectionObservation, j.CollectionObservation.Retained
	a := obs.Attempt
	if a.Status != "observed; completeness not established" || a.Failure != "" || a.Number < 1 || a.At.IsZero() || snap.At.IsZero() || snap.At.Before(a.At) || a.Source != snap.Source || a.SourceHash != snap.SourceHash || a.ReviewRevision != snap.ReviewRevision || a.Store != snap.Selection.Store || a.CollectionID != snap.Selection.CollectionID || a.TrackID != snap.Selection.TrackID {
		return out, errors.New("The latest iTunes collection attempt is missing, stale or unsuccessful.")
	}
	wire := collectionWire{selected: snap.Selection}
	if err := wire.parse(snap.Wire); err != nil {
		return out, errors.New("The saved iTunes collection response is incomplete or ambiguous.")
	}
	var body struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(snap.Wire, &body); err != nil {
		return out, errors.New("The saved iTunes collection response cannot be read.")
	}
	out = TracklistEvidence{Source: j.Source, SourceHash: j.SourceHash, Recording: p.Result.ID, RecordingSelectedAt: p.At, RecordingListAt: j.RecordingSearch.ResultAt, RecordingSearchStatus: j.RecordingSearch.Status, RecordingSearchAttemptAt: j.RecordingSearch.AttemptedAt, Release: i.Release, ReleaseTitle: i.Preview.Title, ReleaseObservedAt: i.Preview.At, ReleaseAttempt: i.Number, Store: snap.Selection.Store, CollectionID: snap.Selection.CollectionID, SongID: snap.Selection.TrackID, CollectionTitle: snap.Selection.Album, CollectionObservedAt: snap.At, CollectionRevision: snap.ReviewRevision}
	for n, pos := range i.Preview.Layout.Positions {
		out.MusicBrainz = append(out.MusicBrainz, TracklistRow{Order: n + 1, Disc: pos.Disc, Track: pos.Track, Title: pos.Title, Duration: i.Preview.SuppliedMillis(pos.ReleaseTrack)})
	}
	for _, raw := range body.Results {
		var row itunesResult
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &row) != nil || json.Unmarshal(raw, &fields) != nil {
			return TracklistEvidence{}, errors.New("The saved iTunes collection response cannot be read.")
		}
		if row.WrapperType != "track" {
			continue
		}
		duration := "Unknown"
		if v, ok := fields["trackTimeMillis"]; ok && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			var n int64
			if json.Unmarshal(v, &n) == nil && n >= 0 {
				duration = fmt.Sprint(n)
			} else {
				duration = "Unknown (invalid supplied duration)"
			}
		}
		out.ITunes = append(out.ITunes, TracklistRow{Order: len(out.ITunes) + 1, Disc: row.DiscNumber, Track: row.TrackNumber, Title: row.TrackName, Duration: duration})
	}
	return out, nil
}
