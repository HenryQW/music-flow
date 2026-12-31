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
	if j.Fresh() {
		// The same order as applyITunesDate.
		choice := j.RecordingDateChoice()
		switch {
		case j.DateFromITunes():
			values = []string{j.ITunesDateReview().Date}
		case j.DraftDate != nil:
			values = j.DraftDate.Correction.Values
		case choice != nil:
			values = []string{choice.Date}
		}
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

// DateFromITunes reports that a first approval would publish the reviewed date of
// an iTunes collection.
func (j Job) DateFromITunes() bool {
	r := j.ITunesDateReview()
	return j.Fresh() && r != nil && r.Resolution != nil && r.Resolution.Winner == "iTunes"
}
