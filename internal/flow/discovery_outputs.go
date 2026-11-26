package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// OutputDiscovery is independent of the source WalkDir cursor and counts.
// Through fixes a cycle's upper row key, so new arrivals cannot delay wrap.
// Cursor is admitted before filesystem work: interruption skips at most that
// one attempt until the next cycle, rather than starving every later owner.
type OutputDiscovery struct {
	State, Problem  string
	Cursor, Through int64
	Visited, Errors int
	// RowProblem is independent of the current pass interruption in Problem.
	// Nil identifies older records; a present empty string means no row error.
	RowProblem *string `json:",omitempty"`
}

const outputScanLimit = 100

// Reserve independent space for SOURCE, OUTPUT, SAVE and a possible SCAN
// interruption, plus the row prefix, within the existing 1024-byte diagnostic.
// Truncate the middle of each component, not a joined suffix containing another
// failure. Preserve its operation and trailing native cause, and its error chain.
type auditDiagnostic struct {
	label string
	cause error
}

func (e auditDiagnostic) Error() string {
	return e.label + ": " + truncateOutputDiagnostic(e.cause.Error(), 240-len(e.label)-2)
}

func truncateOutputDiagnostic(message string, limit int) string {
	if len(message) > limit {
		const marker = " [truncated] "
		head := (limit - len(marker)) / 2
		tail := limit - len(marker) - head
		message = strings.ToValidUTF8(message[:head], "") + marker + strings.ToValidUTF8(message[len(message)-tail:], "")
	}
	return message
}

func (e auditDiagnostic) Unwrap() error { return e.cause }

func outputDiagnostic(label string, err error) error {
	if err == nil {
		return nil
	}
	return auditDiagnostic{label: label, cause: err}
}

// scanAbsentOutputs visits at most 100 saved rows in 15 seconds, retaining one
// complete row at a time. Readable sources stay with ordinary discovery; this
// pass never hashes their output. Absent and permission-denied regular sources
// permit independent output evidence. Admission, including failed attempts, is
// durable before reads. Each completed cycle retries earlier failures.
func (s *Store) scanAbsentOutputs(ctx context.Context) error {
	// Together with the existing 120-second source and 30-second hint budgets,
	// this leaves 15 seconds below the server's 180-second write timeout.
	// Kernel calls and lock waits can still exceed these cooperative budgets.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.scanAbsentOutputPass(ctx)
}

