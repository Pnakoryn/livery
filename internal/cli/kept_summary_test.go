package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

// A run that kept paths of the user ends with a line counting them, after "done"; the per-path
// lines stay where they are and the exit code stays 0.
func TestSetupSummarisesKeptPaths(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	for p, data := range map[string]string{
		".kiro/steering/go.md":    "mine\n",                                       // a file
		".kiro/settings/mcp.json": `{"mcpServers":{"github":{"command":"mine"}}}`, // an entry
	} {
		p = filepath.Join(env.Home, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro")
	if code != 0 {
		t.Fatalf("exit %d, want 0: %s%s", code, out, errs)
	}
	if strings.Count(out, "kept, yours: ") != 2 {
		t.Errorf("the per-path lines should still be printed:\n%s", out)
	}
	done := strings.LastIndex(out, "\ndone    ")
	if done < 0 {
		t.Fatalf("no done line: the skill should still be installed:\n%s", out)
	}
	const want = "kept    2 of your path(s) in the way, so the shared version of each is not installed"
	if tail := out[done:]; !strings.Contains(tail, want) || !strings.Contains(tail, "then run livery update") {
		t.Errorf("nothing after the done line reports what was kept:\n%s", tail)
	}

	// A later run that changes nothing still says so: the paths are still kept.
	if _, out, _ = runUpdate(t, env); !strings.Contains(out, want) {
		t.Errorf("update:\n%s", out)
	}
}

// A run that kept nothing prints no summary.
func TestSetupPrintsNoSummaryWhenNothingWasKept(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro")
	if code != 0 || strings.Contains(out, "kept") {
		t.Errorf("exit %d, want 0 and no kept line:\n%s%s", code, out, errs)
	}
}
