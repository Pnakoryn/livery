//go:build e2e

package e2e

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tagV2(t *testing.T, j *journey) {
	commit(t, j.src, "v0.2.0", func() {
		writeFile(t, filepath.Join(j.src, "base/instructions/commits.md"), "Version two of the commit rules.\n")
	})
}

// TestTryRelease: the header shows old -> new, the go-back line is printed after an applied change
// and the printed command works.
func TestTryRelease(t *testing.T) {
	j := newJourney(t)
	first := git(t, j.src, "rev-parse", "v0.1.0^{commit}")
	out, _ := j.expect(0, "setup", "--source", j.src)
	if strings.Contains(out, "->") || strings.Contains(out, "to go back") {
		t.Errorf("first install shows an arrow or go-back line:\n%s", out)
	}
	tagV2(t, j)

	out, _ = j.expect(0, "update", "--plan")
	j.has(out, "v0.1.0 -> v0.2.0")
	if strings.Contains(out, "to go back") {
		t.Errorf("--plan prints the go-back line:\n%s", out)
	}

	out, _ = j.expect(0, "update")
	j.has(out, "v0.1.0 -> v0.2.0", "to go back: livery setup --channel v0.1.0 --expect-commit "+first)
	out, _ = j.expect(0, "update")
	if strings.Contains(out, "->") && strings.Contains(strings.SplitN(out, "\n", 2)[0], "->") || strings.Contains(out, "to go back") {
		t.Errorf("second update shows an arrow or go-back line:\n%s", out)
	}

	out, _ = j.expect(0, "setup", "--channel", "v0.1.0", "--expect-commit", first)
	j.has(out, "v0.2.0 -> v0.1.0", "fixed on v0.1.0: livery update will not install newer releases", "--channel stable")
	if strings.Contains(out, "to go back") {
		t.Errorf("a tag channel prints the go-back line:\n%s", out)
	}
	if strings.Contains(readFile(t, j.path(".kiro/steering/commits.md")), "Version two") {
		t.Errorf("going back did not install v0.1.0 content")
	}
}

func TestTryReleaseProject(t *testing.T) {
	j := newJourney(t)
	first := git(t, j.src, "rev-parse", "v0.1.0^{commit}")
	proj := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	j.cwd = proj
	j.expect(0, "setup", "--project", "--source", j.src, "--harness", "kiro")
	tagV2(t, j)
	out, _ := j.expect(0, "update", "--project")
	j.has(out, "livery setup --project --channel v0.1.0 --expect-commit "+first)
}

func TestBoundRollbackRejectsMovedTag(t *testing.T) {
	j := newJourney(t)
	first := git(t, j.src, "rev-parse", "v0.1.0^{commit}")
	j.expect(0, "setup", "--source", j.src)
	tagV2(t, j)
	out, _ := j.expect(0, "update")
	j.has(out, "to go back: livery setup --channel v0.1.0 --expect-commit "+first)
	second := git(t, j.src, "rev-parse", "v0.2.0^{commit}")
	git(t, j.src, "tag", "-f", "v0.1.0", second)

	before := walk(t, j.home, ".cache/livery")
	_, errs := j.expect(1, "setup", "--channel", "v0.1.0", "--expect-commit", first)
	j.has(errs, "v0.1.0", first, second, "livery setup")
	sameWalk(t, "rejected rollback", before, walk(t, j.home, ".cache/livery"))
}

func TestFirstInstallWithExpectedCommit(t *testing.T) {
	j := newJourney(t)
	first := git(t, j.src, "rev-parse", "v0.1.0^{commit}")
	tagV2(t, j)
	second := git(t, j.src, "rev-parse", "v0.2.0^{commit}")
	before := walk(t, j.home, ".cache/livery")
	_, errs := j.expect(1, "setup", "--source", j.src, "--channel", "v0.1.0", "--expect-commit", second)
	j.has(errs, "v0.1.0", first, second, "livery setup")
	sameWalk(t, "rejected first install", before, walk(t, j.home, ".cache/livery"))

	// Compare with the tagged commit, including when the ref points to an annotated tag.
	git(t, j.src, "tag", "-fa", "v0.1.0", first, "-m", "annotated release")
	j.expect(0, "setup", "--source", j.src, "--channel", "v0.1.0", "--expect-commit", first)
	before = walk(t, j.home, ".cache/livery")
	git(t, j.src, "tag", "-f", "v0.1.0", second)
	_, errs = j.expect(1, "update")
	j.has(errs, "v0.1.0", first, second, "livery update")
	sameWalk(t, "rejected pinned update", before, walk(t, j.home, ".cache/livery"))

	// Even supplying the moved commit does not override the installed release's lock.
	j.expect(1, "setup", "--channel", "v0.1.0", "--expect-commit", second)
	sameWalk(t, "rejected pin replacement", before, walk(t, j.home, ".cache/livery"))

	j.expect(0, "uninstall")
	j.expect(1, "update")
	before = walk(t, j.home, ".cache/livery")
	_, errs = j.expect(1, "setup", "--source", j.src+"/")
	j.has(errs, "v0.1.0", first, second)
	sameWalk(t, "saved pin with equivalent source path", before, walk(t, j.home, ".cache/livery"))
	j.expect(0, "setup", "--channel", "stable")
}

