package paths

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// entries lists the names in dir.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		names = append(names, de.Name())
	}
	return names
}

func TestWriteAtomicInNestedName(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, pattern := range []string{".f-*.tmp", ".f-tmp"} { // with and without "*"
		if err := WriteAtomicIn(root, filepath.Join("a", "b", "f"), []byte(pattern), 0o640, pattern, nil); err != nil {
			t.Fatalf("%s: %v", pattern, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "a", "b", "f"))
		if err != nil || string(got) != pattern {
			t.Fatalf("%s: got %q, %v", pattern, got, err)
		}
		fi, err := os.Stat(filepath.Join(dir, "a", "b", "f"))
		if err != nil || fi.Mode().Perm() != 0o640 {
			t.Fatalf("%s: mode %v, %v", pattern, fi.Mode(), err)
		}
		if names := entries(t, filepath.Join(dir, "a", "b")); len(names) != 1 {
			t.Fatalf("%s: temporary file left: %v", pattern, names)
		}
	}
}

func TestWriteAtomicCheckErrorLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	err := WriteAtomic(path, []byte("new"), 0o600, ".f-*", func() error { return stop })
	var ce *CheckError
	if !errors.As(err, &ce) || !errors.Is(err, stop) {
		t.Fatalf("err = %v, want a *CheckError wrapping stop", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "old" {
		t.Fatalf("file replaced: %q", got)
	}
	if names := entries(t, dir); len(names) != 1 {
		t.Fatalf("temporary file left: %v", names)
	}
}
