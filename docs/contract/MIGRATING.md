# Contract migrations

One entry per breaking change to a surface the host or the plugin SDK owns. A break is a new major of the surface, with the old major deleted in the same release and every first-party plugin updated alongside it. There is no compatibility code: a plugin moves to the new SDK and rebuilds. See the [contract model](README.md).

Entries are newest first, keyed by surface id. Surfaces with a persisted format also state the data migration step.

## Entry template

```md
### `owner/name@N` → `owner/name@N+1` (host v0.0.0 / SDK v0.0.0)

**What broke.** One sentence naming the items removed or changed.

**Why.** One sentence on why the new shape is better.

**Before.**

    // code, manifest or JSON the old major accepted

**After.**

    // the same thing on the new major

**Plugin changes.** The steps an author takes, in order. For a persisted format: the data migration the host runs or the author's one-time step.

**First-party plugins.** The plugin PRs that moved in the same release.
```

## Entries

None yet.