func TestCheckRefThenCommitBoundSetup(t *testing.T) {
	for _, tt := range []struct {
		format string
		length int
	}{
		{"sha1", 40},
		{"sha256", 64},
	} {
		t.Run(tt.format, func(t *testing.T) {
			j := newJourney(t)
			src := j.src
			if tt.format == "sha256" {
				src = newSourceWithFormat(t, tt.format)
			}
			const tag = "v0.1.0"
			first := git(t, src, "rev-parse", tag+"^{commit}")
			if len(first) != tt.length {
				t.Fatalf("want a %d-character commit ID, got %q", tt.length, first)
			}
			git(t, src, "tag", "-fa", tag, first, "-m", "annotated release")

			out, _ := j.expect(0, "check", "--ref", tag, src)
			j.has(out, first+" (livery ")
			j.expect(0, "setup", "--source", src, "--channel", tag, "--expect-commit", first, "--harness", "claude")
			j.has(readFile(t, j.path(".config/livery/lock.json")), first)
			if !exists(j.path(".claude/skills/review/SKILL.md")) {
				t.Fatal("validated skill was not installed")
			}
		})
	}
}

func TestMovedTagWithEquivalentSourcePath(t *testing.T) {
	j := newJourney(t)
	first := git(t, j.src, "rev-parse", "v0.1.0^{commit}")
	j.expect(0, "setup", "--source", j.src, "--channel", "v0.1.0")

	// Older versions stored the absolute path verbatim in the lock.
	lockPath := j.path(".config/livery/lock.json")
	lock := readFile(t, lockPath)
	writeFile(t, lockPath, strings.Replace(lock, j.src, j.src+"/", 1))

	tagV2(t, j)
	second := git(t, j.src, "rev-parse", "v0.2.0^{commit}")
	git(t, j.src, "tag", "-f", "v0.1.0", second)
	before := walk(t, j.home, ".cache/livery")
	_, errs := j.expect(1, "setup", "--source", j.src+"/.")
	j.has(errs, "tag v0.1.0 moved", first, second)
	sameWalk(t, "moved tag with equivalent source path", before, walk(t, j.home, ".cache/livery"))
}

func TestUnknownTagLists(t *testing.T) {
	j := newJourney(t)
	tagV2(t, j)
	_, stderr := j.expect(2, "setup", "--source", j.src, "--channel", "v9.9.9")
	j.has(stderr, "the releases, newest first: v0.2.0, v0.1.0")

	bare := filepath.Join(t.TempDir(), "bare")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	copyTree(t, "testdata/source", bare)
	git(t, bare, "init", "-q", "-b", "main")
	git(t, bare, "add", "-A")
	git(t, bare, "commit", "-q", "-m", "x")
	_, stderr = j.expect(2, "setup", "--source", bare, "--channel", "v9.9.9")
	j.has(stderr, "it has no release yet")
	_, stderr = j.expect(1, "setup", "--source", bare, "--channel", "stable")
	j.has(stderr, "has no release yet")
}

func TestDoctorPinnedInfo(t *testing.T) {
	j := newJourney(t)
	j.expect(0, "setup", "--source", j.src, "--channel", "v0.1.0")
	tagV2(t, j)
	out, _ := j.expect(0, "doctor")
	j.has(out, "info     release: v0.2.0 is the newest release")
	j.expect(0, "setup", "--channel", "stable")
	out, _ = j.expect(0, "doctor")
	if strings.Contains(out, "is the newest release") {
		t.Errorf("stable prints the info line:\n%s", out)
	}
}

func TestPinnedExportIgnoresRefsAndAttributes(t *testing.T) {
	j := newJourney(t)
	const skill = "base/skills/review/SKILL.md"
	const content = "# Review\n\nRelease decorations: $Format:%D$\n"
	const installed = ".kiro/skills/review/SKILL.md"
	commit(t, j.src, "v1.0.0", func() {
		writeFile(t, filepath.Join(j.src, skill), content)
		writeFile(t, filepath.Join(j.src, ".gitattributes"), skill+" export-subst\n")
	})
	pin := git(t, j.src, "rev-parse", "v1.0.0^{commit}")
	setup := []string{"setup", "--source", j.src, "--channel", "v1.0.0", "--expect-commit", pin}
	checkSkill := func() {
		t.Helper()
		if got := readFile(t, j.path(installed)); got != content {
			t.Fatalf("installed skill = %q, want %q", got, content)
		}
	}

	j.expect(0, setup...)
	checkSkill()
	before := walk(t, j.path(".kiro"))

	commit(t, j.src, "v2.0.0", func() {
		writeFile(t, filepath.Join(j.src, skill), "# Review v2\n")
	})
	git(t, j.src, "tag", "another-tag", pin)
	j.expect(0, "update", "--strict")
	checkSkill()

	caches, err := filepath.Glob(j.path(".cache/livery/src/*.git"))
	if err != nil || len(caches) != 1 {
		t.Fatalf("source caches = %v, error = %v", caches, err)
	}
	writeFile(t, filepath.Join(caches[0], "info", "attributes"), skill+" export-ignore\n")
	writeFile(t, j.path(".config/git/attributes"), "base/instructions/commits.md export-ignore\n")
	j.expect(0, "update", "--strict")
	checkSkill()
	j.expect(0, setup...)
	checkSkill()
	if after := walk(t, j.path(".kiro")); !maps.Equal(before, after) {
		t.Fatalf("warm install changed:\nbefore: %v\nafter: %v", before, after)
	}

	// A fresh home has the same ambient attributes but no source cache.
	clean := newJourney(t)
	writeFile(t, clean.path(".config/git/attributes"), "base/instructions/commits.md export-ignore\n")
	clean.expect(0, setup...)
	if after := walk(t, clean.path(".kiro")); !maps.Equal(before, after) {
		t.Fatalf("warm and clean installs differ:\nwarm: %v\nclean: %v", before, after)
	}
	if got := readFile(t, clean.path(installed)); got != content {
		t.Fatalf("clean install skill = %q, want %q", got, content)
	}
}
