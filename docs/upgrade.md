# Livery upgrade notes

## Upgrading to the next release

- A layer's `claude/settings/<name>.json` may now carry `permissions.allow` (one MCP server's
  tools only, such as `mcp__db__*`) and `permissions.ask`, beside `deny` and `hooks`. Nothing
  to do: a layer without them installs as before. livery older than this release refuses such a
  layer (`permissions.allow is not installed`), so move every developer to this release before a
  layer ships one.

## Upgrading to 0.7.1

0.7.0 was never released: its tag points at a commit that is not on `main`, so the release
workflow refused it. Do not install `v0.7.0`; use 0.7.1.

- uninstall (and an update that drops the last MCP server) no longer deletes a shared JSON file
  livery did not create, such as the `~/.kiro/settings/mcp.json` Kiro writes itself; it keeps the
  file with the emptied key. The lock now records which of these files livery created (lock
  schema 5). A file created under 0.6.0 or older is not recorded, so it is kept too; delete it
  yourself if you want it gone.
- After a run of 0.7.1 that creates such a file, livery 0.6.0 and older cannot read the lock and
  ask you to upgrade. Do not go back to an older livery on that machine or project.
- A plain `http://` source is refused; use `https://`. ext::, fd:: and other git transports
  are refused whatever your git configuration says.
- Two exit codes changed, for scripts that check them: a local `--source` (or `source` key) path
  that does not exist now exits 2 (was 3), and a layer folder or file livery cannot read, such as
  one without read permission, now exits 3 (was 2).
- `layer_scopes` in livery.json is read strictly: a key other than `base` and `teams` (such as
  `Base`) and a key or team given twice are refused with exit 2, in `check`, `setup` and
  `update`. Run `livery check` on the shared repository before you move its CI or its team to
  0.7.1.
- A run also locks the folder of its lock (`~/.config/livery/`, or the project root), so a
  second `setup`, `update` or `uninstall` of the same install exits 3 even when it uses another
  `XDG_CACHE_HOME`.

## Upgrading to 0.5.0

`livery check` is stricter, so a shared repository's CI that runs it can fail after the upgrade
although nothing in the repository changed. Run the new binary's check on the repository first:

```sh
livery check "$BUNDLE_REPO"
```

- A credential written out in an MCP server is now a finding (`... is written out; a credential
  there must be a ${NAME} reference`). It covers `mcp/<name>.json` and the `mcpServers` block of
  a Kiro agent file: an `env` key or header named like a credential (`DB_PASSWORD`,
  `Authorization`, `X-Api-Key`), a password in the `url`, and a `url` query parameter such as
  `api_key`. A number under a password or secret key (`ADMIN_PWD: "1234"`) counts too. The
  finding names the key, never the value. Replace the value with `${NAME}` and have each
  developer set the variable. If it is not a secret, add the `secrets-allow` line the finding
  prints. See [livery check](maintainers.md#livery-check) for the full rule.
- `type`, `disabled` and `defer_loading` in a shared MCP server were already refused; the error
  now says why.

New `info` lines (an MCP server declared only in a Kiro agent file, a project install that does
not apply the personal layer) and `note` lines never change the exit code.

On developers' machines nothing installed changes: `setup` and `update` write the same files as
0.4.0. `livery import` now turns a few more header values into variables (any header named like a
credential above), so a newly imported server passes the stricter check.

## Upgrading from Git archive exports

Livery now reads tracked Git objects directly for installs and `livery check --ref`.
The first setup or update with the new binary can change installed files even if
the release tag and pinned commit stay the same:

- Tracked installable files previously omitted by `export-ignore` can now be installed.
- Files marked `export-subst` now retain literal placeholders such as `$Format:%D$`.
  Livery can rewrite a managed file that still contains the old expanded value.

Before rolling out the new binary, use it to check the pinned commit in a local
clone of the bundle and preview the changes against an existing install. Set
`PINNED_COMMIT` to the full pinned commit ID, `BUNDLE_REPO` to the local clone's
path and `PINNED_TAG` to the release tag already in use.

```sh
livery check --ref "$PINNED_COMMIT" "$BUNDLE_REPO"
livery setup --channel "$PINNED_TAG" --expect-commit "$PINNED_COMMIT" --plan
```

Run the setup command in the environment of the existing install so it uses
the saved source, harnesses and teams. For a project install, run it from the
project with `--project`. Review new paths and changes to existing files. If
the bundle relied on archive attributes, move excluded files outside the bundle
layout and commit any values that should appear in installed files. Publish
those fixes under a new tag.

For CI that validates an archive, switch to
[checking the candidate commit directly](maintainers.md#check-a-git-ref).
