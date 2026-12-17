package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/exit"
)

// swapForLink returns a check that, on its first call, replaces the folder dir with a link to
// outside: a link that appears after livery's Lstat checks, as another process could make it.
func swapForLink(t *testing.T, dir, outside string) func() error {
	t.Helper()
	swapped := false
	return func() error {
		if swapped {
			return nil
		}
		swapped = true
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, dir); err != nil {
			t.Fatal(err)
		}
		return nil
	}
}

// wantLinkFinding fails unless err is the exit 1 "changed while livery was running" Finding
// naming link: a link that appeared during the run, not an environment error.
func wantLinkFinding(t *testing.T, err error, link string) {
	t.Helper()
	var e *exit.Error
	if !errors.As(err, &e) || e.Code != exit.Finding {
		t.Fatalf("want a Finding, got %v", err)
	}
	if !strings.Contains(err.Error(), "changed while livery was running: "+link+";") {
		t.Fatalf("message %q does not name %s", err.Error(), link)
	}
}

func TestWriteDoesNotFollowLinkMadeDuringRun(t *testing.T) {
	for _, scope := range []string{"machine", "project"} {
		t.Run(scope, func(t *testing.T) {
			base := t.TempDir()
			home := filepath.Join(base, "home")
			harness := filepath.Join(home, ".h")
			outside := filepath.Join(base, "outside")
			if err := os.MkdirAll(filepath.Join(harness, "skills", "x"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(outside, 0o755); err != nil {
				t.Fatal(err)
			}
			r := Result{Home: home, Roots: []string{harness}}
			if scope == "project" {
				r = Result{Home: filepath.Join(base, "elsewhere"), Project: home, Roots: []string{harness}}
			}
			path := filepath.Join(harness, "skills", "x", "SKILL.md")
			check := swapForLink(t, filepath.Join(harness, "skills"), outside)
			before := snapshot(t, outside)

			err := writeAtomic(path, []byte("x"), 0o644, r, check)
			wantLinkFinding(t, err, filepath.Join(harness, "skills"))
			if got := snapshot(t, outside); got != before {
				t.Fatalf("wrote outside the root:\n%s\nwant\n%s", got, before)
			}
		})
	}
}

func TestReadAndRemoveDoNotFollowLinkOutOfRoot(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "p")
	outside := filepath.Join(base, "outside")
	put(t, filepath.Join(outside, "f.json"), "{}")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(project, ".h")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, ".h", "f.json")
	r := Result{Home: filepath.Join(base, "home"), Project: project, Roots: []string{filepath.Join(project, ".h")}}

	if _, err := readIn(path, r.linkRoots(), r.bound()); err == nil {
		t.Fatal("read through a link out of the project succeeded")
	}
	wantLinkFinding(t, removeFile(path, r, nil), filepath.Join(project, ".h"))
	if _, err := os.Stat(filepath.Join(outside, "f.json")); err != nil {
		t.Fatalf("the file outside the project is gone: %v", err)
	}
}
