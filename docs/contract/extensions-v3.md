# The next plugin API: names, limits and the order it lands in

**Status.** Decided: two steps, each with a release of its own (Joshua, Jan 1, 2027). Proposed: everything else here. Nothing of it is built, and no name is final until Joshua says so. Today a plugin adds to other pages with `extension.ts` and `extensions.v2.json` ([`extensions.md`](extensions.md)), and that holds until the step below that replaces it. A pull request that builds a part of this takes its words from here, or changes them here first.

## What it is

A plugin has one file, `plugin.ts`. What it adds stands under what it adds to, in the same words wherever it stands, and the window says its own bars and cards in those words too. This example is shortened from a real plugin:

```ts
const pools = on(nodePool, {
  detail: {
    tabs: { capacity: { title: 'Capacity', reads: [nodeClaim, node], view: () => import('./views/Capacity') } },
    cards: { limits: { title: 'Limits', opens: 'nodepools', view: () => import('./views/Limits') } },
  },
  menu: { limits: { title: 'Set limits', command: setLimits } },
});

export default definePlugin({ adds: [pools] });
```

The build reads the file as data and never runs it.

## The rules of a name

1. **Group, then noun.** `detail.tabs`, `list.columns`, `bars.status`. The group carries the context, so the name stays short.
2. **The key is the id.** There is no second name, and no version in a name. An id is unique where it stands: two types that share no object may both have a card `limits`.
3. **One word for one job.** `value` answers once, `watch` answers again and again, `run` does, `view` is a component. In step 1, code stands at those words alone, and everything else is data. `values`, one answer for many rows, is kept for a later addition.
4. **Another thing is named by its handle, an import, never by a string.** So a misspelt type or command does not compile. What the plugin has itself (a tab, a sidebar entry, a page) is named by its key, and the build checks a key where it is written as data.
5. **At most two words.** `definePlugin`, `useObject`. A third word means that a group is missing.
6. **What does not work yet is not in the types.** A new power arrives as an addition and breaks nobody.

## The names of step 1

What a plugin says:

| Group | Names | What it holds |
| --- | --- | --- |
| The plugin | `definePlugin`: `types`, `adds`, `commands`, `bars` | The id, name and version stay in `plugin.yaml` |
| A target | `resource`, `connection`, `every` | A type of object, the connections of a plugin, every type but connections. A plugin names the facts of its own types that others may read |
| An addition | `on(target, …)`: `when`, `list`, `detail`, `menu`, `sidebar` | `sidebar` is for a connection alone (and waits for V2, below), and `list` is for every type except a connection |
| `list` | `columns` | A column from a label or a link (`from`) |
| `detail` | `tabs`, `cards` | A tab has a `view`. A card has a `view`, or a `value` that the host draws as words. `reads` names the types that are read through links |
| `menu` | one of `command`, `run`, `opens`; `in` is `row`, `page`, `terminal` | |
| `sidebar` | `view` | An entry on the connections of the plugin that owns them |
| `bars` | `top`, `status`, each with an optional `watch` and at most one of `command`, `opens`, `view` | What an item shows now: `text`, `count`, `icon`, `tone`, `tip`, `busy` |
| Commands | `command`, `action` | Code in the window, or an action of the plugin's backend. Code can have an `ask`, the question that the host puts first. An action has its own plan, and the host asks from that |

Every item takes `title`, `icon`, `when` and `order`. `when` is data, so the host decides before it reads any code: `labels`, `facts`, `linked`, `serves`. Every member must hold. What is not known yet does not hold, except for `linked`.

What running code is given:

| Where | Names |
| --- | --- |
| Any code: `ctx` | `signal`, `target`, `open`, `copy`, `data.get`, `data.linked` |
| A view | `useCtx`, `useObject`, `useObjects`, `useLinked`, `useTitle`, `useParams` |
| A read | `state` is `ready`, `stale`, `loading`, `not-shared`, `denied`, `gone` or `failed`, and only the first two have a `value`. `partial` says why a value is not all there is. What is not known is never shown as none |

