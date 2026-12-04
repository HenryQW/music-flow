package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// LinkReview holds only the unapproved fields that Link replaces. Source
// metadata and media stay on the job; no file or approved metadata is copied.
type LinkReview struct {
	FieldPolicies                  map[string]FieldPolicy          `json:",omitempty"`
	DateCorrection                 *TrackCorrection                `json:",omitempty"`
	DateCorrectionHistory          []TrackCorrection               `json:",omitempty"`
	HistoricalReleaseDates         []ReleaseDateChoice             `json:",omitempty"`
	HistoricalITunesEditions       []ITunesEditionEligibility      `json:",omitempty"`
	HistoricalRecordingGenres      []RecordingGenreApproval        `json:",omitempty"`
	PublishedChineseGenreHistory   []PublishedChineseGenreDecision `json:",omitempty"`
	ChineseGenreHistory            []FirstChineseGenreBridge       `json:",omitempty"`
	FirstChineseGenre              *FirstChineseGenreBridge        `json:",omitempty"`
	DraftRecordingGenre            *RecordingGenreDecision         `json:",omitempty"`
	DraftGenreResolution           *GenreResolution                `json:",omitempty"`
	Lookup                         *Lookup
	Selected                       *Selection
	Draft                          map[string]string
	DraftNote                      string
	Query                          *Query
	SearchAttempt                  *TextSearchAttempt    `json:",omitempty"`
	SearchVariantPreview           *SearchVariantPreview `json:",omitempty"`
	MusicBrainz                    *Evidence
	RecordingSearch                *RecordingSearch
	DraftCoverArt                  *SelectedCoverArt   `json:",omitempty"`
	LRCLIBSearch                   *LRCLIBSearch       `json:",omitempty"`
	LRCLIBLyrics                   *LRCLIBLyricPreview `json:",omitempty"`
	QQMusicSearch                  *QQMusicSearch      `json:",omitempty"`
	DraftTitle                     *TitleChoice
	DraftITunesTitle               *ITunesTitleChoice
	DraftITunesArtist              *ITunesArtistChoice
	DraftArtistResolution          *ArtistResolution
	DraftResolution                *TitleResolution
	DraftInstrumental              *InstrumentalDecision
	DraftDate                      *FirstDate  `json:",omitempty"`
	DraftGenre                     *FirstGenre `json:",omitempty"`
	DraftClassification            *ClassificationDraft
	DraftClassical                 *ClassicalMapping
	RelationshipPreview            *RelationshipPreview
	DraftRelationships             *RelationshipDraft
	DraftRelease                   *ReleaseReuse
	DraftEditionReuse              json.RawMessage `json:",omitempty"`
	AcoustID                       *Fingerprint
	ChosenLyrics                   *LyricChoice
	HistoricalAlbumArtists         []HistoricalAlbumArtistDecision `json:",omitempty"`
	HistoricalAlbumTitles          []HistoricalAlbumTitleDecision  `json:",omitempty"`
	ChineseAlbumHistory            []ChineseAlbumDecision          `json:",omitempty"`
	ChineseArtistHistory           []ChineseArtistDecision         `json:",omitempty"`
	RetiredImportedArtists         []FirstChineseArtist            `json:",omitempty"`
	ChineseTitleHistory            []ChineseTitleDecision          `json:",omitempty"`
	RetiredImportedTitles          []FirstChineseTitle             `json:",omitempty"`
	FirstChineseTitle              *FirstChineseTitle              `json:",omitempty"`
	FirstChinesePreview            *FirstChineseTitle              `json:",omitempty"`
	FirstChineseArtist             *FirstChineseArtist             `json:",omitempty"`
	FirstChineseArtistPreview      *FirstChineseArtist             `json:",omitempty"`
	FirstChineseAlbumArtist        *FirstChineseAlbumArtist        `json:",omitempty"`
	FirstChineseAlbumArtistPreview *FirstChineseAlbumArtist        `json:",omitempty"`
	FirstChineseAlbumTitle         *FirstChineseAlbumTitle         `json:",omitempty"`
	FirstChineseAlbumTitlePreview  *FirstChineseAlbumTitle         `json:",omitempty"`
	Message                        string
	Warning                        string
}

// LinkPrior permits cancellation of this pair only at its post-link revisions.
// Later saves permanently close this window, even if the state returns to review.
type LinkPrior struct {
	Target                   int64
	Revision, TargetRevision int
	Rename                   *LinkRename `json:",omitempty"`
	Review                   LinkReview
}

