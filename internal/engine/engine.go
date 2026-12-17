// Package engine runs the parts in order: resolve the source, load the layers, render for
// each harness and compute the change. It is the only core package that imports an adapter.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/adapter/claude"
	"github.com/Pnakoryn/livery/internal/adapter/kiro"
	"github.com/Pnakoryn/livery/internal/adapter/opencode"
	"github.com/Pnakoryn/livery/internal/apply"
	"github.com/Pnakoryn/livery/internal/config"
	"github.com/Pnakoryn/livery/internal/content"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/lock"
	"github.com/Pnakoryn/livery/internal/paths"
	"github.com/Pnakoryn/livery/internal/source"
)

// Adapters returns the registered adapters; the single place they are registered.
func Adapters() []adapter.Adapter {
	return []adapter.Adapter{kiro.New(), claude.New(), opencode.New()}
}

// Names returns the registered adapters' names, in order.
func Names() []string {
	var names []string
	for _, a := range Adapters() {
		names = append(names, a.Name())
	}
	return names
}

// Importers returns the registered adapters that can read their harness folder back, in
// registration order.
func Importers() []adapter.Adapter {
	var res []adapter.Adapter
	for _, a := range Adapters() {
		if _, ok := a.(adapter.Importer); ok {
			res = append(res, a)
		}
	}
	return res
}

// Prepared is everything a command needs to report or apply.
type Prepared struct {
	Config   config.Config
	Resolved source.Resolved
	// Teams are the team names found under teams/ in the source, sorted.
	Teams     []string
	Overrides []content.Override
	// Items are the combined items of every layer, as rendered.
	Items  []content.Item
	Result apply.Result
	// Notes are the adapters' notes of every plan, in adapter order.
	Notes []string
	// ScopeNote says that base installs only in the other scope, when that leaves this install
	// without it (otherScopeNote); "" otherwise.
	ScopeNote string
	// Unset lists, per MCP server in item order, the ${NAME} references whose variable is empty
	// in the environment. Servers without such names are not listed.
	Unset []UnsetVars
}

// UnsetVars are the variables an MCP server refers to that are not set.
type UnsetVars struct {
	Server string
	// In is set for a server declared inline in a native file (a Kiro agent): the file as the
	// shared repository names it below its layer, e.g. "kiro/agents/t1.json". Origin is then the
	// origin ("<layer>: <In>") of the file's write action.
	In, Origin string
	// Names are sorted.
	Names []string
}

// Label names the server in a line: "mcp docs", or "mcp db in kiro/agents/t1.json".
func (u UnsetVars) Label() string {
	if u.In != "" {
		return "mcp " + u.Server + " in " + u.In
	}
	return "mcp " + u.Server
}

// Problem says which variables are not set, e.g. "A, B are not set in this shell".
func (u UnsetVars) Problem() string {
	verb := "is"
	if len(u.Names) > 1 {
		verb = "are"
	}
	return strings.Join(u.Names, ", ") + " " + verb + " not set in this shell"
}

// Fix says what to do about it.
func (u UnsetVars) Fix() string {
	it := "it"
	if len(u.Names) > 1 {
		it = "them"
	}
	return "set " + it + " before you start your coding agent"
}

// Line is the note line (without a newline) that tells the user about u.
func (u UnsetVars) Line() string {
	return "note    " + u.Label() + ": " + u.Problem() + "; " + u.Fix()
}

var varRefRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// collectRefs adds the ${NAME} references in every string of v to into.
func collectRefs(v any, into map[string]bool) {
	switch x := v.(type) {
	case string:
		for _, m := range varRefRe.FindAllStringSubmatch(x, -1) {
			into[m[1]] = true
		}
	case []any:
		for _, e := range x {
			collectRefs(e, into)
		}
	case map[string]any:
		for _, e := range x {
			collectRefs(e, into)
		}
	}
}

