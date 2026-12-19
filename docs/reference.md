# Reference

## Words

One name per thing, in the docs, the help and the messages.

- **shared repository**: the git repository that holds the setup. No other name.
- **source**: the address of the shared repository: the `--source` flag and the `source` key of the
  config. Nothing else. livery fetches it only over `https`, `ssh` or `git`, or from a folder or
  `file://` address; any other transport (`http`, `ext::`, `fd::`) is refused.
- **release**: a tag `vX.Y.Z` of the shared repository. **channel**: `stable` (newest release),
  `next` (newest commit) or one release tag.
- **harness**: the coding-agent program (Kiro, Claude Code, opencode).
- **layer**: `base`, one team, or your personal folder. **team**: an optional named layer in
  `teams/<name>/`.
- **item**: one skill, instruction, MCP server, or harness-only file. Two items are the same when
  kind and name match (and the harness, for a harness-only file).
- **entry**: one key livery owns in a JSON file the harness also writes.
- **lock**: the record of the installed release and of every file and entry livery owns.

## Commands

`livery --help` lists the commands and `livery <command> --help` the flags and examples of one.

| Command | What it does |
| --- | --- |
| `setup` | create or change the config, then install |
| `update` | install or update the shared setup from the shared repository at the configured source |
| `uninstall` | remove what livery installed and you did not change; keep the config |
| `import` | write a harness folder into a shared repository folder; never commits |
| `list` | show the teams and items a shared repository offers, or with `--installed` what is installed |
| `check` | validate and scan a shared repository working tree or Git export (`--ref REF`) |
| `doctor` | one line per check, exit 1 on a finding. Use `--offline` to verify saved selections and owned content against the installed lock |
| `version` | print the version |

Run `livery doctor --offline` to verify a machine install, or add `--project` to verify
a project checkout. Both checks are read-only and work without the source, a source cache,
Git, or harness binaries. Plain `livery doctor` still checks the source for updates; it also
reports an owned file that was deleted as a finding (`missing`), in both scopes, beside the
`update: changes pending` line for the update that restores it.

Machine verification compares the saved source, channel, optional `expectCommit`, harness
selection, and ordered team list with the machine lock. It checks owned file contents, owned
settings fields, and list elements, including hooks. Use the same harness-home environment
variables as during installation. A harness directory may be a symlink, as during setup.
It also checks the executable bit of each owned file (on a machine, whether any execute bit is
set; in a project, the owner bit git records): a changed bit is a finding. A machine lock
written by livery 0.5.0 or older records no modes; doctor reports them as unverified until
`livery update` records them.

If machine verification finds drift, back up your edits before restoring files or settings.
Keep edits you want to carry forward in the personal layer. When the source is available,
use `livery update --plan` to review the intended changes before applying them. If the lock
needs rebuilding, prefer a matching backup. With a fresh lock, review matching unowned content
before using `livery setup --adopt` to take ownership.

`livery doctor --project --offline` validates `.livery/config.json` and checks its source,
channel, optional `expectCommit`, harness selection, and ordered team list against
`.livery/lock.json`. If they disagree, restore the matching config from Git or run
`livery update --project --strict` and commit the config, lock, and installed changes.
The check works in a clean clone without the source, a source cache, Git, or harness binaries.

The lock in the working tree provides the baseline for owned file contents, the owner execute
bit tracked by Git, owned fields of JSON map entries, and list membership. A modified list
element appears as missing or modified because its value identifies it. Identical files and
entries kept as user-owned during installation are outside this baseline, so changes to them
are invisible to offline doctor. Use `setup` or `update` with `--adopt` to take ownership of
matches explicitly. Uninstall can remove adopted content.

With older supported locks, offline doctor reports any owned files whose executable mode is
unverified. Use `livery update --project` to record the modes, then commit the updated lock.

