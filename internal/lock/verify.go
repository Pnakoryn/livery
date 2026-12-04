package lock

import (
	"encoding/hex"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Pnakoryn/livery/internal/source"
)

// CheckMachineInventory checks the records offline doctor relies on before reading their paths.
func CheckMachineInventory(l Lock) error {
	if l.Channel == "" || l.Teams == nil || len(l.Harnesses) == 0 || l.Files == nil {
		return fmt.Errorf("incomplete lock: channel, teams, harnesses and files inventory are required")
	}
	if !source.ValidCommit(l.Commit) {
		return fmt.Errorf("invalid lock commit: expected a full Git commit ID")
	}
	if l.Channel == "stable" && !source.ValidReleaseTag(l.Tag) {
		return fmt.Errorf("invalid or missing lock tag for the stable channel")
	}
	for _, path := range slices.Sorted(maps.Keys(l.Files)) {
		if !validMachinePath(path) || !validSum(l.Files[path]) {
			return fmt.Errorf("invalid file path or checksum for %q", path)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(l.Executable)) {
		if _, ok := l.Files[path]; !ok {
			return fmt.Errorf("executable bit recorded for unowned path %q", path)
		}
	}
	for _, m := range l.Merged {
		if !validMachinePath(m.Path) || len(m.Entries) == 0 || slices.Contains(strings.Split(m.Key, "."), "") {
			return fmt.Errorf("invalid merged record for %q: a path, key and entries are required", m.Path)
		}
		for _, sum := range m.Entries {
			if !validSum(sum) {
				return fmt.Errorf("invalid merged checksum for %q under %q", m.Path, m.Key)
			}
		}
	}
	return nil
}

func validMachinePath(path string) bool {
	if rel, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.IsLocal(rel) && rel != "." && filepath.Clean(rel) == rel
	}
	return filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Dir(path) != path
}

func validSum(sum string) bool {
	digest, ok := strings.CutPrefix(sum, "sha256:")
	if !ok || len(digest) != 64 || strings.ToLower(digest) != digest {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}
