//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJourneyProjectOfflineSelections(t *testing.T) {
	j := newJourney(t)
	project := t.TempDir()
	j.cwd = project
	git(t, project, "init", "-q", "-b", "main")
	commit := git(t, j.src, "rev-parse", "v0.1.0^{commit}")
	const unowned = ".claude/skills/openapi/SKILL.md"
	writeFile(t, filepath.Join(project, unowned), readFile(t, filepath.Join(j.src, "teams/api/skills/openapi/SKILL.md")))
	out, _ := j.expect(0, "setup", "--project", "--source", j.src,
		"--channel", "v0.1.0", "--expect-commit", commit, "--harness", "claude",
		"--harness", "opencode", "--team", "api", "--team", "web")
	j.has(out, "kept, yours: "+unowned+" (matches; eligible for --adopt)")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "setup")
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, filepath.Dir(clone), "clone", "-q", project, clone)
	if err := os.Rename(j.src, filepath.Join(filepath.Dir(j.src), "unavailable")); err != nil {
		t.Fatal(err)
	}
	local := &journey{t: t, cwd: clone, home: t.TempDir(), env: []string{"PATH=" + t.TempDir()}}
	args := []string{"doctor", "--project", "--offline"}
	out, _ = local.expect(0, args...)
	local.has(out, "saved project selections match the lock")

	path := filepath.Join(clone, ".livery/config.json")
	good := readFile(t, path)
	for _, tt := range []struct {
		name  string
		value any
		want  string
	}{
		{"source", "https://example.invalid/repo.git", "on source"},
		{"channel", "v0.2.0", "on channel"},
		{"expectCommit", strings.Repeat("0", len(commit)), "on expectCommit"},
		{"harnesses", []string{"claude"}, "on harnesses"},
		{"teams", []string{"web", "api"}, "on teams"},
		{"harnesses", []string{"opencode", "claude"}, ""},
		{"expectCommit", strings.ToUpper(commit), ""},
		{"expectCommit", "", ""},
	} {
		var cfg map[string]any
		if err := json.Unmarshal([]byte(good), &cfg); err != nil {
			t.Fatal(err)
		}
		cfg[tt.name] = tt.value
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, string(data))
		if tt.want == "" {
			local.expect(0, args...)
			continue
		}
		out, _ := local.expect(1, args...)
		local.has(out, "finding  selections:", ".livery/config.json", ".livery/lock.json",
			tt.want, "livery update --project --strict", "owned content matches the lock")
	}
	writeFile(t, path, "{")
	out, _ = local.expect(1, args...)
	local.has(out, "finding  config:", ".livery/config.json", "livery setup --project")
	writeFile(t, path, strings.Replace(good, `"claude"`, `"unknown"`, 1))
	out, _ = local.expect(1, args...)
	local.has(out, "finding  config:", "unknown harness")
	writeFile(t, path, good)
	writeFile(t, filepath.Join(clone, unowned), "user edit")
	before := walk(t, clone, ".git")
	local.expect(0, args...)
	sameWalk(t, "offline doctor and clone", before, walk(t, clone, ".git"))
	if entries, err := os.ReadDir(local.home); err != nil || len(entries) != 0 {
		t.Fatalf("offline doctor touched HOME: %v, %v", entries, err)
	}
}

