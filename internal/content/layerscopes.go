package content

import (
	"bytes"
	"encoding/json"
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
	var l LayerScopes
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if bytes.Equal(raw, []byte("null")) || dec.Decode(&l) != nil {
		return l, bad("is not an object with base and teams")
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
