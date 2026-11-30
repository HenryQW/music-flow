package flow

import "errors"

func (j Job) rejectWrongMatchIdentity(identity *AcceptedRecordingIdentity, proposed Metadata) error {
	var old Identifiers
	if a := j.AcceptedRecordingIdentity; a != nil {
		old = Identifiers{Release: a.Binding.Release, ReleaseTrack: a.Binding.ReleaseTrack, Recording: a.Binding.Recording}
	} else if j.AutomaticIdentity != nil {
		old = *j.AutomaticIdentity
	} else {
		releases := j.Approved.VerifiedIDs("MusicBrainz release")
		tracks := j.Approved.VerifiedIDs("MusicBrainz release track")
		recordings := j.Approved.VerifiedIDs("MusicBrainz recording")
		if len(releases) != 1 || len(tracks) != 1 || len(recordings) != 1 {
			return nil
		}
		old = Identifiers{Release: releases[0], ReleaseTrack: tracks[0], Recording: recordings[0]}
	}
	same := func(release, track, recording string) bool {
		return release != "" && track != "" && recording != "" && release == old.Release && track == old.ReleaseTrack && recording == old.Recording
	}
	if identity != nil && same(identity.Binding.Release, identity.Binding.ReleaseTrack, identity.Binding.Recording) {
		return errors.New("the selected recording and edition are the same as the rejected match")
	}
	releases := proposed.VerifiedIDs("MusicBrainz release")
	tracks := proposed.VerifiedIDs("MusicBrainz release track")
	recordings := proposed.VerifiedIDs("MusicBrainz recording")
	for _, release := range releases {
		for _, track := range tracks {
			for _, recording := range recordings {
				if same(release, track, recording) {
					return errors.New("the verified recording and edition are the same as the rejected match")
				}
			}
		}
	}
	return nil
}

// CanReopenWrongMatch checks whether the published identity can be reviewed again.
func (j Job) CanReopenWrongMatch() error {
	if err := j.CanCorrectTrack(); err != nil {
		return err
	}
	if j.Classical != nil || j.DraftClassical != nil {
		return errors.New("wrong-match correction of classical mapping is not supported")
	}
	if j.Release != nil {
		return errors.New("wrong-match correction of an associated release member is not supported; its identity may supply release evidence")
	}
	if j.WrongMatch {
		return errors.New("wrong-match correction is already open")
	}
	return nil
}

// ReopenWrongMatch retains the saved approval and owned output while requiring
// a separate different-identity decision and approval for the same source.
func (s *Store) ReopenWrongMatch(id int64, rev int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev {
		return errors.New("track changed; reload before reopening the match")
	}
	if err = j.CanReopenWrongMatch(); err != nil {
		return err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	hash, err := rootHash(s.input, j.Source)
	if err != nil {
		return err
	}
	if hash != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	if err = j.retireImportedTitles(); err != nil {
		return err
	}
	if err = j.retireImportedArtists(); err != nil {
		return err
	}
	if err = j.retainUnapprovedImportedAlbumTitles(); err != nil {
		return err
	}
	j.State, j.WrongMatch, j.NewIdentity = "review", true, ""
	j.Lookup, j.Selected, j.Query, j.MusicBrainz, j.AcoustID = nil, nil, nil, nil, nil
	j.RecordingSearch, j.LRCLIBSearch, j.QQMusicSearch = nil, nil, nil
	j.CollectionObservation, j.SearchVariantPreview, j.SearchVariantRequest, j.SearchAttempt = nil, nil, nil, nil
	j.Draft, j.DraftNote, j.ChosenLyrics = nil, "", nil
	j.DraftTitle, j.DraftITunesTitle, j.DraftResolution, j.DraftITunesArtist = nil, nil, nil, nil
	j.DraftArtistResolution, j.DraftGenre, j.DraftDate, j.DraftClassification = nil, nil, nil, nil
	j.DraftRecordingGenre, j.DraftGenreResolution, j.DraftEditionReuse = nil, nil, nil
	j.RelationshipPreview, j.DraftRelationships, j.DraftRelease = nil, nil, nil
	j.FirstChineseTitle, j.FirstChinesePreview, j.FirstChineseRequest = nil, nil, nil
	j.FirstChineseArtist, j.FirstChineseArtistPreview, j.FirstChineseArtistRequest = nil, nil, nil
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
	j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview, j.FirstChineseAlbumTitleRequest = nil, nil, nil
	j.Refresh, j.LyricRefresh, j.Retry = nil, nil, nil
	j.Message = "The published recording or edition was marked wrong. Record a different identity and approve it explicitly. The published copy remains until validated replacement."
	return s.save(&j)
}
