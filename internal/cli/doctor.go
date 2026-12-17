package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/apply"
	"github.com/Pnakoryn/livery/internal/config"
	"github.com/Pnakoryn/livery/internal/content"
	"github.com/Pnakoryn/livery/internal/engine"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/lock"
	"github.com/Pnakoryn/livery/internal/paths"
	"github.com/Pnakoryn/livery/internal/source"
)

// doctor implements `livery doctor`: one line per check, exit 1 when one is a finding.
// It writes nothing outside the cache.
func doctor(args []string, stdout io.Writer, env adapter.Env) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	project := projectFlag(fs, "check the project around the working directory")
	offline := fs.Bool("offline", false, "verify saved selections and owned content against the installed lock without fetching the source")
	if err := parseFlags("doctor", fs, args); err != nil {
		return err
	}
	env, err := scoped(env, *project, false)
	if err != nil {
		return err
	}
	if *project {
		_, _ = fmt.Fprintf(stdout, "project: %s\n", env.Project)
	}
	if *offline {
		return doctorOffline(stdout, env)
	}
	projectNote(stdout, env, "doctor")
	d := &doctorRun{report: report{w: stdout}, env: env}
	if !d.checkGit() {
		return d.finish()
	}
	cfg, ok := d.checkConfig(env)
	if !ok {
		return d.finish()
	}
	d.checkLock()
	d.checkHarnesses(cfg)
	p, ok := d.checkSource(cfg)
	if !ok {
		return d.finish()
	}
	d.checkHooks(cfg, p)
	d.checkEdited(p)
	d.checkKeptYours(p)
	d.checkPrerequisites(p)
	missingEntries := d.checkMissing(p)
	d.showOverrides(p)
	d.showUnset(p)
	d.checkUpdate(p, missingEntries)
	return d.finish()
}

// doctorRun is one run of doctor: the lines printed so far and the lock it read.
type doctorRun struct {
	report
	env adapter.Env
	// old is the lock; hasLock says whether it exists, lockBad whether it cannot be read.
	old              lock.Lock
	hasLock, lockBad bool
}

// project reports whether doctor checks a project.
func (d *doctorRun) project() bool { return d.env.Project != "" }

// subject names the item of a in a line.
func (d *doctorRun) subject(a apply.Action) string { return actionName(d.env, a) }

// checkGit reports whether git is on the PATH.
func (d *doctorRun) checkGit() bool {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		d.line("finding", "git", "not found on PATH", "install git")
		return false
	}
	d.line("ok", "git", gitPath, "")
	return true
}

// checkConfig reads and validates the config; ok is false when it is missing or wrong.
func (r *report) checkConfig(env adapter.Env) (config.Config, bool) {
	fix := "livery setup" + projectArg(env)
	cfgPath := paths.ConfigFile(env)
	cfg, found, err := config.Load(cfgPath, fix)
	if err == nil && !found {
		err = fmt.Errorf("%s does not exist", cfgPath)
	}
	if err == nil {
		err = cfg.Validate(cfgPath, engine.Names(), fix)
	}
	if err != nil {
		r.line("finding", "config", exit.OneLine(err, " "), fix)
		return cfg, false
	}
	r.line("ok", "config", cfgPath, "")
	return cfg, true
}

// checkLock reads the lock into d.
func (d *doctorRun) checkLock() {
	lockPath := paths.LockFile(d.env)
	var err error
	d.old, d.hasLock, err = lock.ReadIn(lockPath, lock.ScopeOf(d.env))
	switch {
	case err != nil:
		d.lockBad = true
		fix := "remove " + lockPath + ", then livery update" + projectArg(d.env)
		if d.project() {
			fix = "restore " + lockPath + " from git, or remove it, then livery update" + projectArg(d.env)
		}
		if errors.Is(err, lock.ErrNewer) {
			fix = "upgrade livery"
		}
		d.line("finding", "lock", exit.OneLine(err, " "), fix)
	case !d.hasLock:
		d.line("info", "lock", "nothing installed yet", "livery update"+projectArg(d.env))
	default:
		d.line("ok", "lock", lockPath, "")
		if d.project() {
			reportProjectModeCoverage(&d.report, lockPath, len(d.old.Files)-len(d.old.Executable))
		}
	}
}

