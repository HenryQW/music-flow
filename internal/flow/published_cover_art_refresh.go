package flow

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"time"
)

// PublishedCoverArtRefresh is a source-bound preview, not permission to publish.
type PublishedCoverArtRefresh struct {
	Number, Revision        int
	Old, New                *SelectedCoverArt
	Failure, RetentionBasis string
}

func (j Job) CanRefreshPublishedCoverArt() error {
	if err := j.canRefreshPublished(); err != nil {
		return err
	}
	d := j.Approved.CoverArt
	if d == nil || d.Source != j.Source || d.SourceHash != j.SourceHash || d.OwnerID != j.ID || d.Status != "staged" || d.SHA256 != j.Approved.ArtworkSHA256 || d.Bytes != j.Approved.ArtworkBytes || !coverArtEvidence(d.EditionEvidence) || !coverArtEvidence(d.RightsBasis) || !d.RetentionAuthorized || !mbid.MatchString(d.Release) {
		return errors.New("the approved artwork lacks current source, edition or rights evidence")
	}
	if j.FieldPolicies["ARTWORK"].Locked || strings.EqualFold(j.FieldSources["ARTWORK"], "manual") {
		return errors.New("manual or locked artwork cannot be refreshed")
	}
	return checkArtworkEdition(d, *j.Approved, j.AcceptedRecordingIdentity)
}

func (j Job) PublishedCoverArtRefreshable() bool { return j.CanRefreshPublishedCoverArt() == nil }

