package cli

import (
	"regexp"
	"strings"
	"testing"
)

// A credential written into an MCP server where a ${NAME} reference belongs is a finding that
// names the file and the key, never the value.
func TestCheckMCPLiteralCredential(t *testing.T) {
	t.Parallel()
	hexToken := strings.Repeat("a1b2", 10)
	for _, c := range []struct{ name, file, server, key string }{
		{"shared header", "base/mcp/api.json",
			`{"url": "${SERVER_URL}", "headers": {"Authorization": "Bearer ` + hexToken + `"}}`, "headers.Authorization"},
		{"shared env", "teams/api/mcp/db.json",
			`{"command": "db-mcp", "env": {"DB_PASSWORD": "Tr0ubadour-winter"}}`, "env.DB_PASSWORD"},
		{"url password", "base/mcp/api.json",
			`{"url": "https://svc:Tr0ubadour-winter@mcp.example.com/api"}`, "url password"},
		{"url query parameter", "base/mcp/api.json",
			`{"url": "https://mcp.example.com/api?api_key=Tr0ubadour-winter"}`, "url query parameter api_key"},
		{"agent env", "teams/api/kiro/agents/api.json",
			`{"name":"api","mcpServers":{"db":{"command":"db-mcp","env":{"DB_PASSWORD":"Tr0ubadour-winter"}}}}`, "mcpServers.db.env.DB_PASSWORD"},
		{"agent header", "base/kiro/agents/review.json",
			`{"name":"review","mcpServers":{"api":{"url":"https://mcp.example.com","headers":{"X-Api-Key":"` + hexToken + `"}}}}`, "mcpServers.api.headers.X-Api-Key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := checkCopy(t)
			writeFiles(t, dir, map[string]string{c.file: c.server})
			code, out := runCheck(t, dir)
			if code != 1 {
				t.Fatalf("exit %d, want 1: %s", code, out)
			}
			if !hasAll(out, "finding  secrets: "+c.file+": "+c.key+" is written out", "${NAME}", "secrets-allow") {
				t.Errorf("the finding should name the file, the key and the fix: %s", out)
			}
			if strings.Contains(out, "Tr0ubadour-winter") || strings.Contains(out, hexToken) {
				t.Errorf("the value must never reach the output: %s", out)
			}
		})
	}
}

// Values that are not credentials, or that read a variable, pass: a public url, settings whose
// key names no credential, and a credential key holding a reference, an integer or a boolean.
func TestCheckMCPLiteralsThatAreAllowed(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	writeFiles(t, dir, map[string]string{
		"base/mcp/public.json":           `{"url": "https://mcp.example.com/mcp?region=eu", "headers": {"Accept": "application/json", "Authorization": "Bearer ${API_TOKEN}"}}`,
		"base/mcp/local.json":            `{"command": "local-mcp", "env": {"AWS_REGION": "us-east-1", "LOG_LEVEL": "ERROR", "TOKEN_TTL": "3600", "AUTH_ENABLED": "true", "API_KEY": "${API_KEY}"}}`,
		"base/mcp/userurl.json":          `{"url": "https://u:${PW}@mcp.example.com/mcp?token=${TOKEN}"}`,
		"teams/api/kiro/agents/api.json": `{"name":"api","mcpServers":{"db":{"command":"db-mcp","env":{"DB_PASSWORD":"${DB_PASSWORD}"}}}}`,
		"teams/api/kiro/agents/notes.md": "---\nname: notes\n---\nA Markdown agent is not read.\n",
	})
	if code, out := runCheck(t, dir); code != 0 || !strings.Contains(out, "ok       secrets:") {
		t.Fatalf("exit %d, want 0: %s", code, out)
	}
}

// A token the secret scan recognises is reported once, by the scan, also after a word such as
// Bearer; its one secrets-allow line accepts it (#67).
func TestCheckMCPLiteralKnownTokenReportedOnce(t *testing.T) {
	t.Parallel()
	for name, server := range map[string]string{
		"env":    `{"command": "gh-mcp", "env": {"GITHUB_TOKEN": "` + fakeToken() + `"}}`,
		"header": `{"url": "https://x.example", "headers": {"Authorization": "Bearer ` + fakeToken() + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := checkCopy(t)
			writeFiles(t, dir, map[string]string{"base/mcp/gh.json": server})
			code, out := runCheck(t, dir)
			if code != 1 || strings.Count(out, "finding  secrets: base/mcp/gh.json") != 1 || !strings.Contains(out, "github-pat") {
				t.Fatalf("exit %d, want 1 with one finding, the scan's:\n%s", code, out)
			}
			m := regexp.MustCompile(`add the line "(base/mcp/gh\.json [0-9a-f]{12})" to secrets-allow`).FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("no secrets-allow line:\n%s", out)
			}
			writeFiles(t, dir, map[string]string{"secrets-allow": m[1] + "\n"})
			if code, out := runCheck(t, dir); code != 0 {
				t.Fatalf("exit %d, want 0 with the scan's one line:\n%s", code, out)
			}
		})
	}
}

// The line the finding prints accepts it in secrets-allow, as for a scan finding.
func TestCheckMCPLiteralAllowed(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	writeFiles(t, dir, map[string]string{"base/mcp/api.json": `{"url": "https://x.example", "headers": {"X-Auth-Mode": "oauth"}}`})
	code, out := runCheck(t, dir)
	m := regexp.MustCompile(`add the line "(base/mcp/api\.json [0-9a-f]{12})" to secrets-allow`).FindStringSubmatch(out)
	if code != 1 || m == nil {
		t.Fatalf("exit %d, want 1 with a secrets-allow line: %s", code, out)
	}
	writeFiles(t, dir, map[string]string{"secrets-allow": m[1] + "\n"})
	if code, out := runCheck(t, dir); code != 0 || strings.Contains(out, "not needed any more") {
		t.Fatalf("exit %d, want 0 with the line used: %s", code, out)
	}
}
