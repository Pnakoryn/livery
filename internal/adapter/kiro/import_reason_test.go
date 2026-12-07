package kiro

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/content"
)

// reasonFor imports one steering file x.md with the given frontmatter and returns why it was not
// portable, failing when it was not imported as a Kiro-only file.
func reasonFor(t *testing.T, frontmatter string) string {
	t.Helper()
	env, root := importEnv(t)
	put(t, filepath.Join(root, "steering", "x.md"), "---\n"+frontmatter+"---\n\nbody\n", 0o644)
	found, skipped := doImport(t, env)
	if find(found, content.Native, "steering/x.md") == nil {
		t.Fatalf("the file should be imported as a Kiro-only file: %+v", found)
	}
	for _, s := range skipped {
		if strings.HasSuffix(s.Path, "x.md") {
			return s.Reason
		}
	}
	t.Fatal("no reason was given")
	return ""
}

// An inclusion mode with no portable form is the reason, whatever other keys the file has; Kiro
// requires name and description for inclusion: auto, so those are never blamed.
func TestImportSteeringReasonNamesInclusion(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, frontmatter string }{
		{"inclusion only", "inclusion: auto\n"},
		{"with description", "inclusion: auto\ndescription: a relevance-loaded rule\n"},
		{"with name and description", "inclusion: auto\nname: probe\ndescription: a rule\n"},
		{"keys before inclusion", "name: probe\ndescription: a rule\ninclusion: manual\n"},
		{"unknown key with list items", "tags:\n  - a\ninclusion: auto\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			reason := reasonFor(t, c.frontmatter)
			if !strings.Contains(reason, "inclusion: ") || !strings.Contains(reason, "has no portable form") {
				t.Errorf("reason = %q, want it to name the inclusion mode", reason)
			}
			if strings.Contains(reason, "frontmatter key") || strings.Contains(reason, "list item") {
				t.Errorf("reason = %q, must not blame another key", reason)
			}
		})
	}
}

// The note for a mode with no portable form says what the mode does and names both portable
// options, in Kiro's own terms.
func TestImportSteeringNoteNamesThePortableOptions(t *testing.T) {
	t.Parallel()
	for fm, mode := range map[string]string{
		"inclusion: auto\nname: x\ndescription: d\n": "inclusion: auto (loaded when relevant) has no portable form",
		"inclusion: manual\n":                        "inclusion: manual (loaded when referenced) has no portable form",
		"inclusion: someday\n":                       "inclusion: someday has no portable form",
	} {
		env, root := importEnv(t)
		put(t, filepath.Join(root, "steering", "x.md"), "---\n"+fm+"---\n\nbody\n", 0o644)
		var note string
		_, skipped := doImport(t, env)
		for _, s := range skipped {
			if strings.HasSuffix(s.Path, "x.md") {
				note = s.Reason
			}
		}
		want := "imported as a Kiro-only file: " + mode +
			"; to share it with every harness, make it always-on (inclusion: always) or give it file patterns (inclusion: fileMatch with fileMatchPattern)"
		if note != want {
			t.Errorf("%q:\nnote = %q\nwant   %q", fm, note, want)
		}
	}
}

// A file whose only problem is an unknown key still names that key.
func TestImportSteeringReasonStillNamesAnUnknownKey(t *testing.T) {
	t.Parallel()
	for _, fm := range []string{"inclusion: always\ntitle: x\n", "title: x\n", "inclusion: fileMatch\nfileMatchPattern: \"*.go\"\ntitle: x\n"} {
		if reason := reasonFor(t, fm); !strings.Contains(reason, "the frontmatter key title") {
			t.Errorf("%q: reason = %q, want it to name the unknown key", fm, reason)
		}
	}
}
