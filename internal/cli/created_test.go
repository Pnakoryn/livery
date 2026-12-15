package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

// The steps of #95: Kiro wrote ~/.kiro/settings/mcp.json before livery. uninstall unsets livery's
// server and leaves the file, with its folder, as {"mcpServers": {}}.
func TestUninstallKeepsSharedFileLiveryDidNotCreate(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	mcp := filepath.Join(env.Home, ".kiro", "settings", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(mcp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mcp, []byte(`{"mcpServers": {}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, env, src)
	if code, out, errs := runUpdate(t, env); code != 0 || !strings.Contains(out, "set     ~/.kiro/settings/mcp.json mcpServers.github") {
		t.Fatalf("update: %d %s%s", code, out, errs)
	}

	code, out, errs := runUninstall(t, env)
	if code != 0 || !strings.Contains(out, "unset   ~/.kiro/settings/mcp.json mcpServers.github") {
		t.Fatalf("uninstall: %d %s%s", code, out, errs)
	}
	got, err := os.ReadFile(mcp)
	if err != nil {
		t.Fatalf("mcp.json removed: %v", err)
	}
	if string(got) != "{\n  \"mcpServers\": {}\n}\n" {
		t.Errorf("mcp.json: %q", got)
	}
}
