package source

import (
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

// AnyIgnored reports whether Git ignores any of the paths relative to dir.
// The check is advisory, so an unavailable Git or working tree produces no hint.
func AnyIgnored(dir string, paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	matched, err := checkIgnored(dir, paths)
	var status *exec.ExitError
	if matched || !errors.As(err, &status) || status.ExitCode() != 128 {
		return matched
	}

	// check-ignore aborts the batch on paths inside a submodule. Retry using
	// only paths that the containing repository can classify.
	index, _, err := runGit(dir, "ls-files", "--stage", "-z")
	if err != nil {
		return false
	}
	submodules := make(map[string]bool)
	for entry := range strings.SplitSeq(index, "\x00") {
		mode, name, ok := strings.Cut(entry, "\t")
		if ok && strings.HasPrefix(mode, "160000 ") {
			submodules[name] = true
		}
	}
	remaining := make([]string, 0, len(paths))
	for _, name := range paths {
		parent := path.Dir(name)
		for parent != "." && !submodules[parent] {
			parent = path.Dir(parent)
		}
		if parent == "." {
			remaining = append(remaining, name)
		}
	}
	if len(remaining) == 0 || len(remaining) == len(paths) {
		return false
	}
	matched, _ = checkIgnored(dir, remaining)
	return matched
}

func checkIgnored(dir string, paths []string) (bool, error) {
	var input strings.Builder
	for _, path := range paths {
		input.WriteString("./") // A leading colon in a filename must be treated literally.
		input.WriteString(path)
		input.WriteByte(0)
	}
	out, _, err := runGitInput(dir, strings.NewReader(input.String()), "check-ignore", "-z", "--stdin")
	// Git can confirm matches before aborting on a later path.
	return out != "", err
}

// ExportRef resolves ref in a local repository and exports the commit into scratch.
// The caller supplies and cleans up scratch.
func ExportRef(dir, ref, scratch string) (commit, tree string, err error) {
	const retry = "livery check --ref REF DIR"
	if _, err := gitPath(); err != nil {
		return "", "", err
	}
	out, _, err := runGit(dir, "--no-replace-objects", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	commit = strings.TrimSpace(out)
	if err != nil || !ValidCommit(commit) {
		return "", "", exit.Usagef("cannot resolve --ref %q to a commit in %s; pass a Git repository and a commit or ref: %s", ref, dir, retry)
	}

	out, se, err := runGit(dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", "", exit.Environmentf("cannot locate the Git directory for %s: %s; then run %s", dir, gitReason(se), retry)
	}
	repo := strings.TrimSuffix(out, "\n")
	tree = filepath.Join(scratch, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		return "", "", exit.Environmentf("cannot create %s: %v; check the temporary directory, then run %s", tree, err, retry)
	}
	return commit, tree, exportCommit(repo, commit, tree, true, retry)
}
