package flow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// LyricFile is a same-stem lyric file beside a source in the input root, as
// found now. Hash is empty when the file is missing or cannot be read; Problem
// says why an existing file cannot be chosen, and Text is set only for a file
// that can.
type LyricFile struct {
	Path, Ext, Hash string
	Text            string `json:",omitempty"`
	Problem         string `json:",omitempty"`
}

// LyricChoice is a lyric file that the administrator chose for one source
// version after confirming that its text matches the recording. Text is the
// exact file content, so later changes to the file do not matter; Replaced
// names the competing lyrics that the administrator chose to replace. It
// proposes lyrics only; approval saves them. Seen holds each file's type,
// exact path, content hash and problem for a refresh preview to recheck.
type LyricChoice struct {
	LyricFile
	SourceHash string
	At         time.Time
	Replaced   []string             `json:",omitempty"`
	Seen       []string             `json:",omitempty"`
	LRCLIB     *LRCLIBLyricEvidence `json:",omitempty"`
}

// LyricRanking keeps the reviewed alternatives and order with an approval.
type LyricRanking struct {
	Source, SourceHash, Winner string
	Order                      []string
	PriorityEpoch              uint64
	LRCLIB                     *LyricChoice `json:",omitempty"`
	ResponseSHA256             string       `json:",omitempty"`
	LRCLIBSearchStatus         string       `json:",omitempty"`
	LRCLIBSearchFailure        string       `json:",omitempty"`
	LRCLIBRetrievalStatus      string       `json:",omitempty"`
	LRCLIBRetrievalFailure     string       `json:",omitempty"`
}

// apply replaces the lyrics of m with the chosen text: the sidecar and the
// embedded plain text both come from it.
func (c LyricChoice) apply(m *Metadata) error {
	raw, plain, e := parseLyrics(c.Ext, c.Text)
	if e != nil {
		return e
	}
	if c.LRCLIB != nil {
		if !c.LRCLIB.valid() || c.LRCLIB.Selection.SourceHash != c.SourceHash {
			return errors.New("saved LRCLIB lyric permission or provenance is incomplete")
		}
		if m.Value("TITLE") != c.LRCLIB.Title || m.Value("ARTIST") != c.LRCLIB.Artist || m.Value("ALBUM") != c.LRCLIB.Album {
			return errors.New("the reviewed lyric identity changed; review the LRCLIB lyrics again")
		}
	}
	m.Lyrics, m.TimedLyrics, m.Tags["LYRICS"] = raw, c.Ext == ".lrc", []string{plain}
	m.LRCLIBLyrics = c.LRCLIB
	m.LyricRanking = nil
	return nil
}

// Seen returns the observed type, exact path, content hash and problem, not
// a hash of that context. Old hash-only forms and previews need reinspection.
func (f LyricFile) Seen() string {
	b, _ := json.Marshal([4]string{f.Ext, f.Path, f.Hash, f.Problem})
	return string(b)
}

// Only the sidecar types that Plex reads are offered: .lrc for timed lyrics
// and .txt for plain lyrics, with the source's filename stem.
var lyricExts = []string{".lrc", ".txt"}

const maxLyricFile = 64 << 10

// parseLyrics checks a lyric file's text against its type and returns the
// sidecar text and the plain text to embed. A leading byte-order mark and
// final line breaks are not lyric text, and line breaks become LF. A .lrc
// file must be completely timed; a .txt file must not be.
func parseLyrics(ext, text string) (raw, plain string, e error) {
	raw = strings.TrimRight(strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n"), "\n")
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) >= 0 {
		return "", "", errors.New("the file has control characters other than line breaks, such as tabs")
	}
	plain, timed := plainLyrics(raw)
	switch {
	case strings.TrimSpace(plain) == "":
		return "", "", errors.New("the file has no lyric text")
	case ext == ".lrc" && !timed:
		return "", "", errors.New("not a supported timed LRC file: every lyric line needs a [minutes:seconds] time stamp")
	case ext == ".txt" && timed:
		return "", "", errors.New("every lyric line has an LRC time stamp, so the file is not plain text")
	}
	return raw, plain, nil
}

