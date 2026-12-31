package flow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func stageJobID(name string) (int64, bool) {
	rest, ok := strings.CutPrefix(name, "job-")
	digits, _, found := strings.Cut(rest, "-")
	id, err := strconv.ParseInt(digits, 10, 64)
	return id, ok && found && err == nil && strconv.FormatInt(id, 10) == digits
}

// removeSupersededStaging removes the leftovers of published jobs, or of one of
// them when only is not zero.
func (s *Store) removeSupersededStaging(only int64) {
	parent, err := openDirectory(s.output, ".staging")
	if err != nil {
		log.Printf("superseded publication staging check failed: %v", err)
		return
	}
	defer parent.Close()
	names, err := parent.Readdirnames(-1)
	if err != nil {
		log.Printf("superseded publication staging check incomplete: %v", err)
	}
	early := map[int64]context.Context{}
	for _, name := range names {
		id, ok := stageJobID(name)
		if !ok || only != 0 && id != only {
			continue
		}
		s.mu.Lock()
		j, err := s.get(id)
		s.mu.Unlock()
		if err != nil || j.State != "published" {
			continue
		}
		if early[id] == nil { // One read for each job, and it does not hold the store.
			early[id] = s.earlySourceHash(id)
		}
		s.mu.Lock()
		if j, err = s.get(id); err == nil && j.State == "published" {
			s.removeSupersededStage(early[id], parent, name, j, "")
		}
		s.mu.Unlock()
	}
}

// checkOriginal allows the removal of a private source copy only while the
// input file still holds the approved bytes. The published copy can be lossy, so
// without that file the private copy can be the last whole one.
func (s *Store) checkOriginal(ctx context.Context, source, hash string) error {
	return checkHashContext(ctx, s.input, source, hash, "the original file changed, so a private source copy can be the last one")
}

// removeEarlierStages removes the leftovers of earlier attempts of an active
// job, after its new attempt made a verified private copy of the same source at
// copied. A job that keeps failing then keeps one copy, not one for each attempt.
func (s *Store) removeEarlierStages(id int64, copied, hash string) {
	current := filepath.Base(filepath.Dir(copied))
	parent, err := openDirectory(s.output, ".staging")
	if err != nil {
		log.Printf("earlier publication staging check failed: %v", err)
		return
	}
	defer parent.Close()
	names, err := parent.Readdirnames(-1)
	if err != nil {
		log.Printf("earlier publication staging check incomplete: %v", err)
	}
	for _, name := range names {
		if owner, ok := stageJobID(name); !ok || owner != id || name == current {
			continue
		}
		s.mu.Lock()
		if j, err := s.get(id); err == nil && j.State == "active" && j.ApprovedSourceHash == hash {
			s.removeSupersededStage(context.Background(), parent, name, j, filepath.Join(current, filepath.Base(copied)))
		}
		s.mu.Unlock()
	}
}

// openCut opens a file that a failure, a kill or a full disk cut. Its bytes prove
// it: each of them is also in the verified copy, at the same place. No file with
// other bytes can be lost then. Anything else, such as a hole after a power loss, stays.
func openCut(stage *os.File, name string, whole io.ReadSeeker, start func(io.ReadSeeker, bool) error) (*os.File, fs.FileInfo, error) {
	cut, err := openConfinedAt(stage, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, false)
	if err != nil {
		return nil, nil, err
	}
	info, err := cut.Stat()
	var from int64
	if err == nil && start != nil {
		if err = errors.Join(start(whole, false), start(cut, true)); err == nil {
			from, err = cut.Seek(0, io.SeekCurrent)
		}
	}
	got, want := sha256.New(), sha256.New()
	if err == nil {
		_, err = io.CopyN(want, whole, info.Size()-from)
	}
	if err == nil {
		_, err = io.CopyN(got, cut, info.Size()-from)
	}
	if err == nil && !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		err = errPrivateCopyReplaced
	}
	if err != nil {
		cut.Close()
		return nil, nil, err
	}
	return cut, info, nil
}

