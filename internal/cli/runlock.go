package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/paths"
)

// runLockFile is run.lock in the cache folder: setup, update and uninstall hold an exclusive
// flock on it while they write, so two runs never fetch into the same cache at once. It is
// never deleted; the kernel releases the lock when the process ends, so a crashed run leaves
// no stale lock.
func runLockFile(env adapter.Env) string { return filepath.Join(paths.CacheDir(env), "run.lock") }

// scopeLockDir is the folder a run also holds an exclusive flock on, so two runs that write the
// same lock exclude each other even when their XDG_CACHE_HOME differs: the project root in
// project scope (it exists before the first setup, and locking it adds no file to the project),
// the folder of lock.json on a machine.
func scopeLockDir(env adapter.Env) string {
	if env.Project != "" {
		return env.Project
	}
	return filepath.Dir(paths.LockFile(env))
}

// takeRunLock takes the cache lock and the scope lock without waiting. The returned function
// releases both.
func takeRunLock(env adapter.Env, command string) (func(), error) {
	retry := command + projectArg(env)
	path := runLockFile(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, exit.Environmentf("%s: cannot create the directory: %v; check its permissions, then run livery %s", filepath.Dir(path), err, retry)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, exit.Environmentf("%s: cannot open: %v; check its permissions, then run livery %s", path, err, retry)
	}
	if err := flock(f, path, retry); err != nil {
		if errors.Is(err, errNoFlock) {
			return nil, exit.Environmentf("%s: cannot lock: %v; check the file system, then run livery %s", path, err, retry)
		}
		return nil, err
	}
	release := func() { unlock(f) }
	// The scope lock is best effort: a folder that does not exist yet (the first setup on a
	// machine) or a file system that cannot flock a folder (NFS needs a file open for writing)
	// leaves the cache lock alone, as before.
	dir := scopeLockDir(env)
	d, err := os.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return release, nil
	}
	if err != nil {
		release()
		return nil, exit.Environmentf("%s: cannot open: %v; check its permissions, then run livery %s", dir, err, retry)
	}
	if err := flock(d, dir, retry); err != nil {
		if errors.Is(err, errNoFlock) {
			return release, nil
		}
		release()
		return nil, err
	}
	return func() {
		unlock(d)
		release()
	}, nil
}

var errNoFlock = errors.New("not supported by the file system")

// flock takes an exclusive flock on f without waiting; on failure it closes f. Its error wraps
// errNoFlock when the file system cannot lock f.
func flock(f *os.File, path, retry string) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return nil
	}
	_ = f.Close()
	switch {
	case errors.Is(err, syscall.EWOULDBLOCK):
		return exit.Environmentf("another livery run is in progress (%s); wait for it to finish, then run livery %s", path, retry)
	case errors.Is(err, syscall.EBADF), errors.Is(err, syscall.ENOLCK), errors.Is(err, syscall.EOPNOTSUPP), errors.Is(err, syscall.EINVAL):
		return fmt.Errorf("%w: %w", errNoFlock, err)
	}
	return exit.Environmentf("%s: cannot lock: %v; check the file system, then run livery %s", path, err, retry)
}

func unlock(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