// lyricFiles reads the same-stem lyric files of a source from the input root.
// Symbolic links, other file types, files over 64 KiB, text that is not UTF-8
// and text that does not suit the extension are reported, never offered.
func lyricFiles(root *os.Root, source string) []LyricFile {
	stem := strings.TrimSuffix(source, filepath.Ext(source))
	out := []LyricFile{{Path: stem + ".lrc", Ext: ".lrc"}, {Path: stem + ".txt", Ext: ".txt"}}
	dir, e := openDirectory(root, filepath.Dir(source))
	var names []string
	if e == nil {
		defer dir.Close()
		names, e = lyricNames(dir, filepath.Base(stem))
	}
	if e != nil {
		// Neither type is available when the listing is incomplete or ambiguous.
		for i := range out {
			out[i].Problem = lyricProblem(e)
		}
		return out
	}
	for _, name := range names {
		i := slices.Index(lyricExts, strings.ToLower(filepath.Ext(name)))
		f := &out[i]
		f.Path = filepath.Join(filepath.Dir(source), name)
		b, e := readLyricFile(root, f.Path)
		switch {
		case e != nil:
			f.Problem = lyricProblem(e)
		default:
			sum := sha256.Sum256(b)
			f.Hash = hex.EncodeToString(sum[:])
			if !utf8.Valid(b) {
				f.Problem = "the file is not UTF-8 text"
			} else if _, _, e = parseLyrics(f.Ext, string(b)); e != nil {
				f.Problem = e.Error()
			} else {
				f.Text = string(b)
			}
		}
	}
	return out
}

// lyricNames reads stored names, not case aliases. It never accepts a partial
// listing or chooses among two names for the same logical type.
func lyricNames(dir fs.ReadDirFile, stem string) ([]string, error) {
	var names []string
	for count := 0; ; {
		entries, e := dir.ReadDir(128)
		if e != nil && !errors.Is(e, io.EOF) {
			return nil, fmt.Errorf("cannot inspect the lyric directory: %w", e)
		}
		count += len(entries)
		if count > 10000 {
			return nil, errors.New("the lyric directory exceeds 10000 entries; inspection is incomplete")
		}
		for _, entry := range entries {
			name := entry.Name()
			ext := filepath.Ext(name)
			if strings.TrimSuffix(name, ext) == stem && slices.Contains(lyricExts, strings.ToLower(ext)) {
				if len(names) == 16 {
					return nil, errors.New("more than 16 matching lyric names; inspection is incomplete")
				}
				names = append(names, name)
			}
		}
		if errors.Is(e, io.EOF) {
			break
		}
	}
	slices.Sort(names)
	for _, ext := range lyricExts {
		var matches []string
		for _, name := range names {
			if strings.EqualFold(filepath.Ext(name), ext) {
				matches = append(matches, fmt.Sprintf("%q", name))
			}
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("conflicting %s lyric filenames: %s; keep one name for this type and inspect again", ext, strings.Join(matches, ", "))
		}
	}
	return names, nil
}

func lyricProblem(e error) string {
	message := e.Error()
	if len(message) > 1024 {
		return strings.ToValidUTF8(message[:1024], "") + " [truncated]"
	}
	return message
}
func readLyricFile(root *os.Root, p string) ([]byte, error) {
	f, e := openRegular(root, p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxLyricFile+1))
	if e != nil {
		return nil, e
	}
	if len(b) > maxLyricFile {
		return nil, errors.New("the file exceeds 64 KiB")
	}
	return b, nil
}

// LyricChoice is the chosen lyric file for the current source version, if any.
func (j Job) LyricChoice() *LyricChoice {
	if j.Fresh() && j.ChosenLyrics != nil && j.ChosenLyrics.SourceHash == j.SourceHash {
		return j.ChosenLyrics
	}
	return nil
}