// checkHarnesses checks that the folder of each harness exists. Machine only: whether the
// harness is installed here says nothing about a project.
func (d *doctorRun) checkHarnesses(cfg config.Config) {
	if d.project() {
		return
	}
	for _, name := range cfg.Harnesses {
		var root string
		for _, a := range engine.Adapters() {
			if a.Name() == name {
				root = a.Root(d.env)
			}
		}
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			d.line("ok", "harness "+name, lock.ScopeOf(d.env).Show(root), "")
			continue
		}
		var others []string
		for _, h := range cfg.Harnesses {
			if h != name {
				others = append(others, "--harness "+h)
			}
		}
		rest := strings.Join(others, " ")
		if rest == "" {
			rest = "--harness <another harness>"
		}
		d.line("finding", "harness "+name, lock.ScopeOf(d.env).Show(root)+" does not exist",
			fmt.Sprintf("start %s once, or livery setup %s", name, rest))
	}
}

// checkSource fetches the source, shows what is installed and computes the change; ok is
// false when that fails.
func (d *doctorRun) checkSource(cfg config.Config) (engine.Prepared, bool) {
	fetcher := &engine.Fetcher{Retry: "livery doctor" + projectArg(d.env)}
	if _, err := engine.Teams(fetcher, d.env, cfg, d.old); err != nil {
		d.line("finding", "source", exit.OneLine(err, " "), fmt.Sprintf("check \"source\" in %s", paths.ConfigFile(d.env)))
		return engine.Prepared{}, false
	}
	d.line("ok", "source", fmt.Sprintf("%s (channel %s)", cfg.Source, cfg.Channel), "")
	if !d.lockBad && d.hasLock {
		d.line("ok", "installed", fmt.Sprintf("%s (%s)", tagLabel(d.old.Tag), source.ShortCommit(d.old.Commit)), "")
	}
	p, err := engine.Prepare(fetcher, d.env, version(), cfg, false)
	if err != nil {
		// Not a source error: the message names its own fix. A bad lock is already a finding.
		if errors.Is(err, engine.ErrPersonal) {
			d.line("finding", "personal", exit.OneLine(err, " "), "")
		} else if !d.lockBad {
			d.line("finding", "install", exit.OneLine(err, " "), "")
		}
		return p, false
	}
	if p.ScopeNote != "" {
		d.line("info", "scope", p.ScopeNote, "")
	}
	if c := cfg.Channel; c != "stable" && c != "next" && p.Resolved.Newest != "" && source.Newer(p.Resolved.Newest, c) {
		d.line("info", "release", fmt.Sprintf("%s is the newest release, the channel is pinned to %s", p.Resolved.Newest, c), "livery setup"+projectArg(d.env)+" --channel stable")
	}
	return p, true
}

// checkEdited shows the installed items the user changed by hand.
func (d *doctorRun) checkEdited(p engine.Prepared) {
	n := 0
	for _, a := range p.Result.Actions {
		if a.Op != apply.Edited && !a.ModeChanged {
			continue
		}
		del := "delete it"
		if a.Key != "" && !a.List {
			del = "remove the entry"
		}
		fix := del + " to take the team's version, or keep yours in the personal layer; livery update prints the steps"
		if d.project() {
			fix = del + ", then livery update --project"
		}
		subject := d.subject(a)
		if a.ModeChanged {
			subject += ": executable bit modified"
			fix = "restore the recorded mode or " + fix
		}
		d.line("finding", "edited", subject, fix)
		n++
	}
	if n == 0 {
		d.line("ok", "edited", "no installed file was changed by hand", "")
	}
}

