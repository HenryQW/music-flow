package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
)

const partsRelation = "ca8d3642-ce5f-49f8-91f2-125d72524e6a"
const movementAttribute = "1d05bc4b-9884-4c9f-9f69-616f119047f3"
const hierarchyField = "CLASSICAL_HIERARCHY"

// WorkHierarchy retains complete work lookups, from the performed work to the
// root. An incomplete or ambiguous graph never supplies tag values.
type WorkHierarchy struct {
	Works          []mbWork
	Status, Reason string
	Work, Movement string
	Number, Count  int
}

func hierarchyPart(r MBRelation) bool {
	if r.TypeID != partsRelation || r.Type != "parts" || r.TargetType != "work" || r.Work == nil || r.Artist != nil ||
		len(r.AttributeValues) != 0 || len(r.AttributeCredits) != 0 || r.SourceCredit != "" || r.TargetCredit != "" || r.Begin != "" || r.End != "" || r.Ended || r.OrderingKey <= 0 {
		return false
	}
	if len(r.Attributes) == 0 {
		return len(r.AttributeIDs) == 0
	}
	if len(r.Attributes) != 1 || len(r.AttributeIDs) != 1 {
		return false
	}
	ids := map[string]string{"movement": movementAttribute, "act": "4485dfdb-6000-4602-8b18-5f84e34d8aed", "number": "f4c9322b-2bfa-4c55-bb96-254be574b365"}
	return ids[r.Attributes[0]] != "" && r.AttributeIDs[r.Attributes[0]] == ids[r.Attributes[0]]
}

func movementPart(r MBRelation) bool {
	return hierarchyPart(r) && len(r.Attributes) == 1 && r.Attributes[0] == "movement"
}

// hierarchyValues checks both sides of each edge. Contiguous unique sibling
// order establishes movement number and count; release-track positions do not.
func hierarchyValues(works []mbWork, direct WorkEvidence) WorkHierarchy {
	h := WorkHierarchy{Works: works, Status: "unsupported", Reason: "A unique complete ordered movement hierarchy was not supplied."}
	if direct.Status != "available" || len(works) < 2 || len(works) > 8 || works[0].ID != direct.ID || works[0].Title != direct.Title {
		return h
	}
	seen := map[string]bool{}
	for i, work := range works {
		if !mbid.MatchString(work.ID) || !text(work.Title) || strings.TrimSpace(work.Title) != work.Title || work.Relations == nil || seen[work.ID] {
			return h
		}
		seen[work.ID] = true
		var parent []MBRelation
		for _, r := range work.Relations {
			if !r.valid() {
				return h
			}
			if r.TypeID == partsRelation || r.Type == "parts" {
				if r.TypeID != partsRelation || r.Type != "parts" || (r.Direction != "forward" && r.Direction != "backward") {
					return h
				}
				if r.Direction == "backward" {
					parent = append(parent, r)
				}
			}
		}
		if i == len(works)-1 {
			if len(parent) != 0 {
				return h
			}
			continue
		}
		if len(parent) != 1 || !hierarchyPart(parent[0]) || (i == 0 && !movementPart(parent[0])) || parent[0].Work.ID != works[i+1].ID || parent[0].Work.Title != works[i+1].Title {
			return h
		}
		orders := map[int]bool{}
		children := map[string]bool{}
		found := false
		for _, r := range works[i+1].Relations {
			if (r.TypeID != partsRelation && r.Type != "parts") || r.Direction != "forward" {
				continue
			}
			if !hierarchyPart(r) || (i == 0 && !movementPart(r)) || orders[r.OrderingKey] || children[r.Work.ID] {
				return h
			}
			orders[r.OrderingKey], children[r.Work.ID] = true, true
			if r.Work.ID == work.ID && r.Work.Title == work.Title && r.OrderingKey == parent[0].OrderingKey {
				found = true
			}
		}
		if !found || len(orders) == 0 {
			return h
		}
		for n := 1; n <= len(orders); n++ {
			if !orders[n] {
				return h
			}
		}
		if i == 0 {
			h.Number, h.Count = parent[0].OrderingKey, len(orders)
		}
	}
	h.Status, h.Reason, h.Work, h.Movement = "available", "", works[1].Title, works[0].Title
	return h
}

func checkedHierarchy(works []mbWork, recording mbRecordingRelations) WorkHierarchy {
	direct := recordingRelationshipEvidence(recording)
	h := hierarchyValues(works, direct.Work)
	if h.Status != "available" || len(direct.Works) != 1 || direct.Works[0].Work == nil {
		return h
	}
	parents := func(relations []MBRelation) []MBRelation {
		var result []MBRelation
		for _, r := range relations {
			if (r.TypeID == partsRelation || r.Type == "parts") && r.Direction == "backward" {
				result = append(result, r)
			}
		}
		return result
	}
	if !reflect.DeepEqual(parents(direct.Works[0].Work.Relations), parents(works[0].Relations)) {
		h.Status, h.Reason, h.Work, h.Movement, h.Number, h.Count = "unsupported", "The recording and work lookups disagree about the parent relationship.", "", "", 0, 0
	}
	return h
}

func (h WorkHierarchy) Values() map[string]string {
	if h.Status != "available" {
		return nil
	}
	return map[string]string{"WORK": h.Work, "MOVEMENTNAME": h.Movement, "MOVEMENTNUMBER": strconv.Itoa(h.Number), "MOVEMENTCOUNT": strconv.Itoa(h.Count)}
}

func (c *MusicBrainz) workHierarchy(ctx context.Context, recording mbRecordingRelations) (*WorkHierarchy, error) {
	direct := recordingRelationshipEvidence(recording).Work
	if direct.Status != "available" {
		return nil, nil
	}
	// Existing recording responses only need more lookups when they expose a parent.
	var first *mbWork
	for _, r := range recording.Relations {
		if r.Work != nil && r.Work.ID == direct.ID {
			first = r.Work
			break
		}
	}
	if first == nil {
		return nil, nil
	}
	hasParent := false
	for _, r := range first.Relations {
		if (r.TypeID == partsRelation || r.Type == "parts") && r.Direction == "backward" {
			hasParent = true
		}
	}
	if !hasParent {
		return nil, nil
	}
	var works []mbWork
	seen := map[string]bool{}
	id := direct.ID
	for len(works) < 8 && !seen[id] {
		seen[id] = true
		key := "/ws/2/work/" + id + "?" + url.Values{"inc": {"work-rels"}, "fmt": {"json"}}.Encode()
		body, err := c.get(ctx, key)
		if err != nil {
			return nil, err
		}
		var work mbWork
		if len(body) > 128<<10 || checkRecordingRelationships(body) != nil || json.Unmarshal(body, &work) != nil || work.ID != id || !text(work.Title) || work.Relations == nil {
			return nil, errors.New("MusicBrainz returned invalid work relationships")
		}
		works = append(works, work)
		var parent []MBRelation
		for _, r := range work.Relations {
			if !r.valid() {
				return nil, errors.New("MusicBrainz returned invalid work relationships")
			}
			if (r.TypeID == partsRelation || r.Type == "parts") && r.Direction == "backward" {
				parent = append(parent, r)
			}
		}
		if len(parent) != 1 || !hierarchyPart(parent[0]) {
			break
		}
		id = parent[0].Work.ID
	}
	h := checkedHierarchy(works, recording)
	return &h, nil
}
