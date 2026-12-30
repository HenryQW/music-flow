package flow

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"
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
	converted, err := runChineseConversion(ctx, original, executable, config, 1024)
	if err != nil {
		return "", err
	}
	if !utf8.ValidString(converted) || !text(converted) || converted != strings.TrimSpace(converted) {
		return "", errors.New("Chinese text conversion returned invalid text; keep the original title")
	}
	return converted, nil
}

func runChineseConversion(ctx context.Context, input, executable, config string, limit int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-c", config)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8"}
	cmd.Stdin = strings.NewReader(input)
	out, diagnostic := &conversionBuffer{limit: limit}, &conversionBuffer{limit: 1024}
	cmd.Stdout, cmd.Stderr = out, diagnostic
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", errors.New("Chinese text conversion was cancelled or timed out")
	}
	if err != nil || out.exceeded || diagnostic.exceeded || diagnostic.Len() != 0 {
		return "", errors.New("Chinese text conversion failed; keep the original title")
	}
	return out.String(), nil
}

// scriptFold holds the Simplified form of text for comparisons, so that a name
// in Traditional characters equals the same name in Simplified characters. It
// changes no search term and no saved value, so it needs no language evidence.
type scriptFold map[string]string

// foldVariants holds common pairs that the Traditional to Simplified conversion
// keeps apart.
var foldVariants = strings.NewReplacer("著", "着", "妳", "你", "甚么", "什么")

// add converts all new Chinese values in one step, one value for each line.
func (f scriptFold) add(ctx context.Context, values ...string) error {
	var lines []string
	for _, v := range values {
		if _, ok := f[v]; !ok && text(v) && !slices.Contains(lines, v) && han(v) {
			lines = append(lines, v)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	config, ok := searchConversion("t2s")
	if !ok {
		return errors.New("Chinese conversion configuration is unavailable")
	}
	input := strings.Join(lines, "\n")
	out, err := runChineseConversion(ctx, input, "/usr/bin/opencc", config.config, 2*len(input)+1024)
	if err != nil {
		return err
	}
	converted := strings.Split(out, "\n")
	if len(converted) != len(lines) || !utf8.ValidString(out) {
		return errors.New("Chinese text conversion returned invalid text")
	}
	for i, v := range lines {
		f[v] = foldVariants.Replace(converted[i])
	}
	return nil
}

func (f scriptFold) of(value string) string {
	if v, ok := f[value]; ok {
		return v
	}
	return value
}

func han(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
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