func (s *Store) checkPublishedCoverArt(j *Job, rev int) error {
	if j.Revision != rev {
		return errors.New("track changed; reload before refreshing artwork")
	}
	if err := j.CanRefreshPublishedCoverArt(); err != nil {
		return err
	}
	if _, err := s.selectedCoverBytes(j.Approved.CoverArt); err != nil {
		return err
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	hash, err := rootHash(s.input, j.Source)
	if err != nil {
		return err
	}
	if hash != j.SourceHash {
		return errors.New("source changed; scan and review it before continuing")
	}
	return nil
}

// PreviewPublishedCoverArt requests only the already approved release and image.
func (s *Store) PreviewPublishedCoverArt(ctx context.Context, id int64, rev int, retentionBasis string) error {
	if !coverArtEvidence(retentionBasis) {
		return errors.New("write the retention rights basis before requesting artwork")
	}
	s.mu.Lock()
	j, raw, err := s.getWithBody(id)
	if err == nil {
		err = s.checkPublishedCoverArt(&j, rev)
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	n := 1
	if j.CoverArtRefresh != nil {
		n = j.CoverArtRefresh.Number + 1
	}
	old := *j.Approved.CoverArt
	j.CoverArtRefresh = &PublishedCoverArtRefresh{Number: n, Revision: j.Revision + 1, Old: &old, RetentionBasis: retentionBasis, Failure: "Artwork request incomplete; preview again."}
	j.decision = "Published artwork refresh requested; approval and output unchanged."
	if err = s.saveIfBody(&j, raw); err == nil {
		var pending Job
		pending, raw, err = s.getWithBody(id)
		if err == nil && (pending.Revision != j.Revision || pending.Source != j.Source || pending.SourceHash != j.SourceHash || !reflect.DeepEqual(pending.CoverArtRefresh, j.CoverArtRefresh) || !reflect.DeepEqual(pending.Approved, j.Approved)) {
			err = errors.New("the artwork refresh permission changed; request a new preview")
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
			return current, errors.New("track changed during artwork refresh; result discarded")
		}
		return current, s.checkPublishedCoverArt(&current, j.Revision)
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
			image, requestErr = s.coverArt.image(requestCtx, old.Release, old.ImageID)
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
		current.CoverArtRefresh.Failure = "Artwork request failed. " + requestErr.Error()
		if len(current.CoverArtRefresh.Failure) > 1000 || !text(current.CoverArtRefresh.Failure) {
			current.CoverArtRefresh.Failure = "Artwork request failed."
		}
		current.CoverArtRefresh.Revision = current.Revision + 1
		current.decision = "Published artwork refresh failed; approval and output unchanged."
		if err = s.saveIfBody(&current, raw); err != nil {
			return errors.Join(requestErr, err)
		}
		return requestErr
	}
	fresh := old
	fresh.RightsBasis, fresh.EmbedBasis, fresh.EmbedSHA256 = retentionBasis, "", ""
	fresh.SHA256, fresh.Format = image.SHA256, image.Format
	fresh.Bytes, fresh.Width, fresh.Height = len(image.Data), image.Width, image.Height
	fresh.RequestedAt = time.Now().UTC()
	current.CoverArtRefresh.New = &fresh
	current.CoverArtRefresh.Failure = ""
	current.CoverArtRefresh.Revision = current.Revision + 1
	current.decision = "Published artwork refresh preview saved; approval and output unchanged."
	if image.SHA256 == old.SHA256 {
		fresh.BlobID = old.BlobID
		return s.saveIfBody(&current, raw)
	}
	return s.update(func(tx *sql.Tx) error {
		if _, e := tx.Exec("DELETE FROM job_changes WHERE 0"); e != nil {
			return e
		}
		var same bool
		if e := tx.QueryRow("SELECT body=? FROM jobs WHERE id=?", raw, id).Scan(&same); e != nil || !same {
			return errors.New("track changed during artwork refresh; result discarded")
		}
		result, e := tx.Exec("INSERT INTO selected_cover_art(job, body) VALUES(?, ?)", id, image.Data)
		if e != nil {
			return e
		}
		fresh.BlobID, e = result.LastInsertId()
		return e
	}, &current)
}

func validPublishedCoverArtPreview(j Job) bool {
	p := j.CoverArtRefresh
	if p == nil || p.Revision != j.Revision || p.Failure != "" || p.Old == nil || p.New == nil || j.Approved == nil || !reflect.DeepEqual(p.Old, j.Approved.CoverArt) {
		return false
	}
	old, next := *p.Old, *p.New
	if !coverArtEvidence(p.RetentionBasis) || next.RightsBasis != p.RetentionBasis || next.EmbedBasis != "" || next.EmbedSHA256 != "" {
		return false
	}
	old.RightsBasis, old.EmbedBasis, old.EmbedSHA256 = next.RightsBasis, next.EmbedBasis, next.EmbedSHA256
	old.SHA256, old.Format, old.Bytes, old.Width, old.Height, old.BlobID, old.RequestedAt = next.SHA256, next.Format, next.Bytes, next.Width, next.Height, next.BlobID, next.RequestedAt
	return reflect.DeepEqual(old, next)
}

func (s *Store) ApplyPublishedCoverArt(id int64, rev, number int, digest, embedBasis string) error {
	if !coverArtEvidence(embedBasis) {
		return errors.New("write the embedding rights basis")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, raw, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if err = s.checkPublishedCoverArt(&j, rev); err != nil {
		return err
	}
	p := j.CoverArtRefresh
	if !validPublishedCoverArtPreview(j) || p.Number != number {
		return errors.New("artwork preview changed; preview again")
	}
	next := *p.New
	if digest == "" || digest != next.SHA256 {
		return errors.New("artwork digest changed; review it again")
	}
	next.EmbedBasis, next.EmbedSHA256 = embedBasis, digest
	if _, err = s.selectedCoverBytes(&next); err != nil {
		return err
	}
	m := *j.Approved
	m.CoverArt, m.ArtworkSHA256, m.ArtworkBytes = &next, next.SHA256, next.Bytes
	j.Approved, j.CoverArtRefresh = &m, nil
	j.decision = "Published artwork refresh approved; rebuild separately to update output."
	return s.saveIfBody(&j, raw)
}

func (s *Store) PublishedCoverArtBytes(id int64, which string) ([]byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return nil, "", err
	}
	p := j.CoverArtRefresh
	if !validPublishedCoverArtPreview(j) {
		return nil, "", errors.New("no current artwork preview")
	}
	if err = s.checkPublishedCoverArt(&j, j.Revision); err != nil {
		return nil, "", err
	}
	var d *SelectedCoverArt
	switch which {
	case "old":
		d = p.Old
	case "new":
		d = p.New
	default:
		return nil, "", errors.New("invalid artwork image")
	}
	format, ok := coverArtImageFormats[d.Format]
	if !ok {
		return nil, "", errors.New("unsupported artwork format")
	}
	data, err := s.selectedCoverBytes(d)
	return data, format[0], err
}
