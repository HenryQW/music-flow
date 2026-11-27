package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ChineseAlbumPreview records the exact approved value and the converter used.
type ChineseAlbumPreview struct {
	Release                                                       int64
	Field                                                         string
	Index                                                         int
	OriginalAlbum                                                 []string
	Members                                                       map[int64]int
	AlbumArtists                                                  []string
	Original, Converted, LanguageEvidence                         string
	ExecutableSHA256, ConfigSHA256, PhraseSHA256, CharacterSHA256 string
	LibrarySHA256, MarisaSHA256, PackageVersions, ReportedVersion string
	At                                                            time.Time
}

func (p ChineseAlbumPreview) Position() int { return p.Index + 1 }

// ChineseAlbumDecision is historical evidence, not authority for another identity.
type ChineseAlbumDecision struct {
	Snapshot, Member                         int64
	Preview                                  *ChineseAlbumPreview `json:"-"`
	Source, SourceHash                       string
	Revision                                 int
	PriorCorrection                          *Correction
	PriorFieldSource, OriginalCreditEvidence string
	AcceptedAt                               time.Time
}

// validateChineseAlbumSnapshot is shared by approval and history reads.
func validateChineseAlbumSnapshot(p *ChineseAlbumPreview) error {
	if p == nil || p.Release < 1 || len(p.Members) == 0 || len(p.AlbumArtists) == 0 || !text(p.Original) || !text(p.Converted) || p.Original != strings.TrimSpace(p.Original) || p.Converted != strings.TrimSpace(p.Converted) || p.Original == p.Converted || (!utf8.ValidString(p.LanguageEvidence) || strings.TrimSpace(p.LanguageEvidence) == "" || len(p.LanguageEvidence) > 2000) || p.At.IsZero() || strings.TrimSpace(p.PackageVersions) == "" || strings.TrimSpace(p.ReportedVersion) == "" {
		return errors.New("has missing or invalid evidence")
	}
	switch p.Field {
	case "ALBUM":
		if p.Index != 0 || len(p.OriginalAlbum) != 1 || p.Original != p.OriginalAlbum[0] {
			return errors.New("has an invalid album selection")
		}
	case "ALBUMARTIST":
		if p.Index < 0 || p.Index >= len(p.AlbumArtists) || p.Original != p.AlbumArtists[p.Index] {
			return errors.New("has an invalid album artist selection")
		}
	default:
		return errors.New("has an invalid conversion field")
	}
	if err := checkCorrection(map[string][]string{"ALBUM": p.OriginalAlbum, "ALBUMARTIST": p.AlbumArtists}); err != nil {
		return errors.New("has invalid original release values")
	}
	for _, hash := range []string{p.ExecutableSHA256, p.ConfigSHA256, p.PhraseSHA256, p.CharacterSHA256, p.LibrarySHA256, p.MarisaSHA256} {
		if len(hash) != 64 {
			return errors.New("has an invalid converter identity")
		}
		if _, err := hex.DecodeString(hash); err != nil {
			return errors.New("has an invalid converter identity")
		}
	}
	for id, revision := range p.Members {
		if id < 1 || revision < 1 {
			return errors.New("has invalid members")
		}
	}
	return nil
}

func validateChineseAlbumDecision(p *ChineseAlbumPreview, d ChineseAlbumDecision) error {
	if strings.TrimSpace(d.Source) == "" || strings.TrimSpace(d.SourceHash) == "" || d.Member < 1 || d.Revision < 1 || strings.TrimSpace(d.OriginalCreditEvidence) == "" || d.AcceptedAt.IsZero() {
		return errors.New("has missing or invalid evidence")
	}
	if p.Members[d.Member] != d.Revision {
		return errors.New("does not match the recorded member")
	}
	return nil
}

