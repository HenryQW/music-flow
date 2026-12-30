package flow

import (
	"context"
	"encoding/hex"
	"io"
	"os"
	"strings"
)

// flacAudio is the audio that a FLAC file promises in its header: the MD5 of
// all samples, and the PCM codec that gives FFmpeg the same sample bytes.
type flacAudio struct{ md5, codec string }

// readFLACAudio returns nil when the file gives no MD5 that can be compared: it
// is no plain FLAC file, the encoder left the MD5 empty, or FFmpeg has no PCM
// codec for its sample size.
func readFLACAudio(path string) (*flacAudio, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	// "fLaC", the header of the first metadata block, then STREAMINFO.
	var b [4 + 4 + 34]byte
	at := int64(0)
	if _, e = io.ReadFull(f, b[:10]); e == nil && string(b[:3]) == "ID3" {
		at = 10 + int64(b[6]&0x7f)<<21 + int64(b[7]&0x7f)<<14 + int64(b[8]&0x7f)<<7 + int64(b[9]&0x7f)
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
	info := b[8:]
	if string(b[:4]) != "fLaC" || b[4]&0x7f != 0 || [16]byte(info[18:]) == [16]byte{} {
		return nil, nil
	}
	codec := map[byte]string{8: "pcm_s8", 16: "pcm_s16le", 24: "pcm_s24le"}[(info[12]&1)<<4|info[13]>>4+1]
	if codec == "" {
		return nil, nil
	}
	return &flacAudio{md5: hex.EncodeToString(info[18:]), codec: codec}, nil
}

// output returns the FFmpeg output that prints the MD5 of the decoded audio.
func (a flacAudio) output() []string {
	return []string{"-map", "0:a:0", "-c:a", a.codec, "-f", "md5", "pipe:1"}
}

func (a flacAudio) matches(printed []byte) bool {
	return strings.TrimSpace(string(printed)) == "MD5="+a.md5
}

// tolerateErrors makes FFmpeg decode the whole file. Use it only where the MD5
// decides whether the audio is complete.
var tolerateErrors = []string{"-max_error_rate", "1"}

// intactFLAC reports that all audio of a FLAC file decodes to the MD5 in its
// header. FFmpeg can still report errors for such a file: some programs leave
// extra bytes after the last frame.
func intactFLAC(ctx context.Context, path string) (bool, error) {
	audio, e := readFLACAudio(path)
	if e != nil || audio == nil {
		return false, e
	}
	args := append([]string{"-v", "error", "-nostdin", "-threads", "1", "-protocol_whitelist", "file,pipe", "-max_pixels", maxPixels}, tolerateErrors...)
	out, e := tool(ctx, "ffmpeg", append(append(args, "-i", path), audio.output()...)...)
	return e == nil && audio.matches(out), e
}
