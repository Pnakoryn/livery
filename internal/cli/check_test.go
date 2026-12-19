package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/Pnakoryn/livery/internal/content/contenttest"
	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

func runCheck(t *testing.T, args ...string) (int, string) {
	t.Helper()
	code, out, errs := runCLI(t, enginetest.Env(t), "", false, append([]string{"check"}, args...)...)
	return code, out + errs
}

func checkCopy(t *testing.T) string {
	t.Helper()
	return contenttest.Source(t, t.TempDir())
}

// hasAll reports whether s contains every part: tests of a message assert the file or flag it
// names, the next command and a key word of the reason, not the whole sentence.
func hasAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func fakeToken() string { return "ghp_" + strings.Repeat("aB3dE5gH7j", 3) + "AbCdEf" }

func appendTo(t *testing.T, p, s string) {
	t.Helper()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func TestCheckClean(t *testing.T) {
	t.Parallel()
	code, out := runCheck(t, checkCopy(t))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, w := range []string{"ok       manifest:", "ok       layer base:", "ok       render kiro:", "ok       render claude:", "ok       secrets:"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in %s", w, out)
		}
	}
}

func TestCheckDeclaredTeamOverlap(t *testing.T) {
	t.Parallel()
	dir := enginetest.Source(t, map[string]string{
		"livery.json":                     `{"schema":1}`,
		"teams/api/instructions/style.md": "API style\n",
		"teams/web/instructions/style.md": "Web style\n",
	}, "v0.1.0")
	manifest := filepath.Join(dir, "livery.json")
	const api = "team:api: instructions/style.md"
	const web = "team:web: instructions/style.md"
	if code, out := runCheck(t, dir); code != 0 || !hasAll(out, "info     team overlap:", api, web, "base and 2 teams render") {
		t.Fatalf("exit %d: %s", code, out)
	}
	env := enginetest.Env(t)
	withKiro(t, env)
	code, out, errs := runSetup(t, env, "", false, "--source", dir, "--harness", "kiro", "--team", "api", "--team", "web")
	if code != 1 || !hasAll(errs, api, web, "same item in two teams") {
		t.Fatalf("exit %d: %s%s", code, out, errs)
	}
	if err := os.WriteFile(manifest, []byte(`{"schema":1,"team_combinations":[["api","web"]]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := runCheck(t, dir); code != 1 || !hasAll(out, "finding  combine: with team combination api, web: "+api+" and "+web) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// A layer's allow rule that is wider than one MCP server's tools is a finding, not a write.
func TestCheckRejectsAWideAllowRule(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"livery.json":                      `{"schema":1,"supported_harnesses":["claude"]}`,
		"teams/api/claude/settings/a.json": `{"permissions":{"allow":["Bash(*)"]}}`,
	})
	if code, out := runCheck(t, dir); code != 1 || !hasAll(out,
		"finding  render claude:", "team:api: claude/settings/a.json", `"Bash(*)" is not installed`, "mcp__<server>__*",
	) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckTeamCombinationSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const webSettings = "teams/web/claude/settings/web.json"
	const apiRule = `{"permissions":{"deny":["Read(.env)"]}}`
	writeFiles(t, dir, map[string]string{
		"livery.json":                        `{"schema":1,"supported_harnesses":["claude"],"team_combinations":[["api","web"]]}`,
		"teams/api/claude/settings/api.json": apiRule,
		webSettings:                          `{"permissions":{"deny":["Read(.env.local)"]}}`,
	})
	if code, out := runCheck(t, dir); code != 0 ||
		!strings.Contains(out, "ok       render claude: base and 2 teams render (declared combinations rendered: 1)") ||
		strings.Contains(out, "render kiro") || strings.Contains(out, "render opencode") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(webSettings)), []byte(apiRule), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := runCheck(t, dir); code != 1 || !hasAll(out,
		"finding  render claude: with team combination api, web:",
		`element "Read(.env)" of "permissions.deny" wanted twice`,
		"team:api: claude/settings/api.json", "team:web: claude/settings/web.json",
	) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckSecretAndAllow(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	tok := fakeToken()
	appendTo(t, filepath.Join(dir, "base/skills/review/SKILL.md"), "\ntoken = "+tok+"\n")
	code, out := runCheck(t, dir)
	if code != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if strings.Contains(out, tok) {
		t.Fatalf("token printed: %s", out)
	}
	m := regexp.MustCompile(`finding  secrets: base/skills/review/SKILL\.md:\d+: possible secret \(github-pat, fingerprint ([0-9a-f]{12})\)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no finding line: %s", out)
	}
	allow := filepath.Join(dir, "secrets-allow")
	line := "base/skills/review/SKILL.md " + m[1] + "\n"
	if err := os.WriteFile(allow, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := runCheck(t, dir); code != 0 {
		t.Fatalf("allowed: exit %d: %s", code, out)
	}
	appendTo(t, allow, "base/x.md 0123456789ab\n")
	code, out = runCheck(t, dir)
	if code != 0 || strings.Count(out, "info     secrets: secrets-allow: base/x.md 0123456789ab is not needed any more") != 1 {
		t.Fatalf("unused: exit %d: %s", code, out)
	}
}

func TestCheckNoManifest(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.Remove(filepath.Join(dir, "livery.json")); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !strings.HasPrefix(out, "finding  manifest:") || !strings.Contains(out, "livery doctor") || strings.Count(out, "finding  ") != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckMalformedManifestRunsOthers(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.WriteFile(filepath.Join(dir, "livery.json"), []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	appendTo(t, filepath.Join(dir, "base/skills/review/SKILL.md"), "\ntoken = "+fakeToken()+"\n")
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, "finding  manifest:") || !strings.Contains(out, "possible secret (github-pat") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckBrokenLayerAndSecret(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.WriteFile(filepath.Join(dir, "base/mcp/bad.json"), []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	appendTo(t, filepath.Join(dir, "base/skills/review/SKILL.md"), "\ntoken = "+fakeToken()+"\n")
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, "ok       manifest:") || !strings.Contains(out, "finding  layer base:") ||
		!strings.Contains(out, "bad.json") || !strings.Contains(out, "possible secret (github-pat") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckAdapterNoteIsInfo(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	code, out := runCheck(t, dir)
	if code != 0 || !strings.Contains(out, "info     render opencode: instruction go applies to every file") || strings.Count(out, "instruction go applies") != 1 {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckBinaryAllowed(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.WriteFile(filepath.Join(dir, "base/skills/review/logo.png"), []byte("\x00PNG"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, "binary file, not scanned") || !strings.Contains(out, "secrets-allow") {
		t.Fatalf("exit %d: %s", code, out)
	}
	var line string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "logo.png") {
			line = l
		}
	}
	if strings.Contains(line, "${NAME}") || strings.Contains(line, "possible secret") {
		t.Fatalf("line: %s", line)
	}
	i := strings.Index(line, `add the line "`)
	allowLine := strings.SplitN(line[i+len(`add the line "`):], `"`, 2)[0]
	if err := os.WriteFile(filepath.Join(dir, "secrets-allow"), []byte(allowLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := runCheck(t, dir); code != 0 {
		t.Fatalf("allowed: exit %d: %s", code, out)
	}
}

func TestCheckBadMCP(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.WriteFile(filepath.Join(dir, "base/mcp/bad.json"), []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, "finding  layer base:") || !strings.Contains(out, "bad.json") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckUsage(t *testing.T) {
	t.Parallel()
	if code, out := runCheck(t, "--help"); code != 0 ||
		!hasAll(out, "unpublished and Git-ignored local files", "Git export of an already committed candidate") {
		t.Fatalf("help: exit %d: %s", code, out)
	}
	if code, out := runCheck(t, filepath.Join(t.TempDir(), "nope")); code != 2 {
		t.Fatalf("missing: exit %d: %s", code, out)
	}
	if code, out := runCheck(t, "a", "b"); code != 2 {
		t.Fatalf("two args: exit %d: %s", code, out)
	}
}

func TestCheckSkipsGit(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git/config"), []byte("token = "+fakeToken()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := runCheck(t, dir); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckReportsLinkOutsideLayers(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.Symlink("livery.json", filepath.Join(dir, "base", "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, `finding  links: "base/AGENTS.md" in the shared repository is a link; links are not allowed`) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckReportsLinkedBaseAndTeams(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"base", "teams"} {
		dir := checkCopy(t)
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		code, out := runCheck(t, dir)
		if code != 1 || !strings.Contains(out, `links: "`+name+`" in the shared repository is a link`) {
			t.Fatalf("%s: exit %d: %s", name, code, out)
		}
	}
}

func TestCheckLinkedRootScansSecrets(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	appendTo(t, filepath.Join(dir, "base/skills/review/SKILL.md"), "\ntoken = "+fakeToken()+"\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, link)
	if code != 1 || !strings.Contains(out, "possible secret (github-pat") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckBinaryNotClean(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := os.WriteFile(filepath.Join(dir, "base/skills/review/client.p12"), []byte("\x30\x82\x00\x01"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "base/skills/review/blob.bin"), []byte("a\x00b"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, "client.p12:0: possible secret (pkcs12-file") || !strings.Contains(out, "blob.bin: binary file, not scanned") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckReportsFifo(t *testing.T) {
	t.Parallel()
	dir := checkCopy(t)
	if err := syscall.Mkfifo(filepath.Join(dir, "base", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, dir)
	if code != 1 || !strings.Contains(out, `finding  links: "base/pipe" in the shared repository has an unsupported file type`) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCheckRefMatchesSetupExport(t *testing.T) {
	t.Parallel()
	repo := enginetest.Source(t, teamFiles(), "v0.1.0")
	enginetest.Commit(t, repo, map[string]string{
		".gitattributes": "base/skills/review/SKILL.md export-ignore\n",
	}, "v0.2.0")
	if code, out := runCheck(t, repo); code != 0 {
		t.Fatalf("working tree: exit %d: %s", code, out)
	}
	if code, out := runCheck(t, "--ref", "v0.2.0", repo); code != 0 ||
		!hasAll(out, "info     commit:", "(livery "+version()+")") {
		t.Fatalf("candidate export: exit %d: %s", code, out)
	}
	env := enginetest.Env(t)
	code, out, errs := runSetup(t, env, "", false, "--source", repo, "--channel", "v0.2.0", "--harness", "kiro")
	if code != 0 {
		t.Fatalf("candidate setup: exit %d: %s%s", code, out, errs)
	}

	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("token="+fakeToken()), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := runCheck(t, repo); code != 1 || !hasAll(out, ".env", "possible secret") {
		t.Fatalf("working tree with local token: exit %d: %s", code, out)
	}
	if code, out := runCheck(t, "--ref", "v0.1.0", repo); code != 0 {
		t.Fatalf("previous export: exit %d: %s", code, out)
	}
}

func TestCheckWorkingTreeFindingsAndCommittedCandidate(t *testing.T) {
	t.Parallel()
	repo := enginetest.Source(t, map[string]string{
		"livery.json": `{"schema":1}`,
		".gitignore":  "generated/\n",
	})
	badItem := "base/mcp/bad.json"
	ignoredBinaries := []string{"generated/first.bin", "generated/second.bin"}
	local := map[string]string{badItem: "{nope"}
	for _, path := range ignoredBinaries {
		local[path] = "a\x00b"
	}
	for path, data := range local {
		full := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	const hint = "info     working tree:"
	code, out := runCheck(t, repo)
	if code != 1 || !hasAll(out, "finding  layer base:", "bad.json", "livery check --ref REF DIR") ||
		strings.Count(out, hint) != 1 || !strings.Contains(out, "3 finding(s)") {
		t.Fatalf("working tree: exit %d: %s", code, out)
	}
	for _, path := range ignoredBinaries {
		if !strings.Contains(out, path+": binary file, not scanned") {
			t.Errorf("missing finding for %s: %s", path, out)
		}
	}
	if code, out := runCheck(t, "--ref", "HEAD", repo); code != 0 || strings.Contains(out, hint) {
		t.Fatalf("original candidate: exit %d: %s", code, out)
	}

	enginetest.Commit(t, repo, map[string]string{badItem: local[badItem]}, "")
	if code, out := runCheck(t, "--ref", "HEAD", repo); code != 1 ||
		!hasAll(out, "finding  layer base:", "bad.json", "1 finding(s)") || strings.Contains(out, hint) {
		t.Fatalf("invalid candidate: exit %d: %s", code, out)
	}
}

func TestCheckIgnoredHintWithSubmoduleFinding(t *testing.T) {
	t.Parallel()
	repo := enginetest.Source(t, map[string]string{
		"livery.json": `{"schema":1}`,
		".gitignore":  "generated/\n",
	})
	submodule := enginetest.Source(t, map[string]string{"fixture.bin": "a\x00b"})
	// The submodule finding is scanned first, so Git aborts before checking generated/.
	cmd := exec.Command("git", "-c", "protocol.file.allow=always", "submodule", "add", "--quiet", "--", submodule, "dependency")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("add fixture submodule: %v\n%s", err, out)
	}
	generated := filepath.Join(repo, "generated")
	if err := os.Mkdir(generated, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(generated, "local.bin"), []byte("a\x00b"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, repo)
	if code != 1 || !hasAll(out, "dependency/fixture.bin: binary file", "generated/local.bin: binary file", "2 finding(s)") ||
		strings.Count(out, "info     working tree:") != 1 {
		t.Fatalf("working tree with submodule: exit %d: %s", code, out)
	}
}

func TestCheckRefRejectsInvalidRef(t *testing.T) {
	t.Parallel()
	repo := enginetest.Source(t, teamFiles())
	for _, ref := range []string{"", "--help", "missing", "HEAD^{tree}"} {
		if code, out := runCheck(t, "--ref", ref, repo); code != 2 || !hasAll(out, "--ref", "livery check") {
			t.Errorf("ref %q: exit %d: %s", ref, code, out)
		}
	}
}

func TestCheckRefScansCommittedBytes(t *testing.T) {
	t.Parallel()
	token := fakeToken()
	skill := "base/skills/review/SKILL.md"
	src := enginetest.Source(t, map[string]string{
		"livery.json":    `{"schema":1}`,
		".gitattributes": skill + " export-ignore export-subst\n",
		skill:            "token = " + token + "\n$Format:%D$\n",
	})
	code, out := runCheck(t, "--ref", "HEAD", src)
	if code != 1 || !hasAll(out, "ok       manifest:", skill, "possible secret (github-pat") || strings.Contains(out, token) {
		t.Fatalf("export scan: exit %d: %s", code, out)
	}
}

func TestCheckAndStrictSetupRejectFileDirectoryCollision(t *testing.T) {
	t.Parallel()
	const api = "team:api: kiro/agents/shared"
	const web = "team:web: kiro/agents/shared/nested.json"
	const tag = "v1.0.0"
	repo := enginetest.Source(t, map[string]string{
		"livery.json":                              `{"schema":1,"team_combinations":[["api","web"]]}`,
		"base/mcp/docs.json":                       `{"url":"https://example.com/mcp"}`,
		"teams/api/kiro/agents/shared":             "{}\n",
		"teams/web/kiro/agents/shared/nested.json": "{}\n",
	}, tag)
	if code, out := runCheck(t, "--ref", tag, repo); code != 1 || !hasAll(out,
		"finding  render kiro: with team combination api, web:", api, web, "as a directory",
	) {
		t.Fatalf("check: exit %d: %s", code, out)
	}

	env, project := projEnv(t)
	code, out, errs := runSetup(t, env, "", false, "--project", "--strict", "--source", repo,
		"--channel", tag, "--harness", "kiro", "--team", "api", "--team", "web")
	if code != 1 || !hasAll(out+errs, api, web, "as a directory") {
		t.Fatalf("setup: exit %d: %s%s", code, out, errs)
	}
	entries, err := os.ReadDir(project)
	if err != nil || len(entries) != 0 {
		t.Fatalf("strict setup wrote to the project: %v, %v", entries, err)
	}
}

// Teams that layer_scopes keeps in different scopes are never installed together, so they do
// not overlap; teams that share a scope still do (#93).
func TestCheckTeamOverlapPerScope(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"teams/api/instructions/style.md": "API style\n",
		"teams/web/instructions/style.md": "Web style\n",
	}
	for name, c := range map[string]struct {
		scopes   string
		overlaps int
	}{
		"apart":    {`{"teams": {"api": ["machine"], "web": ["project"]}}`, 0},
		"together": {`{"teams": {"api": ["machine", "project"], "web": ["project"]}}`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := maps.Clone(files)
			f["livery.json"] = `{"schema": 1, "supported_scopes": ["machine", "project"], "layer_scopes": ` + c.scopes + `}`
			code, out := runCheck(t, enginetest.Source(t, f, "v0.1.0"))
			if code != 0 || strings.Count(out, "team overlap") != c.overlaps {
				t.Errorf("exit %d, want %d team overlap line(s):\n%s", code, c.overlaps, out)
			}
		})
	}
}
