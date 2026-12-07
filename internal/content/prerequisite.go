package content

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

// Prerequisite is content a layer needs that livery does not install: a folder the developer
// gets from Upstream (a separately cloned repository, say), expected at Path. livery never
// writes it; doctor checks that Path exists and, when Commit is set, that the git checkout
// holding Path is at Commit.
type Prerequisite struct {
	// Path is "~/<path>" (below the home directory, in both scopes) or a relative path (below
	// the project root, checked in project scope only). Slash-separated and clean.
	Path     string `json:"path"`
	Upstream string `json:"upstream"`
	// Commit is the full commit ID the checkout is expected at; empty checks presence only.
	Commit string `json:"commit,omitempty"`
}

// PrerequisiteKind is the kind of a Prerequisite item.
const PrerequisiteKind Kind = "prerequisite"

// PrerequisitesDir is the folder of a layer that holds prerequisites/<name>.json.
const PrerequisitesDir = "prerequisites"

var commitRe = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// InHome reports whether the prerequisite's path is below the home directory ("~/..."); the
// rest of the path is returned slash-separated.
func (p Prerequisite) InHome() (rest string, ok bool) {
	return strings.CutPrefix(p.Path, "~/")
}

func loadPrerequisites(fsys fs.FS, layer string) ([]Item, error) {
	entries, err := readDir(fsys, layer, PrerequisitesDir)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range entries {
		origin := path.Join(PrerequisitesDir, e.Name())
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if e.IsDir() || !ok {
			return nil, exit.Usagef("%s: %s: a prerequisite is a file prerequisites/<name>.json; rename or remove it", layer, origin)
		}
		if err := checkName(layer, origin, name); err != nil {
			return nil, err
		}
		data, err := fs.ReadFile(fsys, origin)
		if err != nil {
			return nil, exit.Usagef("%s: %s: cannot read: %v", layer, origin, err)
		}
		p, err := ParsePrerequisite(data)
		if err != nil {
			return nil, exit.Usagef("%s: %s: %v", layer, origin, err)
		}
		items = append(items, Item{Kind: PrerequisiteKind, Name: name, Layer: layer, Origin: origin, Prerequisite: p})
	}
	return items, nil
}

// ParsePrerequisite reads a prerequisite file: a JSON object with path and upstream, and an
// optional commit, and no other key.
func ParsePrerequisite(data []byte) (Prerequisite, error) {
	var p Prerequisite
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, exit.Usagef("must be a JSON object with path, upstream and an optional commit: %v; fix the file", err)
	}
	if dec.More() {
		return p, exit.Usagef("holds more than one JSON value; keep one object")
	}
	rel, home := p.InHome()
	if !home {
		rel = p.Path
	}
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, `\`) || path.Clean(rel) != rel || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "~") {
		return p, exit.Usagef("path %q must be ~/<path> (below the home directory) or a relative path below the project root, clean and without ..; fix it", p.Path)
	}
	if strings.TrimSpace(p.Upstream) == "" || strings.ContainsAny(p.Upstream, "\n\r") {
		return p, exit.Usagef("upstream must say where the content comes from (a git address); set it")
	}
	if p.Commit != "" && !commitRe.MatchString(p.Commit) {
		return p, exit.Usagef("commit %q must be a full commit ID (40 or 64 lowercase hex characters); fix it or remove it", p.Commit)
	}
	return p, nil
}
