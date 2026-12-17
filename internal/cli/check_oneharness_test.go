package cli

import (
	"strings"
	"testing"
)

const agentWithServer = `{"name":"api","mcpServers":{"api-server":{"url":"http://127.0.0.1:8808/mcp"}}}`

// A team server declared only in a Kiro agent file is reported, as info, when the bundle
// supports another harness: that harness never gets it.
func TestCheckNotesAnAgentServerThatReachesOneHarness(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, manifest, others string }{
		{"declared harnesses", `{"schema": 1, "supported_harnesses": ["kiro", "claude"]}`, "claude"},
		{"every harness", `{"schema": 1}`, "claude, opencode"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := checkCopy(t)
			writeFiles(t, dir, map[string]string{"livery.json": c.manifest, "teams/api/kiro/agents/api.json": agentWithServer})
			code, out := runCheck(t, dir)
			want := "info     mcp servers: teams/api/kiro/agents/api.json: server api-server is declared only in this kiro file, so it does not reach " +
				c.others + " -> to give every harness the server, add it as teams/api/mcp/api-server.json"
			if code != 0 || !strings.Contains(out, want+"\n") {
				t.Fatalf("exit %d, want 0 and %q:\n%s", code, want, out)
			}
		})
	}
}

// Nothing is said when only the agent's harness is supported, or when the server is shipped as
// a shared MCP file too (in the same layer or in base).
func TestCheckQuietWhenAnAgentServerReachesEveryHarness(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"only kiro": {"livery.json": `{"schema": 1, "supported_harnesses": ["kiro"]}`},
		"team mcp":  {"teams/api/mcp/api-server.json": `{"url": "http://127.0.0.1:8808/mcp"}`},
		"base mcp":  {"base/mcp/api-server.json": `{"url": "http://127.0.0.1:8808/mcp"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := checkCopy(t)
			files["teams/api/kiro/agents/api.json"] = agentWithServer
			writeFiles(t, dir, files)
			if code, out := runCheck(t, dir); code != 0 || strings.Contains(out, "mcp servers") {
				t.Fatalf("exit %d, want 0 and no mcp servers line:\n%s", code, out)
			}
		})
	}
}

// With layer_scopes, a base server counts as shared only in the scopes base installs in: a team
// limited to projects does not get a machine-only base's mcp/ file (#93).
func TestCheckAgentServerPerScope(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	writeFiles(t, dir, map[string]string{
		"livery.json":                    `{"schema": 1, "supported_harnesses": ["kiro", "claude"], "layer_scopes": {"base": ["machine"], "teams": {"api": ["project"]}}}`,
		"base/mcp/api-server.json":       `{"url": "http://127.0.0.1:8808/mcp"}`,
		"teams/api/kiro/agents/api.json": agentWithServer,
	})
	code, out := runCheck(t, dir)
	want := "info     mcp servers: teams/api/kiro/agents/api.json: server api-server is declared only in this kiro file, so it does not reach claude"
	if code != 0 || strings.Count(out, want) != 1 {
		t.Fatalf("exit %d, want 0 and %q once:\n%s", code, want, out)
	}
}
