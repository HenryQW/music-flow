package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"time"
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
	outputSourceAbsent
	outputSourceDenied
)

type outputSource struct {
	state   outputSourceState
	witness fs.FileInfo // Only a present, permission-denied regular source.
}

// outputSourceCheck never interprets an arbitrary source error as deletion.
// Permission denial qualifies only with an atomic no-symlink metadata open:
// inaccessible parents, unsafe paths and other errors remain diagnostics only.
// The source diagnostic is returned even when independent output checks qualify.
func (s *Store) outputSourceCheck(ctx context.Context, rel string) (outputSource, error) {
	if err := ctx.Err(); err != nil {
		return outputSource{}, err
	}
	f, err := openRegular(s.input, rel)
	if err == nil {
		return outputSource{state: outputSourceReadable}, f.Close()
	}
	if cancelled := ctx.Err(); cancelled != nil {
		return outputSource{}, cancelled
	}
	if errors.Is(err, fs.ErrNotExist) {
		return outputSource{state: outputSourceAbsent}, nil
	}
	if errors.Is(err, fs.ErrPermission) {
		diagnostic := fmt.Errorf("cannot read source: %w", err)
		// Recheck cooperative cancellation before acquiring metadata evidence.
		if cancelled := ctx.Err(); cancelled != nil {
			return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, cancelled))
		}
		f, metadataErr := openRegularMetadata(s.input, rel)
		if metadataErr != nil {
			return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, metadataErr))
		}
		info, statErr := f.Stat()
		closeErr := f.Close()
		if metadataErr = errors.Join(statErr, closeErr, ctx.Err()); metadataErr != nil {
			return outputSource{}, outputDiagnostic("SOURCE", errors.Join(diagnostic, metadataErr))
		}
		return outputSource{state: outputSourceDenied, witness: info}, outputDiagnostic("SOURCE", diagnostic)
	}
	return outputSource{}, outputDiagnostic("SOURCE", fmt.Errorf("cannot establish source absence: %w", err))
}

// absentOutputEvidence records only a stable mismatch or a missing owned file.
// A nil witness means missing. Unsafe, oversized, changing or unreadable files
// produce diagnostics, never a claim that their bytes were externally edited.
type absentOutputEvidence struct {
	file    OwnedFile
	witness fs.FileInfo
}

func (s *Store) scanAbsentOutput(ctx context.Context, j Job, raw string) error {
	ownershipErr := checkAbsentOwnershipFields(ctx, raw)
	if len(j.Owned) == 0 && ownershipErr == nil {
		return nil
	}
	source, sourceErr := s.outputSourceCheck(ctx, j.Source)
	if source.state != outputSourceAbsent && source.state != outputSourceDenied {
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
	var readErr error
	for _, file := range owned {
		h, witness, err := scanHash(ctx, s.output, file.Path)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			if evidence == nil {
				evidence = &absentOutputEvidence{file: file}
			}
			continue
		}
		if err != nil {
			// Keep one diagnostic, but do not hide an independently missing
			// or stably mismatched later file behind an unreadable earlier one.
			readErr = fmt.Errorf("cannot assess owned output %q: %w", file.Path, err)
			continue
		}
		if h != file.Hash && evidence == nil {
			evidence = &absentOutputEvidence{file: file, witness: witness}
		}
	}
	return evidence, readErr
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
	if nowSource.state != outputSourceAbsent && nowSource.state != outputSourceDenied {
		return errors.Join(sourceErr, errors.New("source became readable or uncertain during owned output check; result discarded for ordinary discovery"))
	}
	if nowSource.state != source.state || (source.state == outputSourceDenied && !sameSource(source.witness, nowSource.witness)) {
		return errors.Join(sourceErr, errors.New("source changed during owned output check; result discarded"))
	}
	f, err := openRegular(s.output, evidence.file.Path)
	if evidence.witness == nil {
		if err == nil {
			f.Close()
			return errors.New("owned output reappeared during check; result discarded")
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("cannot confirm missing owned output: %w", err)
		}
	} else {
		if err != nil {
			return fmt.Errorf("cannot confirm owned output witness: %w", err)
		}
		now, statErr := f.Stat()
		f.Close()
		if statErr != nil {
			return statErr
		}
		if !sameSource(evidence.witness, now) {
			return errors.New("owned output changed during check; result discarded")
		}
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
