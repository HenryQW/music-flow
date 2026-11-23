package flow

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Recovery retrieves no full oversized job. The key registry and minimal
// source/output provenance fit the existing observation bound; the exact draft
// fits the existing job bound. Oversized lexical arrangements fail closed.
type EditionDiscardRecovery struct {
	Job                     Job
	Token, DraftHash        string
	DraftBytes, ResultBytes int
	paths                   []any
	revision                int
}

type editionQuery interface{ QueryRow(string, ...any) *sql.Row }

func editionPath(key string) string { b, _ := json.Marshal(key); return "$." + string(b) }

func editionRecoveryFrom(q editionQuery, id int64) (EditionDiscardRecovery, error) {
	r := EditionDiscardRecovery{}
	var valid int
	var kind string
	if err := q.QueryRow("SELECT json_valid(body), json_type(body) FROM jobs WHERE id=?", id).Scan(&valid, &kind); err != nil {
		return r, err
	}
	if valid != 1 || kind != "object" {
		return r, errors.New("discard recovery requires a valid saved JSON job object")
	}
	var keys sql.NullString
	err := q.QueryRow("SELECT CASE WHEN length(CAST(json_group_array(key) AS BLOB)) <= ? THEN json_group_array(key) END FROM json_each((SELECT body FROM jobs WHERE id=?))", maxRecordingObservationBytes, id).Scan(&keys)
	if err != nil {
		return r, err
	}
	if !keys.Valid {
		return r, errors.New("discard recovery key registry exceeds 131072 bytes; no evidence was removed")
	}
	if !validJSONUnicode([]byte(keys.String)) {
		return r, errors.New("discard recovery has invalid field-name Unicode")
	}
	var names []string
	if err = json.Unmarshal([]byte(keys.String), &names); err != nil {
		return r, err
	}
	fields := map[string]string{}
	relevant := []string{"ID", "Revision", "Source", "SourceHash", "State", "Owned", "Approved", "Pending", "Classical", "Profile", "Attempt", "InitialReview", "DraftEditionReuse"}
	for _, name := range names {
		for _, field := range relevant {
			if strings.EqualFold(name, field) {
				if _, ok := fields[field]; ok {
					return r, errors.New("ambiguous saved recovery fields; discard refused")
				}
				fields[field] = name
			}
		}
	}
	draftKey, ok := fields["DraftEditionReuse"]
	if !ok {
		return r, errors.New("no current edition-only draft can be recovered")
	}
	expression := "'{'"
	var args []any
	for i, field := range relevant[:11] {
		if i > 0 {
			expression += " || ','"
		}
		expression += " || '\"" + field + "\":' || "
		key, present := fields[field]
		if !present {
			expression += "'null'"
			continue
		}
		path := editionPath(key)
		if field == "Approved" || field == "Pending" || field == "Classical" {
			expression += "CASE WHEN json_type(body,?) IS NULL OR json_type(body,?)='null' THEN 'null' ELSE '{}' END"
			args = append(args, path, path)
		} else {
			expression += "coalesce(body -> ?, 'null')"
			args = append(args, path)
		}
	}
	expression += " || '}'"
	var minimal sql.NullString
	query := "SELECT CASE WHEN length(CAST(" + expression + " AS BLOB)) <= ? THEN " + expression + " END FROM jobs WHERE id=?"
	params := append(append(append([]any{}, args...), maxRecordingObservationBytes), args...)
	params = append(params, id)
	if err = q.QueryRow(query, params...).Scan(&minimal); err != nil {
		return r, err
	}
	if !minimal.Valid {
		return r, errors.New("minimal discard provenance exceeds 131072 bytes; discard refused")
	}
	if !validJSONUnicode([]byte(minimal.String)) {
		return r, errors.New("discard recovery source/output provenance has invalid Unicode")
	}
	// This projection contains scalars and OwnedFile structs, not free-form maps.
	// Reject repeated effective struct fields before encoding/json can merge them.
	if err = uniqueEditionJSON(json.NewDecoder(strings.NewReader(minimal.String)), "", 0); err != nil {
		return r, fmt.Errorf("invalid discard recovery provenance: %w", err)
	}
	dec := json.NewDecoder(strings.NewReader(minimal.String))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&r.Job); err != nil {
		return r, fmt.Errorf("invalid discard recovery provenance: %w", err)
	}
	j := r.Job
	if j.ID != id || j.Revision < 1 || j.Source == "" || j.SourceHash == "" || j.State != "review" || j.Approved != nil || j.Pending != nil || j.Classical != nil {
		return r, errors.New("discard recovery requires exact current Review provenance, no approval or pending work, and no accepted classical snapshot")
	}
	var bounded sql.NullString
	if err = q.QueryRow("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, id).Scan(&bounded); err != nil {
		return r, err
	}
	var exact []byte
	if bounded.Valid {
		// RawMessage retains the value's original bytes, including inner whitespace.
		// Top-level aliases were checked above; unrelated maps remain opaque.
		var saved struct{ DraftEditionReuse json.RawMessage }
		if err = json.Unmarshal([]byte(bounded.String), &saved); err != nil {
			return r, err
		}
		exact = saved.DraftEditionReuse
	} else {
		var draft sql.NullString
		path := editionPath(draftKey)
		if err = q.QueryRow("SELECT CASE WHEN length(CAST(body -> ? AS BLOB)) <= ? THEN body -> ? END FROM jobs WHERE id=?", path, MaxInitialRecordBytes, path, id).Scan(&draft); err != nil {
			return r, err
		}
		if !draft.Valid {
			return r, errors.New("exact recovery draft exceeds 524288 bytes; no evidence was truncated or removed")
		}
		// Native JSON extraction compacts containers. Prove that the bounded value
		// is the exact original byte span, not a reconstructed or normalized draft.
		var count int
		if err = q.QueryRow("SELECT count(*) FROM jobs,json_tree(jobs.body) WHERE jobs.id=? AND json_tree.key=?", id, draftKey).Scan(&count); err != nil {
			return r, err
		}
		quoted, _ := json.Marshal(draftKey)
		needle := string(quoted) + ":" + draft.String
		var at int64
		if err = q.QueryRow("SELECT instr(CAST(body AS BLOB),CAST(? AS BLOB)) FROM jobs WHERE id=?", needle, id).Scan(&at); err != nil {
			return r, err
		}
		var next []byte
		if at > 0 {
			err = q.QueryRow("SELECT substr(CAST(body AS BLOB),?,1) FROM jobs WHERE id=?", at+int64(len(needle)), id).Scan(&next)
			if err != nil {
				return r, err
			}
		}
		if count != 1 || at == 0 || len(next) != 1 || !bytes.ContainsAny(next, ",} \t\r\n") {
			return r, errors.New("exact bounded draft bytes cannot be proven for this saved representation; discard refused without normalization")
		}
		exact = []byte(draft.String)
	}
	r.DraftBytes = len(exact)
	r.DraftHash = fmt.Sprintf("%x", sha256.Sum256(exact))
	r.Token = editionDiscardToken(j, r.DraftHash, r.DraftBytes)
	r.revision = j.Revision + 1
	if r.revision <= j.Revision {
		return r, errors.New("discard recovery revision cannot advance safely")
	}
	for _, field := range []string{"DraftEditionReuse", "InitialReview", "Revision"} {
		if key, ok := fields[field]; ok {
			r.paths = append(r.paths, editionPath(key))
		}
	}
	var size int
	sqlBody, params := r.replacement()
	if err = q.QueryRow("SELECT length(CAST("+sqlBody+" AS BLOB)) FROM jobs WHERE id=?", append(params, id)...).Scan(&size); err != nil {
		return r, err
	}
	if size > MaxInitialRecordBytes {
		return r, errors.New("discard cannot fit the remaining record within 524288 bytes; unrelated evidence is unchanged")
	}
	r.ResultBytes = size
	return r, nil
}

func editionDiscardToken(j Job, hash string, size int) string {
	binding, _ := json.Marshal(struct {
		ID                            int64
		Revision                      int
		Source, SourceHash, DraftHash string
		Bytes                         int
	}{j.ID, j.Revision, j.Source, j.SourceHash, hash, size})
	return "discard:" + fmt.Sprintf("%x", sha256.Sum256(binding))
}

func (r EditionDiscardRecovery) replacement() (string, []any) {
	args := append([]any{}, r.paths...)
	args = append(args, r.revision)
	return "json_set(json_remove(body" + strings.Repeat(",?", len(r.paths)) + "), '$.Revision', ?)", args
}

func (s *Store) EditionDiscardRecovery(id int64) (EditionDiscardRecovery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := checkNoEditionHold(s.db, id); err != nil {
		return EditionDiscardRecovery{}, err
	}
	r, err := editionRecoveryFrom(s.db, id)
	if err != nil {
		return r, err
	}
	if err = s.checkTitleSource(r.Job); err != nil {
		return r, err
	}
	if err = checkOwned(s.output, r.Job.Owned); err != nil {
		return r, err
	}
	return r, nil
}
