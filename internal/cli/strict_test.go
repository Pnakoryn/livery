package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
	"github.com/Pnakoryn/livery/internal/lock"
)

func TestStrictAcceptsOwnedEditMatchingIncomingRelease(t *testing.T) {
	t.Parallel()
	const (
		skill      = ".claude/skills/review/SKILL.md"
		helper     = ".claude/skills/review/helper.sh"
		edit       = "skill v2\n"
		helperText = "#!/bin/sh\necho v2\n"
	)
	env, project := projEnv(t)
	src := enginetest.Source(t, files("skill v1\n"), "v1.0.0")
	if code, out, errs := runSetup(t, env, "", false, "--project", "--strict", "--source", src, "--harness", "claude"); code != 0 {
		t.Fatalf("initial setup: exit %d\n%s%s", code, out, errs)
	}
	strictWrite(t, project, skill, edit)
	skillPath := filepath.Join(project, skill)
	original, err := os.Stat(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runDoctor(t, env, "--project", "--offline"); code != 1 || !strings.Contains(out, skill+": content modified") {
		t.Fatalf("doctor before setup: exit %d\n%s%s", code, out, errs)
	}
	v2 := files(edit)
	v2["base/skills/review/helper.sh"] = helperText
	enginetest.Commit(t, src, v2, "v1.1.0")

	args := []string{"--project", "--strict", "--channel", "v1.1.0"}
	before := strictSnapshot(t, project, skill, ".livery/config.json", ".livery/lock.json")
	if code, out, errs := runSetup(t, env, "", false, append(args, "--plan")...); code != 0 {
		t.Fatalf("strict plan: exit %d\n%s%s", code, out, errs)
	}
	before.check(t, project)
	if _, err := os.Lstat(filepath.Join(project, helper)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("strict plan should leave helper absent: %v", err)
	}

	if code, out, errs := runSetup(t, env, "", false, args...); code != 0 {
		t.Fatalf("strict apply: exit %d\n%s%s", code, out, errs)
	}
	current, err := os.Stat(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(original, current) || strictRead(t, project, skill) != edit {
		t.Error("strict apply replaced or changed the matching skill")
	}
	if got := strictRead(t, project, helper); got != helperText {
		t.Errorf("helper content = %q, want %q", got, helperText)
	}
	l, found, err := lock.ReadIn(filepath.Join(project, ".livery/lock.json"), lock.Scope{Home: env.Home, Project: project})
	if err != nil || !found {
		t.Fatalf("read project lock: found %t, %v", found, err)
	}
	if l.Tag != "v1.1.0" || l.Channel != "v1.1.0" || l.Partial {
		t.Errorf("project lock: tag %q, channel %q, partial %t", l.Tag, l.Channel, l.Partial)
	}
	for path, content := range map[string]string{skill: edit, helper: helperText} {
		if got, want := l.Files[path], lock.Sum([]byte(content)); got != want {
			t.Errorf("lock checksum for %s = %q, want %q", path, got, want)
		}
	}
	if code, out, errs := runDoctor(t, env, "--project", "--offline"); code != 0 {
		t.Fatalf("doctor after setup: exit %d\n%s%s", code, out, errs)
	}
}

func TestStrictCoordinatedInstall(t *testing.T) {
	t.Parallel()
	const (
		skill     = ".claude/skills/review/SKILL.md"
		helper    = ".claude/skills/review/helper.sh"
		script    = ".claude/hooks/guard.sh"
		settings  = ".claude/settings.json"
		collision = ".claude/rules/clash.md"
	)
	for _, tc := range []struct {
		name, edited, blocker string
		setup                 bool
	}{
		{name: "edited skill and unowned collision", edited: skill, blocker: skill, setup: true},
		{name: "unowned collision", blocker: collision, setup: true},
		{name: "edited hook script with changed registration", edited: script, blocker: script},
		{name: "edited hook registration with changed script", edited: settings, blocker: settings + " hooks.PreToolUse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, project := projEnv(t)
			v1 := files("skill v1\n")
			v1["base/skills/review/helper.sh"] = "#!/bin/sh\necho v1\n"
			v1["base/claude/hooks/guard.sh"] = "#!/bin/sh\necho v1\n"
			const hook = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":".claude/hooks/guard.sh","onFailure":"block","timeout":5}]}]}}`
			v1["base/claude/settings/guard.json"] = hook
			src := enginetest.Source(t, v1, "v0.1.0")
			if code, out, errs := runSetup(t, env, "", false, "--project", "--strict", "--source", src, "--harness", "claude"); code != 0 {
				t.Fatalf("initial setup: exit %d\n%s%s", code, out, errs)
			}
			if tc.edited != "" {
				edited := "my edit\n"
				if tc.edited == settings {
					edited = strings.Replace(strictRead(t, project, settings), "Bash", "Read", 1)
				}
				if err := os.WriteFile(filepath.Join(project, tc.edited), []byte(edited), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			tracked := []string{".livery/config.json", ".livery/lock.json", skill, helper, script, settings}
			v2 := map[string]string{
				"base/skills/review/SKILL.md":     "skill v2\n",
				"base/skills/review/helper.sh":    "#!/bin/sh\necho v2\n",
				"base/claude/hooks/guard.sh":      "#!/bin/sh\necho v2\n",
				"base/claude/settings/guard.json": strings.Replace(hook, "timeout\":5", "timeout\":8", 1),
			}
			if tc.setup {
				v2["base/instructions/clash.md"] = "shared rules\n"
				if err := os.WriteFile(filepath.Join(project, collision), []byte("my rules\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				tracked = append(tracked, collision)
			}
			enginetest.Commit(t, src, v2, "v0.2.0")
			before := make(map[string]string)
			for _, name := range tracked {
				before[name] = strictRead(t, project, name)
			}
			for _, extra := range [][]string{{"--plan"}, nil} {
				args := append([]string{"--project", "--strict"}, extra...)
				var code int
				var out, errs string
				if tc.setup {
					code, out, errs = runSetup(t, env, "", false, append(args, "--channel", "v0.2.0")...)
				} else {
					code, out, errs = runUpdate(t, env, args...)
				}
				if code != 1 || !strings.Contains(out, tc.blocker) || !strings.Contains(errs, "--strict") {
					t.Fatalf("strict %v: exit %d\n%s%s", extra, code, out, errs)
				}
				if tc.setup && !strings.Contains(out, "kept, yours: "+collision) {
					t.Errorf("missing collision in output:\n%s", out)
				}
				for _, name := range tracked {
					if got := strictRead(t, project, name); got != before[name] {
						t.Errorf("strict %v changed %s", extra, name)
					}
				}
			}
			if tc.edited == "" {
				// Ordinary runs still apply unrelated changes. All owned content can match the
				// lock even though a conflicting destination prevented a complete install.
				if code, out, errs := runUpdate(t, env, "--project"); code != 0 {
					t.Fatalf("ordinary update: exit %d\n%s%s", code, out, errs)
				}
				if got := strictRead(t, project, helper); got != v2["base/skills/review/helper.sh"] {
					t.Errorf("ordinary update left helper at %q", got)
				}
				if code, out, errs := runDoctor(t, env, "--project", "--offline"); code != 1 || !strings.Contains(out, "records a partial install") {
					t.Fatalf("offline verification: exit %d\n%s%s", code, out, errs)
				}
				if err := os.Remove(filepath.Join(project, collision)); err != nil {
					t.Fatal(err)
				}
				if code, out, errs := runUpdate(t, env, "--project", "--strict"); code != 0 {
					t.Fatalf("strict retry: exit %d\n%s%s", code, out, errs)
				}
				if code, out, errs := runDoctor(t, env, "--project", "--offline"); code != 0 {
					t.Fatalf("offline verification after retry: exit %d\n%s%s", code, out, errs)
				}
			}
		})
	}
}

func strictRead(t *testing.T, project, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(project, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestStrictMissingOwnedContentAndMode(t *testing.T) {
	t.Parallel()
	env, project := projEnv(t)
	v1 := files("skill v1\n")
	v1["base/skills/review/helper.sh"] = "#!/bin/sh\necho v1\n"
	src := enginetest.Source(t, v1, "v0.1.0")
	if code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--harness", "claude"); code != 0 {
		t.Fatalf("setup: exit %d\n%s%s", code, out, errs)
	}
	const skill = ".claude/skills/review/SKILL.md"
	const helper = ".claude/skills/review/helper.sh"
	const settings = ".mcp.json"
	const obsolete = ".claude/rules/go.md"
	for _, name := range []string{skill, obsolete} {
		if err := os.Remove(filepath.Join(project, name)); err != nil {
			t.Fatal(err)
		}
	}
	strictWrite(t, project, settings, `{"mcpServers":{}}`)
	if err := os.Chmod(filepath.Join(project, helper), 0o644); err != nil {
		t.Fatal(err)
	}
	enginetest.Commit(t, src, map[string]string{
		"base/skills/review/SKILL.md": "skill v2\n",
		"base/instructions/go.md":     "",
		"base/instructions/new.md":    "new rule\n",
	}, "v0.2.0")
	before := strictSnapshot(t, project, helper, settings, ".livery/config.json", ".livery/lock.json")
	for _, flags := range [][]string{nil, {"--plan"}} {
		code, out, errs := runSetup(t, env, "", false, append([]string{"--project", "--strict", "--channel", "v0.2.0"}, flags...)...)
		if code != 1 || !strings.Contains(errs, "4 blocker(s)") {
			t.Fatalf("strict %v: exit %d\n%s%s", flags, code, out, errs)
		}
		for _, want := range []string{"missing: " + skill, "missing: " + obsolete, "missing: " + settings + " mcpServers.github", "executable bit modified: " + helper} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q:\n%s", want, out)
			}
		}
		before.check(t, project)
		if info, err := os.Stat(filepath.Join(project, helper)); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("strict changed helper mode: %v, %v", info, err)
		}
		if _, err := os.Lstat(filepath.Join(project, skill)); !os.IsNotExist(err) {
			t.Errorf("strict recreated missing skill: %v", err)
		}
	}
}

func TestStrictReportsIndependentDestinationErrors(t *testing.T) {
	t.Parallel()
	env, project := projEnv(t)
	v1 := files("skill v1\n")
	v1["base/claude/settings/guard.json"] = strictHook
	src := enginetest.Source(t, v1, "v0.1.0")
	if code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--harness", "claude"); code != 0 {
		t.Fatalf("setup: exit %d\n%s%s", code, out, errs)
	}
	const skill = ".claude/skills/review/SKILL.md"
	const clash = ".claude/rules/clash.md"
	strictWrite(t, project, skill, "edited skill\n")
	strictWrite(t, project, clash, "local rules\n")
	strictWrite(t, project, ".mcp.json", "{")
	settings := filepath.Join(project, ".claude/settings.json")
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "settings.json")
	strictWrite(t, filepath.Dir(outside), filepath.Base(outside), strictHook)
	if err := os.Symlink(outside, settings); err != nil {
		t.Fatal(err)
	}
	enginetest.Commit(t, src, map[string]string{
		"base/skills/review/SKILL.md": "skill v2\n",
		"base/instructions/clash.md":  "shared rules\n",
	}, "v0.2.0")
	before := strictSnapshot(t, project, skill, clash, ".mcp.json", ".livery/config.json", ".livery/lock.json")
	for _, flags := range [][]string{nil, {"--plan"}} {
		code, out, errs := runSetup(t, env, "", false, append([]string{"--project", "--strict", "--channel", "v0.2.0"}, flags...)...)
		if code != 1 || !strings.Contains(errs, "4 blocker(s)") {
			t.Fatalf("strict %v: exit %d\n%s%s", flags, code, out, errs)
		}
		for _, want := range []string{".mcp.json: not valid JSON", "settings.json: is a symbolic link", "edited by you: " + skill, "kept, yours: " + clash} {
			if strings.Count(out, want) != 1 {
				t.Errorf("want one blocker %q:\n%s", want, out)
			}
		}
		for _, line := range strings.Split(out, "\n") {
			retry := "livery setup --project --source " + argQuote(src) + ` --channel v0.2.0 --harness claude --team "" --strict`
			if strings.Contains(line, "kept, yours: "+clash) && !strings.Contains(line, retry) {
				t.Errorf("collision retry lost setup flags: %s", line)
			}
		}
		if strings.Contains(out+errs, "livery update") {
			t.Errorf("ordinary update suggested:\n%s%s", out, errs)
		}
		before.check(t, project)
		if target, err := os.Readlink(settings); err != nil || target != outside {
			t.Errorf("strict changed settings link: %q, %v", target, err)
		}
		if got := strictRead(t, filepath.Dir(outside), filepath.Base(outside)); got != strictHook {
			t.Errorf("strict modified link target: %q", got)
		}
	}
}

const strictHook = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":".claude/hooks/guard.sh","onFailure":"block","timeout":5}]}]}}`

func TestMachineReportsMissingManagedHookRegistration(t *testing.T) {
	t.Parallel()
	const (
		settings = ".claude/settings.json"
		script   = ".claude/hooks/guard.sh"
		bundled  = "base/claude/hooks/guard.sh"
		fragment = "base/claude/settings/guard.json"
	)
	for _, name := range []string{"deleted", "manually replaced"} {
		t.Run(name, func(t *testing.T) {
			env := enginetest.Env(t)
			v1 := files("skill v1\n")
			v1[fragment] = strictHook
			v1[bundled] = "#!/bin/sh\necho v1\n"
			src := enginetest.Source(t, v1, "v0.1.0")
			if code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "claude"); code != 0 {
				t.Fatalf("setup: exit %d\n%s%s", code, out, errs)
			}
			original := strictRead(t, env.Home, settings)
			edited := `{"hooks":{"PreToolUse":[]}}`
			if name == "manually replaced" {
				edited = strings.Replace(original, "Bash", "Read", 1)
			}
			strictWrite(t, env.Home, settings, edited)
			subject := "missing or modified: ~/" + settings + " hooks.PreToolUse["
			checkDrift := func() {
				t.Helper()
				if code, out, errs := runUpdate(t, env); code != 1 || !strings.Contains(out, subject) {
					t.Fatalf("update: exit %d\n%s%s", code, out, errs)
				}
				if got := strictRead(t, env.Home, settings); got != edited {
					t.Errorf("update changed the hook list: %s", got)
				}
				if !readLock(t, env).Partial {
					t.Error("update did not record a partial install")
				}
				code, out, errs := runDoctor(t, env)
				if code != 1 || !strings.Contains(out, subject) || !strings.Contains(out, "restore the recorded list element, then run livery update") || strings.Contains(out, "up to date") {
					t.Fatalf("doctor: exit %d\n%s%s", code, out, errs)
				}
			}
			checkDrift()
			const newScript = "#!/bin/sh\necho v2\n"
			enginetest.Commit(t, src, map[string]string{
				fragment: strings.Replace(strictHook, `"timeout":5`, `"timeout":8`, 1),
				bundled:  newScript,
			}, "v0.2.0")
			checkDrift()
			checkDrift()
			if got := strictRead(t, env.Home, script); got != newScript {
				t.Errorf("update did not install the new script: %q", got)
			}
			strictWrite(t, env.Home, settings, original)
			if code, out, errs := runUpdate(t, env); code != 0 {
				t.Fatalf("recovery update: exit %d\n%s%s", code, out, errs)
			}
			if got := strings.ReplaceAll(strictRead(t, env.Home, settings), " ", ""); !strings.Contains(got, `"timeout":8`) || strings.Count(got, `"command":`) != 1 {
				t.Errorf("recovery did not install exactly the replacement hook: %s", got)
			}
			if readLock(t, env).Partial {
				t.Error("recovery left the lock partial")
			}
			if code, out, errs := runDoctor(t, env); code != 0 {
				t.Fatalf("doctor after recovery: exit %d\n%s%s", code, out, errs)
			}
		})
	}
}