// checkKeptYours shows the files of the user that are in the way of the shared setup.
func (d *doctorRun) checkKeptYours(p engine.Prepared) {
	n := 0
	for _, a := range p.Result.Actions {
		if a.Op == apply.KeptYours {
			d.line("finding", "kept, yours", d.subject(a), "rename or remove yours, then livery update"+projectArg(d.env))
			n++
		}
	}
	if n == 0 {
		d.line("ok", "kept, yours", "nothing of yours is in the way", "")
	}
}

// checkPrerequisites checks each prerequisite of the release: its path exists and, when it has
// a commit, the git checkout holding it is at that commit. It only reads (a linked path is
// read through, nothing is written) and never fetches. A relative path is below the project
// root, so it is checked in project scope only.
func (d *doctorRun) checkPrerequisites(p engine.Prepared) {
	for _, it := range p.Items {
		if it.Kind != content.PrerequisiteKind {
			continue
		}
		pr := it.Prerequisite
		name := "prerequisite " + it.Name
		var abs string
		if rest, ok := pr.InHome(); ok {
			abs = filepath.Join(d.env.Home, filepath.FromSlash(rest))
		} else if d.env.Project != "" {
			abs = filepath.Join(d.env.Project, filepath.FromSlash(pr.Path))
		} else {
			d.line("info", name, pr.Path+" is below a project root; it is checked by livery doctor --project", "")
			continue
		}
		get := "get it from " + pr.Upstream
		if pr.Commit != "" {
			get += " at commit " + pr.Commit
		}
		get += " so that " + pr.Path + " exists, then run livery doctor" + projectArg(d.env)
		st, err := os.Stat(abs)
		if errors.Is(err, fs.ErrNotExist) {
			d.line("finding", name, pr.Path+" is missing", get)
			continue
		}
		if err != nil {
			d.line("finding", name, pr.Path+": cannot read: "+err.Error(), "fix the link or the permissions, then run livery doctor"+projectArg(d.env))
			continue
		}
		if pr.Commit == "" {
			d.line("ok", name, pr.Path+" is present (from "+pr.Upstream+")", "")
			continue
		}
		dir := abs
		if !st.IsDir() {
			// A file: its checkout is the one holding the file itself, which for a link is
			// where the link points (read only).
			target, err := filepath.EvalSymlinks(abs)
			if err != nil {
				target = abs
			}
			dir = filepath.Dir(target)
		}
		head, top, err := source.HeadCommit(dir)
		if err == nil && d.enclosing(top) {
			// The checkout found is the home's or the project's own repository (dotfiles, the
			// project itself), not a clone of the prerequisite: its commit says nothing.
			err = source.ErrNotCheckout
		}
		switch {
		case err != nil && !errors.Is(err, source.ErrNotCheckout):
			// git refuses the checkout (safe.directory, a broken config): getting the content
			// again would not help, so say what git says.
			d.line("finding", name, pr.Path+": git cannot read its checkout: "+err.Error(),
				"fix what git reports (for a repository another user owns, see safe.directory in git help config), then run livery doctor"+projectArg(d.env))
		case err != nil:
			d.line("finding", name, pr.Path+" is not in its own git checkout, so its commit cannot be compared with "+source.ShortCommit(pr.Commit), get)
		case head != pr.Commit:
			d.line("finding", name, pr.Path+" is at "+source.ShortCommit(head)+", the release expects "+source.ShortCommit(pr.Commit)+" (from "+pr.Upstream+")",
				"git -C "+argQuote(dir)+" fetch, then git -C "+argQuote(dir)+" checkout "+pr.Commit+", then run livery doctor"+projectArg(d.env))
		default:
			d.line("ok", name, pr.Path+" is at "+source.ShortCommit(pr.Commit)+" (from "+pr.Upstream+")", "")
		}
	}
}