// unsetVars finds the referenced variables that env does not set, in the shared MCP items and in
// the servers a native item of one of harnesses declares inline (adapter.ServerEmbedder).
func unsetVars(items []content.Item, env adapter.Env, harnesses []string) []UnsetVars {
	unset := func(server json.RawMessage) []string {
		var v any
		if json.Unmarshal(server, &v) != nil {
			return nil
		}
		refs := map[string]bool{}
		collectRefs(v, refs)
		var names []string
		for n := range refs {
			if env.Getenv == nil || env.Getenv(n) == "" {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		return names
	}
	var res []UnsetVars
	for _, it := range items {
		switch it.Kind {
		case content.MCP:
			if names := unset(it.Server); len(names) > 0 {
				res = append(res, UnsetVars{Server: it.Name, Names: names})
			}
		case content.Native:
			if !slices.Contains(harnesses, it.Harness) {
				continue
			}
			for _, a := range Adapters() {
				e, ok := a.(adapter.ServerEmbedder)
				if !ok || a.Name() != it.Harness {
					continue
				}
				servers := e.InlineServers(it)
				for _, name := range slices.Sorted(maps.Keys(servers)) {
					if names := unset(servers[name]); len(names) > 0 {
						res = append(res, UnsetVars{Server: name, In: it.Origin, Origin: it.Layer + ": " + it.Origin, Names: names})
					}
				}
			}
		}
	}
	return res
}

// ErrPersonal is wrapped by the errors of a broken file in the personal layer.
var ErrPersonal = errors.New("personal layer")

// personalError makes err (from loading the personal layer in dir) start with the full path of
// the file as the scope shows it, and end with the fix. Errors that are not about content
// (an unreadable folder or file is exit 3, built by loadDir) pass through.
func personalError(env adapter.Env, dir string, err error) error {
	var ee *exit.Error
	if !errors.As(err, &ee) || ee.Code != exit.Usage {
		return err
	}
	rest, ok := strings.CutPrefix(ee.Message, "personal: ")
	if !ok {
		return err
	}
	shown := lock.ScopeOf(env).Show(dir)
	return &exit.Error{Code: exit.Usage, Cause: ErrPersonal,
		Message: shown + "/" + rest + "; fix or remove the file, then run livery update"}
}

// loadDir loads the layer in dir; a missing directory is an empty layer. next is the command
// the unreadable-directory message tells the user to run.
func loadDir(dir, layer, next string) ([]content.Item, error) {
	return loadDirShown(dir, layer, next, func(p string) string { return p })
}

// loadDirShown is loadDir with a way to show a path in messages, such as "~/..." under home.
// A folder or file of the layer that cannot be read is exit 3 and names its real path, not the
// path inside the file system rooted at dir; content errors stay exit 2.
func loadDirShown(dir, layer, next string, show func(string) string) ([]content.Item, error) {
	st, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		reason := err.Error()
		var pe *fs.PathError
		if errors.As(err, &pe) {
			reason = pe.Err.Error() // the path is shown below, in the form the user knows
		}
		return nil, exit.Environmentf("%s: cannot read %s: %s; fix its permissions, then run %s", layer, show(dir), reason, next)
	}
	if !st.IsDir() {
		return nil, exit.Usagef("%s is not a directory; remove it or replace it with a directory", dir)
	}
	items, err := content.LoadLayer(os.DirFS(dir), layer)
	var re *content.ReadError
	if errors.As(err, &re) {
		return nil, exit.Environmentf("%s: cannot read %s: %s; fix its permissions, then run %s",
			layer, show(filepath.Join(dir, filepath.FromSlash(re.Path))), re.Reason, next)
	}
	return items, err
}

// Fetcher remembers what fetch returned for a source address and channel, so one livery run
// fetches each source once. Create one per command (the zero value works) and pass it to Teams
// and Prepare. A nil *Fetcher remembers nothing.
type Fetcher struct {
	// Retry is the command a fix hint tells the user to run again; empty means "livery update".
	Retry string

	done map[[2]string]source.Resolved
}

func (f *Fetcher) resolve(env adapter.Env, cfg config.Config, old lock.Lock) (source.Resolved, error) {
	if f == nil {
		f = &Fetcher{}
	}
	key := [2]string{cfg.Source, cfg.Channel}
	res, cached := f.done[key]
	if !cached {
		var err error
		res, err = source.Resolve(paths.CacheDir(env), cfg.Source, cfg.Channel, f.Retry)
		if err != nil {
			return res, err
		}
	}
	// Setup discovers teams before taking the run lock. Check the current lock again in
	// Prepare before using the same resolved commit to apply the change.
	if err := checkRelease(env, res, old, cfg.ExpectCommit, f.Retry); err != nil {
		return res, err
	}
	if f.done == nil {
		f.done = map[[2]string]source.Resolved{}
	}
	f.done[key] = res
	return res, nil
}

// checkRelease compares the resolved commit with the lock and any explicit pin before
// exporting and loading the release.
func checkRelease(env adapter.Env, res source.Resolved, old lock.Lock, expected, retry string) error {
	if res.Tag == "" {
		return nil
	}
	project := apply.ProjectArg(env.Project)
	if old.Tag == res.Tag && source.Canonical(old.Source) == res.Source && !strings.EqualFold(old.Commit, res.Commit) {
		if retry == "" {
			retry = "livery update" + project
		}
		return exit.Findingf("source %s: tag %s moved from %s to %s; ask the maintainer to restore the original tag, then rerun %s with the same flags", res.Source, res.Tag, old.Commit, res.Commit, retry)
	}
	if expected != "" && !strings.EqualFold(expected, res.Commit) {
		return exit.Findingf("source %s: tag %s points to %s, expected %s; verify the release with the maintainer, then run livery setup%s with the verified --source, --channel and --expect-commit", res.Source, res.Tag, res.Commit, expected, project)
	}
	return nil
}

// inspectSource reads the manifest and lists teams/ (sorted).
func inspectSource(dir string) (content.Manifest, []string, error) {
	manifest, err := content.ReadManifest(os.DirFS(dir))
	if err != nil {
		return manifest, nil, err
	}
	if err := validateCompatibility(manifest); err != nil {
		return manifest, nil, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "teams"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return manifest, nil, exit.Environmentf("cannot read %s: %v; if teams in the shared repository is a file, replace it with a directory or remove it and tag a new release, then run livery update", filepath.Join(dir, "teams"), err)
	}
	var teams []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			teams = append(teams, e.Name())
		}
	}
	sort.Strings(teams)
	return manifest, teams, nil
}