// LinkRename records the source versions witnessed by an automatic rename.
type LinkRename struct {
	Source, SourceHash, PreviousSource, PreviousHash string
}

// canCancelLink checks saved decisions, not files. A legacy link without its
// prior review cannot be restored by guessing from the imported tags.
func (j Job) canCancelLink(old Job) error {
	p := j.LinkPrior
	switch {
	case p == nil:
		return errors.New("this link has no saved prior review; cancellation is not available")
	case p.Target != old.ID || j.Replaces != old.ID || old.ReplacedBy != j.ID:
		return errors.New("the linked pair changed; cancellation is not available")
	case j.Revision != p.Revision || old.Revision != p.TargetRevision:
		return errors.New("a track changed after linking; cancellation cannot discard later decisions")
	case j.State != "review" || old.State != "replaced" || j.Pending != nil || old.Pending != nil:
		return errors.New("cancellation needs the unchanged review before approval, with no worker or publication journal")
	case j.FirstChineseGenre != nil:
		return errors.New("linked genre conversion evidence is ambiguous; cancellation is not available")
	}
	return nil
}

// cancelLinkCheck also checks both source versions, owned files and the
// release as it would be after restoration. Call with the store lock held.
func (s *Store) cancelLinkCheck(j, old Job, jobs []Job, bodies map[int64]reviewJobBody) error {
	if e := j.canCancelLink(old); e != nil {
		return e
	}
	for _, track := range []Job{j, old} {
		h, e := rootHash(s.input, track.Source)
		if e != nil {
			return fmt.Errorf("source %s: %w", track.Source, e)
		}
		if h != track.SourceHash {
			return fmt.Errorf("source %s changed; cancellation is not available", track.Source)
		}
		if e = checkOwned(s.output, track.Owned); e != nil {
			return e
		}
	}
	// Cancellation restores the old approval and removes the linked owner.
	old.Release, old.State = j.Release, "published"
	for i := range jobs {
		if jobs[i].ID == j.ID {
			jobs[i].State = "replaced"
		}
	}
	if old.Approved != nil {
		if e := s.checkReviewedDateGroupSnapshot(jobs, old, *old.Approved, bodies); e != nil {
			return fmt.Errorf("restored release conflicts: %w", e)
		}
	}
	if j.Release != nil {
		// The moved membership is unchanged at the recorded revision. Check
		// the earlier approval, not an inferred membership or the new source.
		var restored []Job
		for _, member := range members(jobs, old.Release.ID) {
			if member.ID != j.ID {
				restored = append(restored, member)
			}
		}
		if e := releaseConflict(append(restored, old)); e != nil {
			return fmt.Errorf("restored release conflicts: %w", e)
		}
	}
	return nil
}

// LinkCancellation returns the affected pair and any refusal for the consent
// page. It changes no state and checks again when consent is submitted.
func (s *Store) LinkCancellation(id int64) (j, old Job, blocked error, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err = s.get(id)
	if err != nil {
		return
	}
	if j.Replaces == 0 {
		blocked = errors.New("this track has no source link to cancel")
		return
	}
	old, err = s.get(j.Replaces)
	if err == nil {
		var jobs []Job
		jobs, err = s.list()
		if err == nil {
			blocked = s.cancelLinkCheck(j, old, jobs, nil)
			if blocked == nil {
				// Reload separate values because restoration adjusts nested previews.
				var restored, target Job
				restored, err = s.get(j.ID)
				if err == nil {
					target, err = s.get(old.ID)
				}
				if err == nil {
					restored, target, blocked = restoreLink(restored, target)
					if blocked == nil {
						var tx *sql.Tx
						tx, err = s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
						if err == nil {
							blocked = guardEditionSaves(tx, &restored, &target)
							err = tx.Rollback()
						}
					}
				}
			}
		}
	}
	return
}

