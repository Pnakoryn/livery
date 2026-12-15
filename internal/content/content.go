package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

// Kind is the kind of an Item.
type Kind string

// The kinds of item.
const (
	Skill           Kind = "skill"
	InstructionKind Kind = "instruction"
	MCP             Kind = "mcp"
	Native          Kind = "native"
)

// File is one file of an item. Path is relative to the item and slash-separated.
type File struct {
	Path string
	Data []byte
	Exec bool
}

// Item is one unit of content read from a layer.
type Item struct {
	Kind Kind
	// Name is the skill, instruction or server name; for Native the path below the harness
	// directory, e.g. "hooks/lint.json".
	Name string
	// Harness is the top-level directory name (Native only).
	Harness string
	// Layer is as given to LoadLayer: "base", "team:web", "personal".
	Layer string
	// Origin is the path inside the layer's fs, for messages.
	Origin string
	// Files: Skill: every file of the directory, sorted by Path; Native: one file.
	Files []File
	// Instruction is set for InstructionKind only.
	Instruction Instruction
	// Server is the MCP server's JSON object, compacted (MCP only).
	Server json.RawMessage
	// Prerequisite is set for PrerequisiteKind only.
	Prerequisite Prerequisite
}

// Manifest is livery.json at the root of the shared repository.
type Manifest struct {
	Schema             int
	MinLivery          string
	SupportedScopes    []string
	SupportedHarnesses []string
	TeamCombinations   [][]string
	LayerScopes        LayerScopes
}

// MCPNameRule is the rule for the name of an MCP server, as shown in messages.
const MCPNameRule = "^[A-Za-z0-9][A-Za-z0-9._-]*$"

var mcpNameRe = regexp.MustCompile(MCPNameRule)

// ValidMCPName says whether name is a valid MCP server name.
func ValidMCPName(name string) bool { return mcpNameRe.MatchString(name) }

// ReadError is the Cause of an exit.Environment error from LoadLayer: the layer could not be
// read from disk (a permission, an I/O error), which is not a fault of its content. Path is the
// folder or file inside the layer in slash form, "." for the layer folder itself, so a caller
// that knows where the layer lives can show the real path; Reason is the error without the
// path ("permission denied").
type ReadError struct {
	Layer  string
	Path   string
	Reason string
	Err    error
}

func (e *ReadError) Error() string { return e.Layer + ": " + e.Path + ": cannot read: " + e.Reason }

// Unwrap returns the error of the file system.
func (e *ReadError) Unwrap() error { return e.Err }

// readFailed returns the exit.Environment error for err, an I/O error of the file system while
// reading p of the layer. A path the error itself names is used instead of p, because a walk
// reports the file it failed on.
func readFailed(layer, p string, err error) error {
	reason := err.Error()
	var pe *fs.PathError
	if errors.As(err, &pe) {
		reason = pe.Err.Error()
		if pe.Path != "" {
			p = pe.Path
		}
	}
	re := &ReadError{Layer: layer, Path: p, Reason: reason, Err: err}
	return &exit.Error{Code: exit.Environment, Message: re.Error(), Cause: re}
}

// LoadLayer reads the root of fsys (one layer directory) into items, sorted by kind, harness
// and name. A file system error is an exit.Environment error with a *ReadError as its cause;
// every other error is an exit.Usage error naming the layer and the path.
func LoadLayer(fsys fs.FS, layer string) ([]Item, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, readFailed(layer, ".", err)
	}
	var items []Item
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		switch {
		case e.Type()&fs.ModeSymlink != 0 || (!e.IsDir() && !e.Type().IsRegular()):
			return nil, exit.Usagef("%s: %s: not a regular file or directory (symlinks are not followed); remove it", layer, name)
		case !e.IsDir():
			if name == "README.md" {
				continue
			}
			return nil, exit.Usagef("%s: %s: unexpected file at the top level; only README.md is allowed, remove or move it into skills/, instructions/, mcp/, prerequisites/ or a harness directory", layer, name)
		}
		var got []Item
		var err error
		switch name {
		case "skills":
			got, err = loadSkills(fsys, layer)
		case "instructions":
			got, err = loadInstructions(fsys, layer)
		case "mcp":
			got, err = loadMCP(fsys, layer)
		case PrerequisitesDir:
			got, err = loadPrerequisites(fsys, layer)
		default:
			got, err = loadNative(fsys, layer, name)
		}
		if err != nil {
			return nil, err
		}
		items = append(items, got...)
	}
	SortItems(items)
	return items, nil
}

func checkName(layer, origin, name string) error {
	if !ValidName(name) {
		return exit.Usagef("%s: %s: name %q must match %s; rename it", layer, origin, name, NameRule)
	}
	return nil
}

func readDir(fsys fs.FS, layer, dir string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, readFailed(layer, dir, err)
	}
	return entries, nil
}