// Teams resolves the source and returns the team names under teams/, sorted.
func Teams(f *Fetcher, env adapter.Env, cfg config.Config, old lock.Lock) ([]string, error) {
	_, teams, err := sourceTeams(f, env, cfg, old)
	return teams, err
}

// SetupChoices checks bundle compatibility and returns the teams and supported harnesses.
// A nil harness list means the bundle supports every adapter.
//
// teams holds only the teams that install in env's scope (layer_scopes); outOfScope returns the
// message for a selection that names a team limited to the other scope, or "".
func SetupChoices(f *Fetcher, env adapter.Env, cfg config.Config, old lock.Lock, version string) (teams, supported []string, outOfScope func([]string) string, err error) {
	manifest, all, err := sourceTeams(f, env, cfg, old)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, t := range all {
		if manifest.LayerScopes.InScope(t, scopeOf(env)) {
			teams = append(teams, t)
		}
	}
	outOfScope = func(selected []string) string { return teamScopeError(manifest.LayerScopes, env, selected) }
	return teams, manifest.SupportedHarnesses, outOfScope, checkInstallCompatibility(f, manifest, env, cfg.Harnesses, version)
}

// scopeOf is the scope env installs in.
func scopeOf(env adapter.Env) string {
	if env.Project != "" {
		return projectScope
	}
	return machineScope
}

