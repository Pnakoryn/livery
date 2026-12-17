package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/apply"
	"github.com/Pnakoryn/livery/internal/content"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/secrets"
)

// CheckLine is one result line of Check. Status is "ok", "info" or "finding".
type CheckLine struct {
	Status, Check, Detail, Fix string
	Path                       string // Bundle-relative path when a scan result identifies one.
}

// Check validates the materialized files of a shared repository in dir: manifest, layers, rendering
// for supported adapters and a scan for secrets. A failing check does not stop the later ones, except
// a missing livery.json (the folder is no shared repository): that is the only line returned.
// It reads only; it uses no config, lock, cache or git.
func Check(env adapter.Env, dir, version string) []CheckLine {
	var out []CheckLine
	add := func(status, check, detail, fix string) {
		out = append(out, CheckLine{Status: status, Check: check, Detail: detail, Fix: fix})
	}
	fsys := os.DirFS(dir)

	// 1. manifest
	if _, err := fs.Stat(fsys, "livery.json"); errors.Is(err, fs.ErrNotExist) {
		return []CheckLine{{
			Status: "finding", Check: "manifest", Detail: dir + " is not a shared repository: livery.json is missing",
			Fix: "pass the folder of a shared repository; to check what is installed on this machine run livery doctor; to start a shared repository run livery import --help",
		}}
	}
	manifest, err := content.ReadManifest(fsys)
	if err == nil {
		err = validateCompatibility(manifest)
	}
	var supportedHarnesses []string
	if err == nil {
		supportedHarnesses = manifest.SupportedHarnesses
		err = checkMinimum(manifest, version, "livery check with the same arguments")
	}
	if err != nil {
		add("finding", "manifest", exit.OneLine(err, "; "), "")
	} else {
		add("ok", "manifest", "livery.json", "")
	}

	// 2. layers
	load := func(rel, layer string) ([]content.Item, bool) {
		items, err := loadDir(filepath.Join(dir, filepath.FromSlash(rel)), layer, "livery check")
		if err != nil {
			add("finding", "layer "+layer, exit.OneLine(err, "; "), "")
			return nil, false
		}
		add("ok", "layer "+layer, fmt.Sprintf("%d items", len(items)), "")
		return items, true
	}
	base, baseOK := load("base", "base")
	type team struct {
		name  string
		items []content.Item
	}
	var teams []team
	byName := map[string][]content.Item{}
	teamDirs := map[string]bool{} // every team folder, loaded or not

	if entries, err := os.ReadDir(filepath.Join(dir, "teams")); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			add("finding", "layer teams", exit.OneLine(err, "; "), "fix the permissions of teams/ or remove it")
		}
	} else {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			teamDirs[e.Name()] = true
			if !content.ValidName(e.Name()) {
				add("finding", "layer team:"+e.Name(), "teams/"+e.Name()+" is not a valid team name", "rename it to lowercase letters, digits and dashes, starting with a letter or digit")
				continue
			}
			if items, ok := load(path.Join("teams", e.Name()), "team:"+e.Name()); ok {
				teams = append(teams, team{e.Name(), items})
			}
		}
	}

	layerItems := slices.Clone(base)
	for _, t := range teams {
		layerItems = append(layerItems, t.items...)
	}
	literals := mcpLiterals(layerItems)
	// With layer_scopes, each scope looks only at the layers that install there; without it, one
	// pass looks at everything ("" is in every layer's scope).
	ls := manifest.LayerScopes
	scopes := []string{""}
	if ls.Declared() {
		scopes = nil
		for _, s := range []string{machineScope, projectScope} {
			// Only known scopes: a supported_scopes with a typo is already a manifest finding.
			if manifest.SupportedScopes == nil || slices.Contains(manifest.SupportedScopes, s) {
				scopes = append(scopes, s)
			}
		}
	}
	inScope := func(team, scope string) bool { return scope == "" || ls.InScope(team, scope) }
	// A server is shared when base or the team's layer ships it in a scope where both install.
	var oneHarness []CheckLine
	for _, scope := range scopes {
		var scopeBase []content.Item
		if inScope("", scope) {
			scopeBase = base
		}
		var teamItems [][]content.Item
		for _, t := range teams {
			if inScope(t.name, scope) {
				teamItems = append(teamItems, t.items)
			}
		}
		for _, l := range oneHarnessServers(scopeBase, teamItems, supportedHarnesses) {
			if !slices.Contains(oneHarness, l) {
				oneHarness = append(oneHarness, l)
			}
		}
	}

	// 3. render
	names := Names()
	unknown := map[string]bool{}
	scan := func(items []content.Item) []content.Item {
		var keep []content.Item
		for _, it := range items {
			if it.Kind == content.Native && !slices.Contains(names, it.Harness) {
				unknown[it.Harness] = true
				continue
			}
			keep = append(keep, it)
		}
		return keep
	}
	if baseOK {
		base = scan(base)
	}
	// Teams overlap only when they install in a scope together.
	var overlaps []string
	for _, scope := range scopes {
		var teamLayers [][]content.Item
		for _, t := range teams {
			if inScope(t.name, scope) {
				teamLayers = append(teamLayers, t.items)
			}
		}
		for _, owners := range content.TeamOverlaps(teamLayers) {
			if !slices.Contains(overlaps, owners) {
				overlaps = append(overlaps, owners)
				add("info", "team overlap", owners+": these teams define the same item", "")
			}
		}
	}
	for i := range teams {
		t := &teams[i]
		t.items = scan(t.items)
		byName[t.name] = t.items
	}

	type scenario struct {
		context string
		items   []content.Item
	}
	var scenarios []scenario
	merge := func(context string, base []content.Item, layers [][]content.Item) bool {
		items, _, err := content.Combine(base, layers, nil, false)
		if err != nil {
			add("finding", "combine", context+": "+exit.OneLine(err, "; "), "fix the bundle and run livery check")
			return false
		}
		scenarios = append(scenarios, scenario{context, items})
		return true
	}
	type combination struct {
		names  []string
		layers [][]content.Item
	}
	var combos []combination
	for _, names := range manifest.TeamCombinations {
		var layers [][]content.Item
		for _, name := range names {
			items, ok := byName[name]
			if !ok {
				add("finding", "manifest", fmt.Sprintf("livery.json: team_combinations entry [%s] references unavailable team %q", strings.Join(names, ", "), name),
					"fix teams/"+name+" or edit livery.json, then run livery check")
				continue
			}
			layers = append(layers, items)
		}
		if len(layers) == len(names) {
			combos = append(combos, combination{names, layers})
		}
	}
	for _, name := range ls.ScopeNames() {
		if !teamDirs[name] {
			add("finding", "manifest", fmt.Sprintf("livery.json: layer_scopes lists team %q, which is not in teams/", name),
				"fix teams/"+name+" or edit livery.json, then run livery check")
		}
	}
	combinations := 0
	together := make([]bool, len(combos))
	for _, scope := range scopes {
		in := func(team string) bool { return inScope(team, scope) }
		prefix := ""
		if scope != "" {
			prefix = "in " + scope + " scope, "
		}
		var scopeBase []content.Item
		if in("") {
			scopeBase = base
			if baseOK {
				scenarios = append(scenarios, scenario{context: strings.TrimSuffix(prefix, ", "), items: base})
			}
		}
		for _, t := range teams {
			if in(t.name) {
				merge(prefix+"with team "+t.name, scopeBase, [][]content.Item{t.items})
			}
		}
		for i, c := range combos {
			if !slices.ContainsFunc(c.names, func(n string) bool { return !in(n) }) {
				together[i] = true
				if baseOK && merge(prefix+"with team combination "+strings.Join(c.names, ", "), scopeBase, c.layers) {
					combinations++
				}
			}
		}
	}
	for i, c := range combos {
		if !together[i] {
			add("finding", "manifest", fmt.Sprintf("livery.json: team_combinations entry [%s] is never installed together: layer_scopes puts its teams in different scopes", strings.Join(c.names, ", ")),
				"remove the entry or change layer_scopes, then run livery check")
		}
	}
	for _, a := range Adapters() {
		if supportedHarnesses != nil && !slices.Contains(supportedHarnesses, a.Name()) {
			continue
		}
		check := "render " + a.Name()
		var notes []string
		renderErrors := map[string]bool{}
		for _, s := range scenarios {
			ns, err := renderCheck(a, s.items, env)
			if err != nil {
				detail := exit.OneLine(err, "; ")
				if !renderErrors[detail] {
					renderErrors[detail] = true
					if s.context != "" {
						detail = s.context + ": " + detail
					}
					add("finding", check, detail, "fix the bundle and run livery check")
				}
			}
			for _, n := range ns {
				n = strings.TrimPrefix(n, a.Name()+": ")
				if !slices.Contains(notes, n) {
					notes = append(notes, n)
				}
			}
		}
		if len(renderErrors) == 0 && baseOK {
			detail := fmt.Sprintf("base and %d teams render", len(teams))
			if combinations > 0 {
				detail += fmt.Sprintf(" (declared combinations rendered: %d)", combinations)
			}
			add("ok", check, detail, "")
		}
		for _, n := range notes {
			add("info", check, n, "")
		}
	}
	var un []string
	for h := range unknown {
		un = append(un, h)
	}
	sort.Strings(un)
	for _, h := range un {
		add("finding", "render "+h, "no adapter for harness "+h, "the registered harnesses: "+strings.Join(names, ", ")+"; remove or move the folder")
	}

	out = append(out, oneHarness...)

	// 4. secrets
	return append(out, checkSecrets(dir, literals)...)
}

