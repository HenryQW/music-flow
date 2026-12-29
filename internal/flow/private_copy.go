package flow

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// private_copies names each check-, lookup- and fingerprint- copy in staging
// before its folder exists, so startup recognizes what a hard stop left.
// scan- copies have their own records in scan_intents.
const privateCopySchema = `CREATE TABLE IF NOT EXISTS private_copies(directory TEXT PRIMARY KEY, name TEXT NOT NULL,
  root TEXT NOT NULL CHECK(root IN ('input', 'output')), source TEXT NOT NULL);`

type privateCopy struct{ directory, name, root, source string }

// createPrivateCopy records and creates a staging folder for one copy of
// source, a path below the input or output root. The caller removes the copy,
// then calls remove, which keeps the record of a folder that is not empty.
func (s *Store) createPrivateCopy(prefix, root, source, name string) (dir string, remove func(), err error) {
	op, err := newScanOperation()
	if err != nil {
		return "", nil, err
	}
	c := privateCopy{prefix + op, name, root, source}
	if _, err = s.db.Exec("INSERT INTO private_copies(directory, name, root, source) VALUES(?, ?, ?, ?)", c.directory, c.name, c.root, c.source); err != nil {
		return "", nil, err
	}
	dir = filepath.Join(s.OutputPath, ".staging", c.directory)
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", nil, errors.Join(err, s.forgetPrivateCopy(c))
	}
	return dir, func() {
		err := os.Remove(dir)
		if err == nil {
			err = s.forgetPrivateCopy(c)
		}
		if err != nil {
			logPrivateStagingRemoval(strings.TrimSuffix(prefix, "-"), dir, err)
		}
	}, nil
}

// forgetPrivateCopy first makes the removal durable: a folder that returns
// after a power loss would have no record.
func (s *Store) forgetPrivateCopy(c privateCopy) error {
	if err := syncDir(s.output, ".staging"); err != nil {
		return err
	}
	_, err := s.db.Exec("DELETE FROM private_copies WHERE directory=?", c.directory)
	return err
}

// removeInterruptedCopies removes the private copies that a hard stop left.
// What startup cannot prove to be its own copy stays, with its record.
func (s *Store) removeInterruptedCopies() error {
	rows, err := s.db.Query("SELECT directory, name, root, source FROM private_copies ORDER BY directory")
	if err != nil {
		return err
	}
	defer rows.Close()
	var copies []privateCopy
	for rows.Next() {
		var c privateCopy
		if err = rows.Scan(&c.directory, &c.name, &c.root, &c.source); err != nil {
			return err
		}
		copies = append(copies, c)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, c := range copies {
		s.removeInterruptedCopy(c, func() error { return s.forgetPrivateCopy(c) })
	}
	return s.removeInterruptedScans()
}

func (s *Store) removeInterruptedScans() error {
	rows, err := s.db.Query("SELECT id, body FROM scan_intents WHERE typeof(body)='blob' AND length(body)<=? ORDER BY id LIMIT ?", scanIntentBodyLimit, scanIntentListLimit)
	if err != nil {
		return err
	}
	defer rows.Close()
	var intents []scanIntent
	for rows.Next() {
		var i scanIntent
		if err = rows.Scan(&i.id, &i.body); err != nil {
			return err
		}
		intents = append(intents, i)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, i := range intents {
		r, ok := decodeScanIntent(i.body)
		if !ok {
			continue
		}
		s.removeInterruptedCopy(privateCopy{r.Staging, "source" + strings.ToLower(filepath.Ext(r.Source)), "input", r.Source}, func() error {
			if err := syncDir(s.output, ".staging"); err != nil {
				return err
			}
			return s.retireScanIntent(i)
		})
	}
	return nil
}

func (s *Store) removeInterruptedCopy(c privateCopy, forget func() error) {
	size, err := s.removeOwnCopy(c)
	if err == nil {
		err = forget()
	}
	if err != nil {
		log.Printf("kept interrupted private copy %s: %v", c.directory, withoutPath(err))
		return
	}
	log.Printf("removed interrupted private copy %s: %d bytes", c.directory, size)
}

var errNotOwnCopy = errors.New("the folder or its source changed since the copy started; the files were kept")

// withoutPath keeps source and folder paths out of the log.
func withoutPath(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}

// removeOwnCopy removes the recorded folder when it holds at most the recorded
// file, and that file repeats its source from the first byte. An interrupted
// copy is shorter than the source, so no byte is lost with it.
func (s *Store) removeOwnCopy(c privateCopy) (int64, error) {
	parent, err := openDirectory(s.output, ".staging")
	if err != nil {
		return 0, err
	}
	defer parent.Close()
	dir, err := openConfinedAt(parent, c.directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil // Stopped before the folder existed or after its removal.
	}
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(2)
	if err != nil && err != io.EOF {
		return 0, err
	}
	var size int64
	if len(names) != 0 {
		// A stop during a removal leaves the private name of removeOwned.
		if len(names) > 1 || names[0] != c.name && !strings.HasPrefix(names[0], c.name+".remove-") {
			return 0, errNotOwnCopy
		}
		root := s.input
		if c.root == "output" {
			root = s.output
		}
		copied, err := openConfinedAt(dir, names[0], unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, false)
		if err != nil {
			return 0, err
		}
		defer copied.Close()
		info, err := copied.Stat()
		if err != nil {
			return 0, err
		}
		source, err := openRegular(root, c.source)
		if err != nil {
			return 0, err
		}
		defer source.Close()
		if err = checkStartOf(source, copied); err != nil {
			return 0, err
		}
		if err = removeOwned(dir, names[0], info); err != nil {
			return 0, err
		}
		size = info.Size()
	}
	return size, unix.Unlinkat(int(parent.Fd()), c.directory, unix.AT_REMOVEDIR)
}

// checkStartOf accepts part when source starts with all of its bytes.
func checkStartOf(source, part io.Reader) error {
	want, got := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, partErr := io.ReadFull(part, got)
		if partErr != nil && partErr != io.EOF && partErr != io.ErrUnexpectedEOF {
			return partErr
		}
		if _, err := io.ReadFull(source, want[:n]); err == io.EOF || err == io.ErrUnexpectedEOF {
			return errNotOwnCopy
		} else if err != nil {
			return err
		}
		if !bytes.Equal(want[:n], got[:n]) {
			return errNotOwnCopy
		}
		if partErr != nil {
			return nil
		}
	}
}
