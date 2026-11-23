package flow

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Match supported album shapes. The supplied URL is never fetched.
var albumShareLink = regexp.MustCompile(`^https://music\.apple\.com/([a-z]{2})/album/(?:([^/?#]+)/)?([1-9][0-9]*)(?:\?i=([1-9][0-9]*)(?:&uo=4)?|\?uo=4)?$`)

// A slug can contain letters and numbers in any script. Reject escaped ASCII,
// including separators, so an encoded delimiter cannot change the path shape.
func validAlbumSlug(raw string) bool {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '%':
			if i+2 >= len(raw) {
				return false
			}
			b, err := strconv.ParseUint(raw[i+1:i+3], 16, 8)
			if err != nil || b < 128 {
				return false
			}
			i += 2
		case c >= 128, c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
		default:
			return false
		}
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(decoded) {
		return false
	}
	for _, r := range decoded {
		if r != '-' && !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) {
			return false
		}
	}
	return true
}

func ParseAppleAlbumInput(raw, store string) (string, error) {
	if len(raw) > 2048 {
		return "", errors.New("album link or collection identifier is too long")
	}
	if _, err := ParseCollectionID(raw); err == nil {
		return raw, nil
	}
	parts := albumShareLink.FindStringSubmatch(raw)
	if parts == nil || (parts[2] != "" && !validAlbumSlug(parts[2])) {
		return "", errors.New("enter a canonical collection number or a supported HTTPS Apple Music album link")
	}
	if strings.ToUpper(parts[1]) != store {
		return "", errors.New("the album link storefront must match the selected storefront")
	}
	if _, err := ParseCollectionID(parts[3]); err != nil {
		return "", errors.New("the album link must have a positive canonical album identifier within the supported range")
	}
	if parts[4] != "" {
		if _, err := ParseCollectionID(parts[4]); err != nil {
			return "", errors.New("the album link song identifier must be positive and canonical within the supported range")
		}
	}
	return parts[3], nil
}
