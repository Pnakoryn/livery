package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

// scopedBundle has base limited to machines, team proj limited to projects and team web in both.
func scopedBundle(t *testing.T, layerScopes string) string {
	t.Helper()
	f := files("skill v1\n")
	f["livery.json"] = `{"schema": 1, "supported_scopes": ["machine", "project"]` + layerScopes + `}`
	f["teams/proj/instructions/proj.md"] = "proj rules\n"
	f["teams/web/instructions/web.md"] = "web rules\n"
	f["teams/ops/instructions/ops.md"] = "ops rules\n"
	return enginetest.Source(t, f, "v0.1.0")
}

// base and ops install only on machines, proj only in projects, web in both.
const scopes = `, "layer_scopes": {"base": ["machine"], "teams": {"proj": ["project"], "ops": ["machine"]}}`

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A machine install gets base and machine teams; a team limited to projects is refused, naming
// where it installs (#87).
func TestLayerScopesMachine(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, scopes)
	env := enginetest.Env(t)
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "proj")
	if code != 2 || !hasAll(errs, `--team: team "proj" installs only in a project`, "livery setup --project with a --team for every team it should have, proj included") {
		t.Fatalf("exit %d, want 2 naming the scope: %s%s", code, out, errs)
	}
	code, out, errs = runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "web")
	if code != 0 {
		t.Fatalf("setup: exit %d: %s%s", code, out, errs)
	}
	for p, want := range map[string]bool{".kiro/steering/go.md": true, ".kiro/steering/web.md": true, ".kiro/steering/proj.md": false} {
		if got := exists(filepath.Join(env.Home, p)); got != want {
			t.Errorf("%s installed = %v, want %v", p, got, want)
		}
	}
}

// A project install skips base when it is limited to machines, installs project teams, and is
// refused when it would install nothing.
func TestLayerScopesProject(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, scopes)
	env, proj := projEnv(t)
	project := []string{"--project", "--source", src, "--channel", "stable", "--harness", "kiro"}
	code, out, errs := runSetup(t, env, "", false, project...)
	if code != 2 || !hasAll(errs, "installs base only on a machine", "would write nothing", "livery setup --project --team <team>") {
		t.Fatalf("no team: exit %d, want 2: %s%s", code, out, errs)
	}
	code, out, errs = runSetup(t, env, "", false, append(project, "--team", "proj", "--team", "web")...)
	if code != 0 {
		t.Fatalf("setup --project: exit %d: %s%s", code, out, errs)
	}
	for p, want := range map[string]bool{".kiro/steering/proj.md": true, ".kiro/steering/web.md": true, ".kiro/steering/go.md": false, ".kiro/skills/review/SKILL.md": false} {
		if got := exists(filepath.Join(proj, p)); got != want {
			t.Errorf("%s installed = %v, want %v", p, got, want)
		}
	}
	_, out, _ = runCLI(t, env, "", false, "list", "--installed", "--project")
	if strings.Contains(out, "base") {
		t.Errorf("list --installed shows base items the project does not have:\n%s", out)
	}
	// list shows the items this scope can install; base and the machine-only team are named
	// with their scope and the setup that installs them, without their items (#94).
	_, out, _ = runCLI(t, env, "", false, "list", "--project")
	if strings.Contains(out, "instruction  go\n") || strings.Contains(out, "instruction  ops\n") || !hasAll(out, "team proj *", "team web *") {
		t.Errorf("list --project:\n%s", out)
	}
}

