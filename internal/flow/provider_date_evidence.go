package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// providerDateCapture retains the native bytes alongside the parsed precision.
// It is not an approval and is not persisted by requestProviderDate.
type providerDateCapture struct {
	Response        []byte
	Date, Precision string
}

// requestProviderDate is an internal query primitive, not a refresh operation.
// The caller must persist an attempt and provide a check that re-reads every
// member, source and owned output against its saved snapshot. The caller must
// retain the returned native evidence and separately obtain apply consent.
func (s *Store) requestProviderDate(ctx context.Context, jobs []Job, consent bool, check func(context.Context) error) (*providerDateCapture, error) {
	if !consent || check == nil {
		return nil, errors.New("a separate provider request consent and current snapshot check are required")
	}
	if err := checkReviewedDateMembers(jobs); err != nil {
		return nil, err
	}
	var release string
	var prior []string
	count := 0
	for _, j := range jobs {
		if j.Approved == nil {
			continue
		}
		a, err := providerDateIdentity(j)
		if err != nil {
			return nil, err
		}
		if count == 0 {
			release, prior = a.Binding.Release, slices.Clone(j.Approved.Tags["DATE"])
		} else if release != a.Binding.Release || !reflect.DeepEqual(prior, j.Approved.Tags["DATE"]) {
			return nil, errors.New("approved members disagree on edition or saved DATE")
		}
		count++
	}
	if count == 0 {
		return nil, errors.New("provider date needs an approved member")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	checkRequest := func() error { return check(ctx) }
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, checkRequest)
	ctx = context.WithValue(ctx, artistRefreshRequestKey{}, true)
	if err := checkRequest(); err != nil {
		return nil, err
	}
	done, err := s.metadataJob(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	_, _, body, err := s.MusicBrainz.releaseLayoutResponse(ctx, release)
	if err != nil {
		return nil, err
	}
	if err := checkRequest(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	value, precision, err := providerDateValue(body, jobs)
	if err != nil {
		return nil, err
	}
	return &providerDateCapture{Response: slices.Clone(body), Date: value, Precision: precision}, nil
}

// providerDateValue validates native evidence against independently accepted
// identities. It does not save a preview or grant permission to change metadata.
// The caller must also bind and recheck all members, sources and owned outputs.
func providerDateValue(body []byte, jobs []Job) (string, string, error) {
	if len(body) == 0 || len(body) > maxReleaseInspectionWireBytes {
		return "", "", errors.New("MusicBrainz release response exceeds the retained evidence limit")
	}
	if !utf8.Valid(body) {
		return "", "", errors.New("MusicBrainz release response is not valid UTF-8; saved evidence is unchanged")
	}
	if err := checkLayoutCollections(body); err != nil {
		return "", "", err
	}
	var release mbRelease
	if err := json.Unmarshal(body, &release); err != nil {
		return "", "", errors.New("MusicBrainz release response cannot be read")
	}
	layout, err := release.fullLayout(release.ID)
	if err != nil {
		return "", "", err
	}
	observation, err := parseReleaseDate(body)
	if err != nil {
		return "", "", err
	}
	if observation.Status != "supplied" || len(observation.Fields) != 1 {
		return "", "", fmt.Errorf("MusicBrainz release date is %s; saved dates remain unchanged", observation.Status)
	}
	var value string
	if err := json.Unmarshal([]byte(observation.Fields[0].Value), &value); err != nil {
		return "", "", err
	}
	if err := checkReviewedDateMembers(jobs); err != nil {
		return "", "", err
	}
	var prior []string
	approved := 0
	for _, j := range jobs {
		if j.Approved == nil {
			continue
		}
		approved++
		a, err := providerDateIdentity(j)
		if err != nil {
			return "", "", err
		}
		if approved == 1 {
			prior = slices.Clone(j.Approved.Tags["DATE"])
		} else if !reflect.DeepEqual(prior, j.Approved.Tags["DATE"]) {
			return "", "", errors.New("approved release members have different DATE values")
		}
		old := a.Inspection.Preview.Layout
		if old.Release != layout.Release || old.Media != layout.Media || len(old.Positions) != len(layout.Positions) {
			return "", "", fmt.Errorf("%s: fresh edition layout differs from accepted identity", j.Source)
		}
		for _, p := range old.Positions {
			i := slices.IndexFunc(layout.Positions, func(q LayoutPosition) bool { return q.ReleaseTrack == p.ReleaseTrack })
			if i < 0 || layout.Positions[i].Recording != p.Recording || layout.Positions[i].Disc != p.Disc || layout.Positions[i].Track != p.Track || layout.Positions[i].Tracks != p.Tracks {
				return "", "", fmt.Errorf("%s: fresh edition inventory differs from accepted identity", j.Source)
			}
		}
		var millis int64
		for _, medium := range release.Media {
			for _, track := range medium.Tracks {
				if track.ID == a.Binding.ReleaseTrack && track.Length != nil {
					millis = *track.Length
				}
			}
		}
		if millis <= 0 || !durationWithin(millis, j.Duration, 3000) {
			return "", "", fmt.Errorf("%s: fresh release track duration differs from accepted identity", j.Source)
		}
	}
	if approved == 0 {
		return "", "", errors.New("provider date needs an approved member")
	}
	return value, observation.Precision, nil
}

// providerDateIdentity checks the already accepted authority before a request.
func providerDateIdentity(j Job) (*AcceptedRecordingIdentity, error) {
	if j.Approved == nil || j.Source == "" || j.SourceHash == "" || j.ApprovedSourceHash != j.SourceHash || strings.TrimSpace(j.ApprovalNote) == "" {
		return nil, fmt.Errorf("%s: current source needs its own written approval", j.Source)
	}
	if err := dateCorrectionBoundary(j); err != nil {
		return nil, fmt.Errorf("%s: %w", j.Source, err)
	}
	a := j.AcceptedRecordingIdentity
	if a == nil || a.Binding.Source != j.Source || a.Binding.SourceHash != j.SourceHash || a.Binding.SourceSeconds != j.Duration {
		return nil, fmt.Errorf("%s: accepted recording identity is not bound to this source", j.Source)
	}
	if err := j.checkPublishedAcceptedEvidence(); err != nil {
		return nil, fmt.Errorf("%s: %w", j.Source, err)
	}
	if err := j.acceptedRelationshipContradictions(*a); err != nil {
		return nil, fmt.Errorf("%s: %w", j.Source, err)
	}
	return a, nil
}
