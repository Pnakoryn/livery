package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/lock"
)

const guardGroup = `{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh","timeout":5,"onFailure":"block"}]}`

func guardEntry(path string) adapter.Entry {
	return adapter.Entry{Path: path, Key: "hooks.PreToolUse", Value: json.RawMessage(guardGroup), List: true, Origin: "base: claude/settings/guard.json"}
}

func canonical(t *testing.T, v string) string {
	t.Helper()
	c, err := lock.Canonical(json.RawMessage(v))
	if err != nil {
		t.Fatal(err)
	}
	return string(c)
}

// An object element is added next to the user's own, named by its canonical JSON, and removed
// again without touching the user's.
func TestObjectElementLifecycle(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings.json")
	mine := `{"matcher":"Write","hooks":[{"type":"command","command":"mine.sh"}]}`
	put(t, path, `{"model":"opus","hooks":{"PreToolUse":[`+mine+`]}}`)

	res := run(t, entryPlan(home, guardEntry(path)), lock.Lock{}, home)
	if got := report(res, home); !strings.HasPrefix(got, "set     ~/.h/settings.json hooks.PreToolUse[{") {
		t.Errorf("report %q", got)
	}
	data, _ := os.ReadFile(path)
	var got struct {
		Model string `json:"model"`
		Hooks struct {
			PreToolUse []json.RawMessage `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &got); err != nil || got.Model != "opus" || len(got.Hooks.PreToolUse) != 2 {
		t.Fatalf("file %s (%v)", data, err)
	}
	if canonical(t, string(got.Hooks.PreToolUse[0])) != canonical(t, mine) || canonical(t, string(got.Hooks.PreToolUse[1])) != canonical(t, guardGroup) {
		t.Errorf("elements %s", data)
	}
	m := lockWith(t, res.Lock, "hooks.PreToolUse")
	if !m.List || len(m.Entries) != 1 {
		t.Fatalf("lock %+v", m)
	}
	if _, ok := m.Entries[canonical(t, guardGroup)]; !ok {
		t.Errorf("lock entries %v", m.Entries)
	}

	res2 := run(t, entryPlan(home, guardEntry(path)), res.Lock, home)
	if res2.Changes() {
		t.Errorf("second run: %s", report(res2, home))
	}

	res3 := run(t, entryPlan(home), res2.Lock, home)
	if got := report(res3, home); !strings.HasPrefix(got, "unset   ~/.h/settings.json hooks.PreToolUse[{") {
		t.Errorf("uninstall report %q", got)
	}
	data, _ = os.ReadFile(path)
	if c := compactJSON(t, data); c != `{"hooks":{"PreToolUse":[`+canonical(t, mine)+`]},"model":"opus"}` {
		t.Errorf("after uninstall %s", c)
	}
}

// Key order and layout of the user's copy do not matter: an element that equals the wanted one
// is adopted, not added a second time.
func TestObjectElementOfTheUserIsAdopted(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings.json")
	const content = `{"hooks": {"PreToolUse": [
  {"hooks": [{"onFailure": "block", "timeout": 5, "command": "guard.sh", "type": "command"}], "matcher": "Bash"}
]}}`
	put(t, path, content)
	res := run(t, entryPlan(home, guardEntry(path)), lock.Lock{}, home)
	if got := report(res, home); !strings.HasPrefix(got, "adopt   ~/.h/settings.json hooks.PreToolUse[") {
		t.Errorf("report %q", got)
	}
	if data, _ := os.ReadFile(path); string(data) != content {
		t.Errorf("file changed: %s", data)
	}
}

// A hook group livery created in a settings.json that did not exist is removed with the file on
// uninstall; nothing is left behind.
func TestObjectElementNewFileRemovedOnUninstall(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".h"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".h", "settings.json")
	res := run(t, entryPlan(home, guardEntry(path),
		adapter.Entry{Path: path, Key: "permissions.deny", Name: "Read(./.env)", List: true}), lock.Lock{}, home)
	data, _ := os.ReadFile(path)
	if c := compactJSON(t, data); c != `{"hooks":{"PreToolUse":[`+canonical(t, guardGroup)+`]},"permissions":{"deny":["Read(./.env)"]}}` {
		t.Errorf("file %s", c)
	}
	run(t, entryPlan(home), res.Lock, home)
	gone(t, path)
}

// An edited hook has a new identity. Keep its ownership record and report a partial install.
func TestObjectElementEditedByUserIsKept(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings.json")
	res := run(t, entryPlan(home, guardEntry(path)), lock.Lock{}, home)
	put(t, path, `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh","timeout":99}]}]}}`)
	res = run(t, entryPlan(home, guardEntry(path)), res.Lock, home)
	data, _ := os.ReadFile(path)
	if n := strings.Count(string(data), "guard.sh"); n != 1 || !res.Lock.Partial {
		t.Errorf("want only the edited group and a partial lock, got %+v and %s", res.Lock, data)
	}
}

func TestObjectElementInvalidValueIsUsage(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings.json")
	e := guardEntry(path)
	e.Value = json.RawMessage(`{"matcher":`)
	if _, err := compute(t, entryPlan(home, e), lock.Lock{}, home); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("err %v", err)
	}
}

func TestObjectElementListedTwiceIsUsage(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings.json")
	a, b := guardEntry(path), guardEntry(path)
	b.Value = json.RawMessage(`{ "hooks": [{"timeout":5, "type":"command","command":"guard.sh","onFailure":"block"}], "matcher":"Bash" }`)
	if _, err := compute(t, entryPlan(home, a, b), lock.Lock{}, home); err == nil || !strings.Contains(err.Error(), "wanted twice") {
		t.Errorf("err %v", err)
	}
}

// A list holding something that is neither a string nor an object is still the user's.
func TestListWithANumberIsFinding(t *testing.T) {
	d := mustParse(t, `{"l": [{"a":1}, 2]}`)
	_, err := d.Items("l")
	assertFinding(t, err)
}

func TestObjectElementDoesNotOwnIdenticalString(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings.json")
	lookalike := string(listValue(canonical(t, guardGroup)))
	original := `{"hooks":{"PreToolUse":[` + lookalike + `]}}`
	put(t, path, original)
	format := adapter.ListFormat{Path: path, Key: "hooks.", Kind: adapter.ListObject}
	plans := entryPlan(home, guardEntry(path))
	plans[0].ListFormats = []adapter.ListFormat{format}

	res := run(t, plans, lock.Lock{}, home)
	if got := report(res, home); !strings.HasPrefix(got, "set ") {
		t.Fatalf("install report %q", got)
	}
	if next := run(t, plans, res.Lock, home); next.Changes() {
		t.Fatalf("second install changed the list: %s", report(next, home))
	}
	uninstall := entryPlan(home)
	uninstall[0].ListFormats = []adapter.ListFormat{format}
	run(t, uninstall, res.Lock, home)
	data, err := os.ReadFile(path)
	if err != nil || compactJSON(t, data) != original {
		t.Fatalf("uninstall should leave the unowned string: %s (%v)", data, err)
	}

	// If only the lookalike remains, uninstall must leave it alone.
	run(t, uninstall, res.Lock, home)
	data, err = os.ReadFile(path)
	if err != nil || compactJSON(t, data) != original {
		t.Fatalf("uninstall with a missing owned object changed the string: %s (%v)", data, err)
	}
}
