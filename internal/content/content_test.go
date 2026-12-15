package content

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Pnakoryn/livery/internal/exit"
)

func codeOf(t *testing.T, err error) exit.Code {
	t.Helper()
	var ee *exit.Error
	if !errors.As(err, &ee) {
		t.Fatalf("want *exit.Error, got %v", err)
	}
	return ee.Code
}

func TestLoadLayerItems(t *testing.T) {
	fsys := fstest.MapFS{
		"skills/review/SKILL.md":       {Data: []byte("# review")},
		"skills/review/scripts/run.sh": {Data: []byte("#!/bin/sh"), Mode: 0o755},
		"instructions/go.md":           {Data: []byte("use go")},
		"mcp/github.json":              {Data: []byte(`{ "command": "gh-mcp", "args": ["serve"] }`)},
		"kiro/hooks/lint.json":         {Data: []byte("{}")},
		"README.md":                    {Data: []byte("hi")},
	}
	items, err := LoadLayer(fsys, "team:web")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 {
		t.Fatalf("want 4 items, got %d: %+v", len(items), items)
	}
	by := map[Kind]Item{}
	for _, it := range items {
		by[it.Kind] = it
		if it.Layer != "team:web" {
			t.Errorf("layer %q", it.Layer)
		}
	}
	sk := by[Skill]
	if sk.Name != "review" || len(sk.Files) != 2 || sk.Files[0].Path != "SKILL.md" || sk.Files[1].Path != "scripts/run.sh" || !sk.Files[1].Exec || sk.Files[0].Exec {
		t.Errorf("skill: %+v", sk)
	}
	if by[InstructionKind].Name != "go" || by[InstructionKind].Instruction.Body != "use go" {
		t.Errorf("instruction: %+v", by[InstructionKind])
	}
	if string(by[MCP].Server) != `{"command":"gh-mcp","args":["serve"]}` {
		t.Errorf("server: %s", by[MCP].Server)
	}
	n := by[Native]
	if n.Harness != "kiro" || n.Name != "hooks/lint.json" || len(n.Files) != 1 {
		t.Errorf("native: %+v", n)
	}
}

func TestLoadLayerEmpty(t *testing.T) {
	items, err := LoadLayer(fstest.MapFS{}, "base")
	if err != nil || len(items) != 0 {
		t.Fatalf("got %v, %v", items, err)
	}
}

func TestLoadLayerErrors(t *testing.T) {
	tests := []struct {
		name string
		fs   fstest.MapFS
		want string
	}{
		{"no SKILL.md", fstest.MapFS{"skills/review/a.md": {}}, "skills/review"},
		{"bad skill name", fstest.MapFS{"skills/Bad_Name/SKILL.md": {}}, "skills/Bad_Name"},
		{"file in skills", fstest.MapFS{"skills/x.md": {}}, "skills/x.md"},
		{"instruction ext", fstest.MapFS{"instructions/x.txt": {}}, "instructions/x.txt"},
		{"instruction dir", fstest.MapFS{"instructions/x/y.md": {}}, "instructions/x"},
		{"both", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"command":"a","url":"b"}`)}}, "mcp/x.json"},
		{"neither", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"args":[]}`)}}, "mcp/x.json"},
		{"empty command", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"command":""}`)}}, "mcp/x.json"},
		{"unknown key", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"command":"a","autoApprove":[]}`)}}, `unknown key "autoApprove"`},
		{"type refused", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"type":"http","url":"https://x"}`)}}, `key "type" is not supported: livery derives the transport`},
		{"disabled refused", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"url":"https://x","disabled":true}`)}}, `key "disabled" is not supported: whether a server is on`},
		{"enabled refused", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"url":"https://x","enabled":false}`)}}, `key "enabled" is not supported`},
		{"defer_loading refused", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"url":"https://x","defer_loading":true}`)}}, `key "defer_loading" is not supported: none of the harnesses`},
		{"unknown key still generic", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"url":"https://x","notAKey":true}`)}}, `unknown key "notAKey"; allowed keys are command, args, env, url, headers`},
		{"args", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"command":"a","args":[1]}`)}}, "mcp/x.json"},
		{"env", fstest.MapFS{"mcp/x.json": {Data: []byte(`{"url":"a","env":{"A":1}}`)}}, "mcp/x.json"},
		{"not json", fstest.MapFS{"mcp/x.json": {Data: []byte(`nope`)}}, "mcp/x.json"},
		{"top-level file", fstest.MapFS{"notes.txt": {}}, "notes.txt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadLayer(tc.fs, "team:web")
			if err == nil {
				t.Fatal("want error")
			}
			if codeOf(t, err) != exit.Usage {
				t.Errorf("code %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "team:web") {
				t.Errorf("message %q lacks %q or layer", err, tc.want)
			}
		})
	}
}