## Two steps, one format each

One major at a time holds here as everywhere ([`README.md`](README.md), "How changes work"): `extensions.v3.json` lands on `main` in the change that deletes `extensions.v2.json`, never beside it.

| | Step 1 | Step 2 |
| --- | --- | --- |
| Moves | What plugins add to other pages: tabs, cards, menus, columns, sidebar entries, bar items | A plugin's own pages, lists, panels, settings and search |
| File | `extension.ts` becomes `plugin.ts` | `entry.ts` goes, and its pages move into `plugin.ts` |
| Format | `extensions.v3.json` replaces v2 | Additions to v3 for what `plugin.ts` gains; `host/ui-contribution` breaks |
| The shape | Above | Not designed yet |

Before step 1, the window becomes the first user of the model while plugins still speak v2. Each such change lands on `main` by itself and changes nothing for a plugin.

**What step 1 breaks.** The majors of `host/extension-manifest`, `host/ui-extensions` and `host/extension-roles` move. A plugin that has `extensions.v2.json` is refused as a whole until it is updated, its pages too. A plugin that only has pages is not touched by step 1, and is by step 2.

## The limits of the first v3 document

A bound of the whole document, a new import path of a module and a larger module each need a new document ([`extensions.md`](extensions.md)). So they would be set once, for both steps.

| Bound | v2 | v3 | Why |
| --- | --- | --- | --- |
| Size of the document | 256 KiB | 1 MiB | Pages, settings and search join in step 2 |
| Members of one object | 64 | 512 | Room. The build writes flat lists, so a plugin's own object is rarely this large |
| Items of one list | 1024 | 1024 | The list to watch: made-up data for 47 types, each with a list, a page and nine columns, gave 799 |
| Nested containers | 16 | 32 | Room, for the same reason |
| Size of one module | 1 MiB | 4 MiB | A view brings what it imports |
| Imports of a module | A view: `react`, two of its runtimes, `@omniviewdev/kit`, `@omniviewdev/runtime/ui/v2`. Other code: the last of these | Those, `@omniviewdev/kit/cells` and `@omniviewdev/runtime/plugin`, which is the path of this API | A path cannot be added later |

These are estimates from today's plugins, not measurements of a v3 document. Measure the largest plugin before the format lands.

## What an older v3 host does

The promise of [`extensions.md`](extensions.md) holds: a host never refuses an installed plugin for what it does not know.

| It does not know | It does |
| --- | --- |
| A group | Leaves out its items, and lists them |
| A member or a word of an item | Leaves out that item, and what opens, runs or stands under it, and lists them |
| A test in the `when` of an addition | Leaves out that addition, and lists it |
| A member of the document | Ignores it and lists it, so such a member may only add |

Listing is enough for all but one kind of addition: a guard, a rule that stops or warns before a change. Left out, it would let through the change it is there to stop. So a host that cannot read a part of a guard says so at the change, and blocks the change where the guard says to block. Where it cannot read which changes the guard covers, it blocks every one of that kind on the type. No guard is in step 1, but the first v3 host has to know this much of them.

## What waits for Joshua

| # | Question | Proposed answer | Needed before |
| --- | --- | --- | --- |
| V1 | Are these names final? | Yes, once read. After step 1 is released, a rename breaks every plugin again | Step 1 is released |
| V2 | May a plugin add to the sidebar, the connection menu and the terminal menu of another plugin where its owner declared no point? A28 says no today: a contributor binds only to a point that the owner declares ([`decisions.md`](../ui-next/decisions.md)) | Yes, and a person can switch each addition off. Until it is decided, A28 holds | The change that gives a connection its additions |
| V3 | Do plugins keep settings pages of their own? A31 says yes, and holds until it is changed | Look at it again with step 2. Step 1 only moves their types to another path | Step 2 |