// teamScopeError names the first of teams that layer_scopes limits to the other scope and says
// where it installs; "" when every team installs in env's scope.
func teamScopeError(ls content.LayerScopes, env adapter.Env, teams []string) string {
	for _, t := range teams {
		if ls.InScope(t, scopeOf(env)) {
			continue
		}
		// --team replaces the saved list, so the hint asks for every team, not this one alone.
		if ls.Only(t) == projectScope {
			return fmt.Sprintf("team %q installs only in a project (layer_scopes in livery.json); leave it out here, and in the project run livery setup --project with a --team for every team it should have, %s included", t, t)
		}
		return fmt.Sprintf("team %q installs only on a machine (layer_scopes in livery.json); leave it out here, and run livery setup without --project, with a --team for every team the machine should have, %s included", t, t)
	}
	return ""
}

func sourceTeams(f *Fetcher, env adapter.Env, cfg config.Config, old lock.Lock) (content.Manifest, []string, error) {
	res, err := f.resolve(env, cfg, old)
	if err != nil {
		return content.Manifest{}, nil, err
	}
	dir, cleanup, err := source.Export(paths.CacheDir(env), res)
	if err != nil {
		return content.Manifest{}, nil, err
	}
	defer cleanup()
	return inspectSource(dir)
}

// Prepare resolves the source, builds the items and computes the change.
// It writes nothing outside the cache directory. The first error stops the run.
func Prepare(f *Fetcher, env adapter.Env, version string, cfg config.Config, adopt bool) (Prepared, error) {
	return prepare(f, env, version, cfg, adopt, "")
}

// PrepareStrict collects errors at independent destinations for strict preflight.
func PrepareStrict(f *Fetcher, env adapter.Env, version string, cfg config.Config, adopt bool, retry string) (Prepared, error) {
	return prepare(f, env, version, cfg, adopt, retry)
}

func prepare(f *Fetcher, env adapter.Env, version string, cfg config.Config, adopt bool, retry string) (Prepared, error) {
	p := Prepared{Config: cfg}
	if cfg.Source == "" {
		return p, exit.Usagef("no source in %s; run `livery setup`", paths.ConfigFile(env))
	}
	old, _, err := lock.ReadIn(paths.LockFile(env), lock.ScopeOf(env))
	if err != nil {
		return p, err
	}
	base, teams, err := prepareSource(f, env, &p, old, version)
	if err != nil {
		return p, err
	}
	plans, err := render(env, &p, base, teams, cfg.Harnesses)
	if err != nil {
		return p, err
	}

	res := p.Resolved
	meta := lock.Lock{Livery: version, Source: res.Source, Channel: res.Channel, Tag: res.Tag, Commit: res.Commit,
		Teams: cfg.Teams, Harnesses: cfg.Harnesses}
	if retry == "" {
		p.Result, err = apply.Compute(plans, old, meta, lock.ScopeOf(env), "", adopt)
	} else {
		p.Result, err = apply.ComputeStrict(plans, old, meta, lock.ScopeOf(env), adopt, retry)
	}
	return p, err
}

// personalNotApplied is the note of a project install whose items the machine's personal layer
// has its own version of: a project has no personal layer, so that version is not used here,
// unlike on the machine. It is empty when there is no such item, and when the personal layer is
// missing or cannot be loaded (that is a problem of the machine install, not of this one).
func personalNotApplied(env adapter.Env, items []content.Item, harnesses []string) string {
	dir := filepath.Join(paths.ConfigDir(env), "personal")
	personal, err := loadDir(dir, "personal", "livery update")
	if err != nil || len(personal) == 0 {
		return ""
	}
	var installed []content.Item
	for _, it := range items {
		if it.Kind != content.Native || slices.Contains(harnesses, it.Harness) {
			installed = append(installed, it)
		}
	}
	names := content.Shadowed(installed, personal)
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("your personal layer %s is not applied in a project, so the shared version of %s is installed here; to change it in this project, change it in the shared repository",
		lock.Tilde(env.Home, dir), strings.Join(names, ", "))
}

