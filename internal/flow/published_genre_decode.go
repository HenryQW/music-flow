package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// checkQueuePublishedGenreDecode keeps legacy holds when a key scan rules out
// published-genre evidence. The typed diagnostic remains size bounded.
func checkQueuePublishedGenreDecode(tx *sql.Tx, id int64, raw string) (bool, error) {
	if len(raw) <= MaxInitialRecordBytes && validJSONUnicode([]byte(raw)) {
		return checkPublishedGenreDecode([]byte(raw))
	}
	found, err := storedPossiblePublishedGenreMarker(tx, id)
	if err != nil || !found {
		return false, err
	}
	if len(raw) > MaxInitialRecordBytes {
		return false, errors.New("saved job is too large to classify a published genre decode error")
	}
	return checkPublishedGenreDecode([]byte(raw))
}

// storedPossiblePublishedGenreMarker checks the protected paths through every
// occurrence of their parents. It never transfers large values into Go.
func storedPossiblePublishedGenreMarker(tx *sql.Tx, id int64) (bool, error) {
	rows, err := tx.Query(`WITH fields AS (SELECT id,parent,key FROM json_tree((SELECT body FROM jobs WHERE id=?)))
 SELECT CASE WHEN length(CAST(c.key AS BLOB))<=256 THEN c.key END,
 CASE WHEN length(CAST(p.key AS BLOB))<=256 THEN p.key END,
 CASE WHEN length(CAST(g.key AS BLOB))<=256 THEN g.key END,
 CASE WHEN length(CAST(h.key AS BLOB))<=256 THEN h.key END,
 CASE WHEN length(CAST(i.key AS BLOB))<=256 THEN i.key END,
 p.parent IS NULL, h.id IS NOT NULL AND h.parent IS NULL,
 i.id IS NOT NULL AND i.parent IS NULL, j.id IS NOT NULL AND j.parent IS NULL
 FROM fields c JOIN fields p ON p.id=c.parent
 LEFT JOIN fields g ON g.id=p.parent LEFT JOIN fields h ON h.id=g.parent
 LEFT JOIN fields i ON i.id=h.parent LEFT JOIN fields j ON j.id=i.parent
 WHERE typeof(c.key)='text' AND
 (p.parent IS NULL OR (h.id IS NOT NULL AND h.parent IS NULL) OR
  (i.id IS NOT NULL AND i.parent IS NULL) OR (j.id IS NOT NULL AND j.parent IS NULL))`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, parent, grand, great, greatGreat sql.NullString
		var depth1, depth3, depth4, depth5 bool
		if err := rows.Scan(&key, &parent, &grand, &great, &greatGreat, &depth1, &depth3, &depth4, &depth5); err != nil {
			return false, err
		}
		is := strings.EqualFold
		linkedReview := is(parent.String, "Review") && is(grand.String, "LinkPrior")
		linkedCorrection := is(grand.String, "Review") && is(great.String, "LinkPrior")
		linkedHistory := is(great.String, "Review") && is(greatGreat.String, "LinkPrior")
		if publishedGenreField(key.String) && (depth1 || depth3 && linkedReview) ||
			is(key.String, "GenreConversion") && (depth3 && is(grand.String, "TrackCorrections") ||
				depth4 && is(parent.String, "DateCorrection") && linkedCorrection ||
				depth5 && (is(grand.String, "TrackCorrections") || is(grand.String, "DateCorrectionHistory")) && linkedHistory) {
			return true, rows.Close()
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, rows.Close()
}

// checkPublishedGenreDecode isolates only published genre evidence while
// diagnosing a failed decode. The original bytes are never saved through this
// diagnostic copy. All other fields must still decode before a hold is safe.
func checkPublishedGenreDecode(raw []byte) (bool, error) {
	if len(raw) > MaxInitialRecordBytes {
		return false, errors.New("saved job is too large to classify a published genre decode error")
	}
	if !validJSONUnicode(raw) {
		return false, errors.New("saved job has invalid JSON Unicode")
	}
	found, genreErr := checkPublishedGenreWire(raw)
	if !found || genreErr == nil {
		return false, nil
	}
	filtered, err := genreDiagnosticCopy(raw, "job")
	if err != nil {
		return false, err
	}
	var other Job
	decoder := json.NewDecoder(bytes.NewReader(filtered))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&other); err != nil {
		return false, err
	}
	return true, nil
}

// genreDiagnosticCopy retains each object occurrence and masks only paths
// checked by checkPublishedGenreWire. It is bounded by the job size above.
func genreDiagnosticCopy(raw []byte, scope string) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	if token == json.Delim('[') && scope == "corrections" {
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, err
		}
		for i, value := range values {
			values[i], err = genreDiagnosticCopy(value, "correction")
			if err != nil {
				return nil, err
			}
		}
		return json.Marshal(values)
	}
	if token != json.Delim('{') {
		return raw, nil
	}
	var out bytes.Buffer
	out.WriteByte('{')
	first := true
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		name := key.(string)
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		matches := func(field string) bool { return strings.EqualFold(name, field) }
		if scope == "job" && (matches("PublishedChineseGenrePreview") || matches("PublishedChineseGenreRequest") || matches("PublishedChineseGenreHistory")) ||
			scope == "review" && matches("PublishedChineseGenreHistory") || scope == "correction" && matches("GenreConversion") {
			continue
		}
		child := ""
		switch {
		case scope == "job" && matches("LinkPrior"):
			child = "link"
		case scope == "job" && matches("TrackCorrections"):
			child = "correction-map"
		case scope == "link" && matches("Review"):
			child = "review"
		case scope == "review" && matches("DateCorrection"):
			child = "correction"
		case scope == "review" && matches("DateCorrectionHistory"):
			child = "corrections"
		case scope == "correction-map":
			child = "correction"
		}
		if child != "" {
			value, err = genreDiagnosticCopy(value, child)
			if err != nil {
				return nil, err
			}
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		encoded, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		out.Write(encoded)
		out.WriteByte(':')
		out.Write(value)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
