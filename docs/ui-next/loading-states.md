# Loading states: chrome first, data region only

What a person sees while a list waits for data, and what a plugin gets without writing anything.

## The rule

The chrome of a view (header, search, filters, commands, table header, footer lane) is on screen at once and never moves. Only what waits for data is a loading state. A refresh keeps the rows on screen and says so in the footer.

## What a plugin gets by default

A list page (`ListPageV1` or `FilterListPageV1`) needs no code for any of this:

- **Chrome first.** While the source says `loading`, the host draws the header, one toolbar (the search takes a draft and the filters are unavailable but still Tab stops), the table header with the page's own columns, and eight static placeholder rows of the table's row height after 250 ms. The same toolbar element goes on when the rows arrive, with its focus and its draft; what was typed while loading is applied then.
- **The selection column.** A page that offers selection (host Delete or its own actions, which live in the footer) says so ahead of its data with `selection: 'rows'` on the list page entry (`ListPageV1.selection`, `FilterListPageV1.selection`): the host draws the column, unavailable, from the first frame and while the rows load or are read again, so no header or cell moves when they arrive. A page that says nothing is read as before: the host keeps the column only from what the page offered when it was last ready, a fact it holds per list (`ui-next/page/offered.ts`: plugin, generation, connection, page and scope; 48 lists, in memory, never rows), and a first visit then gets the column with the rows. The memory wins over the declaration, because it says what this connection offered. Declare it only for a page that offers selection to the connections it is read in: a page that declares it and offers none when it is ready loses the column then.
- **The column plan.** The table takes the key of its list from the host and keeps ONE plan for as long as it is drawn (`DataTableProps.planKey`): it opens on the widths the rows of that list had the last time it was drawn (numbers only, 48 lists, in memory; `TableFit/planMemory.ts`), or on a first visit on the floors the columns declare (72 px of text for a flexible column, 160 for the identity), and what the rows measure is kept for the next visit, not applied to the table on screen. So the columns do not move when the rows arrive; a first visit shows the floors, the next one shows the fit. A table without a key follows its rows as before. The scroll region reserves its scrollbar's gutter, so the columns do not move by its width when the rows grow past the region.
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

## Why not a service worker, and why not a UI row cache

**Service worker.** A cache keyed by URL cannot work here on any platform. Every plugin call is a `POST` to the Wails runtime carrying a per-call id and a method name, and live rows arrive as events, so a worker cannot tell a repeated read from a new one, would replay calls that change the cluster, and would answer without the connection and epoch fencing the host applies to every read. Separately, on Linux the page is on the `wails:` scheme and `serviceWorker.register()` throws there ("script URL whose protocol is either HTTP or HTTPS"); other platforms serve the app from another origin and were not tested.

**A host cache of each list's last rows** (stale while revalidate in the page layer) was built and measured on the homelab cluster (208 pods, native WebKit, 16 runs; the numbers are in `status/view-loading.md`). It did not help: the first paint is the same, the rows came 20 to 60 ms earlier, and the page settled 45 to 210 ms later because the fresh rows replace the old ones. It also needed fencing by plugin generation and connection, an evidence gate (the Kubernetes plugin's filter evidence changes its key on every read, so rows may only be shown while it has received nothing), and a rule that no command or menu acts on rows from the past. A revisit is already served twice over: the plugin's informers keep the data warm, so a read answers in about 300 ms, and the host keeps the last five pages mounted (a keep-alive page comes back as it was). It was removed.

**When to revisit it.** If a plugin's revisit read takes more than about 1 s (a backend with no warm informer, a cluster reached over a slow link), a row cache in the page layer is worth building again from the measurements above; the work is the three things listed there, not the cache itself.
