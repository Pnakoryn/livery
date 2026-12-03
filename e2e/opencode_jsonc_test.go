//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Pnakoryn/livery/internal/jsonc"
)

func TestJourneyOpencodeJSONC(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		project    bool
	}{
		{"machine", "opencode/opencode.jsonc", false},
		{"project root", "opencode.jsonc", true},
		{"project harness folder", ".opencode/opencode.jsonc", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newJourney(t)
			xdg := j.path("xdg")
			j.env = []string{"XDG_CONFIG_HOME=" + xdg}
			j.cwd = t.TempDir()
			root := xdg
			var scope []string
			if tc.project {
				root = j.cwd
				scope = []string{"--project"}
			}
			run := func(code int, command string, args ...string) (string, string) {
				t.Helper()
				return j.expect(code, append(append([]string{command}, scope...), args...)...)
			}

			cfg := filepath.Join(root, tc.path)
			fixture := readFile(t, "testdata/opencode.jsonc")
			writeFile(t, cfg, fixture)
			export := filepath.Join(t.TempDir(), "export")
			run(0, "import", "--from", "opencode", "--into", export)
			j.has(readFile(t, filepath.Join(export, "base/mcp/mine.json")), "https://mine.example/mcp")

			setup := []string{"--source", j.src, "--harness", "opencode"}
			for _, badSetup := range []string{fixture + "{}", " \t\f\v\r\n"} {
				writeFile(t, cfg, badSetup)
				_, errs := run(1, "setup", setup...)
				j.has(errs, "opencode.jsonc")
				if got := readFile(t, cfg); got != badSetup {
					t.Fatal("setup changed malformed JSONC")
				}
			}
			writeFile(t, cfg, fixture)
			out, _ := run(0, "setup", setup...)
			j.has(out, "opencode: instruction go applies to every file")
			installed := readFile(t, cfg)
			checkJSONC(t, installed)
			const docsURL = "https://docs.example.com/mcp"
			const docsURLQuoted = "\"" + docsURL + "\""
			const preference = `"timeout": 4321 /* owned-server preference */`
			withPreference := strings.Replace(installed, docsURLQuoted, docsURLQuoted+", "+preference, 1)
			writeFile(t, cfg, withPreference)

			const updatedURL = "https://new.example/mcp"
			commit(t, j.src, "v0.2.0", func() {
				writeFile(t, filepath.Join(j.src, "base/mcp/docs.json"), `{"url":"`+updatedURL+`"}`)
			})
			run(0, "update")
			updated := readFile(t, cfg)
			checkJSONC(t, updated, updatedURL, preference)
			run(0, "doctor")
			if tc.project {
				run(0, "doctor", "--offline")
			}
			verifyOpencodeRuntime(t, j, xdg, cfg, updatedURL, tc.project)

			edited := strings.Replace(updated, updatedURL, "https://edited.example/mcp", 1)
			writeFile(t, cfg, edited)
			out, _ = run(1, "update")
			j.has(out, "you changed it", "mcp.servers.docs")
			if got := readFile(t, cfg); got != edited {
				t.Fatal("update changed a hand-edited entry")
			}

			malformed := updated + "/* unterminated"
			writeFile(t, cfg, malformed)
			_, errs := run(1, "update")
			j.has(errs, "opencode.jsonc", "unterminated block comment")
			if got := readFile(t, cfg); got != malformed {
				t.Fatal("update changed malformed JSONC")
			}

			writeFile(t, cfg, updated)
			run(0, "uninstall")
			after := readFile(t, cfg)
			checkJSONC(t, after, "/* owned-server preference */")
			if strings.Contains(after, updatedURL) || strings.Contains(after, "livery/instructions") {
				t.Fatalf("owned settings survived uninstall:\n%s", after)
			}
		})
	}
}

