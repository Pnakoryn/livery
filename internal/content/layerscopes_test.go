package content

import (
	"strings"
	"testing"
	"testing/fstest"
)

func manifest(t *testing.T, data string) (Manifest, error) {
	t.Helper()
	return ReadManifest(fstest.MapFS{"livery.json": {Data: []byte(data)}})
}

func TestLayerScopes(t *testing.T) {
	m, err := manifest(t, `{"schema": 1, "layer_scopes": {"base": ["machine"], "teams": {"web": ["project"], "both": ["machine", "project"]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	ls := m.LayerScopes
	for _, c := range []struct {
		team, scope string
		want        bool
	}{
		{"", MachineScope, true}, {"", ProjectScope, false},
		{"web", MachineScope, false}, {"web", ProjectScope, true},
		{"both", MachineScope, true}, {"both", ProjectScope, true},
		{"unlisted", MachineScope, true}, {"unlisted", ProjectScope, true},
	} {
		if got := ls.InScope(c.team, c.scope); got != c.want {
			t.Errorf("InScope(%q, %s) = %v, want %v", c.team, c.scope, got, c.want)
		}
	}
	if ls.Only("") != MachineScope || ls.Only("web") != ProjectScope || ls.Only("both") != "" || ls.Only("unlisted") != "" {
		t.Errorf("Only: base %q web %q both %q unlisted %q", ls.Only(""), ls.Only("web"), ls.Only("both"), ls.Only("unlisted"))
	}
	if !ls.Declared() {
		t.Error("Declared = false")
	}
	if m, _ := manifest(t, `{"schema": 1}`); m.LayerScopes.Declared() || !m.LayerScopes.InScope("", ProjectScope) {
		t.Error("without layer_scopes every layer installs everywhere")
	}
}

func TestLayerScopesRejects(t *testing.T) {
	for name, value := range map[string]string{
		"not an object":   `["machine"]`,
		"null":            `null`,
		"unknown key":     `{"base": ["machine"], "team": {}}`,
		"empty base":      `{"base": []}`,
		"unknown scope":   `{"base": ["laptop"]}`,
		"repeated scope":  `{"base": ["machine", "machine"]}`,
		"bad team name":   `{"teams": {"Web_App": ["project"]}}`,
		"team without":    `{"teams": {"web": null}}`,
		"team empty list": `{"teams": {"web": []}}`,
		// Keys are exact and appear once (#93).
		"capital key":   `{"Base": ["machine"]}`,
		"upper teams":   `{"TEAMS": {"web": ["project"]}}`,
		"repeated key":  `{"base": ["machine"], "base": ["project"]}`,
		"repeated team": `{"teams": {"web": ["project"], "web": ["machine"]}}`,
		"teams not obj": `{"teams": ["web"]}`,
		"team not list": `{"teams": {"web": "project"}}`,
		"base not list": `{"base": "machine"}`,
	} {
		if _, err := manifest(t, `{"schema": 1, "layer_scopes": `+value+`}`); err == nil || !strings.Contains(err.Error(), "layer_scopes") {
			t.Errorf("%s: err %v, want a layer_scopes error", name, err)
		}
	}
}
