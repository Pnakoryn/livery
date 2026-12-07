package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

// upstream creates a git repository standing for separately cloned content and returns its
// path and commit.
func upstream(t *testing.T) (dir, commit string) {
	t.Helper()
	dir = enginetest.Source(t, map[string]string{"vendored/SKILL.md": "---\nname: vendored\ndescription: d\n---\nx\n"})
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return dir, strings.TrimSpace(string(out))
}

func prerequisiteFiles(pre string) map[string]string {
	f := files("skill v1\n")
	f["teams/web/prerequisites/vendor-skills.json"] = pre
	f["teams/api/prerequisites/vendor-skills.json"] = pre // two teams may need the same one
	return f
}

// A prerequisite is checked, listed and installs nothing; doctor reports it ok when present at
// its commit, and as a finding naming the upstream and the commit when missing or elsewhere.
func TestPrerequisiteLifecycle(t *testing.T) {
	t.Parallel()
	up, commit := upstream(t)
	pre := `{"path": "~/vendor", "upstream": "https://example.com/vendor/skills.git", "commit": "` + commit + `"}`
	src := enginetest.Source(t, prerequisiteFiles(pre), "v0.1.0")
	env := enginetest.Env(t)

	if code, out := runCheck(t, src); code != 0 || strings.Contains(out, "team overlap") {
		t.Fatalf("check: exit %d, want 0 and no overlap for a shared prerequisite:\n%s", code, out)
	}
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "web", "--team", "api")
	if code != 0 || strings.Contains(out, "vendor") {
		t.Fatalf("setup: exit %d, want 0 and nothing written for the prerequisite:\n%s%s", code, out, errs)
	}
	if _, err := os.Lstat(filepath.Join(env.Home, "vendor")); err == nil {
		t.Fatal("setup must not create the prerequisite")
	}
	_, out, _ = runCLI(t, env, "", false, "list", "--installed")
	if !strings.Contains(out, "prerequisite") || !strings.Contains(out, "vendor-skills") {
		t.Errorf("list --installed should show the prerequisite:\n%s", out)
	}

	doctorLine := func() (int, string) {
		t.Helper()
		code, out, _ := runDoctor(t, env)
		got := linesWith(out, "prerequisite vendor-skills:")
		if len(got) != 1 {
			t.Fatalf("want one prerequisite line:\n%s", out)
		}
		return code, got[0]
	}
	// Missing.
	if code, line := doctorLine(); code != 1 || !hasAll(line, "finding", "~/vendor is missing", "https://example.com/vendor/skills.git", commit, "livery doctor") {
		t.Errorf("missing: exit %d: %s", code, line)
	}
	// Present through a link into the clone, at the commit.
	if err := os.Symlink(up, filepath.Join(env.Home, "vendor")); err != nil {
		t.Fatal(err)
	}
	if code, line := doctorLine(); code != 0 || !hasAll(line, "ok", "~/vendor is at "+commit[:12]) {
		t.Errorf("at the commit: exit %d: %s", code, line)
	}
	// The clone moved on.
	enginetest.Commit(t, up, map[string]string{"vendored/NEW.md": "n\n"}, "")
	if code, line := doctorLine(); code != 1 || !hasAll(line, "finding", "the release expects "+commit[:12], "checkout "+commit) {
		t.Errorf("elsewhere: exit %d: %s", code, line)
	}
}