func TestJourneyOpencodeJSONCUninstallKeepsEmptyContainers(t *testing.T) {
	j := newJourney(t)
	j.cwd = t.TempDir()
	cfg := filepath.Join(j.cwd, "opencode.jsonc")
	const setting = `"username": "livery-fixture", // keep this comment`
	writeFile(t, cfg, "{\n  "+setting+"\n}\n")

	j.expect(0, "setup", "--project", "--source", j.src, "--harness", "opencode")
	j.expect(0, "uninstall", "--project")

	after := readFile(t, cfg)
	j.has(after, setting)
	plain, err := jsonc.Normalize([]byte(after))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Instructions []string
		MCP          struct {
			Servers map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal(plain, &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Instructions == nil || len(settings.Instructions) != 0 ||
		settings.MCP.Servers == nil || len(settings.MCP.Servers) != 0 {
		t.Fatalf("want empty instructions and mcp.servers after uninstall:\n%s", after)
	}
}

func checkJSONC(t *testing.T, data string, extra ...string) {
	t.Helper()
	plain, err := jsonc.Normalize([]byte(data))
	if err != nil || !json.Valid(plain) {
		t.Fatalf("invalid JSONC (%v):\n%s", err, data)
	}
	for _, want := range append([]string{
		"// Existing OpenCode preferences.",
		`"username": "livery-fixture", // keep this inline comment`,
		`"mine.md", // keep my instructions`,
		"/* A server managed outside livery. */",
		`"mine": {"type": "remote", "url": "https://mine.example/mcp",},`,
	}, extra...) {
		if !strings.Contains(data, want) {
			t.Errorf("missing %q in:\n%s", want, data)
		}
	}
}

// Opt-in compatibility check. The normal livery journeys require no harness binary.
func verifyOpencodeRuntime(t *testing.T, j *journey, xdg, cfg, updatedURL string, project bool) {
	t.Helper()
	bin := os.Getenv("LIVERY_TEST_OPENCODE")
	if bin == "" {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = j.cwd
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + j.home, "XDG_CONFIG_HOME=" + xdg,
			"XDG_DATA_HOME=" + j.path("data"), "XDG_CACHE_HOME=" + j.path("cache"),
			"XDG_STATE_HOME=" + j.path("state"), "GITHUB_TOKEN=fixture-token",
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("OpenCode %v: %v\n%s\n%s", args, err, out, stderr.String())
		}
		return out
	}
	if version := strings.TrimSpace(string(run("--version"))); version != "opencode v2.4.4" {
		t.Fatalf("compatibility check requires OpenCode v2.4.4, got %q", version)
	}
	var sources []struct {
		Path string
		Info struct {
			Username     string
			Instructions []string
			MCP          struct {
				Servers map[string]struct {
					Type, URL string
					Command   []string
				}
			}
		}
	}
	if err := json.Unmarshal(run("debug", "config", "--standalone"), &sources); err != nil {
		t.Fatal(err)
	}
	for _, source := range sources {
		if source.Path != cfg {
			continue
		}
		info := source.Info
		glob := filepath.Join(xdg, "opencode/livery/instructions/*.md")
		if project {
			glob = ".opencode/livery/instructions/*.md"
		} else if rel, err := filepath.Rel(j.home, glob); err == nil {
			glob = "~/" + filepath.ToSlash(rel)
		}
		if info.Username != "livery-fixture" || !slices.Contains(info.Instructions, "mine.md") ||
			!slices.Contains(info.Instructions, glob) ||
			info.MCP.Servers["mine"].URL != "https://mine.example/mcp" ||
			info.MCP.Servers["docs"].Type != "remote" || info.MCP.Servers["docs"].URL != updatedURL ||
			!slices.Equal(info.MCP.Servers["github"].Command, []string{"github-mcp", "stdio"}) {
			t.Fatalf("OpenCode did not load expected settings from %s: %+v", cfg, info)
		}
		return
	}
	t.Fatalf("OpenCode did not load %s", cfg)
}
