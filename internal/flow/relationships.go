package flow

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

const (
	performanceRelation = "a3005666-a872-32c3-ad06-98af558e99b0"
	composerRelation    = "d59d99ea-23d4-4a80-b066-edca32ee158f"
	conductorRelation   = "234670ce-5f22-4fd0-921b-ef1662695c5d"
)

// MBRelation keeps exact relationship evidence. TargetCredit names the target
// even for a backward relation; SourceCredit never names that artist.
type MBRelation struct {
	Type             string
	TypeID           string `json:"type-id"`
	Direction        string
	TargetType       string `json:"target-type"`
	SourceCredit     string `json:"source-credit"`
	TargetCredit     string `json:"target-credit"`
	Attributes       []string
	AttributeIDs     map[string]string `json:"attribute-ids"`
	AttributeValues  map[string]string `json:"attribute-values"`
	AttributeCredits map[string]string `json:"attribute-credits"`
	Begin, End       string
	Ended            bool
	OrderingKey      int `json:"ordering-key"`
	Artist           *struct{ ID, Name string }
	Work             *mbWork
}

type mbWork struct {
	ID, Title string
	Relations []MBRelation
}

type mbRecordingRelations struct {
	ID, Title string
	Relations []MBRelation
}

// RoleEvidence is the complete direct evidence for one role, not a partial tag.
// Status is available, missing, unsupported or conflict.
type RoleEvidence struct {
	Key, Status, Reason string
	Names               []string
	Relations           []MBRelation
}

// WorkEvidence describes only the exact title of one directly performed work.
// The identifier is evidence, never an outgoing identifier decision.
type WorkEvidence struct {
	Status, Reason, ID, Title string
}

// RelationshipEvidence binds roles and performed-work evidence to the freshly
// checked accepted release track. It never supplies an artist tag.
type RelationshipEvidence struct {
	// Authority references the exact retained published lookup authority.
	// It grants no field consent and does not duplicate the accepted snapshot.
	Authority      string                          `json:",omitempty"`
	Conditional    *RecordingRelationshipReference `json:",omitempty"`
	Identity       Evidence
	RecordingTitle string
	Works          []MBRelation
	Work           WorkEvidence
	Hierarchy      *WorkHierarchy `json:",omitempty"`
	Roles          []RoleEvidence
}

func (r MBRelation) qualified() bool {
	return len(r.Attributes)+len(r.AttributeIDs)+len(r.AttributeValues)+len(r.AttributeCredits) != 0
}

// CreditedName uses the exact relationship override, or its documented implicit
// artist name. It never uses an alias, sort name or release artist credit.
func (r MBRelation) CreditedName() string {
	if r.TargetCredit != "" {
		return r.TargetCredit
	}
	if r.Artist != nil {
		return r.Artist.Name
	}
	return ""
}

func relationText(s string) bool { return s == "" || text(s) }

func (r MBRelation) valid() bool {
	if r.Artist != nil && r.Work != nil {
		return false
	}
	if r.Attributes == nil || !text(r.Type) || !mbid.MatchString(r.TypeID) || !relationText(r.SourceCredit) || !relationText(r.TargetCredit) ||
		!relationText(r.Begin) || !relationText(r.End) {
		return false
	}
	for _, a := range r.Attributes {
		if !text(a) {
			return false
		}
	}
	for _, values := range []map[string]string{r.AttributeIDs, r.AttributeValues, r.AttributeCredits} {
		for k, v := range values {
			if !text(k) || !relationText(v) {
				return false
			}
		}
	}
	if r.Artist != nil && (!mbid.MatchString(r.Artist.ID) || !text(r.Artist.Name)) {
		return false
	}
	if r.Work != nil {
		if !mbid.MatchString(r.Work.ID) || !text(r.Work.Title) {
			return false
		}
		for _, a := range r.Work.Relations {
			if !a.valid() {
				return false
			}
		}
	}
	return true
}

// recordingRelations makes one fresh documented recording lookup, with direct
// work relations and their artist relations. It uses no cache or artist search.
// Callers must compare the returned recording ID with the requested identity;
// published refresh records a mismatch as a conflict, not a provider failure.
func (c *MusicBrainz) recordingRelations(ctx context.Context, id string) (mbRecordingRelations, error) {
	var r mbRecordingRelations
	key := "/ws/2/recording/" + id + "?" + url.Values{"inc": {"artist-rels work-rels work-level-rels"}, "fmt": {"json"}}.Encode()
	body, err := c.get(ctx, key)
	if err != nil {
		return r, err
	}
	if err := checkRecordingRelationships(body); err != nil {
		return r, &ProviderError{err.Error()}
	}
	if json.Unmarshal(body, &r) != nil || !mbid.MatchString(r.ID) || !text(r.Title) || r.Relations == nil {
		return r, &ProviderError{"MusicBrainz returned unreadable or incomplete recording relationships."}
	}
	for _, rel := range r.Relations {
		if !rel.valid() {
			return r, &ProviderError{"MusicBrainz returned invalid relationship evidence."}
		}
	}
	return r, nil
}

