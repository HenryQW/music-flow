package flow

import (
	"context"
	"errors"
	"slices"
)

type ProviderAlbumArtistPage struct {
	Release        int64
	Latest         *ProviderAlbumAttempt
	Credit         []TrackCreditEntry
	PreviewCredit  []TrackCreditEntry
	CreditError    error
	RequestBlocked error
	Preview        *ProviderAlbumArtistPreview
	Previews       []ProviderAlbumArtistPreview
	Decisions      []ProviderAlbumArtistDecision
	Rows           []CorrectionRow
	Blocked        error
}

// ProviderAlbumArtist exposes the retained observation and separate review.
func (s *Store) ProviderAlbumArtist(release int64) (ProviderAlbumArtistPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page := ProviderAlbumArtistPage{Release: release}
	attempts, _, err := s.loadAlbumAttempts(release)
	if err != nil {
		return page, err
	}
	if len(attempts) > 0 {
		a := attempts[len(attempts)-1]
		page.Latest = &a
		if a.Status == "observed" || a.Status == "absent" {
			page.Credit, _, page.CreditError = providerAlbumArtistCredit(a.Response)
		}
	}
	page.Previews, _, err = s.loadProviderAlbumArtistPreviews(release)
	if err != nil {
		return page, err
	}
	page.Decisions, _, err = s.loadProviderAlbumArtistDecisions(release)
	if err != nil {
		return page, err
	}
	if len(page.Previews) > 0 {
		page.Preview = &page.Previews[len(page.Previews)-1]
		page.PreviewCredit, _, err = providerAlbumArtistCredit(page.Preview.Attempt.Response)
		if err != nil {
			return page, err
		}
	}
	_, _, page.RequestBlocked = s.albumSnapshot(context.Background(), release)
	if page.RequestBlocked == nil {
		page.RequestBlocked = s.checkAlbumPriority()
	}
	if page.Preview != nil {
		page.Blocked = page.RequestBlocked
		if slices.ContainsFunc(page.Decisions, func(d ProviderAlbumArtistDecision) bool { return d.Preview == page.Preview.Number }) {
			page.Blocked = errors.New("this preview was already applied")
		}
		if page.Blocked == nil {
			page.Rows, page.Blocked = s.checkProviderAlbumArtistApplication(release, page.Preview.Attempt)
		}
	}
	return page, nil
}
