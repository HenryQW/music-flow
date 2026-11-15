package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const LidarrBodyLimit = 1 << 20

// LidarrReport contains only interpreted evidence. Tracks and trackFiles are
// independent arrays in the pinned builder; positions cannot join them.
type LidarrReport struct {
	Event               string
	AlbumID             int64
	ReleaseGroup, Album string
	Upgrade             bool
	Files               []LidarrFile
}
type LidarrFile struct {
	ID   int64
	Path string
}

// LidarrPrefix validates a configured POSIX prefix without cleaning it first.
func LidarrPrefix(prefix string) error { return lidarrPath(prefix) }

func lidarrPath(p string) error {
	if !utf8.ValidString(p) || len(p) > 4096 || !strings.HasPrefix(p, "/") || p == "/" || path.Clean(p) != p {
		return errors.New("path must be clean, absolute, non-root Unicode text, at most 4096 bytes")
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\\' || r == ':' || r == utf8.RuneError {
			return errors.New("path contains an unsafe character")
		}
	}
	for _, part := range strings.Split(p[1:], "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || len(part) > 255 {
			return errors.New("path contains a hidden, empty, oversized or unsafe component")
		}
	}
	return nil
}

// encoding/json replaces unpaired UTF-16 surrogates. Refuse them before decoding
// so strings cannot silently change into different text.
func validJSONUnicode(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if i >= len(b) {
			return false
		}
		if b[i] != 'u' {
			continue
		}
		if i+4 >= len(b) {
			return false
		}
		n, e := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		if n >= 0xd800 && n <= 0xdbff {
			if i+6 >= len(b) || b[i+1] != '\\' || b[i+2] != 'u' {
				return false
			}
			low, e := strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
			if e != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

// Read a bounded JSON tree, rejecting duplicate keys (including case aliases)
// even in discarded fields. No address or downloader field leaves this parser.
func lidarrValue(d *json.Decoder, depth int, tokens *int) (any, error) {
	*tokens++
	if depth > 12 || *tokens > 50000 {
		return nil, errors.New("notification nesting or value limit exceeded")
	}
	t, e := d.Token()
	if e != nil {
		return nil, errors.New("invalid notification JSON")
	}
	switch v := t.(type) {
	case string:
		if len(v) > 8192 {
			return nil, errors.New("notification field exceeds 8192 bytes")
		}
	case json.Delim:
		switch v {
		case '{':
			obj := map[string]any{}
			for d.More() {
				key, e := d.Token()
				k, ok := key.(string)
				if e != nil || !ok || len(k) > 64 || len(obj) == 64 {
					return nil, errors.New("duplicate or oversized notification keys")
				}
				for existing := range obj {
					if strings.EqualFold(existing, k) {
						return nil, errors.New("duplicate notification keys")
					}
				}
				value, e := lidarrValue(d, depth+1, tokens)
				if e != nil {
					return nil, e
				}
				obj[k] = value
			}
			if end, e := d.Token(); e != nil || end != json.Delim('}') {
				return nil, errors.New("invalid notification object")
			}
			return obj, nil
		case '[':
			var values []any
			for d.More() {
				if len(values) == 512 {
					return nil, errors.New("notification array exceeds 512 entries")
				}
				value, e := lidarrValue(d, depth+1, tokens)
				if e != nil {
					return nil, e
				}
				values = append(values, value)
			}
			if end, e := d.Token(); e != nil || end != json.Delim(']') {
				return nil, errors.New("invalid notification array")
			}
			return values, nil
		default:
			return nil, errors.New("invalid notification delimiter")
		}
	}
	return t, nil
}

func lidarrID(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	id, e := n.Int64()
	return id, e == nil && id > 0 && id <= 2147483647
}

func ParseLidarr(body []byte) (LidarrReport, error) {
	var report LidarrReport
	if len(body) > LidarrBodyLimit || !validJSONUnicode(body) {
		return report, errors.New("notification body is too large or is not valid Unicode")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	tokens := 0
	value, e := lidarrValue(d, 0, &tokens)
	if e != nil {
		return report, e
	}
	if _, e = d.Token(); e != io.EOF {
		return report, errors.New("notification must contain one JSON value")
	}
	root, ok := value.(map[string]any)
	if !ok {
		return report, errors.New("notification must be an object")
	}
	report.Event, _ = root["eventType"].(string)
	if report.Event == "Test" {
		return report, nil
	}
	if report.Event != "Download" {
		return report, errors.New("only Test and Download notifications are supported")
	}
	album, ok := root["album"].(map[string]any)
	if !ok {
		return report, errors.New("Download requires an album object")
	}
	if report.AlbumID, ok = lidarrID(album["id"]); !ok {
		return report, errors.New("album id must be a positive 32-bit integer")
	}
	// The pinned model uses a nullable string, not a required identifier.
	// Its serializer omits null. Empty and all-zero values establish no group.
	if value := album["mbId"]; value != nil {
		report.ReleaseGroup, ok = value.(string)
		report.ReleaseGroup = strings.ToLower(report.ReleaseGroup)
		if !ok || (report.ReleaseGroup != "" && !mbid.MatchString(report.ReleaseGroup)) {
			return report, errors.New("album mbId must be absent or a hyphenated release-group identifier")
		}
		if report.ReleaseGroup == "00000000-0000-0000-0000-000000000000" {
			report.ReleaseGroup = ""
		}
	}
	if title, exists := album["title"]; exists {
		if report.Album, ok = title.(string); !ok || len(report.Album) > 512 {
			return report, errors.New("album title must be text of at most 512 bytes")
		}
	}
	if report.Upgrade, ok = root["isUpgrade"].(bool); !ok {
		return report, errors.New("Download requires a boolean isUpgrade")
	}
	files, ok := root["trackFiles"].([]any)
	if !ok || len(files) == 0 || len(files) > 256 {
		return report, errors.New("Download requires 1 to 256 trackFiles")
	}
	ids, paths := map[int64]bool{}, map[string]bool{}
	for _, value := range files {
		file, ok := value.(map[string]any)
		if !ok {
			return report, errors.New("trackFiles entries must be objects")
		}
		id, ok := lidarrID(file["id"])
		if !ok || ids[id] {
			return report, errors.New("trackFiles ids must be unique positive 32-bit integers")
		}
		p, ok := file["path"].(string)
		if !ok || paths[p] {
			return report, errors.New("trackFiles paths must be unique text")
		}
		if e = lidarrPath(p); e != nil {
			return report, fmt.Errorf("invalid trackFiles path: %w", e)
		}
		ids[id], paths[p] = true, true
		report.Files = append(report.Files, LidarrFile{ID: id, Path: p})
	}
	return report, nil
}
