# `ui-next/shell/core/context/`: the page context model

What the person is looking at, as plain functions over data: one reader of the tab on screen, one per-tab store of what a page says it is focused on and what is selected in it, and one deriver of a bounded, serialisable record of the page on screen (`PageContextV1`). Pure TypeScript: no React, no DOM, no timer, no plugin host (`purity.test.ts` reads every source file). The window's wiring (the memoised value of the page on screen, the connection resolver, `usePageContext`) is `ui-next/plugins/host/context.ts`; this folder is what it stands on.

## The record is a hint, not authority

A page writes part of it (its focus), and plugin code runs in the same JavaScript realm as the host. Nothing may treat the record as proof of what the person is looking at, or as a target: an action is always checked against the host's own state. The record holds no row, log or terminal text, only labels: a record's display name, a resource's name, the tab's title and its crumbs.

## The parts

| File | What it is |
| --- | --- |
| `active.ts` | `activePageOf(state, before?)`: the tab on screen, its visit, its location and the tab. The same object while those are the same objects, so a reader is told nothing by a change of another tab. |
| `store.ts` | `createTabContextStore()`: `TabParts` (`focus`, `selection`) for each open tab. Never saved: a restored tab has none. An equal `set` notifies nobody. A tab that leaves the strip loses its parts; a tab that is not open, or a store that is not attached, holds none. Views V8 adds hover, time and variables here. |
| `derive.ts` | `derivePageContext(input, before)`: bounds the input, chooses what the page's kind may hold, measures the record, and answers `before` for an input that changes no member. |
| `admit.ts` | Where data enters: own data members read once, no getter, no inherited member, no iterator; lists looked at only up to their bound. Used by the store and the deriver. |
| `types.ts`, `limits.ts` | The record and its bounds (`PAGE_CONTEXT_LIMITS`). |

## What a page kind may hold

| Page kind | `subject` | `focus` | `selection` |
| --- | --- | --- | --- |
| `list`, `filter-list` | type | yes | yes |
| `detail` | resource | yes | no |
| `overview` | connection | yes | no |
| `custom` | none | yes | no |
| `graph` | resource | yes | no |
| `extension-view` | connection | no | no |
| `host` | none | no | no |

A member the kind does not hold is dropped; so is a subject of another arm. The panel (`tool`, and its subject when the shown session names a resource or a connection) is held for every kind. The deriver chooses by the page's kind, a fact the host knows. It never chooses by a plugin, a resource type or a resource key.

## The bounds

Applied where data enters, so what is held is already within them.

- Title 120 UTF-16 units, at most 8 crumbs (the first 8) of 80, a label 120. A cut never splits a surrogate pair.
- At most 20 selection subjects (the first 20 places of the list); the count stays whole. A selection needs a whole count of at least the subjects it holds, and a count of nothing and no subject is no selection.
- At most 2 scope dimensions of at most 16 values; the texts are at most 120. A text over the bound is left out, never cut: a cut value would name another one. A dimension that chose nothing stays, since a choice of nothing is not a choice of everything.
- An identifier (plugin, contribution, connection) is at most 512 units. A longer one gives no record rather than a cut one that names another thing.
- A subject has to have a `subjectKey` (Go would accept it), and its text alone has to fit the record: a subject of more UTF-16 units than 8,192 is refused before any text is made of it.
- The record is at most 8 KiB of UTF-8 JSON. Over it, members go in this order until it fits: the selection's subjects from the end (the count stays), the panel's subject, the focus, the subject. What the person is on matters more than what they selected. A record that does not fit without all four is `undefined`.

## Who writes and who reads

- Pages write the focus through `usePageContext().setFocus` (the page's own tab, never the active one), and the list writes its selection. Both go through `TabContextStore.set`.
- The host reads: `derivePageContext` is pulled by `ui-next/plugins/host/context.ts`; nothing here pushes. Every recompute is caused by a change of a store, never by a clock.

## Cost

`context.bench.ts` derives the record of a list page with 20 selected subjects, on a change and on none. Run by hand with `pnpm exec vitest bench --config vitest.bench.config.ts ui-next/shell/core/context`. Numbers are only taken from the 2-CPU container; from anywhere else they are "Not recorded". A no-change call makes no record and copies no subject (a counting test).
