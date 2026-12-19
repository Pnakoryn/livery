package claude

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/adapter/adaptertest"
	"github.com/Pnakoryn/livery/internal/content/contenttest"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/content"
	"github.com/Pnakoryn/livery/internal/exit"
)

func env(vars map[string]string) adapter.Env {
	return adapter.Env{Home: "/h", Getenv: func(k string) string { return vars[k] }}
}

func render(t *testing.T, e adapter.Env, items ...content.Item) adapter.Plan {
	t.Helper()
	p, err := New().Render(items, e)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRoot(t *testing.T) {
	for _, c := range []struct {
		name string
		vars map[string]string
		want string
	}{
		{"default", nil, "/h/.claude"},
		{"absolute", map[string]string{"CLAUDE_CONFIG_DIR": "/x/c"}, "/x/c"},
		{"relative", map[string]string{"CLAUDE_CONFIG_DIR": "c"}, "/h/c"},
	} {
		if got := New().Root(env(c.vars)); got != c.want {
			t.Errorf("%s: Root = %q, want %q", c.name, got, c.want)
		}
	}
	if New().Name() != "claude" {
		t.Error("Name")
	}
}

func TestSkill(t *testing.T) {
	p := render(t, env(nil), content.Item{Kind: content.Skill, Name: "review", Layer: "base", Origin: "skills/review", Files: []content.File{
		{Path: "SKILL.md", Data: []byte("s")},
		{Path: "scripts/run.sh", Data: []byte("r"), Exec: true},
	}})
	if p.Root != "/h/.claude" || len(p.Files) != 2 {
		t.Fatalf("plan = %+v", p)
	}
	if p.Files[0].Path != "/h/.claude/skills/review/SKILL.md" || p.Files[0].Exec {
		t.Errorf("file 0 = %+v", p.Files[0])
	}
	if p.Files[1].Path != "/h/.claude/skills/review/scripts/run.sh" || !p.Files[1].Exec || string(p.Files[1].Data) != "r" {
		t.Errorf("file 1 = %+v", p.Files[1])
	}
	if p.Files[0].Origin != "base: skills/review" {
		t.Errorf("origin = %q", p.Files[0].Origin)
	}
}

func TestInstruction(t *testing.T) {
	for _, c := range []struct {
		name string
		ins  content.Instruction
		want string
	}{
		{"always", content.Instruction{Description: "d", Body: "Use Go.\n\n\n"}, "Use Go.\n"},
		{"globs", content.Instruction{Globs: []string{"**/*.go", "go.mod"}, Body: "x"},
			"---\npaths:\n  - \"**/*.go\"\n  - \"go.mod\"\n---\n\nx\n"},
		{"braces", content.Instruction{Globs: []string{"**/*.{ts,tsx}"}, Body: "x"},
			"---\npaths:\n  - \"**/*.{ts,tsx}\"\n---\n\nx\n"},
		{"quoting", content.Instruction{Globs: []string{"a\"<b"}, Body: "x\n"},
			"---\npaths:\n  - \"a\\\"<b\"\n---\n\nx\n"},
	} {
		p := render(t, env(nil), content.Item{Kind: content.InstructionKind, Name: "go", Layer: "base", Origin: "instructions/go.md", Instruction: c.ins})
		if len(p.Files) != 1 || p.Files[0].Path != "/h/.claude/rules/go.md" {
			t.Fatalf("%s: plan = %+v", c.name, p)
		}
		if got := string(p.Files[0].Data); got != c.want {
			t.Errorf("%s: data = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMCP(t *testing.T) {
	for _, c := range []struct {
		name, server, path, want string
		vars                     map[string]string
	}{
		{"stdio", `{"command":"gh-mcp","args":["serve"]}`, "/h/.claude.json", `{"args":["serve"],"command":"gh-mcp","type":"stdio"}`, nil},
		{"http", `{"url":"https://x"}`, "/h/.claude.json", `{"type":"http","url":"https://x"}`, nil},
		{"config dir", `{"command":"a"}`, "/x/c/.claude.json", `{"command":"a","type":"stdio"}`, map[string]string{"CLAUDE_CONFIG_DIR": "/x/c"}},
		{"keeps type", `{"type":"sse","url":"https://x?a=1&b=<2>"}`, "/h/.claude.json", `{"type":"sse","url":"https://x?a=1&b=<2>"}`, nil},
	} {
		p := render(t, env(c.vars), content.Item{Kind: content.MCP, Name: "github", Layer: "base", Origin: "mcp/github.json", Server: []byte(c.server)})
		if len(p.Entries) != 1 {
			t.Fatalf("%s: plan = %+v", c.name, p)
		}
		e := p.Entries[0]
		if e.Path != c.path || e.Key != "mcpServers" || e.Name != "github" || !adaptertest.SameJSON(e.Value, c.want) {
			t.Errorf("%s: entry = %+v (value %s)", c.name, e, e.Value)
		}
	}
}

func native(harness, name string) content.Item {
	return content.Item{Kind: content.Native, Name: name, Harness: harness, Layer: "team:web", Origin: harness + "/" + name,
		Files: []content.File{{Path: name, Data: []byte("---\nname: r\n---\nbody\n")}}}
}

func TestNative(t *testing.T) {
	for _, c := range []struct {
		name string
		vars map[string]string
		root string
	}{
		{"default", nil, "/h/.claude"},
		{"config dir", map[string]string{"CLAUDE_CONFIG_DIR": "/x/c"}, "/x/c"},
	} {
		p := render(t, env(c.vars), native("claude", "agents/reviewer.md"), native("claude", "agents/sub/a.md"), native("kiro", "hooks/a.json"))
		if len(p.Files) != 2 || len(p.Entries) != 0 {
			t.Fatalf("%s: plan = %+v", c.name, p)
		}
		f := p.Files[0]
		if f.Path != c.root+"/agents/reviewer.md" || string(f.Data) != "---\nname: r\n---\nbody\n" || f.Origin != "team:web: claude/agents/reviewer.md" {
			t.Errorf("%s: file 0 = %+v", c.name, f)
		}
		if p.Files[1].Path != c.root+"/agents/sub/a.md" {
			t.Errorf("%s: file 1 = %+v", c.name, p.Files[1])
		}
	}
	for _, name := range []string{"commands/x.md", "settings.json", "agentsx/a.md", "agents"} {
		_, err := New().Render([]content.Item{native("claude", name)}, env(nil))
		var ee *exit.Error
		if !errors.As(err, &ee) || ee.Code != exit.Usage {
			t.Fatalf("%s: err = %v", name, err)
		}
		want := "team:web: claude/" + name + ": only files below agents/, hooks/ and settings/<name>.json are used for Claude Code; move it there or remove it"
		if err.Error() != want {
			t.Errorf("%s: message = %q", name, err)
		}
	}
}

func TestProjectScope(t *testing.T) {
	proj := t.TempDir()
	e := adapter.Env{Home: "/h", Project: proj, Getenv: func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return "/x/c"
		}
		return ""
	}}
	if got := New().Root(e); got != proj+"/.claude" {
		t.Fatalf("Root = %q", got)
	}
	items, err := content.LoadLayer(os.DirFS(contenttest.Base(t, t.TempDir())), "base")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New().Render(append(items, native("claude", "agents/reviewer.md")), e)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) == 0 || len(p.Entries) == 0 {
		t.Fatalf("plan = %+v", p)
	}
	if !slices.ContainsFunc(p.Files, func(f adapter.File) bool { return f.Path == proj+"/.claude/agents/reviewer.md" }) {
		t.Errorf("no subagent in the project: %+v", p.Files)
	}
	for _, f := range p.Files {
		if !strings.HasPrefix(f.Path, proj+"/") {
			t.Errorf("file outside the project: %s", f.Path)
		}
	}
	for _, en := range p.Entries {
		if en.Path != proj+"/.mcp.json" {
			t.Errorf("entry %s: path %q", en.Name, en.Path)
		}
	}
}

func settingsItem(name, body string) content.Item {
	return content.Item{Kind: content.Native, Name: name, Harness: "claude", Layer: "base", Origin: "claude/" + name,
		Files: []content.File{{Path: name, Data: []byte(body)}}}
}

const guardSettings = `{
  "permissions": {"deny": ["Read(./.env)", "Read(~/.ssh/**)"]},
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [
    {"type": "command", "command": "$HOME/.claude/hooks/guard.sh", "timeout": 5, "onFailure": "block"}]}]}
}`

func TestSettings(t *testing.T) {
	for _, c := range []struct {
		name string
		env  adapter.Env
		file string
	}{
		{"machine", env(nil), "/h/.claude/settings.json"},
		{"config dir", env(map[string]string{"CLAUDE_CONFIG_DIR": "/x/c"}), "/x/c/settings.json"},
		{"project", adapter.Env{Home: "/h", Project: "/p", Getenv: func(string) string { return "" }}, "/p/.claude/settings.json"},
	} {
		p := render(t, c.env, settingsItem("settings/guard.json", guardSettings))
		if len(p.Files) != 0 || len(p.Notes) != 0 || len(p.Entries) != 3 {
			t.Fatalf("%s: plan = %+v", c.name, p)
		}
		var deny, hooks []adapter.Entry
		for _, e := range p.Entries {
			if e.Path != c.file || !e.List || e.Origin != "base: claude/settings/guard.json" {
				t.Errorf("%s: entry %+v", c.name, e)
			}
			switch e.Key {
			case "permissions.deny":
				deny = append(deny, e)
			case "hooks.PreToolUse":
				hooks = append(hooks, e)
			default:
				t.Errorf("%s: key %q", c.name, e.Key)
			}
		}
		if len(deny) != 2 || deny[0].Name != "Read(./.env)" || deny[1].Name != "Read(~/.ssh/**)" || len(deny[0].Value) != 0 {
			t.Errorf("%s: deny %+v", c.name, deny)
		}
		if len(hooks) != 1 || !strings.Contains(string(hooks[0].Value), `"matcher": "Bash"`) {
			t.Errorf("%s: hooks %+v", c.name, hooks)
		}
	}
}

func TestSettingsHooksAreCopiedWithTheirMode(t *testing.T) {
	it := native("claude", "hooks/guard.sh")
	it.Files[0].Exec = true
	p := render(t, env(nil), it)
	if len(p.Files) != 1 || p.Files[0].Path != "/h/.claude/hooks/guard.sh" || !p.Files[0].Exec {
		t.Errorf("plan = %+v", p)
	}
}

func TestSettingsFailOpenNote(t *testing.T) {
	open := `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "g.sh"}]}],
	  "PostToolUse": [{"hooks": [{"type": "command", "command": "fmt.sh"}]}]}}`
	p := render(t, env(nil), settingsItem("settings/g.json", open))
	if len(p.Notes) != 1 || !strings.Contains(p.Notes[0], "PreToolUse") || !strings.Contains(p.Notes[0], "onFailure") {
		t.Errorf("notes = %q", p.Notes)
	}
	// Block set, a prompt hook (no onFailure), and an event that is not a gate: no note.
	for _, ok := range []string{
		`{"hooks": {"PreToolUse": [{"hooks": [{"type": "command", "command": "g", "onFailure": "block"}]}]}}`,
		`{"hooks": {"PreToolUse": [{"hooks": [{"type": "prompt", "prompt": "p"}]}]}}`,
		`{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "g"}]}]}}`,
	} {
		if p := render(t, env(nil), settingsItem("settings/g.json", ok)); len(p.Notes) != 0 {
			t.Errorf("%s: notes = %q", ok, p.Notes)
		}
	}
}

func TestSettingsRefused(t *testing.T) {
	for body, want := range map[string]string{
		`[]`:                                                   "must be a JSON object",
		`{"model": "opus"}`:                                    "model is not installed",
		`{"permissions": {"defaultMode": "x"}}`:                "permissions.defaultMode is not installed",
		`{"permissions": {"deny": [1]}}`:                       "permissions.deny must be an array of strings",
		`{"permissions": {"deny": [""]}}`:                      "empty rule",
		`{"hooks": {"Pre.Tool": []}}`:                          "not an event name",
		`{"hooks": {"Stop": [{"hooks": []}]}}`:                 `non-empty "hooks" array`,
		`{"hooks": {"Stop": ["x"]}}`:                           "must be a JSON object",
		`{"hooks": {"Stop": [{"hooks": [{"command": "x"}]}]}}`: `needs a "type"`,
		`{`: "must be a JSON object",
	} {
		_, err := New().Render([]content.Item{settingsItem("settings/g.json", body)}, env(nil))
		var ee *exit.Error
		if !errors.As(err, &ee) || ee.Code != exit.Usage || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "base: claude/settings/g.json: ") {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}

// A layer's allow rule approves a tool on every developer's machine: only rules that name one
// MCP server are installed. ask takes any rule, like deny.
func TestSettingsAllowAndAsk(t *testing.T) {
	for _, rule := range []string{"mcp__db__*", "mcp__db__run_query", "mcp__db__get_*", "mcp__my-srv__*"} {
		body := fmt.Sprintf(`{"permissions": {"allow": [%q], "ask": ["Bash(rm *)"]}}`, rule)
		p := render(t, env(nil), settingsItem("settings/g.json", body))
		got := map[string]string{}
		for _, e := range p.Entries {
			if e.Path != "/h/.claude/settings.json" || !e.List || e.Origin != "base: claude/settings/g.json" {
				t.Errorf("%s: entry %+v", rule, e)
			}
			got[e.Key] = e.Name
		}
		if len(p.Entries) != 2 || got["permissions.allow"] != rule || got["permissions.ask"] != "Bash(rm *)" {
			t.Errorf("%s: entries %+v", rule, p.Entries)
		}
	}
	project := adapter.Env{Home: "/h", Project: "/p", Getenv: func(string) string { return "" }}
	p := render(t, project, settingsItem("settings/g.json", `{"permissions": {"allow": ["mcp__db__*"]}}`))
	if len(p.Entries) != 1 || p.Entries[0].Path != "/p/.claude/settings.json" || p.Entries[0].Key != "permissions.allow" {
		t.Errorf("project: entries %+v", p.Entries)
	}
	formats := map[string]bool{}
	for _, f := range (claude{}).ListFormats(project) {
		formats[f.Path+" "+f.Key] = f.Kind == adapter.ListString
	}
	for _, k := range []string{"permissions.allow", "permissions.ask"} {
		if !formats["/p/.claude/settings.json "+k] {
			t.Errorf("ListFormats lacks %s as a list of strings: %v", k, formats)
		}
	}
	for body, want := range map[string]string{
		`{"permissions": {"allow": ["Bash(*)"]}}`:         `permissions.allow: "Bash(*)" is not installed: a layer may allow only one MCP server's tools`,
		`{"permissions": {"allow": ["mcp__*"]}}`:          `"mcp__*" is not installed`,
		`{"permissions": {"allow": ["mcp__db"]}}`:         `"mcp__db" is not installed`,
		`{"permissions": {"allow": ["mcp__*__x"]}}`:       `"mcp__*__x" is not installed`,
		`{"permissions": {"allow": ["mcp____x"]}}`:        `"mcp____x" is not installed`,
		`{"permissions": {"allow": ["mcp__db__"]}}`:       `"mcp__db__" is not installed`,
		`{"permissions": {"allow": ["mcp__db__x(arg)"]}}`: `"mcp__db__x(arg)" is not installed`,
		`{"permissions": {"allow": [""]}}`:                "permissions.allow has an empty rule",
		`{"permissions": {"allow": [1]}}`:                 "permissions.allow must be an array of strings",
		`{"permissions": {"ask": [""]}}`:                  "permissions.ask has an empty rule",
	} {
		_, err := New().Render([]content.Item{settingsItem("settings/g.json", body)}, env(nil))
		var ee *exit.Error
		if !errors.As(err, &ee) || ee.Code != exit.Usage || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "base: claude/settings/g.json: ") {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}

func TestIsSettings(t *testing.T) {
	for name, want := range map[string]bool{
		"settings/a.json": true, "settings/a-b.json": true, "settings/a.md": false, "settings/.json": false,
		"settings/sub/a.json": false, "settings.json": false, "agents/settings/a.json": false, "settings": false,
	} {
		if got := isSettings(name); got != want {
			t.Errorf("isSettings(%q) = %v", name, got)
		}
	}
}