func loadSkills(fsys fs.FS, layer string) ([]Item, error) {
	entries, err := readDir(fsys, layer, "skills")
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		origin := path.Join("skills", e.Name())
		if !e.IsDir() {
			return nil, exit.Usagef("%s: %s: a file directly in skills/; skills are directories skills/<name>/SKILL.md", layer, origin)
		}
		if err := checkName(layer, origin, e.Name()); err != nil {
			return nil, err
		}
		files, err := readTree(fsys, layer, origin)
		if err != nil {
			return nil, err
		}
		hasSkill := false
		for _, f := range files {
			if f.Path == "SKILL.md" {
				hasSkill = true
			}
		}
		if !hasSkill {
			return nil, exit.Usagef("%s: %s: SKILL.md is missing; add %s/SKILL.md", layer, origin, origin)
		}
		items = append(items, Item{Kind: Skill, Name: e.Name(), Layer: layer, Origin: origin, Files: files})
	}
	return items, nil
}

// readTree returns every regular file below dir, paths relative to dir, sorted by path.
func readTree(fsys fs.FS, layer, dir string) ([]File, error) {
	var files []File
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return exit.Usagef("%s: %s: not a regular file (symlinks are not followed); remove it", layer, p)
		}
		info, err := d.Info()
		if err != nil {
			return readFailed(layer, p, err)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return readFailed(layer, p, err)
		}
		files = append(files, File{Path: strings.TrimPrefix(p, dir+"/"), Data: data, Exec: info.Mode()&0o100 != 0})
		return nil
	})
	if err != nil {
		var ee *exit.Error
		if errors.As(err, &ee) {
			return nil, err
		}
		return nil, readFailed(layer, dir, err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func loadInstructions(fsys fs.FS, layer string) ([]Item, error) {
	entries, err := readDir(fsys, layer, "instructions")
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		origin := path.Join("instructions", e.Name())
		name, ok := strings.CutSuffix(e.Name(), ".md")
		if e.IsDir() || !e.Type().IsRegular() || !ok {
			return nil, exit.Usagef("%s: %s: instructions must be regular files named <name>.md; rename or remove it", layer, origin)
		}
		if err := checkName(layer, origin, name); err != nil {
			return nil, err
		}
		data, err := fs.ReadFile(fsys, origin)
		if err != nil {
			return nil, readFailed(layer, origin, err)
		}
		ins, err := ParseInstruction(layer+": "+origin, data)
		if err != nil {
			return nil, err
		}
		items = append(items, Item{Kind: InstructionKind, Name: name, Layer: layer, Origin: origin, Instruction: ins})
	}
	return items, nil
}

func loadMCP(fsys fs.FS, layer string) ([]Item, error) {
	entries, err := readDir(fsys, layer, "mcp")
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		origin := path.Join("mcp", e.Name())
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if e.IsDir() || !e.Type().IsRegular() || !ok {
			return nil, exit.Usagef("%s: %s: MCP servers must be regular files named <name>.json; rename or remove it", layer, origin)
		}
		if !ValidMCPName(name) {
			return nil, exit.Usagef("%s: %s: name %q must match %s; rename it", layer, origin, name, MCPNameRule)
		}
		data, err := fs.ReadFile(fsys, origin)
		if err != nil {
			return nil, readFailed(layer, origin, err)
		}
		if err := validateServer(layer, origin, data); err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, data); err != nil {
			return nil, exit.Usagef("%s: %s: not valid JSON: %v", layer, origin, err)
		}
		items = append(items, Item{Kind: MCP, Name: name, Layer: layer, Origin: origin, Server: json.RawMessage(buf.Bytes())})
	}
	return items, nil
}

// refusedMCPKeys are harness keys a shared MCP server may not set, with the reason. Each is a
// decision, documented in docs/maintainers.md beside the allowed keys.
var refusedMCPKeys = map[string]string{
	"type":          "livery derives the transport from command (stdio) or url (http)",
	"disabled":      "whether a server is on is each developer's choice in their harness, and livery keeps that key as theirs; ship the server when it is ready",
	"enabled":       "whether a server is on is each developer's choice in their harness, and livery keeps that key as theirs; ship the server when it is ready",
	"defer_loading": "none of the harnesses livery installs for reads it",
}

func validateServer(layer, origin string, data []byte) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return exit.Usagef("%s: %s: must be a JSON object (one MCP server per file); fix the file", layer, origin)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if IsMCPKey(k) {
			continue
		}
		if why, ok := refusedMCPKeys[k]; ok {
			return exit.Usagef("%s: %s: key %q is not supported: %s; remove it (allowed keys are %s)", layer, origin, k, why, strings.Join(MCPKeys(), ", "))
		}
		return exit.Usagef("%s: %s: unknown key %q; allowed keys are %s", layer, origin, k, strings.Join(MCPKeys(), ", "))
	}
	_, hasCmd := obj["command"]
	_, hasURL := obj["url"]
	if hasCmd == hasURL {
		return exit.Usagef("%s: %s: exactly one of command and url is required; set one and remove the other", layer, origin)
	}
	key := "command"
	if hasURL {
		key = "url"
	}
	var s string
	if err := json.Unmarshal(obj[key], &s); err != nil || s == "" {
		return exit.Usagef("%s: %s: %s must be a non-empty string", layer, origin, key)
	}
	if raw, ok := obj["args"]; ok {
		var a []string
		if err := json.Unmarshal(raw, &a); err != nil || a == nil {
			return exit.Usagef("%s: %s: args must be an array of strings", layer, origin)
		}
	}
	for _, k := range []string{"env", "headers"} {
		if raw, ok := obj[k]; ok {
			var m map[string]string
			if err := json.Unmarshal(raw, &m); err != nil || m == nil {
				return exit.Usagef("%s: %s: %s must be an object of strings", layer, origin, k)
			}
		}
	}
	return nil
}

