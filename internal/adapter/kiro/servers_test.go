package kiro

import (
	"maps"
	"slices"
	"testing"

	"github.com/Pnakoryn/livery/internal/content"
)

func TestInlineServers(t *testing.T) {
	item := func(name, data string) content.Item {
		return content.Item{Kind: content.Native, Harness: "kiro", Name: name, Files: []content.File{{Path: name, Data: []byte(data)}}}
	}
	agent := `{"name":"a","mcpServers":{"db":{"command":"x"},"api":{"url":"u"}}}`
	got := kiro{}.InlineServers(item("agents/a.json", agent))
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, []string{"api", "db"}) || string(got["db"]) != `{"command":"x"}` {
		t.Fatalf("agent file: got %v", got)
	}
	jsonc := "{\n  // a comment\n  \"mcpServers\": {\"db\": {\"command\": \"x\"},},\n}\n"
	if got := (kiro{}).InlineServers(item("agents/c.json", jsonc)); len(got) != 1 || got["db"] == nil {
		t.Errorf("agent file with comments and trailing commas: got %v", got)
	}
	for name, it := range map[string]content.Item{
		"hook":           item("hooks/a.json", agent),
		"markdown agent": item("agents/a.md", "---\nname: a\n---\n"),
		"not JSON":       item("agents/a.json", "{"),
		"no servers":     item("agents/a.json", `{"name":"a"}`),
		"other harness":  {Kind: content.Native, Harness: "claude", Name: "agents/a.json", Files: []content.File{{Data: []byte(agent)}}},
	} {
		if got := (kiro{}).InlineServers(it); got != nil {
			t.Errorf("%s: got %v, want nil", name, got)
		}
	}
}
