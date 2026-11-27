package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
)

// This key retains a bounded native response separately from the selected-song
// observation. The caller validates it; it never enters the typed cache.
type itunesAlbumRefreshWireKey struct{}
type itunesAlbumRefreshWire struct{ body []byte }

// checkITunesAlbumLayout accepts only a title change to a complete, current,
// independently accepted collection. The old selection parser remains strict.
func checkITunesAlbumLayout(body []byte, jobs []Job) (string, string, int64, error) {
	bad := func() (string, string, int64, error) {
		return "", "", 0, errors.New("iTunes collection evidence is incomplete, changed or unsupported")
	}
	if len(body) == 0 || len(body) > maxCollectionWireBytes || !validJSONUnicode(body) || rejectWireDuplicates(body, 0) != nil {
		return bad()
	}
	var top map[string]json.RawMessage
	var entries []json.RawMessage
	var count int
	if json.Unmarshal(body, &top) != nil || top == nil || json.Unmarshal(top["resultCount"], &count) != nil || json.Unmarshal(top["results"], &entries) != nil || count != len(entries) {
		return bad()
	}
	var title, store string
	var collection int64
	approved := 0
	for _, j := range jobs {
		if j.Approved == nil {
			continue
		}
		approved++
		a, err := providerDateIdentity(j)
		e := j.AcceptedITunesEdition
		if err != nil || e == nil || !reflect.DeepEqual(e.Identity, *a) || e.Binding != eligibilityBinding(*e) || e.Collection.Retained == nil || !reflect.DeepEqual(j.CollectionObservation, &e.Collection) {
			return bad()
		}
		snap := e.Collection.Retained
		if snap.Source != j.Source || snap.SourceHash != j.SourceHash || snap.Selection.SourceHash != j.SourceHash || e.Links.Preview == nil || e.Links.Preview.Native == nil {
			return bad()
		}
		if err := eligibilityLink(e.Links.Preview.Native.Response, a.Binding.Release, snap.Selection.Store, snap.Selection.CollectionID); err != nil {
			return bad()
		}
		p := &RecordingObservation{Source: a.Binding.Source, SourceHash: a.Binding.SourceHash, ListToken: a.Binding.ListToken, Result: a.Result, Revision: a.Revision, At: a.Binding.SelectedAt, Inspection: a.Inspection, MediumFormatObservation: &e.Formats}
		if err := eligibilityDigital(p); err != nil {
			return bad()
		}
		if approved == 1 {
			store, collection = snap.Selection.Store, snap.Selection.CollectionID
		} else if store != snap.Selection.Store || collection != snap.Selection.CollectionID {
			return bad()
		}
		old := collectionWire{selected: snap.Selection}
		if old.parse(snap.Wire) != nil || !sameITunesAlbumNativeExceptTitle(snap.Wire, body) {
			return bad()
		}
		oldRows, err := collectionResponse(snap.Wire, collection)
		if err != nil || checkAcceptedITunesTracks(j, *a, snap.Selection, oldRows) != nil {
			return bad()
		}
		freshRows, err := collectionResponse(body, collection)
		if err != nil || len(freshRows) != len(oldRows) || len(freshRows) != len(entries) {
			return bad()
		}
		var normalized []json.RawMessage
		lastDisc, lastTrack := 0, 0
		wrapper := 0
		for i, fresh := range freshRows {
			prior := oldRows[i]
			if fresh.WrapperType == "collection" {
				wrapper++
				if i != 0 || fresh.CollectionName == "" || fresh.CollectionName != strings.TrimSpace(fresh.CollectionName) || !text(fresh.CollectionName) {
					return bad()
				}
				if title != "" && title != fresh.CollectionName {
					return bad()
				}
				title = fresh.CollectionName
			} else {
				if title == "" || fresh.CollectionName != title || fresh.TrackTimeMillis <= 0 || prior.TrackTimeMillis <= 0 || fresh.TrackTimeMillis != prior.TrackTimeMillis || fresh.DiscNumber < lastDisc || fresh.DiscNumber == lastDisc && fresh.TrackNumber != lastTrack+1 || fresh.DiscNumber != lastDisc && fresh.TrackNumber != 1 {
					return bad()
				}
				lastDisc, lastTrack = fresh.DiscNumber, fresh.TrackNumber
			}
			// All parsed native fields other than collection title remain exact.
			fresh.CollectionName, prior.CollectionName = "", ""
			if !reflect.DeepEqual(fresh, prior) {
				return bad()
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal(entries[i], &fields) != nil || fields == nil {
				return bad()
			}
			name := snap.Selection.CollectionAlbum
			if fresh.WrapperType == "collection" {
				name = snap.Selection.Album
			}
			fields["collectionName"], _ = json.Marshal(name)
			item, err := json.Marshal(fields)
			if err != nil {
				return bad()
			}
			normalized = append(normalized, item)
		}
		if wrapper != 1 {
			return bad()
		}
		clone := make(map[string]json.RawMessage, len(top))
		for key, value := range top {
			clone[key] = value
		}
		clone["results"], _ = json.Marshal(normalized)
		normalizedBody, err := json.Marshal(clone)
		if err != nil || (&collectionWire{selected: snap.Selection}).parse(normalizedBody) != nil {
			return bad()
		}
	}
	if approved == 0 || !slices.ContainsFunc(Stores, func(x struct{ Code, Name string }) bool { return x.Code == store }) || collection <= 0 {
		return bad()
	}
	return title, store, collection, nil
}

// Compare every native field, including fields unknown to the typed parser.
// UseNumber retains integer precision and rejects different numeric spellings.
func sameITunesAlbumNativeExceptTitle(old, fresh []byte) bool {
	return sameITunesAlbumNative(old, fresh, false)
}

func sameITunesAlbumNative(old, fresh []byte, artist bool) bool {
	normalize := func(body []byte) (any, error) {
		if rejectWireDuplicates(body, 0) != nil {
			return nil, errors.New("duplicate native field")
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var value map[string]any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		rows, ok := value["results"].([]any)
		if !ok {
			return nil, errors.New("missing native results")
		}
		for _, row := range rows {
			fields, ok := row.(map[string]any)
			if !ok {
				return nil, errors.New("invalid native result")
			}
			if !artist {
				delete(fields, "collectionName")
			} else if fields["wrapperType"] == "collection" {
				delete(fields, "artistName")
			}
		}
		return value, nil
	}
	a, err := normalize(old)
	if err != nil {
		return false
	}
	b, err := normalize(fresh)
	return err == nil && reflect.DeepEqual(a, b)
}

// Compare every accepted native song with the complete accepted release layout.
// The saved inspection's decoder verifies the layout and lengths against its wire.
func checkAcceptedITunesTracks(j Job, a AcceptedRecordingIdentity, selection Selection, rows []itunesResult) error {
	bad := errors.New("accepted iTunes and release inventories do not correspond")
	p := a.Inspection.Preview
	if p == nil || p.Native == nil || rejectWireDuplicates(p.Native.Response, 0) != nil || checkRecordingIdentityLayout(p.Layout) != nil {
		return bad
	}
	var wire struct {
		Media []struct {
			Tracks []struct {
				ID        string `json:"id"`
				Recording struct {
					Length *int64 `json:"length"`
				} `json:"recording"`
			} `json:"tracks"`
		} `json:"media"`
	}
	if json.Unmarshal(p.Native.Response, &wire) != nil {
		return bad
	}
	recordingMillis := map[string]int64{}
	for _, medium := range wire.Media {
		for _, track := range medium.Tracks {
			if track.Recording.Length != nil {
				if *track.Recording.Length <= 0 {
					return bad
				}
				recordingMillis[track.ID] = *track.Recording.Length
			}
		}
	}
	positions := map[[2]int]LayoutPosition{}
	for _, pos := range p.Layout.Positions {
		positions[[2]int{pos.Disc, pos.Track}] = pos
	}
	matched := 0
	for _, row := range rows {
		if row.WrapperType != "track" {
			continue
		}
		pos, ok := positions[[2]int{row.DiscNumber, row.TrackNumber}]
		if !ok || row.DiscCount != p.Layout.Media || row.TrackCount != pos.Tracks || row.TrackTimeMillis <= 0 || conflictingTrackVersions(pos.Title, row.TrackName) {
			return bad
		}
		for _, millis := range []int64{p.Millis[pos.ReleaseTrack], recordingMillis[pos.ReleaseTrack]} {
			if millis > 0 && absMillis(millis, row.TrackTimeMillis) > 3000 {
				return bad
			}
		}
		if row.TrackID == selection.TrackID && (pos.ReleaseTrack != a.Binding.ReleaseTrack || pos.Recording != a.Binding.Recording || !durationWithin(row.TrackTimeMillis, j.Duration, 3000)) {
			return bad
		}
		matched++
	}
	if matched != len(positions) {
		return bad
	}
	return nil
}

func itunesAlbumWireTitle(body []byte, collection int64) (string, error) {
	bad := errors.New("invalid iTunes album response")
	if len(body) == 0 || len(body) > maxCollectionWireBytes || !validJSONUnicode(body) || rejectWireDuplicates(body, 0) != nil {
		return "", bad
	}
	rows, err := collectionResponse(body, collection)
	if err != nil || len(rows) < 2 || rows[0].WrapperType != "collection" || !text(rows[0].CollectionName) || rows[0].CollectionName != strings.TrimSpace(rows[0].CollectionName) {
		return "", bad
	}
	for _, row := range rows[1:] {
		if row.WrapperType != "track" || row.CollectionName != rows[0].CollectionName || row.TrackTimeMillis <= 0 {
			return "", bad
		}
	}
	return rows[0].CollectionName, nil
}

func itunesAlbumRefreshTarget(jobs []Job) (string, string, int64, error) {
	for _, job := range jobs {
		if job.Approved != nil && job.AcceptedITunesEdition != nil && job.AcceptedITunesEdition.Collection.Retained != nil {
			return checkITunesAlbumLayout(job.AcceptedITunesEdition.Collection.Retained.Wire, jobs)
		}
	}
	return "", "", 0, errors.New("no current-source accepted iTunes edition")
}

// The artist action permits only the collection wrapper's artistName to differ.
// The title action independently checks each accepted edition and its full layout.
func checkITunesAlbumArtistLayout(body []byte, jobs []Job) (string, string, int64, error) {
	_, store, collection, err := itunesAlbumRefreshTarget(jobs)
	if err != nil {
		return "", "", 0, err
	}
	title, err := itunesAlbumWireTitle(body, collection)
	if err != nil {
		return "", "", 0, err
	}
	for _, j := range jobs {
		if j.Approved == nil {
			continue
		}
		old := j.AcceptedITunesEdition.Collection.Retained.Wire
		if !sameITunesAlbumNative(old, body, true) {
			return "", "", 0, errors.New("the collection changed outside the wrapper artist credit")
		}
	}
	_, err = itunesAlbumArtistValue(body, collection)
	return title, store, collection, err
}

func itunesAlbumArtistValue(body []byte, collection int64) (string, error) {
	rows, err := collectionResponse(body, collection)
	if err != nil || len(rows) < 2 || rows[0].WrapperType != "collection" || !text(rows[0].ArtistName) || rows[0].ArtistName != strings.TrimSpace(rows[0].ArtistName) {
		return "", errors.New("invalid iTunes collection wrapper artist")
	}
	return rows[0].ArtistName, nil
}