// oneHarnessServers returns an info line for each MCP server a native file declares inline
// (adapter.ServerEmbedder) that only the file's harness gets: neither its layer nor base ships a
// shared mcp/<name>.json of that name, while the bundle supports another harness (supported, or
// every registered harness when it is nil). A server tied to one agent can be on purpose, so it
// is info, not a finding.
func oneHarnessServers(base []content.Item, teams [][]content.Item, supported []string) []CheckLine {
	if supported == nil {
		supported = Names()
	}
	shared := func(items []content.Item) map[string]bool {
		m := map[string]bool{}
		for _, it := range items {
			if it.Kind == content.MCP {
				m[it.Name] = true
			}
		}
		return m
	}
	inBase := shared(base)
	var out []CheckLine
	for _, items := range append([][]content.Item{base}, teams...) {
		inLayer := shared(items)
		for _, it := range items {
			if it.Kind != content.Native {
				continue
			}
			var others []string
			for _, h := range supported {
				if h != it.Harness {
					others = append(others, h)
				}
			}
			if len(others) == 0 {
				continue
			}
			for _, a := range Adapters() {
				e, ok := a.(adapter.ServerEmbedder)
				if !ok || a.Name() != it.Harness {
					continue
				}
				dir := "base"
				if team, ok := strings.CutPrefix(it.Layer, "team:"); ok {
					dir = path.Join("teams", team)
				}
				for _, name := range slices.Sorted(maps.Keys(e.InlineServers(it))) {
					if inLayer[name] || inBase[name] {
						continue
					}
					out = append(out, CheckLine{Status: "info", Check: "mcp servers",
						Detail: fmt.Sprintf("%s: server %s is declared only in this %s file, so it does not reach %s",
							path.Join(dir, it.Origin), name, it.Harness, strings.Join(others, ", ")),
						Fix: fmt.Sprintf("to give every harness the server, add it as %s/mcp/%s.json", dir, name)})
				}
			}
		}
	}
	return out
}

