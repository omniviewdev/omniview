# Loading states: chrome first, data region only

What a person sees while a list waits for data, and what a plugin gets without writing anything.

## The rule

The chrome of a view (header, search, filters, commands, table header, footer lane) is on screen at once and never moves. Only what waits for data is a loading state. A list the person has been to shows the rows of its last read after its first paint.

## What a plugin gets by default

A list page (`ListPageV1` or `FilterListPageV1`) needs no code for any of this:

- **Chrome first.** While the source says `loading`, the host draws the header, one toolbar (the search takes a draft and the filters are unavailable but still Tab stops), the table header with the page's own columns, and eight static placeholder rows of the table's row height after 250 ms. The same toolbar element goes on when the rows arrive, with its focus and its draft; what was typed while loading is applied then.
- **Stale while revalidate.** The host keeps what a source last published as ready: its rows, whether they are the whole set, and the evidence they were read under (`ui-next/page/retained.ts`). When the person comes back and the source is `loading`, the first commit is the placeholder page above, and the earlier rows replace the placeholders one frame after it, so the cache never delays the first paint. The footer says "Refreshing…" until the source has its own rows. The rows are a view of the past: the page offers no row menu, no header command, no outlet item, no selection and no delete on them.
- **When rows are shown.** Only while the source is `loading`, the plugin's evidence does not say `unavailable` or `denied`, and its context is the pending one or the one the rows were read under. The cache is fenced by the plugin's generation and connection: a plugin that reloads leaves nothing to show, and a removed connection takes its rows. It holds at most 12 lists and 20,000 rows, in memory only, one connection's lists at a time, and keeps no source object (only the rows, `complete` and the evidence).
- **The selection column.** A page that offered selection (host delete or its own actions, which live in the footer) when it was last ready keeps that column, unavailable, while its rows load and are read again, so no header or cell moves when they arrive. The first visit of a list cannot know, and the column appears with the rows.
- **Reopening is not stale.** A source that says `loading` is loading whatever its filter evidence says. Say `loading` while a view is reopened; say `failed` for a failure, with a Retry.

What a plugin must do: report `state: { kind: 'loading' }` until it has rows, `ready` once it has them, and `refreshing` while a read runs over rows that are on screen. Give the source a stable `contextKey` (`pending` while it is being resolved). Never change a row object in place.

## Kit parts

| Part | Use |
|---|---|
| `DataView` `state: { kind: 'loading' }` | The table's loading state: strip, toolbar, header and footer lane stay, rows are placeholders. It tells the controls in its toolbar they are pending. |
| `DataTable` `pending` | The header stays and placeholder rows draw while `rows` is empty. Rows present: no placeholder. |
| `SearchField`, `ListFilterBar` | Pending automatically inside a `DataView` that loads (`pending` is only for use outside one): drawn unavailable and marked busy, still focusable; the field takes text. |
| `CollectionFooter` `withoutCount` | The footer lane without its count. A `DataView` that loads with its footer withheld draws it so, so the pane keeps its height. |

A table whose columns lead with a glyph (`lead`) has rows as tall as the glyph's tile (28 px at the default density), which the virtualizer's probe and the placeholder rows both read.

## Why not a service worker

A cache keyed by URL cannot work here on any platform. Every plugin call is a `POST` to the Wails runtime carrying a per-call id and a method name, and live rows arrive as events, so a worker cannot tell a repeated read from a new one, would replay calls that change the cluster, and would answer without the connection and epoch fencing the host applies to every read. The cache that is right has to know the connection, the page, the scope and the plugin generation, which only the host's page layer does. Separately, on Linux the page is on the `wails:` scheme and `serviceWorker.register()` throws there ("script URL whose protocol is either HTTP or HTTPS"); other platforms serve the app from another origin and were not tested.
