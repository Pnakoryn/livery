package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

func TestSetupProjectDestination(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	for _, tc := range []struct {
		name, input, flag                  string
		child, interactive, nested, notice bool
	}{
		{name: "at Git root", interactive: true},
		{name: "script default", child: true, nested: true, notice: true},
		{name: "script chooses Git root", child: true, flag: "--project-root=git"},
		{name: "script chooses nested project", child: true, flag: "--project-root=cwd", nested: true},
		{name: "terminal defaults to Git root", child: true, interactive: true, input: "\n"},
		{name: "terminal chooses nested project", child: true, interactive: true, input: "2\n", nested: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := inRepo(t, enginetest.Env(t))
			root := env.Dir
			child := filepath.Join(root, "sub")
			if err := os.Mkdir(child, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.child {
				env.Dir = child
			}
			want, other := root, child
			if tc.nested {
				want, other = child, root
			}
			args := []string{"--project", "--source", src, "--harness", "kiro", "--team", "", "--strict"}
			if tc.flag != "" {
				args = append(args, tc.flag)
			}
			for _, plan := range []bool{true, false} {
				runArgs, input := args, tc.input
				if plan {
					runArgs = append(append([]string{}, args...), "--plan")
				} else if input != "" {
					input += "y\n"
				}
				code, out, errs := runSetup(t, env, input, tc.interactive, runArgs...)
				if code != 0 || !strings.Contains(out, "project: "+want+"\n") {
					t.Fatalf("plan=%v: exit %d: %s%s", plan, code, out, errs)
				}
				if got := strings.Contains(out, "Destination (1 or 2)"); got != (tc.interactive && tc.child) {
					t.Errorf("plan=%v: unexpected destination prompt state: %s", plan, out)
				}
				if got := strings.Contains(out, "Git worktree root: "+root); got != tc.notice {
					t.Errorf("plan=%v: unexpected nested install notice state: %s", plan, out)
				}
				if plan {
					if !strings.Contains(out, filepath.Join(want, ".livery/config.json")) {
						t.Errorf("plan does not name target config: %s", out)
					}
					if _, err := os.Stat(filepath.Join(want, ".livery")); !os.IsNotExist(err) {
						t.Fatalf("plan touched project state: %v", err)
					}
				} else if tc.input != "" && !strings.Contains(out, "--project-root=cwd --plan\n") {
					t.Errorf("full diff command does not pin the target: %s", out)
				}
			}
			if _, err := os.Stat(filepath.Join(other, ".livery")); !os.IsNotExist(err) {
				t.Errorf("setup touched the other destination: %v", err)
			}
			env.Dir = want
			if code, out, errs := runCLI(t, env, "", false, "doctor", "--project", "--offline"); code != 0 {
				t.Fatalf("offline doctor at target: exit %d: %s%s", code, out, errs)
			}
		})
	}
}

func TestSetupProjectDestinationInWorktree(t *testing.T) {
	t.Parallel()
	env := inRepo(t, enginetest.Env(t))
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	worktree := filepath.Join(t.TempDir(), "linked checkout")
	cmd := exec.Command("git", "worktree", "add", "--detach", worktree)
	cmd.Dir = env.Dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	env.Dir = filepath.Join(worktree, "sub")
	if err := os.Mkdir(env.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runSetup(t, env, "\ny\n", true, "--project", "--source", src, "--harness", "kiro", "--team", "")
	if code != 0 || !hasAll(out, "Git worktree root ("+worktree+")", "project: "+worktree+"\n",
		"full diff: cd "+argQuote(worktree)+" && livery setup") {
		t.Fatalf("worktree setup: exit %d: %s%s", code, out, errs)
	}
}

func TestSetupIgnoresEmptyAncestorGitMarker(t *testing.T) {
	t.Parallel()
	env := enginetest.Env(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	env.Dir = filepath.Join(root, "sub")
	if err := os.Mkdir(env.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runSetup(t, env, "", true)
	if code != 2 || !strings.HasPrefix(out, "Address of your team's shared repository") || !strings.Contains(errs, "pass --source") {
		t.Fatalf("setup: exit %d: %s%s", code, out, errs)
	}
	code, out, errs = runSetup(t, env, "", false, "--project", "--project-root=git")
	if code != 2 || !hasAll(errs, "--project-root=git found no Git worktree", env.Dir, "pass --project-root=cwd") {
		t.Fatalf("setup --project-root=git: exit %d: %s%s", code, out, errs)
	}
}

func TestSetupGitDestinationChecksLinkedProjectState(t *testing.T) {
	t.Parallel()
	env := inRepo(t, enginetest.Env(t))
	env.Dir = filepath.Join(env.Dir, "sub")
	if err := os.Mkdir(env.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(env.Dir, ".livery")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runSetup(t, env, "", false, "--project", "--project-root=git")
	if code != 1 || !strings.Contains(errs, link+": is a symbolic link") {
		t.Fatalf("setup --project-root=git: exit %d: %s%s", code, out, errs)
	}
}

func TestSetupGitDestinationThroughWorkingDirectoryAlias(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := inRepo(t, enginetest.Env(t))
	root := env.Dir
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	env.Dir = filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(sub, env.Dir); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runSetup(t, env, "", false, "--project", "--project-root=git", "--source", src, "--harness", "kiro")
	if code != 0 || !strings.Contains(out, "project: "+root+"\n") {
		t.Fatalf("setup from alias: exit %d: %s%s", code, out, errs)
	}
	if code, out, errs := runCLI(t, env, "", false, "doctor", "--project", "--offline"); code != 0 {
		t.Fatalf("offline doctor from alias: exit %d: %s%s", code, out, errs)
	}
}

func TestSetupRejectsEmptyProjectRoot(t *testing.T) {
	t.Parallel()
	env, _ := projEnv(t)
	code, out, errs := runSetup(t, env, "", false, "--project", "--project-root=")
	if code != 2 || !hasAll(errs, "--project-root", "pass --project-root=git or --project-root=cwd") {
		t.Fatalf("setup --project-root=: exit %d: %s%s", code, out, errs)
	}
}