func (s *Store) checkLyricPrioritySettings(q albumReadQuery) error {
	saved, _, err := readSettingsUsing(q)
	if err != nil {
		return err
	}
	if !slices.Equal(saved.Priority, s.settings.Priority) || saved.PriorityEpoch != s.settings.PriorityEpoch {
		return errors.New("source order changed; reload and review lyrics again")
	}
	return nil
}

// PriorityLyricChoice ranks independently reviewed provider lyrics. A local
// choice remains an explicit replacement and is never ranked as a provider.
func (j Job) PriorityLyricChoice(order []string) *LyricChoice {
	chosen := j.LyricChoice()
	if j.Approved != nil || j.FieldPolicies["LYRICS"].Locked || (chosen != nil && chosen.LRCLIB == nil) {
		return chosen
	}
	qq, err := j.checkedQQMusicSelection()
	if err != nil || qq == nil || qq.Lyric == "" {
		return chosen
	}
	if chosen != nil && len(qq.Order) != 0 {
		order = qq.Order
	}
	candidate := &LyricChoice{LyricFile: LyricFile{Path: "QQ Music", Ext: qq.LyricExt, Text: qq.Lyric}, SourceHash: j.SourceHash}
	if chosen == nil || (candidate.Ext == ".lrc" && chosen.Ext != ".lrc") || (candidate.Ext == chosen.Ext && slices.Index(order, "QQ Music") >= 0 && slices.Index(order, "QQ Music") < slices.Index(order, "LRCLIB")) {
		return candidate
	}
	return chosen
}

// CanChooseLyrics explains why a track cannot choose a lyric file, or returns
// nil. A review chooses lyrics for its approval. A published track whose
// current source is approved can preview a lyric refresh, which needs its own
// approval; its identity stays the same.
func (j Job) CanChooseLyrics() error {
	if j.Fresh() && j.DraftInstrumental != nil {
		return errors.New("discard the instrumental draft before choosing a lyric file")
	}
	if j.Instrumental != nil && !j.Fresh() {
		return errors.New("withdraw instrumental verification before choosing or applying a lyric file")
	}
	if !j.CanLookup() && (j.State != "published" || j.Pending != nil || j.Approved == nil || j.ApprovedSourceHash != j.SourceHash) {
		return errors.New("a lyric file can be chosen only while a track waits for its first approval or for the approval of a different identity, or previewed as a lyric refresh of a published track whose current source is approved")
	}
	return nil
}

// LyricPreview is the lyric refresh preview of the published approved source,
// if any.
func (j Job) LyricPreview() *LyricChoice {
	if j.Instrumental == nil && !j.Fresh() && j.LyricRefresh != nil && j.LyricRefresh.SourceHash == j.SourceHash && j.ApprovedSourceHash == j.SourceHash {
		return j.LyricRefresh
	}
	return nil
}

// LyricProposal is the approved metadata with the lyrics of the current lyric
// refresh preview, if any. Every other value is unchanged.
func (j Job) LyricProposal() *Metadata {
	p := j.LyricPreview()
	if p == nil {
		return nil
	}
	m := *j.Approved
	m.Tags = maps.Clone(m.Tags)
	if p.apply(&m) != nil {
		return nil
	}
	return &m
}

// readLyricsAgain corrects lyrics that an earlier version read as plain because
// of a header line that it did not know. The saved text is the text of the file.
// After the correction the lyrics are timed, so it happens one time. A save
// clears open previews, so a track with an approval or with a complete saved
// review stays as a person left it.
func (j *Job) readLyricsAgain() bool {
	if j.State != "review" || j.Approved != nil || j.Pending != nil || j.InitialReview != nil || j.Proposed.TimedLyrics || j.Proposed.Lyrics == "" || j.FieldPolicies["LYRICS"].Locked {
		return false
	}
	plain, timed := plainLyrics(j.Proposed.Lyrics)
	if !timed {
		return false
	}
	j.Proposed.Tags["LYRICS"], j.Proposed.TimedLyrics = []string{plain}, true
	return true
}

