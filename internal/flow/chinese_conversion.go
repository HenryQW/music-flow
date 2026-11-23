package flow

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

// convertChineseTitle operates on one independently reviewed text value. It
// does not establish the text's language, identity, credit, or consent.
func convertChineseTitle(ctx context.Context, original string) (string, error) {
	return convertChineseTitleWith(ctx, original, "/usr/bin/opencc")
}

func convertChineseTitleWith(ctx context.Context, original, executable string) (string, error) {
	return convertChineseWith(ctx, original, executable, "/usr/share/opencc/t2s.json")
}

func convertChineseWith(ctx context.Context, original, executable, config string) (string, error) {
	if !utf8.ValidString(original) || !text(original) || original != strings.TrimSpace(original) {
		return "", errors.New("the original title is not valid nonempty text")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-c", config)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8"}
	cmd.Stdin = strings.NewReader(original)
	out, diagnostic := &conversionBuffer{limit: 1024}, &conversionBuffer{limit: 1024}
	cmd.Stdout, cmd.Stderr = out, diagnostic
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", errors.New("Chinese text conversion was cancelled or timed out")
	}
	if err != nil || out.exceeded || diagnostic.exceeded || diagnostic.Len() != 0 {
		return "", errors.New("Chinese text conversion failed; keep the original title")
	}
	converted := out.String()
	if !utf8.ValidString(converted) || !text(converted) || converted != strings.TrimSpace(converted) {
		return "", errors.New("Chinese text conversion returned invalid text; keep the original title")
	}
	return converted, nil
}

type conversionBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *conversionBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		b.exceeded = true
		return 0, errors.New("conversion output exceeds its limit")
	}
	return b.Buffer.Write(p)
}
