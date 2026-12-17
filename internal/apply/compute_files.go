package apply

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/lock"
)

// CheckDestinations validates the rendered file tree without reading installed files.
func CheckDestinations(plans []adapter.Plan, project string) error {
	_, _, err := wantedFiles(plans, project)
	return err
}

// personalHint is the part of a hint that points to the personal layer; a project has none.
func personalHint(project string) string {
	if project != "" {
		return ""
	}
	return " or your personal layer"
}

func wantedFiles(plans []adapter.Plan, project string) (map[string]adapter.File, []string, error) {
	hint := personalHint(project)
	wanted := map[string]adapter.File{}
	var order []string
	for _, p := range plans {
		for _, f := range p.Files {
			path := filepath.Clean(f.Path)
			if prev, ok := wanted[path]; ok {
				return nil, nil, exit.Findingf("%s: wanted twice, by %s and by %s; remove one of them from the shared repository%s, then run livery check", path, prev.Origin, f.Origin, hint)
			}
			wanted[path] = f
			order = append(order, path)
		}
	}

	// Entries at the same path share a settings file. Each distinct settings path
	// occupies a file in the same tree as the standalone files.
	origins := make(map[string]string, len(wanted))
	for _, path := range order {
		origins[path] = wanted[path].Origin
	}
	var settings []string
	for _, p := range plans {
		for _, e := range p.Entries {
			path := filepath.Clean(e.Path)
			if f, ok := wanted[path]; ok {
				return nil, nil, exit.Findingf("%s: wanted as a standalone file by %s and as shared settings by %s; move or remove one in the shared repository%s, then run livery check", path, f.Origin, e.Origin, hint)
			}
			if _, ok := origins[path]; !ok {
				origins[path] = e.Origin
				settings = append(settings, path)
			}
		}
	}
	for _, path := range append(order, settings...) {
		for child := path; ; {
			parent := filepath.Dir(child)
			if parent == child {
				break
			}
			if origin, ok := origins[parent]; ok {
				return nil, nil, exit.Findingf("%s: wanted as a file by %s and as a directory for %s by %s; move or remove one in the shared repository%s, then run livery check", parent, origin, path, origins[path], hint)
			}
			child = parent
		}
	}
	return wanted, order, nil
}

// Git records the owner executable bit in project checkouts.
const projectExecBit = 0o100

func isExecutable(mode fs.FileMode, project bool) bool {
	if project {
		return mode&projectExecBit != 0
	}
	return mode&0o111 != 0
}

type recordedFile struct {
	sum        string
	executable bool
	modeKnown  bool
}

func (f recordedFile) modeChanged(executable bool) bool {
	return f.modeKnown && f.executable != executable
}

func computeFiles(wanted map[string]adapter.File, order []string, old lock.Lock, scope lock.Scope, res *Result) ([]Action, error) {
	owned := map[string]recordedFile{}
	for p, sum := range old.Files {
		executable, known := old.Executable[p]
		owned[scope.Load(p)] = recordedFile{sum, executable, known}
	}

	// Both scopes record the executable bit of every owned file (a machine lock written by
	// livery 0.5.0 or older has none: the next run that writes the lock records them).
	if len(wanted) > 0 {
		res.Lock.Executable = map[string]bool{}
	}
	var actions []Action
	for _, path := range order {
		f := wanted[path]
		a := Action{Path: path, New: f.Data, Exec: f.Exec, Origin: f.Origin}
		newSum := lock.Sum(f.Data)
		disk, present, blocked, mode, err := readFile(path, res.linkRoots(), res.bound())
		if err != nil {
			if res.collectPlanningError(err) {
				continue
			}
			return nil, err
		}
		if blocked && clearedByRun(path, wanted, owned, res) {
			blocked = false
			a.afterRemove = true
		}
		recorded, isOwned := owned[path]
		st := state{Blocked: blocked, Present: present, Owned: isOwned}
		if present {
			a.Old = disk
			diskSum := lock.Sum(disk)
			a.oldExec = isExecutable(mode, scope.Project != "")
			a.ModeChanged = recorded.modeChanged(a.oldExec)
			st.MatchesWanted = diskSum == newSum && a.oldExec == f.Exec
			st.MatchesRecorded = isOwned && diskSum == recorded.sum
			// If the bytes already match the release, a clean or unrecorded mode can be updated.
			if isOwned && !a.ModeChanged && diskSum == newSum {
				st.MatchesRecorded = true
			}
		}
		res.checkMode(path, present, mode)
		d := decide(true, st, res.adopt)
		if a.ModeChanged {
			d = decision{actEdited, recordOld}
		}
		a.Op, _ = d.op(Write, Remove)
		a.Missing = !present && !blocked && isOwned
		if sum, ok := d.sum(newSum, recorded.sum); ok {
			p := key(scope, path)
			res.Lock.Files[p] = sum
			if res.Lock.Executable != nil {
				if d.Record == recordWanted {
					res.Lock.Executable[p] = f.Exec
				} else if executable, ok := old.Executable[p]; ok {
					res.Lock.Executable[p] = executable
				}
			}
		}
		actions = append(actions, a)
	}

	for path, recorded := range owned {
		if _, ok := wanted[path]; ok {
			continue
		}
		disk, present, blocked, mode, err := readFile(path, res.linkRoots(), res.bound())
		if err != nil {
			if res.collectPlanningError(err) {
				continue
			}
			return nil, err
		}
		res.checkMode(path, present, mode)
		if !present && !blocked && res.strictRetry != "" {
			res.drift = append(res.drift, Action{Op: MissingOwned, Path: path})
		}
		// Blocked: something else (a directory, a symbolic link) took the place of the file: it
		// is the user's now. Absent: already gone, nothing to do and no longer owned.
		st := state{Blocked: blocked, Present: present, Owned: true}
		executable := isExecutable(mode, scope.Project != "")
		modeChanged := present && recorded.modeChanged(executable)
		st.MatchesRecorded = present && !modeChanged && lock.Sum(disk) == recorded.sum
		if op, ok := decide(false, st, false).op(Write, Remove); ok {
			actions = append(actions, Action{Op: op, Path: path, Old: disk, oldExec: executable, ModeChanged: modeChanged})
		}
	}
	return actions, nil
}