func TestJourneyProjectOffline(t *testing.T) {
	j := newJourney(t)
	const group = `{"hooks":[{"command":"guard.sh","onFailure":"block","type":"command"}],"matcher":"Bash"}`
	commit(t, j.src, "v0.2.0", func() {
		writeFile(t, filepath.Join(j.src, "base/claude/settings/guard.json"),
			`{"permissions":{"deny":["Read(./.env)"]},"hooks":{"PreToolUse":[`+group+`]}}`)
	})
	project := t.TempDir()
	git(t, project, "init", "-q", "-b", "main")
	j.cwd = project
	j.expect(0, "setup", "--project", "--source", j.src, "--harness", "claude", "--harness", "opencode")
	git(t, project, "add", "-A")
	git(t, project, "commit", "-q", "-m", "setup")

	const script = ".claude/skills/review/scripts/check.sh"
	const lockName = ".livery/lock.json"
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, filepath.Dir(clone), "clone", "-q", project, clone)
	online := &journey{t: t, cwd: clone, home: t.TempDir()}
	scriptPath := filepath.Join(clone, script)
	lockPath := filepath.Join(clone, lockName)
	goodLock := readFile(t, lockPath)
	chmod := func(p string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}

	chmod(scriptPath, 0o644)
	out, _ := online.expect(1, "doctor", "--project")
	online.has(out, script+": executable bit modified")
	out, _ = online.expect(1, "doctor", "--project", "--offline")
	online.has(out, script+": executable bit modified", "restore the committed file, including its executable bit")
	if strings.Contains(out, "content modified") {
		t.Fatalf("mode-only drift reported as content drift:\n%s", out)
	}
	out, _ = online.expect(1, "update", "--project")
	online.has(out, script+": executable bit modified")
	if info, err := os.Stat(scriptPath); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("update did not preserve the edited mode: %v, %v", info, err)
	}
	var old map[string]json.RawMessage
	if err := json.Unmarshal([]byte(goodLock), &old); err != nil {
		t.Fatal(err)
	}
	var updated map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(t, lockPath)), &updated); err != nil {
		t.Fatal(err)
	}
	// Schema 5: the lock also records the shared JSON files livery created (#95).
	if string(updated["schema"]) != "5" || string(updated["partial"]) != "true" || len(updated["created"]) == 0 {
		t.Fatalf("want a schema 5 partial lock with created files, got schema=%s partial=%s created=%s", updated["schema"], updated["partial"], updated["created"])
	}
	delete(updated, "partial")
	updated["schema"] = old["schema"]
	if !maps.EqualFunc(old, updated, func(a, b json.RawMessage) bool {
		return bytes.Equal(a, b)
	}) {
		t.Fatalf("update changed the recorded intent\nbefore:\n%s\nafter:\n%s", goodLock, readFile(t, lockPath))
	}
	out, _ = online.expect(1, "doctor", "--project", "--offline")
	online.has(out, "records a partial install", script+": executable bit modified")

	old["schema"] = json.RawMessage("2")
	delete(old, "executable")
	delete(old, "created") // a schema 2 lock has no created records
	saveLock := func() {
		t.Helper()
		data, err := json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, lockPath, string(data))
	}
	saveLock()
	out, _ = online.expect(0, "doctor", "--project")
	online.has(out, "modes are unverified")
	out, _ = online.expect(0, "doctor", "--project", "--offline")
	online.has(out, "modes are unverified")
	online.expect(0, "update", "--project")
	out, _ = online.expect(0, "doctor", "--project", "--offline")
	online.has(out, "recorded executable bits match")

	if err := os.Rename(j.src, filepath.Join(filepath.Dir(j.src), "unavailable")); err != nil {
		t.Fatal(err)
	}
	local := &journey{t: t, cwd: clone, home: t.TempDir(), env: []string{"PATH=" + t.TempDir()}}
	args := []string{"doctor", "--project", "--offline"}
	before := walk(t, clone, ".git")
	out, _ = local.expect(0, args...)
	local.has(out, "owned content matches the lock")
	if strings.Contains(out, "verification limit") {
		t.Fatalf("new install has verification limits:\n%s", out)
	}
	sameWalk(t, "offline doctor and clone", before, walk(t, clone, ".git"))
	if entries, err := os.ReadDir(local.home); err != nil || len(entries) != 0 {
		t.Fatalf("offline doctor touched HOME: %v, %v", entries, err)
	}
	out, _ = local.expect(1, "doctor", "--offline")
	local.has(out, local.path(".config/livery/lock.json"), "is missing")
	// Online diagnostics still try the configured source. Use a fresh cache.
	online.home = t.TempDir()
	out, _ = online.expect(1, "doctor", "--project")
	local.has(out, "finding  source")

	p := func(name string) string { return filepath.Join(clone, name) }
	remove := func(p string) {
		t.Helper()
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	symlink := func(to, path string) {
		t.Helper()
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}

	remove(lockPath)
	out, _ = local.expect(1, args...)
	local.has(out, lockName+" is missing")

	saveLock()
	out, _ = local.expect(0, args...)
	local.has(out, "verification limit", "executable mode")
	writeFile(t, lockPath, `{"schema":3,"livery":"dev","source":"s","commit":"c","files":{},"merged":[{"path":"opencode.json"}]}`)
	out, _ = local.expect(1, args...)
	local.has(out, lockName, "needs a key and entries")
	old["files"] = json.RawMessage(`{"../outside":"sha256:0"}`)
	saveLock()
	out, _ = local.expect(1, args...)
	local.has(out, lockName, "../outside")
	writeFile(t, lockPath, goodLock)

	// Extra settings inside an owned MCP entry, unrelated entries, and extra
	// list elements are all allowed.
	const mcp = ".mcp.json"
	mcpPath := p(mcp)
	updateDoc := func(path string, mutate func(map[string]any)) {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
			t.Fatal(err)
		}
		mutate(doc)
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, string(data))
	}
	updateDoc(mcpPath, func(doc map[string]any) {
		servers := doc["mcpServers"].(map[string]any)
		servers["docs"].(map[string]any)["localPreference"] = true
		servers["mine"] = map[string]any{"command": "mine"}
	})
	// A user config that takes precedence for a future install does not change
	// which file the lock owns or which fields it owns in that file.
	updateDoc(p("opencode.json"), func(doc map[string]any) {
		servers := doc["mcp"].(map[string]any)["servers"].(map[string]any)
		servers["docs"].(map[string]any)["localPreference"] = true
	})
	writeFile(t, p("opencode.jsonc"), `{}`)
	settings := p(".claude/settings.json")
	quotedGroup, err := json.Marshal(group)
	if err != nil {
		t.Fatal(err)
	}
	withDeny := `{"permissions":{"deny":["Read(./mine)","Read(./.env)"]},"hooks":{"PreToolUse":[`
	writeFile(t, settings, withDeny+group+","+string(quotedGroup)+`]}}`)
	local.expect(0, args...)
	writeFile(t, settings, withDeny+string(quotedGroup)+`]}}`)
	out, _ = local.expect(1, args...)
	local.has(out, ".claude/settings.json hooks.PreToolUse["+group+"]: missing or modified")
	writeFile(t, settings, withDeny+group+`]}}`)

	const instruction = ".claude/rules/go.md"
	remove(p(instruction))
	writeFile(t, p(".claude/rules/commits.md"), "edited")
	chmod(p(script), 0o655) // Clear only the owner executable bit, which Git tracks.
	updateDoc(mcpPath, func(doc map[string]any) {
		servers := doc["mcpServers"].(map[string]any)
		servers["docs"].(map[string]any)["url"] = "https://changed.example"
		delete(servers, "github")
	})
	writeFile(t, settings, `{"permissions":{"deny":["Read(./mine)","Read(./changed)"]}}`)
	out, _ = local.expect(1, args...)
	local.has(out, instruction+": missing", ".claude/rules/commits.md: content modified",
		script+": executable bit modified", mcp+" mcpServers.docs: modified",
		mcp+" mcpServers.github: missing", ".claude/settings.json permissions.deny[Read(./.env)]: missing or modified")

	symlink(filepath.Join(project, instruction), p(instruction))
	remove(mcpPath)
	symlink(filepath.Join(project, mcp), mcpPath)
	rules := p(".claude/rules")
	if err := os.Rename(rules, rules+"-old"); err != nil {
		t.Fatal(err)
	}
	symlink(filepath.Join(project, ".claude/rules"), rules)
	out, _ = local.expect(1, args...)
	local.has(out, mcp+": symbolic link", instruction+": symbolic link at .claude/rules")
	remove(rules)
	if err := os.Rename(rules+"-old", rules); err != nil {
		t.Fatal(err)
	}
	out, _ = local.expect(1, args...)
	local.has(out, instruction+": symbolic link at "+instruction)
	remove(lockPath)
	symlink(filepath.Join(project, lockName), lockPath)
	_, errs := local.expect(1, args...)
	local.has(errs, lockName, "symbolic link")
}
