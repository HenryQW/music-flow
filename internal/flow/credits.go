package flow

import (
	"maps"
	"slices"
	"strings"
)

// CreditTag compares one imported credit, work or movement tag with the saved
// approval. Neither column verifies a credit or establishes classical identity.
// The original tag keys and values remain in Metadata.Tags, without mapping
// any role to ARTIST or ALBUMARTIST.
type CreditTag struct {
	Key             string
	Saved, Imported []string
}

// CreditTags shows only keys present in either snapshot. Qualified performer
// keys keep their raw suffix; it is not interpreted as an instrument or role.
func (j Job) CreditTags() []CreditTag {
	tags := map[string][]string{}
	maps.Copy(tags, j.Proposed.Tags)
	if j.Approved != nil {
		maps.Copy(tags, j.Approved.Tags)
	}
	var out []CreditTag
	for _, k := range slices.Sorted(maps.Keys(tags)) {
		switch k {
		case "COMPOSER", "CONDUCTOR", "PERFORMER", "WORK", "MOVEMENTNAME", "MOVEMENTNUMBER", "MOVEMENTCOUNT":
		default:
			if !strings.HasPrefix(k, "PERFORMER:") {
				continue
			}
		}
		c := CreditTag{Key: k, Imported: j.Proposed.Tags[k]}
		if j.Approved != nil {
			c.Saved = j.Approved.Tags[k]
		}
		out = append(out, c)
	}
	return out
}
