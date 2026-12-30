# Development disk space

`omniview-dev disk` finds and reclaims the space that Omniview development
writes: build caches, worktrees, workspaces, profiles and more. Clients use the
same commands with `--json`.

## Commands

```sh
omniview-dev disk scan                 # measure everything and save the result
omniview-dev disk status               # last result and free space now
omniview-dev disk list --tier review   # items and their IDs
omniview-dev disk prune                # dry run: shows what would go
omniview-dev disk prune --apply        # remove the safe items
omniview-dev disk prune --item ID --include-review --apply
omniview-dev disk areas                # the areas
omniview-dev disk policy               # the current policy
omniview-dev disk policy set cacheMaxBytes=50GiB autoPrune=true
```

Add `--json` for machine-readable output. `scan` and `prune` also take
`--offline` (do not ask GitHub) and `--progress` (JSON lines on stderr).

`prune` selects:

- every safe item, when there is no `--area` and no `--item`;
- the safe items of each `--area`, plus each `--item`;
- a review item only with both `--item` and `--include-review`;
- with `--auto`, only safe items of the `autoAreas`. It fails unless `autoPrune`
  is true.

`prune` scans first when the last scan is over an hour old. With `--item` it
uses the saved scan, so run `scan` first.

Exit codes: 2 usage, 3 another prune is running, 4 refused (for example
`no_snapshot` or `auto_prune_disabled`), 5 a removal failed, 7 interrupted.

## Tiers and evidence

| Tier | Meaning |
| --- | --- |
| `safe` | Nothing is lost: the data is rebuilt, or the work is merged and clean, and released where a release applies. |
| `review` | A person must choose the item by ID. |
| `keep` | Shown for its size. Never removed. |

Each item lists its `reasons`. A reason with `ok: false` keeps the item out of
`safe`. A scan is only advice. Before a removal, the tool proves the item again.
An item that changed is `skipped` and the rest continue. A worktree, workspace,
profile or other whole directory that a running process uses (working directory
or program) is not safe to remove. When the processes cannot be read, all of these
count as in use. Build cache trimming does not check processes: it relies on
keeping every entry used in the last 2 hours. omp sessions rely on their age.

A worktree or workspace with an initialized submodule is kept, because removal
would delete the local work of the submodule. A workspace with changed or
untracked files is kept too.

### Merged and released

A commit is merged when it, or the merge commit of the pull request whose head it
is, is on the default branch or on the branch of an active release channel. A
pull request merged into any other branch does not count.

It is released when that commit is in the newest `v*` tag, in the remote
`nightly` tag, or in the newest successful `feature-channel.yaml` build of an
active channel branch.

Merged work can be `safe` without a release in two cases: `requireRelease` is
false, or the repository has no release point (no `v*` tag, `nightly` tag or
channel build).

The evidence comes from GitHub (`gh`) and from the channel index at
`updates.omniview.dev`. It is saved and reused for 15 minutes. When it is
refreshed, the tool also fetches the default branch, the channel branches and the
`v*` tags from `origin`. It prunes no refs. Offline, or after a failure, the
saved evidence is used. Without saved evidence, nothing counts as safer.

## Sizes

Sizes are private bytes: what deletion gives back. They differ from `du`. APFS
clones share blocks, so a `node_modules` that `du` shows as 1 GB can free almost
nothing. A byte counts once: an item inside another item is subtracted from the
outer one.

## Policy

The file is `~/.omniview-dev/disk/policy.json`. Change it with `policy set`.
Sizes accept units such as `100GB` or `100GiB`.

| Key | Default | Meaning |
| --- | --- | --- |
| `repositories` | `~/Repos/omniviewdev` | The directory whose children are the Omniview repositories. |
| `autoPrune` | `false` | Allows automatic pruning (`prune --auto`). |
| `autoAreas` | all | Comma-separated areas that automatic pruning may touch. |
| `scanMinutes` | `60` | For clients that scan on their own: how often. |
| `lowSpaceBytes` | 250 GiB | For clients that warn on their own: the free space that triggers it. |
| `cacheMaxAgeHours` | `24` | Trim cache entries not used for this long. At least 2. |
| `cacheMaxBytes` | 100 GiB | Then trim each cache to this size, oldest first. |
| `worktreeIdleHours` | `24` | How long a finished worktree must be untouched. |
| `requireRelease` | `true` | Merged work stays in review until a release tag has it. |
| `sessionMaxAgeDays` | `30` | Offer idle omp sessions for review. |
| `areas` | none | Extra places, as a JSON array. |

## Add an area

For a plain directory, add it to the policy. No code is needed:

```sh
omniview-dev disk policy set 'areas=[{"id":"scratch","title":"Scratch builds","glob":"~/scratch/*/out","tier":"review","idleHours":48}]'
```

`glob` is absolute or starts with `~/`. Each match is one item. Use `safe` only
for data that a tool rebuilds without help. `areas` replaces the whole list. All
these places appear in the `custom` area. A match that contains a match with a
stricter tier is refused. When two areas list the same path, the stricter tier
wins.

When a place needs its own evidence or removal steps, write a `Provider` in
`internal/devdisk` and add it to `Providers()` in `engine.go`. `Prune` must prove
the item again and return `ErrChanged` when the proof no longer holds.

## Files

`~/.omniview-dev/disk` holds the policy, the last scan (`snapshot.json`), the
size and pull request caches, and `history.jsonl`, one line per applied outcome.