func (s *Store) scanAbsentOutputPass(ctx context.Context) error {
	d := s.Discovery()
	o := &d.Outputs
	if o.Through == 0 {
		*o = OutputDiscovery{}
		s.mu.Lock()
		err := s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM jobs").Scan(&o.Through)
		s.mu.Unlock()
		if err != nil {
			o.State, o.Problem = "error", outputDiagnostic("SCAN", err).Error()
			return errors.Join(outputDiagnostic("SCAN", err), s.saveOutputDiscovery(d))
		}
	}
	if o.RowProblem == nil {
		// Older statuses have only opaque combined text. Preserve it when
		// they counted row errors; never infer roles from user-controlled text.
		rowProblem := ""
		if o.Errors > 0 {
			rowProblem = truncateOutputDiagnostic(o.Problem, 1024)
		}
		o.RowProblem = &rowProblem
	}
	o.State, o.Problem = "running", *o.RowProblem
	if err := s.saveOutputDiscovery(d); err != nil {
		return err
	}
	var stopped, latestErr error
	if *o.RowProblem != "" {
		// Only text survives an earlier pass or restart, not native causes.
		latestErr = errors.New(*o.RowProblem)
	}
	for range outputScanLimit {
		if stopped = ctx.Err(); stopped != nil {
			break
		}
		var id int64
		var raw string
		s.mu.Lock()
		err := s.db.QueryRowContext(ctx, "SELECT id,body FROM jobs WHERE id>? AND id<=? ORDER BY id LIMIT 1", o.Cursor, o.Through).Scan(&id, &raw)
		s.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			stopped = err
			break
		}
		// Persist the admitted row even if its evidence read is interrupted.
		o.Cursor, o.Visited = id, o.Visited+1
		if err = s.saveOutputDiscovery(d); err != nil {
			return err
		}
		j, err := decodeJob(id, raw)
		if err != nil {
			err = outputDiagnostic("OUTPUT", err)
		} else if (j.State == "published" || j.State == "skipped") && !scanBusy(j) {
			err = s.scanAbsentOutput(ctx, j, raw)
		}
		if err != nil {
			o.Errors++
			latestErr = fmt.Errorf("owned output check job %d: %w", id, err)
			rowProblem := truncateOutputDiagnostic(latestErr.Error(), 1024)
			o.RowProblem, o.Problem = &rowProblem, rowProblem
		}
		if stopped = ctx.Err(); stopped != nil {
			break
		}
		if o.Cursor >= o.Through {
			break
		}
	}
	switch {
	case stopped != nil:
		o.State = "partial"
	case o.Cursor < o.Through:
		// The last row can have been deleted since the cycle began. Check
		// only existence, not another body or filesystem, before declaring partial.
		s.mu.Lock()
		var remaining bool
		err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE id>? AND id<=?)", o.Cursor, o.Through).Scan(&remaining)
		s.mu.Unlock()
		if err != nil {
			stopped = err
			o.State = "partial"
		} else if remaining {
			o.State = "partial"
		} else {
			o.State = "complete"
		}
	default:
		o.State = "complete"
	}
	if o.State == "complete" {
		o.Cursor, o.Through = 0, 0
		if o.Errors > 0 {
			o.State = "error"
		}
	}
	o.Problem = *o.RowProblem
	scanErr := outputDiagnostic("SCAN", stopped)
	if scanErr != nil {
		// Current row components fit in 783 bytes. Reserve SCAN separately
		// even for a longer opaque legacy diagnostic, without parsing it.
		o.Problem = truncateOutputDiagnostic(o.Problem, 1024-240-1)
		if o.Problem != "" {
			o.Problem += "\n"
		}
		o.Problem += scanErr.Error()
	}
	if err := s.saveOutputDiscovery(d); err != nil {
		return errors.Join(latestErr, scanErr, err)
	}
	if o.Errors > 0 {
		// The latest row from this pass and the current interruption keep
		// their native causes. Restored row diagnostics remain text-only.
		if latestErr == nil {
			latestErr = errors.New("earlier row diagnostic unavailable")
		}
		return errors.Join(scanErr, fmt.Errorf("owned output check has %d errors; latest: %w", o.Errors, latestErr))
	}
	return scanErr
}

// Keep the last durable cursor on write failure, but expose that failure even
// when the independent source traversal can still save its own progress.
func (s *Store) saveOutputDiscovery(d Discovery) error {
	err := s.saveDiscovery(d)
	if err != nil {
		s.mu.Lock()
		s.discovery.Outputs.State = "error"
		s.discovery.Outputs.Problem = truncateOutputDiagnostic(fmt.Sprintf("cannot save owned output check progress: %v", err), 1024)
		s.mu.Unlock()
	}
	return err
}

func absentOutputEligible(j Job) bool {
	return (j.State == "published" || j.State == "skipped") && !scanBusy(j) && len(j.Owned) > 0
}

type outputSourceState uint8

const (
	outputSourceUnknown outputSourceState = iota
	outputSourceReadable
	outputSourceOversized // A confined regular file too large for source hashing.
	outputSourceAbsent
	outputSourceDenied
	outputSourceBlocked              // A search-denied ancestor; the source itself is unknown.
	outputSourceRootUnreadable       // The input root cannot be read, but the source can be witnessed.
	outputSourceRootUnreadableAbsent // The same root state with a confirmed missing source.
)

type outputSource struct {
	state    outputSourceState
	witness  fs.FileInfo // Oversized or denied regular file, or last observable directory.
	ancestor string
	parents  []fs.FileInfo // Observable prefix directories, in path order.
}