// list marks each layer layer_scopes limits, and names a layer the scope cannot install
// instead of leaving it out (#94).
func TestListNamesEachLayersScope(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, scopes)
	env := enginetest.Env(t)
	code, out, errs := runList(t, env, "--source", src)
	if code != 0 {
		t.Fatalf("list: exit %d: %s%s", code, out, errs)
	}
	_, layers, _ := strings.Cut(out, "\n")
	const machine = `  base  (machine only)
    instruction  go
    mcp          github
    skill        review
  team ops  (machine only)
    instruction  ops
  team proj  (project only)
    installs only in a project: livery setup --project with a --team for every team the project should have, proj included
  team web
    instruction  web
`
	if layers != machine {
		t.Errorf("list:\n%s\nwant:\n%s", layers, machine)
	}

	env, _ = projEnv(t)
	if code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--channel", "stable", "--harness", "kiro", "--team", "proj"); code != 0 {
		t.Fatalf("setup --project: exit %d: %s%s", code, out, errs)
	}
	code, out, errs = runList(t, env, "--project")
	if code != 0 {
		t.Fatalf("list --project: exit %d: %s%s", code, out, errs)
	}
	_, layers, _ = strings.Cut(out, "\n")
	const project = `  base  (machine only)
    installs only on a machine: livery setup
  team ops  (machine only)
    installs only on a machine: livery setup with a --team for every team the machine should have, ops included
  team proj *  (project only)
    instruction  proj
  team web
    instruction  web
`
	if layers != project {
		t.Errorf("list --project:\n%s\nwant:\n%s", layers, project)
	}
}

// A saved team that the release limits to the other scope is named with the config file it
// comes from, not as a --team the user did not pass.
func TestLayerScopesSetupSavedTeamNamesConfig(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, "")
	env := enginetest.Env(t)
	if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "proj"); code != 0 {
		t.Fatalf("setup: exit %d: %s%s", code, out, errs)
	}
	f := files("skill v1\n")
	f["livery.json"] = `{"schema": 1, "supported_scopes": ["machine", "project"]` + scopes + `}`
	f["teams/proj/instructions/proj.md"] = "proj rules\n"
	enginetest.Commit(t, src, f, "v0.2.0")
	code, out, errs := runSetup(t, env, "", false)
	if code != 2 || strings.Contains(errs, "--team:") || !hasAll(errs, `team "proj" installs only in a project`, "config.json", "pass --team") {
		t.Fatalf("exit %d, want 2 naming the config: %s%s", code, out, errs)
	}
}

// A bundle without layer_scopes installs base and any team in both scopes, as before.
func TestLayerScopesAbsentInstallsEverywhere(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, "")
	env, proj := projEnv(t)
	if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "proj"); code != 0 {
		t.Fatalf("machine: exit %d: %s%s", code, out, errs)
	}
	if code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--channel", "stable", "--harness", "kiro"); code != 0 {
		t.Fatalf("project: exit %d: %s%s", code, out, errs)
	}
	if !exists(filepath.Join(env.Home, ".kiro/steering/proj.md")) || !exists(filepath.Join(proj, ".kiro/steering/go.md")) {
		t.Error("without layer_scopes, base and teams install in both scopes")
	}
}

// A saved team that a new release limits to the other scope stops update, naming the config.
func TestLayerScopesUpdateSavedTeamOutOfScope(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, "")
	env := enginetest.Env(t)
	if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "proj"); code != 0 {
		t.Fatalf("setup: exit %d: %s%s", code, out, errs)
	}
	f := files("skill v1\n")
	f["livery.json"] = `{"schema": 1, "supported_scopes": ["machine", "project"]` + scopes + `}`
	f["teams/proj/instructions/proj.md"] = "proj rules\n"
	f["teams/web/instructions/web.md"] = "web rules\n"
	enginetest.Commit(t, src, f, "v0.2.0")
	code, out, errs := runUpdate(t, env)
	if code != 2 || !hasAll(errs, `team "proj" installs only in a project`, "fix teams in", "config.json") {
		t.Fatalf("exit %d, want 2 naming the config: %s%s", code, out, errs)
	}
}