// CancelLink restores a future link only before any intervening decision.
// Ownership, membership and the prior review are saved together, with their
// history events. No file is moved, written, removed or queued.
func (s *Store) CancelLink(id int64, rev int, target int64, targetRev int, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm restoration of the earlier track and the new track's prior unapproved review")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, jBody, e := s.getWithBody(id)
	if e != nil {
		return e
	}
	jHash := sha256.Sum256([]byte(jBody))
	jBody = ""
	old, oldBody, e := s.getWithBody(target)
	if e != nil {
		return e
	}
	oldHash := sha256.Sum256([]byte(oldBody))
	oldBody = ""
	release, folder := int64(0), filepath.Dir(old.Source)
	if j.Release != nil {
		release = j.Release.ID
	}
	jobs, bodies, e := s.listWithBodies(release, folder, j.ID, old.ID)
	if e != nil {
		return e
	}
	if bodies[j.ID].hash != jHash || bodies[old.ID].hash != oldHash {
		return errors.New("a track changed during review; reload and try again")
	}
	if j.Revision != rev || old.Revision != targetRev {
		return errors.New("a track changed; reload before cancelling the link")
	}
	if e = s.cancelLinkCheck(j, old, jobs, bodies); e != nil {
		return e
	}
	j, old, e = restoreLink(j, old)
	if e != nil {
		return e
	}
	return s.update(func(tx *sql.Tx) error { return checkJobBodies(tx, bodies, release, folder, j.ID, old.ID) }, &j, &old)
}

