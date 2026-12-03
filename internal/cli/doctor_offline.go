package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/apply"
	"github.com/Pnakoryn/livery/internal/engine"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/lock"
	"github.com/Pnakoryn/livery/internal/paths"
)

func doctorOffline(stdout io.Writer, env adapter.Env) error {
	r := report{w: stdout}
	path := paths.LockFile(env)
	const retry = "livery doctor --project --offline"
	const refresh = "livery update --project"
	if st, err := os.Lstat(env.Project); err != nil || !st.IsDir() {
		return exit.Findingf("%s: project root must be a real directory; enter the project directly and run %s", env.Project, retry)
	}
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		r.line("finding", "lock", path+" is not a regular file", "restore it from git, then run "+retry)
		return r.finish()
	} else if errors.Is(err, fs.ErrNotExist) {
		r.line("finding", "lock", path+" is missing", "restore it from git, or run "+refresh+" and commit the install")
		return r.finish()
	}
	l, found, err := lock.ReadIn(path, lock.ScopeOf(env))
	switch {
	case err != nil:
		fix := "restore " + path + " from git, then run " + retry
		if errors.Is(err, lock.ErrNewer) {
			fix = "" // The lock error already asks for an upgrade.
		}
		r.line("finding", "lock", exit.OneLine(err, " "), fix)
		return r.finish()
	case !found || l.Files == nil:
		r.line("finding", "lock", path+" is missing or has no files inventory", "restore it from git, or run "+refresh+" and commit the install")
		return r.finish()
	}
	if l.Partial {
		r.line("finding", "lock", path+" records a partial install", "resolve the blockers, then run "+refresh+" --strict and commit the updated install")
	} else {
		r.line("ok", "lock", path, "")
	}
	var keys []adapter.EntryKeys
	var formats []adapter.ListFormat
	var jsoncPaths []string
	for _, a := range engine.Adapters() {
		keys = append(keys, a.EntryKeys(env)...)
		formats = append(formats, adapter.ListFormatsOf(a, env)...)
		jsoncPaths = append(jsoncPaths, adapter.JSONCPathsOf(a, env)...)
	}
	findings, unknownModes := apply.VerifyProject(env.Project, l, keys, formats, jsoncPaths)
	for _, finding := range findings {
		r.line("finding", "drift", finding, "restore the committed file, including its executable bit, then run "+retry)
	}
	reportProjectModeCoverage(&r, path, unknownModes)
	if len(findings) == 0 {
		detail := "owned content matches the lock"
		if unknownModes == 0 && len(l.Files) > 0 {
			detail += "; recorded executable bits match"
		}
		r.line("ok", "drift", detail, "")
	}
	return r.finish()
}

func reportProjectModeCoverage(r *report, path string, unknownModes int) {
	if unknownModes > 0 {
		r.line("info", "verification limit", fmt.Sprintf("%s has no executable mode for %d owned file(s); their modes are unverified", path, unknownModes),
			"run livery update --project and commit the refreshed lock")
	}
}
