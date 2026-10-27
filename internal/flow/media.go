package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.senan.xyz/taglib"
)

type Metadata struct {
	Tags        map[string][]string
	Artwork     []byte
	Lyrics      string
	TimedLyrics bool
}
type Profile struct {
	Format        string
	Bitrate, Rate int
}

// Settings and approvals store profile indexes. Append new profiles; never
// reorder or change an existing entry. Every profile is stereo.
var Profiles = []Profile{{"m4a", 192, 44100}, {"mp3", 192, 44100}, {"m4a", 256, 48000}, {"m4a", 128, 44100}, {"m4a", 256, 44100}, {"mp3", 256, 44100}, {"mp3", 320, 44100}}

// Codec names the encoded audio of a profile's container format.
func (p Profile) Codec() string {
	if p.Format == "mp3" {
		return "MP3"
	}
	return "AAC"
}

// Summary is the neutral label shown wherever a profile is chosen or recorded.
func (p Profile) Summary() string {
	return fmt.Sprintf("%s · %d kbps · %s kHz", p.Codec(), p.Bitrate, strconv.FormatFloat(float64(p.Rate)/1000, 'f', -1, 64))
}

// AAC means Advanced Audio Coding. MP3 is the MPEG Layer III audio format.
var Core = []string{"TITLE", "ARTIST", "ALBUM", "ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"}

func (m Metadata) Value(k string) string { return strings.Join(m.Tags[k], "\n") }
func (m Metadata) Validate() error {
	for _, k := range Core {
		if strings.TrimSpace(m.Value(k)) == "" {
			return fmt.Errorf("%s is required", k)
		}
	}
	for _, k := range []string{"DISCNUMBER", "TRACKNUMBER"} {
		parts := strings.Split(m.Value(k), "/")
		if len(parts) > 2 {
			return fmt.Errorf("%s must be a position or position/total", k)
		}
		n, e := strconv.Atoi(parts[0])
		if e != nil || n < 1 || n > 9999 {
			return fmt.Errorf("%s must be between 1 and 9999", k)
		}
		if len(parts) == 2 {
			total, e := strconv.Atoi(parts[1])
			if e != nil || total < n || total > 9999 {
				return fmt.Errorf("%s total must include the position", k)
			}
		}
	}
	return validateTags(m.Tags)
}
func validateTags(tags map[string][]string) error {
	if len(tags) > 256 {
		return errors.New("too many metadata fields")
	}
	for k, vs := range tags {
		if len(k) > 128 || len(vs) > 64 {
			return errors.New("metadata field exceeds limits")
		}
		for _, v := range append([]string{k}, vs...) {
			if len(v) > 65536 || strings.IndexFunc(v, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' }) >= 0 {
				return fmt.Errorf("unsupported control character or length in %s", k)
			}
		}
	}
	return nil
}
func (m Metadata) Warnings() string {
	var missing []string
	for _, k := range []string{"GENRE", "DATE", "LYRICS"} {
		if m.Value(k) == "" {
			missing = append(missing, strings.ToLower(k))
		}
	}
	if len(m.Artwork) == 0 {
		missing = append(missing, "artwork")
	}
	if len(missing) == 0 {
		return "No optional fields are missing. Provider and language checks have not run."
	}
	return "Optional fields missing: " + strings.Join(missing, ", ") + ". Provider and language checks have not run."
}

type audioInfo struct {
	Codec, Profile string
	Rate, Channels int
	Duration       float64
}