// mcpLiterals returns a finding for every credential an MCP server of the items writes out
// instead of reading it from a variable: a shared MCP file, or a native file an adapter reads
// inline servers from. The finding's path is relative to the repository root.
func mcpLiterals(items []content.Item) []literal {
	var out []literal
	for _, it := range items {
		dir := "base"
		if team, ok := strings.CutPrefix(it.Layer, "team:"); ok {
			dir = path.Join("teams", team)
		}
		file := path.Join(dir, it.Origin)
		switch it.Kind {
		case content.MCP:
			for _, l := range content.LiteralCredentials(it.Server) {
				out = append(out, newLiteral(file, l.Key, l.Value))
			}
		case content.Native:
			for _, a := range Adapters() {
				e, ok := a.(adapter.ServerEmbedder)
				if !ok || a.Name() != it.Harness {
					continue
				}
				servers := e.InlineServers(it)
				for _, name := range slices.Sorted(maps.Keys(servers)) {
					for _, l := range content.LiteralCredentials(servers[name]) {
						out = append(out, newLiteral(file, "mcpServers."+name+"."+l.Key, l.Value))
					}
				}
			}
		}
	}
	return out
}

// literal is the finding for a credential written out in an MCP server, with the fingerprints
// the secret scan would give its value (the whole value and each word of it, for "Bearer <token>"),
// so that checkSecrets can drop it when the scan already reports that secret in the file.
type literal struct {
	secrets.Finding
	values []string
}

func newLiteral(file, key, value string) literal {
	fps := []string{secrets.Fingerprint(value)}
	for _, w := range strings.Fields(value) {
		fps = append(fps, secrets.Fingerprint(w))
	}
	return literal{secrets.LiteralFinding(file, key), fps}
}

// renderCheck validates rendered destinations and entries without reading installed files.
func renderCheck(a adapter.Adapter, items []content.Item, env adapter.Env) ([]string, error) {
	plan, err := a.Render(items, env)
	if err != nil {
		return nil, err
	}
	plans := []adapter.Plan{plan}
	if err := apply.CheckDestinations(plans, env.Project); err != nil {
		return nil, err
	}
	if err := apply.CheckEntryCollisions(plans); err != nil {
		return nil, err
	}
	return plan.Notes, nil
}

