package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// SelectedCoverArt binds a single image and the user's evidence to one source.
// The bytes live separately so normal job snapshots stay bounded.
type SelectedCoverArt struct {
	Source, SourceHash, Release, ImageID, Binding string
	EditionEvidence, RightsBasis                  string
	EmbedBasis, EmbedSHA256                       string
	RetentionAuthorized                           bool
	Status, Failure, SHA256, Format               string
	Bytes, Width, Height                          int
	BlobID, OwnerID                               int64
	RequestedAt                                   time.Time
}

func coverArtEvidence(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 1024 && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' }) < 0
}

func coverArtSelection(j Job, binding, imageID string) error {
	if !j.CanLookup() {
		return errors.New("review changed; reload before requesting artwork")
	}
	p := j.RecordingObservation()
	if p == nil || p.Inspection.Preview == nil || binding == "" || binding != p.CoverArtToken() || p.CoverArt == nil || p.CoverArt.Status != "observed" || p.CoverArt.Preview == nil {
		return errors.New("the inspected release or artwork listing changed; request the listing again")
	}
	v := p.CoverArt.Preview
	prior := *p
	attempt := *p.CoverArt
	attempt.Number--
	prior.CoverArt = &attempt
	if p.Inspection.Status != "observed" || p.Inspection.Number != p.Inspection.Preview.Number || p.CoverArt.Number < 1 || v.InspectionToken != prior.CoverArtToken() || p.CoverArt.InspectionToken != v.InspectionToken || p.CoverArt.Release != v.Release || v.Release != p.Inspection.Preview.Layout.Release || v.InspectionNumber != p.Inspection.Preview.Number || !v.InspectionAt.Equal(p.Inspection.Preview.At) {
		return errors.New("the artwork listing belongs to an earlier release inspection")
	}
	for _, image := range v.Images {
		if image.ID == imageID {
			return nil
		}
	}
	return errors.New("the selected image is absent from the current listing")
}

