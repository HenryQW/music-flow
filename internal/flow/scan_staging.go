package flow

import (
	"errors"
	"io"
	"log"
	"path/filepath"
	"strings"
	"syscall"
)

// ScanStagingStatus is a names-only observation, not proof of ownership or age.
type ScanStagingStatus struct {
	Matches, Publication int
	Incomplete           bool
}

const scanStagingEntryLimit = 1000

// ScanStaging checks only immediate names, including names of non-directories.
// Concurrent changes can make the result stale as soon as it is read.
func (s *Store) ScanStaging() ScanStagingStatus {
	var status ScanStagingStatus
	dir, err := openDirectory(s.output, ".staging")
	if err != nil {
		status.Incomplete = true
		return status
	}
	defer dir.Close()
	names, err := dir.Readdirnames(scanStagingEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		status.Incomplete = true
	}
	if len(names) > scanStagingEntryLimit {
		status.Incomplete = true
		names = names[:scanStagingEntryLimit]
	}
	for _, name := range names {
		if strings.HasPrefix(name, "scan-") || strings.HasPrefix(name, "check-") ||
			strings.HasPrefix(name, "lookup-") || strings.HasPrefix(name, "fingerprint-") {
			status.Matches++
		} else if strings.HasPrefix(name, "job-") {
			status.Publication++
		}
	}
	return status
}

// Log only the generated directory name and a system error, never source paths.
func logPrivateStagingRemoval(kind, dir string, err error) {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		log.Printf("remove private %s copy %s: %v", kind, filepath.Base(dir), errno)
	} else {
		log.Printf("remove private %s copy %s failed", kind, filepath.Base(dir))
	}
}
