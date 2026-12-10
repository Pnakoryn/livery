//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJourneyMachineOffline(t *testing.T) {
	j := newJourney(t)
	remove := func(path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	const group = `{"hooks":[{"command":"guard.sh","onFailure":"block","type":"command"}],"matcher":"Bash"}`
	commit(t, j.src, "v0.2.0", func() {
		writeFile(t, filepath.Join(j.src, "base/claude/settings/guard.json"),
			`{"hooks":{"PreToolUse":[`+group+`]}}`)
	})
	customRoot := filepath.Join(t.TempDir(), "claude")
	j.env = append(j.env, "CLAUDE_CONFIG_DIR="+customRoot)
	dotfiles := t.TempDir()
	remove(j.path(".kiro"))
	if err := os.Symlink(dotfiles, j.path(".kiro")); err != nil {
		t.Fatal(err)
	}
	unowned := j.path(".kiro/skills/openapi/SKILL.md")
	writeFile(t, unowned, readFile(t, filepath.Join(j.src, "teams/api/skills/openapi/SKILL.md")))
	out, _ := j.expect(0, "setup", "--source", j.src, "--harness", "kiro", "--harness", "claude", "--team", "api")
	j.has(out, "kept, yours: ~/.kiro/skills/openapi/SKILL.md (matches; eligible for --adopt)")

	if err := os.Rename(j.src, j.src+"-unavailable"); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(t.TempDir(), "absent")
	j.env = append(j.env, "PATH="+t.TempDir(), "XDG_CACHE_HOME="+cache)
	remove(unowned)

	args := []string{"doctor", "--offline"}
	beforeHome, beforeCustom, beforeDotfiles := walk(t, j.home), walk(t, customRoot), walk(t, dotfiles)
	out, _ = j.expect(0, args...)
	// A machine lock records the executable bit of every owned file (#84).
	j.has(out, "saved machine selections match the lock", "owned content matches the lock; recorded executable bits match")
	if strings.Contains(out, "verification limit") {
		t.Fatalf("a lock written by this livery has a mode verification limit:\n%s", out)
	}
	sameWalk(t, "offline doctor and home", beforeHome, walk(t, j.home))
	sameWalk(t, "offline doctor and custom root", beforeCustom, walk(t, customRoot))
	sameWalk(t, "offline doctor and dotfiles", beforeDotfiles, walk(t, dotfiles))
	if exists(cache) {
		t.Fatal("offline doctor created the cache")
	}

	skill := j.path(".kiro/skills/review/SKILL.md")
	goodSkill := readFile(t, skill)
	remove(skill)
	out, _ = j.expect(1, args...)
	j.has(out, "~/.kiro/skills/review/SKILL.md: missing", "personal layer")
	writeFile(t, skill, "edited")
	out, _ = j.expect(1, args...)
	j.has(out, "~/.kiro/skills/review/SKILL.md: content modified")
	remove(skill)
	linkTarget := filepath.Join(t.TempDir(), "SKILL.md")
	writeFile(t, linkTarget, goodSkill)
	if err := os.Symlink(linkTarget, skill); err != nil {
		t.Fatal(err)
	}
	out, _ = j.expect(1, args...)
	j.has(out, "~/.kiro/skills/review/SKILL.md: symbolic link")
	remove(skill)
	writeFile(t, skill, goodSkill)

	// The executable bit of an owned file: cleared on the helper, set on a plain file.
	for path, mode := range map[string]os.FileMode{
		j.path(".kiro/skills/review/scripts/check.sh"): 0o644,
		skill: 0o755,
	} {
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		out, _ = j.expect(1, args...)
		rel := "~/" + strings.TrimPrefix(path, j.home+"/")
		j.has(out, rel+": executable bit modified")
		if strings.Contains(out, rel+": content modified") {
			t.Fatalf("a mode change reported as a content change:\n%s", out)
		}
		if err := os.Chmod(path, before.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}

	statePath := filepath.Join(customRoot, ".claude.json")
	var state struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(readFile(t, statePath)), &state); err != nil {
		t.Fatal(err)
	}
	saveJSON := func(path string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, string(data))
	}
	var ownedServer string
	for name, server := range state.Servers {
		ownedServer = name
		server["unrelated"] = true
	}
	state.Servers["user-owned"] = map[string]any{"command": "custom"}
	saveJSON(statePath, state)
	j.expect(0, args...)
	goodState := readFile(t, statePath)
	delete(state.Servers, ownedServer)
	saveJSON(statePath, state)
	out, _ = j.expect(1, args...)
	j.has(out, statePath, "mcpServers", ownedServer, "missing")
	writeFile(t, statePath, goodState)

	settings := filepath.Join(customRoot, "settings.json")
	goodSettings := readFile(t, settings)
	writeFile(t, settings, `{"hooks":{"PreToolUse":[]}}`)
	out, _ = j.expect(1, args...)
	j.has(out, settings, "hooks.PreToolUse", "missing or modified")
	writeFile(t, settings, "{")
	out, _ = j.expect(1, args...)
	j.has(out, "finding  drift", settings, "settings")
	writeFile(t, settings, goodSettings)

	cfgPath := j.path(".config/livery/config.json")
	goodConfig := readFile(t, cfgPath)
	writeFile(t, cfgPath, strings.Replace(goodConfig, `"api"`, `"web"`, 1))
	out, _ = j.expect(1, args...)
	j.has(out, "finding  selections", cfgPath, "on teams", "livery update --plan")
	writeFile(t, cfgPath, goodConfig)

	lockPath := j.path(".config/livery/lock.json")
	goodLock := readFile(t, lockPath)
	for _, tc := range []struct {
		field string
		value any
		want  string
		fix   string
	}{
		{"schema", 1, "older livery", "livery setup --plan"},
		{"schema", 99, "newer livery", "upgrade livery"},
		{"files", nil, "no files inventory", "livery setup --plan"},
		{"teams", nil, "incomplete lock", "livery setup --plan"},
		{"commit", "not-a-commit", "invalid lock commit", "livery setup --plan"},
		{"tag", nil, "missing lock tag", "livery setup --plan"},
		{"tag", "main", "invalid or missing lock tag", "livery setup --plan"},
		{"partial", true, "records a partial install", "livery update"},
	} {
		var inventory map[string]any
		if err := json.Unmarshal([]byte(goodLock), &inventory); err != nil {
			t.Fatal(err)
		}
		inventory[tc.field] = tc.value
		saveJSON(lockPath, inventory)
		out, _ = j.expect(1, args...)
		j.has(out, lockPath, tc.want, tc.fix)
	}

	// An update interrupted while adding Kiro keeps the previous harness selection
	// in both the lock and config, but the lock records writes already made to Kiro.
	var recoveryLock, previousConfig map[string]any
	if err := json.Unmarshal([]byte(goodLock), &recoveryLock); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(goodConfig), &previousConfig); err != nil {
		t.Fatal(err)
	}
	recoveryLock["schema"] = 4
	recoveryLock["partial"] = true
	recoveryLock["harnesses"] = []string{"claude"}
	previousConfig["harnesses"] = []string{"claude"}
	saveJSON(lockPath, recoveryLock)
	saveJSON(cfgPath, previousConfig)
	out, _ = j.expect(1, args...)
	j.has(out, "records a partial install", "saved machine selections match the lock", "owned content matches the lock")
	if strings.Contains(out, "finding  drift:") {
		t.Fatalf("recovery lock misreported intact files as drift:\n%s", out)
	}

	writeFile(t, lockPath, goodLock)
	writeFile(t, cfgPath, goodConfig)
	j.expect(0, args...)
}

// A machine lock from before mode recording (0.5.0 and older) reads, reports its modes as
// unverified with the command that records them, and livery update records them (#84).
func TestJourneyMachineLockWithoutModes(t *testing.T) {
	j := newJourney(t)
	j.expect(0, "setup", "--source", j.src, "--harness", "kiro")
	lockPath := j.path(".config/livery/lock.json")
	var lock map[string]any
	if err := json.Unmarshal([]byte(readFile(t, lockPath)), &lock); err != nil {
		t.Fatal(err)
	}
	if lock["executable"] == nil {
		t.Fatal("a machine install should record executable modes")
	}
	delete(lock, "executable")
	lock["schema"] = 2
	data, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, lockPath, string(data))

	out, _ := j.expect(0, "doctor", "--offline")
	j.has(out, "info     verification limit:", "their modes are unverified -> run livery update to record them")
	j.expect(0, "update")
	out, _ = j.expect(0, "doctor", "--offline")
	j.has(out, "recorded executable bits match")
	if strings.Contains(out, "verification limit") {
		t.Fatalf("update did not record the modes:\n%s", out)
	}
}
