package flow

import (
	"strconv"
	"time"
)

// FutureDate returns the release date that an approval would publish now when
// its year is still to come. Such a tag is almost always a mistake.
func (j Job) FutureDate(now time.Time) string {
	m := &j.Proposed
	if !j.Fresh() && j.Approved != nil {
		m = j.Approved
	}
	values := m.Tags["DATE"]
	if j.DraftDate != nil {
		values = j.DraftDate.Correction.Values
	}
	for _, v := range values {
		if len(v) >= 4 {
			if year, e := strconv.Atoi(v[:4]); e == nil && year > now.Year() {
				return v
			}
		}
	}
	return ""
}
