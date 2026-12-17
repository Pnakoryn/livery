package apply

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/Pnakoryn/livery/internal/adapter"
	"github.com/Pnakoryn/livery/internal/content"
	"github.com/Pnakoryn/livery/internal/exit"
	"github.com/Pnakoryn/livery/internal/lock"
)

type entryID struct {
	path, key, name string
	list            bool
}

// listValue is the JSON of a list element, the Old and New of its actions.
func listValue(s string) []byte { return []byte(content.JSONString(s)) }

// CheckEntryCollisions checks the entries in rendered plans without reading installed files.
func CheckEntryCollisions(plans []adapter.Plan) error {
	_, _, err := wantedEntries(plans, "")
	return err
}

func wantedEntries(plans []adapter.Plan, hint string) (map[entryID]adapter.Entry, []entryID, error) {
	wanted := map[entryID]adapter.Entry{}
	var order []entryID
	for _, p := range plans {
		for _, e := range p.Entries {
			if e.List && len(e.Value) > 0 {
				// An object element is named by its canonical JSON.
				c, err := lock.Canonical(e.Value)
				if err != nil {
					return nil, nil, exit.Usagef("%s: an element of %q from %s is not valid JSON (%v); fix it in the shared repository%s", filepath.Clean(e.Path), e.Key, e.Origin, err, hint)
				}
				e.Name = string(c)
			}
			id := entryID{filepath.Clean(e.Path), e.Key, e.Name, e.List}
			if prev, ok := wanted[id]; ok {
				if id.list {
					return nil, nil, exit.Findingf("%s: element %q of %q wanted twice, by %s and by %s; remove one of them from the shared repository%s", id.path, id.name, id.key, prev.Origin, e.Origin, hint)
				}
				return nil, nil, exit.Findingf("%s: entry %q under %q wanted twice, by %s and by %s; remove one of them from the shared repository%s", id.path, id.name, id.key, prev.Origin, e.Origin, hint)
			}
			wanted[id] = e
			order = append(order, id)
		}
	}
	return wanted, order, nil
}

