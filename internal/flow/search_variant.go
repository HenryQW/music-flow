package flow

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
)

// SearchVariantField identifies one exact field as Chinese and requests its conversion.
// Evidence is an explicit explanation for that field, not a language inference.
type SearchVariantField struct {
	Chinese  bool
	Evidence string
}

// SearchVariantRequest selects TITLE and/or the search's ARTIST or ALBUM field.
type SearchVariantRequest struct {
	Store, By, Direction string
	Fields               map[string]SearchVariantField
}

// SearchVariantTerm retains the exact original and the text used for search.
type SearchVariantTerm struct {
	Original, Search string
}

// SearchVariantPreview is review-only evidence. Draft is the exact submitted form.
type SearchVariantPreview struct {
	Revision                                 int
	Source, SourceHash, Store, By, Direction string
	Draft                                    map[string]string
	Fields                                   map[string]ChineseTitlePreview
	Title, Other                             SearchVariantTerm
	At                                       time.Time
}

// DirectionLabel describes the direction retained with the search evidence.
func (p SearchVariantPreview) DirectionLabel() string {
	config, ok := searchConversion(p.Direction)
	if !ok {
		return "Direction not recorded"
	}
	return config.label
}

// TextSearchAttempt describes a saved text-search record separate from retained results.
type TextSearchAttempt struct {
	Store, By, Status string
	Number            int
	Title, Other      string
	Failure           string `json:",omitempty"`
	VariantRelated    bool   `json:",omitempty"`
	Separate          bool   `json:",omitempty"`
	Fresh             bool
	Variant           *SearchVariantPreview `json:",omitempty"`
	At                time.Time
	Attempts          []LookupAttempt `json:",omitempty"`
}

// PreviewSearchVariant saves a single-use conversion preview without querying a provider.
// The draft is not saved as a correction; LookupSearchVariant requires it unchanged.
func (s *Store) PreviewSearchVariant(ctx context.Context, id int64, rev int, draft map[string]string, req SearchVariantRequest) (result error) {
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.SearchVariantRequest == nil || j.SearchVariantRequest.InputRevision != rev || j.SearchVariantRequest.Revision != j.Revision) {
		err = errors.New("review changed; reload before previewing search terms")
	}
	if err == nil && !j.CanLookup() {
		err = errors.New("search preview requires a review awaiting lookup")
	}
	if err == nil && j.InitialReview != nil {
		err = errors.New("a saved complete review exists; finish or change it before previewing search terms; no choices were changed")
	}
	if err == nil {
		j.SearchVariantPreview = nil
		j.SearchVariantRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
		err = checkRecordingObservationSize(j)
		if err == nil {
			err = s.save(&j)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	reserved := j.Revision
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, e := s.get(id)
		if e == nil && current.Revision == reserved && current.SearchVariantRequest != nil && current.SearchVariantRequest.Revision == reserved {
			current.SearchVariantRequest = nil
			e = s.save(&current)
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear search preview request: %w", e))
		}
	}()
	other, err := lookupField(req.Store, req.By)
	if err != nil {
		return err
	}
	config, ok := searchConversion(req.Direction)
	if !ok {
		return errors.New("choose a valid Chinese search conversion direction")
	}
	if len(req.Fields) == 0 || len(req.Fields) > 2 {
		return errors.New("select one or both search fields for conversion")
	}
	for k, v := range draft {
		if k != NoteField && !containsCore(k) {
			return errors.New("draft contains an unsupported field")
		}
		if len(v) > 8192 {
			return errors.New("submitted search draft is too long")
		}
	}
	for k, field := range req.Fields {
		if (k != "TITLE" && k != other) || !field.Chinese || strings.TrimSpace(field.Evidence) == "" || len(field.Evidence) > 2000 || !text(field.Evidence) {
			return errors.New("confirm each selected search field is Chinese and provide its language evidence")
		}
	}
	if err = j.checkCollectionEvidence(); err != nil {
		return err
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if words(j.Shown("TITLE")) == "" || words(j.Shown(other)) == "" {
		return errors.New("enter both search fields")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return errors.New("metadata work is busy; try conversion again")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	before, packages, version, err := conversionIdentityFor(ctx, config)
	if err != nil {
		return err
	}
	p := &SearchVariantPreview{Revision: reserved + 1, Source: j.Source, SourceHash: j.SourceHash, Store: req.Store, By: req.By, Direction: req.Direction, Draft: maps.Clone(draft), Fields: make(map[string]ChineseTitlePreview), At: time.Now().UTC()}
	p.Title = SearchVariantTerm{Original: j.Shown("TITLE"), Search: j.Shown("TITLE")}
	p.Other = SearchVariantTerm{Original: j.Shown(other), Search: j.Shown(other)}
	for _, k := range []string{"TITLE", other} {
		field, ok := req.Fields[k]
		if !ok {
			continue
		}
		original := j.Shown(k)
		converted, e := convertChineseWith(ctx, original, "/usr/bin/opencc", config.config)
		if e != nil {
			return e
		}
		if e = validateTags(map[string][]string{k: strings.Split(converted, "\n")}); e != nil {
			return fmt.Errorf("converted search field is invalid: %w", e)
		}
		if k == "TITLE" {
			p.Title.Search = converted
		} else {
			p.Other.Search = converted
		}
		p.Fields[k] = ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: original, Converted: converted, LanguageEvidence: field.Evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: p.At}
	}
	if len(words(p.Title.Search))+1+len(words(p.Other.Search)) > 300 {
		return errors.New("the converted title and search field are too long to search")
	}
	after, packagesAfter, versionAfter, err := conversionIdentityFor(ctx, config)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return errors.New("converter components changed during conversion; preview again")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(id)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.SearchVariantRequest == nil || current.SearchVariantRequest.Revision != reserved || !current.CanLookup() || current.Source != j.Source || current.SourceHash != j.SourceHash {
		return errors.New("review changed during conversion; preview again")
	}
	if err = current.checkCollectionEvidence(); err != nil {
		return err
	}
	if err = s.checkTitleSource(current); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	current.SearchVariantRequest = nil
	current.SearchVariantPreview = p
	if err = checkRecordingObservationSize(current); err != nil {
		return err
	}
	return s.save(&current)
}

func containsCore(k string) bool {
	for _, field := range Core {
		if field == k {
			return true
		}
	}
	return false
}
