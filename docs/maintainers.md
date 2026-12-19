# For maintainers of a shared repository

You keep the git repository that everyone who uses it installs from. To start one from a setup
that already works, read [onboarding.md](onboarding.md) first; this page is the reference for what
the repository holds and how you check and release it. After the first release onboarding.md
goes on with [your own machine](onboarding.md#switch-your-own-machine), [telling the team](onboarding.md#tell-the-team),
[later changes](onboarding.md#change-something-later), [release rules](onboarding.md#release-rules) and
[CI](onboarding.md#ci). To cut a release of livery itself, see
[release.md](release.md).

## Layout of the shared repository

A shared repository is a git repository with this layout. [livery-example](https://github.com/Pnakoryn/livery-example)
is a small one you can copy.

```text
livery.json                  # {"schema": 1}
base/
  skills/<name>/SKILL.md     # Agent Skills, with any files beside it
  instructions/<name>.md     # always-on or file-scoped guidance
  mcp/<name>.json            # one MCP server per file
  prerequisites/<name>.json  # content developers get elsewhere; doctor checks it, nothing is installed
  kiro/                      # files only Kiro understands
  claude/agents/             # Claude Code subagents, copied as they are
  claude/hooks/              # scripts for Claude Code hooks, copied as they are
  claude/settings/<name>.json  # Claude Code hooks and permission rules, merged into settings.json
teams/<team>/                # same shape as base/
```

The repository is dedicated to livery (its own `vX.Y.Z` tags): files outside `livery.json`,
`base/` and `teams/` are ignored on install. Files and folders starting with `.` in a layer are
not ignored: a `.DS_Store` inside a skill folder (`base/skills/<name>/.DS_Store`) is installed with
the skill, and `livery check` reports a binary one as `finding  secrets: ...: binary file, not
scanned`. The fix is to remove it (and list `.DS_Store` in the shared repository's `.gitignore`),
or to add the `secrets-allow` line the finding prints. A `.DS_Store` directly in `base/` belongs
to no item: it is not installed, but `check` reports it the same way.

- `livery.json` declares schema 1 and can include [compatibility metadata](#bundle-compatibility)
  and [supported team combinations](#supported-team-combinations).
- Names follow two rules. An MCP server (`mcp/<name>.json`) matches
  `^[A-Za-z0-9][A-Za-z0-9._-]*$` (`awslabs.core-mcp-server`, `My_Server`); the name is the JSON key
  in every harness, unchanged. Everything else (skills, instructions, teams) matches
  `^[a-z0-9][a-z0-9-]*$`.
- An instruction is a Markdown file. The frontmatter is optional and has two keys: `description`
  and `globs`. With `globs` (a list of file patterns) the instruction applies to matching files
  only; without it, it is always on. opencode has no file patterns: there an instruction with
  `globs` applies to every file, and `setup`, `update` and `check` say so with a `note` or `info`
  line. `description` is read but not used by any adapter yet.

  ```markdown
  ---
  description: Go style
  globs: ["**/*.go"]
  ---

  Use the standard library first. Wrap errors with context.
  ```

  What each harness gets, and so when the instruction is loaded:

  | Frontmatter | Kiro `steering/<name>.md` | Claude Code `rules/<name>.md` | opencode |
  | --- | --- | --- | --- |
  | no `globs` | `inclusion: always`: every turn | no frontmatter: every turn | every turn |
  | `globs` | `inclusion: fileMatch` and `fileMatchPattern`: for matching files | `paths:` list: for matching files | every turn (`note`) |

  `description` is not written for any harness. A rule that loads only when it looks relevant
  (Kiro `inclusion: auto`) or when referenced (`inclusion: manual`) has no portable form:
  `livery import` keeps it as a Kiro-only file in `kiro/steering/` and says so. To share it with
  every harness, choose always-on (no `globs`, which costs context every turn) or `globs` (loaded
  for matching files).
- An MCP file describes one server and uses only these five keys: `command`, `args`, `env`, `url`,
  `headers`. Exactly one of `command` and `url` is required. Never write a secret into it; write
  `${VAR}` and each person sets the variable (livery prints a `note` for a variable that is not
  set, see [developers.md](developers.md#variables-of-mcp-servers)). `livery check` reports a
  credential written out in a server, see [livery check](#livery-check).

  ```json
  {"command": "github-mcp", "args": ["stdio"], "env": {"GITHUB_TOKEN": "${GITHUB_TOKEN}"}}
  ```

  Three harness keys are refused on purpose, with the reason in the error:
  - `type`: the transport comes from the server's fields, `command` for stdio and `url` for
    HTTP. livery writes each harness's own form (`stdio`/`http` for Claude Code, `local`/`remote`
    for opencode). A transport that can only be named, such as SSE (deprecated by the MCP
    specification), is out of scope.
  - `disabled` (and opencode's `enabled`): whether a server is on is each developer's choice.
    livery keeps that key as theirs and never reports a change to it as an edit, so a layer
    cannot set it. Stage a server by not shipping it yet, or by committing it to the default
    branch before you tag a release, so only developers on the [`next` channel](#releases-and-channels)
    get it.
  - `defer_loading`: none of the harnesses livery installs for reads it.
- `kiro/` holds native Kiro files in `steering/`, `agents/`, `hooks/` and `workflows/`; they are
  copied to the same place below the Kiro folder. Other paths there are refused. An MCP server
  declared inside a Kiro agent file (its `mcpServers` block) reaches Kiro only. To give every
  harness the server, ship it as `mcp/<name>.json` in the same layer as well. `livery check`
  prints an `info  mcp servers:` line for an agent server that only Kiro gets while the bundle
  supports another harness (see [bundle compatibility](#bundle-compatibility)).
- `claude/` holds three things for Claude Code; other paths there are refused. Native files for
  opencode are not supported yet.
  - `agents/`: subagents, one Markdown file with frontmatter each, subfolders allowed. They are
    copied byte for byte to `agents/` below the Claude Code folder, and livery does not check
    their frontmatter.
  - `hooks/`: scripts a hook runs, copied byte for byte (and executable when the file is) to
    `hooks/` below the Claude Code folder.
  - `settings/<name>.json`: permission rules and hooks, merged into `settings.json` (in the
    Claude Code folder, or `.claude/settings.json` in a project). One file per concern
    (`guard.json`, `deny-secrets.json`) so that layers combine by file name. Only
    `permissions.allow`, `permissions.ask`, `permissions.deny` and `hooks` are accepted; livery
    owns exactly the elements it adds and leaves everything else in `settings.json` as it is.

    ```json
    {
      "permissions": {
        "deny": ["Read(./.env)", "Read(~/.ssh/**)"],
        "allow": ["mcp__db__list_tables", "mcp__db__run_query"],
        "ask": ["mcp__db__*"]
      },
      "hooks": {
        "PreToolUse": [
          {"matcher": "Bash", "hooks": [
            {"type": "command", "command": "$HOME/.claude/hooks/guard.sh", "timeout": 5, "onFailure": "block"}
          ]}
        ]
      }
    }
    ```

    An `allow` rule approves a tool on every developer's machine, so a layer may only allow the
    tools of one named MCP server: `mcp__<server>__*` for all of them, `mcp__<server>__<tool>` for
    one, or a glob over tool names (`mcp__db__get_*`). Any other `allow` rule (`Bash(*)`,
    `mcp__*`, the bare `mcp__db`, a rule with parentheses) is refused: a finding in `livery
    check`, exit 2 in `setup` and `update`. `ask` and `deny` take any rule. livery does not check
    that the server is one a layer ships: the rule approves whatever server a developer has by
    that name. Claude Code joins server and tool names with `__`, so a glob such as `mcp__db__*`
    may also match a server whose own name starts with `db__`; avoid `__` in server names. Claude Code checks deny rules first, then ask, then
    allow, whatever file they come from, so a base `deny` beats a team `allow`.

    Every string of `permissions.allow`, `permissions.ask` and `permissions.deny` is one element,
    and every matcher group of an event is one element of that event's array. Elements are told apart by their content (for a group, the
    JSON with sorted keys), not by position or layout. A matching unowned rule or group stays
    the developer's unless that run uses `--adopt`. Uninstall can remove elements that livery
    added or adopted.
    An element has no value a developer could "edit": a group changed by hand is a different
    group (or rule), so the next `update` adds the team's again beside it. To change a team's hook
    or decline its grant, change it in the shared repository, or replace the file by the same name
    in the personal layer.

    A hook that guards something (a `PreToolUse` or `PermissionRequest` command or http hook)
    should set `"onFailure": "block"`: otherwise a hook that crashes, cannot start or times out
    lets the tool call go ahead. That needs Claude Code 2.1.295 or later. `livery check`, `setup`
    and `update` print a `note` for such a hook without it.

    `livery doctor` checks the hooks livery installed: a `finding` when the script a hook runs
    does not exist (the first word of its command, or the argument after `bash`, `node` and the
    like, with `$HOME`, `~`, `$CLAUDE_PROJECT_DIR` and `$CLAUDE_CONFIG_DIR` expanded; a command
    it cannot resolve is not checked), and an `info` when a hook of the developer's own runs the
    same script, which then runs twice.
- To pre-approve some of an MCP server's tools in Kiro, give a Kiro agent a `permissions` block in
  its `kiro/agents/<name>.json`. The grant applies while that agent is used, and livery installs
  and updates the agent file like any other:

  ```json
  {
    "name": "db-reader",
    "tools": ["@db"],
    "permissions": {"rules": [{"capability": "mcp", "match": ["db/list_tables", "db/run_query"], "effect": "allow"}]}
  }
  ```

  livery does not write machine-wide grants. Kiro keeps those in one file,
  `~/.kiro/settings/permissions.yaml`, which Kiro itself rewrites when a developer chooses "Always
  allow". A layer cannot ship that file or entries in it.
- Teams: `teams/<team>/` has the same shape as `base/`. Developers choose them with `--team`; see
  [developers.md](developers.md#teams) for how layers combine and what a clash is.

## Prerequisites

A layer cannot hold a link (`livery check` reports one, and `setup` refuses it), so content that a
developer's machine holds as a link into a separately cloned repository, such as a vendor's skill
collection installed by its own installer, has no place in the shared repository as a link.
Declare it as a prerequisite instead. livery never installs, changes or removes it; `livery
doctor` tells each developer whether they have it.

`teams/web/prerequisites/vendor-skills.json`:

```json
{
  "path": "~/.kiro/skills/vendor-skills",
  "upstream": "https://example.com/vendor/skills.git",
  "commit": "4f1c2e9a0b7d3c6e8f5a2b1c0d9e8f7a6b5c4d3e"
}
```

- `path` is where the content must be, a folder or a file: `~/<path>` below the home directory,
  or a relative path below the project root (checked only by `livery doctor --project`; a
  machine `doctor` says so as `info`). `~` is the home directory itself, also when a harness
  folder is moved with `KIRO_HOME` or `CLAUDE_CONFIG_DIR`. It may be a link; livery reads
  through it and never writes there.
- `upstream` says where it comes from, in the words a developer needs: a git address, or the name
  of the installer.
- `commit` is optional: the full commit ID the git checkout holding `path` must be at.

`livery doctor` (and `livery doctor --project`) checks each prerequisite of the installed release:

```console
ok       prerequisite vendor-skills: ~/.kiro/skills/vendor-skills is at 4f1c2e9a0b7d (from https://example.com/vendor/skills.git)
finding  prerequisite vendor-skills: ~/.kiro/skills/vendor-skills is missing -> get it from https://example.com/vendor/skills.git at commit 4f1c2e9a… so that ~/.kiro/skills/vendor-skills exists, then run livery doctor
finding  prerequisite vendor-skills: ~/.kiro/skills/vendor-skills is at 9b8a7c6d5e4f, the release expects 4f1c2e9a0b7d (from ...) -> git -C ... fetch, then ... checkout 4f1c2e9a…, then run livery doctor
```

- What `doctor` verifies: that `path` exists and, with `commit`, that the git checkout holding it
  (for a file or a link, the one holding what it points to) is at that commit. A pinned `path`
  that is not in a checkout of its own is a finding: a checkout that holds the home directory
  or the project root (a dotfiles repository, the project itself) does not count. When git
  refuses the checkout (a repository another user owns, see `safe.directory`; a broken
  `.git/config`), the finding gives git's reason. A missing, unreadable or off-pin prerequisite
  makes `doctor` exit 1.
- What it does not verify: the content itself (files changed in the checkout but not committed
  pass), and nothing is fetched, so it cannot tell whether `upstream` has a newer commit.
  `livery doctor --offline` does not check prerequisites.
- `livery check` validates the file; `livery list` shows it; `setup` and `update` write nothing
  for it.
- Two teams may declare the same prerequisite (identical files). The same name with a different
  `path`, `upstream` or `commit` in two teams is a clash, like any other item.

## Bundle compatibility

A manifest can declare a minimum Livery release and restrict its install targets.

```json
{
  "schema": 1,
  "min_livery": "1.2.3",
  "supported_scopes": ["project"],
  "supported_harnesses": ["claude", "opencode"]
}
```

- `min_livery` is a numeric release version, with an optional leading `v`. Use the first
  Livery release that both understands the metadata and supports the features your bundle uses.
  A build from source counts as the release tag it was built after: `make build` one commit past
  `v1.2.3` gives `1.2.3-1-g<commit>` and satisfies `1.2.3`, and so does a `-dirty` build. A build
  with no release tag behind it (`0.0.0-dev`, a bare commit, a Go pseudo-version) cannot satisfy a
  declared minimum; the error says so and how to build from a tag.
- `supported_scopes` lists `machine` (the default install scope) and/or `project` (`--project`).
- `layer_scopes` limits a layer to one scope. Without it, `base/` and every team install in both
  scopes, so a project install also commits a copy of `base/` that the machine install already
  has. `base` and the teams are listed apart (a team may be named `base`); a layer that is not
  listed installs in every supported scope:

  ```json
  {
    "schema": 1,
    "supported_scopes": ["machine", "project"],
    "layer_scopes": {"base": ["machine"], "teams": {"web-app": ["project"]}}
  }
  ```

  Here a machine install gets `base/` and the teams not limited to projects; a project install
  gets only its selected teams. Selecting a team at the other scope is refused with exit 2
  (`--team: team "web-app" installs only in a project`), and so is an update whose saved
  teams a new release moved to the other scope. A project install that would get no layer at all
  (base kept to machines and no team selected) is refused too. Each scope's list must be within
  `supported_scopes`, and `livery check` renders each scope with only the layers that install
  there: clashes are checked within a scope, and a `team_combinations` entry whose teams never
  share a scope is a finding; its team overlap and one-harness server lines also look at one
  scope at a time. A layer listed for both scopes is installed twice by design, once
  per scope; the scopes stay independent (see [developers.md](developers.md#machine-and-project)).
  The keys are exact and appear once: `Base` or a team listed twice is refused. When base
  installs only in the other scope, `setup`, `update` and `doctor` say so: on a machine always,
  in a project while the machine has no livery install from the same shared repository.
- `supported_harnesses` lists harness names accepted by `livery setup --harness`. Every selected
  harness must be in the list. Setup uses its usual selection rules, so pass `--harness` explicitly
  if automatic discovery selects an unsupported harness.

Each field is optional. Omit a list to allow all values, or give it at least one distinct entry.
A manifest with only `{"schema": 1}` continues to work. `livery check` validates the fields and
checks its own Livery version against the minimum. Setup and update check the version and
selected targets before changing the install.

Older Livery binaries reject the new keys. Upgrade the team's clients and CI to a release
that understands them before adding the fields to the default branch (`next`) or publishing
a new tag (`stable`). During the rollout, users who still need the old binary can stay on a
compatible bundle tag using `livery setup --channel <previous-tag> --expect-commit <commit>`.

Pilot the bundle with the actual versions of each supported harness and repeat the live smoke
tests before release. The harness list declares which products the bundle supports. The live
tests verify that the installed versions load and use the bundle as intended.

## Releases and channels

A release is a `vX.Y.Z` tag on the shared repository. Configure protected release tags on your Git
host to prevent updates and deletions. Publish changes under new tags and share the full commit ID
with developers who pin a release or automate installs. When the resolved commit differs from an
explicit pin or from the current lock for that source and tag, livery reports the mismatch and
stops. Developers follow a **channel**:

| Channel | They get |
| --- | --- |
| `stable` (default) | the newest `vX.Y.Z` tag |
| `next` | the newest commit on the default branch |
| `vX.Y.Z` | exactly that release |

A release tag is exactly `vX.Y.Z`. A pre-release or build tag (`v1.2.0-rc1`, `v1.2.0+build`), a
tag without the `v` and one with a leading zero are not releases: `stable` skips them, and they
are refused as a channel with a message that names the tag and why. A lock names a finished,
fixed release, so there is no release-candidate channel. To let a few colleagues try a
candidate, have them use `next` before you tag, or tag the candidate commit `vX.Y.Z` in a
disposable mirror (see the release candidate checks below). This is stricter than livery's own
version, where a build after a tag counts as that release (see `min_livery` above).

Run the [release candidate checks](#release-candidate-ci) before you publish the tag.

## livery check

`livery check [DIR]` (DIR defaults to `.`) tests the working tree before you tag a release. It
checks `livery.json`, loads the base and every team, renders them for each supported harness, and scans
every file for secrets. It reads the working tree, untracked files included, not only what git tracks. It
reports every symbolic link and other non-regular file in `livery.json`, `base/` and `teams/`,
because `livery setup` refuses a shared repository that holds one. It reads only and exits 1 with
`N finding(s)` when a line says `finding`.

```console
$ livery check team-setup
ok       manifest: livery.json
ok       layer base: 7 items
ok       layer team:api: 1 items
ok       layer team:clash: 1 items
ok       layer team:web: 2 items
ok       render kiro: base and 3 teams render
ok       render claude: base and 3 teams render
ok       render opencode: base and 3 teams render
info     render opencode: instruction go applies to every file (opencode has no file patterns)
info     render opencode: instruction css applies to every file (opencode has no file patterns)
ok       secrets: 13 files scanned
```

- If `livery.json` is missing, `check` stops with one finding that names `livery doctor`; the
  other checks do not run. A malformed `livery.json` is a finding too, and the other checks still
  run.
- Notes from an adapter about the rendered setup show up as `info render <harness>: ...` lines;
  they do not make the check fail.
- The secret scan uses the rule set of gitleaks 8.30.1 and catches common token formats, not every
  secret. A repository's CI may run gitleaks itself as well. The secret itself is never printed.
- That rule set misses a credential with no known format, such as a long hex token after `Bearer`
  or a free-form password. So `check` also reads every MCP server, in `mcp/<name>.json` and in
  the `mcpServers` block of a Kiro agent file (`kiro/agents/<name>.json`; a Markdown agent is not
  read), and reports a credential written out where a `${NAME}` reference belongs:
  - an `env` key or header name that names a credential: `Authorization`,
    `Proxy-Authorization`, `Cookie`, a name containing `token`, `secret`, `passw` or
    `credential`, or a name with the word `key`, `apikey`, `auth` or `pwd` (any case; words are
    separated by anything but a letter or digit, so `API_KEY` and `X-Auth-Token` count and
    `KEYBOARD` and `GIT_AUTHOR_NAME` do not);
  - a password in the `url` (`https://user:pass@host`);
  - a `url` query parameter with such a name (`?api_key=...`).

  A value (the url password included) that holds a `${NAME}` reference (`Bearer ${API_TOKEN}`,
  `https://u:${PASS}@host`), is empty, or is `true` or `false` passes. An integer passes too
  (`TOKEN_TTL: "3600"`), except under a key that names a password or secret (`passw`, `pwd`,
  `secret`), where it may be a PIN. Every other key (`AWS_REGION`, `Accept`) and a `url` without
  a password pass. The finding names the file and the key (`mcpServers.db.env.DB_PASSWORD`), never
  the value, and is accepted by a `secrets-allow` line like any other; its fingerprint is derived
  from the file and the key, so it stays valid when the value changes. A credential the scan
  above already reports (a known token format, also after `Bearer`) gets only the scan's finding,
  so one `secrets-allow` line accepts it.
- If the scan reports something that is not a secret, add one line `<path> <fingerprint>` to
  `secrets-allow` at the repository root (the path is relative to it and slash-separated; the
  fingerprint is the 12 characters the finding shows; `#` starts a comment line). A line that
  matches nothing is reported as `info`.
- A file that is not text (it holds a NUL byte) cannot be scanned. It is reported as a finding
  `<path>: binary file, not scanned`, so that unscanned content is never reported as clean. A
  binary file that is not a secret (an image, say) is accepted by listing it in `secrets-allow` as
  above; the fingerprint is derived from its path. `livery import` applies the same rule and names
  the line to add. There is no size limit: large text files are scanned in full.

### Supported team combinations

List the teams you support installing together in the optional `team_combinations` field of
`livery.json`.

```json
{
  "schema": 1,
  "team_combinations": [["api", "web"], ["api", "mobile", "ops"]]
}
```

Each entry must contain at least two distinct team names from `teams/`. List each combination
once, in any team order. `livery check` and `livery check --ref` combine the base with each declared
set and render it for every supported harness. A merge or render conflict is a finding that names
the owners.
Teams that define the same item also produce an informational overlap line, so mutually exclusive
teams can pass validation. Setup and update still accept explicit team selections and apply their
usual conflict rules. The list constrains what `check` renders, not what can be installed: when a
developer selects two or more teams that are none of the declared combinations, `setup` and
`update` install them and print one `note` saying `check` has not checked them together. A
repository that declares no combinations gets no such note.

Older Livery versions reject the new manifest key. Upgrade the binaries used by developers and CI
before publishing a bundle with this field.

## Check a Git ref

`livery check --ref REF [DIR]` resolves a commit, branch or tag in a local Git repository and
prints the full commit ID and Livery version. For example, run `livery check --ref HEAD .`
after committing the changes. Check and install read the same Git tree and use the exact
committed bytes and executable bits for `livery.json`, `base/` and `teams/`. Check also reads
a root `secrets-allow` file if present. The command uses the local object database and
removes its temporary files when it finishes.

Livery ignores Git export attributes from every source, including committed `.gitattributes`
and local `info/attributes`. Files marked `export-ignore` in the bundle layout are included,
and `$Format:…$` placeholders remain literal. Keep unpublished files outside the bundle
layout and commit any values that need to appear in an installed file. Run `livery check .`
separately to scan the entire working tree, including unpublished and ignored files.
If Git identifies a scan finding on an ignored path, Livery prints one hint about validating the
committed candidate with `--ref`.

When your CI switches to a Livery binary that reads raw Git objects, replace any
step that validates a `git archive` of the bundle with
`livery check --ref "$CANDIDATE_COMMIT" .` from the bundle repository after fetching
the full candidate commit. An archive can hide tracked files and expand placeholders,
so its contents can differ from what Livery installs. Use the same pinned Livery
binary for the check and the install exercise below. See the [upgrade notes](upgrade.md)
for how to preview changes to an existing pinned install.

## Release candidate CI

Run this Bash step in the **bundle repository**, after fetching the candidate commit and
release tags. Use a pinned Livery binary and install `git`, `jq` and the harness versions your
bundle supports. Set `CANDIDATE_COMMIT` to the full commit ID supplied by CI, `CANDIDATE_TAG`
to the intended new release tag and `PREVIOUS_TAG` to the last published release. On a first
release leave `PREVIOUS_TAG` unset. Set `BUNDLE_SMOKE` to the absolute path of your bundle's
live harness test script. Archive `bundle-validation.log` with the job results.

The check reads the candidate commit's tracked Git objects directly. The step stages the
release tag in a disposable mirror so setup can select it with `--channel` and verify that
it resolves to the same commit with `--expect-commit`. Publish the release tag only after
the step passes, using the recorded commit ID.

```bash
set -euo pipefail
exec </dev/null
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
log="$PWD/bundle-validation.log"
bundle="$scratch/bundle.git"
livery=$(command -v livery)
git clone --mirror --no-local . "$bundle"
candidate=$(git -C "$bundle" rev-parse --verify "${CANDIDATE_COMMIT}^{commit}")
test "$candidate" = "$CANDIDATE_COMMIT"
git -C "$bundle" -c tag.gpgSign=false tag "$CANDIDATE_TAG" "$candidate"

"$livery" version | tee "$log"
printf 'candidate %s %s\n' "$CANDIDATE_TAG" "$candidate" | tee -a "$log"
# Isolate Git configuration for the check and installs.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
(
  export HOME="$scratch/check-home" XDG_CONFIG_HOME="$scratch/check-home/.config"
  mkdir -p "$HOME"
  "$livery" check --ref "$candidate" "$bundle"
) | tee -a "$log"

for scope in machine project; do (
  export HOME="$scratch/$scope/home"
  export XDG_CONFIG_HOME="$HOME/.config" XDG_CACHE_HOME="$HOME/.cache"
  export XDG_STATE_HOME="$HOME/.local/state" XDG_DATA_HOME="$HOME/.local/share"
  unset KIRO_HOME CLAUDE_CONFIG_DIR
  mkdir -p "$HOME" "$scratch/$scope/work"
  cd "$scratch/$scope/work"

  flags=()
  lock="$XDG_CONFIG_HOME/livery/lock.json"
  settings="$HOME/.claude.json"
  if [[ "$scope" == project ]]; then
    git init -q -b main
    flags=(--project)
    lock=".livery/lock.json"
    settings=".mcp.json"
  fi

  # Use a server name reserved for this test in both bundle versions.
  printf '%s\n' '{"mcpServers":{"ci-personal":{"type":"stdio","command":"true","args":[]}}}' > "$settings"
  assert_personal() {
    jq -e '.mcpServers["ci-personal"] == {"type":"stdio","command":"true","args":[]}' "$settings"
  }
  setup=("$livery" setup "${flags[@]}" --strict --source "$bundle"
         --harness claude --harness kiro --harness opencode --team "")
  if [[ -n "${PREVIOUS_TAG:-}" ]]; then
    previous=$(git -C "$bundle" rev-parse --verify "refs/tags/${PREVIOUS_TAG}^{commit}")
    test "$previous" != "$candidate"
    "${setup[@]}" --channel "$PREVIOUS_TAG" --expect-commit "$previous"
    jq -e --arg commit "$previous" '.commit == $commit and .partial != true' "$lock"
    assert_personal
  fi

  "${setup[@]}" --channel "$CANDIDATE_TAG" --expect-commit "$candidate"
  jq -e --arg commit "$candidate" '.commit == $commit and .partial != true' "$lock"
  assert_personal
  if [[ "$scope" == project ]]; then
    "$livery" doctor --project --offline
  else
    "$livery" doctor
  fi

  "$BUNDLE_SMOKE" "$scope" "$candidate"
  "$livery" uninstall "${flags[@]}"
  test ! -e "$lock"
  assert_personal
); done
```

Set the scope loop and the harness and team flags to the combinations your bundle ships. Repeat the job for each
supported combination, including a run without `PREVIOUS_TAG` to exercise a fresh candidate
install. Extend the preservation assertion to settings your bundle merges, such as a user's
Claude Code hooks or deny rules. With `PREVIOUS_TAG` set, the second setup upgrades the existing
install by changing its saved pin.

Keep the live smoke script in the bundle repository. It runs in the scratch working directory
with the test home and receives the scope and full candidate commit. Have it record harness
versions, start each supported harness, and assert that it discovers the expected skills and
instructions, accepts MCP configuration, and runs bundle hooks against harmless fixtures where
applicable. Use the bundle's own fixtures and test credentials for any external dependencies.
A failed live check should fail the release job.

## CI

In the shared repository, check every change:

```yaml
# CI step
- run: livery check .
```

In a project that installs from it (`--project`), check that the committed setup is intact:

```yaml
# CI step
- run: livery doctor --project --offline
```

The check reads the committed lock and the working tree. It exits 1 if the lock is missing
or invalid, or if an owned file, JSON entry or list element is missing or changed. The
verification step needs only the livery binary and the project checkout. Older locks without
executable bits get an informational message. Run `livery update --project` and commit the
refreshed lock to enable mode checks. Run `livery doctor --project` for source reachability
and release availability.

## What you trust

The shared repository can install MCP servers, hooks and scripts, and the harness runs them as the
developer. Developers read `livery setup --source <address> --plan` before the first install and
`livery update --plan` whenever the shared repository changes hands. `--plan` shows the change; it does not
sandbox what the harness runs later.

In a project (`--project`) the shared repository writes into the repository's harness folders. The source is
chosen by whoever committed `.livery/config.json`, so in a repository you do not own, read
`livery update --project --plan` first.

livery refuses a source address with credentials in it (`https://token@host/...`,
`https://user:password@host/...`, `ssh://user:password@host/...`) and does not print it: such an
address would be saved in `config.json` and `lock.json` and, in a project, committed. `setup` saves
nothing and exits 2; `update` exits 2 and `doctor` reports a finding for a config that has one.
Use an SSH address (`git@host:team/setup.git`) or a git credential helper instead.
