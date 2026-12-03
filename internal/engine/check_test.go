package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func findings(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	for _, l := range Check(enginetest.Env(t), dir, "1.0.0") {
		if l.Status == "finding" {
			out = append(out, l.Check+": "+l.Detail)
		}
	}
	return strings.Join(out, "\n")
}

func TestCheckBaseNotDirectory(t *testing.T) {
	t.Parallel()
	dir := writeTree(t, map[string]string{"livery.json": `{"schema":1}`, "base": "x"})
	if got := findings(t, dir); !strings.Contains(got, "layer base") || !strings.Contains(got, "not a directory") {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckAbsentBaseIsOK(t *testing.T) {
	t.Parallel()
	dir := writeTree(t, map[string]string{"livery.json": `{"schema":1}`})
	if got := findings(t, dir); got != "" {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckNeutralNativeCollision(t *testing.T) {
	t.Parallel()
	dir := writeTree(t, map[string]string{
		"livery.json":                 `{"schema":1}`,
		"base/instructions/style.md":  "a\n",
		"base/kiro/steering/style.md": "b\n",
	})
	got := findings(t, dir)
	if !strings.Contains(got, "render kiro") || !strings.Contains(got, "wanted twice") {
		t.Fatalf("findings = %q", got)
	}
}

func TestCheckTeamCombinationRender(t *testing.T) {
	t.Parallel()
	dir := writeTree(t, map[string]string{
		"livery.json":                      `{"schema":1,"team_combinations":[["api","web"],["api","mobile"],["api","missing"]]}`,
		"teams/api/instructions/style.md":  "API style\n",
		"teams/web/kiro/steering/style.md": "Web style\n",
		"teams/mobile/instructions/app.md": "App style\n",
	})
	got := findings(t, dir)
	for _, want := range []string{
		"render kiro: with team combination api, web:",
		"team:api: instructions/style.md",
		"team:web: kiro/steering/style.md",
		`references unavailable team "missing"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Count(got, "\n") != 1 {
		t.Errorf("expected two findings, got %q", got)
	}
}

func TestCheckCompatibility(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		manifest, finding string
	}{
		{`{"schema":1,"min_livery":"v1.0.0","supported_scopes":["machine","project"],"supported_harnesses":["kiro"]}`, ""},
		{`{"schema":1,"min_livery":"1.0.1"}`, "min_livery requires Livery 1.0.1"},
		{`{"schema":1,"min_livery":"1.2.3-rc.1"}`, "must be a release version"},
		{`{"schema":1,"min_livery":null}`, "invalid min_livery"},
		{`{"schema":1,"supported_scopes":"project"}`, "invalid supported_scopes"},
		{`{"schema":1,"supported_scopes":[]}`, "supported_scopes is empty"},
		{`{"schema":1,"supported_scopes":["system"]}`, `value "system"`},
		{`{"schema":1,"supported_scopes":["machine","machine"]}`, `repeated value "machine"`},
		{`{"schema":1,"supported_harnesses":["unknown"]}`, `value "unknown"`},
	} {
		dir := writeTree(t, map[string]string{"livery.json": tc.manifest})
		got := findings(t, dir)
		if tc.finding == "" && got != "" || tc.finding != "" && !strings.Contains(got, "manifest: livery.json:") ||
			!strings.Contains(got, tc.finding) {
			t.Errorf("%s: findings = %q, want %q", tc.manifest, got, tc.finding)
		}
	}
}

func TestCheckRendersOnlySupportedHarnesses(t *testing.T) {
	t.Parallel()
	dir := writeTree(t, map[string]string{
		"livery.json":                 `{"schema":1,"supported_harnesses":["claude"]}`,
		"base/instructions/style.md":  "a\n",
		"base/kiro/steering/style.md": "b\n",
	})
	checkedClaude := false
	for _, line := range Check(enginetest.Env(t), dir, "1.0.0") {
		if line.Status == "finding" || line.Check == "render kiro" || line.Check == "render opencode" {
			t.Errorf("unexpected check line: %+v", line)
		}
		checkedClaude = checkedClaude || line.Check == "render claude" && line.Status == "ok"
	}
	if !checkedClaude {
		t.Error("check did not render the supported harness")
	}
}
