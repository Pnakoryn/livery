package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/engine"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/source"
)

// check validates a shared repository working tree or a Git export and scans it for secrets.
func check(args []string, stdout io.Writer, env adapter.Env) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var ref string
	fs.Func("ref", "`ref` validate the export of a Git commit, branch or tag in DIR", func(value string) error {
		if value == "" {
			return fmt.Errorf("--ref needs a commit or ref")
		}
		ref = value
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return flagError("check", fs, err)
	}
	if fs.NArg() > 1 {
		return exit.Usagef("check: unexpected argument %q; run livery check --help", fs.Arg(1))
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = expandHome(env, fs.Arg(0))
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return exit.Usagef("check: %s is not a folder; pass the repository folder: livery check DIR", dir)
	}
	r := &report{w: stdout}
	if ref != "" {
		scratch, err := os.MkdirTemp("", "livery-check-")
		if err != nil {
			return exit.Environmentf("check --ref: cannot create temporary directory: %v; check TMPDIR, then run livery check --ref REF DIR", err)
		}
		defer func() { _ = os.RemoveAll(scratch) }()
		commit, tree, err := source.ExportRef(dir, ref, scratch)
		if commit != "" {
			r.line("info", "commit", commit+" (livery "+version()+")", "")
		}
		if err != nil {
			var e *exit.Error
			if errors.As(err, &e) && e.Code == exit.Usage && commit != "" {
				r.line("finding", "export", e.Message, "commit the fix, then run livery check --ref HEAD DIR")
				return r.finish()
			}
			return err
		}
		dir = tree
	}
	var findingPaths []string
	for _, l := range engine.Check(env, dir, version()) {
		r.line(l.Status, l.Check, l.Detail, l.Fix)
		if ref == "" && l.Status == "finding" && l.Path != "" {
			findingPaths = append(findingPaths, l.Path)
		}
	}
	if source.AnyIgnored(dir, findingPaths) {
		r.line("info", "working tree", "the scan includes Git-ignored local files, and at least one has a finding",
			"to validate the Git export of an already committed candidate, run livery check --ref REF DIR")
	}
	return r.finish()
}

// report prints the status lines of check and doctor and counts the findings among them.
type report struct {
	w        io.Writer
	findings int
}

// line prints "<status> <check>: <detail>", with " -> <fix>" when fix is set.
func (r *report) line(status, check, detail, fix string) {
	s := fmt.Sprintf("%-8s %s: %s", status, check, detail)
	if fix != "" {
		s += " -> " + fix
	}
	_, _ = fmt.Fprintln(r.w, s)
	if status == "finding" {
		r.findings++
	}
}

// finish returns a Finding when a line was one.
func (r *report) finish() error {
	if r.findings > 0 {
		return exit.Findingf("%d finding(s); each line above says how to fix it", r.findings)
	}
	return nil
}