// render combines base, teams and the personal layer as it is on disk into p.Items and renders
// them for every adapter in harnesses; the other adapters get an empty plan.
func render(env adapter.Env, p *Prepared, base []content.Item, teams [][]content.Item, harnesses []string) ([]adapter.Plan, error) {
	// A project has no personal layer: PersonalDir is empty there.
	var personal []content.Item
	if dir := paths.PersonalDir(env); dir != "" {
		var err error
		if personal, err = loadDirShown(dir, "personal", "livery update", lock.ScopeOf(env).Show); err != nil {
			return nil, personalError(env, dir, err)
		}
	}
	items, overrides, err := content.Combine(base, teams, personal, paths.PersonalDir(env) != "")
	if err != nil {
		return nil, err
	}
	p.Overrides = append(p.Overrides, overrides...)
	p.Items = items
	p.Unset = unsetVars(items, env, harnesses)

	names := Names()
	for _, it := range items {
		if it.Kind == content.Native && !slices.Contains(names, it.Harness) {
			return nil, exit.Usagef("%s: %s/%s: no adapter for harness %q; the registered harnesses: %s; remove or move the file",
				it.Layer, it.Harness, it.Name, it.Harness, strings.Join(names, ", "))
		}
	}

	var plans []adapter.Plan
	for _, a := range Adapters() {
		if !slices.Contains(harnesses, a.Name()) {
			plans = append(plans, adapter.Plan{Root: a.Root(env), EntryKeys: a.EntryKeys(env), ListFormats: adapter.ListFormatsOf(a, env), JSONCPaths: adapter.JSONCPathsOf(a, env)})
			continue
		}
		plan, err := a.Render(items, env)
		if err != nil {
			if dir := paths.PersonalDir(env); dir != "" {
				err = personalError(env, dir, err)
			}
			return nil, err
		}
		plan.EntryKeys = a.EntryKeys(env)
		plan.ListFormats = adapter.ListFormatsOf(a, env)
		plan.JSONCPaths = adapter.JSONCPathsOf(a, env)
		plans = append(plans, plan)
		p.Notes = append(p.Notes, plan.Notes...)
	}
	if env.Project != "" {
		if n := personalNotApplied(env, items, harnesses); n != "" {
			p.Notes = append(p.Notes, n)
		}
	}
	return plans, nil
}

// PrepareInstalled builds the items of the release recorded in old (its source, commit, teams
// and harnesses) and computes the change against the disk, without git fetch: the config is not
// read. The personal layer is read as it is on disk. A cache without the commit is an error
// wrapping source.ErrNotCached. It writes nothing outside the cache directory.
func PrepareInstalled(env adapter.Env, version string, old lock.Lock) (Prepared, error) {
	p := Prepared{Config: config.Config{Source: old.Source, Channel: old.Channel, Teams: old.Teams, Harnesses: old.Harnesses}}
	cache := paths.CacheDir(env)
	res, err := source.Cached(cache, old.Source, old.Channel, old.Tag, old.Commit)
	p.Resolved = res
	if err != nil {
		return p, err
	}
	dir, cleanup, err := source.Export(cache, res)
	if err != nil {
		return p, err
	}
	defer cleanup()
	manifest, err := content.ReadManifest(os.DirFS(dir))
	if err != nil {
		return p, err
	}
	base, err := loadScopedBase(dir, manifest.LayerScopes, env)
	if err != nil {
		return p, err
	}
	var teams [][]content.Item
	for _, t := range old.Teams {
		its, err := loadDir(filepath.Join(dir, "teams", t), "team:"+t, "livery update")
		if err != nil {
			return p, err
		}
		teams = append(teams, its)
	}
	plans, err := render(env, &p, base, teams, old.Harnesses)
	if err != nil {
		return p, err
	}
	meta := lock.Lock{Livery: version, Source: res.Source, Channel: res.Channel, Tag: res.Tag, Commit: res.Commit,
		Teams: old.Teams, Harnesses: old.Harnesses}
	p.Result, err = apply.Compute(plans, old, meta, lock.ScopeOf(env), "", false)
	return p, err
}

