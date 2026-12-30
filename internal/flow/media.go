package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"go.senan.xyz/taglib"
)

const maxArchiveArtworkBytes = 2 << 20

// A cover in a source file goes unchanged into the listening copy. One FLAC
// picture holds at most 16 MiB. Players must decode every pixel.
const (
	maxSourceArtworkBytes  = 16 << 20
	maxSourceArtworkPixels = 50_000_000
)

type Metadata struct {
	Tags          map[string][]string
	ArtworkSHA256 string            `json:",omitempty"`
	ArtworkBytes  int               `json:",omitempty"`
	CoverArt      *SelectedCoverArt `json:",omitempty"`
	Lyrics        string
	TimedLyrics   bool
	LRCLIBLyrics  *LRCLIBLyricEvidence `json:",omitempty"`
	LyricRanking  *LyricRanking        `json:",omitempty"`
	// Verified holds the explicit verification of each identifier tag that
	// listening copies may carry; other identifier tags stay saved but are
	// omitted from output.
	Verified map[string]Verification `json:",omitempty"`
	// Designated records an explicit identifier or uncertain decision for an
	// otherwise unrecognized exact raw key. It never changes imported tags.
	Designated map[string]string `json:",omitempty"`
	// LyricContentProtected records an approval under content-aware tag rules.
	// Missing on older snapshots: formerly filtered lyric descriptions need review.
	LyricContentProtected bool `json:",omitempty"`
}

type Profile struct {
	Format                  string
	Bitrate, Rate, Channels int
}

// Settings and approvals store profile indexes. Append new profiles; never
// reorder or change the encoding settings of an existing entry.
var Profiles = []Profile{{"m4a", 192, 44100, 2}, {"mp3", 192, 44100, 2}, {"m4a", 256, 48000, 2}, {"m4a", 128, 44100, 2}, {"m4a", 256, 44100, 2}, {"mp3", 256, 44100, 2}, {"mp3", 320, 44100, 2}, {"m4a", 192, 44100, 1}}

// Codec names the encoded audio of a profile's container format.
func (p Profile) Codec() string {
	if p.Format == "mp3" {
		return "MP3"
	}
	return "AAC"
}

