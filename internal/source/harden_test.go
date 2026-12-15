package source

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/exit"
)

// markerAbsent fails the test when the marker file exists: the command it guards ran.
func markerAbsent(t *testing.T, marker, what string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("%s ran a command: %s exists", what, marker)
	}
}

// userGitConfig points git at a global config with the given text, as a user's own config.
func userGitConfig(t *testing.T, text string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
}

// A plain http:// source is refused before git connects anywhere, also when the user's git config
// allows every protocol: it has no integrity and would send credentials in clear. Use https.
func TestResolveRefusesHTTPSource(t *testing.T) {
	gitEnv(t)
	userGitConfig(t, "[protocol]\n\tallow = always\n")
	_, err := Resolve(t.TempDir(), "http://127.0.0.1:1/shared.git", "stable", "")
	if ee := wantCode(t, err, exit.Environment); !strings.Contains(ee.Message, "transport 'http' not allowed") {
		t.Errorf("message %q does not say that http is not allowed", ee.Message)
	}
}

// A source address that names a command (ext::) is refused although the user's git config allows
// every protocol, and so does GIT_ALLOW_PROTOCOL; the command does not run.
func TestResolveRefusesExtSourceWhateverTheUserConfig(t *testing.T) {
	gitEnv(t)
	for name, setup := range map[string]func(t *testing.T){
		"protocol.allow=always": func(t *testing.T) { userGitConfig(t, "[protocol]\n\tallow = always\n") },
		"protocol.ext.allow=always": func(t *testing.T) {
			userGitConfig(t, "[protocol \"ext\"]\n\tallow = always\n")
		},
		"GIT_ALLOW_PROTOCOL=ext": func(t *testing.T) { t.Setenv("GIT_ALLOW_PROTOCOL", "ext") },
		"GIT_ALLOW_PROTOCOL=file:ext": func(t *testing.T) {
			t.Setenv("GIT_ALLOW_PROTOCOL", "file:ext")
		},
	} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			marker := filepath.Join(t.TempDir(), "marker")
			addr := "ext::touch " + marker

			// The control: with this config plain git runs the command, so the test can tell.
			ctrl := exec.Command("git", "-c", "protocol.ext.allow=always", "ls-remote", "--", addr)
			ctrl.Env = GitEnv()
			_ = ctrl.Run()
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("control: git did not run the ext:: command (%v); the test proves nothing", err)
			}
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}

			_, err := Resolve(t.TempDir(), addr, "stable", "")
			_ = wantCode(t, err, exit.Environment)
			markerAbsent(t, marker, "Resolve")
		})
	}
}

// remoteEnv sets GIT_PROTOCOL_FROM_USER=0 and GIT_ALLOW_PROTOCOL in every case: livery's
// transports, or the part of the user's own GIT_ALLOW_PROTOCOL that is one of them.
func TestRemoteEnv(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "")
	if err := os.Unsetenv("GIT_ALLOW_PROTOCOL"); err != nil {
		t.Fatal(err)
	}
	if env := remoteEnv(); !slices.Equal(env, []string{"GIT_PROTOCOL_FROM_USER=0", "GIT_ALLOW_PROTOCOL=https:ssh:git:file"}) {
		t.Errorf("unset: %v", env)
	}
	for in, want := range map[string]string{
		"ext":           "",
		"":              "",
		"https:ext:fd":  "https",
		"file:ssh":      "file:ssh",
		"http:ext:git":  "git",
		"https:ssh:foo": "https:ssh",
	} {
		t.Setenv("GIT_ALLOW_PROTOCOL", in)
		env := remoteEnv()
		if !slices.Contains(env, "GIT_PROTOCOL_FROM_USER=0") || !slices.Contains(env, "GIT_ALLOW_PROTOCOL="+want) {
			t.Errorf("GIT_ALLOW_PROTOCOL=%q: %v, want GIT_ALLOW_PROTOCOL=%q", in, env, want)
		}
	}
}

// The transports livery documents still work with protocol.allow=never in the user's config:
// a folder (file transport) and a file:// address.
func TestResolveKnownTransportsWorkWithRestrictiveUserConfig(t *testing.T) {
	repo := newRepo(t)
	userGitConfig(t, "[protocol]\n\tallow = never\n")
	t.Setenv("GIT_ALLOW_PROTOCOL", "https:ssh:git:file")
	for name, addr := range map[string]string{"folder": repo, "file://": "file://" + repo} {
		res, err := Resolve(t.TempDir(), addr, "stable", "")
		if err != nil || res.Tag != "v0.10.0" {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
}

// A project repository (or a --ref repository) that unpacked with its own .git/config naming a
// core.fsmonitor program: livery's git calls do not run it.
func TestProjectRepositoryFsmonitorDoesNotRun(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	repo := filepath.Join(dir, "project")
	git(t, dir, "init", "-q", "-b", "main", repo)
	write(t, repo, "a.txt", "one", 0o644)
	write(t, repo, ".gitignore", "ignored.txt\n", 0o644)
	commit(t, repo, "1")
	marker := filepath.Join(dir, "marker")
	hook := filepath.Join(dir, "hook.sh")
	write(t, dir, "hook.sh", "#!/bin/sh\ntouch '"+marker+"'\nprintf '\\0'\n", 0o755)
	git(t, repo, "config", "core.fsmonitor", hook)

	// The control: git itself runs the program for these commands.
	for _, args := range [][]string{{"check-ignore", "-z", "--stdin"}, {"ls-files", "--stage", "-z"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Stdin = strings.NewReader("./a.txt\x00")
		_ = cmd.Run()
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("control: git %v did not run core.fsmonitor (%v); the test proves nothing", args, err)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}

	if !AnyIgnored(repo, []string{"ignored.txt"}) {
		t.Error("AnyIgnored: ignored.txt not reported as ignored")
	}
	markerAbsent(t, marker, "AnyIgnored (check-ignore)")
	if _, _, err := runGit(repo, "ls-files", "--stage", "-z"); err != nil {
		t.Fatal(err)
	}
	markerAbsent(t, marker, "ls-files")
	if _, _, err := HeadCommit(repo); err != nil {
		t.Fatal(err)
	}
	if root := WorktreeRoot(repo); root == "" {
		t.Error("WorktreeRoot: empty")
	}
	scratch := t.TempDir()
	if _, _, err := ExportRef(repo, "HEAD", scratch); err != nil {
		t.Fatal(err)
	}
	markerAbsent(t, marker, "project repository calls")
}

// A hook of the repository (core.hooksPath in its config) is not used by livery's own calls
// (a fetch into the cache runs reference-transaction hooks).
func TestRepositoryHooksDoNotRun(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	repo := filepath.Join(dir, "project")
	git(t, dir, "init", "-q", "-b", "main", repo)
	write(t, repo, "a.txt", "one", 0o644)
	commit(t, repo, "1")
	marker := filepath.Join(dir, "marker")
	hooks := filepath.Join(dir, "hooks")
	write(t, hooks, "reference-transaction", "#!/bin/sh\ntouch '"+marker+"'\n", 0o755)
	git(t, repo, "config", "core.hooksPath", hooks)

	// The control: git runs the hook for a ref update in the repository.
	git(t, repo, "update-ref", "refs/heads/control", "HEAD")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("control: git did not run the hook (%v); the test proves nothing", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	if _, _, err := runGit(repo, "update-ref", "refs/heads/livery", "HEAD"); err != nil {
		t.Fatal(err)
	}
	markerAbsent(t, marker, "runGit")
}