func computeEntries(plans []adapter.Plan, old lock.Lock, scope lock.Scope, res *Result) ([]Action, error) {
	wanted, order, err := wantedEntries(plans, personalHint(scope.Project))
	if err != nil {
		return nil, err
	}
	ownKeys := map[entryObject][]string{}
	var listFormats []adapter.ListFormat
	for _, p := range plans {
		listFormats = append(listFormats, p.ListFormats...)
		for _, k := range p.EntryKeys {
			ownKeys[entryObject{filepath.Clean(k.Path), k.Key}] = append([]string{}, k.Keys...)
		}
	}
	owned := map[entryID]string{}
	for _, m := range old.Merged {
		path := scope.Load(m.Path)
		for name, sum := range m.Entries {
			owned[entryID{path, m.Key, name, m.List}] = sum
		}
	}

	docs := map[string]*Doc{}
	blockedPaths := map[string]bool{}
	absent := map[string]bool{} // shared files that do not exist yet
	// onDisk reads the entry; blocked is true when the shared file's path is a directory or
	// another non-regular file (a FIFO), or sits under a regular file: livery writes nothing
	// there, the place is the user's.
	onDisk := func(id entryID, kind adapter.ListKind) (v json.RawMessage, ok, blocked bool, err error) {
		if blockedPaths[id.path] {
			return nil, false, true, nil
		}
		d, found := docs[id.path]
		if !found {
			if link := linkedElement(id.path, res.linkRoots(), res.bound()); link != "" {
				return nil, false, false, exit.Findingf("%s: is a symbolic link, and livery does not write through links; replace the link with a regular folder or file, then run %s", link, res.UpdateCmd())
			}
			fi, err := os.Lstat(id.path)
			switch {
			case errors.Is(err, syscall.ENOTDIR):
				blockedPaths[id.path] = true
				return nil, false, true, nil
			case err == nil && !fi.Mode().IsRegular(): // a folder, or a FIFO a read would block on
				blockedPaths[id.path] = true
				return nil, false, true, nil
			}
			data, err := readIn(id.path, res.linkRoots(), res.bound())
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, false, false, linkAppeared(id.path, res.linkRoots(), res.bound(), "livery",
					exit.Environmentf("%s: cannot read: %v; check the path and its permissions, then run livery again", id.path, err))
			}
			absent[id.path] = err != nil
			d, err = parseSettings(id.path, data, res.jsoncPaths[id.path])
			if err != nil {
				return nil, false, false, err
			}
			docs[id.path] = d
		}
		if id.list {
			v, err := d.listElement(id.key, id.name, kind)
			return v, v != nil, false, err
		}
		entries, err := d.Entries(id.key)
		if err != nil {
			return nil, false, false, err
		}
		v, ok = entries[id.name]
		return v, ok, false, nil
	}

	type mkey struct {
		path, key string
		list      bool
	}
	merged := map[mkey]map[string]string{}
	record := func(id entryID, sum string) {
		k := mkey{key(scope, id.path), id.key, id.list}
		if merged[k] == nil {
			merged[k] = map[string]string{}
		}
		merged[k][id.name] = sum
	}

	var actions []Action
	for _, id := range order {
		e := wanted[id]
		if !id.list {
			if _, err := lock.SumJSON(e.Value); err != nil {
				return nil, exit.Usagef("%s: the value of entry %q under %q from %s is not valid JSON (%v); fix it in the shared repository%s", id.path, id.name, id.key, e.Origin, err, personalHint(scope.Project))
			}
		}
		if id.list {
			a, err := computeItem(id, e, owned, onDisk, record, res.adopt)
			if err != nil {
				if res.collectPlanningError(err) {
					continue
				}
				return nil, err
			}
			actions = append(actions, a)
			continue
		}
		newSum, err := lock.SumJSON(e.Value)
		if err != nil {
			return nil, exit.Usagef("%s: the value of entry %q under %q from %s is not valid JSON (%v); fix it in the shared repository%s", id.path, id.name, id.key, e.Origin, err, personalHint(scope.Project))
		}
		a := Action{Path: id.path, Key: id.key, Name: id.name, New: e.Value, Origin: e.Origin}
		disk, present, blocked, err := onDisk(id, 0)
		if err != nil {
			if res.collectPlanningError(err) {
				continue
			}
			return nil, err
		}
		oldSum, isOwned := owned[id]
		st := state{Blocked: blocked, Present: present, Owned: isOwned}
		var extra []member
		if present {
			a.Old = disk
			sum, rest, err := entrySum(disk, ownKeys[entryObject{id.path, id.key}])
			if err != nil {
				return nil, exit.Findingf("%s: entry %q under %q is not valid JSON; fix the file, then run livery again", id.path, id.name, id.key)
			}
			extra = rest
			st.MatchesWanted = sum == newSum
			st.MatchesRecorded = isOwned && sum == oldSum
		}
		d := decide(true, st, res.adopt)
		a.Op, _ = d.op(SetEntry, UnsetEntry)
		a.Sum = newSum
		a.extraEntryKeys = len(extra) > 0 && (a.Op == Adopt || a.Op == EligibleToAdopt)
		if a.Op == SetEntry && len(extra) > 0 {
			a.New = withExtra(e.Value, extra)
		}
		a.Missing = !present && !blocked && isOwned
		if sum, ok := d.sum(newSum, oldSum); ok {
			record(id, sum)
		}
		actions = append(actions, a)
	}

	for id, oldSum := range owned {
		if _, ok := wanted[id]; ok {
			continue
		}
		kind := listKind(listFormats, id.path, id.key)
		disk, present, blocked, err := onDisk(id, kind)
		if err != nil {
			if res.collectPlanningError(err) {
				continue
			}
			return nil, err
		}
		st := state{Blocked: blocked, Present: present, Owned: true}
		switch {
		case !present && !blocked:
			a := Action{Path: id.path, Key: id.key, Name: id.name, List: id.list, Op: missingOp(id.list)}
			switch {
			case id.list && kind == adapter.ListObject && res.Command != "uninstall":
				// An edited object has a different identity. Keep the old ownership
				// record until it is restored so a retry still reports the drift.
				record(id, oldSum)
				actions = append(actions, a)
			case res.strictRetry != "":
				res.drift = append(res.drift, a)
			}
			continue
		case present && id.list:
			// An element has no value the user could have edited: present means it is still
			// livery's to remove.
			st.MatchesRecorded = true
		case present:
			sum, _, err := entrySum(disk, ownKeys[entryObject{id.path, id.key}])
			if err != nil {
				return nil, exit.Findingf("%s: entry %q under %q is not valid JSON; fix the file, then run livery again", id.path, id.name, id.key)
			}
			st.MatchesRecorded = sum == oldSum
		}
		if op, ok := decide(false, st, false).op(SetEntry, UnsetEntry); ok {
			actions = append(actions, Action{Path: id.path, Key: id.key, Name: id.name, List: id.list, Old: disk, Op: op})
		}
	}

	// A replacement registration in the same list could run alongside the edited
	// registration. Defer those additions until the recorded state is restored.
	blockedLists := map[entryObject]bool{}
	for _, a := range actions {
		if a.Op == MissingEntry && a.List {
			blockedLists[entryObject{a.Path, a.Key}] = true
		}
	}
	actions = slices.DeleteFunc(actions, func(a Action) bool {
		if a.Op != SetEntry || !a.List || !blockedLists[entryObject{a.Path, a.Key}] {
			return false
		}
		delete(merged[mkey{key(scope, a.Path), a.Key, true}], a.Name)
		return true
	})

	for k, entries := range merged {
		if len(entries) > 0 {
			res.Lock.Merged = append(res.Lock.Merged, lock.Merged{Path: k.path, Key: k.key, List: k.list, Entries: entries})
		}
	}

	// The old records of shared files livery created carry over while the file is there and
	// livery owns an entry in it; a file that is gone now is no longer the one livery created.
	// Execute adds the files it creates.
	var created []string
	for _, p := range old.Created {
		if path := scope.Load(p); !absent[path] {
			created = append(created, key(scope, path))
		}
	}
	res.Lock.Created = keepCreated(created, res.Lock.Merged)
	return actions, nil
}

