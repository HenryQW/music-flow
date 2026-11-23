package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

var rawMessageType = reflect.TypeOf(json.RawMessage{})

// Reject duplicates before encoding/json can merge them on a typed rewrite.
// Struct keys follow encoding/json's case-insensitive matching; actual map
// keys are case sensitive. Opaque raw messages must also survive byte-for-byte.
func checkEditionRawEvidence(raw []byte, typ reflect.Type, depth int) error {
	if depth > 100 {
		return fmt.Errorf("%w: excessively nested record", ErrEditionUnsupported)
	}
	for typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ == rawMessageType {
		encoded, err := json.Marshal(json.RawMessage(raw))
		if err != nil || !bytes.Equal(raw, encoded) {
			return fmt.Errorf("%w: raw evidence would be rewritten", ErrEditionUnsupported)
		}
		typ = nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	tok, err := d.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			keyToken, err := d.Token()
			if err != nil {
				return err
			}
			name := keyToken.(string)
			key := name
			if typ != nil && typ.Kind() == reflect.Map {
				switch k := typ.Key(); k.Kind() {
				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
					if n, err := strconv.ParseInt(name, 10, k.Bits()); err == nil {
						key = strconv.FormatInt(n, 10)
					}
				case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
					if n, err := strconv.ParseUint(name, 10, k.Bits()); err == nil {
						key = strconv.FormatUint(n, 10)
					}
				}
			}
			if typ != nil && typ.Kind() == reflect.Struct {
				key = strings.Map(func(r rune) rune {
					smallest := r
					for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
						if next < smallest {
							smallest = next
						}
					}
					return smallest
				}, name)
			}
			if seen[key] {
				return fmt.Errorf("%w: duplicate field %q", ErrEditionUnsupported, name)
			}
			seen[key] = true
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			var child reflect.Type
			if typ != nil {
				switch typ.Kind() {
				case reflect.Map:
					child = typ.Elem()
				case reflect.Struct:
					for _, f := range reflect.VisibleFields(typ) {
						if !f.IsExported() {
							continue
						}
						tag := strings.Split(f.Tag.Get("json"), ",")[0]
						if tag == "-" {
							continue
						}
						if tag == "" {
							tag = f.Name
						}
						if strings.EqualFold(tag, name) {
							child = f.Type
							break
						}
					}
				}
			}
			if err = checkEditionRawEvidence(value, child, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	case json.Delim('['):
		var child reflect.Type
		if typ != nil && (typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array) {
			child = typ.Elem()
		}
		for d.More() {
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			if err = checkEditionRawEvidence(value, child, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	default:
		return nil
	}
}
