# Livery upgrade notes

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