// keepCreated returns the paths of created that merged still records an entry for.
func keepCreated(created []string, merged []lock.Merged) []string {
	var out []string
	for _, p := range created {
		if !slices.Contains(out, p) && slices.ContainsFunc(merged, func(m lock.Merged) bool { return m.Path == p }) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

type entryObject struct{ path, key string }

// entrySum checksums the owned keys of an entry and returns the other keys for updates.
func entrySum(disk json.RawMessage, keys []string) (sum string, extra []member, err error) {
	if keys != nil {
		if own, rest, isObj := splitKeys(disk, keys); isObj {
			sum, err = lock.SumJSON(compact(own))
			return sum, rest, err
		}
	}
	sum, err = lock.SumJSON(disk)
	return sum, nil, err
}

// splitKeys splits the JSON object v into its members whose key is in keys and the others,
// both in their order in v; isObj is false when v is not a JSON object.
func splitKeys(v json.RawMessage, keys []string) (own, rest []member, isObj bool) {
	members, err := parseObject(v)
	if err != nil {
		return nil, nil, false
	}
	own = []member{}
	for i, m := range members {
		if find(members, m.key) != i { // a repeated key: the last one counts
			continue
		}
		if slices.Contains(keys, m.key) {
			own = append(own, m)
		} else {
			rest = append(rest, m)
		}
	}
	return own, rest, true
}

// withExtra is the object want followed by the members of extra it does not have; want
// unchanged when it is not a JSON object.
func withExtra(want json.RawMessage, extra []member) json.RawMessage {
	members, err := parseObject(want)
	if err != nil {
		return want
	}
	for _, m := range extra {
		if find(members, m.key) < 0 {
			members = append(members, m)
		}
	}
	return compact(members)
}

// computeItem decides on one wanted list element. Absent: add it (again, when livery owned it
// and it is gone). A present unowned element enters the lock only with consent.
func computeItem(id entryID, e adapter.Entry, owned map[entryID]string,
	onDisk func(entryID, adapter.ListKind) (json.RawMessage, bool, bool, error), record func(entryID, string), adopt bool,
) (Action, error) {
	a := Action{Path: id.path, Key: id.key, Name: id.name, List: true, New: listValue(id.name), Origin: e.Origin}
	if len(e.Value) > 0 {
		a.New = []byte(id.name) // an object element: its canonical JSON
	}
	disk, present, blocked, err := onDisk(id, elementKind(a.New))
	if err != nil {
		return Action{}, err
	}
	_, isOwned := owned[id]
	sum := lock.Sum([]byte(id.name))
	// An element has no value: present means it equals what is wanted.
	st := state{Blocked: blocked, Present: present, Owned: isOwned, MatchesWanted: present, MatchesRecorded: present && isOwned}
	if present {
		a.Old = disk
	}
	d := decide(true, st, adopt)
	a.Op, _ = d.op(SetEntry, UnsetEntry)
	a.Missing = !present && !blocked && isOwned
	if a.Missing && elementKind(a.New) == adapter.ListObject {
		// A replacement hook may still be present under a different identity.
		// Keep the recorded hook absent until the user can reconcile the list.
		a.Op = MissingEntry
		record(id, sum)
		return a, nil
	}
	if s, ok := d.sum(sum, sum); ok {
		record(id, s)
	}
	return a, nil
}
