package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/apply"
	"github.com/Pnakoryn/livery/internal/config"
	"github.com/Pnakoryn/livery/internal/engine"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/lock"
	"github.com/Pnakoryn/livery/internal/paths"
	"github.com/Pnakoryn/livery/internal/source"
)

func doctorOffline(stdout io.Writer, env adapter.Env) error {
	r := report{w: stdout}
	path := paths.LockFile(env)
	project := env.Project != ""
	retry := "livery doctor" + projectArg(env) + " --offline"
	refresh := "livery update" + projectArg(env)
	rebuild := "restore a matching lock from backup, or back up installed content and the lock before moving the lock aside and running livery setup --plan"
	restore := "restore the recorded content from backup, preserving personal edits in the personal layer, then run " + retry
	complete := "back up and resolve the blockers, then run " + refresh + " and verify with " + retry
	if project {
		if st, err := os.Lstat(env.Project); err != nil || !st.IsDir() {
			return exit.Findingf("%s: project root must be a real directory; enter the project directly and run %s", env.Project, retry)
		}
		rebuild = "restore it from git, or run " + refresh + " and commit the install"
		restore = "restore the committed file, including its executable bit, then run " + retry
		complete = "resolve the blockers, then run " + refresh + " --strict and commit the updated install"
	}
	var cfg config.Config
	var configOK bool
	cfgPath := paths.ConfigFile(env)
	if st, err := os.Lstat(cfgPath); err == nil && !st.Mode().IsRegular() {
		r.line("finding", "config", cfgPath+" is not a regular file", "restore the saved config, then run "+retry)
	} else {
		cfg, configOK = r.checkConfig(env)
	}
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		r.line("finding", "lock", path+" is not a regular file", rebuild)
		return r.finish()
	} else if errors.Is(err, fs.ErrNotExist) {
		fix := rebuild
		if !project {
			fix = "restore a matching lock from backup, or run livery setup --plan"
		}
		r.line("finding", "lock", path+" is missing", fix)
		return r.finish()
	}
	l, found, err := lock.ReadIn(path, lock.ScopeOf(env))
	switch {
	case err != nil:
		fix := rebuild
		if project {
			fix = "restore " + path + " from git, then run " + retry
		}
		if errors.Is(err, lock.ErrNewer) {
			fix = "" // The lock error already asks for an upgrade.
		}
		r.line("finding", "lock", exit.OneLine(err, " "), fix)
		return r.finish()
	case !found || l.Files == nil:
		r.line("finding", "lock", path+" is missing or has no files inventory", rebuild)
		return r.finish()
	}
	if !project {
		if err := lock.CheckMachineInventory(l); err != nil {
			r.line("finding", "lock", path+": "+err.Error(), rebuild)
			return r.finish()
		}
	}
	if l.Partial {
		r.line("finding", "lock", path+" records a partial install", complete)
	} else {
		r.line("ok", "lock", path, "")
	}
	if configOK {
		checkOfflineSelections(&r, env, cfg, l)
	}
	var keys []adapter.EntryKeys
	var formats []adapter.ListFormat
	var jsoncPaths, roots []string
	for _, a := range engine.Adapters() {
		if !project {
			// A recovery lock can own files under a harness outside its saved selection.
			roots = append(roots, a.Root(env))
		}
		keys = append(keys, a.EntryKeys(env)...)
		formats = append(formats, adapter.ListFormatsOf(a, env)...)
		jsoncPaths = append(jsoncPaths, adapter.JSONCPathsOf(a, env)...)
	}
	findings, unknownModes := apply.VerifyInstalled(lock.ScopeOf(env), l, roots, keys, formats, jsoncPaths)
	for _, finding := range findings {
		r.line("finding", "drift", finding, restore)
	}
	if project {
		reportProjectModeCoverage(&r, path, unknownModes)
	} else if unknownModes > 0 {
		// A machine lock of livery 0.5.0 or older records no modes; the next update records them.
		r.line("info", "verification limit", fmt.Sprintf("%s has no executable mode for %d owned file(s); their modes are unverified", path, unknownModes),
			"run livery update to record them")
	}
	if len(findings) == 0 {
		detail := "owned content matches the lock"
		if unknownModes == 0 && len(l.Files) > 0 {
			detail += "; recorded executable bits match"
		}
		r.line("ok", "drift", detail, "")
	}
	return r.finish()
}

func checkOfflineSelections(r *report, env adapter.Env, cfg config.Config, l lock.Lock) {
	var mismatches []string
	if source.Canonical(cfg.Source) != source.Canonical(l.Source) {
		mismatches = append(mismatches, "source")
	}
	if cfg.Channel != l.Channel || (source.ValidReleaseTag(cfg.Channel) && cfg.Channel != l.Tag) {
		mismatches = append(mismatches, "channel")
	}
	if cfg.ExpectCommit != "" && !strings.EqualFold(cfg.ExpectCommit, l.Commit) {
		mismatches = append(mismatches, "expectCommit")
	}
	if !slices.Equal(slices.Sorted(slices.Values(cfg.Harnesses)), slices.Sorted(slices.Values(l.Harnesses))) {
		mismatches = append(mismatches, "harnesses")
	}
	if !slices.Equal(cfg.Teams, l.Teams) {
		mismatches = append(mismatches, "teams")
	}
	scope := "machine"
	if env.Project != "" {
		scope = "project"
	}
	if len(mismatches) > 0 {
		fix := "restore the matching config from backup, or review livery update --plan before running livery update"
		if env.Project != "" {
			fix = "restore the matching config from git, or run livery update --project --strict and commit the config, lock and installed changes"
		}
		r.line("finding", "selections",
			fmt.Sprintf("%s disagrees with %s on %s", paths.ConfigFile(env), paths.LockFile(env), strings.Join(mismatches, ", ")),
			fix)
		return
	}
	r.line("ok", "selections", "saved "+scope+" selections match the lock", "")
}

func reportProjectModeCoverage(r *report, path string, unknownModes int) {
	if unknownModes > 0 {
		r.line("info", "verification limit", fmt.Sprintf("%s has no executable mode for %d owned file(s); their modes are unverified", path, unknownModes),
			"run livery update --project and commit the refreshed lock")
	}
}
