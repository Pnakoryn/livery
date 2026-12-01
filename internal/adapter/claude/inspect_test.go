package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/lock"
)

func group(t *testing.T, command string) (raw string, name string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": command}}})
	c, err := lock.Canonical(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), string(c)
}

func inspectEnv(t *testing.T, settings string) (adapter.Env, string) {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, ".claude")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "settings.json")
	if err := os.WriteFile(file, []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return adapter.Env{Home: home, Getenv: func(string) string { return "" }}, file
}

func TestInspectMissingScript(t *testing.T) {
	raw, name := group(t, `$HOME/.claude/hooks/a && b > /dev/null`) // an "&&" and ">" in the name
	env, file := inspectEnv(t, `{"hooks":{"PreToolUse":[`+raw+`]}}`)
	owned := []adapter.Owned{{Path: file, Key: "hooks.PreToolUse", Name: name}}
	got := New().(adapter.Inspector).Inspect(env, owned)
	if len(got) != 1 || got[0].Level != "finding" || !strings.Contains(got[0].Message, "~/.claude/hooks/a does not exist") {
		t.Fatalf("diagnostics = %+v", got)
	}
	if err := os.MkdirAll(filepath.Join(env.Home, ".claude", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.Home, ".claude", "hooks", "a"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := New().(adapter.Inspector).Inspect(env, owned); len(got) != 0 {
		t.Errorf("script exists: %+v", got)
	}
}

func TestInspectRunsTwice(t *testing.T) {
	ours, name := group(t, "bash $HOME/.claude/hooks/g.sh")
	theirs, _ := group(t, `"$HOME/.claude/hooks/g.sh" --x`)
	env, file := inspectEnv(t, `{"hooks":{"PreToolUse":[`+ours+`,`+theirs+`]}}`)
	if err := os.MkdirAll(filepath.Join(env.Home, ".claude", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.Home, ".claude", "hooks", "g.sh"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	got := New().(adapter.Inspector).Inspect(env, []adapter.Owned{{Path: file, Key: "hooks.PreToolUse", Name: name}})
	if len(got) != 1 || got[0].Level != "info" || !strings.Contains(got[0].Message, "runs twice") {
		t.Fatalf("diagnostics = %+v", got)
	}
}

// Hooks the user wrote are not checked, and nothing is read when livery owns no hook.
func TestInspectIgnoresTheUsersOwnHooks(t *testing.T) {
	theirs, _ := group(t, "$HOME/.claude/hooks/none.sh")
	env, file := inspectEnv(t, `{"hooks":{"PreToolUse":[`+theirs+`]}}`)
	in := New().(adapter.Inspector)
	if got := in.Inspect(env, nil); got != nil {
		t.Errorf("no owned: %+v", got)
	}
	if got := in.Inspect(env, []adapter.Owned{{Path: file, Key: "permissions.deny", Name: "x"}}); got != nil {
		t.Errorf("deny only: %+v", got)
	}
}

func TestScriptOf(t *testing.T) {
	env := adapter.Env{Home: "/h", Project: "/p"}
	for cmd, want := range map[string]string{
		`$HOME/.claude/hooks/g.sh`: "/h/.claude/hooks/g.sh",
		`"${HOME}/x.sh" arg`:       "/h/x.sh",
		`~/x.sh`:                   "/h/x.sh",
		`"$CLAUDE_PROJECT_DIR"/.claude/hooks/g.sh`:       "/p/.claude/hooks/g.sh",
		`${CLAUDE_CONFIG_DIR:-$HOME/.claude}/hooks/g.sh`: "/p/.claude/hooks/g.sh",
		`bash -e /abs/g.sh`:                              "/abs/g.sh",
		`node ${CLAUDE_PROJECT_DIR}/c.js`:                "/p/c.js",
		`/usr/bin/true`:                                  "/usr/bin/true",
		`ls`:                                             "",
		`./rel.sh`:                                       "",
		`$OTHER/x.sh`:                                    "",
		`bash`:                                           "",
	} {
		if got := scriptOf(cmd, "/p/.claude", env); got != want {
			t.Errorf("scriptOf(%q) = %q, want %q", cmd, got, want)
		}
	}
}