// TimedLyricsPossible reports a published track whose approved lyrics an earlier
// version read as plain, although the text has a time code in each line. Only a
// person corrects them, with a lyric refresh.
func (j Job) TimedLyricsPossible() bool {
	if j.State != "published" || j.Pending != nil || j.Instrumental != nil || j.CapacityHold || j.Approved == nil || j.Approved.TimedLyrics {
		return false
	}
	_, timed := plainLyrics(j.Approved.Value("LYRICS"))
	return timed
}

// Competing names the lyrics that choosing the file with extension ext would
// replace: lyrics imported with the source and, for a plain file, a timed file
// that could be chosen, because timed lyrics are preferred. A lyric refresh
// names only timed lyrics that a plain file would replace, including the
// approved ones; its approval replaces the others.
func (j Job) Competing(files []LyricFile, ext string) []string {
	var out []string
	if j.Fresh() && j.Proposed.Lyrics != "" {
		kind := "plain"
		if j.Proposed.TimedLyrics {
			kind = "timed"
		}
		out = append(out, "the "+kind+" lyrics imported with the source")
	}
	if !j.Fresh() && ext == ".txt" && j.Approved.TimedLyrics {
		out = append(out, "the approved timed lyrics")
	}
	for _, f := range files {
		if ext == ".txt" && f.Ext == ".lrc" && f.Text != "" {
			out = append(out, "the timed lyric file "+f.Path)
		}
	}
	return out
}

// SaveDraft saves the submitted manual corrections and note of an unapproved
// review, as a lookup does, before the lyric files are inspected. Nothing is
// approved or requested.
func (s *Store) SaveDraft(id int64, rev int, draft map[string]string) error {
	_, e := s.beginReview(id, rev, draft, func(*Job) error { return nil })
	return e
}

// LyricFiles observes the same-stem lyric files of a job's source for the
// lyric choice. Nothing is saved.
func (s *Store) LyricFiles(id int64) (Job, []LyricFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return j, nil, e
	}
	return j, lyricFiles(s.input, j.Source), nil
}

