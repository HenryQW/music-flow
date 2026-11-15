package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

// Bound saved composer records and all used layout evidence before typed decoding.
// Struct fields use encoding/json's Unicode case matching. Qualifier map keys
// remain exact strings; position map keys must be canonical nonnegative integers.
func reviewJSONBounds(raw []byte) error {
	if len(raw) > maxComposerBytes {
		return errors.New("release review record exceeds 1048576 bytes")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(string, int) error
	value = func(field string, depth int) error {
		if depth > 64 {
			return errors.New("release review nesting exceeds 64 levels")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, collection := token.(json.Delim)
		if !collection {
			if field == "MEDIA" {
				n, ok := token.(json.Number)
				if !ok {
					return errors.New("release review media must be a number")
				}
				count, err := n.Int64()
				if err != nil || count < 0 || count > maxLayoutMedia {
					return errors.New("release review exceeds supported media count")
				}
			}
			return nil
		}
		if delim != '[' && delim != '{' {
			return errors.New("invalid release review collection")
		}
		limit := maxLayoutTracks
		switch field {
		case "ATTRIBUTES", "ATTRIBUTE-IDS", "ATTRIBUTE-VALUES", "ATTRIBUTE-CREDITS":
			// Preserve qualifier evidence up to the existing record byte limit.
			limit = maxComposerBytes
		case "SHARED":
			limit = 256
		case "COMPOSERS":
			limit = 32
		case "MEMBERS":
			limit = maxLayoutMembers
		case "RELATIONS", "WORKS":
			limit = 256
		}
		seen := map[string]bool{}
		for n := 0; d.More(); n++ {
			if n == limit {
				return fmt.Errorf("release review %s collection exceeds %d entries", field, limit)
			}
			next := ""
			if delim == '{' {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name := key.(string)
				switch field {
				case "POSITIONS":
					i, err := strconv.Atoi(name)
					if err != nil || i < 0 || i >= maxLayoutTracks || strconv.Itoa(i) != name {
						return errors.New("release review position keys must be canonical integers from 0 to 999")
					}
				case "ATTRIBUTE-IDS", "ATTRIBUTE-VALUES", "ATTRIBUTE-CREDITS":
					// These are case-sensitive map keys, not struct field names.
				default:
					name = strings.Map(func(r rune) rune {
						smallest := r
						for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
							if next < smallest {
								smallest = next
							}
						}
						return smallest
					}, name)
					next = name
				}
				if seen[name] {
					return errors.New("release review contains duplicate fields or position keys")
				}
				seen[name] = true
			}
			if err := value(next, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	if err := value("", 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("release review has trailing data")
	}
	return nil
}