// outputSourceCheck never interprets an arbitrary source error as deletion.
// Permission denial qualifies only with either a no-symlink regular-file
// witness or a confined witness of the last observable directory. A blocked
// ancestor says nothing about the hidden source. A readable oversized regular
// file is witnessed without claiming its identity. Other errors remain diagnostics.
// The source diagnostic is returned even when independent output checks qualify.
func (s *Store) outputSourceCheck(ctx context.Context, rel string) (outputSource, error) {
	if err := ctx.Err(); err != nil {
		return outputSource{}, err
	}
	f, err := openRegular(s.input, rel)
	if err == nil {
		info, statErr := f.Stat()
		closeErr := f.Close()
		if err := errors.Join(statErr, closeErr, ctx.Err()); err != nil {
			return outputSource{}, outputDiagnostic("SOURCE", err)
		}
		if info.Size() > maxScanFileBytes {
			diagnostic := safetyHold{errors.New("file exceeds 512 MiB")}
			parents, witnessErr := auditDirectoryWitness(ctx, s.inputAnchor, s.InputPath, rel)
			if witnessErr != nil {
				return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, witnessErr))
			}
			again, openErr := openRegularMetadata(s.input, rel)
			if openErr != nil {
				return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, openErr))
			}
			now, statErr := again.Stat()
			closeErr := again.Close()
			last, parentErr := auditDirectoryWitness(ctx, s.inputAnchor, s.InputPath, rel)
			if err := errors.Join(statErr, closeErr, parentErr, ctx.Err()); err != nil {
				return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, err))
			}
			if !sameSource(info, now) || !sameOutputSourceParents(parents, last) {
				return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, errors.New("source changed during oversized source check")))
			}
			return outputSource{state: outputSourceOversized, witness: info, parents: parents}, outputDiagnostic("SOURCE", diagnostic)
		}
		return outputSource{state: outputSourceReadable}, nil
	}
	if cancelled := ctx.Err(); cancelled != nil {
		return outputSource{}, cancelled
	}
	if errors.Is(err, fs.ErrNotExist) {
		source, witnessErr := s.witnessInaccessibleOutputSource(ctx, rel, outputSourceAbsent, nil)
		return source, outputDiagnostic("SOURCE", witnessErr)
	}
	if errors.Is(err, fs.ErrPermission) {
		diagnostic := fmt.Errorf("cannot read source: %w", err)
		// Recheck cooperative cancellation before acquiring metadata evidence.
		if cancelled := ctx.Err(); cancelled != nil {
			return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, cancelled))
		}
		f, metadataErr := openRegularMetadata(s.input, rel)
		if errors.Is(metadataErr, fs.ErrPermission) {
			rootSource, handled, rootErr := s.unreadableRootOutputSource(ctx, rel)
			if handled {
				return rootSource, outputDiagnostic("SOURCE", errors.Join(diagnostic, rootErr))
			}
			blocked, blockErr := s.blockedOutputSource(ctx, rel)
			return blocked, outputDiagnostic("SOURCE", errors.Join(diagnostic, rootErr, blockErr))
		}
		if metadataErr != nil {
			return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, metadataErr))
		}
		info, statErr := f.Stat()
		closeErr := f.Close()
		if metadataErr = errors.Join(statErr, closeErr, ctx.Err()); metadataErr != nil {
			return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, metadataErr))
		}
		source, witnessErr := s.witnessInaccessibleOutputSource(ctx, rel, outputSourceDenied, info)
		return source, outputDiagnostic("SOURCE", errors.Join(diagnostic, witnessErr))
	}
	return outputSource{}, outputDiagnostic("SOURCE", fmt.Errorf("cannot establish source absence: %w", err))
}

// Bind absence or file-read denial to stable root and parent directories.
func (s *Store) witnessInaccessibleOutputSource(ctx context.Context, rel string, state outputSourceState, info fs.FileInfo) (outputSource, error) {
	parents, err := auditDirectoryWitness(ctx, s.inputAnchor, s.InputPath, rel)
	if err != nil {
		return outputSource{}, err
	}
	f, lookupErr := openRegular(s.input, rel)
	if lookupErr == nil {
		// Preserve the observed denial as a diagnostic, but do not attach a
		// witness that could authorize a hold after readability changed.
		if state == outputSourceDenied {
			return outputSource{state: state}, errors.Join(f.Close(), errors.New("source became readable during check"))
		}
		return outputSource{}, errors.Join(f.Close(), errors.New("source became readable during check"))
	}
	if (state == outputSourceAbsent && !errors.Is(lookupErr, fs.ErrNotExist)) || (state == outputSourceDenied && !errors.Is(lookupErr, fs.ErrPermission)) {
		return outputSource{}, fmt.Errorf("source changed during check: %w", lookupErr)
	}
	if state == outputSourceDenied {
		f, err := openRegularMetadata(s.input, rel)
		if err != nil {
			return outputSource{}, err
		}
		now, statErr := f.Stat()
		if err := errors.Join(statErr, f.Close()); err != nil {
			return outputSource{}, err
		}
		if !sameSource(info, now) {
			return outputSource{}, errors.New("source changed during denied check")
		}
	}
	last, err := auditDirectoryWitness(ctx, s.inputAnchor, s.InputPath, rel)
	if err != nil {
		return outputSource{}, err
	}
	if !sameOutputSourceParents(parents, last) {
		return outputSource{}, errors.New("source directory changed during check")
	}
	return outputSource{state: state, witness: info, parents: parents}, nil
}

