package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
	"github.com/Pnakoryn/livery/internal/paths"
)

func TestBundleCompatibility(t *testing.T) {
	old := Version
	Version = "0.10.0"
	t.Cleanup(func() { Version = old })

	for _, tc := range []struct {
		name, manifest, hint string
		code                 int
	}{
		{"version", `{"schema":1,"min_livery":"v0.11.0"}`, "install Livery v0.11.0 or newer", 3},
		{"scope", `{"schema":1,"supported_scopes":["project"]}`, "livery setup --project --source", 2},
		{"harness", `{"schema":1,"supported_harnesses":["claude"]}`, "--harness claude", 2},
		{"compatible", `{"schema":1,"min_livery":"0.9.9","supported_scopes":["machine"],"supported_harnesses":["kiro"]}`, "", 0},
		{"schema only", `{"schema":1}`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := enginetest.Source(t, files("first release\n"), "v1.0.0")
			env := enginetest.Env(t)
			args := []string{"setup", "--source", src, "--harness", "kiro", "--team", ""}
			if code, out, err := runCLI(t, env, "", false, args...); code != 0 {
				t.Fatalf("initial setup: %d %s %s", code, out, err)
			}
			next := files("second release\n")
			next["livery.json"] = tc.manifest
			enginetest.Commit(t, src, next, "v1.1.0")

			assertResult := func(t *testing.T, code int, out, errs string) {
				t.Helper()
				if code != tc.code || !strings.Contains(errs, tc.hint) ||
					(tc.code != 0 && !strings.Contains(errs, "livery.json")) {
					t.Fatalf("exit %d, want %d with hint %q: %s %s", code, tc.code, tc.hint, out, errs)
				}
			}

			before := treeExcept(t, paths.CacheDir(env), env.Home)
			code, out, errs := runUpdate(t, env)
			assertResult(t, code, out, errs)
			if tc.code != 0 && !equal(treeExcept(t, paths.CacheDir(env), env.Home), before) {
				t.Fatal("incompatible update changed the existing install")
			}

			fresh := enginetest.Env(t)
			if err := os.MkdirAll(filepath.Dir(paths.CacheDir(fresh)), 0o755); err != nil {
				t.Fatal(err)
			}
			before = tree(t, fresh.Home)
			code, out, errs = runCLI(t, fresh, "", false, args...)
			assertResult(t, code, out, errs)
			if tc.code != 0 && !equal(treeExcept(t, paths.CacheDir(fresh), fresh.Home), before) {
				t.Fatal("incompatible setup changed the fresh home")
			}

			if tc.name == "version" || tc.name == "scope" {
				code, out, errs = runCLI(t, fresh, "", false, "setup", "--source", src)
				assertResult(t, code, out, errs)
				if tc.name == "scope" && !strings.Contains(errs, "--harness HARNESS --plan") {
					t.Fatalf("scope preview omitted harness selection: %s", errs)
				}
			}
		})
	}
}
