package source

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

// ExportRef resolves ref in a local repository and exports the commit into scratch.
// The caller supplies and cleans up scratch. A fresh bare repository keeps checkout
// files, local attributes and replace refs out of the archive.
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

	repo := filepath.Join(scratch, "repo.git")
	format := "sha1"
	if len(commit) == 64 {
		format = "sha256"
	}
	if _, se, err := runGit("", "init", "--bare", "-q", "--object-format="+format, repo); err != nil {
		return "", "", exit.Environmentf("cannot initialize temporary repository %s: %s; check Git and the temporary directory, then run %s", repo, gitReason(se), retry)
	}
	// A worktree or a subdirectory can resolve refs, but fetch needs the Git directory.
	out, se, err := runGit(dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", "", exit.Environmentf("cannot locate the Git directory for %s: %s; then run %s", dir, gitReason(se), retry)
	}
	local := strings.TrimSuffix(out, "\n")
	if se, err := fetchRefs(repo, local); err != nil {
		return "", "", exit.Environmentf("cannot fetch local repository %s: %s; check the repository, then run %s", dir, gitReason(se), retry)
	}
	// A detached or otherwise unadvertised commit may be absent from the mirrored refs.
	if _, _, err := runGit(repo, "cat-file", "-e", commit+"^{commit}"); err != nil {
		if _, se, err := runGit(repo, "fetch", "-q", "--no-tags", "--", local, commit); err != nil {
			return "", "", exit.Environmentf("cannot fetch commit %s from %s: %s; check the repository, then run %s", commit, dir, gitReason(se), retry)
		}
	}
	tree = filepath.Join(scratch, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		return "", "", exit.Environmentf("cannot create %s: %v; check the temporary directory, then run %s", tree, err, retry)
	}
	return commit, tree, archiveCommit(repo, commit, tree, true, retry)
}