// oldUnfinishedAudio is the name that builds before partial.m4a gave to an
// unfinished conversion. Finished and external files can have it too.
const oldUnfinishedAudio = "audio.m4a"

// startOfAudio moves to the first audio byte of an M4A file. An unfinished file
// of FFmpeg has only its type, an empty box and audio of an open length. It has
// no index, so no player opens it: a finished or external copy never passes.
func startOfAudio(f io.ReadSeeker, unfinished bool) error {
	for range 8 {
		var b [8]byte
		if _, err := io.ReadFull(f, b[:]); err != nil {
			return err
		}
		size, kind := int64(binary.BigEndian.Uint32(b[:4])), string(b[4:])
		switch {
		case kind == "mdat" && (!unfinished || size == 0):
			return nil
		case kind == "ftyp" && size >= 16 && size <= 64, kind == "free" && size == 8, !unfinished && kind != "mdat" && size >= 8:
			if _, err := f.Seek(size-8, io.SeekCurrent); err != nil {
				return err
			}
		default:
			return errPrivateCopyReplaced
		}
	}
	return errPrivateCopyReplaced
}

// openUnfinishedAudio opens an unfinished conversion of an old build when the
// published copy of the job is verified and holds each byte of its audio.
func (s *Store) openUnfinishedAudio(stage *os.File, name string, j Job) (*os.File, fs.FileInfo, error) {
	for _, owned := range j.Owned {
		if !strings.EqualFold(filepath.Ext(owned.Path), ".m4a") {
			continue
		}
		dir, err := openDirectory(s.output, filepath.Dir(owned.Path))
		if err != nil {
			return nil, nil, err
		}
		defer dir.Close()
		whole, _, err := openVerified(dir, filepath.Base(owned.Path), owned.Hash)
		if err != nil {
			return nil, nil, err
		}
		defer whole.Close()
		if _, err = whole.Seek(0, io.SeekStart); err != nil {
			return nil, nil, err
		}
		return openCut(stage, name, whole, startOfAudio)
	}
	return nil, nil, errPrivateCopyReplaced
}

func openCutSource(parent, stage *os.File, name, verified string) (*os.File, fs.FileInfo, error) {
	whole, err := openConfinedAt(parent, verified, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, false)
	if err != nil {
		return nil, nil, err
	}
	defer whole.Close()
	return openCut(stage, name, whole, nil)
}

// StagedCopy is a private folder of one track that stays in the staging folder.
type StagedCopy struct {
	Folder, Source string
	Job, Bytes     int64
	// Original says why the source copy in the folder can be the last whole one.
	Original string
}

// StagedCopies lists the private folders of tracks that no work and no saved
// journal uses now. The app keeps them, because it cannot prove that each byte in
// them exists elsewhere, or because the track has no finished copy yet.
func (s *Store) StagedCopies() (list []StagedCopy, total int64, err error) {
	parent, err := openDirectory(s.output, ".staging")
	if err != nil {
		return nil, 0, err
	}
	defer parent.Close()
	names, err := parent.Readdirnames(scanStagingEntryLimit)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	slices.Sort(names)
	for _, name := range names {
		id, ok := stageJobID(name)
		if !ok {
			continue
		}
		directory := filepath.Join(".staging", name)
		copied := StagedCopy{Folder: name, Job: id}
		s.mu.Lock()
		j, jobErr := s.get(id)
		var archived int
		archiveErr := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", directory).Scan(&archived)
		s.mu.Unlock()
		switch {
		case jobErr != nil && !errors.Is(jobErr, sql.ErrNoRows):
			continue // The Songs page names a track that cannot be read.
		case archiveErr != nil:
			return nil, 0, archiveErr
		case jobErr == nil && (j.State == "active" || j.Pending != nil && j.Pending.Directory == directory), archived != 0:
			continue
		}
		copied.Source = j.Source
		stage, openErr := openConfinedAt(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
		if openErr != nil {
			continue
		}
		files, readErr := stage.Readdirnames(scanStagingEntryLimit)
		source := false
		for _, f := range files {
			source = source || strings.HasPrefix(f, "source.")
			var st unix.Stat_t
			if unix.Fstatat(int(stage.Fd()), f, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG {
				copied.Bytes += st.Size
			}
		}
		stage.Close()
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, 0, readErr
		}
		if source && jobErr == nil {
			copied.Original = s.originalNote(j)
		}
		total += copied.Bytes
		list = append(list, copied)
	}
	return list, total, nil
}

// originalNote reads no file content: each scan already compares it. A file that
// the scan refused keeps its saved hash, so only the refusal shows the damage.
func (s *Store) originalNote(j Job) string {
	f, err := openRegular(s.input, j.Source)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing"
	} else if err != nil {
		return "not readable"
	}
	f.Close()
	var refused int
	if err = s.db.QueryRow("SELECT count(*) FROM scan_refusals WHERE path=?", []byte(j.Source)).Scan(&refused); err != nil {
		log.Printf("private copy of job %d: refusal check: %v", j.ID, err)
	} else if refused != 0 {
		return "one that the last scan refused or could not check"
	}
	if j.ApprovedSourceHash != "" && j.SourceHash != j.ApprovedSourceHash {
		return "changed"
	}
	return ""
}