// Without a commit only presence is checked; a pinned path outside a git checkout is a finding;
// a path below the project root is checked in project scope only.
func TestPrerequisitePresenceAndScope(t *testing.T) {
	t.Parallel()
	f := files("skill v1\n")
	f["base/prerequisites/plain.json"] = `{"path": "~/plain", "upstream": "the vendor's installer"}`
	f["base/prerequisites/pinned.json"] = `{"path": "~/pinned", "upstream": "u", "commit": "` + strings.Repeat("a", 40) + `"}`
	f["base/prerequisites/local.json"] = `{"path": "tools/gen", "upstream": "u"}`
	f["livery.json"] = `{"schema": 1, "supported_scopes": ["machine", "project"]}`
	src := enginetest.Source(t, f, "v0.1.0")

	env := enginetest.Env(t)
	for _, d := range []string{"plain", "pinned"} {
		if err := os.MkdirAll(filepath.Join(env.Home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro"); code != 0 {
		t.Fatalf("setup: %d %s%s", code, out, errs)
	}
	code, out, _ := runDoctor(t, env)
	for _, want := range []string{
		"ok       prerequisite plain: ~/plain is present (from the vendor's installer)",
		"finding  prerequisite pinned: ~/pinned is not in its own git checkout",
		"info     prerequisite local: tools/gen is below a project root; it is checked by livery doctor --project",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor: missing %q:\n%s", want, out)
		}
	}
	if code != 1 {
		t.Errorf("doctor exit %d, want 1 for the pinned finding", code)
	}

	penv, proj := projEnv(t)
	if code, out, errs := runSetup(t, penv, "", false, "--project", "--source", src, "--channel", "stable", "--harness", "kiro"); code != 0 {
		t.Fatalf("setup --project: %d %s%s", code, out, errs)
	}
	_, out, _ = runDoctor(t, penv, "--project")
	if !strings.Contains(out, "finding  prerequisite local: tools/gen is missing") {
		t.Errorf("doctor --project should check the relative path:\n%s", out)
	}
	if err := os.MkdirAll(filepath.Join(proj, "tools", "gen"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, out, _ = runDoctor(t, penv, "--project"); !strings.Contains(out, "ok       prerequisite local: tools/gen is present") {
		t.Errorf("doctor --project with the folder:\n%s", out)
	}
}

// A pinned file is checked in the checkout that holds it; a pinned folder whose only enclosing
// repository is the project itself is not in its own checkout, so the project's commit is never
// compared (and the advice never touches the project).
func TestPrerequisiteFileAndEnclosingRepository(t *testing.T) {
	t.Parallel()
	up, commit := upstream(t)
	f := files("skill v1\n")
	f["base/prerequisites/file.json"] = `{"path": "~/vendored.md", "upstream": "u", "commit": "` + commit + `"}`
	f["base/prerequisites/sub.json"] = `{"path": "vendor/skills", "upstream": "u", "commit": "` + commit + `"}`
	f["livery.json"] = `{"schema": 1, "supported_scopes": ["machine", "project"]}`
	src := enginetest.Source(t, f, "v0.1.0")

	env, proj := projEnv(t)
	if err := os.Symlink(filepath.Join(up, "vendored", "SKILL.md"), filepath.Join(env.Home, "vendored.md")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", proj, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", proj, "commit", "-q", "--allow-empty", "-m", "p").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(proj, "vendor", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--channel", "stable", "--harness", "kiro"); code != 0 {
		t.Fatalf("setup --project: %d %s%s", code, out, errs)
	}
	_, out, _ := runDoctor(t, env, "--project")
	for _, want := range []string{
		"ok       prerequisite file: ~/vendored.md is at " + commit[:12],
		"finding  prerequisite sub: vendor/skills is not in its own git checkout",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "checkout "+commit) {
		t.Errorf("the advice must not check out the commit in the project:\n%s", out)
	}
}

// When git refuses the checkout (here a broken config; another user's repository is the same
// case), doctor says what git says instead of telling the developer to get the content again.
func TestPrerequisiteCheckoutGitRefuses(t *testing.T) {
	t.Parallel()
	up, commit := upstream(t)
	f := files("skill v1\n")
	f["base/prerequisites/vendor.json"] = `{"path": "~/vendor", "upstream": "https://example.com/v.git", "commit": "` + commit + `"}`
	src := enginetest.Source(t, f, "v0.1.0")
	env := enginetest.Env(t)
	if err := os.Symlink(up, filepath.Join(env.Home, "vendor")); err != nil {
		t.Fatal(err)
	}
	cfg, err := os.OpenFile(filepath.Join(up, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.WriteString("[core\nbroken"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Close(); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro"); code != 0 {
		t.Fatalf("setup: %d %s%s", code, out, errs)
	}
	code, out, _ := runDoctor(t, env)
	got := linesWith(out, "prerequisite vendor:")
	if code != 1 || len(got) != 1 || !hasAll(got[0], "finding", "~/vendor: git cannot read its checkout: bad config", "safe.directory", "livery doctor") ||
		strings.Contains(got[0], "get it from") {
		t.Errorf("exit %d, lines %q", code, got)
	}
}

// Two teams with the same name but a different pin clash like any other item.
func TestPrerequisiteDifferentPinsClash(t *testing.T) {
	t.Parallel()
	f := prerequisiteFiles(`{"path": "~/vendor", "upstream": "u"}`)
	f["teams/api/prerequisites/vendor-skills.json"] = `{"path": "~/vendor", "upstream": "u", "commit": "` + strings.Repeat("b", 40) + `"}`
	f["livery.json"] = `{"schema": 1, "team_combinations": [["api", "web"]]}`
	dir := t.TempDir()
	writeFiles(t, dir, f)
	code, out := runCheck(t, dir)
	if code != 1 || !hasAll(out, "team:api: prerequisites/vendor-skills.json and team:web: prerequisites/vendor-skills.json: the same item in two teams") {
		t.Errorf("exit %d, want 1 naming both teams:\n%s", code, out)
	}
}

// A link in a layer stays a finding: a prerequisite is the supported route, not a link.
func TestCheckStillRefusesALink(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.Symlink("go.md", filepath.Join(dir, "base", "instructions", "linked.md")); err != nil {
		t.Skipf("this filesystem does not support links: %v", err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !hasAll(out, "is a link", "base/instructions/linked.md") {
		t.Fatalf("exit %d: a link must stay a finding naming the file: %s", code, out)
	}
}