func (r *Result) checkMode(path string, present bool, mode fs.FileMode) {
	if r.strictRetry == "" || !present {
		return
	}
	if recorded, ok := r.Old.Executable[key(r.Scope(), path)]; ok && recorded != isExecutable(mode, r.Project != "") {
		r.drift = append(r.drift, Action{Op: ModeDrift, Path: path})
	}
}

// errNotCleared stops the walk of clearedByRun at an entry this run does not remove.
var errNotCleared = errors.New("not removed by this run")

// removedByRun reports whether this run removes the file at path: livery owns it, it is not
// wanted any more, and it is a regular file (not behind a link) as recorded.
func removedByRun(path string, wanted map[string]adapter.File, owned map[string]recordedFile, res *Result) bool {
	recorded, ok := owned[path]
	if !ok {
		return false
	}
	if _, ok := wanted[path]; ok {
		return false
	}
	disk, present, blocked, mode, err := readFile(path, res.linkRoots(), res.bound())
	return err == nil && present && !blocked && lock.Sum(disk) == recorded.sum && !recorded.modeChanged(isExecutable(mode, res.Project != ""))
}

// clearedByRun reports whether what blocks the wanted file at path is removed by this run, so
// the file can be written after the removals: (a) the nearest existing ancestor of path is a
// regular file this run removes (a file that becomes a folder); (b) path is a directory whose
// every entry below it, at any depth, is a regular file this run removes, and that holds no
// empty folder (a folder that becomes a file). A link anywhere never counts.
func clearedByRun(path string, wanted map[string]adapter.File, owned map[string]recordedFile, res *Result) bool {
	if linkedElement(path, res.linkRoots(), res.bound()) != "" {
		return false
	}
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		for p := filepath.Dir(path); filepath.Dir(p) != p; p = filepath.Dir(p) {
			fi, err := os.Lstat(p)
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			return err == nil && fi.Mode().IsRegular() && removedByRun(p, wanted, owned, res)
		}
		return false
	case err != nil || !fi.IsDir():
		return false
	}
	var dirs []string
	holds := map[string]bool{} // directories with a removed file below them
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if !d.Type().IsRegular() || !removedByRun(p, wanted, owned, res) {
			return errNotCleared
		}
		for dir := filepath.Dir(p); !holds[dir]; dir = filepath.Dir(dir) {
			holds[dir] = true
			if dir == path {
				break
			}
		}
		return nil
	})
	if err != nil {
		return false
	}
	for _, d := range dirs {
		if !holds[d] {
			return false
		}
	}
	return len(dirs) > 0
}

// linkedElement returns the first path element of path that is a symbolic link, checking every
// element strictly below the innermost root in roots that contains path, down to and including
// path itself. The root and everything above it are never checked: a harness folder may be a
// link. For a path inside no root (a file left from a harness folder that has since moved) every
// element strictly below bound is checked, or every element of the path when it is not below
// bound (the home directory, or the project root in project scope). It returns "" when no
// element is a link; an element that does not exist or cannot be
// read ends the check (the caller's own Lstat of path reports it).
func linkedElement(path string, roots []string, bound string) string {
	var elems []string
	switch root := innermostRoot(path, roots); {
	case root != "":
		for p := path; inside(root, p); p = filepath.Dir(p) {
			elems = append(elems, p)
		}
	case bound != "" && inside(filepath.Clean(bound), path):
		for p := path; inside(filepath.Clean(bound), p); p = filepath.Dir(p) {
			elems = append(elems, p)
		}
	default:
		for p := filepath.Clean(path); filepath.Dir(p) != p; p = filepath.Dir(p) {
			elems = append(elems, p)
		}
	}
	for i := len(elems) - 1; i >= 0; i-- {
		fi, err := os.Lstat(elems[i])
		if err != nil {
			return ""
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return elems[i]
		}
	}
	return ""
}

// readFile reads path. present is false when it does not exist; blocked is true when the path
// is a directory, or it or a path element linkedElement checks is a symbolic link, or a parent
// is not a directory, so livery writes no file there. A link is never followed: its target may
// be anywhere on the machine.
func readFile(path string, roots []string, bound string) (data []byte, present, blocked bool, mode fs.FileMode, err error) {
	if linkedElement(path, roots, bound) != "" {
		return nil, false, true, 0, nil
	}
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		return nil, false, true, 0, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, false, 0, nil
	case err != nil:
		return nil, false, false, 0, exit.Environmentf("%s: cannot read: %v; check its permissions, then run livery again", path, err)
	case !fi.Mode().IsRegular():
		return nil, false, true, 0, nil
	}
	data, err = readIn(path, roots, bound)
	if err != nil {
		return nil, false, false, 0, linkAppeared(path, roots, bound, "livery",
			exit.Environmentf("%s: cannot read: %v; check its permissions, then run livery again", path, err))
	}
	return data, true, false, fi.Mode(), nil
}