// Only source.* copies with the approved hash, cut copies and unfinished conversions qualify: retained external
// output keeps audio.*, lyrics.* or obsolete-* names, and a differing copy may be the only one left.
// One rule covers a cut source copy and an unfinished audio.m4a: a verified copy of this job holds each byte.
// Without a newer verified copy, the original must still be there, see checkOriginal.
// Hold s.mu so no publication changes the job state between the check and the removal.
// A cut source copy needs the path of a newer verified copy; a published job has none and passes nothing.
// An unfinished audio.m4a needs the published copy, so only a published job qualifies.
func (s *Store) removeSupersededStage(ctx context.Context, parent *os.File, name string, j Job, verified string) {
	if j.Pending != nil || j.ApprovedSourceHash == "" {
		return
	}
	directory := filepath.Join(".staging", name)
	probe := j
	probe.Pending = &Journal{Directory: directory}
	if _, err := otherJournalForArchiveFrom(s.db, probe); err != nil {
		log.Printf("kept publication staging %s: journal check: %v", name, err)
		return
	}
	var archived int
	if err := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", directory).Scan(&archived); err != nil {
		log.Printf("kept publication staging %s: archive check: %v", name, err)
		return
	}
	if archived != 0 {
		return
	}
	stage, err := openConfinedAt(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
	if err != nil {
		return
	}
	defer stage.Close()
	files, err := stage.Readdirnames(-1)
	if err != nil {
		return
	}
	var size int64
	copies := make([]fs.FileInfo, len(files))
	for i, f := range files {
		var held *os.File
		var info fs.FileInfo
		switch {
		case strings.HasPrefix(f, "source."):
			held, info, err = openVerified(stage, f, j.ApprovedSourceHash)
			if errors.Is(err, errPrivateCopyReplaced) && verified != "" {
				held, info, err = openCutSource(parent, stage, f, verified)
			}
		case f == oldUnfinishedAudio && j.State == "published":
			held, info, err = s.openUnfinishedAudio(stage, f, j)
		case unfinishedStage(f):
			if held, err = openConfinedAt(stage, f, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, false); err == nil {
				info, err = held.Stat()
			}
		default:
			return
		}
		if err != nil {
			return
		}
		defer held.Close()
		copies[i] = info
		size += info.Size()
	}
	if verified == "" {
		if err = s.checkOriginal(ctx, j.Source, j.ApprovedSourceHash); err != nil {
			log.Printf("kept publication staging %s: %v", name, err)
			return
		}
	}
	for i, f := range files {
		if err = removeOwned(stage, f, copies[i]); err != nil {
			break
		}
	}
	if err == nil {
		err = unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
	}
	if err != nil {
		log.Printf("remove superseded publication staging %s failed: %v", name, err)
		return
	}
	log.Printf("removed superseded publication staging %s: %d bytes", name, size)
}