func TestOrdinaryProjectInstallReportsDeferredHookDriftUntilRestored(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		missing bool
		replace bool
	}{
		{name: "missing registration", missing: true},
		{name: "modified registration"},
		{name: "modified registration with replacement", replace: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, project := projEnv(t)
			v1 := files("skill v1\n")
			v1["base/claude/settings/guard.json"] = strictHook
			v1["base/claude/hooks/guard.sh"] = "#!/bin/sh\necho v1\n"
			src := enginetest.Source(t, v1, "v0.1.0")
			if code, out, errs := runSetup(t, env, "", false, "--project", "--source", src, "--harness", "claude"); code != 0 {
				t.Fatalf("setup: exit %d\n%s%s", code, out, errs)
			}
			const settings = ".claude/settings.json"
			original := strictRead(t, project, settings)
			edited := strings.Replace(original, "Bash", "Read", 1)
			if tc.missing {
				edited = `{"hooks":{"PreToolUse":[]}}`
			}
			strictWrite(t, project, settings, edited)
			const helper = "#!/bin/sh\necho helper\n"
			v2 := map[string]string{"base/skills/review/helper.sh": helper}
			if tc.replace {
				v2["base/claude/settings/guard.json"] = strings.Replace(strictHook, "timeout\":5", "timeout\":8", 1)
			}
			enginetest.Commit(t, src, v2, "v0.2.0")
			for _, command := range []string{"update", "setup"} {
				var code int
				var out, errs string
				if command == "update" {
					code, out, errs = runUpdate(t, env, "--project")
				} else {
					code, out, errs = runSetup(t, env, "", false, "--project")
				}
				if code != 1 || !strings.Contains(out, "missing or modified: "+settings) {
					t.Fatalf("ordinary %s: exit %d\n%s%s", command, code, out, errs)
				}
				if got := strictRead(t, project, settings); got != edited {
					t.Errorf("ordinary %s rewrote the hook list: %s", command, got)
				}
				if got := strictRead(t, project, ".claude/skills/review/helper.sh"); got != helper {
					t.Errorf("ordinary %s did not install the new helper: %q", command, got)
				}
				if code, out, errs := runDoctor(t, env, "--project", "--offline"); code != 1 || !strings.Contains(out, "records a partial install") {
					t.Fatalf("offline verification after %s: exit %d\n%s%s", command, code, out, errs)
				}
			}
			strictWrite(t, project, settings, original)
			if code, out, errs := runUpdate(t, env, "--project", "--strict"); code != 0 {
				t.Fatalf("strict recovery: exit %d\n%s%s", code, out, errs)
			}
			if code, out, errs := runDoctor(t, env, "--project", "--offline"); code != 0 {
				t.Fatalf("offline verification after recovery: exit %d\n%s%s", code, out, errs)
			}
		})
	}
}

func strictWrite(t *testing.T, project, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(project, name), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

type strictFiles map[string]string

func strictSnapshot(t *testing.T, project string, names ...string) strictFiles {
	t.Helper()
	snapshot := make(strictFiles, len(names))
	for _, name := range names {
		snapshot[name] = strictRead(t, project, name)
	}
	return snapshot
}

func (snapshot strictFiles) check(t *testing.T, project string) {
	t.Helper()
	for name, want := range snapshot {
		if got := strictRead(t, project, name); got != want {
			t.Errorf("strict changed %s", name)
		}
	}
}