// loadScopedBase loads base/ of the exported source dir, or nothing when layer_scopes keeps
// base out of env's scope.
func loadScopedBase(dir string, ls content.LayerScopes, env adapter.Env) ([]content.Item, error) {
	if !ls.InScope("", scopeOf(env)) {
		return nil, nil
	}
	return loadDir(filepath.Join(dir, "base"), "base", "livery update")
}

// MissingTeam returns "" when every team of wanted is in found, the teams of the source src;
// otherwise it names the first missing team and the teams that exist.
func MissingTeam(src string, wanted, found []string) string {
	for _, t := range wanted {
		if !slices.Contains(found, t) {
			exist := "the shared repository has no teams"
			if len(found) > 0 {
				exist = "the teams that exist: " + strings.Join(found, ", ")
			}
			return fmt.Sprintf("team %q is not in the source %s; %s", t, src, exist)
		}
	}
	return ""
}

// prepareSource resolves and exports the source of p.Config and loads its base and chosen teams.
func prepareSource(f *Fetcher, env adapter.Env, p *Prepared, old lock.Lock, version string) ([]content.Item, [][]content.Item, error) {
	cfg := p.Config
	res, err := f.resolve(env, cfg, old)
	p.Resolved = res
	if err != nil {
		return nil, nil, err
	}
	dir, cleanup, err := source.Export(paths.CacheDir(env), res)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	manifest, found, err := inspectSource(dir)
	if err != nil {
		return nil, nil, err
	}
	if err := checkInstallCompatibility(f, manifest, env, cfg.Harnesses, version); err != nil {
		return nil, nil, err
	}
	p.Teams = found
	if m := teamScopeError(manifest.LayerScopes, env, cfg.Teams); m != "" {
		return nil, nil, exit.Usagef("%s; fix teams in %s", m, paths.ConfigFile(env))
	}
	if m := MissingTeam(cfg.Source, cfg.Teams, found); m != "" {
		return nil, nil, exit.Usagef("%s; fix teams in %s", m, paths.ConfigFile(env))
	}
	if n := undeclaredCombination(manifest.TeamCombinations, cfg.Teams); n != "" {
		p.Notes = append(p.Notes, n)
	}
	base, err := loadDir(filepath.Join(dir, "base"), "base", "livery update")
	if err != nil {
		return nil, nil, err
	}
	if !manifest.LayerScopes.InScope("", scopeOf(env)) {
		base = nil // layer_scopes keeps base out of this scope
	}
	if !manifest.LayerScopes.InScope("", scopeOf(env)) && len(cfg.Teams) == 0 {
		where := "on a machine"
		if manifest.LayerScopes.Only("") == projectScope {
			where = "in a project"
		}
		return nil, nil, exit.Usagef("layer_scopes in livery.json installs base only %s and no team is selected, so this %s install would write nothing; choose a team: livery setup%s --team <team>",
			where, scopeOf(env), apply.ProjectArg(env.Project))
	}
	p.ScopeNote = otherScopeNote(manifest.LayerScopes, env, cfg.Source)
	var teams [][]content.Item
	for _, t := range cfg.Teams {
		its, err := loadDir(filepath.Join(dir, "teams", t), "team:"+t, "livery update")
		if err != nil {
			return nil, nil, err
		}
		teams = append(teams, its)
	}
	return base, teams, nil
}