func TestReadManifest(t *testing.T) {
	tests := []struct {
		name string
		fs   fstest.MapFS
		code exit.Code
		want string
	}{
		{"ok", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1}`)}}, 0, ""},
		{"empty combinations", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":[]}`)}}, 0, ""},
		{"null combinations", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":null}`)}}, exit.Usage, "team_combinations"},
		{"flat combinations", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":["api","web"]}`)}}, exit.Usage, "team_combinations"},
		{"single team", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":[["api"]]}`)}}, exit.Usage, "at least two"},
		{"invalid team", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":[["api","../web"]]}`)}}, exit.Usage, "invalid team name"},
		{"repeated team", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":[["api","api"]]}`)}}, exit.Usage, `repeats "api"`},
		{"repeated combination", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"team_combinations":[["api","web"],["web","api"]]}`)}}, exit.Usage, "repeats the combination"},
		{"newer", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":2}`)}}, exit.Environment, "newer livery"},
		{"unknown key", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"minimum_livery":"0.1.0"}`)}}, exit.Usage, "minimum_livery"},
		{"duplicate compatibility key", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1,"min_livery":"2.0.0","min_\u006civery":"1.0.0"}`)}}, exit.Usage, `duplicate key "min_livery"`},
		{"not json", fstest.MapFS{"livery.json": {Data: []byte(`x`)}}, exit.Usage, "livery.json"},
		{"empty object", fstest.MapFS{"livery.json": {Data: []byte(`{}`)}}, exit.Usage, "schema"},
		{"schema zero", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":0}`)}}, exit.Usage, "schema"},
		{"schema negative", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":-1}`)}}, exit.Usage, "schema"},
		{"null", fstest.MapFS{"livery.json": {Data: []byte(`null`)}}, exit.Usage, "livery.json"},
		{"wrong case key", fstest.MapFS{"livery.json": {Data: []byte(`{"Schema":1}`)}}, exit.Usage, "Schema"},
		{"trailing brace", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1}}`)}}, exit.Usage, "after the JSON"},
		{"trailing object", fstest.MapFS{"livery.json": {Data: []byte(`{"schema":1}{"schema":1}`)}}, exit.Usage, "after the JSON"},
		{"missing", fstest.MapFS{}, exit.Usage, "livery.json"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ReadManifest(tc.fs)
			if tc.code == 0 {
				if err != nil || m.Schema != 1 {
					t.Fatalf("got %v, %v", m, err)
				}
				return
			}
			if err == nil || codeOf(t, err) != tc.code || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestLoadLayerIgnoresDotEntries(t *testing.T) {
	base := fstest.MapFS{
		"skills/review/SKILL.md": {Data: []byte("# review")},
		"instructions/go.md":     {Data: []byte("use go")},
		"mcp/github.json":        {Data: []byte(`{"command":"gh"}`)},
	}
	want, err := LoadLayer(base, "base")
	if err != nil {
		t.Fatal(err)
	}
	withDots := fstest.MapFS{
		".DS_Store":              {Data: []byte("x")},
		".git/config":            {Data: []byte("x")},
		"skills/.gitkeep":        {Data: []byte("")},
		"instructions/.DS_Store": {Data: []byte("x")},
		"mcp/.DS_Store":          {Data: []byte("x")},
	}
	for k, v := range base {
		withDots[k] = v
	}
	got, err := LoadLayer(withDots, "base")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("want %d items, got %d", len(want), len(got))
	}
	for i := range got {
		if got[i].Kind != want[i].Kind || got[i].Name != want[i].Name {
			t.Errorf("item %d: %+v vs %+v", i, got[i], want[i])
		}
	}
}

func TestLoadLayerKeepsDotFileInSkill(t *testing.T) {
	items, err := LoadLayer(fstest.MapFS{
		"skills/review/SKILL.md": {Data: []byte("# review")},
		"skills/review/.hidden":  {Data: []byte("h")},
	}, "base")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || len(items[0].Files) != 2 || items[0].Files[0].Path != ".hidden" {
		t.Fatalf("items: %+v", items)
	}
}

func TestMCPNames(t *testing.T) {
	ok := fstest.MapFS{
		"mcp/awslabs.core-mcp-server.json": {Data: []byte(`{"command":"a"}`)},
		"mcp/My_Server.json":               {Data: []byte(`{"command":"b"}`)},
		"mcp/.x.json":                      {Data: []byte(`not json`)},
	}
	items, err := LoadLayer(ok, "base")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
	}
	if len(names) != 2 || names[0] != "My_Server" || names[1] != "awslabs.core-mcp-server" {
		t.Errorf("names = %v", names)
	}
	for _, f := range []string{"mcp/-x.json", "mcp/a b.json"} {
		_, err := LoadLayer(fstest.MapFS{f: {Data: []byte(`{"command":"a"}`)}}, "base")
		if err == nil || !strings.Contains(err.Error(), MCPNameRule) {
			t.Errorf("%s: err = %v", f, err)
		}
	}
	if _, err := LoadLayer(fstest.MapFS{"skills/My_Skill/SKILL.md": {Data: []byte("x")}}, "base"); err == nil {
		t.Error("skill My_Skill accepted")
	}
}

func TestHeaderRefNameWideServer(t *testing.T) {
	if got := HeaderRefName("awslabs.core-mcp-server", "X-Api-Key"); got != "AWSLABS_CORE_MCP_SERVER_X_API_KEY" {
		t.Errorf("got %s", got)
	}
}

// unreadable makes p unreadable (chmod 0) and restores it when the test ends. It skips the test
// as root, which reads everything.
func unreadable(t *testing.T, p string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadLayerUnreadableIsEnvironment(t *testing.T) {
	skill := "---\nname: review\ndescription: d\n---\nbody\n"
	cases := []struct {
		name     string
		files    map[string]string
		chmod    string // below the layer folder, "" for the folder itself
		wantPath string
	}{
		{"layer folder", map[string]string{"instructions/go.md": "x\n"}, "", "."},
		{"top-level folder", map[string]string{"instructions/go.md": "x\n"}, "instructions", "instructions"},
		{"instruction file", map[string]string{"instructions/go.md": "x\n"}, "instructions/go.md", "instructions/go.md"},
		{"mcp file", map[string]string{"mcp/github.json": `{"command":"gh"}`}, "mcp/github.json", "mcp/github.json"},
		{"skill file", map[string]string{"skills/review/SKILL.md": skill}, "skills/review/SKILL.md", "skills/review/SKILL.md"},
		{"skill folder", map[string]string{"skills/review/SKILL.md": skill}, "skills/review", "skills/review"},
		{"prerequisite file", map[string]string{"prerequisites/p.json": `{"path":"a","upstream":"u"}`}, "prerequisites/p.json", "prerequisites/p.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, tc.files)
			unreadable(t, filepath.Join(dir, filepath.FromSlash(tc.chmod)))
			_, err := LoadLayer(os.DirFS(dir), "personal")
			if err == nil {
				t.Fatal("no error")
			}
			if got := codeOf(t, err); got != exit.Environment {
				t.Errorf("code = %d, want %d: %v", got, exit.Environment, err)
			}
			var re *ReadError
			if !errors.As(err, &re) {
				t.Fatalf("no *ReadError in %v", err)
			}
			if re.Path != tc.wantPath || re.Reason != "permission denied" || re.Layer != "personal" {
				t.Errorf("ReadError = %+v, want path %q, reason permission denied", re, tc.wantPath)
			}
		})
	}
}

func TestLoadLayerContentErrorsStayUsage(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"mcp/github.json": `[1]`, "instructions/Bad_Name.md": "x\n"})
	_, err := LoadLayer(os.DirFS(dir), "personal")
	if err == nil || codeOf(t, err) != exit.Usage {
		t.Fatalf("err = %v, want exit.Usage", err)
	}
	var re *ReadError
	if errors.As(err, &re) {
		t.Errorf("a content error is a ReadError: %v", err)
	}
}
