package source

import (
	"strings"
	"testing"
)

// A bundle's release tag is exactly vX.Y.Z: a pre-release, build suffix, missing v or leading
// zero is no channel and never stable, and the refusal says which and what to do (#85).
func TestChannelPreReleaseTag(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		tag     string
		release bool
		why     string // part of NotRelease, empty when it says nothing
	}{
		{"v0.1.0", true, ""},
		{"v0.1.0-rc1", false, "v0.1.0-rc1 has a pre-release or build suffix, and livery installs only exact release tags such as v0.1.0"},
		{"v0.1.0+build.1", false, "has a pre-release or build suffix"},
		{"0.1.0", false, "0.1.0 has no leading v, and livery installs only exact release tags such as v0.1.0"},
		{"v01.1.0", false, "v01.1.0 has a leading zero, and livery installs only exact release tags such as v1.1.0"},
		{"stable-ish", false, ""},
		{"release-2", false, ""},
	} {
		t.Run(c.tag, func(t *testing.T) {
			t.Parallel()
			if got := ValidChannel(c.tag); got != c.release {
				t.Errorf("ValidChannel = %v, want %v", got, c.release)
			}
			if got := ValidReleaseTag(c.tag); got != c.release {
				t.Errorf("ValidReleaseTag = %v, want %v", got, c.release)
			}
			if _, ok := PickStable([]string{c.tag}); ok != c.release {
				t.Errorf("PickStable ok = %v, want %v", ok, c.release)
			}
			got := NotRelease(c.tag)
			if (c.why == "") != (got == "") || !strings.Contains(got, c.why) {
				t.Errorf("NotRelease = %q, want it to contain %q", got, c.why)
			}
		})
	}
	// stable never picks a pre-release, even a newer one.
	if tag, _ := PickStable([]string{"v0.1.0", "v0.2.0-rc1"}); tag != "v0.1.0" {
		t.Errorf("PickStable = %q, want v0.1.0", tag)
	}
}

// A repository whose only tag is a pre-release has no release for stable, and the message
// names that tag and why it is skipped.
func TestResolveOnlyPreReleaseTag(t *testing.T) {
	t.Parallel()
	gitEnv(t)
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	write(t, repo, "a.txt", "x", 0o644)
	commit(t, repo, "1")
	git(t, repo, "tag", "v0.1.0-rc1")
	_, err := Resolve(t.TempDir(), repo, "stable", "")
	if err == nil || !strings.Contains(err.Error(), "has no release yet") ||
		!strings.Contains(err.Error(), "v0.1.0-rc1 has a pre-release or build suffix") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Resolve(t.TempDir(), repo, "v0.1.0-rc1", ""); err == nil || !strings.Contains(err.Error(), "--channel next") {
		t.Fatalf("channel err = %v", err)
	}
}

func TestInvalidChannel(t *testing.T) {
	t.Parallel()
	if got := InvalidChannel("v0.1.0-rc1"); !strings.Contains(got, "v0.1.0-rc1 has a pre-release") || !strings.Contains(got, "--channel next") {
		t.Errorf("pre-release: %q", got)
	}
	if got := InvalidChannel("nightly"); got != "use stable, next, or a release tag such as v1.2.0" {
		t.Errorf("other value: %q", got)
	}
}
