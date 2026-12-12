package flow

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// stageJobID returns N for a publication stage name job-N-*.
func stageJobID(name string) (int64, bool) {
	rest, ok := strings.CutPrefix(name, "job-")
	digits, _, found := strings.Cut(rest, "-")
	id, err := strconv.ParseInt(digits, 10, 64)
	return id, ok && found && err == nil && strconv.FormatInt(id, 10) == digits
}

// logSupersededStaging runs after startup recovery, before any worker starts.
func (s *Store) logSupersededStaging() {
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
			s.supersededStage(parent, name, id)
			s.mu.Unlock()
		}
	}
}

// supersededStage logs a stage of a published job when no journal or archive
// needs it and it holds only regular source.* copies. Retained external
// output keeps its stage name (audio.*, lyrics.*) or an obsolete-* name, so
// any other entry keeps the folder. Run it under s.mu.
func (s *Store) supersededStage(parent *os.File, name string, id int64) {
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
	log.Printf("superseded publication staging %s: %d bytes", name, size)
}
