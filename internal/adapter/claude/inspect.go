package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/lock"
)

var _ adapter.Inspector = claude{}

// interpreters are programs whose first argument is the script a hook runs.
var interpreters = map[string]bool{"bash": true, "sh": true, "zsh": true, "node": true, "python": true, "python3": true, "ruby": true, "deno": true, "bun": true}

type hookRef struct {
	event, command, script string
	owned                  bool
}

// Inspect checks the hooks livery installed into settings.json: a hook whose script file does
// not exist is a finding (Claude Code skips the hook, or blocks every call when it is set to
// fail closed), and a script that another hook of the user's runs too is reported, since it
// then runs twice.
func (c claude) Inspect(env adapter.Env, owned []adapter.Owned) []adapter.Diagnostic {
	file := filepath.Join(c.Root(env), "settings.json")
	ours := map[string]bool{} // canonical group JSON -> owned
	for _, o := range owned {
		if filepath.Clean(o.Path) == file && strings.HasPrefix(o.Key, "hooks.") {
			ours[o.Key+"\x00"+o.Name] = true
		}
	}
	if len(ours) == 0 {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil // a missing or unreadable file is reported as missing by the install check
	}
	var doc struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	var refs []hookRef
	events := make([]string, 0, len(doc.Hooks))
	for ev := range doc.Hooks {
		events = append(events, ev)
	}
	sort.Strings(events)
	for _, ev := range events {
		for _, group := range doc.Hooks[ev] {
			isOurs := ours["hooks."+ev+"\x00"+canonicalString(group)]
			var g struct {
				Hooks []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			}
			if json.Unmarshal(group, &g) != nil {
				continue
			}
			for _, h := range g.Hooks {
				if h.Type == "command" && h.Command != "" {
					refs = append(refs, hookRef{ev, h.Command, scriptOf(h.Command, c.Root(env), env), isOurs})
				}
			}
		}
	}
	var out []adapter.Diagnostic
	reported := map[string]bool{}
	for _, r := range refs {
		if !r.owned || r.script == "" {
			continue
		}
		show := tilde(env.Home, r.script)
		if _, err := os.Stat(r.script); err != nil && os.IsNotExist(err) && !reported["m"+r.script] {
			reported["m"+r.script] = true
			out = append(out, adapter.Diagnostic{Level: "finding", Name: "hook " + r.event,
				Message: show + " does not exist, and settings.json runs it",
				Fix:     "livery update, or add the script to the shared repository (claude/hooks/)"})
		}
		for _, other := range refs {
			if other.owned || other.script != r.script || reported["d"+r.script] {
				continue
			}
			reported["d"+r.script] = true
			out = append(out, adapter.Diagnostic{Level: "info", Name: "hook " + r.event,
				Message: show + " runs twice: a hook of yours in settings.json runs it too",
				Fix:     "remove your copy, or keep it in the personal layer"})
		}
	}
	return out
}

// canonicalString is the name livery gives a group: its canonical JSON.
func canonicalString(v json.RawMessage) string {
	c, err := lock.Canonical(v)
	if err != nil {
		return ""
	}
	return string(c)
}

// scriptOf is the absolute script a hook command runs: its first word, or the first argument
// after an interpreter, with $HOME, ~, $CLAUDE_PROJECT_DIR and $CLAUDE_CONFIG_DIR expanded. It
// is "" when it cannot tell (a command on the PATH, another variable, a relative path).
func scriptOf(command, root string, env adapter.Env) string {
	fields := strings.Fields(command)
	if len(fields) > 0 && interpreters[filepath.Base(strings.Trim(fields[0], `"'`))] {
		fields = fields[1:]
		for len(fields) > 0 && strings.HasPrefix(fields[0], "-") {
			fields = fields[1:]
		}
	}
	if len(fields) == 0 {
		return ""
	}
	w := strings.NewReplacer(`"`, "", `'`, "").Replace(fields[0])
	if w == "~" || strings.HasPrefix(w, "~/") {
		w = env.Home + w[1:]
	}
	bad := false
	w = os.Expand(w, func(name string) string {
		name, def, hasDef := strings.Cut(name, ":-")
		var v string
		switch name {
		case "HOME":
			v = env.Home
		case "CLAUDE_PROJECT_DIR":
			v = env.Project
		case "CLAUDE_CONFIG_DIR":
			v = root
		default:
			bad = true
		}
		if v == "" && hasDef {
			return os.Expand(def, func(n string) string {
				if n == "HOME" {
					return env.Home
				}
				bad = true
				return ""
			})
		}
		if v == "" {
			bad = true
		}
		return v
	})
	if bad || !filepath.IsAbs(w) {
		return ""
	}
	return filepath.Clean(w)
}

func tilde(home, p string) string {
	if home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}
