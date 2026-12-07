package source

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// HeadCommit tells a folder outside any checkout (or one with no commit) from a checkout git
// refuses, and gives git's own reason for the second.
func TestHeadCommit(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	root := t.TempDir()

	repo := filepath.Join(root, "repo")
	git(t, root, "init", "-q", "-b", "main", repo)
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "c")
	want := git(t, repo, "rev-parse", "HEAD")
	if commit, top, err := HeadCommit(filepath.Join(repo, ".git", "..")); err != nil || commit != want || top == "" {
		t.Errorf("checkout: %q %q %v, want %q", commit, top, err, want)
	}

	plain := filepath.Join(root, "plain")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(root, "empty")
	git(t, root, "init", "-q", "-b", "main", empty)
	for name, dir := range map[string]string{"not a checkout": plain, "no commit": empty, "no folder": filepath.Join(root, "none")} {
		if _, _, err := HeadCommit(dir); !errors.Is(err, ErrNotCheckout) {
			t.Errorf("%s: err %v, want ErrNotCheckout", name, err)
		}
	}

	broken := filepath.Join(root, "broken")
	git(t, root, "init", "-q", "-b", "main", broken)
	f, err := os.OpenFile(filepath.Join(broken, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("[core\nbroken"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, err = HeadCommit(broken)
	if err == nil || errors.Is(err, ErrNotCheckout) || !strings.Contains(err.Error(), "bad config") || strings.HasPrefix(err.Error(), "fatal:") {
		t.Errorf("refused checkout: err %v, want git's reason without fatal:", err)
	}
}

// Under a translated locale git still answers in English for HeadCommit, so a plain folder is
// not mistaken for a refused checkout.
func TestHeadCommitIgnoresTheLocale(t *testing.T) {
	gitEnv(t)
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de")
	dir := t.TempDir()
	if _, stderr, _ := runGit(dir, "rev-parse", "HEAD"); strings.Contains(stderr, "not a git repository") {
		t.Skip("git does not translate its messages here (no German locale), so there is nothing to show")
	}
	if _, _, err := HeadCommit(dir); !errors.Is(err, ErrNotCheckout) {
		t.Errorf("err %v, want ErrNotCheckout", err)
	}
}