func loadNative(fsys fs.FS, layer, dir string) ([]Item, error) {
	files, err := readTree(fsys, layer, dir)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(files))
	for _, f := range files {
		items = append(items, Item{
			Kind:    Native,
			Name:    f.Path,
			Harness: dir,
			Layer:   layer,
			Origin:  path.Join(dir, f.Path),
			Files:   []File{f},
		})
	}
	return items, nil
}

// ReadManifest reads livery.json at the root of the repository's fs.
func ReadManifest(fsys fs.FS) (Manifest, error) {
	data, err := fs.ReadFile(fsys, "livery.json")
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{}, exit.Usagef("this is not a shared repository: livery.json is missing; add {\"schema\": 1} at the repository root")
	}
	if err != nil {
		return Manifest{}, exit.Usagef("livery.json: cannot read: %v; fix the file, then run livery check DIR", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return Manifest{}, exit.Usagef("livery.json: expected a JSON object; fix the file, then run livery check DIR")
	}
	raw := make(map[string]json.RawMessage)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return Manifest{}, exit.Usagef("livery.json: %v; fix the JSON object, then run livery check DIR", err)
		}
		key, ok := token.(string)
		if !ok {
			return Manifest{}, exit.Usagef("livery.json: expected an object key; fix the file, then run livery check DIR")
		}
		if _, exists := raw[key]; exists {
			return Manifest{}, exit.Usagef("livery.json: duplicate key %q; keep one declaration, then run livery check DIR", key)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return Manifest{}, exit.Usagef("livery.json: %v; fix the JSON object, then run livery check DIR", err)
		}
		raw[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return Manifest{}, exit.Usagef("livery.json: %v; fix the JSON object, then run livery check DIR", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Manifest{}, exit.Usagef("livery.json: unexpected data after the JSON object; fix the file, then run livery check DIR")
	}
	var m Manifest
	for key, value := range raw {
		var target any
		switch key {
		case "schema":
			continue
		case "min_livery":
			target = &m.MinLivery
		case "supported_scopes":
			target = &m.SupportedScopes
		case "supported_harnesses":
			target = &m.SupportedHarnesses
		case "team_combinations":
			target = &m.TeamCombinations
		case "layer_scopes":
			ls, err := parseLayerScopes(value)
			if err != nil {
				return Manifest{}, err
			}
			m.LayerScopes = ls
			continue
		default:
			return Manifest{}, exit.Usagef("livery.json: unknown key %q; fix the file, then run livery check DIR", key)
		}
		if bytes.Equal(value, []byte("null")) || json.Unmarshal(value, target) != nil {
			return Manifest{}, exit.Usagef("livery.json: invalid %s; fix the file, then run livery check DIR", key)
		}
	}
	if err := json.Unmarshal(raw["schema"], &m.Schema); err != nil || m.Schema < 1 {
		return Manifest{}, exit.Usagef("livery.json: schema is missing or not an integer >= 1; fix the file, then run livery check DIR")
	}
	if m.Schema > 1 {
		return Manifest{}, exit.Environmentf("livery.json: schema %d: this repository needs a newer livery; upgrade livery and run again", m.Schema)
	}
	if _, present := raw["min_livery"]; present && m.MinLivery == "" {
		return Manifest{}, exit.Usagef("livery.json: min_livery is empty; fix the file, then run livery check DIR")
	}
	if err := validateTeamCombinations(m.TeamCombinations); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func validateTeamCombinations(combinations [][]string) error {
	seen := map[string]bool{}
	for i, names := range combinations {
		if len(names) < 2 {
			return exit.Usagef("livery.json: team_combinations entry %d needs at least two teams; fix it and run livery check", i+1)
		}
		sorted := slices.Clone(names)
		slices.Sort(sorted)
		for j, name := range sorted {
			if !ValidName(name) {
				return exit.Usagef("livery.json: team_combinations entry %d has invalid team name %q; fix it and run livery check", i+1, name)
			}
			if j > 0 && name == sorted[j-1] {
				return exit.Usagef("livery.json: team_combinations entry %d repeats %q; remove the duplicate and run livery check", i+1, name)
			}
		}
		key := strings.Join(sorted, ",")
		if seen[key] {
			return exit.Usagef("livery.json: team_combinations entry %d repeats the combination %s; remove the duplicate and run livery check", i+1, key)
		}
		seen[key] = true
	}
	return nil
}