Most commands take `--plan` (show the change, write nothing) and `--project` (work on the project
around the working directory, not the machine). Other flags: `setup` takes `--source`,
`--channel`, `--expect-commit`, `--harness`, `--team`, and `--project-root=git|cwd` for the
first install with `--project`; `list` takes `--source`, `--channel`,
`--installed`; `setup` and `update` take `--adopt` and `--strict`; `import`
takes `--from`, `--into`, `--team`, `--only`. See [developers.md](developers.md) for developers'
use and [maintainers.md](maintainers.md) for `check`.

Use `livery setup --strict` or `livery update --strict` for coordinated installs. Preflight
reports conflicting destinations, missing owned files and map entries, missing or modified
owned list elements, changed executable bits, and local edits that would be kept.
It exits 1 on findings before writing installed files, shared settings, config, or the lock.
Strict preflight accepts owned content that already matches the incoming release, even if
`livery doctor --project --offline` reports it as modified against the previous lock.
On a successful apply, Livery keeps that content in place, retains ownership, and records
the incoming checksum in the lock alongside the other release changes.
Matching unowned content can stay in place, and `--adopt` can take ownership of it. Add
`--plan` to see the proposed changes alongside the findings.

Strict mode checks conditions detected before applying changes. A failure during execution can
still leave changes on disk, and the recovery lock records the work completed so far. A lock
with `"partial": true` records skipped changes or an interrupted apply. Its tag and commit
alone cannot verify a complete release install. Offline verification reports such a
lock as a finding. Older locks without this field may predate partial install reporting.

An edited object in a settings list, such as a hook registration, has a different identity.
An ordinary update keeps the recorded object in the lock and defers adding registrations to
the affected list while that object is missing. Restore the recorded settings and rerun the
update to clear the finding. Unrelated changes still apply.

`livery import` reads a harness folder on this machine (or, with `--project`, in the project) and
writes its skills, instructions, MCP servers and harness-only files (Kiro's folders, Claude Code
subagents) as new files into a shared repository folder. It
never commits, and a skills folder that cannot be read is reported as a `skip` line
while the import continues. `--from` can be repeated only with `--project`. The steps are in
[onboarding.md](onboarding.md).

## Files livery writes

| What | Where |
| --- | --- |
| Configuration | `~/.config/livery/config.json` |
| Lock (the installed release, the files and the JSON entries livery owns) | `~/.config/livery/lock.json` |
| Personal layer | `~/.config/livery/personal/` |
| Project configuration and lock | `<project>/.livery/config.json`, `<project>/.livery/lock.json` (commit them) |
| Cache | `~/.cache/livery/` |

Setup saves `--expect-commit` as the optional `expectCommit` configuration key for an exact release
channel. The saved ID is checked against the source before applying the release.

`XDG_CONFIG_HOME` and `XDG_CACHE_HOME` move them when set to an absolute path. Deleting the cache
is safe: the next run that fetches (`setup`, `update`, `list`, `doctor`) fetches the shared
repository again. `livery list --installed` never fetches: it exits 3 when the installed release is
not in the cache; run `livery update` first.

Only one `setup`, `update` or `uninstall` writes at a time: each run locks the cache's `run.lock`
and the folder of its lock (`~/.config/livery/`, or the project root). A second run exits 3
naming the locked path; `--plan`, `list` and `doctor` take no lock. Runs with different
`XDG_CACHE_HOME` folders still exclude each other when they write the same lock (not on the first
setup of a machine, before its config folder exists). A run whose config another run saved anew
between reading it and taking the lock exits 3 and names the command to run again.

## Paths per harness

On the machine:

