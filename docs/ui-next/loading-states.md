# Loading states: chrome first, data region only

What a person sees while a list or a region waits for data, and what a plugin gets without writing anything.

## The rule

The chrome of a view (header, search, filters, commands, table header, footer) is on screen at once and never moves. Only what waits for data is a loading state. A view the person has been to shows the rows of its last read while the new read runs.

## What a plugin gets by default

A list page (`ListPageV1` or `FilterListPageV1`) needs no code for any of this:

- **Chrome first.** While the source says `loading`, the host draws the header, the search lane and the filters (unavailable, still Tab stops), the table header with the page's own columns, and eight static placeholder rows of the real row height after 250 ms. The same boxes stand there when the rows arrive.
- **Stale while revalidate.** The host keeps the rows a source last published as ready, per plugin connection and page (`ui-next/page/retained.ts`). When the person comes back and the source is `loading`, the page draws those rows with the footer saying "Refreshing…" until the source has its own rows. While they are shown the page offers no row action, no delete and no refresh: they are a view of the past. The cache is in memory only, holds at most 12 lists and 20,000 rows, holds one connection's lists at a time, and keeps only a source that was ready, with rows, and (for a filter list) authorised.
- **Reopening is not stale.** A source that says `loading` is loading whatever its filter evidence says. Say `loading` while a view is reopened; say `failed` only for a failure.

What a plugin must do: report `state: { kind: 'loading' }` until it has rows, `ready` once it has them, and keep `refreshing` true while a read runs over rows that are on screen. Give the source a stable `contextKey`. Never change a row object in place.

## Kit parts

| Part | Use |
|---|---|
| `DataTable` `loading` | The header stays and placeholder rows draw while `rows` is empty. Rows present: no placeholder. |
| `DataView` `state: { kind: 'loading' }` | The table's loading state inside the view: strip, toolbar, header and footer stay. Render the toolbar in every state. |
| `SearchField` `pending` | The field keeps its place and takes no text while there is nothing to search. |
| `ListFilterBar` `pending` | The Filter command and the pinned fields keep their place, unavailable, and open no panel. |
| `LoadingRegion` | Any other region that waits for data: placeholder bars on the first load (`state="loading"`), the earlier content marked busy while it refreshes (`"refreshing"`), the content (`"ready"`). Only the data goes inside it. |

Each has examples in the kit's parts page (`DataView` Loading, `LoadingRegion` Loading, Refreshing, Ready, Walkthrough).

## Why not a service worker

The data does not travel over HTTP fetches a worker could cache. Every plugin call is a `POST` to the Wails runtime (`wails://localhost/wails/runtime`, a custom scheme) with a per-call id, and live rows arrive as events: a `fetch` handler cannot tell a repeated read from a new one, and a cached answer to a call that changes the cluster would be wrong. Browsers do not register service workers on custom schemes. The cache that helps is the one that knows what a list is (connection, page, scope), which the host page layer does; it is bounded, cleared when the connection changes, and never persisted.
