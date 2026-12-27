# KIT-NEST: `DataTable` learns to nest

Goal: one `nest` property on the kit `DataTable`; without it nothing changes.
Worktree: `~/Repos/omniviewdev/worktrees/kit-table-nest`. Branch: `feat/kit-table-nest`.

## Behaviour

The semantics and costs are in the type comment of `DataTableNest`. The one rule of the scroll position is the comment on `heldTop` in `useNestView.ts`.

## Numbers

Flat table, 50,550 rows, one leaf replaced every 100 ms, p50, 8 rounds interleaved, load 29 to 70: WebKit 7.0 ms before and after, Chromium 7.0 ms before and after. The nest, every row open: WebKit 3.0 ms, Chromium 3.3 ms. Scroll frames and opening a group: `bench/table/nest.mjs`.

Entry bundle of the `ui-next` build: +12,193 B (gzip +4,337). The build has no table chunk; the nested parts are not loaded on demand.

## Not verified

The native WKWebView app, a real trackpad, touch or scrollbar drag, a screen reader, right-to-left, compact density, the seam.

## Dev tools

`bench/table/nest.mjs` with `bench/table/nest/` (see `bench/table/README.md`).
