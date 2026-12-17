package paths

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CreateError is returned by WriteAtomic when the temporary file cannot be created.
type CreateError struct{ Err error }

func (e *CreateError) Error() string { return e.Err.Error() }
func (e *CreateError) Unwrap() error { return e.Err }

// CheckError is returned by WriteAtomic when check failed: the file was not replaced.
type CheckError struct{ Err error }

func (e *CheckError) Error() string { return e.Err.Error() }
func (e *CheckError) Unwrap() error { return e.Err }

// WriteAtomic is WriteAtomicIn with a root opened at the directory of path.
func WriteAtomic(path string, data []byte, mode os.FileMode, pattern string, check func() error) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return &CreateError{err}
	}
	defer func() { _ = root.Close() }()
	return WriteAtomicIn(root, filepath.Base(path), data, mode, pattern, check)
}

// WriteAtomicIn writes data to a temporary file next to name (named after pattern, whose last
// "*" is replaced by a random string, as with os.CreateTemp), syncs it, renames it over name with
// the given mode and syncs the directory (syncDir). Every step goes through root, so nothing is
// written outside it, also not through a link that appears during the run. The directory of name
// must exist. check, when not nil, runs right before the rename; its error comes back as a
// *CheckError. The temporary file is removed on failure. Other errors are the raw I/O errors,
// a *CreateError when the temporary file cannot be created.
func WriteAtomicIn(root *os.Root, name string, data []byte, mode os.FileMode, pattern string, check func() error) error {
	dir := filepath.Dir(name)
	tmp, tmpName, err := createTemp(root, dir, pattern)
	if err != nil {
		return &CreateError{err}
	}
	defer func() { _ = root.Remove(tmpName) }() // no-op after a successful rename
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Chmod(mode)
	}
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil && check != nil {
		if err := check(); err != nil {
			return &CheckError{err}
		}
	}
	if werr == nil {
		werr = root.Rename(tmpName, name)
	}
	if werr == nil {
		syncDir(root, dir)
	}
	return werr
}

// createTemp creates a new file in dir below root, named after pattern as os.CreateTemp does.
func createTemp(root *os.Root, dir, pattern string) (*os.File, string, error) {
	prefix, suffix, found := strings.CutLast(pattern, "*")
	if !found {
		prefix, suffix = pattern, ""
	}
	for range 10000 {
		name := filepath.Join(dir, prefix+strconv.FormatUint(rand.Uint64(), 36)+suffix)
		f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, name, err
	}
	return nil, "", &fs.PathError{Op: "createtemp", Path: filepath.Join(dir, pattern), Err: fs.ErrExist}
}

// syncDir makes a rename in dir durable: without it, after a power loss the lock can be on disk
// while a file it records is not. Best effort: the rename is done, and some file systems refuse
// to sync a folder.
func syncDir(root *os.Root, dir string) {
	d, err := root.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
