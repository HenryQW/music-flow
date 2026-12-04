package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"syscall"
)

type renameScanKey struct{}

type renameFile struct {
	hash string
	info fs.FileInfo
}

type renameScan struct {
	files       map[string]renameFile
	directories map[string]fs.FileInfo
	complete    bool
}

var errRenameChanged = errors.New("automatic source rename evidence changed")

// checkRenameCapacity bounds both columns before any job bodies enter memory.
func checkRenameCapacity(q interface{ QueryRow(string, ...any) *sql.Row }) error {
	var count, largest, total int64
	err := q.QueryRow(`SELECT count(*), coalesce(max(max(body_size, source_size)),0), coalesce(sum(body_size+source_size),0)
 FROM (SELECT octet_length(body) AS body_size, octet_length(source) AS source_size FROM jobs LIMIT ?)`, MaxInitialJobs+1).Scan(&count, &largest, &total)
	if err != nil {
		return err
	}
	if count > MaxInitialJobs || largest > MaxInitialRecordBytes || total > MaxInitialJobBytes {
		return ErrInitialCapacity
	}
	return nil
}

// renameJobs reads the checked rows in the same SQLite snapshot.
func renameJobs(q interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}) ([]Job, error) {
	if err := checkRenameCapacity(q); err != nil {
		return nil, err
	}
	rows, err := q.Query("SELECT id, source, body FROM jobs")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var id int64
		var source string
		var body []byte
		if err := rows.Scan(&id, &source, &body); err != nil {
			return nil, err
		}
		if err := rejectRepeatedLayoutFields(body, "ID", "Source", "SourceHash", "State", "ApprovedSourceHash", "Revision"); err != nil {
			return nil, errRenameChanged
		}
		var j Job
		if err := unmarshalJob(body, &j); err != nil {
			return nil, err
		}
		if id != j.ID || source != j.Source {
			return nil, errRenameChanged
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// linkScannedRenames uses one complete scan for both accepted forms of identity.
func (s *Store) linkScannedRenames(ctx context.Context, scan renameScan) error {
	s.mu.Lock()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	var jobs []Job
	if err == nil {
		jobs, err = renameJobs(tx)
		err = errors.Join(err, tx.Rollback())
	}
	s.mu.Unlock()
	if errors.Is(err, ErrInitialCapacity) || errors.Is(err, errRenameChanged) {
		return nil
	}
	if err != nil {
		return err
	}
	byHash := make(map[string][]Job)
	fileCounts := make(map[string]int)
	for _, j := range jobs {
		if j.State != "replaced" && j.SourceHash != "" {
			byHash[j.SourceHash] = append(byHash[j.SourceHash], j)
		}
	}
	for _, file := range scan.files {
		fileCounts[file.hash]++
	}
	for _, incoming := range jobs {
		if incoming.Revision != 1 || incoming.CanLinkSource() != nil || incoming.SourceHash == "" || fileCounts[incoming.SourceHash] != 1 {
			continue
		}
		matches := byHash[incoming.SourceHash]
		if len(matches) != 2 {
			continue
		}
		var target Job
		for _, other := range matches {
			if other.ID != incoming.ID && other.State == "published" && other.Approved != nil && other.ApprovedSourceHash == incoming.SourceHash && other.Pending == nil {
				target = other
			}
		}
		file, ok := scan.files[incoming.Source]
		if target.ID == 0 || !ok || file.hash != incoming.SourceHash || file.info.Sys().(*syscall.Stat_t).Nlink != 1 {
			continue
		}
		if err := s.linkIdenticalRename(ctx, incoming, target, scan); err != nil {
			return err
		}
	}
	return s.linkReviewedRenames(ctx, jobs, scan, fileCounts)
}

func (s *Store) checkRenameWitnesses(ctx context.Context, scan renameScan, incoming, target Job) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for rel, before := range scan.directories {
		f, err := openDirectory(s.input, rel)
		if err != nil {
			return errRenameChanged
		}
		now, statErr := f.Stat()
		if errors.Join(statErr, f.Close()) != nil || !sameSource(before, now) {
			return errRenameChanged
		}
	}
	for rel, file := range scan.files {
		f, err := openRegularMetadata(s.input, rel)
		if err != nil {
			return errRenameChanged
		}
		now, statErr := f.Stat()
		if errors.Join(statErr, f.Close()) != nil || !sameSource(file.info, now) || rel == incoming.Source && now.Sys().(*syscall.Stat_t).Nlink != 1 {
			return errRenameChanged
		}
	}
	f, err := openRegularMetadata(s.input, target.Source)
	if err == nil {
		_ = f.Close()
		return errRenameChanged
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return errRenameChanged
	}
	return ctx.Err()
}

func (s *Store) checkIdenticalRename(ctx context.Context, scan renameScan, incoming, target Job, jobs []Job) error {
	if incoming.SourceHash != target.SourceHash {
		if !reviewedRenamePair(jobs, incoming, target) {
			return errRenameChanged
		}
		for _, j := range jobs {
			if j.ID != incoming.ID && j.ID != target.ID && j.State != "replaced" && (j.SourceHash == incoming.SourceHash || j.SourceHash == target.SourceHash) {
				return errRenameChanged
			}
		}
	} else {
		if !unambiguousRename(jobs, incoming, target) {
			return errRenameChanged
		}
		count, foundIncoming, foundTarget := 0, false, false
		for _, j := range jobs {
			if j.State == "replaced" || j.SourceHash != incoming.SourceHash {
				continue
			}
			count++
			foundIncoming = foundIncoming || j.ID == incoming.ID && j.Revision == incoming.Revision && j.Source == incoming.Source
			foundTarget = foundTarget || j.ID == target.ID && j.Revision == target.Revision && j.Source == target.Source && j.State == "published" && j.Approved != nil && j.ApprovedSourceHash == incoming.SourceHash && j.Pending == nil
		}
		if count != 2 || !foundIncoming || !foundTarget {
			return errRenameChanged
		}
	}
	if err := s.checkRenameWitnesses(ctx, scan, incoming, target); err != nil {
		return err
	}
	return checkOwnedContext(ctx, s.output, target.Owned)
}

func (s *Store) linkIdenticalRename(ctx context.Context, incoming, target Job, scan renameScan) error {
	if err := s.checkRenameWitnesses(ctx, scan, incoming, target); err != nil {
		if errors.Is(err, errRenameChanged) {
			return nil
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	note := fmt.Sprintf("Automatic exact-byte source rename: approved source %s is absent; the new source has the same SHA-256 digest %s. No recording or edition inference was made from tags.", target.Source, incoming.SourceHash)
	if incoming.SourceHash != target.SourceHash {
		note = fmt.Sprintf("Automatic reviewed-identity source rename: approved source %s is absent; independently reviewed recording and exact edition evidence agree. Publication requires separate approval.", target.Source)
	}
	err := s.linkLockedGuarded(incoming.ID, incoming.Revision, target.ID, target.Revision, note, true, func(_ *sql.Tx, jobs []Job) error {
		return s.checkIdenticalRename(ctx, scan, incoming, target, jobs)
	})
	if errors.Is(err, errRenameChanged) || errors.Is(err, ErrInitialCapacity) {
		return nil
	}
	return err
}
