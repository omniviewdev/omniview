# TC plan v1: table columns

Evidence: `docs/ui-next/baseline/columns/` (baseline, harness, campaign, native recipe). Constraints: `docs/ui-next/optimisations.md` T-13, T-17, T-30, T-32, MNR-T1..T17, B1-B7.

## Slices (one PR each, in order)

### TC1 kit: layout model + visibility + order (no UI)
- `DataTableColumn` gains `required?: boolean` (cannot be hidden; the `id` column is required implicitly) and `resizable?: false` (opt-out; the trailing commands column and the selection column never resize).
- `DataTableProps` gains controlled `layout?: DataTableLayout` and `onLayoutChange?(next: DataTableLayout)`.
  `DataTableLayout = { readonly order?: readonly string[]; readonly hidden?: readonly string[]; readonly widths?: Readonly<Record<string, number>> }`. Widths are px including padding (the unit `width` already uses). Unknown ids are kept and ignored. A declared column that is not in `order` keeps its declared neighbour (it joins after its previous declared column), so new columns never reset a saved choice (T-17).
- `resolveColumns(columns, layout)` is pure and memoised on (columns, layout). It returns the caller's own column objects in order, and hidden ones never reach `Row` or the fit (T-17: cell called 0 times). The identity column stays first among non-utility columns, and the trailing commands column stays last.
- The sort of a hidden column: the table sorts by `sort` only if that column is visible; else the caller's `defaultSort`... decision: the kit keeps sorting by a hidden column's `sortKey` (it still has the column object), the header shows no arrow; the host may reset. Simplest and stable.
- Per-column-object caches, so a toggle or reorder does not reset work:
  - `useRowModel`: sort definition (accessor) cached per column object in a WeakMap (keeps the adaptive-sort fast path; MNR-T7).
  - `useTableFit`: `widest` keyed per column object, not per array (other columns keep their grown widths on a toggle).
  - `longestIndexes`: cached per (rows array, column object), so a toggle re-reads only the new column.
- Fix B5 regression found in baseline (fit p95 up to 9.8 ms): profile `longestIndexes`/`measureSample`; cache `text()` results per immutable row object when `rowsAreImmutable`.

### TC2 kit: resize (strategy P-B, measured)
- A resize handle per resizable header: a `<button>` (A14 Tab stop) at the header's end edge, `aria-label="Resize <header> column"`, description as the mock. Pointer drag with pointer capture; double-click fits; Left/Right ±8, Shift ±32, Enter/Home fit, Escape cancels a drag.
- One resize controller per table (not per header; T-08 pattern). During a drag it writes, once per rAF: the dragged `<col>.style.width` and the `<table>.style.width` (direct property writes; no `setProperty`, which the kit lint bans). If the dragged column is pinned, later pin offsets move: `--_pin-N` needs a custom-property write, so instead pins are planned with the drag-start widths and the pinned group's own cells are not offset-dependent for columns before the dragged one; columns after it in the pinned group get their `left` written directly (`el.style.insetInlineStart`) on header cells only? -> Decision: during a drag of a pinned column, write the offsets on the `<col>`-independent header cells only and let body pinned cells catch up at release (measured acceptable if no visible tear; otherwise one rAF React commit for pinned drags only = P-A for that case). Verify with the identity-column drag workload.
- Floors: 160 px id, 72 px flex, header text + sort affordance for fixed; cap none.
- Release: one `onLayoutChange` with the new width; the planner treats a user width as `fixed` (mock `fitSolve`). Rows: 0 renders (columns array and pins unchanged identity when pinned set unchanged).
- Uncontrolled fallback: without `onLayoutChange` the table keeps layout in its own state (resize works on every DataTable, plugin pages included).

### TC3 kit: ColumnChooser + header reorder
- `ColumnChooser` part (closed props, examples file): popover from a columns button; lists every column with a visibility switch (required: no switch), keyboard reorder (Alt+arrows via existing `useSortable`), search when > 12 columns, reset. Emits `onLayoutChange`.
- Header drag reorder: `useSortable` on header cells (inline axis), the identity and commands columns not draggable. During the drag only the dragged header moves (transform); one commit on drop. Ships only if the `co`-style workload for header drag shows 0 commits mid-drag and no frame > 20 ms.
- Hidden-columns footer note (`CollectionFooter.hiddenColumns`) stays the width-dropped note, unchanged.

### TC4 kit: field columns
- `fieldColumn<TRow>({ id, header, read: (row) => string | number | undefined, kind: 'text' | 'number', fit? })`: builds a `DataTableColumn` whose `text`, `sortKey` and `cell` share one per-row-object WeakMap memo of `read` (O(1) on repeat for immutable rows; sampling and the comparator call these for all n rows). Cell is plain text with clip. Plugin-agnostic vocabulary.

