package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
	"github.com/Pnakoryn/livery/internal/paths"
)

const personalGo = "---\ndescription: my own version\n---\n\nPERSONAL-BODY\n"

func writePersonal(t *testing.T, configDir string, files map[string]string) {
	t.Helper()
	writeFiles(t, filepath.Join(configDir, "personal"), files)
}

// A project install says, once, that the personal layer holding one of its items is not applied.
func TestProjectSetupSaysThePersonalLayerIsNotApplied(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env, proj := projEnv(t)
	writePersonal(t, paths.ConfigDir(env), map[string]string{
		"instructions/go.md":        personalGo,
		"skills/review/SKILL.md":    "---\nname: review\ndescription: mine\n---\n\nmine\n",
		"instructions/only-mine.md": "mine\n", // not in the bundle: not named
	})
	out := setupProject(t, env, src)
	got := linesWith(out, "personal layer")
	const want = `note    your personal layer ~/.config/livery/personal is not applied in a project, so the shared version of instruction "go", skill "review" is installed here; to change it in this project, change it in the shared repository`
	if len(got) != 1 || got[0] != want {
		t.Errorf("notes = %q, want %q\n%s", got, want, out)
	}
	if data, _ := os.ReadFile(filepath.Join(proj, ".kiro/steering/go.md")); strings.Contains(string(data), "PERSONAL-BODY") {
		t.Errorf("the personal version was installed in the project: %s", data)
	}
	if _, out, _ = runUpdate(t, env, "--project", "--plan"); len(linesWith(out, "personal layer")) != 1 {
		t.Errorf("update --plan should say it too:\n%s", out)
	}
}

// Without a personal layer, or with one that holds nothing this install writes, nothing is said;
// a broken personal file does not stop a project install.
func TestProjectSetupQuietWithoutAPersonalOverride(t *testing.T) {
	t.Parallel()
	for name, personal := range map[string]map[string]string{
		"none":          nil,
		"unrelated":     {"instructions/only-mine.md": "mine\n"},
		"broken":        {"mcp/bad.json": "{"},
		"other harness": {"kiro/agents/x.json": "{}"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := files("skill v1\n")
			f["base/kiro/agents/x.json"] = `{"name":"x"}`
			src := enginetest.Source(t, f, "v0.1.0")
			env, _ := projEnv(t)
			if personal != nil {
				writePersonal(t, paths.ConfigDir(env), personal)
			}
			code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--channel", "stable", "--harness", "claude")
			if code != 0 || strings.Contains(out, "personal layer") {
				t.Errorf("exit %d, want 0 and no personal note:\n%s%s", code, out, errs)
			}
		})
	}
}

// The control: on the machine the personal layer still wins, and no note is printed.
func TestMachineSetupStillPrefersThePersonalLayer(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	writePersonal(t, paths.ConfigDir(env), map[string]string{"instructions/go.md": personalGo})
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro")
	if code != 0 || strings.Contains(out, "not applied in a project") {
		t.Fatalf("exit %d: %s%s", code, out, errs)
	}
	if data, _ := os.ReadFile(filepath.Join(env.Home, ".kiro/steering/go.md")); !strings.Contains(string(data), "PERSONAL-BODY") {
		t.Errorf("the personal version should win on the machine: %s", data)
	}
}
