package flow

import (
	"errors"
	"slices"
)

// ITunesFields are the core fields where the chosen iTunes candidate has another
// value than the review shows. A locked field and a reviewed Classical mapping stay.
func (j Job) ITunesFields() map[string]string {
	chosen := j.Selection()
	if chosen == nil {
		return nil
	}
	values := map[string]string{}
	for _, k := range Core {
		v := chosen.Value(k)
		switch {
		case v == "" || v == j.Shown(k) || j.FieldPolicies[k].Locked:
		case k == "DISCNUMBER" && chosen.Disc <= 0, k == "TRACKNUMBER" && chosen.Track <= 0:
		case j.DraftClassical != nil && slices.Contains([]string{"ARTIST", "ALBUMARTIST"}, k):
		default:
			values[k] = v
		}
	}
	return values
}

// UseITunesFields writes the values of the chosen iTunes candidate into the
// review, as if the administrator typed them. They are manual edits: they approve
// nothing and confirm no identity.
func (s *Store) UseITunesFields(id int64, rev int, draft map[string]string) error {
	_, e := s.beginReview(id, rev, draft, func(j *Job) error {
		values := j.ITunesFields()
		if len(values) == 0 {
			return errors.New("the fields already hold the values of the chosen iTunes candidate")
		}
		return j.setDraft(values)
	})
	return e
}
