package engine

import (
	"strings"
	"testing"

	"github.com/Pnakoryn/livery/internal/content"
)

// A build after a release tag (git describe) counts as that release for min_livery; a build with
// no release in its version is refused as a development build, never asked for a release it is past.
func TestCheckMinimumDevelopmentBuild(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		version, min string
		wantErr      bool
		dev          bool // the refusal names the development build
	}{
		{"9.9.0", "9.9.0", false, false},
		{"9.8.0", "9.9.0", true, false},
		{"v9.9.0", "9.9.0", false, false},
		{"9.9.0-3-gdeadbee", "9.9.0", false, false},
		{"9.9.0-3-gdeadbee", "9.8.0", false, false},
		{"9.9.0-3-gdeadbee", "9.10.0", true, false},
		{"9.9.0-dirty", "9.9.0", false, false},
		{"9.9.0+dirty", "9.9.0", false, false},
		{"9.9.0-3-gdeadbee-dirty", "9.9.0", false, false},
		{"9.9.0-3-gdeadbee-dirty", "v10.0.0", true, false},
		{"0.0.0-dev", "9.9.0", true, true},
		{"0.0.0-dev", "0.0.1", true, true},
		{"deadbee", "0.0.1", true, true},
		{"deadbee-dirty", "0.0.1", true, true},
		{"9.9.1-0.20261201000000-deadbeefcafe", "9.9.1", true, true}, // Go pseudo-version: before 9.9.1
		{"9.9.0-rc.1", "9.9.0", true, true},
	} {
		t.Run(c.version+" vs "+c.min, func(t *testing.T) {
			t.Parallel()
			err := checkMinimum(content.Manifest{MinLivery: c.min}, c.version, "livery check")
			if (err != nil) != c.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, c.wantErr)
			}
			if err == nil {
				return
			}
			msg := err.Error()
			if got := strings.Contains(msg, "development build"); got != c.dev {
				t.Errorf("names the development build = %v, want %v: %s", got, c.dev, msg)
			}
			if c.dev && !strings.Contains(msg, "build livery from a release tag") {
				t.Errorf("a development build should be told how to build from a tag: %s", msg)
			}
			if !strings.Contains(msg, "rerun livery check") {
				t.Errorf("the refusal should name the command to rerun: %s", msg)
			}
		})
	}
}
