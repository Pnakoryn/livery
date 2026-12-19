package claude

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
)

func (c claude) ListFormats(env adapter.Env) []adapter.ListFormat {
	file := filepath.Join(c.Root(env), "settings.json")
	return []adapter.ListFormat{
		{Path: file, Key: "permissions.allow", Kind: adapter.ListString},
		{Path: file, Key: "permissions.ask", Kind: adapter.ListString},
		{Path: file, Key: "permissions.deny", Kind: adapter.ListString},
		{Path: file, Key: "hooks.", Kind: adapter.ListObject},
	}
}

// isSettings reports whether the native file name (below claude/) is settings/<name>.json.
func isSettings(name string) bool {
	name = path.Clean(name)
	rest, ok := strings.CutPrefix(name, settingsDir+"/")
	return ok && !strings.Contains(rest, "/") && strings.HasSuffix(rest, ".json") && len(rest) > len(".json")
}

// eventName is what a hook event key may look like. The key is part of a dotted key path, so
// it cannot hold a ".".
var eventName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// failClosedEvents are the events where a hook that fails or times out lets the action go
// ahead unless it sets onFailure to "block" (Claude Code 2.1.295 or later).
var failClosedEvents = map[string]bool{"PreToolUse": true, "PermissionRequest": true}

// permissionLists are the arrays below "permissions" a layer may add rules to.
var permissionLists = map[string]bool{"allow": true, "ask": true, "deny": true}

// installedKeys names what settingsEntries accepts, for its error messages.
const installedKeys = "permissions.allow, permissions.ask, permissions.deny and hooks"

// oneServerMCPRule reports whether rule grants tools of one named MCP server only:
// mcp__<server>__<tool>, where <server> is not empty and holds no *, <tool> is not empty (it
// may be * or a glob), and the rule holds no "(". A layer's allow rule approves a tool on every
// developer's machine, so nothing wider is installed. Claude Code itself skips an allow glob
// without a literal mcp__<server>__ prefix and an mcp__ rule with parentheses.
func oneServerMCPRule(rule string) bool {
	rest, ok := strings.CutPrefix(rule, "mcp__")
	if !ok || strings.Contains(rule, "(") {
		return false
	}
	server, tool, ok := strings.Cut(rest, "__")
	return ok && server != "" && !strings.Contains(server, "*") && tool != ""
}

// settingsEntries turns one settings/<name>.json into entries of settings.json (file): every
// string of permissions.allow, permissions.ask and permissions.deny is one element of that
// array, every matcher group of hooks.<Event> one element of that event's array. Only those keys
// are accepted: everything else in settings.json stays the user's.
func settingsEntries(file string, data []byte, origin string) ([]adapter.Entry, []string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return nil, nil, fmt.Errorf("must be a JSON object")
	}
	var entries []adapter.Entry
	var notes []string
	for _, k := range sortedKeys(top) {
		switch k {
		case "permissions":
			var perms map[string]json.RawMessage
			if err := json.Unmarshal(top[k], &perms); err != nil || perms == nil {
				return nil, nil, fmt.Errorf("permissions must be a JSON object")
			}
			for _, pk := range sortedKeys(perms) {
				if !permissionLists[pk] {
					return nil, nil, fmt.Errorf("permissions.%s is not installed: only %s are", pk, installedKeys)
				}
				var rules []string
				if err := json.Unmarshal(perms[pk], &rules); err != nil || rules == nil {
					return nil, nil, fmt.Errorf("permissions.%s must be an array of strings", pk)
				}
				for _, rule := range rules {
					if rule == "" {
						return nil, nil, fmt.Errorf("permissions.%s has an empty rule", pk)
					}
					if pk == "allow" && !oneServerMCPRule(rule) {
						return nil, nil, fmt.Errorf("permissions.allow: %q is not installed: a layer may allow only one MCP server's tools, as mcp__<server>__* or mcp__<server>__<tool> (a * in the tool name is allowed, a ( is not)", rule)
					}
					entries = append(entries, adapter.Entry{Path: file, Key: "permissions." + pk, Name: rule, List: true, Origin: origin})
				}
			}
		case "hooks":
			var events map[string][]json.RawMessage
			if err := json.Unmarshal(top[k], &events); err != nil || events == nil {
				return nil, nil, fmt.Errorf("hooks must be an object of event names, each an array of matcher groups")
			}
			for _, ev := range sortedKeys(events) {
				if !eventName.MatchString(ev) {
					return nil, nil, fmt.Errorf("hooks: %q is not an event name (letters, digits and _, no dot)", ev)
				}
				open := false
				for i, group := range events[ev] {
					hooks, err := checkGroup(group)
					if err != nil {
						return nil, nil, fmt.Errorf("hooks.%s[%d]: %w", ev, i, err)
					}
					if failClosedEvents[ev] && hooks.failsOpen {
						open = true
					}
					entries = append(entries, adapter.Entry{Path: file, Key: "hooks." + ev, Value: group, List: true, Origin: origin})
				}
				if open {
					notes = append(notes, fmt.Sprintf("hook %s in %s: a command or http hook without \"onFailure\": \"block\" lets the tool call go ahead when it fails or times out; set it (Claude Code 2.1.295 or later) for a hook that guards something", ev, origin))
				}
			}
		default:
			return nil, nil, fmt.Errorf("%s is not installed: only %s are", k, installedKeys)
		}
	}
	return entries, notes, nil
}

type groupInfo struct{ failsOpen bool }

// checkGroup checks one matcher group: an object with a non-empty "hooks" array of objects.
func checkGroup(group json.RawMessage) (groupInfo, error) {
	var g struct {
		Hooks []map[string]json.RawMessage `json:"hooks"`
	}
	if t := bytes.TrimSpace(group); len(t) == 0 || t[0] != '{' {
		return groupInfo{}, fmt.Errorf("a matcher group must be a JSON object")
	}
	if err := json.Unmarshal(group, &g); err != nil || len(g.Hooks) == 0 {
		return groupInfo{}, fmt.Errorf(`a matcher group needs a non-empty "hooks" array of hook objects`)
	}
	var info groupInfo
	for _, h := range g.Hooks {
		if h == nil {
			return groupInfo{}, fmt.Errorf("a hook must be a JSON object")
		}
		var typ string
		if err := json.Unmarshal(h["type"], &typ); err != nil || typ == "" {
			return groupInfo{}, fmt.Errorf(`a hook needs a "type"`)
		}
		if typ != "command" && typ != "http" {
			continue // prompt and agent hooks have no onFailure to check
		}
		var onFailure string
		_ = json.Unmarshal(h["onFailure"], &onFailure)
		if _, set := h["onFailure"]; !set || onFailure == "" {
			info.failsOpen = true
		}
	}
	return info, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
