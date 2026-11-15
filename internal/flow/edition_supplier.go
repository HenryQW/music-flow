package flow

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// This is only the edition supplier projection, not a general Go JSON schema.
// Native strict decoding handles types, embedded fields, tags and scalar limits.
// The walker adds duplicate and depth checks, keeping these genuine map keys exact.
func editionSupplierJSON(raw []byte, target *Job) error {
	if len(raw) > MaxInitialRecordBytes || !validJSONUnicode(raw) {
		return errors.New("unsupported size or invalid Unicode in raw edition supplier evidence")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(string, int) error
	walk = func(path string, depth int) error {
		if depth > 64 {
			return errors.New("raw edition supplier nesting exceeds 64 levels")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, collection := token.(json.Delim)
		if !collection {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			next := path
			if delim == '{' {
				token, err := d.Token()
				if err != nil {
					return err
				}
				key := token.(string)
				switch path {
				case "/APPROVED/TAGS", "/APPROVED/VERIFIED", "/APPROVED/DESIGNATED", "/ACCEPTEDRECORDINGIDENTITY/INSPECTION/PREVIEW/MILLIS":
					// Map values can contain structs, but their keys are never field aliases.
					next += "/*"
				default:
					key = strings.Map(func(r rune) rune {
						smallest := r
						for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
							if f < smallest {
								smallest = f
							}
						}
						return smallest
					}, key)
					next += "/" + key
				}
				if seen[key] {
					return errors.New("repeated effective raw supplier field or exact map key")
				}
				seen[key] = true
			}
			if err := walk(next, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	if err := walk("", 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing raw supplier evidence")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(target)
}

var editionSupplierFields = []string{"ID", "Revision", "Source", "SourceHash", "ApprovedSourceHash", "Duration", "State", "ReplacedBy", "Pending", "Owned", "Approved", "Release", "AcceptedRecordingIdentity"}

type editionStoredSupplier struct {
	Job               Job
	Hash, RawEvidence string
}

// Inspect every raw membership identifier before allowing typed last-value rules.
// Unrelated member notes, timestamps and unknown fields do not grant authority.
// A malformed identifier or nonobject membership cannot be safely classified.
func editionRawMembership(raw json.RawMessage, release int64) (bool, error) {
	if bytes.Equal(raw, []byte("null")) {
		return false, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return false, errors.New("unclassifiable raw supplier membership")
	}
	member := false
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return false, err
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return false, err
		}
		if strings.EqualFold(token.(string), "ID") {
			var id int64
			if err := json.Unmarshal(value, &id); err != nil {
				return false, errors.New("unclassifiable raw supplier membership identifier")
			}
			member = member || id == release
		}
	}
	_, err = d.Token()
	return member, err
}

// Only bounded membership classification precedes relevance. Every authority
// field then passes strict raw validation, even if typed filtering would omit it.
func readEditionSupplier(id int64, raw string, release int64) (editionStoredSupplier, bool, error) {
	var out editionStoredSupplier
	if len(raw) > MaxInitialRecordBytes {
		return out, false, ErrEditionRecipientCapacity
	}
	d := json.NewDecoder(strings.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return out, false, errors.New("invalid raw supplier job object")
	}
	fields := map[string]json.RawMessage{}
	duplicate, member := false, false
	var projected bytes.Buffer
	projected.WriteByte('{')
	for d.More() {
		start := d.InputOffset()
		token, err = d.Token()
		if err != nil {
			return out, false, err
		}
		name := token.(string)
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return out, false, err
		}
		for _, field := range editionSupplierFields {
			if !strings.EqualFold(name, field) {
				continue
			}
			if _, ok := fields[field]; ok {
				duplicate = true
			}
			fields[field] = value
			if projected.Len() > 1 {
				projected.WriteByte(',')
			}
			// Retain the original field spelling, colon gap and complete value span.
			projected.WriteString(strings.TrimLeft(raw[start:d.InputOffset()], " ,\t\r\n"))
			if field == "Release" {
				belongs, err := editionRawMembership(value, release)
				if err != nil {
					return out, false, err
				}
				member = member || belongs
			}
			break
		}
	}
	if _, err = d.Token(); err != nil {
		return out, false, err
	}
	if _, err = d.Token(); err != io.EOF {
		return out, false, errors.New("trailing raw supplier job")
	}
	if !member {
		return out, false, nil
	}
	if !validJSONUnicode([]byte(raw)) {
		return out, false, errors.New("invalid Unicode in relevant raw edition supplier job")
	}
	if duplicate {
		return out, false, errors.New("ambiguous outer raw edition supplier fields")
	}
	projected.WriteByte('}')
	if len(fields["AcceptedRecordingIdentity"]) > maxRecordingObservationBytes {
		return out, false, errors.New("complete raw supplier identity exceeds 131072 bytes")
	}
	if err = editionSupplierJSON(projected.Bytes(), &out.Job); err != nil {
		return out, false, err
	}
	if out.Job.ID != id {
		return out, false, errors.New("raw supplier row identifier contradicts its stored job")
	}
	m := out.Job.Release
	if m == nil || m.ID != release || m.At.IsZero() || strings.TrimSpace(m.Note) == "" || len(m.Note) > 2000 {
		return out, false, errors.New("raw edition member lacks complete independent membership evidence and consent")
	}
	if out.Job.AcceptedRecordingIdentity != nil && out.Job.Approved != nil && out.Job.State != "replaced" && out.Job.ReplacedBy == 0 && out.Job.SourceHash == out.Job.ApprovedSourceHash {
		for _, key := range []string{"DISCNUMBER", "TRACKNUMBER"} {
			if _, _, ok := arrivalPosition(*out.Job.Approved, key); !ok {
				return out, false, fmt.Errorf("ambiguous or invalid raw supplier approved %s", key)
			}
		}
		if err = out.Job.Approved.Validate(); err != nil {
			return out, false, fmt.Errorf("invalid raw supplier approval: %w", err)
		}
		if err = out.Job.checkPublishedAcceptedEvidence(); err != nil {
			return out, false, fmt.Errorf("invalid complete original supplier evidence: %w", err)
		}
	}
	out.Hash = fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	// A string retains original value bytes, including whitespace and escapes,
	// through outer JSON marshaling. RawMessage alone would compact them.
	out.RawEvidence = projected.String()
	return out, true, nil
}

type editionSupplierQuery interface {
	Query(string, ...any) (*sql.Rows, error)
}

// Stream one bounded job at a time. The consumer bounds retained authority;
// never accumulate an unbounded list of complete supplier identities first.
func visitEditionSuppliers(q editionSupplierQuery, release int64, visit func(editionStoredSupplier) error) error {
	rows, err := q.Query("SELECT id,CASE WHEN length(CAST(body AS BLOB))<=? THEN body END FROM jobs ORDER BY id DESC", MaxInitialRecordBytes)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		if !raw.Valid {
			return errors.New("edition supplier membership cannot be verified within 524288 stored bytes per job")
		}
		peer, member, err := readEditionSupplier(id, raw.String, release)
		if err != nil {
			return fmt.Errorf("raw edition supplier job %d: %w", id, err)
		}
		if member {
			if err := visit(peer); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// Caller holds Store.mu. Recheck within the write transaction so the supplier
// snapshot and recipient mutation share SQLite's read/write snapshot.
func (s *Store) checkEditionSupplierSnapshot(tx *sql.Tx, j Job) error {
	if len(j.DraftEditionReuse) == 0 {
		return nil
	}
	d, err := decodeEditionReuse(j.DraftEditionReuse)
	if err != nil {
		return err
	}
	a, err := s.editionAuthorityFrom(tx, j, false, nil)
	if err != nil {
		return err
	}
	if !initialEqual(a, d.Authority) {
		return errors.New("edition supplier snapshot changed before transaction; no decision was saved")
	}
	return nil
}