// albumArtistFormSnapshot binds displayed ordered release values and every member revision.
func albumArtistFormSnapshot(tracks []Job) string {
	current := shared(tracks)
	seen := make(map[int64]int, len(tracks))
	for _, j := range tracks {
		seen[j.ID] = j.Revision
	}
	body, _ := json.Marshal(struct {
		Album, AlbumArtists []string
		Members             map[int64]int
	}{current["ALBUM"], current["ALBUMARTIST"], seen})
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

// Any alternate spelling would keep an old credit after changing ALBUMARTIST.
func rejectAlbumArtistAliases(tracks []Job) error {
	for _, j := range tracks {
		if j.Approved == nil {
			continue
		}
		for key := range j.Approved.Tags {
			if key != "ALBUMARTIST" && normalized(key) == "ALBUMARTIST" {
				return fmt.Errorf("%s: ambiguous album artist tag %q requires review", j.Source, key)
			}
		}
	}
	return nil
}

func validateCurrentChineseAlbumConverter(p *ChineseAlbumPreview) error {
	if p.ConfigSHA256 != chineseConfigSHA256 || p.PhraseSHA256 != chinesePhraseSHA256 || p.CharacterSHA256 != chineseCharacterSHA256 || p.PackageVersions != chinesePackageVersions || p.ReportedVersion != chineseReportedVersion {
		return errors.New("has an unsupported converter identity")
	}
	return nil
}

// PreviewChineseAlbumConversion reserves the shared release preview before any
// native work. A later request always supersedes this reservation.
func (s *Store) PreviewChineseAlbumConversion(ctx context.Context, release int64, evidence string, chinese bool) error {
	return s.previewChineseReleaseConversion(ctx, release, "ALBUM", 0, "", evidence, chinese)
}

func (s *Store) PreviewChineseAlbumArtistConversion(ctx context.Context, release int64, index int, displayed, evidence string, chinese bool) error {
	return s.previewChineseReleaseConversion(ctx, release, "ALBUMARTIST", index, displayed, evidence, chinese)
}

func (s *Store) previewChineseReleaseConversion(ctx context.Context, release int64, field string, index int, displayed, evidence string, chinese bool) (result error) {
	s.mu.Lock()
	// Retire first in its own durable write. A failed reservation must not
	// restore an earlier actionable preview.
	if _, err := s.db.Exec("DELETE FROM release_previews WHERE release=?", release); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("cannot retire earlier preview; it may remain active: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	defer tx.Rollback()
	tracks, bodies, lifetimes, err := previewMembers(tx, release)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	current := shared(tracks)
	if field == "ALBUMARTIST" {
		if displayed == "" || displayed != albumArtistFormSnapshot(tracks) {
			s.mu.Unlock()
			return errors.New("release values or members changed; reload and review the album artist form")
		}
		if err := rejectAlbumArtistAliases(tracks); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	if len(current["ALBUM"]) == 0 || (field == "ALBUM" && len(current["ALBUM"]) != 1) {
		s.mu.Unlock()
		return errors.New("conversion requires approved album values; album conversion requires exactly one")
	}
	p := CorrectionPreview{Tags: maps.Clone(current), Seen: map[int64]int{}, Lifetimes: lifetimes, At: time.Now().UTC(), Pending: true}
	for _, j := range tracks {
		p.Seen[j.ID] = j.Revision
	}
	body, err := json.Marshal(p)
	if err == nil && len(body) > MaxInitialRecordBytes {
		err = errors.New("release preview exceeds its size limit")
	}
	var number int64
	if err == nil {
		var row sql.Result
		row, err = tx.Exec("INSERT INTO release_previews(release, body) VALUES(?, ?)", release, string(body))
		if err == nil {
			number, err = row.LastInsertId()

		}
	}
	reservationBody := string(body)
	if err == nil {
		err = tx.Commit()
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		// Completed previews survive; never remove a newer reservation.
		latest, e := latestPreview(s.db, release)
		if e == nil && latest != nil && latest.Number == number && latest.Pending {
			_, e = s.db.Exec("DELETE FROM release_previews WHERE release=? AND id=?", release, number)
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", e))
		}
	}()
	evidence = strings.TrimSpace(evidence)
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return fmt.Errorf("identify the exact selected %s value as Chinese and provide written language evidence", field)
	}
	if index < 0 || index >= len(current[field]) {
		return fmt.Errorf("select an existing %s value", field)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return errors.New("metadata work is busy; try conversion again")
	}
	original := current[field][index]
	before, packages, version, err := conversionIdentity(ctx)
	if err != nil {
		return err
	}
	converted, err := convertChineseTitle(ctx, original)
	if err != nil {
		return err
	}
	after, packagesAfter, versionAfter, err := conversionIdentity(ctx)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return errors.New("converter components changed during conversion; preview again")
	}
	if original == converted {
		return errors.New("conversion did not change the selected value; no correction is needed")
	}
	p.Tags[field] = slices.Clone(current[field])
	p.Tags[field][index] = converted
	if err = checkCorrection(p.Tags); err != nil {
		return fmt.Errorf("converted release values are invalid: %w", err)
	}
	p.Pending = false
	p.Conversion = &ChineseAlbumPreview{Release: release, Field: field, Index: index, OriginalAlbum: slices.Clone(current["ALBUM"]), Members: maps.Clone(p.Seen), AlbumArtists: slices.Clone(current["ALBUMARTIST"]), Original: original, Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}
	body, err = json.Marshal(p)
	if err != nil {
		return err
	}
	if len(body) > MaxInitialRecordBytes {
		return errors.New("release preview exceeds its size limit")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	latest, err := latestPreview(s.db, release)
	if err != nil {
		return err
	}
	if latest == nil || latest.Number != number || !latest.Pending {
		return errors.New("conversion request was superseded; preview again")
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	tracks = members(jobs, release)
	if len(tracks) != len(p.Seen) || !slices.Equal(shared(tracks)["ALBUM"], current["ALBUM"]) || !slices.Equal(shared(tracks)["ALBUMARTIST"], current["ALBUMARTIST"]) {
		return errors.New("release changed during conversion; preview again")
	}
	for _, j := range tracks {
		if rev, ok := p.Seen[j.ID]; !ok || rev != j.Revision {
			return errors.New("release changed during conversion; preview again")
		}
		if j.Approved != nil && (!slices.Equal(j.Approved.Tags["ALBUM"], current["ALBUM"]) || !slices.Equal(j.Approved.Tags["ALBUMARTIST"], current["ALBUMARTIST"])) {
			return errors.New("approved release values differ; conversion refused")
		}
	}
	for _, r := range s.correctionRowsContext(ctx, tracks, p.Tags, true) {
		if err = ctx.Err(); err != nil {
			return err
		}
		if r.Problem != "" {
			return fmt.Errorf("%s: %s", r.Job.Source, r.Problem)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	finish, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer finish.Rollback()
	if err = checkCorrectionSnapshot(finish, bodies, release, number, reservationBody); err != nil {
		return err
	}
	if _, err = finish.Exec("UPDATE release_previews SET body=? WHERE release=? AND id=?", string(body), release, number); err != nil {
		return err
	}
	return finish.Commit()
}

// ApplyChineseAlbumConversion requires original-credit evidence and explicit
// consent for every approved member. The correction transaction rechecks all.
func (s *Store) ApplyChineseAlbumConversion(release, number int64, originalCredit string, creditConsent, consent bool) error {
	return s.applyChineseReleaseConversion(release, number, "ALBUM", originalCredit, creditConsent, consent)
}

func (s *Store) ApplyChineseAlbumArtistConversion(release, number int64, originalCredit string, creditConsent, consent bool) error {
	return s.applyChineseReleaseConversion(release, number, "ALBUMARTIST", originalCredit, creditConsent, consent)
}

func (s *Store) applyChineseReleaseConversion(release, number int64, field, originalCredit string, creditConsent, consent bool) error {
	if !creditConsent {
		return errors.New("confirm that original credits support the conversion")
	}
	if !consent {
		return fmt.Errorf("confirm the release-wide %s conversion", field)
	}
	if !utf8.ValidString(originalCredit) {
		return errors.New("original-credit evidence must be valid text")
	}
	return s.applyCorrection(release, number, nil, originalCredit, field)
}

// interruptAlbumPreviews marks only abandoned reservations after the store lock
// excludes another process. Completed previews and unrelated records stay intact.
func (s *Store) interruptAlbumPreviews() error {
	const batchSize = 32
	var last int64
	for {
		count, err := s.interruptAlbumPreviewBatch(&last, batchSize)
		if err != nil || count < batchSize {
			return err
		}
	}
}

func (s *Store) interruptAlbumPreviewBatch(last *int64, limit int) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Scan recovery can write through a separate connection during startup.
	if _, err = tx.Exec("UPDATE release_previews SET body=body WHERE 0"); err != nil {
		return 0, err
	}
	rows, err := tx.Query("SELECT id, body FROM release_previews WHERE id > ? ORDER BY id LIMIT ?", *last, limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	// Keep only keys while the cursor is open; a batch can hold many large bodies.
	var pending []int64
	count := 0
	for rows.Next() {
		var body string
		if err = rows.Scan(last, &body); err != nil {
			return 0, err
		}
		count++
		var p CorrectionPreview
		if json.Unmarshal([]byte(body), &p) == nil && p.Pending {
			pending = append(pending, *last)
		}
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	// Finish the read before changing rows in the same table. The writer lock
	// keeps each body unchanged, and one commit keeps the batch atomic.
	for _, id := range pending {
		var body string
		if err = tx.QueryRow("SELECT body FROM release_previews WHERE id=?", id).Scan(&body); err != nil {
			return 0, err
		}
		// Retain all unknown fields in the stored record.
		var fields map[string]json.RawMessage
		if err = json.Unmarshal([]byte(body), &fields); err != nil {
			return 0, err
		}
		fields["Pending"] = json.RawMessage(`false`)
		fields["Interrupted"] = json.RawMessage(`true`)
		updated, err := json.Marshal(fields)
		if err != nil {
			return 0, err
		}
		if _, err = tx.Exec("UPDATE release_previews SET body=? WHERE id=?", string(updated), id); err != nil {
			return 0, err
		}
	}
	return count, tx.Commit()
}
