package flow

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ImportedGenreReview records an independent review of the complete source value.
type ImportedGenreReview struct {
	Source, SourceHash string
	Values             []string
	Note               string
	At                 time.Time
	Seal               string
}

func (d ImportedGenreReview) reference() string {
	d.Seal = ""
	return recordingRelationshipHash(d)
}

func (d *ImportedGenreReview) UnmarshalJSON(raw []byte) error {
	type plain ImportedGenreReview
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ImportedGenreReview{}), 0) != nil || readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Values", "Note", "At", "Seal"}, "", (*plain)(d)) != nil || d.check() != nil {
		return &recordingGenreEvidenceError{}
	}
	return nil
}

func (d ImportedGenreReview) check() error {
	if d.Source == "" || d.SourceHash == "" || len(d.Values) != 1 || validateFirstGenre(d.Values[0], d.Note) != nil || d.Note != strings.TrimSpace(d.Note) || d.At.IsZero() || d.Seal == "" || d.Seal != d.reference() {
		return errors.New("invalid imported genre review")
	}
	return nil
}

func (d ImportedGenreReview) matches(j Job) bool {
	return d.check() == nil && d.Source == j.Source && d.SourceHash == j.SourceHash && slices.Equal(d.Values, j.Proposed.Tags["GENRE"])
}

// Keep independent review evidence when conversion authority is discarded.
func (j *Job) retireFirstChineseGenreReview(b *FirstChineseGenreBridge) error {
	if b == nil || b.ImportedReview == nil && b.ManualReview == nil {
		return nil
	}
	if len(j.ChineseGenreHistory) >= maxChineseTitleHistory {
		return errors.New("genre review history is full; evidence was retained")
	}
	copy := *b
	copy.ReviewOnly = true
	j.ChineseGenreHistory = append(slices.Clone(j.ChineseGenreHistory), copy)
	return nil
}