// Summary is the neutral label shown wherever a profile is chosen or recorded.
func (p Profile) Summary() string {
	channels := "stereo"
	if p.Channels == 1 {
		channels = "mono"
	}
	return fmt.Sprintf("%s · %d kbps · %s kHz · %s", p.Codec(), p.Bitrate, strconv.FormatFloat(float64(p.Rate)/1000, 'f', -1, 64), channels)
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

// MissingOptionalFields reports the optional fields absent from this snapshot.
func (m Metadata) MissingOptionalFields() []string {
	var missing []string
	for _, k := range []string{"GENRE", "DATE", "LYRICS"} {
		if strings.TrimSpace(m.Value(k)) == "" {
			missing = append(missing, strings.ToLower(k))
		}
	}
	if m.ArtworkBytes == 0 {
		missing = append(missing, "artwork")
	}
	return missing
}

func (m Metadata) Warnings() string {
	missing := m.MissingOptionalFields()
	w := "No optional fields are missing. This warning does not establish provider or language eligibility."
	if len(missing) > 0 {
		w = "Optional fields missing: " + strings.Join(missing, ", ") + ". This warning does not establish provider or language eligibility."
	}
	if u := m.Unverified(); u != nil {
		w += " Identifiers without verification are omitted from the listening copy: " + strings.Join(u, ", ") + "."
	}
	if f := fingerprints(m.Tags); f != nil {
		w += " Audio fingerprint tags are never written to the listening copy: " + strings.Join(f, ", ") + "."
	}
	w += " Unrecognized fields may contain identifiers; detection is not exhaustive. Review the outgoing optional tags before approval."
	return w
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

// toolFileLimit caps each file a media tool writes. Sources are at most
// 512 MiB, so a valid output stays well below it.
const toolFileLimit = 1 << 30

// tool runs a media tool without a shell. prlimit sets the limits and then
// replaces itself with the tool, so the limits apply before the tool starts:
// no core dumps, and no written file over toolFileLimit. Memory and CPU are
// limited by the container. The result is only standard output: a tool can
// succeed and still write warnings, for example about a damaged cover.
func tool(ctx context.Context, name string, args ...string) ([]byte, error) {
	var out limitedBuffer
	if err := toolTo(ctx, &out, name, args...); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// toolTo is tool with a writer for the standard output.
func toolTo(ctx context.Context, stdout io.Writer, name string, args ...string) error {
	var problem limitedBuffer
	if err := runTool(ctx, stdout, &problem, name, args...); err != nil {
		return fmt.Errorf("%s failed: %w: %s", name, err, strings.TrimSpace(problem.String()))
	}
	return nil
}

func runTool(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	limited := append([]string{"--core=0", fmt.Sprintf("--fsize=%d", toolFileLimit), "--", name}, args...)
	cmd := exec.CommandContext(ctx, "/usr/bin/prlimit", limited...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}

// FFmpeg decodes covers while it opens a file, also when only audio is mapped.
// This input option stops it before it allocates a picture that is too large.
var maxPixels = strconv.Itoa(maxSourceArtworkPixels)

func inspect(ctx context.Context, p string) (audioInfo, error) {
	b, e := tool(ctx, "ffprobe", "-v", "error", "-max_pixels", maxPixels, "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,mp3,flac,wav", "-show_entries", "stream=codec_name,codec_type,profile,sample_rate,channels:stream_disposition=attached_pic:format=duration,format_name", "-of", "json", p)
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
		Format struct {
			Duration string
			Name     string `json:"format_name"`
		}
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
	if data.Format.Name == "wav" {
		if info.Codec != "pcm_s16le" && info.Codec != "pcm_s24le" {
			return info, fmt.Errorf("unsupported WAV codec %q; only pcm_s16le and pcm_s24le are supported", info.Codec)
		}
	} else if info.Codec != "aac" && info.Codec != "mp3" && info.Codec != "flac" && info.Codec != "alac" {
		return info, errors.New("supported source codecs: AAC, MP3, FLAC, ALAC and 16/24-bit PCM WAV")
	}
	return info, nil
}
func compatible(i audioInfo) bool {
	return (i.Codec == "mp3" || (i.Codec == "aac" && i.Profile == "LC")) && i.Channels <= 2 && (i.Rate == 44100 || i.Rate == 48000)
}
func encodedHash(ctx context.Context, p string) (string, error) {
	b, e := tool(ctx, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe", "-max_pixels", maxPixels, "-i", p, "-map", "0:a:0", "-c:a", "copy", "-f", "hash", "-hash", "sha256", "-")
	return strings.TrimSpace(string(b)), e
}

var chromaprintText = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// chromaprint computes the fingerprint of the first two minutes of audio,
// the fpcalc default, with FFmpeg's Chromaprint muxer. The muxer takes at
// most two channels, so the audio is mixed to mono, which Chromaprint uses,
// with FFmpeg's default matrix. Input is limited to a
// local file in the scanned container formats, so a crafted file cannot make
// FFmpeg open a playlist, another file or the network; fpcalc has no such
// limit. FFmpeg writes the fingerprint to standard output, never to a file or
// logs.
func chromaprint(ctx context.Context, src string) (string, error) {
	var out bytes.Buffer
	compute := func(onError ...string) error {
		out.Reset()
		args := append([]string{"-v", "error", "-nostdin", "-threads", "1", "-protocol_whitelist", "file", "-format_whitelist", "mov,mp3,flac,wav", "-max_pixels", maxPixels}, onError...)
		return toolTo(ctx, &out, "ffmpeg", append(args, "-t", "120", "-i", src, "-map", "0:a:0", "-ac", "1", "-f", "chromaprint", "-fp_format", "base64", "pipe:1")...)
	}
	if e := compute("-xerror"); e != nil {
		if intact, _ := intactFLAC(ctx, src); !intact {
			return "", e
		}
		if e = compute(tolerateErrors...); e != nil {
			return "", e
		}
	}
	b := out.Bytes()
	if len(b) > 65536 || !chromaprintText.Match(b) {
		return "", errors.New("the audio fingerprint could not be computed")
	}
	// The compressed form starts with the algorithm and a 24-bit item count.
	raw, e := base64.RawURLEncoding.DecodeString(string(b))
	if e != nil || len(raw) < 4 || raw[1]|raw[2]|raw[3] == 0 {
		return "", errors.New("the audio is too short to fingerprint; nothing was sent")
	}
	return string(b), nil
}
func readMetadata(p string) (Metadata, error) {
	return readMetadataContext(context.Background(), p)
}

// tagLibError is a failure that TagLib gives no cause for.
type tagLibError struct{ error }

func (e tagLibError) Unwrap() error { return e.error }

func readMetadataContext(ctx context.Context, p string) (Metadata, error) {
	tags, e := taglib.ReadTags(p)
	if e != nil {
		return Metadata{}, tagLibError{e}
	}
	if e = validateTags(tags); e != nil {
		return Metadata{}, e
	}
	art, e := taglib.ReadImage(p)
	if e != nil {
		return Metadata{}, tagLibError{e}
	}
	if e = checkSourceArtwork(ctx, art); e != nil {
		return Metadata{}, e
	}
	raw := strings.Join(tags["LYRICS"], "\n")
	plain, timed := plainLyrics(raw)
	if timed {
		tags["LYRICS"] = []string{plain}
	}
	return Metadata{Tags: tags, ArtworkSHA256: artworkHash(art), ArtworkBytes: len(art), Lyrics: raw, TimedLyrics: timed}, nil
}

func checkSourceArtwork(ctx context.Context, art []byte) error {
	if len(art) == 0 {
		return nil
	}
	if len(art) > maxSourceArtworkBytes {
		return fmt.Errorf("the cover has %d MiB; the limit is %d MiB. Embed a smaller cover in the source file", (len(art)+1<<20-1)>>20, maxSourceArtworkBytes>>20)
	}
	if size, _, e := image.DecodeConfig(bytes.NewReader(art)); e != nil {
		return checkOtherArtwork(ctx, art)
	} else if int64(size.Width)*int64(size.Height) > maxSourceArtworkPixels {
		return fmt.Errorf("the cover has %d x %d pixels; the limit is %d million pixels. Embed a smaller cover in the source file", size.Width, size.Height, maxSourceArtworkPixels/1_000_000)
	}
	return nil
}

// checkOtherArtwork asks FFmpeg for the size of a cover that is no JPEG or PNG
// file. FFmpeg gives no size above the limit. It gets the picture as a file,
// because it cannot read a TIFF picture from a pipe.
func checkOtherArtwork(ctx context.Context, art []byte) error {
	f, e := os.CreateTemp("", "cover-")
	if e != nil {
		return fmt.Errorf("cannot check the size of the cover: %w", withoutPath(e))
	}
	defer os.Remove(f.Name())
	_, e = f.Write(art)
	if e = errors.Join(e, f.Close()); e != nil {
		return fmt.Errorf("cannot check the size of the cover: %w", withoutPath(e))
	}
	probe, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out, problem limitedBuffer
	e = runTool(probe, &out, &problem, "ffprobe", "-v", "error", "-max_pixels", maxPixels, "-protocol_whitelist", "file",
		"-format_whitelist", "bmp_pipe,gif,gif_pipe,j2k_pipe,jpeg_pipe,png_pipe,tiff_pipe,webp_pipe",
		"-select_streams", "v:0", "-show_entries", "stream=width,height", "-of", "csv=p=0", f.Name())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e != nil {
		e = fmt.Errorf("%w: %s", e, strings.ReplaceAll(strings.TrimSpace(problem.String()), f.Name(), "the cover"))
	}
	if e != nil && checkFailed(e) {
		return fmt.Errorf("the check of the cover did not finish: %w", e)
	}
	if strings.Contains(problem.String(), "exceeds specified max pixel count") {
		return fmt.Errorf("the cover has more than %d million pixels. Embed a smaller cover in the source file", maxSourceArtworkPixels/1_000_000)
	}
	var width, height int
	if _, scanErr := fmt.Sscanf(out.String(), "%d,%d", &width, &height); e != nil || scanErr != nil || width < 1 || height < 1 {
		return errors.New("Music Flow cannot read the embedded cover. The picture is damaged, or it has a format that is not supported, such as animated WebP, ICO, TGA, PPM, arithmetic JPEG, SVG or HEIC. Embed a normal JPEG or PNG cover in the source file")
	}
	return nil
}

// checkFailed reports a check that a stop, a missing tool or a system error
// ended. Such an error says nothing about the checked file.
func checkFailed(e error) bool {
	var errno syscall.Errno
	if errors.As(e, &errno) || errors.Is(e, exec.ErrNotFound) || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return true
	}
	// FFmpeg shows a system error only as text.
	text := strings.ToLower(e.Error())
	for _, system := range []syscall.Errno{syscall.ENOMEM, syscall.EIO, syscall.EMFILE, syscall.ENFILE, syscall.ENOSPC, syscall.EAGAIN, syscall.ESTALE, syscall.EACCES, syscall.EPERM, syscall.ENOENT} {
		if strings.Contains(text, system.Error()) {
			return true
		}
	}
	// prlimit and a shell return 125 to 127 when they cannot start a tool.
	var exit *exec.ExitError
	return errors.As(e, &exit) && (!exit.Exited() || exit.ExitCode() >= 125)
}

func artworkHash(art []byte) string {
	if len(art) == 0 {
		return ""
	}
	h := sha256.Sum256(art)
	return hex.EncodeToString(h[:])
}

var lyricTime = regexp.MustCompile(`^(?:\[[0-9]+:[0-5][0-9](?:[.:][0-9]{1,3})?\])+`)
var lyricInfo = regexp.MustCompile(`^\[(?:ar|al|ti|au|by|offset|length|re|ve|ver):[^\r\n]*\]$`)

// lyricHeader finds any header line, such as [tool:...]. Each program adds its
// own keys, so this holds only above the first time code. Below it, a line in
// brackets can be a part of the song. A key can have letters of any language,
// such as [歌名:...], and then often a wide colon.
var lyricHeader = regexp.MustCompile(`^\[[\p{L}#][\p{L}\p{M}\p{N}_-]{0,31}[:：][^\r\n]*\]$`)

// Only a complete timed lyric selection is treated as an LRC sidecar.
// LRC is the time-stamped lyric file format. Unknown text remains plain text.
func plainLyrics(raw string) (string, bool) {
	var lines []string
	timed := false
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n"), "\n") {
		if info := strings.TrimSpace(line); info == "" || lyricInfo.MatchString(info) || !timed && lyricHeader.MatchString(info) {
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

// digest is replaceable in tests to simulate a stalled filesystem read.
var digest = digestReader

func digestReader(r io.Reader) (string, error) {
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

// M4A stores these positions as integers, so leading zeros do not read back.
var m4aPositionKeys = map[string]bool{"TRACKNUMBER": true, "DISCNUMBER": true, "MOVEMENTNUMBER": true}

func samePositions(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		g, w := strings.Split(got[i], "/"), strings.Split(want[i], "/")
		if len(g) != len(w) {
			return false
		}
		for j := range w {
			a, e1 := strconv.Atoi(g[j])
			b, e2 := strconv.Atoi(w[j])
			if e1 != nil || e2 != nil || a != b {
				return false
			}
		}
	}
	return true
}

// renderAudio returns the validated staged file and a short description of
// how its audio was produced, for the job history.
func renderAudio(ctx context.Context, src, dir string, m Metadata, p Profile, selected ...[]byte) (string, string, error) {
	art, e := taglib.ReadImage(src)
	if e != nil {
		return "", "", e
	}
	if m.CoverArt != nil {
		if len(selected) != 1 {
			return "", "", safetyHold{errors.New("approved archive artwork is unavailable")}
		}
		art = selected[0]
	}
	if len(art) != m.ArtworkBytes || artworkHash(art) != m.ArtworkSHA256 {
		return "", "", safetyHold{errors.New("source artwork differs from the approved artwork")}
	}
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
	checkedMetadata := m
	if ext == "mp3" {
		checkedMetadata, e = m.mp3ReleaseTrackReadback()
		if e != nil {
			return "", "", e
		}
	}
	dest := filepath.Join(dir, "audio."+ext)
	partial := filepath.Join(dir, partialStage+ext)
	var promised *flacAudio
	var strict []string
	if info.Codec == "flac" {
		if promised, e = readFLACAudio(src); e != nil {
			return "", "", e
		}
		strict = checkFrames
	}
	encode := func(from string) error {
		args := append([]string{"-v", "error", "-xerror", "-nostdin", "-threads", "1", "-protocol_whitelist", "file,pipe", "-max_pixels", maxPixels}, strict...)
		// Without its metadata a chapter has no name, and FFmpeg then writes a
		// link to a chapter track that is not in the M4A file.
		args = append(args, "-i", from, "-map", "0:a:0", "-map_metadata", "-1", "-map_chapters", "-1")
		if compatible(info) {
			args = append(args, "-c:a", "copy")
		} else {
			codec := "aac"
			if ext == "mp3" {
				codec = "libmp3lame"
			}
			args = append(args, "-c:a", codec, "-b:a", strconv.Itoa(p.Bitrate)+"k", "-ar", strconv.Itoa(p.Rate), "-ac", strconv.Itoa(p.Channels), "-threads", "1")
		}
		args = append(args, "-n", partial)
		if promised == nil {
			return toolTo(ctx, io.Discard, "ffmpeg", args...)
		}
		// The same decoded audio goes into the copy and into the check.
		check := promised.check()
		if e := toolTo(ctx, check, "ffmpeg", append(args, check.output()...)...); e != nil {
			return e
		}
		if !check.complete() {
			return errFLACDamaged
		}
		return nil
	}
	e = encode(src)
	if e != nil && promised != nil && !errors.Is(e, errFLACDamaged) && ctx.Err() == nil {
		// The error can come from extra bytes after complete audio. A lossless
		// file without them must then pass the same strict step and check.
		if intact, checkErr := intactFLAC(ctx, src); checkErr == nil && !intact {
			e = errFLACDamaged
		} else if checkErr == nil {
			clean := filepath.Join(dir, cleanStage)
			if e = os.Remove(partial); e != nil && !errors.Is(e, os.ErrNotExist) {
				return "", "", e
			}
			if e = decodeFLAC(ctx, src, io.Discard, "-map_metadata", "-1", "-c:a", "flac", "-n", clean); e == nil {
				e = encode(clean)
			}
			// The source is complete, so do not call it damaged here.
			if errors.Is(e, errFLACDamaged) {
				e = errors.New("the temporary file is incomplete")
			}
			if e != nil {
				e = fmt.Errorf("%w: %w", errGoodSource, e)
			}
			if removeErr := os.Remove(clean); !errors.Is(removeErr, os.ErrNotExist) {
				e = errors.Join(e, removeErr)
			}
		}
		// The first error is not the reason when a shutdown stopped these steps.
		if ctx.Err() != nil {
			e = ctx.Err()
		}
	}
	if e == nil {
		e = os.Rename(partial, dest)
	}
	if e != nil {
		// Later attempts and the startup cleanup remove what stays here.
		_ = os.Remove(partial)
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
			return "", "", safetyHold{errors.New("compatible encoded audio changed")}
		}
	}
	tags := m.Published()
	if e = taglib.WriteTags(dest, tags, taglib.Clear); e != nil {
		return "", "", e
	}
	if len(art) > 0 {
		if e = taglib.WriteImage(dest, art); e != nil {
			return "", "", e
		}
	}
	after, e := encodedHash(ctx, dest)
	if e != nil {
		return "", "", e
	}
	if before != after {
		return "", "", safetyHold{errors.New("tag writing changed encoded audio")}
	}
	got, e := readMetadataContext(ctx, dest)
	if e != nil {
		return "", "", e
	}
	if ext == "mp3" {
		if e = m.mp3ReleaseTrackTags(got.Tags); e != nil {
			return "", "", e
		}
	}
	for k, v := range tags {
		readKey := k
		if ext == "mp3" && k == "MUSICBRAINZ RELEASE TRACK ID" {
			readKey = "MUSICBRAINZ_RELEASETRACKID"
		}
		if reflect.DeepEqual(got.Tags[readKey], v) || ext == "m4a" && m4aPositionKeys[k] && samePositions(got.Tags[readKey], v) {
			continue
		}
		// An approval of an earlier version can hold timed lyrics as plain text.
		// The copy has exactly that text; only its reading is another one now.
		if k == "LYRICS" && got.TimedLyrics && got.Lyrics == strings.Join(v, "\n") {
			continue
		}
		if ext == "m4a" && k == "BPM" {
			return "", "", errors.New("tag validation failed for BPM: M4A stores BPM as a whole number")
		}
		return "", "", fmt.Errorf("tag validation failed for %s", k)
	}
	if u := append(fingerprints(got.Tags), checkedMetadata.unverified(got.Tags)...); u != nil {
		return "", "", safetyHold{fmt.Errorf("tag validation failed: fingerprint or unverified identifier tags read back: %s", strings.Join(u, ", "))}
	}
	if got.ArtworkSHA256 != m.ArtworkSHA256 {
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
	channels, rate, codec := p.Channels, p.Rate, strings.ToLower(p.Codec())
	if compatible(info) {
		channels, rate, codec = info.Channels, info.Rate, info.Codec
	}
	if output.Codec != codec {
		return "", "", fmt.Errorf("output codec validation failed: expected %s, got %s", codec, output.Codec)
	}
	if output.Rate != rate {
		return "", "", fmt.Errorf("output sample rate validation failed: expected %d, got %d", rate, output.Rate)
	}
	if output.Channels != channels {
		return "", "", fmt.Errorf("output channel validation failed: expected %d, got %d", channels, output.Channels)
	}
	if _, e = tool(ctx, "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-protocol_whitelist", "file,pipe", "-max_pixels", maxPixels, "-i", dest, "-map", "0:a:0", "-f", "null", "-"); e != nil {
		return "", "", e
	}
	if compatible(info) {
		return dest, fmt.Sprintf("kept the compatible %s source audio and its %d channel(s) without encoding again", strings.ToUpper(info.Codec), info.Channels), nil
	}
	return dest, fmt.Sprintf("encoded %s source audio as %s", strings.ToUpper(info.Codec), p.Summary()), nil
}
