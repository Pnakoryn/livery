package cli

import (
	"os"
	"path/filepath"
	"slices"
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

			if tc.name == "harness" {
				for _, flags := range [][]string{nil, {"--harness", "kiro"}} {
					code, out, errs := runSetup(t, env, "", false, flags...)
					assertResult(t, code, out, errs)
					if !equal(treeExcept(t, paths.CacheDir(env), env.Home), before) {
						t.Fatalf("setup with incompatible selection changed the existing install (flags %v)", flags)
					}
				}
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

func TestSetupDiscoversSupportedHarnesses(t *testing.T) {
	restricted := files("restricted release\n")
	restricted["livery.json"] = `{"schema":1,"supported_harnesses":["kiro"]}`
	src := enginetest.Source(t, restricted, "v1.0.0")
	unrestricted := files("unrestricted release\n")
	unrestricted["livery.json"] = `{"schema":1}`
	enginetest.Commit(t, src, unrestricted, "v1.1.0")

	for _, tc := range []struct {
		name, channel, input string
		folders, want        []string
		interactive          bool
	}{
		{name: "mixed", channel: "v1.0.0", folders: []string{"kiro", "claude"}, want: []string{"kiro"}},
		{name: "compatible only", channel: "v1.0.0", folders: []string{"kiro"}, want: []string{"kiro"}},
		{name: "incompatible only", channel: "v1.0.0", folders: []string{"claude"}},
		{name: "empty", channel: "v1.0.0"},
		{name: "unrestricted", channel: "stable", folders: []string{"kiro", "claude"}, want: []string{"kiro", "claude"}},
		{name: "interactive default", channel: "v1.0.0", input: "1\n\ny\n", folders: []string{"kiro", "claude"}, want: []string{"kiro"}, interactive: true},
		{name: "interactive choice", channel: "v1.0.0", input: "1\n\n1\ny\n", folders: []string{"claude"}, want: []string{"kiro"}, interactive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := enginetest.Env(t)
			if tc.interactive {
				env = inRepo(t, env)
			}
			for _, name := range tc.folders {
				if err := os.Mkdir(filepath.Join(env.Home, "."+name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Dir(paths.CacheDir(env)), 0o755); err != nil {
				t.Fatal(err)
			}
			before := tree(t, env.Home)
			args := []string{"--source", src, "--channel", tc.channel}
			for _, plan := range []bool{true, false} {
				runArgs := slices.Clone(args)
				if plan {
					runArgs = append(runArgs, "--plan")
				}
				code, out, errs := runSetup(t, env, tc.input, tc.interactive, runArgs...)
				if len(tc.want) == 0 {
					if code != 2 || !strings.HasSuffix(strings.TrimSpace(errs), "pass --harness with one of: kiro") {
						t.Fatalf("exit %d: %s%s", code, out, errs)
					}
				} else if code != 0 {
					t.Fatalf("exit %d: %s%s", code, out, errs)
				}
				if tc.interactive {
					menu := "1. kiro\n"
					if slices.Contains(tc.folders, "kiro") {
						menu = "1. kiro (detected)\n"
					}
					if !strings.Contains(out, "  "+menu) || strings.Contains(out, "\n  2. ") {
						t.Fatalf("unexpected harness menu: %s", out)
					}
				}
				if plan || len(tc.want) == 0 {
					if !equal(treeExcept(t, paths.CacheDir(env), env.Home), before) {
						t.Fatal("setup changed the home outside the cache")
					}
				}
				for _, name := range tc.want {
					path := filepath.Join(env.Home, "."+name, "skills", "review", "SKILL.md")
					if !strings.Contains(out, filepath.Join("."+name, "skills", "review", "SKILL.md")) {
						t.Fatalf("setup output missing %s: %s", path, out)
					}
				}
			}
			if len(tc.want) > 0 {
				if got := loadCfg(t, env).Harnesses; !slices.Equal(got, tc.want) {
					t.Fatalf("saved harnesses %v, want %v", got, tc.want)
				}
			}
		})
	}
}
