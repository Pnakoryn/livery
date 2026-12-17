package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Pnakoryn/livery/internal/config"
	"github.com/Pnakoryn/livery/internal/engine"
	"github.com/Pnakoryn/livery/internal/engine/enginetest"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/paths"
)

func TestRunLock(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	writeConfig(t, env, src)

	// Two sequential runs: the first releases the lock.
	for i := 0; i < 2; i++ {
		if code, out, errs := runUpdate(t, env); code != 0 {
			t.Fatalf("update %d: exit %d: %s%s", i, code, out, errs)
		}
	}

	path := filepath.Join(paths.CacheDir(env), "run.lock")
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("run.lock: %v", err)
	}
	defer func() { _ = f.Close() }()
	// flock locks belong to the open file description, so a second open in this process
	// conflicts like another process would.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	skill := filepath.Join(env.Home, ".kiro", "skills", "review", "SKILL.md")
	if err := os.Remove(skill); err != nil {
		t.Fatal(err)
	}
	before := tree(t, env.Home)
	code, out, errs := runUpdate(t, env)
	if code != 3 || !hasAll(errs, path, "in progress", "livery update") {
		t.Errorf("update: exit %d: %s%s", code, out, errs)
	}
	if after := tree(t, env.Home); !equal(before, after) {
		t.Errorf("update wrote while locked")
	}
	if code, _, errs := runUninstall(t, env); code != 3 || !hasAll(errs, path, "in progress", "livery uninstall") {
		t.Errorf("uninstall: exit %d: %s", code, errs)
	}

	if code, out, errs := runUpdate(t, env, "--plan"); code != 0 || !strings.Contains(out, "write   ~/.kiro/skills/review/SKILL.md") {
		t.Errorf("update --plan: exit %d: %s%s", code, out, errs)
	}
	if code, out, errs := runDoctor(t, env); code == 3 || strings.Contains(errs, "another livery run") {
		t.Errorf("doctor: exit %d: %s%s", code, out, errs)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runUpdate(t, env); code != 0 {
		t.Fatalf("update after unlock: exit %d: %s%s", code, out, errs)
	}
	if _, err := os.Stat(skill); err != nil {
		t.Errorf("skill not restored: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("run.lock removed: %v", err)
	}
}

// holdFlock takes an exclusive flock on path (a file or a folder) the way another run would.
func holdFlock(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

// A run that writes the same machine install excludes another one even when the other run has
// its own XDG_CACHE_HOME (#99): the folder of lock.json is locked too.
func TestRunLockSameInstallDifferentCache(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	writeConfig(t, env, src)
	if code, out, errs := runUpdate(t, env); code != 0 {
		t.Fatalf("update: exit %d: %s%s", code, out, errs)
	}
	dir := filepath.Dir(paths.LockFile(env))
	holdFlock(t, dir)

	cache := t.TempDir()
	other := env
	other.Getenv = func(k string) string {
		if k == "XDG_CACHE_HOME" {
			return cache
		}
		return env.Getenv(k)
	}
	before := tree(t, env.Home)
	if code, out, errs := runUpdate(t, other); code != 3 || !hasAll(errs, dir, "in progress", "livery update") {
		t.Errorf("update: exit %d: %s%s", code, out, errs)
	}
	if code, _, errs := runUninstall(t, other); code != 3 || !hasAll(errs, dir, "in progress", "livery uninstall") {
		t.Errorf("uninstall: exit %d: %s", code, errs)
	}
	if after := tree(t, env.Home); !equal(before, after) {
		t.Errorf("a run wrote while the install was locked")
	}
	// The cache lock was given back when the scope lock was refused.
	if _, err := os.Stat(filepath.Join(cache, "livery", "run.lock")); err != nil {
		t.Fatalf("cache run.lock: %v", err)
	}
	holdFlock(t, filepath.Join(cache, "livery", "run.lock"))
}

// In a project the lock is the project root itself: no file is added to the project.
func TestRunLockProject(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env, proj := projEnv(t)
	setupProject(t, env, src)
	before := tree(t, proj)
	if code, out, errs := runUpdate(t, env, "--project"); code != 0 {
		t.Fatalf("update --project: exit %d: %s%s", code, out, errs)
	}
	if after := tree(t, proj); !equal(before, after) {
		t.Errorf("an update with nothing to change changed the project: %v -> %v", before, after)
	}
	holdFlock(t, proj)
	if code, out, errs := runUpdate(t, env, "--project"); code != 3 || !hasAll(errs, proj, "in progress", "livery update --project") {
		t.Errorf("update --project: exit %d: %s%s", code, out, errs)
	}
}

// A machine without a config folder yet takes only the cache lock: a run that finds nothing to
// do creates no config folder.
func TestRunLockNoConfigFolder(t *testing.T) {
	t.Parallel()
	env := enginetest.Env(t)
	if code, out, errs := runUninstall(t, env); code != 0 || !strings.Contains(out, "nothing installed") {
		t.Fatalf("uninstall: exit %d: %s%s", code, out, errs)
	}
	if _, err := os.Stat(paths.ConfigDir(env)); !os.IsNotExist(err) {
		t.Errorf("config folder: %v, want it not created", err)
	}
}

// A run that read the config before another run saved a new one stops once it holds the run
// lock instead of applying the old config (#111).
func TestRunStopsWhenConfigChangedBeforeLock(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, files("skill v1\n"), "v0.1.0")
	env := enginetest.Env(t)
	writeConfig(t, env, src)
	loaded := configSnapshot(env)
	cfg, _, err := config.Load(paths.ConfigFile(env), "livery setup")
	if err != nil {
		t.Fatal(err)
	}
	// Another run's setup saves a new config.
	if err := (config.Config{Source: src, Channel: "stable", Harnesses: []string{"claude"}}).Save(paths.ConfigFile(env)); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	_, err = prepareChange(&engine.Fetcher{}, "update", cfg, loaded, false, false, false, &out, env)
	var e *exit.Error
	if !errors.As(err, &e) || e.Code != exit.Environment || !hasAll(e.Message, paths.ConfigFile(env), "changed after this run read it", "livery update") {
		t.Fatalf("err %v, want exit 3 naming the config", err)
	}
	// setup names its choices as flags, so an interactive run is not asked again.
	_, err = prepareChange(&engine.Fetcher{}, "setup", cfg, loaded, false, false, false, &out, env)
	if err == nil || !strings.Contains(err.Error(), "run livery setup --source "+src+` --harness kiro --team "" again`) {
		t.Fatalf("setup: %v", err)
	}
	for _, p := range []string{filepath.Join(env.Home, ".kiro"), paths.LockFile(env)} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want nothing written", p, err)
		}
	}
	// The lock was given back: the next run goes ahead, with the new config.
	if code, out, errs := runUpdate(t, env); code != 0 || !exists(filepath.Join(env.Home, ".claude", "skills", "review", "SKILL.md")) {
		t.Errorf("update: exit %d: %s%s", code, out, errs)
	}
}