// otherScopeNote is the note for a base that layer_scopes keeps out of env's scope: on a machine
// always (its projects are not known here), in a project only while this machine has no livery
// install from src (one has base). "" when base installs in env's scope.
func otherScopeNote(ls content.LayerScopes, env adapter.Env, src string) string {
	if ls.InScope("", scopeOf(env)) {
		return ""
	}
	if env.Project == "" {
		return "base installs only in a project (layer_scopes in livery.json), so this machine gets only its teams; in each repository that should have base, run livery setup --project"
	}
	machine := env
	machine.Project = ""
	const head = "base installs only on a machine (layer_scopes in livery.json) and "
	l, found, err := lock.ReadIn(paths.LockFile(machine), lock.ScopeOf(machine))
	switch {
	case err == nil && found && l.Source == src:
		return ""
	case err == nil && found:
		// setup --source would move the machine install to src: only name the mismatch.
		return head + "this machine's livery install is from " + l.Source + ", so this project gets only its teams of " + src
	}
	return head + "this machine has no livery install, so this project gets only its teams; install base with livery setup --source " + src
}

// undeclaredCombination is the note for a selection of two or more teams that is none of the
// team_combinations the shared repository declares (in any order); empty when it is one, when
// fewer than two teams are selected, or when the repository declares none.
func undeclaredCombination(declared [][]string, teams []string) string {
	if len(declared) == 0 || len(teams) < 2 {
		return ""
	}
	sel := slices.Sorted(slices.Values(teams))
	for _, c := range declared {
		if slices.Equal(slices.Sorted(slices.Values(c)), sel) {
			return ""
		}
	}
	return fmt.Sprintf("teams %s are not one of the team_combinations in livery.json, so livery check has not checked them together; it installs as usual, and the maintainers can add [%s] to team_combinations",
		strings.Join(teams, ", "), strings.Join(sel, ", "))
}

// TeamItems are the items of one team folder of a source.
type TeamItems struct {
	Name  string
	Items []content.Item
	// Only is the one scope layer_scopes limits the team to, or "" when it installs in both.
	// A team limited to the other scope than env's has no Items: it is not loaded.
	Only string
}

// SourceCatalog is what a source offers: its base items and the items of every team.
type SourceCatalog struct {
	Resolved source.Resolved
	Base     []content.Item
	// BaseOnly is the one scope layer_scopes limits base to, or "" when it installs in both.
	BaseOnly string
	// Teams are in name order.
	Teams []TeamItems
}

// Catalog resolves and exports the source and loads base and every team under teams/.
// It writes nothing outside the cache directory.
func Catalog(env adapter.Env, address, channel, retry string) (SourceCatalog, error) {
	f := Fetcher{Retry: retry}
	res, err := f.resolve(env, config.Config{Source: address, Channel: channel}, lock.Lock{})
	c := SourceCatalog{Resolved: res}
	if err != nil {
		return c, err
	}
	dir, cleanup, err := source.Export(paths.CacheDir(env), res)
	if err != nil {
		return c, err
	}
	defer cleanup()
	manifest, teams, err := inspectSource(dir)
	if err != nil {
		return c, err
	}
	// Items only of what env's scope can install (layer_scopes); a layer of the other scope is
	// named with its scope.
	ls := manifest.LayerScopes
	c.BaseOnly = ls.Only("")
	if c.Base, err = loadScopedBase(dir, ls, env); err != nil {
		return c, err
	}
	for _, t := range teams {
		ti := TeamItems{Name: t, Only: ls.Only(t)}
		if ls.InScope(t, scopeOf(env)) {
			if ti.Items, err = loadDir(filepath.Join(dir, "teams", t), "team:"+t, "livery update"); err != nil {
				return c, err
			}
		}
		c.Teams = append(c.Teams, ti)
	}
	return c, nil
}
