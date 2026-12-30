package flow

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"os"
)

// flacAudio is the audio that a FLAC file promises in its header. The MD5 is
// zero when the encoder did not set it, and so is the number of samples.
type flacAudio struct {
	md5      [16]byte
	samples  uint64 // for each channel
	bits     int
	channels int
}

var errFLACDamaged = errors.New("the decoded audio does not match the MD5 or the length in the FLAC header")

// errGoodSource marks a failed conversion of a source that is proved complete.
var errGoodSource = errors.New("the source audio is complete, but its conversion through a temporary lossless file failed")

// The unfinished files of one conversion. A finished file gets its audio.* name
// before a publication can start, so these names never hold other bytes.
const (
	cleanStage   = "clean.flac"
	partialStage = "partial."
)

func unfinishedStage(name string) bool {
	return name == cleanStage || name == partialStage+"m4a" || name == partialStage+"mp3"
}

// readFLACAudio returns nil when the file is no plain FLAC file, or when its
// header promises neither an MD5 nor a length.
func readFLACAudio(path string) (*flacAudio, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	// "fLaC", the header of the first metadata block, then STREAMINFO.
	var b [4 + 4 + 34]byte
	at := int64(0)
	// FFmpeg also skips each ID3v2 tag before the FLAC data.
	for {
		if _, e = f.ReadAt(b[:10], at); e != nil || string(b[:3]) != "ID3" {
			break
		}
		at += 10 + int64(b[6]&0x7f)<<21 + int64(b[7]&0x7f)<<14 + int64(b[8]&0x7f)<<7 + int64(b[9]&0x7f)
		if b[5]&0x10 != 0 {
			at += 10 // footer
		}
	}
	if e == nil {
		_, e = f.ReadAt(b[:], at)
	}
	if e == io.EOF || e == io.ErrUnexpectedEOF {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if string(b[:4]) != "fLaC" || b[4]&0x7f != 0 {
		return nil, nil
	}
	info := b[8:]
	// 20 bits rate, 3 bits channels, 5 bits sample size, 36 bits samples.
	packed := binary.BigEndian.Uint64(info[10:18])
	a := &flacAudio{md5: [16]byte(info[18:]), samples: packed & (1<<36 - 1), bits: int(packed>>36&31) + 1, channels: int(packed>>41&7) + 1}
	if a.md5 == [16]byte{} && a.samples == 0 {
		return nil, nil
	}
	return a, nil
}

// flacCheck receives the decoded audio as 32-bit samples and computes its MD5
// in the sample size of the file, as a FLAC encoder does.
type flacCheck struct {
	want *flacAudio
	sum  hash.Hash
	size uint64
	rest []byte
}

func (a *flacAudio) check() *flacCheck { return &flacCheck{want: a, sum: md5.New()} }

// output returns the FFmpeg output that a flacCheck reads.
func (*flacCheck) output() []string {
	return []string{"-map", "0:a:0", "-c:a", "pcm_s32le", "-f", "s32le", "pipe:1"}
}

func (c *flacCheck) Write(p []byte) (int, error) {
	c.size += uint64(len(p))
	data := append(c.rest, p...)
	whole := len(data) &^ 3
	packed := make([]byte, 0, whole)
	for i := 0; i < whole; i += 4 {
		sample := int32(binary.LittleEndian.Uint32(data[i:])) >> (32 - c.want.bits)
		for bits := 0; bits < c.want.bits; bits += 8 {
			packed = append(packed, byte(sample>>bits))
		}
	}
	c.sum.Write(packed)
	c.rest = bytes.Clone(data[whole:])
	return len(p), nil
}

// complete reports that the received audio is all audio of the file. Without an
// MD5, the length proves it, because FFmpeg drops a frame with a wrong checksum.
func (c *flacCheck) complete() bool {
	if c.want.md5 != [16]byte{} {
		return [16]byte(c.sum.Sum(nil)) == c.want.md5
	}
	return c.size == c.want.samples*uint64(c.want.channels)*4
}

// checkFrames makes FFmpeg drop a FLAC frame with a wrong checksum. It names the
// audio stream: without that, the option also applies to the file reader, and
// each odd picture block stops the whole file.
var checkFrames = []string{"-err_detect:a", "crccheck+explode"}

// tolerateErrors makes FFmpeg decode the whole file. Some programs leave extra
// bytes after the last frame, and FFmpeg reports errors for them. Use this only
// where a flacCheck decides whether the audio is complete.
var tolerateErrors = append([]string{"-max_error_rate", "1"}, checkFrames...)

func decodeFLAC(ctx context.Context, path string, stdout io.Writer, output ...string) error {
	args := append([]string{"-v", "error", "-nostdin", "-threads", "1", "-protocol_whitelist", "file,pipe", "-max_pixels", maxPixels}, tolerateErrors...)
	return toolTo(ctx, stdout, "ffmpeg", append(append(args, "-i", path, "-map", "0:a:0"), output...)...)
}

// intactFLAC reports that the audio of a FLAC file is complete, also when
// FFmpeg reports errors for the file.
func intactFLAC(ctx context.Context, path string) (bool, error) {
	audio, e := readFLACAudio(path)
	if e != nil || audio == nil {
		return false, e
	}
	check := audio.check()
	e = decodeFLAC(ctx, path, check, check.output()[2:]...)
	return e == nil && check.complete(), e
}
