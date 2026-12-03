package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/config"
	"github.com/Pnakoryn/livery/internal/engine/enginetest"
	"github.com/Pnakoryn/livery/internal/paths"
)

func TestAdoptionLifecycle(t *testing.T) {
	t.Parallel()
	const (
		skill             = "review\n"
		hook              = `{"hooks":[{"command":"guard","type":"command"}],"matcher":"Bash"}`
		personalHook      = `{"matcher":"Read","hooks":[{"type":"command","command":"personal"}]}`
		settings          = `{"permissions":{"deny":["Read(./.env)"]},"hooks":{"PreToolUse":[` + hook + `]}}`
		initialSettings   = `{"permissions":{"deny":["Read(./.env)","Read(./private)"],"allow":["Read(./docs)"]},"hooks":{"PreToolUse":[` + hook + `,` + personalHook + `]},"theme":"dark"}`
		remainingSettings = `{"permissions":{"deny":["Read(./private)"],"allow":["Read(./docs)"]},"hooks":{"PreToolUse":[` + personalHook + `]},"theme":"dark"}`
		initialState      = `{"mcpServers":{"github":{"type":"stdio","command":"gh-mcp","disabled":true},"mine":{"command":"local"}},"other":true}`
		remainingState    = `{"mcpServers":{"mine":{"command":"local"}},"other":true}`
	)
	for _, cmd := range []string{"setup", "update"} {
		for _, consent := range []string{"default", "adopt"} {
			t.Run(cmd+"/"+consent, func(t *testing.T) {
				env := enginetest.Env(t)
				f := files(skill)
				f["base/claude/settings/guard.json"] = settings
				src := enginetest.Source(t, f, "v0.1.0")
				const skillPath = ".claude/skills/review/SKILL.md"
				for path, data := range map[string]string{
					skillPath: skill, ".claude/settings.json": initialSettings, ".claude.json": initialState,
				} {
					full := filepath.Join(env.Home, path)
					if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				run := func(args ...string) string {
					t.Helper()
					var code int
					var out, errs string
					if cmd == "setup" {
						code, out, errs = runSetup(t, env, "", false, append([]string{"--source", src, "--harness", "claude"}, args...)...)
					} else {
						code, out, errs = runUpdate(t, env, args...)
					}
					if code != 0 {
						t.Fatalf("%s %v: exit %d: %s%s", cmd, args, code, out, errs)
					}
					return out
				}
				if cmd == "update" {
					cfg := config.Config{Source: src, Channel: "stable", Harnesses: []string{"claude"}}
					if err := cfg.Save(paths.ConfigFile(env)); err != nil {
						t.Fatal(err)
					}
				}
				targets := []string{
					"~/" + skillPath, "~/.claude.json mcpServers.github",
					"~/.claude/settings.json hooks.PreToolUse[" + hook + "]",
					"~/.claude/settings.json permissions.deny[Read(./.env)]",
				}
				before := treeExcept(t, filepath.Dir(paths.CacheDir(env)), env.Home)
				for _, args := range [][]string{{"--plan"}, {"--plan", "--adopt"}} {
					out := run(args...)
					prefix := "kept, yours: "
					if len(args) == 2 {
						prefix = "adopt   "
					}
					for _, target := range targets {
						if !strings.Contains(out, prefix+target) {
							t.Errorf("missing %s%s in:\n%s", prefix, target, out)
						}
					}
					entry := prefix + "~/.claude.json mcpServers.github"
					if len(args) == 1 {
						entry += " (matches; eligible for --adopt)"
					}
					if !strings.Contains(out, entry+" (after adoption, uninstall can remove the whole entry, including your extra keys)") {
						t.Errorf("missing extra-key warning on %s in:\n%s", entry, out)
					}
					if !strings.Contains(out, "uninstall can remove adopted files and settings") {
						t.Errorf("missing uninstall explanation in:\n%s", out)
					}
				}
				if after := treeExcept(t, filepath.Dir(paths.CacheDir(env)), env.Home); !equal(before, after) {
					t.Fatal("preview changed the installed files or config")
				}

				wantSettings, wantState := initialSettings, initialState
				prefix := "kept, yours: "
				var args []string
				if consent == "adopt" {
					args = []string{"--adopt"}
					prefix = "adopt   "
					wantSettings, wantState = remainingSettings, remainingState
				}
				out := run(args...)
				for _, target := range targets {
					if !strings.Contains(out, prefix+target) {
						t.Errorf("missing %s%s in:\n%s", prefix, target, out)
					}
				}
				if code, out, errs := runUpdate(t, env); code != 0 || strings.Contains(out, "adopt   ") {
					t.Fatalf("ordinary update: exit %d: %s%s", code, out, errs)
				}
				if code, out, errs := runUninstall(t, env); code != 0 {
					t.Fatalf("uninstall: exit %d: %s%s", code, out, errs)
				}
				got, err := os.ReadFile(filepath.Join(env.Home, skillPath))
				if consent == "adopt" {
					if !errors.Is(err, os.ErrNotExist) {
						t.Errorf("adopted skill should be removed, read error: %v", err)
					}
				} else if err != nil || string(got) != skill {
					t.Errorf("unowned skill should remain, got %q (%v)", got, err)
				}
				for path, want := range map[string]string{
					".claude/settings.json": wantSettings, ".claude.json": wantState,
				} {
					got, err := os.ReadFile(filepath.Join(env.Home, path))
					if err != nil {
						t.Fatal(err)
					}
					var actual, expected any
					if json.Unmarshal(got, &actual) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(actual, expected) {
						t.Errorf("%s after uninstall:\n%s\nwant:\n%s", path, got, want)
					}
				}
			})
		}
	}
}
