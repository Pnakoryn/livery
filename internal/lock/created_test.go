package lock

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/exit"
)

// A lock with Created records is written as schema 5 (an older livery asks for an upgrade instead
// of calling it not a lock), sorted and without duplicates, and reads back the same; a lock
// without them keeps the lower schema it needs.
func TestWriteCreatedSchema(t *testing.T) {
	m := []Merged{
		{Path: "~/a.json", Key: "k", Entries: map[string]string{"x": "sha256:1"}},
		{Path: "~/b.json", Key: "k", Entries: map[string]string{"y": "sha256:2"}},
	}
	in := Lock{Livery: "0.1.0", Source: "s", Commit: "c", Merged: m, Created: []string{"~/b.json", "~/a.json", "~/b.json"}}
	path := filepath.Join(t.TempDir(), "lock.json")
	if err := in.Write(path); err != nil {
		t.Fatal(err)
	}
	out, _, err := ReadIn(path, Scope{Home: "/h"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Schema != Schema || !slices.Equal(out.Created, []string{"~/a.json", "~/b.json"}) {
		t.Errorf("schema %d, created %v", out.Schema, out.Created)
	}
	if !slices.Equal(in.Created, []string{"~/b.json", "~/a.json", "~/b.json"}) {
		t.Error("Write changed the caller's Created slice")
	}

	in.Created = nil
	if err := in.Write(path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "created") || !strings.Contains(string(data), `"schema": 2`) {
		t.Errorf("lock without created records:\n%s", data)
	}
}

// A project lock that records a created file it owns no entry in is not a livery lock.
func TestReadInRefusesCreatedWithoutEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock.json")
	data := `{"schema":5,"livery":"0.1.0","source":"s","channel":"stable","commit":"c","teams":[],"harnesses":[],"files":{},` +
		`"merged":[{"path":".kiro/settings/mcp.json","key":"mcpServers","entries":{"x":"sha256:1"}}],"created":["other.json"]}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	_, found, err := ReadIn(path, Scope{Home: "/h", Project: "/p"})
	var e *exit.Error
	if found || !errors.As(err, &e) || e.Code != exit.Finding || !strings.Contains(e.Message, `"other.json"`) {
		t.Fatalf("found %v, err %v", found, err)
	}
}