// enclosing reports whether the git top-level folder top is the home directory or the project
// root, or holds one of them: a repository of the developer's own, not a prerequisite's clone.
func (d *doctorRun) enclosing(top string) bool {
	resolved := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	top = resolved(top)
	for _, p := range []string{d.env.Home, d.env.Project} {
		if p == "" {
			continue
		}
		if rel, err := filepath.Rel(top, resolved(p)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// checkMissing reports deferred list entries and other missing owned content, in either scope
// (a deleted owned file is damage to the install, as doctor --offline says too; the update
// that restores it is still shown by checkUpdate). It returns whether an owned list entry is
// blocking reconciliation.
func (d *doctorRun) checkMissing(p engine.Prepared) bool {
	missingEntries := false
	for _, a := range p.Result.Actions {
		if a.Op == apply.MissingEntry {
			missingEntries = true
			retry := "livery update"
			if d.project() {
				retry += " --project --strict"
			}
			d.line("finding", "missing or modified", d.subject(a), "restore the recorded list element, then run "+retry)
		} else if a.Missing {
			d.line("finding", "missing", d.subject(a), "livery update"+projectArg(d.env))
		}
	}
	return missingEntries
}

// showOverrides shows the items one layer replaces in another.
func (d *doctorRun) showOverrides(p engine.Prepared) {
	for _, o := range p.Overrides {
		d.line("info", "override", fmt.Sprintf("%s: %s replaces %s: %s",
			o.Winner.Layer, o.Winner.Origin, o.Loser.Layer, o.Loser.Origin), "")
	}
}

// showUnset shows the unset variables of MCP servers: info only, never a finding.
func (d *doctorRun) showUnset(p engine.Prepared) {
	for _, u := range p.Unset {
		d.line("info", u.Label(), u.Problem(), u.Fix())
	}
}

// checkUpdate says whether livery update would change something.
func (d *doctorRun) checkUpdate(p engine.Prepared, missingEntries bool) {
	installed := !d.lockBad && d.hasLock
	old, tag, fix := d.old, p.Resolved.Tag, "livery update"+projectArg(d.env)
	switch {
	case installed && old.Tag != "" && tag != "" && source.Newer(old.Tag, tag):
		// A channel pinned to an older tag: livery update goes back to it.
		d.line("info", "update", fmt.Sprintf("the channel is pinned to %s, older than the installed %s", tag, old.Tag), fix+" moves back to "+tag)
	case installed && old.Tag != "" && tag != "" && old.Tag != tag:
		d.line("info", "update", fmt.Sprintf("%s is available (installed: %s)", tag, old.Tag), fix)
	case installed && old.Tag == "" && tag == "" && old.Commit != "" && old.Commit != p.Resolved.Commit:
		d.line("info", "update", "a newer commit is available", fix)
	case p.Result.Changes():
		d.line("info", "update", "changes pending", fix)
	case missingEntries:
		d.line("info", "update", "install incomplete", "")
	default:
		d.line("ok", "update", "up to date", "")
	}
}

// checkHooks asks each configured harness that can inspect its install (see adapter.Inspector)
// about what livery installed into its shared files.
func (d *doctorRun) checkHooks(cfg config.Config, _ engine.Prepared) {
	if d.lockBad || !d.hasLock {
		return
	}
	scope := lock.ScopeOf(d.env)
	var owned []adapter.Owned
	for _, m := range d.old.Merged {
		for name := range m.Entries {
			owned = append(owned, adapter.Owned{Path: scope.Load(m.Path), Key: m.Key, Name: name})
		}
	}
	for _, a := range engine.Adapters() {
		in, ok := a.(adapter.Inspector)
		if !ok || !slices.Contains(cfg.Harnesses, a.Name()) {
			continue
		}
		for _, dg := range in.Inspect(d.env, owned) {
			d.line(dg.Level, dg.Name, dg.Message, dg.Fix)
		}
	}
}
