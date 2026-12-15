package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/lock"
)

// A shared JSON file that existed before livery (the harness wrote {"mcpServers": {}}) is not
// livery's creation: when its last owned entry is unset, it is written back with the emptied
// key and stays, with its folder (#95).
func TestSharedFileOfTheUserKeptWhenEmptied(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings", "mcp.json")
	put(t, path, `{"mcpServers": {}}`)
	e := adapter.Entry{Path: path, Key: "mcpServers", Name: "docs", Value: json.RawMessage(`{"command":"d"}`)}

	res := run(t, entryPlan(home, e), lock.Lock{}, home)
	if len(res.Lock.Created) != 0 {
		t.Fatalf("created %v, want none: the file was there before", res.Lock.Created)
	}
	res = run(t, entryPlan(home), res.Lock, home)
	if got := report(res, home); got != "unset   ~/.h/settings/mcp.json mcpServers.docs\n" {
		t.Errorf("report %q", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("file removed: %v", err)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc["mcpServers"] == nil || len(doc["mcpServers"]) != 0 {
		t.Errorf("file %q, want an empty mcpServers object", data)
	}
}

// A shared JSON file that livery created is recorded in the lock and removed, with the folders it
// leaves empty, once its last owned entry is unset.
func TestSharedFileLiveryCreatedRemovedWhenEmptied(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "settings", "mcp.json")
	e := adapter.Entry{Path: path, Key: "mcpServers", Name: "docs", Value: json.RawMessage(`{"command":"d"}`)}

	res := run(t, entryPlan(home, e), lock.Lock{}, home)
	if !slices.Equal(res.Lock.Created, []string{"~/.h/settings/mcp.json"}) {
		t.Fatalf("created %v", res.Lock.Created)
	}
	// An update that keeps the entry keeps the record.
	res = run(t, entryPlan(home, e), res.Lock, home)
	if !slices.Equal(res.Lock.Created, []string{"~/.h/settings/mcp.json"}) {
		t.Fatalf("second run: created %v", res.Lock.Created)
	}
	res = run(t, entryPlan(home), res.Lock, home)
	if len(res.Lock.Created) != 0 {
		t.Errorf("created %v after the last entry was unset", res.Lock.Created)
	}
	gone(t, filepath.Dir(path))
}

// A run that stops before it creates a shared file does not record the file as created.
func TestExecutePartialDoesNotRecordUncreatedFile(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".h")
	first := adapter.File{Path: filepath.Join(root, "a.md"), Data: []byte("a\n")}
	shared := filepath.Join(root, "b.json")
	e := adapter.Entry{Path: shared, Key: "servers", Name: "x", Value: json.RawMessage(`{"cmd":"x"}`)}
	res, err := compute(t, []adapter.Plan{{Root: root, Files: []adapter.File{first}, Entries: []adapter.Entry{e}}}, lock.Lock{}, home)
	if err != nil {
		t.Fatal(err)
	}
	hookOnce(t, first.Path, func() { put(t, first.Path, "mine\n") })
	got, err := Execute(res)
	wantChanged(t, err, first.Path)
	if len(got.Created) != 0 {
		t.Errorf("created %v, want none: b.json was not written", got.Created)
	}
}

// The old lock owns an entry in a file of the user that is gone now. A run that stops before it
// writes the file again keeps the old entry, but does not record the file as created.
func TestExecutePartialOwnedEntryInGoneFile(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".h")
	shared := filepath.Join(root, "b.json")
	put(t, shared, `{"servers": {}}`)
	e := adapter.Entry{Path: shared, Key: "servers", Name: "x", Value: json.RawMessage(`{"cmd":"x"}`)}
	before := run(t, []adapter.Plan{{Root: root, Entries: []adapter.Entry{e}}}, lock.Lock{}, home)
	if len(before.Lock.Created) != 0 {
		t.Fatalf("created %v", before.Lock.Created)
	}
	if err := os.Remove(shared); err != nil {
		t.Fatal(err)
	}

	first := adapter.File{Path: filepath.Join(root, "a.md"), Data: []byte("a\n")}
	res, err := compute(t, []adapter.Plan{{Root: root, Files: []adapter.File{first}, Entries: []adapter.Entry{e}}}, before.Lock, home)
	if err != nil {
		t.Fatal(err)
	}
	hookOnce(t, first.Path, func() { put(t, first.Path, "mine\n") })
	got, err := Execute(res)
	wantChanged(t, err, first.Path)
	if len(got.Merged) != 1 || len(got.Created) != 0 {
		t.Errorf("merged %v, created %v; want the old entry and no created file", got.Merged, got.Created)
	}
}

// A shared file that another program writes after Compute and before livery's write is not
// livery's creation: Execute decides by what it finds when it writes.
func TestSharedFileWrittenDuringRunIsNotCreated(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".h", "mcp.json")
	e := adapter.Entry{Path: path, Key: "mcpServers", Name: "docs", Value: json.RawMessage(`{"command":"d"}`)}
	res, err := compute(t, entryPlan(home, e), lock.Lock{}, home)
	if err != nil {
		t.Fatal(err)
	}
	hookOnce(t, path, func() { put(t, path, `{"mcpServers": {}}`) })
	got, err := Execute(res)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Created) != 0 {
		t.Errorf("created %v, want none: the harness wrote the file", got.Created)
	}
}

// A JSONC file is never removed, so creating one is not recorded (and does not raise the lock
// schema).
func TestJSONCFileIsNotRecordedAsCreated(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".h")
	path := filepath.Join(root, "app.jsonc")
	e := adapter.Entry{Path: path, Key: "servers", Name: "x", Value: json.RawMessage(`{"cmd":"x"}`)}
	res := run(t, []adapter.Plan{{Root: root, Entries: []adapter.Entry{e}, JSONCPaths: []string{path}}}, lock.Lock{}, home)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("not written: %v", err)
	}
	if len(res.Lock.Created) != 0 {
		t.Errorf("created %v", res.Lock.Created)
	}
}