// restoreLink prepares the same pair for cancellation and its read-only preview.
func restoreLink(j, old Job) (Job, Job, error) {
	prior := j.LinkPrior.Review
	j.FieldPolicies, j.fieldPolicyEdit = prior.FieldPolicies, true
	old.Owned, old.PublishedStem, old.Release = j.Owned, j.PublishedStem, j.Release
	old.State, old.ReplacedBy = "published", 0
	old.Message = fmt.Sprintf("Source link to job %d cancelled before approval. Ownership, filename stem and original release membership restored; no file changed or work queued.", j.ID)
	j.Approved, j.ApprovalNote, j.FieldSources, j.Correction = nil, "", nil, nil
	j.AcceptedRecordingIdentity = nil
	j.AutomaticIdentity = nil
	j.AcceptedRecordingGenre = nil
	j.HistoricalRecordingGenres = prior.HistoricalRecordingGenres
	j.DraftRecordingGenre, j.DraftGenreResolution = prior.DraftRecordingGenre, prior.DraftGenreResolution
	j.AcceptedITunesEdition = nil
	j.HistoricalITunesEditions = prior.HistoricalITunesEditions
	j.AcceptedRecordingRelationships = nil
	j.AcceptedAlbumTitle = nil
	j.AcceptedReleaseDate = nil
	j.AcceptedAlbumArtist = nil
	j.AcceptedChineseAlbumArtist = nil
	j.AcceptedChineseAlbumTitle = nil
	j.TrackCorrections = nil
	if prior.DateCorrection != nil {
		j.TrackCorrections = map[string]TrackCorrection{"DATE": *prior.DateCorrection}
	}
	j.DateCorrectionHistory = prior.DateCorrectionHistory
	j.HistoricalAlbumArtists = prior.HistoricalAlbumArtists
	j.HistoricalAlbumTitles = prior.HistoricalAlbumTitles
	j.HistoricalReleaseDates = prior.HistoricalReleaseDates
	j.PublishedChineseGenreHistory = prior.PublishedChineseGenreHistory
	j.ChineseGenreHistory = prior.ChineseGenreHistory
	// Preserve the original revisions: restored conversion evidence is stale.
	j.FirstChineseGenre = prior.FirstChineseGenre
	j.genreConversionTransition = prior.FirstChineseGenre != nil
	j.ChineseAlbumHistory = prior.ChineseAlbumHistory
	j.ChineseTitleHistory = prior.ChineseTitleHistory
	j.RetiredImportedTitles = prior.RetiredImportedTitles
	j.ChineseArtistHistory = prior.ChineseArtistHistory
	j.RetiredImportedArtists = prior.RetiredImportedArtists
	j.FirstChineseTitle, j.FirstChinesePreview = prior.FirstChineseTitle, prior.FirstChinesePreview
	j.FirstChineseArtist, j.FirstChineseArtistPreview = prior.FirstChineseArtist, prior.FirstChineseArtistPreview
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview = prior.FirstChineseAlbumArtist, prior.FirstChineseAlbumArtistPreview
	j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview = prior.FirstChineseAlbumTitle, prior.FirstChineseAlbumTitlePreview
	j.Owned, j.PublishedStem, j.Release, j.Replaces = nil, "", nil, 0
	j.Lookup, j.Selected, j.Draft, j.Query = prior.Lookup, prior.Selected, prior.Draft, prior.Query
	j.SearchAttempt, j.SearchVariantPreview = prior.SearchAttempt, prior.SearchVariantPreview
	j.MusicBrainz, j.AcoustID, j.ChosenLyrics = prior.MusicBrainz, prior.AcoustID, prior.ChosenLyrics
	j.RecordingSearch, j.DraftCoverArt = prior.RecordingSearch, prior.DraftCoverArt
	j.LRCLIBSearch, j.LRCLIBLyrics = prior.LRCLIBSearch, prior.LRCLIBLyrics
	j.QQMusicSearch = prior.QQMusicSearch
	j.QQMusicApproval = nil
	j.Title, j.DraftTitle, j.Roles, j.Work = nil, prior.DraftTitle, nil, nil
	j.Instrumental, j.DraftInstrumental = nil, prior.DraftInstrumental
	j.DraftGenre = prior.DraftGenre
	j.DraftDate = prior.DraftDate
	j.Classification, j.DraftClassification = nil, prior.DraftClassification
	j.Classical, j.DraftClassical = nil, prior.DraftClassical
	j.RelationshipPreview, j.DraftRelationships = prior.RelationshipPreview, prior.DraftRelationships
	j.AcceptedRelease, j.DraftRelease = nil, prior.DraftRelease
	j.AcceptedEditionReuse, j.DraftEditionReuse, j.RetiredEditionReuse = nil, prior.DraftEditionReuse, nil
	// Only a preview current at linking can be current after exact restoration.
	if p := j.RelationshipPreview; p != nil && p.Revision == j.LinkPrior.Revision-1 {
		p.Revision = j.Revision + 1
	}
	if p := j.SearchVariantPreview; p != nil && p.Revision == j.LinkPrior.Revision-1 {
		p.Revision = j.Revision + 1
	}
	if p := j.FirstChinesePreview; p != nil && p.Imported == nil && p.Preview.Revision == j.LinkPrior.Revision-1 {
		p.Preview.Revision = j.Revision + 1
	}
	// Imported previews retain their exact original revision. The save guard
	// retires them as non-authoritative history in their reserved slot.
	if p := j.FirstChineseAlbumArtistPreview; p != nil && p.Imported == nil && p.Preview.Revision == j.LinkPrior.Revision-1 {
		p.Preview.Revision = j.Revision + 1
	}
	if p := j.FirstChineseAlbumTitlePreview; p != nil && p.Imported == nil && p.Preview.Revision == j.LinkPrior.Revision-1 {
		p.Preview.Revision = j.Revision + 1
	}
	if p := j.FirstChineseArtistPreview; p != nil && p.ImportedCredit == nil && p.Preview.Revision == j.LinkPrior.Revision-1 {
		p.Preview.Revision = j.Revision + 1
	}
	j.ITunesTitle, j.TitleResolution = nil, nil
	j.RefreshedTitleResolution = nil
	j.ITunesArtist, j.DraftITunesArtist = nil, prior.DraftITunesArtist
	j.ArtistResolution, j.DraftArtistResolution = nil, prior.DraftArtistResolution
	j.RefreshedArtist = nil
	j.DraftITunesTitle, j.DraftResolution = prior.DraftITunesTitle, prior.DraftResolution
	j.DraftNote, j.Message, j.Warning = prior.DraftNote, prior.Message, prior.Warning
	j.LinkPrior = nil
	j.decision = fmt.Sprintf("Source link to job %d cancelled before approval. Prior unapproved review restored; no file changed or work queued.", old.ID)
	if j.FirstChineseGenre != nil || len(j.HistoricalITunesEditions) != 0 || j.ITunesEditionDraft() != nil || len(j.HistoricalReleaseDates) != 0 || len(j.HistoricalAlbumTitles) != 0 || j.FirstChineseAlbumTitle != nil || j.FirstChineseAlbumTitlePreview != nil || len(j.HistoricalAlbumArtists) != 0 || j.SearchAttempt != nil || j.SearchVariantPreview != nil || (j.Lookup != nil && j.Lookup.Variant != nil) || j.FirstChinesePreview != nil || j.FirstChineseTitle != nil || j.FirstChineseArtistPreview != nil || j.FirstChineseArtist != nil || j.FirstChineseAlbumArtistPreview != nil || j.FirstChineseAlbumArtist != nil {
		if err := checkRecordingObservationSize(j); err != nil {
			return j, old, err
		}
	}
	if old.RefreshedArtist != nil {
		if err := checkPublishedArtistSize(old); err != nil {
			return j, old, err
		}
	}
	return j, old, nil
}