// unreadableRootOutputSource handles a searchable input root that cannot be
// opened for directory reads. A source witness never grants source authority.
func (s *Store) unreadableRootOutputSource(ctx context.Context, rel string) (outputSource, bool, error) {
	if s.inputAnchor == nil {
		return outputSource{}, true, errors.New("cannot establish confined input root")
	}
	rootInfo, err := s.inputAnchor.Stat()
	if err != nil {
		return outputSource{}, true, err
	}
	if err := s.checkInputRootPath(rootInfo); err != nil {
		return outputSource{}, true, err
	}
	root, err := openConfinedAt(s.inputAnchor, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NONBLOCK, true)
	if err == nil {
		if err := root.Close(); err != nil {
			return outputSource{}, true, err
		}
		return outputSource{}, false, nil
	}
	if !errors.Is(err, fs.ErrPermission) {
		return outputSource{}, true, err
	}
	if !filepath.IsLocal(rel) {
		return outputSource{}, true, errors.New("source path must remain inside its root")
	}
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	parents := []fs.FileInfo{rootInfo}
	for i := 1; i < len(parts); i++ {
		if err := ctx.Err(); err != nil {
			return outputSource{}, true, err
		}
		f, err := openConfinedAt(s.inputAnchor, filepath.Join(parts[:i]...), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if errors.Is(err, fs.ErrPermission) {
			return outputSource{}, false, nil
		}
		if err != nil {
			return outputSource{}, true, err
		}
		info, statErr := f.Stat()
		closeErr := f.Close()
		if err := errors.Join(statErr, closeErr); err != nil {
			return outputSource{}, true, err
		}
		parents = append(parents, info)
	}
	f, err := openConfinedAt(s.inputAnchor, rel, unix.O_PATH|unix.O_CLOEXEC, false)
	if errors.Is(err, fs.ErrPermission) {
		// A source ancestor also blocks search; the blocked-ancestor check
		// binds that denial to its own directory witness.
		return outputSource{}, false, nil
	}
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return outputSource{}, true, err
	}
	var info fs.FileInfo
	if !missing {
		var statErr error
		info, statErr = f.Stat()
		closeErr := f.Close()
		if err := errors.Join(statErr, closeErr); err != nil {
			return outputSource{}, true, err
		}
	}
	// Bind the source result to the same visible path components.
	for i := 1; i < len(parents); i++ {
		if err := ctx.Err(); err != nil {
			return outputSource{}, true, err
		}
		f, err := openConfinedAt(s.inputAnchor, filepath.Join(parts[:i]...), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
		if err != nil {
			return outputSource{}, true, err
		}
		info, statErr := f.Stat()
		closeErr := f.Close()
		if err := errors.Join(statErr, closeErr); err != nil {
			return outputSource{}, true, err
		}
		if !sameSource(parents[i], info) {
			return outputSource{}, true, errors.New("source ancestor changed during source check")
		}
	}
	nowRoot, rootErr := s.inputAnchor.Stat()
	if err := errors.Join(rootErr, ctx.Err()); err != nil {
		return outputSource{}, true, err
	}
	if !sameSource(rootInfo, nowRoot) {
		return outputSource{}, true, errors.New("input root changed during source check")
	}
	if err := s.checkInputRootPath(rootInfo); err != nil {
		return outputSource{}, true, err
	}
	state := outputSourceRootUnreadable
	if missing {
		state = outputSourceRootUnreadableAbsent
	}
	return outputSource{state: state, witness: info, parents: parents}, true, nil
}

// blockedOutputSource binds the denial to the open last observable directory.
// It establishes no type or identity for the hidden source.
func (s *Store) blockedOutputSource(ctx context.Context, rel string) (result outputSource, resultErr error) {
	if !filepath.IsLocal(rel) || s.inputAnchor == nil {
		return outputSource{}, errors.New("cannot establish confined input root")
	}
	rootInfo, err := s.inputAnchor.Stat()
	if err != nil {
		return outputSource{}, err
	}
	if err := s.checkInputRootPath(rootInfo); err != nil {
		return outputSource{}, err
	}
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	last := outputSource{state: outputSourceBlocked, witness: rootInfo, ancestor: ".", parents: []fs.FileInfo{rootInfo}}
	dir := s.inputAnchor
	var opened []*os.File
	defer func() {
		for _, f := range opened {
			if err := f.Close(); err != nil {
				result = outputSource{}
				resultErr = errors.Join(resultErr, err)
			}
		}
	}()
	depth := 0
	for i := 1; i < len(parts); i++ {
		if err := ctx.Err(); err != nil {
			return outputSource{}, err
		}
		path := filepath.Join(parts[:i]...)
		f, err := openConfinedAt(s.inputAnchor, path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
		if errors.Is(err, fs.ErrPermission) {
			break
		}
		if err != nil {
			return outputSource{}, err
		}
		opened = append(opened, f)
		info, err := f.Stat()
		if err = errors.Join(err, ctx.Err()); err != nil {
			return outputSource{}, err
		}
		last.witness, last.ancestor = info, path
		last.parents = append(last.parents, info)
		dir, depth = f, i
	}
	f, err := blockedSourceDeniedLookup(ctx, dir, filepath.Join(parts[depth:]...))
	if err == nil {
		return outputSource{}, errors.Join(errors.New("source became accessible during check"), f.Close())
	}
	if !errors.Is(err, fs.ErrPermission) {
		return outputSource{}, err
	}
	// Reopen every observable prefix from the anchor after the denied lookup.
	// A replaced, inaccessible or unsafe prefix cannot validate the witness.
	for i := 1; i < len(last.parents); i++ {
		if err := ctx.Err(); err != nil {
			return outputSource{}, err
		}
		f, err := openConfinedAt(s.inputAnchor, filepath.Join(parts[:i]...), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
		if err != nil {
			return outputSource{}, err
		}
		info, statErr := f.Stat()
		closeErr := f.Close()
		if err := errors.Join(statErr, closeErr); err != nil {
			return outputSource{}, err
		}
		if !sameSource(last.parents[i], info) {
			return outputSource{}, errors.New("source ancestor changed during denied lookup")
		}
	}
	nowRoot, statErr := s.inputAnchor.Stat()
	pathErr := s.checkInputRootPath(rootInfo)
	if err := errors.Join(statErr, pathErr, ctx.Err()); err != nil {
		return outputSource{}, err
	}
	if !sameSource(rootInfo, nowRoot) {
		return outputSource{}, errors.New("input root changed during denied lookup")
	}
	return last, nil
}

// Reopen the configured absolute path without following any symlink. O_PATH
// requires search permission on its parents, but not on the root itself.
func (s *Store) checkInputRootPath(witness fs.FileInfo) error {
	return checkAuditRootPath(s.InputPath, witness)
}

func checkAuditRootPath(path string, witness fs.FileInfo) error {
	if !filepath.IsAbs(path) {
		return errors.New("audit root path is not absolute")
	}
	fd, err := openNoSymlinks(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return fmt.Errorf("cannot verify audit root path: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	info, statErr := f.Stat()
	closeErr := f.Close()
	if err := errors.Join(statErr, closeErr); err != nil {
		return err
	}
	if !sameSource(witness, info) {
		return errors.New("audit root path changed during output check")
	}
	return nil
}

func blockedSourceDeniedLookup(ctx context.Context, dir *os.File, rel string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return openConfinedAt(dir, rel, unix.O_PATH|unix.O_CLOEXEC, false)
}

func sameOutputSourceParents(a, b []fs.FileInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameSource(a[i], b[i]) {
			return false
		}
	}
	return true
}

// auditDirectoryWitness captures the root and every existing parent without
// following symlinks. A missing parent ends the observable prefix.
func auditDirectoryWitness(ctx context.Context, root *os.File, rootPath, rel string) ([]fs.FileInfo, error) {
	if root == nil || !filepath.IsLocal(rel) {
		return nil, errors.New("cannot establish confined audit root")
	}
	info, err := root.Stat()
	if err != nil {
		return nil, err
	}
	if err := checkAuditRootPath(rootPath, info); err != nil {
		return nil, err
	}
	parents := []fs.FileInfo{info}
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	for i := 1; i < len(parts); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := openConfinedAt(root, filepath.Join(parts[:i]...), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, err
		}
		parent, statErr := f.Stat()
		closeErr := f.Close()
		if err := errors.Join(statErr, closeErr); err != nil {
			return nil, err
		}
		parents = append(parents, parent)
	}
	return parents, ctx.Err()
}

func (s *Store) outputDirectoryWitness(ctx context.Context, rel string) ([]fs.FileInfo, error) {
	root, err := s.output.Open(".")
	if err != nil {
		return nil, err
	}
	parents, witnessErr := auditDirectoryWitness(ctx, root, s.OutputPath, rel)
	return parents, errors.Join(witnessErr, root.Close())
}

// absentOutputEvidence records only a stable mismatch or a missing owned file.
// A nil witness means missing. Unsafe, oversized, changing or unreadable files
// produce diagnostics, never a claim that their bytes were externally edited.
type absentOutputEvidence struct {
	file    OwnedFile
	witness fs.FileInfo
	parents []fs.FileInfo
}

func (s *Store) scanAbsentOutput(ctx context.Context, j Job, raw string) error {
	ownershipErr := checkAbsentOwnershipFields(ctx, raw)
	if len(j.Owned) == 0 && ownershipErr == nil {
		return nil
	}
	source, sourceErr := s.outputSourceCheck(ctx, j.Source)
	if source.state != outputSourceOversized && source.state != outputSourceAbsent && source.state != outputSourceDenied && source.state != outputSourceBlocked && source.state != outputSourceRootUnreadable && source.state != outputSourceRootUnreadableAbsent {
		return sourceErr
	}
	if ownershipErr != nil {
		return errors.Join(sourceErr, outputDiagnostic("OUTPUT", ownershipErr))
	}
	evidence, err := s.absentOutputEvidence(ctx, j.Owned)
	if evidence == nil {
		return errors.Join(sourceErr, outputDiagnostic("OUTPUT", err))
	}
	return errors.Join(sourceErr, outputDiagnostic("OUTPUT", err), outputDiagnostic("SAVE", s.holdAbsentOutput(ctx, j, raw, source, *evidence)))
}

// checkAbsentOwnershipFields rejects ambiguity lost by ordinary typed JSON
// decoding. It examines only this audit's ownership fields, not unrelated job
// or unknown nested fields. The ordinary decoder and other flows stay unchanged.
func checkAbsentOwnershipFields(ctx context.Context, raw string) error {
	d := json.NewDecoder(strings.NewReader(raw))
	token, err := d.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return errors.New("invalid saved ownership evidence: job is not an object")
	}
	seenOwned := false
	for d.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := d.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return err
		}
		if !strings.EqualFold(name.(string), "Owned") {
			continue
		}
		if seenOwned {
			return errors.New("ambiguous saved ownership evidence: repeated Owned field")
		}
		seenOwned = true
		var files []json.RawMessage
		if err = json.Unmarshal(value, &files); err != nil {
			return fmt.Errorf("invalid saved ownership evidence: %w", err)
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			fields := json.NewDecoder(strings.NewReader(string(file)))
			token, err := fields.Token()
			if err != nil {
				return err
			}
			if token != json.Delim('{') {
				return errors.New("invalid saved ownership evidence: owned file is not an object")
			}
			seenHash, seenPath := false, false
			for fields.More() {
				if err := ctx.Err(); err != nil {
					return err
				}
				name, err := fields.Token()
				if err != nil {
					return err
				}
				switch {
				case strings.EqualFold(name.(string), "Hash"):
					if seenHash {
						return errors.New("ambiguous saved ownership evidence: repeated Hash field")
					}
					seenHash = true
				case strings.EqualFold(name.(string), "Path"):
					if seenPath {
						return errors.New("ambiguous saved ownership evidence: repeated Path field")
					}
					seenPath = true
				}
				if err = fields.Decode(&value); err != nil {
					return err
				}
				// Validate the raw Path value before a repaired spelling can
				// supply evidence. Unrelated unknown fields stay untouched.
				if strings.EqualFold(name.(string), "Path") && !validJSONUnicode(value) {
					return errors.New("invalid saved ownership evidence: Path contains malformed Unicode")
				}
			}
		}
	}
	return ctx.Err()
}

