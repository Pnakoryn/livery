package apply

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/paths"
)

// anchor returns the folder linkedElement checks path below: the innermost of roots that holds
// path, else bound when path is below it, else the folder of path.
func anchor(path string, roots []string, bound string) string {
	if root := innermostRoot(path, roots); root != "" {
		return root
	}
	if bound != "" && inside(filepath.Clean(bound), path) {
		return filepath.Clean(bound)
	}
	return filepath.Dir(path)
}

// openAnchor opens an os.Root at anchor(path, roots, bound) and returns it with path relative to
// it. Every read, write, folder creation, rename and removal of an install goes through such a
// root: the Lstat checks before it find a link, and the root keeps a link that appears after
// them from taking the operation outside the folder. The anchor itself is opened by path: a
// harness folder on a machine may be a link.
func openAnchor(path string, roots []string, bound string) (*os.Root, string, error) {
	dir := anchor(path, roots, bound)
	name, err := filepath.Rel(dir, path)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", err
	}
	return root, name, nil
}

// linkAppeared is the error for an operation on path that failed: the changedWhileRunning
// Finding naming the link when a path element is now a link (os.Root refuses to follow one out
// of its folder, so a link that appeared after the checks fails the operation), else envErr.
func linkAppeared(path string, roots []string, bound, next string, envErr error) error {
	if link := linkedElement(path, roots, bound); link != "" {
		return changedWhileRunning(next, link)
	}
	return envErr
}

// readIn reads path through openAnchor.
func readIn(path string, roots []string, bound string) ([]byte, error) {
	root, name, err := openAnchor(path, roots, bound)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(name)
}

// writeAtomic writes data to a temporary file next to path and renames it over path, creating
// parent directories (0755), all through openAnchor. check, when not nil, runs right before the
// rename; its error stops the write.
func writeAtomic(path string, data []byte, mode os.FileMode, r Result, check func() error) error {
	next := r.UpdateCmd()
	dir := filepath.Dir(path)
	if check != nil {
		// Before the folder is created: a blocker that came back during the run (an old file
		// where a folder is needed) is a "changed while livery was running" Finding, not an
		// environment error from MkdirAll.
		if err := check(); err != nil {
			return err
		}
	}
	base := anchor(path, r.linkRoots(), r.bound())
	if err := os.MkdirAll(base, 0o755); err != nil { // a harness folder not made yet
		return exit.Environmentf("%s: cannot create the directory: %v; check its permissions, then run %s", base, err, next)
	}
	failed := func(err error) error { return linkAppeared(path, r.linkRoots(), r.bound(), next, err) }
	root, name, err := openAnchor(path, r.linkRoots(), r.bound())
	if err != nil {
		return failed(exit.Environmentf("%s: cannot open: %v; check its permissions, then run %s", base, err, next))
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return failed(exit.Environmentf("%s: cannot create the directory: %v; check its permissions, then run %s", dir, err, next))
	}
	err = paths.WriteAtomicIn(root, name, data, mode, "."+filepath.Base(path)+".livery-*", check)
	var ce *paths.CheckError
	if errors.As(err, &ce) {
		return ce.Err
	}
	if err != nil {
		var cr *paths.CreateError
		if errors.As(err, &cr) {
			err = cr.Err
		}
		return failed(exit.Environmentf("%s: cannot write: %v; check its permissions, then run %s", path, err, next))
	}
	return nil
}

// removeFile removes path, then the directories it leaves empty inside its root (see pruneDirs;
// project is the project root in project scope, else ""), all through openAnchor. check, when not
// nil, runs right before the removal; its error stops it.
func removeFile(path string, r Result, check func() error) error {
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	root, name, err := openAnchor(path, r.linkRoots(), r.bound())
	if err == nil {
		err = root.Remove(name)
		_ = root.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return linkAppeared(path, r.linkRoots(), r.bound(), r.UpdateCmd(),
			exit.Environmentf("%s: cannot remove: %v; check its permissions, then run %s", path, err, r.UpdateCmd()))
	}
	pruneDirs(path, r.Roots, r.Project)
	return nil
}

// pruneDirs removes the empty parent directories of path upward, only directories strictly
// inside the innermost root that contains path. The root itself and anything outside every root
// stay. It stops at the first parent that is not a real directory: a link is never removed,
// whatever it points to.
//
// In project scope (project set) it also removes nothing when any element strictly below the
// project root, a harness folder included, is a link.
func pruneDirs(path string, roots []string, project string) {
	root := innermostRoot(path, roots)
	if root == "" || linkedElement(filepath.Dir(path), roots, "") != "" ||
		project != "" && linkedElement(filepath.Dir(path), nil, project) != "" {
		// Behind a link: the directories are not livery's, and the link itself is never removed.
		return
	}
	base := root // in project scope the project root: the harness folder may become a link
	if project != "" {
		base = filepath.Clean(project)
	}
	r, err := os.OpenRoot(base)
	if err != nil {
		return
	}
	defer func() { _ = r.Close() }()
	for dir := filepath.Dir(path); inside(root, dir); dir = filepath.Dir(dir) {
		name, err := filepath.Rel(base, dir)
		if err != nil {
			return
		}
		fi, err := r.Lstat(name)
		if err != nil || !fi.IsDir() { // a link, or not a directory
			return
		}
		if r.Remove(name) != nil { // not empty, or not ours to remove
			return
		}
	}
}

// innermostRoot returns the longest root in roots that path is strictly below, or "".
func innermostRoot(path string, roots []string) string {
	root := ""
	for _, r := range roots {
		r = filepath.Clean(r)
		if inside(r, path) && len(r) > len(root) {
			root = r
		}
	}
	return root
}

// inside reports whether p is strictly below root.
func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel)
}