// check renders each scope with only its layers, and reports a layer_scopes team that does not
// exist, a scope supported_scopes lacks, and a combination whose teams never share a scope.
func TestCheckLayerScopes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, manifest string
		code           int
		want           []string
	}{
		{"valid", `{"schema": 1, "layer_scopes": {"base": ["machine"], "teams": {"api": ["project"]}}}`, 0, []string{"ok       render kiro"}},
		{"unknown team", `{"schema": 1, "layer_scopes": {"teams": {"nope": ["project"]}}}`, 1, []string{`layer_scopes lists team "nope", which is not in teams/`}},
		{"scope not supported", `{"schema": 1, "supported_scopes": ["machine"], "layer_scopes": {"base": ["project"]}}`, 1, []string{"layer_scopes base lists project, which supported_scopes does not"}},
		{"never together", `{"schema": 1, "team_combinations": [["api", "web"]], "layer_scopes": {"teams": {"api": ["project"], "web": ["machine"]}}}`, 1, []string{"team_combinations entry [api, web] is never installed together"}},
		{"clash in one scope", `{"schema": 1, "team_combinations": [["api", "clash"]], "layer_scopes": {"base": ["machine"], "teams": {"api": ["project"], "clash": ["project"]}}}`, 1, []string{"in project scope, with team combination api, clash", "the same item in two teams"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := checkCopy(t)
			writeFiles(t, dir, map[string]string{
				"livery.json":                         c.manifest,
				"teams/web/instructions/web.md":       "web rules\n",
				"teams/clash/skills/openapi/SKILL.md": "---\nname: openapi\ndescription: The same skill as team api.\n---\n\nx\n",
			})
			code, out := runCheck(t, dir)
			if code != c.code || !hasAll(out, c.want...) {
				t.Fatalf("exit %d, want %d and %q:\n%s", code, c.code, c.want, out)
			}
		})
	}
}

// A project install whose base is limited to machines says so, in setup and doctor, while this
// machine has no livery install from the same source; once it has one, nothing is said (#93).
func TestLayerScopesProjectNamesMachineBase(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, scopes)
	env, _ := projEnv(t)
	const head = "base installs only on a machine (layer_scopes in livery.json) and "
	note := head + "this machine has no livery install, so this project gets only its teams; install base with livery setup --source " + src
	code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--channel", "stable", "--harness", "kiro", "--team", "proj")
	if code != 0 || strings.Count(out, "note    "+note+"\n") != 1 {
		t.Fatalf("setup --project: exit %d, want the note once: %s%s", code, out, errs)
	}
	if code, out, errs := runDoctor(t, env, "--project"); code != 0 || !strings.Contains(out, "info     scope: "+note+"\n") {
		t.Errorf("doctor --project: exit %d, want the scope line: %s%s", code, out, errs)
	}

	// A machine install from another source does not have this base: say so, without a
	// setup --source that would move the machine install.
	other := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	if code, out, errs := runSetup(t, env, "", false, "--source", other, "--harness", "kiro"); code != 0 {
		t.Fatalf("setup other: exit %d: %s%s", code, out, errs)
	}
	code, out, errs = runUpdate(t, env, "--project")
	if want := head + "this machine's livery install is from " + other + ", so this project gets only its teams of " + src; code != 0 || !strings.Contains(out, "note    "+want+"\n") {
		t.Errorf("update --project: exit %d, want %q: %s%s", code, want, out, errs)
	}

	if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro"); code != 0 {
		t.Fatalf("setup: exit %d: %s%s", code, out, errs)
	}
	if code, out, errs := runUpdate(t, env, "--project"); code != 0 || strings.Contains(out, "base installs only") {
		t.Errorf("update --project after a machine install: exit %d, want 0 and no note: %s%s", code, out, errs)
	}
	if code, out, errs := runDoctor(t, env, "--project"); code != 0 || strings.Contains(out, "scope:") {
		t.Errorf("doctor --project after a machine install: exit %d, want 0 and no scope line: %s%s", code, out, errs)
	}
}

// A machine install whose base is limited to projects says so.
func TestLayerScopesMachineNamesProjectBase(t *testing.T) {
	t.Parallel()
	src := scopedBundle(t, `, "layer_scopes": {"base": ["project"]}`)
	env := enginetest.Env(t)
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "web")
	if code != 0 || !strings.Contains(out, "note    base installs only in a project (layer_scopes in livery.json), so this machine gets only its teams; in each repository that should have base, run livery setup --project\n") {
		t.Errorf("setup: exit %d: %s%s", code, out, errs)
	}
}
