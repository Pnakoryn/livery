package apply

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/lock"
)

// VerifyInstalled compares a validated lock against the files on disk. It returns
// all drift and the number of files whose executable bit is absent from the lock.
func VerifyInstalled(scope lock.Scope, l lock.Lock, roots []string, entryKeys []adapter.EntryKeys, formats []adapter.ListFormat, jsoncPaths []string) (findings []string, unknownModes int) {
	bound := scope.Project
	if bound == "" {
		bound = scope.Home
	} else {
		roots = nil
	}
	read := func(p string) ([]byte, bool, bool) {
		path := scope.Load(p)
		if link := linkedElement(path, roots, bound); link != "" {
			findings = append(findings, fmt.Sprintf("%s: symbolic link at %s", p, scope.Show(link)))
			return nil, false, false
		}
		data, present, blocked, mode, err := readFile(path, roots, bound)
		switch {
		case err != nil:
			findings = append(findings, err.Error())
		case blocked:
			findings = append(findings, p+": path is blocked or is not a regular file")
		case !present:
			findings = append(findings, p+": missing")
		default:
			return data, isExecutable(mode, scope.Project != ""), true
		}
		return nil, false, false
	}
	for _, p := range slices.Sorted(maps.Keys(l.Files)) {
		wantExec, known := l.Executable[p]
		if !known {
			unknownModes++
		}
		data, executable, ok := read(p)
		if !ok {
			continue
		}
		if lock.Sum(data) != l.Files[p] {
			findings = append(findings, p+": content modified")
		}
		if known && executable != wantExec {
			findings = append(findings, p+": executable bit modified")
		}
	}
	keys := map[entryObject][]string{}
	for _, k := range entryKeys {
		keys[entryObject{k.Path, k.Key}] = append([]string{}, k.Keys...)
	}
	allowJSONC := map[string]bool{}
	for _, path := range jsoncPaths {
		allowJSONC[filepath.Clean(path)] = true
	}
	docs := map[string]*Doc{}
	merged := slices.Clone(l.Merged)
	lock.SortMerged(merged)
	for _, m := range merged {
		d, seen := docs[m.Path]
		if !seen {
			if data, _, ok := read(m.Path); ok {
				var err error
				d, err = parseSettings(m.Path, data, allowJSONC[scope.Load(m.Path)])
				if err != nil {
					findings = append(findings, err.Error())
				}
			}
			docs[m.Path] = d
		}
		if d != nil {
			path := scope.Load(m.Path)
			findings = append(findings, verifyEntries(d, m, keys[entryObject{path, m.Key}], listKind(formats, path, m.Key))...)
		}
	}
	return findings, unknownModes
}

func verifyEntries(d *Doc, m lock.Merged, keys []string, kind adapter.ListKind) []string {
	var findings []string
	var entries map[string]string
	if m.List {
		raw, items, _, err := d.list(m.Key)
		if err != nil {
			return []string{err.Error()}
		}
		entries = make(map[string]string, len(items))
		for i, name := range items {
			if kind != 0 && elementKind(raw[i]) != kind {
				continue
			}
			// A list element is identified by its text or canonical object. An edit
			// removes that identity, so it is indistinguishable from a deletion.
			entries[name] = lock.Sum([]byte(name))
		}
	} else {
		values, err := d.Entries(m.Key)
		if err != nil {
			return []string{err.Error()}
		}
		entries = make(map[string]string, len(m.Entries))
		for name := range m.Entries {
			if value, ok := values[name]; ok {
				sum, _, err := entrySum(value, keys)
				if err != nil {
					return []string{fmt.Sprintf("%s: cannot checksum entry %q under %q: %v", m.Path, name, m.Key, err)}
				}
				entries[name] = sum
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(m.Entries)) {
		target := Target(m.Path, Action{Key: m.Key, Name: name, List: m.List})
		sum, ok := entries[name]
		switch {
		case !ok:
			detail := ": missing"
			if m.List {
				detail = ": missing or modified"
			}
			findings = append(findings, target+detail)
		case sum != m.Entries[name]:
			findings = append(findings, target+": modified")
		}
	}
	return findings
}