// Tool output is bounded even if the child fails repeatedly.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len() < 8192 {
		keep := min(n, 8192-b.Len())
		_, _ = b.Buffer.Write(p[:keep])
	}
	return n, nil
}
func tool(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out limitedBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s failed: %w: %s", name, err, strings.TrimSpace(out.String()))
	}
	return out.Bytes(), nil
}
func inspect(ctx context.Context, p string) (audioInfo, error) {
	b, e := tool(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,mp3,flac", "-show_entries", "stream=codec_name,codec_type,profile,sample_rate,channels:stream_disposition=attached_pic:format=duration", "-of", "json", p)
	if e != nil {
		return audioInfo{}, e
	}
	var data struct {
		Streams []struct {
			CodecName   string `json:"codec_name"`
			CodecType   string `json:"codec_type"`
			Profile     string
			SampleRate  string `json:"sample_rate"`
			Channels    int
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			}
		}
		Format struct{ Duration string }
	}
	if e = json.Unmarshal(b, &data); e != nil {
		return audioInfo{}, fmt.Errorf("invalid or oversized audio inspection: %w", e)
	}
	var info audioInfo
	count := 0
	for _, s := range data.Streams {
		if s.CodecType == "audio" {
			count++
			info.Codec = s.CodecName
			info.Profile = s.Profile
			info.Rate, _ = strconv.Atoi(s.SampleRate)
			info.Channels = s.Channels
		} else if s.CodecType != "video" || s.Disposition.AttachedPic != 1 {
			return info, errors.New("only audio and attached artwork are supported")
		}
	}
	info.Duration, _ = strconv.ParseFloat(data.Format.Duration, 64)
	if count != 1 || info.Duration <= 0 || info.Duration > 14400 || info.Channels < 1 || info.Channels > 8 {
		return info, errors.New("expected one audio stream, at most four hours and eight channels")
	}
	if info.Codec != "aac" && info.Codec != "mp3" && info.Codec != "flac" && info.Codec != "alac" {
		return info, errors.New("supported source codecs: AAC, MP3, FLAC and ALAC")
	}
	return info, nil
}
func compatible(i audioInfo) bool {
	return (i.Codec == "mp3" || (i.Codec == "aac" && i.Profile == "LC")) && i.Channels <= 2 && (i.Rate == 44100 || i.Rate == 48000)
}
func encodedHash(ctx context.Context, p string) (string, error) {
	b, e := tool(ctx, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe", "-i", p, "-map", "0:a:0", "-c:a", "copy", "-f", "hash", "-hash", "sha256", "-")
	return strings.TrimSpace(string(b)), e
}
func readMetadata(p string) (Metadata, error) {
	tags, e := taglib.ReadTags(p)
	if e != nil {
		return Metadata{}, e
	}
	if e = validateTags(tags); e != nil {
		return Metadata{}, e
	}
	art, e := taglib.ReadImage(p)
	if e != nil {
		return Metadata{}, e
	}
	if len(art) > 2<<20 {
		return Metadata{}, errors.New("artwork exceeds 2 MiB")
	}
	raw := strings.Join(tags["LYRICS"], "\n")
	plain, timed := plainLyrics(raw)
	if timed {
		tags["LYRICS"] = []string{plain}
	}
	return Metadata{Tags: tags, Artwork: art, Lyrics: raw, TimedLyrics: timed}, nil
}

var lyricTime = regexp.MustCompile(`^(?:\[[0-9]+:[0-5][0-9](?:[.:][0-9]{1,3})?\])+`)
var lyricInfo = regexp.MustCompile(`^\[(?:ar|al|ti|by|offset|length|re|ve):[^\r\n]*\]$`)

// Only a complete timed lyric selection is treated as an LRC sidecar.
// LRC is the time-stamped lyric file format. Unknown text remains plain text.
func plainLyrics(raw string) (string, bool) {
	var lines []string
	timed := false
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if line == "" || lyricInfo.MatchString(line) {
			continue
		}
		stamp := lyricTime.FindString(line)
		if stamp == "" {
			return raw, false
		}
		timed = true
		lines = append(lines, strings.TrimPrefix(line, stamp))
	}
	return strings.Join(lines, "\n"), timed
}
func (m Metadata) LyricSidecar() (string, string) {
	if m.TimedLyrics {
		return m.Lyrics, ".lrc"
	}
	return m.Value("LYRICS"), ".txt"
}

func digest(r io.Reader) (string, error) {
	h := sha256.New()
	_, e := io.Copy(h, r)
	return hex.EncodeToString(h.Sum(nil)), e
}
func fileHash(p string) (string, error) {
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	return digest(f)
}

// renderAudio returns the validated staged file and a short description of
// how its audio was produced, for the job history.
func renderAudio(ctx context.Context, src, dir string, m Metadata, p Profile) (string, string, error) {
	info, e := inspect(ctx, src)
	if e != nil {
		return "", "", e
	}
	ext := p.Format
	if compatible(info) {
		if info.Codec == "mp3" {
			ext = "mp3"
		} else {
			ext = "m4a"
		}
	}
	dest := filepath.Join(dir, "audio."+ext)
	args := []string{"-v", "error", "-xerror", "-nostdin", "-threads", "1", "-protocol_whitelist", "file,pipe", "-i", src, "-map", "0:a:0", "-map_metadata", "-1"}
	if compatible(info) {
		args = append(args, "-c:a", "copy")
	} else {
		codec := "aac"
		if ext == "mp3" {
			codec = "libmp3lame"
		}
		args = append(args, "-c:a", codec, "-b:a", strconv.Itoa(p.Bitrate)+"k", "-ar", strconv.Itoa(p.Rate), "-ac", "2", "-threads", "1")
	}
	args = append(args, "-n", dest)
	if _, e = tool(ctx, "ffmpeg", args...); e != nil {
		return "", "", e
	}
	before, e := encodedHash(ctx, dest)
	if e != nil {
		return "", "", e
	}
	if compatible(info) {
		original, e := encodedHash(ctx, src)
		if e != nil {
			return "", "", e
		}
		if before != original {
			return "", "", errors.New("compatible encoded audio changed")
		}
	}
	if e = taglib.WriteTags(dest, m.Tags, taglib.Clear); e != nil {
		return "", "", e
	}
	if len(m.Artwork) > 0 {
		if e = taglib.WriteImage(dest, m.Artwork); e != nil {
			return "", "", e
		}
	}
	after, e := encodedHash(ctx, dest)
	if e != nil {
		return "", "", e
	}
	if before != after {
		return "", "", errors.New("tag writing changed encoded audio")
	}
	got, e := readMetadata(dest)
	if e != nil {
		return "", "", e
	}
	for k, v := range m.Tags {
		if !reflect.DeepEqual(got.Tags[k], v) {
			return "", "", fmt.Errorf("tag validation failed for %s", k)
		}
	}
	if !bytes.Equal(got.Artwork, m.Artwork) {
		return "", "", errors.New("artwork validation failed")
	}
	output, e := inspect(ctx, dest)
	if e != nil {
		return "", "", e
	}
	delta := output.Duration - info.Duration
	if delta < -0.15 || delta > 0.15 || !compatible(output) {
		return "", "", errors.New("output duration or audio profile validation failed")
	}
	if _, e = tool(ctx, "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-protocol_whitelist", "file,pipe", "-i", dest, "-map", "0:a:0", "-f", "null", "-"); e != nil {
		return "", "", e
	}
	if compatible(info) {
		return dest, fmt.Sprintf("kept the compatible %s source audio without encoding again", strings.ToUpper(info.Codec)), nil
	}
	return dest, fmt.Sprintf("encoded %s source audio as %s, stereo", strings.ToUpper(info.Codec), p.Summary()), nil
}