### TC5 host + runtime contract
- `ListPageDefinition` (`pages-v1`) gains `columnCatalog?: { optional: ReadonlyArray<DataTableColumn<TRow>>; defaultHidden?: readonly string[] }` (additive; `columns` keeps meaning "declared, shown by default").
  Also `fieldColumns?: (key: string) => DataTableColumn<TRow> | undefined` and `fieldKeys?: (rows) => readonly string[]` for host-offered dynamic field columns (labels/annotations in K8s). [to refine with reviewer]
- `ListPage` owns the layout per `plugin/resourceType` via an adapter `useColumnLayout(scope)`: interim `pluginData` key `table.layout.v1/<plugin>/<type>` with CAS revision and the `plugin/data/changed` event; one write per burst (debounced 300 ms, MNR-K2), 256 KiB cap; read synchronously from a host cache before first render (T-17): the cache is warmed when the plugin activates, the list waits for it like it waits for its definition (no flash). Shape matches the future `omniview.view/v1` `list` doc `columns` entry (`{id, hidden?, width?}` + order by position) so the move is a storage swap.
- `DataView.TableOf` forwards `layout`, `onLayoutChange` (and the dropped `groupStart`).
- Columns button in `WorkspaceToolbar.end`.

### TC6 Kubernetes plugin (feature/ui-next)
- `listDefinition` stops filtering `defaultHidden`; passes the catalog; `KindColumn.required` maps to `required`.
- Label and annotation field columns via `fieldColumn` reading the retained `HostRecord` through `kind.model.record(row)`, honouring `coverage.paths` and the key policy (`resourceFilters.ts`): annotations offered as presence only unless the policy allows values; hidden annotation keys never offered.
- Plugin's old `table.v1` pluginData key (if any) migrates once.

## Guards (failing test first, counts not times; DataTable.counts.test.tsx)
1. A drag of 30 steps commits 0 times and renders 0 rows; release commits once, 0 rows.
2. A hidden column's `cell` is called 0 times at mount; a toggle: 1 commit, mounted rows render once each.
3. A toggle or reorder keeps the adaptive sort path: comparator calls on the next sparse patch stay ≤ the no-toggle figure (MNR-T7).
4. A toggle leaves other columns' widths unchanged (fit memory per column).
5. `resolveColumns` returns identical array identity for an equal layout object; identity first, commands last under any order.
6. Field column `read` is called once per row object across sample + sort + cell.
7. B5 at 5,025 rows x 16 columns ≤ 8 ms (bench fit.mjs, not a unit test).
8. Keyboard resize and chooser: a11y tests (names, Tab stops, aria).
9. Probe/bench after numbers: columns.mjs cr0/cr1/cv/co/ch both engines vs `dist-base` + native wkperf pass with a resize workload.

## Open questions for review
- Pinned-column drag mid-flight offsets (TC2).
- Layout sync-before-first-render with an async pluginData read.
- Whether `fieldColumns` belongs in the runtime contract or as a plugin-side builder only (CV says field-path columns are host-record pages only).

## v2: review resolutions (`TC-columns-review.md`, Opus; all 20 findings accepted)
- Column visibility: `DataTableColumn.defaultHidden?: true`. `columnCatalog`, `fieldColumns` and `fieldKeys` are dropped. Unseen ids (not in `order`) get their default. `hidden` applies only to ids the person has seen; required ids ignore it.
- `resolveColumns` reads `order`/`hidden` only, never `widths`. It reuses the previous array when the members are `===` the same. `useRowModel` gets ALL declared columns. Row, header and fit get the resolved list.
- Resize: replan every frame (`planFit` with user widths) and write every changed `<col>` plus the table width. Pin offsets are never written during a drag; the identity drag is capped so the pinned set holds. Floors come from the header. Fixed columns only grow. Inline writes are cleared in the layout effect of the first commit after release. Escape/pointercancel restore the start width. Handles render only with `onLayoutChange`; the kit keeps no layout state of its own.
- Sortable gains an `ignore` selector so header reorder never starts on the resize handle.
- Host: scope = the `resourceType` VisualKey, else `page:<pageId>`. Store = one flat pluginData key per owner plugin, `host.table-layout.v1`, holding `{version:1, lists:{[scope]:{columns:[{id,hidden?,width?}]}}}`. Subscribed when the plugin's UI activates; read through `useSyncExternalStore`. Optimistic overlay, conflict re-apply, pagehide flush, validation, no write before the first read. Wait at most 150 ms, then show defaults read-only (documented T-17 exception).
- The host applies the sort fallback with `sortInForce(visible, chosen, default)`; the chosen sort is kept.
- Field columns come from the existing `ListFilterField kind:'keyed'` (`keys`/`read`/`keyMode`). Ids are `<fieldId>:<key>`. Hidden keys are never offered.
- `TableOf` forwards the new props, plus `groupStart`. `ListFilterBar` gains an `end` slot for the Columns button, drawn in every state.
- B5 fit regression: a separate row; profile first.
- The T-30 register entry is re-expressed as `style.width` (P-B).
