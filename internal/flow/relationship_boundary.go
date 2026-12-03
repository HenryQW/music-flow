package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Check the wire structure before decoding typed targets. In particular, JSON
// object merging must not hide qualifiers or combine two incomplete targets.
// Only the recording and its directly related works can contain relation lists.
func checkRecordingRelationships(body []byte) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	count := 0
	var value func(string, int) error
	value = func(kind string, depth int) error {
		if depth > 16 {
			return errors.New("recording relationship response exceeds supported nesting")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		if kind == "empty-relations" {
			if token != nil {
				return errors.New("recording response has an unsupported deeper relationship list")
			}
			return nil
		}
		switch token {
		case json.Delim('{'):
			names := []string{"relations"}
			switch kind {
			case "qualifiers":
				names = nil // Map keys are decoded strings, not case-folded struct fields.
			case "recording", "work", "deep-work":
				names = append(names, "id", "title")
			case "artist":
				names = append(names, "id", "name")
			case "direct", "work-relation":
				names = append(names, "type", "type-id", "direction", "target-type", "source-credit", "target-credit", "attributes", "attribute-ids", "attribute-values", "attribute-credits", "begin", "end", "ended", "ordering-key", "artist", "work")
			}
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name := key.(string)
				if kind == "qualifiers" {
					if seen[name] {
						return errors.New("recording relationships have a repeated qualifier map key")
					}
					seen[name] = true
				}
				for _, modeled := range names {
					if strings.EqualFold(name, modeled) {
						name = modeled
						if seen[name] {
							return fmt.Errorf("recording relationships have a repeated %s field", name)
						}
						seen[name] = true
						break
					}
				}
				next := "other"
				if name == "relations" && kind != "qualifiers" {
					switch kind {
					case "recording":
						next = "direct-list"
					case "work":
						next = "work-list"
					case "deep-work":
						next = "empty-relations"
					default:
						return errors.New("recording response has an unsupported deeper relationship list")
					}
				} else if kind == "direct" || kind == "work-relation" {
					if name == "attribute-ids" || name == "attribute-values" || name == "attribute-credits" {
						next = "qualifiers"
					} else if name == "artist" {
						next = "artist"
					} else if name == "work" && kind == "direct" {
						next = "work"
					} else if name == "work" {
						// Validate the target fields, but do not permit its relations.
						next = "deep-work"
					}
				}
				if err := value(next, depth+1); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case json.Delim('['):
			next := "other"
			if kind == "direct-list" {
				next = "direct"
			} else if kind == "work-list" {
				next = "work-relation"
			}
			for d.More() {
				if next != "other" {
					count++
					if count > 256 {
						return errors.New("recording response exceeds 256 direct recording/work relationships")
					}
				}
				if err := value(next, depth+1); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		}
		return nil
	}
	if err := value("recording", 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("recording response has unreadable trailing data")
	}
	return nil
}