func roleEvidence(key, kind, id string, relations []MBRelation) RoleEvidence {
	r := RoleEvidence{Key: key, Status: "available"}
	seen := map[string]bool{}
	for _, rel := range relations {
		if rel.TypeID != id && rel.Type != kind {
			continue
		}
		r.Relations = append(r.Relations, rel)
		if rel.TypeID != id || rel.Type != kind || rel.Direction != "backward" || rel.TargetType != "artist" || rel.Artist == nil {
			r.Status, r.Reason = "conflict", "The role type, direction or artist conflicts with the documented relationship."
			continue
		}
		if rel.qualified() {
			if r.Status != "conflict" {
				r.Status, r.Reason = "unsupported", "Qualified credits cannot be represented as a complete unqualified role tag."
			}
			continue
		}
		name := rel.CreditedName()
		if !text(name) || strings.TrimSpace(name) == "" {
			r.Status, r.Reason = "conflict", "A credited artist name is empty or invalid."
			continue
		}
		if seen[rel.Artist.ID] {
			r.Status, r.Reason = "conflict", "Repeated artist relationships cannot establish one complete role credit."
			continue
		}
		seen[rel.Artist.ID] = true
		r.Names = append(r.Names, name)
	}
	if len(r.Relations) == 0 {
		r.Status, r.Reason = "missing", "No direct role relationship is supplied."
	}
	if r.Status == "available" && len(r.Names) > 64 {
		r.Status, r.Reason = "unsupported", "The complete role exceeds the tag value limit."
	}
	if r.Status != "available" {
		r.Names = nil
	}
	return r
}

func workEvidence(works []MBRelation) WorkEvidence {
	w := WorkEvidence{Status: "missing", Reason: "No directly performed work is supplied."}
	if len(works) > 1 {
		w.Status, w.Reason = "unsupported", "Multiple work relationships cannot establish one exact work title."
	} else if len(works) == 1 {
		r := works[0]
		switch {
		case r.TypeID != performanceRelation || r.Type != "performance" || r.Direction != "forward" || r.TargetType != "work" || r.Work == nil || r.Artist != nil:
			w.Status, w.Reason = "conflict", "The performed-work type, direction or target conflicts with the documented relationship."
		case r.qualified():
			w.Status, w.Reason = "unsupported", "A qualified work performance cannot establish one exact work title."
		case !mbid.MatchString(r.Work.ID) || !text(r.Work.Title) || strings.TrimSpace(r.Work.Title) != r.Work.Title:
			w.Status, w.Reason = "conflict", "The exact work title or identifier is empty or invalid."
		case r.TargetCredit != "" && r.TargetCredit != r.Work.Title:
			w.Status, w.Reason = "conflict", "The relationship target credit differs from the work title; no title is guessed."
		default:
			w = WorkEvidence{Status: "available", ID: r.Work.ID, Title: r.Work.Title}
		}
	}
	return w
}

func relationshipEvidence(identity Evidence, recording mbRecordingRelations) RelationshipEvidence {
	e := recordingRelationshipEvidence(recording)
	e.Identity = identity
	return e
}

// Recording evidence alone supplies no accepted identity or source authority.
func recordingRelationshipEvidence(recording mbRecordingRelations) RelationshipEvidence {
	e := RelationshipEvidence{RecordingTitle: recording.Title}
	composer := RoleEvidence{Key: "COMPOSER", Status: "missing", Reason: "No directly performed work is supplied."}
	for _, rel := range recording.Relations {
		if rel.TargetType == "work" || rel.TypeID == performanceRelation || rel.Type == "performance" {
			e.Works = append(e.Works, rel)
		}
	}
	if len(e.Works) > 1 {
		composer.Status, composer.Reason = "unsupported", "Multiple work relationships cannot establish a complete composer tag."
	} else if len(e.Works) == 1 {
		w := e.Works[0]
		switch {
		case w.TypeID != performanceRelation || w.Type != "performance" || w.Direction != "forward" || w.TargetType != "work" || w.Work == nil:
			composer.Status, composer.Reason = "conflict", "The performed-work type, direction or target conflicts with the documented relationship."
		case w.qualified():
			composer.Status, composer.Reason = "unsupported", "A qualified work performance cannot establish a complete composer tag."
		case w.Work.Relations == nil:
			composer.Status, composer.Reason = "conflict", "The performed work has no complete relationship list."
		default:
			composer = roleEvidence("COMPOSER", "composer", composerRelation, w.Work.Relations)
		}
	}
	e.Work = workEvidence(e.Works)
	e.Roles = []RoleEvidence{composer, roleEvidence("CONDUCTOR", "conductor", conductorRelation, recording.Relations)}
	return e
}
