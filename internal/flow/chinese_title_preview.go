package flow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const maxChineseTitleHistory = 64

// ChineseTitleDecision keeps historical evidence without granting identity or
// field authority to a later source or correction.
type ChineseTitleDecision struct {
	Preview       ChineseTitlePreview
	AcceptedAt    time.Time
	FirstApproval *FirstChineseTitle `json:",omitempty"`
}

type ChineseTitleRequest struct {
	Revision, InputRevision int
}

// ChineseTitlePreview is a single-use, source-bound proposal. It grants no
// identity or output permission until it is explicitly applied.
type ChineseTitlePreview struct {
	Revision                                                      int
	Source, SourceHash, Original, Converted, LanguageEvidence     string
	ExecutableSHA256, ConfigSHA256, PhraseSHA256, CharacterSHA256 string
	LibrarySHA256, MarisaSHA256                                   string
	PackageVersions, ReportedVersion                              string
	At                                                            time.Time
}

func hashConversionFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, 32<<20+1))
	if err != nil || n > 32<<20 {
		return "", errors.New("conversion component cannot be read within its size limit")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

const (
	chineseConfigSHA256    = "b818534194f27c2d95f01001edb0a5ec49b9050119892cb30a0504bb202cc07c"
	chinesePhraseSHA256    = "edafc46f5c3eca61a754c78e47117e7c73995cacd6c99aadcb8a219d7ae3e53d"
	chineseCharacterSHA256 = "85291e0173e972bbca58c848fb90b3bb41c79674cb61a75645e01bd884ad5927"
	chinesePackageVersions = "libmarisa0=0.2.6-13+b1\nlibopencc-data=1.1.6+ds1-1\nlibopencc1.1=1.1.6+ds1-1\nopencc=1.1.6+ds1-1"
	chineseReportedVersion = "Open Chinese Convert (OpenCC) Command Line Tool\nVersion: 1.1.5"
)

type chineseConversion struct {
	label, config, phrase, character      string
	configHash, phraseHash, characterHash string
}

func searchConversion(direction string) (chineseConversion, bool) {
	switch direction {
	case "t2s":
		return chineseConversion{"Traditional to Simplified", "/usr/share/opencc/t2s.json", "/usr/share/opencc/TSPhrases.ocd2", "/usr/share/opencc/TSCharacters.ocd2", chineseConfigSHA256, chinesePhraseSHA256, chineseCharacterSHA256}, true
	case "s2t":
		return chineseConversion{"Simplified to Traditional", "/usr/share/opencc/s2t.json", "/usr/share/opencc/STPhrases.ocd2", "/usr/share/opencc/STCharacters.ocd2", "710bb970e406d9c0a3dd33c609248686cf1c5578d064b7b7fc89e70fbb9ea75d", "8d43128a3dded935997b7f4b7a34640dd7b8aa237ebcdb533dfdd14824898acb", "4c7398b4ceedf9b58b5ea77cdd911bc7807c50c7491111dc9b4073c68ad5a2bb"}, true
	default:
		return chineseConversion{}, false
	}
}

func conversionIdentity(ctx context.Context) ([6]string, string, string, error) {
	config, _ := searchConversion("t2s")
	return conversionIdentityFor(ctx, config)
}

func conversionIdentityFor(ctx context.Context, config chineseConversion) ([6]string, string, string, error) {
	var hashes [6]string
	arch := map[string]string{"arm64": "aarch64-linux-gnu", "amd64": "x86_64-linux-gnu"}[runtime.GOARCH]
	if arch == "" {
		return hashes, "", "", errors.New("Chinese text conversion is not supported on this architecture")
	}
	var err error
	for i, path := range []string{"/usr/bin/opencc", config.config, config.phrase, config.character, "/usr/lib/" + arch + "/libopencc.so.1.1", "/usr/lib/" + arch + "/libmarisa.so.0"} {
		hashes[i], err = hashConversionFile(path)
		if err != nil {
			return hashes, "", "", fmt.Errorf("Chinese text converter identity is unavailable: %w", err)
		}
	}
	if hashes[1] != config.configHash || hashes[2] != config.phraseHash || hashes[3] != config.characterHash {
		return hashes, "", "", errors.New("Chinese text conversion data does not match the supported dictionaries")
	}
	packages, err := conversionVersion(ctx, "/usr/bin/dpkg-query", "-W", "-f=${Package}=${Version}\\n", "opencc", "libopencc1.1", "libopencc-data", "libmarisa0")
	if err != nil || packages != chinesePackageVersions {
		return hashes, "", "", errors.New("Chinese text conversion packages do not match the supported versions")
	}
	version, err := conversionVersion(ctx, "/usr/bin/opencc", "--version")
	if err != nil || version != chineseReportedVersion {
		return hashes, "", "", errors.New("Chinese text converter reported an unsupported version")
	}
	return hashes, packages, version, nil
}

func conversionVersion(ctx context.Context, executable string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8"}
	out, diagnostic := &conversionBuffer{limit: 1024}, &conversionBuffer{limit: 1024}
	cmd.Stdout, cmd.Stderr = out, diagnostic
	if err := cmd.Run(); err != nil || ctx.Err() != nil || out.exceeded || diagnostic.exceeded || diagnostic.Len() != 0 {
		return "", errors.New("conversion version check failed")
	}
	return strings.TrimSpace(out.String()), nil
}

// PreviewChineseTitleConversion creates a review-only preview for exactly the
// approved title. The caller must separately identify that exact text as Chinese.
func (s *Store) PreviewChineseTitleConversion(ctx context.Context, id int64, rev int, evidence string, chinese bool) (result error) {
	// Reserve a revision before starting native work. A newer request from
	// the same form supersedes an in-flight request, even if it later fails.
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.ChineseTitleRequest == nil || j.ChineseTitleRequest.InputRevision != rev || j.ChineseTitleRequest.Revision != j.Revision) {
		err = errors.New("track changed; reload before previewing conversion")
	}
	if err == nil {
		err = j.CanCorrectTrack()
	}
	if err == nil {
		j.ChineseTitlePreview = nil
		j.ChineseTitleRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
		err = checkRecordingObservationSize(j)
		if err == nil {
			err = s.save(&j)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	reserved := j.Revision
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, err := s.get(id)
		if err == nil && current.Revision == reserved && current.ChineseTitleRequest != nil && current.ChineseTitleRequest.Revision == reserved {
			current.ChineseTitleRequest = nil
			err = s.save(&current)
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", err))
		}
	}()
	evidence = strings.TrimSpace(evidence)
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return errors.New("identify this exact title as Chinese and provide written language evidence")
	}
	if len(j.Approved.Tags["TITLE"]) != 1 {
		return errors.New("conversion requires exactly one approved title")
	}
	original := j.Approved.Tags["TITLE"][0]
	if err := ctx.Err(); err != nil {
		return err
	}
	// Share the existing two metadata-work slots. Do not queue unbounded
	// conversion requests while those slots are occupied.
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return errors.New("metadata work is busy; try conversion again")
	}
	before, packages, version, err := conversionIdentity(ctx)
	if err != nil {
		return err
	}
	converted, err := convertChineseTitle(ctx, original)
	if err != nil {
		return err
	}
	after, packagesAfter, versionAfter, err := conversionIdentity(ctx)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return errors.New("converter components changed during conversion; preview again")
	}
	if original == converted {
		return errors.New("conversion did not change the title; no correction is needed")
	}
	if err = validateTags(map[string][]string{"TITLE": {converted}}); err != nil {
		return fmt.Errorf("converted title is invalid: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(id)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.ChineseTitleRequest == nil || current.ChineseTitleRequest.Revision != reserved || current.CanCorrectTrack() != nil || !slices.Equal(current.Approved.Tags["TITLE"], []string{original}) || current.SourceHash != j.SourceHash {
		return errors.New("track changed during conversion; preview again")
	}
	current.ChineseTitleRequest = nil
	current.ChineseTitlePreview = &ChineseTitlePreview{Revision: current.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Original: original, Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}
	if err := checkRecordingObservationSize(current); err != nil {
		return fmt.Errorf("conversion preview was not saved: %w", err)
	}
	return s.save(&current)
}

// ApplyChineseTitleConversion uses the ordinary correction transaction and
// requires separate confirmation of identity and replacement.
func (s *Store) ApplyChineseTitleConversion(id int64, rev int, sameIdentity, confirmed bool) error {
	j, err := s.Get(id)
	if err != nil {
		return err
	}
	p := j.ChineseTitlePreview
	if p == nil || p.Revision != rev {
		return errors.New("no current conversion preview; preview again")
	}
	return s.correctTrack(id, rev, map[string][]string{"TITLE": {p.Converted}}, p.LanguageEvidence, sameIdentity, confirmed, p, nil, nil)
}