// ChooseLyrics saves the exact text of a same-stem lyric file as the lyric
// proposal of an unapproved review; an empty ext discards the choice, so the
// imported lyrics apply again. For a published track it saves the lyric
// refresh preview instead, which ApplyLyrics approves separately. seen holds
// each file's type, exact path, content hash and problem as shown, in order;
// any difference refuses the choice, as does
// a changed review or source. The page asks to check the text against the
// recording and names the lyrics that the file replaces, but it records no answer.
// Nothing is approved and no file changes.
func (s *Store) ChooseLyrics(id int64, rev int, ext string, seen []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, e := s.getWithBody(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("review changed; inspect the lyric files again")
	}
	if e = j.CanChooseLyrics(); e != nil {
		return e
	}
	if ext == "" {
		if j.LyricChoice() == nil {
			return errors.New("no lyric file is chosen")
		}
		j.ChosenLyrics = nil
		if j.QQMusicSearch != nil && j.QQMusicSearch.Selected != nil {
			c := j.QQMusicSearch.Selected
			c.LyricExt, c.Lyric, c.LyricIdentity, c.LyricRights = "", "", "", ""
			if j.DraftResolution != nil {
				j.DraftResolution = j.resolveTitles(j.DraftResolution.Order, j.Shown)
			}
			if j.DraftArtistResolution != nil {
				j.DraftArtistResolution = j.resolveArtists(j.DraftArtistResolution.Order, j.Shown)
			}
		}
		j.Message = "Lyric choice discarded; the lyrics imported with the source apply again."
		return s.saveIfBody(&j, body)
	}
	files := lyricFiles(s.input, j.Source)
	i := slices.IndexFunc(files, func(f LyricFile) bool { return f.Ext == ext })
	if i < 0 {
		return errors.New("choose the .lrc or .txt lyric file")
	}
	if len(seen) != len(files) {
		return errors.New("submitted lyric file check is incomplete; inspect the lyric files again")
	}
	for k, f := range files {
		if f.Seen() != seen[k] {
			return fmt.Errorf("lyric file %s changed after it was inspected; inspect the lyric files again", f.Path)
		}
	}
	f := files[i]
	switch {
	case f.Problem != "":
		return fmt.Errorf("lyric file %s cannot be chosen: %s", f.Path, f.Problem)
	case f.Text == "":
		return fmt.Errorf("no lyric file %s exists beside the source", f.Path)
	}
	competing := j.Competing(files, ext)
	kind := map[string]string{".lrc": "timed", ".txt": "plain"}[ext]
	if !j.Fresh() {
		next := *j.Approved
		next.Tags = maps.Clone(next.Tags)
		if e = (LyricChoice{LyricFile: f}).apply(&next); e != nil {
			return e
		}
		if next.Lyrics == j.Approved.Lyrics && next.TimedLyrics == j.Approved.TimedLyrics && next.Value("LYRICS") == j.Approved.Value("LYRICS") {
			return fmt.Errorf("lyric file %s holds the approved lyrics, so there is nothing to refresh", f.Path)
		}
		if e = s.checkPublished(&j); e != nil {
			return e
		}
		j.LyricRefresh = &LyricChoice{LyricFile: f, SourceHash: j.SourceHash, At: time.Now().UTC(), Replaced: competing, Seen: seen}
		j.Message = fmt.Sprintf("Lyric refresh preview: file %s (version %s) as the %s lyrics.", f.Path, f.Hash[:12], kind)
		if competing != nil {
			j.Message += " It would replace " + strings.Join(competing, " and ") + "."
		}
		j.Message += " Nothing changes before your separate approval; the approved lyrics and the published copy are unchanged."
		return s.save(&j)
	}
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	j.ChosenLyrics = &LyricChoice{LyricFile: f, SourceHash: j.SourceHash, At: time.Now().UTC(), Replaced: competing}
	j.Message = fmt.Sprintf("Lyric file %s (version %s) chosen as the %s lyrics.", f.Path, f.Hash[:12], kind)
	if competing != nil {
		j.Message += " It replaces " + strings.Join(competing, " and ") + "."
	}
	j.Message += " Approval saves this text; the file is not read again."
	return s.save(&j)
}

// ApplyLyrics saves the lyrics of the current lyric refresh preview as the
// approved lyrics of a published track and queues normal validated
// publication. The source, the owned output and both lyric files must be as
// they were at the preview; the saved text, not the file, is approved. Every
// other approved value, field source, evidence note, check and manual
// correction is unchanged, and the published copy stays until its replacement
// is validated.
func (s *Store) ApplyLyrics(id int64, rev int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev {
		return errors.New("track changed; inspect the lyric files again")
	}
	if e = j.CanChooseLyrics(); e != nil {
		return e
	}
	p, m := j.LyricPreview(), j.LyricProposal()
	if m == nil {
		return errors.New("no current lyric refresh preview; preview a lyric file first")
	}
	if e = s.checkPublished(&j); e != nil {
		return e
	}
	var seen []string
	for _, f := range lyricFiles(s.input, j.Source) {
		seen = append(seen, f.Seen())
	}
	if !slices.Equal(seen, p.Seen) {
		return errors.New("a lyric file beside the source changed after the preview; inspect the lyric files again")
	}
	if e = m.Validate(); e != nil {
		return e
	}
	j.Approved, j.ChosenLyrics, j.LyricRefresh = m, p, nil
	j.queue()
	j.Warning = m.Warnings()
	j.Message = fmt.Sprintf("Lyric refresh approved: lyrics saved from input file %s (version %s). Identity, other metadata, field sources and manual corrections are unchanged. The published copy stays until the replacement is validated. Waiting for the worker.", p.Path, p.Hash[:12])
	return s.save(&j)
}