func outputAuditCancellation(cancelled error, observed ...error) error {
	if cancelled == nil {
		return nil
	}
	return errors.Join(errors.Join(observed...), cancelled)
}

const maxOutputAuditDiagnostics = 8

var errOutputAuditDiagnosticsOmitted = errors.New("additional owned output errors omitted")

type outputAuditDiagnostics struct {
	count  int
	result error
}

func (d *outputAuditDiagnostics) add(err error) {
	if d.count < maxOutputAuditDiagnostics {
		d.result = errors.Join(d.result, err)
		d.count++
	} else if d.count == maxOutputAuditDiagnostics {
		d.result = errors.Join(d.result, errOutputAuditDiagnosticsOmitted)
		d.count++
	}
}

func (s *Store) absentOutputEvidence(ctx context.Context, owned []OwnedFile) (*absentOutputEvidence, error) {
	// Validate the entire saved set before reading even its first file. A
	// missing different file cannot make invalid ownership evidence usable.
	paths := make(map[string]bool, len(owned))
	for _, file := range owned {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(file.Hash) != 64 || strings.Trim(file.Hash, "0123456789abcdef") != "" {
			return nil, fmt.Errorf("invalid saved ownership evidence for %q: need a canonical lowercase SHA-256 digest", file.Path)
		}
		// Match the existing confined, canonical path convention. Do not
		// normalize aliases or trim valid Unicode and space characters.
		if !filepath.IsLocal(file.Path) || file.Path == "." || filepath.Clean(file.Path) != file.Path || strings.ContainsRune(file.Path, 0) {
			return nil, fmt.Errorf("invalid saved ownership evidence: path %q must be a canonical file path below its root without zero bytes", file.Path)
		}
		path := file.Path
		if paths[path] {
			return nil, fmt.Errorf("ambiguous saved ownership evidence: repeated path %q", file.Path)
		}
		paths[path] = true
	}
	var evidence *absentOutputEvidence
	var readErr outputAuditDiagnostics
	for _, file := range owned {
		parents, parentErr := s.outputDirectoryWitness(ctx, file.Path)
		if cancelled := outputAuditCancellation(ctx.Err(), readErr.result, parentErr); cancelled != nil {
			return nil, cancelled
		}
		if parentErr != nil {
			readErr.add(fmt.Errorf("cannot assess owned output %q: %w", file.Path, parentErr))
			continue
		}
		h, witness, err := scanHash(ctx, s.output, file.Path)
		if cancelled := outputAuditCancellation(ctx.Err(), readErr.result, err); cancelled != nil {
			return nil, cancelled
		}
		last, parentErr := s.outputDirectoryWitness(ctx, file.Path)
		if cancelled := outputAuditCancellation(ctx.Err(), readErr.result, err, parentErr); cancelled != nil {
			return nil, cancelled
		}
		if parentErr != nil {
			readErr.add(fmt.Errorf("cannot assess owned output %q: %w", file.Path, errors.Join(err, parentErr)))
			continue
		}
		if !sameOutputSourceParents(parents, last) {
			readErr.add(fmt.Errorf("cannot assess owned output %q: %w", file.Path, errors.Join(err, errors.New("output directory changed during check"))))
			continue
		}
		var closeErr scanHashCloseError
		if errors.As(err, &closeErr) {
			readErr.add(fmt.Errorf("cannot assess owned output %q: %w", file.Path, err))
			continue
		}
		if errors.Is(err, fs.ErrNotExist) {
			if evidence == nil {
				evidence = &absentOutputEvidence{file: file, parents: parents}
			}
			continue
		}
		if err != nil {
			// Keep bounded diagnostics without hiding an independently missing
			// or stably mismatched later file behind an unreadable earlier one.
			readErr.add(fmt.Errorf("cannot assess owned output %q: %w", file.Path, err))
			continue
		}
		if h != file.Hash && evidence == nil {
			evidence = &absentOutputEvidence{file: file, witness: witness, parents: parents}
		}
	}
	return evidence, readErr.result
}

