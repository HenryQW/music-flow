package flow

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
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

func (s *Store) removeSupersededStaging() {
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
	for _, name := range names {
		if id, ok := stageJobID(name); ok {
			s.mu.Lock()
			if j, err := s.get(id); err == nil && j.State == "published" {
				s.removeSupersededStage(parent, name, j)
			}
			s.mu.Unlock()
		}
	}
}

// removeEarlierStages removes the leftovers of earlier attempts of an active
// job, after its new attempt made a verified private copy of the same source in
// current. A job that keeps failing then keeps one copy, not one for each attempt.
func (s *Store) removeEarlierStages(id int64, current, hash string) {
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
			s.removeSupersededStage(parent, name, j)
		}
		s.mu.Unlock()
	}
}

// Only source.* copies with the approved hash and unfinished conversions qualify: retained external
// output keeps audio.*, lyrics.* or obsolete-* names, and a differing copy may be the only one left.
// Hold s.mu so no publication changes the job state between the check and the removal.
func (s *Store) removeSupersededStage(parent *os.File, name string, j Job) {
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
