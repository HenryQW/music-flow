package flow

import (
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
			s.removeSupersededStage(parent, name, id)
			s.mu.Unlock()
		}
	}
}

// Only source.* copies qualify: retained external output keeps audio.*, lyrics.* or obsolete-* names.
// Hold s.mu so no publication changes the job state between the check and the removal.
func (s *Store) removeSupersededStage(parent *os.File, name string, id int64) {
	j, err := s.get(id)
	if err != nil || j.State != "published" || j.Pending != nil {
		return
	}
	var archived int
	if err = s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", filepath.Join(".staging", name)).Scan(&archived); err != nil || archived != 0 {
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
	for _, f := range files {
		var st unix.Stat_t
		if !strings.HasPrefix(f, "source.") || unix.Fstatat(int(stage.Fd()), f, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
			return
		}
		size += st.Size
	}
	for _, f := range files {
		if err = unix.Unlinkat(int(stage.Fd()), f, 0); err != nil {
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
