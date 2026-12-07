package cli

import (
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

func agentUnsetFiles(agentArg string) map[string]string {
	f := files("skill v1\n")
	f["base/mcp/shared.json"] = `{"url":"${PROBE_SHARED_URL}"}`
	f["teams/t1/kiro/agents/t1.json"] = `{"name":"t1","mcpServers":{"db":{"command":"db-mcp",` +
		`"args":["--flag=` + agentArg + `"],"env":{"DB_PASSWORD":"${PROBE_AGENT_ENV}","SET":"${PROBE_SET}"}}}}`
	return f
}

// A server declared in an installed agent file gets the same note and doctor line as a shared
// server, naming the server and the file; only unset variables are named, never a value.
func TestUnsetVariablesOfAgentServers(t *testing.T) {
	t.Parallel()
	const shared = "note    mcp shared: PROBE_SHARED_URL is not set in this shell; set it before you start your coding agent"
	const agent = "note    mcp db in kiro/agents/t1.json: PROBE_AGENT_ARG, PROBE_AGENT_ENV are not set in this shell; set them before you start your coding agent"
	src := enginetest.Source(t, agentUnsetFiles("pre-${PROBE_AGENT_ARG}-post"), "v0.1.0")
	env := enginetest.Env(t)
	env.Getenv = func(k string) string {
		if k == "PROBE_SET" {
			return "s3cret-value"
		}
		return ""
	}

	_, out, _ := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "t1", "--plan")
	if got := linesWith(out, "not set in this shell"); len(got) != 2 || got[0] != shared || got[1] != agent {
		t.Errorf("setup --plan notes = %q\n%s", got, out)
	}
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "kiro", "--team", "t1")
	if code != 0 {
		t.Fatalf("setup: %d %s%s", code, out, errs)
	}
	if got := linesWith(out, "not set in this shell"); len(got) != 2 || got[1] != agent {
		t.Errorf("setup notes = %q\n%s", got, out)
	}
	if strings.Contains(out+errs, "PROBE_SET") || strings.Contains(out+errs, "s3cret-value") {
		t.Errorf("a set variable or its value is printed:\n%s%s", out, errs)
	}

	code, out, errs = runDoctor(t, env)
	if code != 0 {
		t.Fatalf("doctor: %d %s%s", code, out, errs)
	}
	if got := linesWith(out, "mcp db in kiro/agents/t1.json:"); len(got) != 1 || !strings.HasPrefix(got[0], "info     ") {
		t.Errorf("doctor lines = %q\n%s", got, out)
	}

	// Nothing to do: update stays quiet. The agent file changes: its note is back, alone.
	if _, out, _ = runUpdate(t, env); strings.Contains(out, "not set in this shell") {
		t.Errorf("update with nothing to do:\n%s", out)
	}
	enginetest.Commit(t, src, agentUnsetFiles("v2-${PROBE_AGENT_ARG}"), "v0.2.0")
	code, out, errs = runUpdate(t, env)
	if code != 0 {
		t.Fatalf("update: %d %s%s", code, out, errs)
	}
	if got := linesWith(out, "not set in this shell"); len(got) != 1 || got[0] != agent {
		t.Errorf("update notes = %q\n%s", got, out)
	}
}

// An agent file of a harness that is not installed is not installed either, so its variables
// are not named.
func TestUnsetVariablesOfAnotherHarnessAgent(t *testing.T) {
	t.Parallel()
	src := enginetest.Source(t, agentUnsetFiles("${PROBE_AGENT_ARG}"), "v0.1.0")
	env := enginetest.Env(t)
	code, out, errs := runSetup(t, env, "", false, "--source", src, "--harness", "claude", "--team", "t1")
	if code != 0 {
		t.Fatalf("setup: %d %s%s", code, out, errs)
	}
	if got := linesWith(out, "not set in this shell"); len(got) != 1 || !strings.Contains(got[0], "mcp shared:") {
		t.Errorf("notes = %q\n%s", got, out)
	}
}
