package source

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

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
