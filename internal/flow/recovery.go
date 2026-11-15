package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// JournalRecovery checks the current arrangement, not its history. The caller
// must stop other filesystem writers before preview and confirmation.
func (s *Store) JournalRecovery(id int64) (Job, []string, error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return j, nil, nil, e
	}
	tags, blocked := s.checkJournalRecovery(j)
	return j, tags, blocked, nil
}

func (s *Store) checkJournalRecovery(j Job) ([]string, error) {
	if j.State != "held" || j.Pending == nil {
		return nil, errors.New("only a held track with an active publication journal can archive that journal")
	}
	if !s.settings.Paused {
		return nil, errors.New("pause the worker in Settings before checking this journal")
	}
	jobs, e := s.list()
	if e != nil {
		return nil, e
	}
	for _, other := range jobs {
		if other.State == "active" {
			return nil, errors.New("wait for all active publication work to stop before checking this journal")
		}
		if other.ID != j.ID && other.Pending != nil && other.Pending.Directory == j.Pending.Directory {
			return nil, errors.New("another journal uses this staging directory")
		}
	}
	if j.Approved == nil || j.ApprovedSourceHash == "" || j.ApprovedSourceHash != j.SourceHash {
		return nil, errors.New("the current source has no matching saved approval")
	}
	if e := s.checkClassicalPublication(j); e != nil {
		return nil, e
	}
	if !slices.Equal(j.Owned, j.Pending.Old) {
		return nil, errors.New("owned files and external markers differ from the journal old set")
	}
	var archived int
	if e = s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", j.Pending.Directory).Scan(&archived); e != nil {
		return nil, e
	}
	if archived != 0 {
		return nil, errors.New("this staging directory already belongs to an archived journal")
	}
	check := func() error {
		if e := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved source changed or is missing"); e != nil {
			return e
		}
		return unusedJournal(s.output, *j.Pending)
	}
	if e = check(); e != nil {
		return nil, e
	}
	var tags []string
	// A saved lyric policy conflict is an independent reason, not a claim
	// about staged tags. Never clear that policy while Pending still exists.
	if j.LyricPolicyConflict() == "" {
		tags, e = s.stagedUnverified(*j.Pending, *j.Approved)
		if e != nil {
			return nil, e
		}
		if len(tags) == 0 {
			return nil, errors.New("the hash-matched staged audio has no currently prohibited identifier or fingerprint; this action does not apply")
		}
	}
	// Tag inspection uses a private snapshot. Recheck every path afterwards;
	// never treat that snapshot as evidence that the paths still match.
	if e = check(); e != nil {
		return nil, e
	}
	return tags, nil
}

// ArchiveJournal keeps the raw pre-action database record, including Pending
// and unknown fields, with the observed prohibited keys. The archive, journal
// removal and history event commit together. No file or queue is changed.
func (s *Store) ArchiveJournal(id int64, rev int, consent bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if !consent {
		return errors.New("confirm the archive effect and that no other process writes the source, output or staging files")
	}
	if j.Revision != rev {
		return errors.New("track changed; preview the journal again before confirming")
	}
	tags, e := s.checkJournalRecovery(j)
	if e != nil {
		return e
	}
	directory := j.Pending.Directory
	j.Pending = nil
	j.Message = "Publication journal archived by the administrator after checks of its current unused arrangement, not historical proof. All files are kept; the track stays held. Nothing was queued. A separate Check and retry can build a fresh validated copy."
	if j.LyricPolicyConflict() != "" {
		j.Message = "Publication journal archived because the saved approval has a lyric policy conflict, not because of a prohibited staged tag. Its current unused arrangement passed all checks. All files and approval are kept; the track stays held. Nothing was queued. Separate lyric policy confirmation is required before retry can publish a fresh validated copy."
	}
	return s.update(func(tx *sql.Tx) error {
		keys, e := json.Marshal(tags)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(`INSERT INTO journal_archives(job, revision, directory, at, prohibited, body)
 SELECT id, ?, ?, ?, ?, body FROM jobs WHERE id=?`, rev, directory, time.Now().UTC().Format(time.RFC3339Nano), string(keys), id); e != nil {
			return e
		}
		// Change only the active reference and action fields, including when
		// the saved job contains evidence this version does not understand.
		j.Revision++
		if _, e = tx.Exec(`UPDATE jobs SET body=json_set(body, '$.Pending', NULL, '$.Revision', ?, '$.Message', ?) WHERE id=?`, j.Revision, j.Message, id); e != nil {
			return e
		}
		return record(tx, &j)
	})
}

// absent refuses links and non-regular paths too, including dangling links.
func absent(root *os.Root, path string) error {
	_, e := root.Lstat(path)
	if e == nil {
		return safetyHold{fmt.Errorf("reserved path is not absent: %s", path)}
	}
	if !errors.Is(e, fs.ErrNotExist) {
		return fmt.Errorf("reserved path cannot be checked: %w", e)
	}
	return nil
}

// journalPath accepts only canonical descendants, so aliases cannot hide
// duplicates or point cleanup at another private directory.
func journalPath(path, parent string) bool {
	return filepath.IsLocal(path) && filepath.Clean(path) == path && strings.HasPrefix(path, parent+string(filepath.Separator))
}

// unusedJournal accepts only the complete unused arrangement produced by
// this service. Equal hashes on an overlapping path cannot show which side
// of an exchange is present, so even an otherwise unchanged set is refused.
func unusedJournal(root *os.Root, j Journal) error {
	if !journalPath(j.Directory, ".staging") || filepath.Dir(j.Directory) != ".staging" || len(j.New) < 1 || len(j.New) > 2 {
		return errors.New("journal layout is uncertain")
	}
	old := map[string]OwnedFile{}
	for i, f := range j.Old {
		if !journalPath(f.Path, "library") || f.Hash == "" || old[f.Path].Path != "" {
			return errors.New("journal old paths are uncertain or repeated")
		}
		old[f.Path] = f
		backup := filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i))
		if e := regularPath(root, backup); e != nil {
			return e
		}
		if e := absent(root, backup); e != nil {
			return e
		}
	}
	destinations, stages := map[string]bool{}, map[string]bool{}
	for i, f := range j.New {
		ext := filepath.Ext(f.Path)
		name := "audio" + ext
		if i == 0 && ext != ".m4a" && ext != ".mp3" {
			return errors.New("journal has no supported staged audio")
		}
		if i == 1 {
			audio := j.New[0].Path
			if (ext != ".lrc" && ext != ".txt") || strings.TrimSuffix(f.Path, ext) != strings.TrimSuffix(audio, filepath.Ext(audio)) {
				return errors.New("journal sidecar type or filename stem is uncertain")
			}
			name = "lyrics" + ext
		}
		if !journalPath(f.Path, "library") || f.Hash == "" || f.Stage != filepath.Join(j.Directory, name) || destinations[f.Path] || stages[f.Stage] {
			return errors.New("journal new paths are uncertain or repeated")
		}
		destinations[f.Path], stages[f.Stage] = true, true
		if previous, exists := old[f.Path]; exists && previous.Hash == f.Hash {
			return fmt.Errorf("equal old and new hashes cannot exclude an exchange: %s", f.Path)
		}
		if e := checkHash(root, f.Stage, f.Hash, fmt.Sprintf("new stage changed or is missing: %s", f.Stage)); e != nil {
			return e
		}
	}
	// preflight checks all old hashes and the absence of every new-only path.
	return preflight(root, j)
}
