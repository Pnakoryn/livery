package content

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"sort"

	"github.com/Pnakoryn/livery/internal/exit"
)

// The two scopes a layer can install in.
const (
	MachineScope = "machine"
	ProjectScope = "project"
)

// LayerScopes is livery.json's layer_scopes: the scopes base and each listed team install in.
// A layer it does not list installs in every scope the repository supports. Base and the teams
// are kept apart because a team may itself be named "base".
type LayerScopes struct {
	Base  []string            `json:"base,omitempty"`
	Teams map[string][]string `json:"teams,omitempty"`
}

// Declared reports whether livery.json has layer_scopes at all.
func (l LayerScopes) Declared() bool { return l.Base != nil || l.Teams != nil }

// InScope reports whether a layer installs in scope: base when team is "", else that team.
func (l LayerScopes) InScope(team, scope string) bool {
	s := l.Base
	if team != "" {
		s = l.Teams[team]
	}
	return s == nil || slices.Contains(s, scope)
}

// Only is the one scope a layer is limited to, or "" when it installs in both.
func (l LayerScopes) Only(team string) string {
	machine, project := l.InScope(team, MachineScope), l.InScope(team, ProjectScope)
	switch {
	case machine && !project:
		return MachineScope
	case project && !machine:
		return ProjectScope
	}
	return ""
}

// ScopeNames are the teams layer_scopes lists, sorted.
func (l LayerScopes) ScopeNames() []string {
	names := make([]string, 0, len(l.Teams))
	for n := range l.Teams {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func parseLayerScopes(raw json.RawMessage) (LayerScopes, error) {
	bad := func(what string) error {
		return exit.Usagef("livery.json: layer_scopes %s; write it as {\"base\": [\"machine\"], \"teams\": {\"<team>\": [\"project\"]}} with the scopes machine and project, then run livery check DIR", what)
	}
	// The keys are matched exactly and once each, as at the top level of livery.json:
	// encoding/json would take "Base" for base and let a repeated team's last entry win.
	var l LayerScopes
	top, dup, ok := objectMembers(raw)
	if !ok {
		return l, bad("is not an object with base and teams")
	}
	if dup != "" {
		return l, bad("has the key " + JSONString(dup) + " twice")
	}
	// Sorted, so a layer_scopes with several problems always names the same one first.
	for _, key := range slices.Sorted(maps.Keys(top)) {
		value := top[key]
		switch key {
		case "base":
			if json.Unmarshal(value, &l.Base) != nil {
				return l, bad("base is not a list of scopes")
			}
		case "teams":
			if bytes.Equal(value, []byte("null")) {
				continue
			}
			teams, dup, ok := objectMembers(value)
			if !ok {
				return l, bad("teams is not an object of team names")
			}
			if dup != "" {
				return l, bad("teams lists team " + JSONString(dup) + " twice")
			}
			l.Teams = map[string][]string{}
			for _, name := range slices.Sorted(maps.Keys(teams)) {
				var scopes []string
				if json.Unmarshal(teams[name], &scopes) != nil {
					return l, bad("teams." + JSONString(name) + " is not a list of scopes")
				}
				l.Teams[name] = scopes
			}
		default:
			return l, bad("has the unknown key " + JSONString(key) + " (only base and teams, in lowercase)")
		}
	}
	check := func(name string, scopes []string) error {
		if scopes == nil {
			return nil
		}
		if len(scopes) == 0 {
			return bad(name + " lists no scope")
		}
		for i, s := range scopes {
			if (s != MachineScope && s != ProjectScope) || slices.Contains(scopes[:i], s) {
				return bad(name + " has an unknown or repeated scope " + JSONString(s))
			}
		}
		return nil
	}
	if err := check("base", l.Base); err != nil {
		return l, err
	}
	for _, name := range l.ScopeNames() {
		if !ValidName(name) {
			return l, bad("teams has an invalid team name " + JSONString(name))
		}
		scopes := l.Teams[name]
		if scopes == nil {
			return l, bad("teams." + name + " lists no scope")
		}
		if err := check("teams."+name, scopes); err != nil {
			return l, err
		}
	}
	return l, nil
}

// objectMembers reads raw as one JSON object and returns its members. dup is the first key that
// appears twice; ok is false when raw is not an object.
func objectMembers(raw []byte) (members map[string]json.RawMessage, dup string, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, "", false
	}
	members = map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		key, isKey := t.(string)
		if err != nil || !isKey {
			return nil, "", false
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, "", false
		}
		if _, seen := members[key]; seen && dup == "" {
			dup = key
		}
		members[key] = v
	}
	if _, err := dec.Token(); err != nil {
		return nil, "", false
	}
	return members, dup, true
}