// RequestSelectedCoverArt records the user's edition and rights evidence before
// dispatch. A successful image and its job reference commit in one transaction.
func (s *Store) RequestSelectedCoverArt(ctx context.Context, id int64, rev int, binding, imageID, editionEvidence, rightsBasis string) error {
	if !coverArtEvidence(editionEvidence) || !coverArtEvidence(rightsBasis) {
		return errors.New("write the exact edition evidence and this image's rights basis before requesting")
	}
	s.mu.Lock()
	j, raw, err := s.getWithBody(id)
	if err == nil && j.Revision != rev {
		err = errors.New("review changed; reload before requesting artwork")
	}
	if err == nil {
		err = coverArtSelection(j, binding, imageID)
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		j.DraftCoverArt = &SelectedCoverArt{Source: j.Source, SourceHash: j.SourceHash, Release: j.RecordingObservation().Inspection.Preview.Layout.Release, ImageID: imageID, Binding: binding, EditionEvidence: editionEvidence, RightsBasis: rightsBasis, RetentionAuthorized: true, Status: "incomplete", RequestedAt: time.Now().UTC(), OwnerID: j.ID}
		j.decision = "Selected Cover Art Archive image request started with edition and rights evidence; artwork is not approved."
		err = s.saveIfBody(&j, raw)
	}
	if err == nil {
		var pending Job
		pending, raw, err = s.getWithBody(id)
		if err == nil && (pending.Revision != j.Revision || pending.Source != j.Source || pending.SourceHash != j.SourceHash || pending.DraftCoverArt == nil || *pending.DraftCoverArt != *j.DraftCoverArt) {
			err = errors.New("the image retention permission changed; request the image again")
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	checkLocked := func() (Job, error) {
		current, body, e := s.getWithBody(id)
		if e != nil {
			return current, e
		}
		if body != raw {
			return current, errors.New("saved review changed; artwork result discarded")
		}
		if e = coverArtSelection(current, binding, imageID); e != nil {
			return current, e
		}
		return current, s.checkTitleSource(current)
	}
	check := func() error { s.mu.Lock(); defer s.mu.Unlock(); _, e := checkLocked(); return e }
	guard := func() (func(), error) {
		s.mu.Lock()
		if _, e := checkLocked(); e != nil {
			s.mu.Unlock()
			return nil, e
		}
		return s.mu.Unlock, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, requestErr := s.metadataJob(ctx)
	var image coverArtImage
	if requestErr == nil {
		defer done()
		if requestErr = check(); requestErr == nil {
			requestCtx := context.WithValue(ctx, providerRequestCheckKey{}, check)
			requestCtx = context.WithValue(requestCtx, coverArtDispatchGuardKey{}, guard)
			image, requestErr = s.coverArt.image(requestCtx, j.DraftCoverArt.Release, imageID)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := checkLocked()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		requestErr = ctx.Err()
	}
	if requestErr != nil {
		current.DraftCoverArt.Status = "failed"
		current.DraftCoverArt.Failure = "Image request failed. " + requestErr.Error()
		if len(current.DraftCoverArt.Failure) > 1000 || !text(current.DraftCoverArt.Failure) {
			current.DraftCoverArt.Failure = "Image request failed."
		}
		current.decision = "Selected Cover Art Archive image request failed; artwork is not approved."
		if err = s.saveIfBody(&current, raw); err != nil {
			return errors.Join(requestErr, err)
		}
		return requestErr
	}
	d := current.DraftCoverArt
	d.Status, d.SHA256, d.Format = "staged", image.SHA256, image.Format
	d.Bytes, d.Width, d.Height = len(image.Data), image.Width, image.Height
	current.decision = "Selected Cover Art Archive image staged; ordinary approval remains required."
	return s.update(func(tx *sql.Tx) error {
		if _, e := tx.Exec("DELETE FROM job_changes WHERE 0"); e != nil {
			return e
		}
		var same bool
		e := tx.QueryRow("SELECT body=? FROM jobs WHERE id=?", raw, id).Scan(&same)
		if errors.Is(e, sql.ErrNoRows) || e == nil && !same {
			return errors.New("saved review changed; artwork result discarded")
		}
		if e != nil {
			return e
		}
		result, e := tx.Exec("INSERT INTO selected_cover_art(job, body) VALUES(?, ?)", id, image.Data)
		if e != nil {
			return e
		}
		d.BlobID, e = result.LastInsertId()
		return e
	}, &current)
}

func (s *Store) selectedCoverBytes(d *SelectedCoverArt) ([]byte, error) {
	if d == nil || d.Status != "staged" || d.BlobID < 1 || d.OwnerID < 1 || d.Bytes < 1 || d.Bytes > maxArchiveArtworkBytes || !coverArtEvidence(d.EditionEvidence) || !coverArtEvidence(d.RightsBasis) || !d.RetentionAuthorized || !mbid.MatchString(d.Release) {
		return nil, errors.New("saved archive artwork evidence is incomplete")
	}
	var data []byte
	if err := s.db.QueryRow("SELECT body FROM selected_cover_art WHERE id=? AND job=? AND octet_length(body)=?", d.BlobID, d.OwnerID, d.Bytes).Scan(&data); err != nil {
		return nil, fmt.Errorf("saved archive artwork is unavailable: %w", err)
	}
	if artworkHash(data) != d.SHA256 {
		return nil, errors.New("saved archive artwork changed")
	}
	return data, nil
}

func (s *Store) AuthorizeSelectedCoverArt(id int64, rev int, digest, basis string) error {
	if !coverArtEvidence(basis) {
		return errors.New("write the embedding rights basis")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, raw, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	d := j.DraftCoverArt
	if j.Revision != rev || !j.CanLookup() || d == nil || digest == "" || digest != d.SHA256 {
		return errors.New("artwork changed; review its digest again")
	}
	if err = coverArtSelection(j, d.Binding, d.ImageID); err != nil {
		return err
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if _, err = s.selectedCoverBytes(d); err != nil {
		return err
	}
	d.EmbedBasis, d.EmbedSHA256 = basis, digest
	j.decision = "Embedding rights saved for the selected artwork digest; ordinary approval remains required."
	return s.saveIfBody(&j, raw)
}

func coverArtEmbeddingAllowed(d *SelectedCoverArt) bool {
	return d != nil && d.RetentionAuthorized && coverArtEvidence(d.RightsBasis) && coverArtEvidence(d.EmbedBasis) && d.SHA256 != "" && d.EmbedSHA256 == d.SHA256
}

func checkArtworkEdition(d *SelectedCoverArt, m Metadata, identity *AcceptedRecordingIdentity) error {
	if d == nil {
		return nil
	}
	if identity != nil && !strings.EqualFold(identity.Binding.Release, d.Release) {
		return errors.New("accepted recording edition conflicts with artwork edition")
	}
	for _, release := range m.VerifiedIDs("MusicBrainz release") {
		if !strings.EqualFold(release, d.Release) {
			return errors.New("approved release identifier conflicts with artwork edition")
		}
	}
	return nil
}

func (s *Store) applySelectedCoverArt(j Job, m *Metadata) error {
	d := j.DraftCoverArt
	if d.Source != j.Source || d.SourceHash != j.SourceHash || d.OwnerID != j.ID {
		return errors.New("selected artwork belongs to another source version; discard it")
	}
	if err := coverArtSelection(j, d.Binding, d.ImageID); err != nil {
		return err
	}
	if j.RecordingObservation().Inspection.Preview.Layout.Release != d.Release {
		return errors.New("selected artwork belongs to another edition")
	}
	if _, err := s.selectedCoverBytes(d); err != nil {
		return err
	}
	if !coverArtEmbeddingAllowed(d) {
		return errors.New("authorize embedding for the exact artwork digest")
	}
	if err := checkArtworkEdition(d, *m, j.AcceptedRecordingIdentity); err != nil {
		return err
	}
	copy := *d
	m.CoverArt, m.ArtworkSHA256, m.ArtworkBytes = &copy, d.SHA256, d.Bytes
	return nil
}

func (s *Store) DiscardSelectedCoverArt(id int64, rev int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, raw, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanLookup() || j.DraftCoverArt == nil {
		return errors.New("review changed; reload before discarding the artwork selection")
	}
	j.DraftCoverArt = nil
	j.decision = "Selected artwork discarded; imported artwork remains available."
	return s.saveIfBody(&j, raw)
}

func (s *Store) SelectedCoverArtBytes(id int64) ([]byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return nil, "", err
	}
	d := j.DraftCoverArt
	if d == nil || d.OwnerID != j.ID || d.Source != j.Source || d.SourceHash != j.SourceHash {
		return nil, "", errors.New("no staged artwork for this source")
	}
	if err = coverArtSelection(j, d.Binding, d.ImageID); err != nil {
		return nil, "", err
	}
	format, ok := coverArtImageFormats[d.Format]
	if !ok {
		return nil, "", errors.New("unsupported saved artwork format")
	}
	data, err := s.selectedCoverBytes(d)
	return data, format[0], err
}