// holdAbsentOutput rechecks short filesystem witnesses under the store lock.
// The exact saved body also excludes unversioned concurrent database edits.
// Only three scalar fields change; native JSON updates preserve opaque release
// evidence and unknown fields instead of rewriting the entire typed job.
func (s *Store) holdAbsentOutput(ctx context.Context, j Job, raw string, source outputSource, evidence absentOutputEvidence) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Take the writer lock before reading, as queue reservation does.
	if _, err = tx.ExecContext(ctx, "UPDATE jobs SET body=body WHERE 0"); err != nil {
		return err
	}
	if err = checkNoEditionHold(tx, j.ID); err != nil {
		return err
	}
	var currentRaw string
	if err = tx.QueryRowContext(ctx, "SELECT body FROM jobs WHERE id=?", j.ID).Scan(&currentRaw); err != nil {
		return err
	}
	current, err := decodeJob(j.ID, currentRaw)
	if err != nil {
		return err
	}
	if currentRaw != raw || current.Revision != j.Revision || !absentOutputEligible(current) || !reflect.DeepEqual(current.Owned, j.Owned) {
		return errors.New("track changed during owned output check; result discarded")
	}
	nowSource, sourceErr := s.outputSourceCheck(ctx, current.Source)
	if nowSource.state != outputSourceOversized && nowSource.state != outputSourceAbsent && nowSource.state != outputSourceDenied && nowSource.state != outputSourceBlocked && nowSource.state != outputSourceRootUnreadable && nowSource.state != outputSourceRootUnreadableAbsent {
		return errors.Join(sourceErr, errors.New("source became readable or uncertain during owned output check; result discarded for ordinary discovery"))
	}
	if (source.state == outputSourceDenied && source.witness == nil) || nowSource.state != source.state || nowSource.ancestor != source.ancestor || (source.witness != nil && (nowSource.witness == nil || !sameSource(source.witness, nowSource.witness))) || !sameOutputSourceParents(source.parents, nowSource.parents) {
		return errors.Join(sourceErr, errors.New("source changed during owned output check; result discarded"))
	}
	parents, err := s.outputDirectoryWitness(ctx, evidence.file.Path)
	if err != nil {
		return fmt.Errorf("cannot confirm owned output directory; result discarded: %w", err)
	}
	if !sameOutputSourceParents(evidence.parents, parents) {
		return errors.New("owned output directory changed during check; result discarded")
	}
	f, err := openRegular(s.output, evidence.file.Path)
	if evidence.witness == nil {
		if err == nil {
			return errors.Join(f.Close(), errors.New("owned output reappeared during check; result discarded"))
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("cannot confirm missing owned output: %w", err)
		}
	} else {
		if err != nil {
			return fmt.Errorf("cannot confirm owned output witness: %w", err)
		}
		now, statErr := f.Stat()
		if err := errors.Join(statErr, f.Close()); err != nil {
			return err
		}
		if !sameSource(evidence.witness, now) {
			return errors.New("owned output changed during check; result discarded")
		}
	}
	parents, err = s.outputDirectoryWitness(ctx, evidence.file.Path)
	if err != nil {
		return fmt.Errorf("cannot confirm owned output directory; result discarded: %w", err)
	}
	if !sameOutputSourceParents(evidence.parents, parents) {
		return errors.New("owned output directory changed during check; result discarded")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	original := current
	current.State = "held"
	current.Message = fmt.Sprintf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", evidence.file.Path)
	current.Revision++
	var updated string
	if err = tx.QueryRowContext(ctx, "SELECT json_set(?, '$.State', ?, '$.Message', ?, '$.Revision', ?)", currentRaw, current.State, current.Message, current.Revision).Scan(&updated); err != nil {
		return err
	}
	decoded, err := decodeJob(j.ID, updated)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(decoded, current) {
		return errors.New("ambiguous saved job fields prevent an output hold; no job changed")
	}
	if err = checkNativeEditionSize(tx, j.ID, updated); err != nil {
		if !requiresEditionHold(err) {
			return err
		}
		if err = holdEditionCapacity(tx, original, currentRaw, editionHoldReason(err, errors.New(current.Message))); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, "UPDATE jobs SET body=? WHERE id=?", updated, j.ID); err != nil {
		return err
	}
	if err = record(tx, &current); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
