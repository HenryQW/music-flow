package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

var ErrEditionUnsupported = errors.New("edition-related typed save refuses unsupported structured recipient data; no record was rewritten")

func hasEditionRecord(j Job) bool {
	return len(j.DraftEditionReuse) > 0 || j.AcceptedEditionReuse != nil || j.RetiredEditionReuse != nil || j.LinkPrior != nil && len(j.LinkPrior.Review.DraftEditionReuse) > 0
}

func editionField(name string) bool {
	for _, field := range []string{"DraftEditionReuse", "AcceptedEditionReuse", "RetiredEditionReuse"} {
		if strings.EqualFold(name, field) {
			return true
		}
	}
	return false
}

// Inspect every occurrence before typed decoding can overwrite or merge it.
// Only Job, LinkPrior and LinkReview are struct scopes here. Other values,
// including genuine maps and opaque edition evidence, retain their own semantics.
func checkRawEditionFields(raw string, proposed bool) (bool, error) {
	relevant, ambiguous := proposed, false
	var visit func([]byte, int) error
	visit = func(raw []byte, scope int) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token != json.Delim('{') {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return err
			}
			name := token.(string)
			folded := strings.Map(func(r rune) rune {
				smallest := r
				for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
					if next < smallest {
						smallest = next
					}
				}
				return smallest
			}, name)
			if seen[folded] {
				ambiguous = true
			}
			seen[folded] = true
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			if scope == 0 && editionField(name) || scope == 2 && strings.EqualFold(name, "DraftEditionReuse") {
				relevant = true
			}
			if scope == 0 && strings.EqualFold(name, "LinkPrior") || scope == 1 && strings.EqualFold(name, "Review") {
				if err = visit(value, scope+1); err != nil {
					return err
				}
			}
		}
		_, err = d.Token()
		return err
	}
	if err := visit([]byte(raw), 0); err != nil {
		return false, err
	}
	if relevant && ambiguous {
		return true, fmt.Errorf("%w: repeated effective job or linked-review fields", ErrEditionUnsupported)
	}
	return relevant, nil
}

// Oversized jobs cannot enter the raw decoder. Inspect only bounded key names
// at the real root and LinkPrior.Review depths, including overwritten ancestors.
func storedEditionMarker(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, id int64) (bool, error) {
	rows, err := q.Query(`WITH fields AS (SELECT id,parent,key FROM json_tree((SELECT body FROM jobs WHERE id=?)))
 SELECT CASE WHEN length(CAST(c.key AS BLOB))<=256 THEN c.key END,
 CASE WHEN length(CAST(p.key AS BLOB))<=256 THEN p.key END,
 CASE WHEN length(CAST(g.key AS BLOB))<=256 THEN g.key END,p.parent IS NULL
 FROM fields c JOIN fields p ON p.id=c.parent
 LEFT JOIN fields g ON g.id=p.parent LEFT JOIN fields r ON r.id=g.parent
 WHERE p.parent IS NULL OR (r.id IS NOT NULL AND r.parent IS NULL)`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, parent, grand sql.NullString
		var root bool
		if err = rows.Scan(&key, &parent, &grand, &root); err != nil {
			return false, err
		}
		if root && editionField(key.String) || !root && strings.EqualFold(grand.String, "LinkPrior") && strings.EqualFold(parent.String, "Review") && strings.EqualFold(key.String, "DraftEditionReuse") {
			return true, rows.Close()
		}
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	return false, rows.Close()
}

// Guard both sides of a whole-job rewrite. A competing action may clear the
// proposed draft, while a first save after discard has no current edition field.
// Explicit discard uses native field-only updates and does not enter this guard.
func guardEditionSaves(tx *sql.Tx, jobs ...*Job) error {
	for _, j := range jobs {
		if j.ID == 0 {
			continue
		}
		var raw sql.NullString
		if err := tx.QueryRow("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, j.ID).Scan(&raw); err != nil {
			return err
		}
		if !raw.Valid {
			relevant := hasEditionRecord(*j)
			if !relevant {
				var err error
				relevant, err = storedEditionMarker(tx, j.ID)
				if err != nil {
					return err
				}
			}
			if relevant {
				return ErrEditionRecipientCapacity
			}
			continue
		}
		relevant, err := checkRawEditionFields(raw.String, hasEditionRecord(*j))
		if err != nil {
			return err
		}
		// Retain existing decoding failures for genuinely unrelated records.
		var before Job
		if err = json.Unmarshal([]byte(raw.String), &before); err != nil {
			return err
		}
		if !relevant {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(raw.String))
		dec.DisallowUnknownFields()
		if err = dec.Decode(new(Job)); err != nil {
			return fmt.Errorf("%w: %v", ErrEditionUnsupported, err)
		}
	}
	return nil
}