// checkSecrets scans every file below dir and reports the scan's findings and literals (from
// mcpLiterals), both filtered by secrets-allow.
func checkSecrets(dir string, literals []literal) []CheckLine {
	// scanned holds, per file, the fingerprints of the secrets the scan found in its content,
	// allowed or not: a literal finding for one of them would report it a second time.
	scanned := map[string]map[string]bool{}
	var out []CheckLine
	add := func(status, check, path, detail, fix string) {
		out = append(out, CheckLine{Status: status, Check: check, Detail: detail, Fix: fix, Path: path})
	}
	allow := secrets.Allow{}
	if data, err := os.ReadFile(filepath.Join(dir, "secrets-allow")); err == nil {
		allow, err = secrets.ParseAllow("secrets-allow", data)
		if err != nil {
			allow = secrets.Allow{}
			add("finding", "secrets", "secrets-allow", exit.OneLine(err, "; "), "")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		add("finding", "secrets", "secrets-allow", "secrets-allow: "+exit.OneLine(err, "; "), "fix the file's permissions")
	}
	files, found := 0, 0
	// WalkDir does not follow a linked root; the other checks do, so scan the real folder.
	root := dir
	if r, rerr := filepath.EvalSymlinks(dir); rerr == nil {
		root = r
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if err != nil {
			found++
			add("finding", "secrets", rel, rel+": cannot read: "+exit.OneLine(err, "; "), "fix the permissions")
			return nil
		}
		if d.IsDir() {
			if rel == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		used := rel == "livery.json" || rel == "base" || rel == "teams" || strings.HasPrefix(rel, "base/") || strings.HasPrefix(rel, "teams/")
		if d.Type()&fs.ModeSymlink != 0 {
			if !used {
				return nil // install ignores it; a link is never read
			}
			found++
			add("finding", "links", rel, fmt.Sprintf("%q in the shared repository is a link; links are not allowed, replace it with a regular file", rel), "")
			return nil
		}
		if !d.Type().IsRegular() {
			if !used {
				return nil
			}
			found++
			add("finding", "links", rel, fmt.Sprintf("%q in the shared repository has an unsupported file type; remove it", rel), "")
			return nil
		}
		if rel == "secrets-allow" {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			found++
			add("finding", "secrets", rel, rel+": cannot read: "+exit.OneLine(err, "; "), "fix the permissions")
			return nil
		}
		files++
		for _, f := range secrets.Scan(rel, data) {
			if f.Line > 0 {
				if scanned[rel] == nil {
					scanned[rel] = map[string]bool{}
				}
				scanned[rel][f.Fingerprint] = true
			}
			if allow.Allows(f) {
				continue
			}
			found++
			if f.Rule == secrets.UnscannedBinary {
				add("finding", "secrets", rel, f.Path+": binary file, not scanned",
					fmt.Sprintf("if it belongs in the shared repository, add the line \"%s %s\" to secrets-allow; otherwise remove it", f.Path, f.Fingerprint))
				continue
			}
			add("finding", "secrets", rel, fmt.Sprintf("%s:%d: possible secret (%s, fingerprint %s)", f.Path, f.Line, f.Rule, f.Fingerprint),
				fmt.Sprintf("remove it or use ${NAME}; if it is not a secret, add the line \"%s %s\" to secrets-allow", f.Path, f.Fingerprint))
		}
		return nil
	})
	if err != nil {
		add("finding", "secrets", "", exit.OneLine(err, "; "), "")
	}
	for _, l := range literals {
		if slices.ContainsFunc(l.values, func(fp string) bool { return scanned[l.Path][fp] }) {
			continue // the scan reports this secret already, with its own fingerprint
		}
		f := l.Finding
		if allow.Allows(f) {
			continue
		}
		found++
		add("finding", "secrets", f.Path, fmt.Sprintf("%s: %s is written out; a credential there must be a ${NAME} reference (fingerprint %s)", f.Path, f.Key, f.Fingerprint),
			fmt.Sprintf("write ${NAME} (in a header, \"Bearer ${NAME}\") and have each developer set NAME; if it is not a secret, add the line \"%s %s\" to secrets-allow", f.Path, f.Fingerprint))
	}
	if found == 0 && err == nil && len(out) == 0 {
		add("ok", "secrets", "", fmt.Sprintf("%d files scanned", files), "")
	}
	for _, u := range allow.Unused() {
		add("info", "secrets", "", "secrets-allow: "+u+" is not needed any more", "")
	}
	return out
}