| | Kiro | Claude Code | opencode |
| --- | --- | --- | --- |
| Skills | `~/.kiro/skills/<name>/` | `~/.claude/skills/<name>/` | `~/.config/opencode/skills/<name>/` |
| Instructions | `~/.kiro/steering/<name>.md` | `~/.claude/rules/<name>.md` | `~/.config/opencode/livery/instructions/<name>.md`, plus one element of `instructions` in the opencode config (`opencode.json`, or `opencode.jsonc` when that file exists) that points at that folder |
| MCP servers | `mcpServers` in `~/.kiro/settings/mcp.json` | `mcpServers` in `~/.claude.json` | `mcp.servers` in `~/.config/opencode/opencode.json`, or in `opencode.jsonc` there when that file exists |
| Harness-only files | `kiro/<dir>/<path>` to `~/.kiro/<dir>/<path>` (`<dir>`: `steering`, `agents`, `hooks`, `workflows`) | Claude Code subagents and hook scripts: `claude/agents/<path>` and `claude/hooks/<path>` to `~/.claude/<dir>/<path>`; `claude/settings/<name>.json` merged into `permissions.allow` (one MCP server's tools only), `permissions.ask`, `permissions.deny` and `hooks.<Event>` of `~/.claude/settings.json` | not supported |
| Moves the folder | `KIRO_HOME` | `CLAUDE_CONFIG_DIR` | `XDG_CONFIG_HOME` |

In a project (`<project>` is the project root):

| | Kiro | Claude Code | opencode |
| --- | --- | --- | --- |
| Skills | `<project>/.kiro/skills/<name>/` | `<project>/.claude/skills/<name>/` | `<project>/.opencode/skills/<name>/` |
| Instructions | `<project>/.kiro/steering/<name>.md` | `<project>/.claude/rules/<name>.md` | `<project>/.opencode/livery/instructions/<name>.md`, plus the element `.opencode/livery/instructions/*.md` in `instructions` |
| MCP servers | `mcpServers` in `<project>/.kiro/settings/mcp.json` | `mcpServers` in `<project>/.mcp.json` | `mcp.servers` in the project's opencode config |
| Harness-only files | `kiro/<dir>/<path>` to `<project>/.kiro/<dir>/<path>` | Claude Code subagents and hook scripts: `claude/agents/<path>` and `claude/hooks/<path>` to `<project>/.claude/<dir>/<path>`; `claude/settings/<name>.json` merged into `<project>/.claude/settings.json` | not supported |

In a project `KIRO_HOME`, `CLAUDE_CONFIG_DIR` and `XDG_CONFIG_HOME` are ignored. The opencode
config is the first that exists of `<project>/opencode.jsonc`, `<project>/opencode.json`,
`<project>/.opencode/opencode.jsonc`, `<project>/.opencode/opencode.json`; without one, livery
creates `<project>/opencode.json`.

On a machine, livery uses an existing `opencode.jsonc` in the opencode folder; without one it
uses `opencode.json`.

In both scopes, livery accepts line comments, block comments and trailing commas in
`opencode.jsonc`. Edits preserve comments and unrelated settings, and malformed JSONC stops
the run with exit 1. On uninstall, livery removes its managed entries and keeps the existing
JSONC file, including any `instructions` array and `mcp.servers` object that become empty.
Files named `opencode.json` require strict JSON.

When the last entry livery owns in a strict JSON file is removed and the file holds nothing else,
livery deletes the file only if it created it (the file did not exist when livery set its first
entry; the lock records this). A file that was already there, such as the
`{"mcpServers": {}}` Kiro writes itself, stays with the emptied key. Locks written by livery
0.6.0 and older do not record this, so such a file is kept.

With `CLAUDE_CONFIG_DIR` set, the MCP servers go to `.claude.json` inside that folder. A relative
value is taken from your home directory. livery changes only the entries it owns inside the JSON
files. In a strict JSON file indented with two spaces, every byte outside the entries livery owns
stays as it was. A strict JSON file in another layout (tabs, four spaces, one line) is re-indented
to two spaces on the first change and keeps the same values outside the managed entries.

Symbolic links: a link is never followed, except that on a machine the harness folder itself
(`~/.kiro`, `~/.claude`, `~/.config/opencode`) may be a link. In a project no link at all is
followed. A linked file is `kept, yours`; see [developers.md](developers.md#symbolic-links).

Limits of the opencode adapter:

- opencode has no file patterns for instructions: an instruction with `globs` applies to every file
  there, and `setup` and `update` print a `note` line for each.
- opencode has no default values for variables: `${NAME}` becomes `{env:NAME}`, `${NAME:-x}` is an
  error.
- Native files for opencode are not supported yet.
- livery targets OpenCode V2 and writes servers under `mcp.servers`. OpenCode 2.4.4 was verified
  to load livery's instruction glob and MCP entries from an edited JSONC config.
  `livery import` reads servers under `mcp.servers` or directly under `mcp`.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | ok |
| 1 | a finding: a failed `doctor` check, a hand-edited file, a clash, a shared repository without a release |
| 2 | bad input: a flag, the config, or the content of the shared repository; a release tag that does not exist; an invalid channel name; a source that is a folder path that does not exist; the message names it |
| 3 | something missing in the environment; the message names it and the fix |

## What livery does not do

- No Kiro powers.
- No `try` command to run a harness against another release.
- No `diff` command; `--plan` shows the diff.
- No `--force`.
- No tests on macOS: the macOS binaries are built and CI vets the macOS build (it compiles), but
  neither the tests nor the binaries have been run on a Mac.
- No Windows binary, and so no project scope on Windows. Use WSL. A Kiro IDE that runs on Windows
  itself reads the Windows-side folder, which livery inside WSL does not write. This is not
  verified on a Windows machine.

## Words in the output

Almost every line of `setup`, `update`, `uninstall`, `import`, `list`, `doctor` and `check` starts
with a word of the table below. A second table lists other lines that need explaining; the first
line of a run (`livery setup: ...`), `project:`, `next steps:` and the sentences after them say what
they mean themselves. `livery <command> --plan` prints the same lines and writes nothing.

| Word | Meaning |
| --- | --- |
| `write` | a file that is created or changed |
| `remove` | a file livery owns that is deleted |
| `set` | an entry (or a list element) that is added or changed in a JSON file the harness also writes |
| `unset` | an entry that is removed from such a file |
| `adopt` | with `--adopt`, a matching unowned file, entry or list element is added to the lock without rewriting it. Future updates and uninstall can remove it |
| `kept, yours` | existing unowned content stays yours. Matches are marked eligible for `--adopt`. To replace differing content, rename or remove yours, then run `update` |
| `edited by you` | (in `--plan` and `list`) a file or entry livery owns that you changed |
| `left, edited by you` | (`uninstall`) an owned file you changed is left in place; (`setup`, `update`) the file or entry you changed is no longer in the release, so it stays and is yours now. Delete it to remove it |
| `edited` | (after a run) the same, with the steps to take the team's version or keep yours; the run exits 1. `doctor` and `list --installed` use the word as a check or state |
| `note` | something to know, no finding: a variable that is not set, a newer release, an instruction opencode cannot limit to files, a partial import |
| `saved` | the config file was written |
| `config` | (`setup --plan`) the config that would be saved |
| `done` | the run is over, with the number of changes applied |
| `plan` | (`--plan`) nothing was written; run the same command without `--plan` |
| `kept` | (`uninstall`) the config or the personal layer stays |
| `mode` | only the executable bit of a file changes |
| `skip` | (`import`) something not taken, with the reason on the line |
| `same` | (`import`) the file exists with the same content, or the item is identical in several harnesses and imported once |
| `var` | (`import`) a variable each developer sets before starting the harness |
| `ok` | (`doctor`, `check`) the check passed |
| `info` | (`doctor`, `check`) something to know; the exit code stays 0 |
| `finding` | (`doctor`, `check`, `import`) the check failed; exit 1. Most lines name the fix after `->`, some name it in the message itself |

Lines that do not start with a word of the table:

| Line starts with | Meaning |
| --- | --- |
| `to go back:` | the command that returns to the previous release, with its full commit ID |
| `fixed on <release>:` | (`update`, `setup`) your channel is one release, so `update` installs nothing newer; the line names the command that follows releases again |
| `left out:` | (`import`) how many items were not imported because livery installed them |
| `full diff:` | (`setup` in a terminal) the command that prints the full diff, asked before `Apply?` |

`up to date` is printed alone when nothing changes. `list --installed` adds a state after the
layer of an item: `edited`, `kept, yours`, `missing` (deleted from disk) or `pending` (the next
`update` would change it).
