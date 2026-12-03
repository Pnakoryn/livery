package engine

import (
	"slices"
	"strings"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/apply"
	"github.com/Pnakoryn/livery/internal/content"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/source"
)

const (
	machineScope = "machine"
	projectScope = "project"
)

func releaseTag(version string) string {
	return "v" + strings.TrimPrefix(version, "v")
}

func validateCompatibility(m content.Manifest) error {
	if m.MinLivery != "" {
		if _, ok := source.ReleaseVersion(releaseTag(m.MinLivery)); !ok {
			return exit.Usagef("livery.json: min_livery %q must be a release version such as 1.2.3; fix the file, then run livery check DIR", m.MinLivery)
		}
	}
	if err := validateSupportList("supported_scopes", m.SupportedScopes, []string{machineScope, projectScope}); err != nil {
		return err
	}
	return validateSupportList("supported_harnesses", m.SupportedHarnesses, Names())
}

func validateSupportList(field string, values, allowed []string) error {
	if values == nil {
		return nil
	}
	if len(values) == 0 {
		return exit.Usagef("livery.json: %s is empty; list one or more of %s or omit the field, then run livery check DIR", field, strings.Join(allowed, ", "))
	}
	for i, value := range values {
		if !slices.Contains(allowed, value) || slices.Contains(values[:i], value) {
			return exit.Usagef("livery.json: %s has an unknown or repeated value %q; use distinct values from %s, then run livery check DIR", field, value, strings.Join(allowed, ", "))
		}
	}
	return nil
}

func checkMinimum(m content.Manifest, version, retry string) error {
	if m.MinLivery == "" {
		return nil
	}
	current := releaseTag(version)
	if _, ok := source.ReleaseVersion(current); ok && !source.Newer(releaseTag(m.MinLivery), current) {
		return nil
	}
	return exit.Environmentf("livery.json: min_livery requires Livery %s or newer (running %s); install Livery %s or newer, then rerun %s", m.MinLivery, version, m.MinLivery, retry)
}

func checkInstallCompatibility(f *Fetcher, m content.Manifest, env adapter.Env, harnesses []string, version string) error {
	retry := "livery update" + apply.ProjectArg(env.Project)
	if f != nil && f.Retry != "" {
		retry = f.Retry
	}
	if err := checkMinimum(m, version, retry+" with the same flags"); err != nil {
		return err
	}
	return checkSelection(m, env, harnesses)
}

// CompatibilitySelection carries a supported target for a setup command.
type CompatibilitySelection struct {
	Project   bool
	Harnesses []string
	message   string
}

func (s *CompatibilitySelection) Error() string { return s.message }

func checkSelection(m content.Manifest, env adapter.Env, harnesses []string) error {
	scope := machineScope
	if env.Project != "" {
		scope = projectScope
	}
	target := &CompatibilitySelection{Project: env.Project != ""}
	target.Harnesses = harnesses
	var unsupported []string
	if m.SupportedHarnesses != nil {
		target.Harnesses = nil
		for _, h := range harnesses {
			if slices.Contains(m.SupportedHarnesses, h) {
				target.Harnesses = append(target.Harnesses, h)
			} else {
				unsupported = append(unsupported, h)
			}
		}
		if len(target.Harnesses) == 0 {
			target.Harnesses = m.SupportedHarnesses[:1]
		}
	}

	var err *exit.Error
	switch {
	case m.SupportedScopes != nil && !slices.Contains(m.SupportedScopes, scope):
		target.Project = m.SupportedScopes[0] == projectScope
		err = exit.Usagef("livery.json: supported_scopes excludes %s scope (supported: %s)", scope, strings.Join(m.SupportedScopes, ", "))
	case len(unsupported) > 0:
		err = exit.Usagef("livery.json: supported_harnesses excludes %s (supported: %s)",
			strings.Join(unsupported, ", "), strings.Join(m.SupportedHarnesses, ", "))
	default:
		return nil
	}
	target.message = err.Message
	err.Cause = target
	err.Message += "; run livery setup with a supported scope and harness selection"
	return err
}
