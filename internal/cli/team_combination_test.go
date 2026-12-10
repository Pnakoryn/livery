package cli

import (
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/engine/enginetest"
)

// A selection of two or more teams that is none of the declared team_combinations gets one
// note naming it; a declared one, a single team and a bundle without the key get none (#86).
func TestSetupUndeclaredTeamCombinationNote(t *testing.T) {
	t.Parallel()
	bundle := func(manifest string) string {
		f := files("skill v1\n")
		f["livery.json"] = manifest
		for _, team := range []string{"t1", "t2", "t3"} {
			f["teams/"+team+"/instructions/"+team+".md"] = team + " rules\n"
		}
		return enginetest.Source(t, f, "v0.1.0")
	}
	declared := bundle(`{"schema": 1, "team_combinations": [["t2", "t1"]]}`)
	none := bundle(`{"schema": 1}`)
	const note = "note    teams t1, t3 are not one of the team_combinations in livery.json, so livery check has not checked them together; it installs as usual, and the maintainers can add [t1, t3] to team_combinations"
	for _, c := range []struct {
		name, src string
		teams     []string
		want      bool
	}{
		{"undeclared", declared, []string{"t1", "t3"}, true},
		{"declared, other order", declared, []string{"t1", "t2"}, false},
		{"single team", declared, []string{"t3"}, false},
		{"no combinations declared", none, []string{"t1", "t3"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := enginetest.Env(t)
			args := []string{"--source", c.src, "--harness", "kiro"}
			for _, team := range c.teams {
				args = append(args, "--team", team)
			}
			code, out, errs := runSetup(t, env, "", false, args...)
			if code != 0 {
				t.Fatalf("setup: exit %d, want 0: %s%s", code, out, errs)
			}
			if got := len(linesWith(out, "team_combinations")); got != map[bool]int{true: 1, false: 0}[c.want] {
				t.Fatalf("setup: %d team_combinations lines, want note=%v:\n%s", got, c.want, out)
			}
			if c.want && !strings.Contains(out, note+"\n") {
				t.Fatalf("setup: note differs:\n%s", out)
			}
			code, out, errs = runUpdate(t, env)
			if code != 0 || strings.Contains(out, "team_combinations") != c.want {
				t.Errorf("update: exit %d, note=%v, want %v:\n%s%s", code, strings.Contains(out, "team_combinations"), c.want, out, errs)
			}
		})
	}
}
