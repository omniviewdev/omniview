**Verdict:** the strategy holds up: P-B drag writes, a layout owned by the host, and per-object caches. The plan is not ready to build as written, though. Four P1 gaps would break it: the memo key, the row-model input, the catalog shape and the storage key. Several more hit pins, floors, the release step and the first render. I read code and docs only and ran nothing: no builds, tests, benches or probes.

## Findings

1. **P1: `resolveColumns` memo keyed on the layout object re-renders every row on a width change.**
   - Evidence: TC1 says "memoised on (columns, layout)". Every `onLayoutChange` is a new object, and so is every pluginData snapshot after `plugin/data/changed`, even when this scope is unchanged. `Row` is `memo` and compares `columns` (`Row.tsx`).
   - Result: every release, every ±8 px key press and every echo or remote write re-renders all mounted rows in every window. That is 28 rows / 434 cells, about 3–4 ms each time (campaign `cv`), and it breaks TC2's "0 rows" claim.
   - Change: build the visible list from `order` and `hidden` only, never `widths`. Return the previous array when the result is the same columns, element by element (`===`). Guard: a width-only change, or a new layout object with equal content, renders 0 rows.

2. **P1: `useRowModel` must take all declared columns.**
   - Evidence: TanStack `_createSortedRowModel` drops sort ids missing from `columns` (`availableSorting` filter, with a dev warning). Its memo deps are only `[sorting, preSortedRowModel]` (`table-core/dist/features/row-sorting/createSortedRowModel.js`).
   - Result: hide the sorted column and the order looks unchanged, then silently falls back to source order on the next live patch. That contradicts TC1's own decision.
   - Change: only `Row`, `TableHeader`, `TableBody` and the fit get the resolved list; `useRowModel` gets the full list. A toggle or reorder then never touches the row model. Guard: hide the sorted column, apply a sparse patch, order is unchanged.

3. **P1: `columnCatalog { optional, defaultHidden }` breaks host lookups and the declared order.**
   - Evidence: `ListPage.tsx:519` `keptSort(definition.columns…)` and `:526` `sortInForce(definition.columns…)` reject optional columns (`sortsBy`). Pressing sort on a shown optional column does nothing, and a kept sort is lost.
   - Two arrays have no single declared order, so "joins after its previous declared column" is undefined for optional columns.
   - Concatenating the arrays moves a commands column off the end, but trailing detection needs it last (`DataTable.tsx:52`).
   - `optional` and `defaultHidden` overlap.
   - Change: one ordered `columns` list plus a kit `DataTableColumn.defaultHidden?: true`. This matches the mock's `defaultHidden`, maps 1:1 to K8s `KindColumn.defaultHidden`, and also covers PL fact columns and contributor defaults. Drop `columnCatalog`. On an older host the cost is extra visible columns, not a failure.

4. **P1: the pluginData key format makes every write fail.**
   - Evidence: `backend/pkg/plugin/data/controller.go:164,245,251` read `key+".json"` and write a temp file in `filepath.Dir(key)` with no `MkdirAll`. The key `table.layout.v1/<plugin>/<type>` needs folders that never exist.
   - The type is a VisualKey such as `type:kubernetes/k8s:/pods` (`pages-v1/index.d.ts:447`, `keys.ts:21`). `:` is invalid on Windows, and the key can be up to 1,024 bytes, past the 255-byte file name limit.
   - Change: one flat key per owner plugin, `host.table-layout.v1`, holding `{version:1, lists:{[scope]:{columns:[{id,hidden?,width?}]}}}`. This is PL's `lists` shape plus `width`, with the scope inside the JSON.

5. **P2: visibility of columns the person has not seen is undefined.**
   - Evidence: a `hidden` list cannot record "shown on purpose". The mock's `columnState` (`core.js:1934-1936`) appends new ids, keeps default-hidden columns that are new to the saved order hidden, and ignores `hidden` for required columns.
   - Change: a column absent from `order` is unseen and gets its default. `hidden` applies only to seen ids, and required ids ignore it. Moves cannot pass the identity or the commands column. The commands column is not listed in the chooser.
   - Choose neighbour-join (plan) or append (mock) and record the choice as a deviation from the mock.
   - Guards: a plugin adds a default-hidden column after a save and it stays hidden; it adds a default-shown one and it appears in its declared place.

6. **P2: TC2's drag writes differ from the measured P-B and from the mock.**
   - Evidence: the prototype (`proto/resize.ts:185-193`) re-runs `planFit(withUserWidths…)` every frame and writes every changed `<col>`. The mock re-solves on every move (`core.js:2721`).
   - Writing only the dragged `<col>` and the table width leaves a gap or overflow during the drag, then the other columns jump at release.
   - Change: every frame, run `planFit` with the drag width as a `user` input that keeps its kind (the fork's flag; turning it into `fixed` unpins the identity). Write each changed `<col>.style.width` plus `<table>.style.width`. Apply pins, offsets, `end` and cover at release.

7. **P2: the resize floors let cells overflow.**
   - Evidence: only `.cell[data-ov-flexible]` clips (`DataTable.module.css:82`); `.head` never clips.
   - A fixed column narrowed toward its header width (Status 157 px) spills its content into the next cell. A flex or id column narrowed under its header text spills its header.
   - Change: floor = max(kind floor, header floor from `fitInputs` including insets, `SORT_AFFORDANCE` and the handle). Fixed columns may only grow, because clipping them needs a per-cell attribute, which means a row re-render.

8. **P2: nobody removes the inline drag writes after release.**
   - Evidence: an inline `width` beats `var(--_width)`, and React never removes style keys it did not set. The prototype cleans up only when the plan changes. A parent that saves asynchronously, or ignores an equal layout, leaves a stale width for good or flashes the old one back.
   - Change: clear the inline writes in the layout effect of the first commit after release, unconditionally. A controlled parent must apply `onLayoutChange` into React state synchronously. Escape and `pointercancel` restore the start width and emit nothing. Guard: after a release and then a container resize, no `<col>` has an inline width.

9. **P2: uncontrolled resize on every DataTable is a behaviour change through the shared kit.**
   - Plugin tables, detail sections and the AWS plugin gain a resize button per resizable column, each a Tab stop (rule 19). Their state is lost when DataView switches between ready and empty/no-match, because `DataView.tsx:123` and `:177` are different `TableOf` elements.
   - The mock puts handles on managed tables only, and between TC2 and TC5 resize would ship unsaved.
   - Change: render handles only when `onLayoutChange` is given; `layout` alone is read-only; the kit keeps no layout state of its own.

10. **P2: the Columns button never reaches K8s lists.**
    - Evidence: `ListPage.tsx:710` skips `WorkspaceToolbar` for `compact` lists, and the filter-list path passes `compact` (`:457`) with `FilterListToolbar` built on `ListFilterBar`, which has no end slot. The toolbar is also `undefined` in refusal and pending-scope states.
    - Change: add an `end` slot to `ListFilterBar` (or to DataView's toolbar lane). Draw the button in every state, loading included.

11. **P2: `TableOf` silently drops the new props.**
    - Evidence: `DataView.tsx:82-102` passes props on by name; the type accepts `layout` and `onLayoutChange`, then drops them, as it already does with `groupStart`.
    - Change: forward them in TC1, not TC5, and add a test or type-level map proving every `DataTableProps` key reaches `DataTable`.

12. **P2: header drag reorder fights the resize handle.**
    - Evidence: Sortable binds `pointerdown` natively on the container and starts a press for any target inside an item (`sortable.ts:306-308,364`). That runs before React's root handler, so `stopPropagation` in React is too late. A resize drag also drags the header once it passes 6 px.
    - Change: give Sortable an `ignore` selector (or have it skip `defaultPrevented` events). Test: a drag on the handle produces 0 `onMove`.

13. **P2: the decision on sorting by a hidden column is contradictory, and the chosen option is opaque.**
    - Evidence: the kit has no `defaultSort` prop. If the kit keeps sorting by a hidden column, no header shows `aria-sort`, so the order is unexplained and the person cannot reverse it without showing the column again.
    - Change: the host calls `sortInForce(visibleColumns, chosenSort, defaultSort)`. The chosen sort stays in state and `PageMemory` and comes back when the column is shown. The kit sorts by any declared column for other callers (needs #2).

14. **P2: the plan says nothing about React Compiler stale reads (T-10).**
    - Evidence: `ui-next` and the kit are both compiled (`vite.config.ts:25`). The T-10 register row (`optimisations.md:111`) cites the old library's "resizing broken with React Compiler".
    - Change, as rules:
      - Read the layout with `useSyncExternalStore(store.subscribe, store.getSnapshot)` and pick the scope with a content comparison.
      - The controller reads table facts from a ref written in `useLayoutEffect` (the prototype's `liveRef`).
      - Render never reads controller state.
      - No mutable module-level layout cache.

15. **P2: the per-column caches cannot be keyed on fit wrappers.**
    - Evidence: `fitColumns` builds new wrappers, with new `text` closures and position-based `trailing`, whenever its input changes (`DataTable.tsx:38-57,109`). `useTableFit` never sees the caller's column objects.
    - Change: key `widest` and `longest` by the caller's column (or by id in a per-table ref, checked against the caller's `text` function). Also skip sampling user-sized columns: it is one wasted full pass over the rows per sized column on every live update.

16. **P2: the save protocol is incomplete.**
    - Evidence: MNR-K2 (`optimisations.md:1106`) requires saves to be "flushed on unload". pluginData echoes the writer's own write back as a re-read.
    - Change:
      - Keep an optimistic overlay until the store holds the write.
      - On `conflict`, re-apply the scope's change to the fresh value.
      - Flush on `pagehide`.
      - Validate what is read (ids are strings; widths are finite, positive and rounded).
      - Write nothing before the first successful read.

17. **P2: the scope key does not exist for every list.**
    - Evidence: `resourceType` is optional on list pages, and it is a VisualKey (`pages-v1/index.d.ts:446,465`). PL spells the scope `kubernetes/k8s:/pods`; CV spells the type `k8s:core/pods`.
    - Change: scope = the `resourceType` VisualKey, else `page:<pageId>`. Record how it maps to PL and CV scopes.

18. **P3: two guards are worded wrong.**
    - Guard 4: a toggle does change other columns' rendered widths, because the planner stretches the freed space (`planFit.ts`). Assert that their measured samples and `FitInput.natural` are unchanged instead.
    - Guard 1: a release that flips `plan.end` re-renders rows, because `pins` depends on `plan.end` (`DataTable.tsx:123`). Pin the scenario, or allow one pass in that case.

19. **P3: the B5 item targets the wrong cost.**
    - Evidence: B5 got 2–3x slower when the long-tail sampling fix landed (27–37 px error down to 0–1 px). The cold cost is canvas measurement of more strings. A per-row `text()` cache helps only the warm path and costs memory in proportion to rows × columns.
    - Guard 7 (≤ 8 ms at 16 columns) already fails at 12 (p95 9.81 Chromium, 11.08 WebKit long-tailed).
    - Change: make it its own row (rule 11), profile first, guard at 12 columns and only track 16.

20. **P3: register and other plans need updates.**
    - Re-express T-30 in `optimisations.md`: P-B writes `style.width`, not custom properties. Campaign: custom-property drags cost 14–18x P-B's style recalculation, likely because the whole table subtree is restyled.
    - PL: the layout store gains `width?` in px; the trigger sits at the toolbar end (as in the mock's `toolbar-end`), not PL line 299's "header row"; U3 needs an import step from the interim store.
    - CV: widths are px including padding; key-column ids look like `<field>:<key>`; reset semantics differ (the mock's reset keeps widths, CV deletes the document).
    - Chooser parity:
      - Groups supplied by the caller (Fields/Labels/Annotations/Selected), since the kit cannot name them (rule 15).
      - Known ids that are absent now show as unavailable.
      - A keyboard resize announces the new width, as the mock does.
      - The drag cursor comes from the handle, never `body` (B7).
      - Settle the 24 px header end reserve (the probe's `managed-column-header` deviation) before parity work; `mock-table.json` is at 150,700 of 153,600 bytes.
    - TC6's `table.v1` migration has no source: the ui-next plugin has no such key.

## Open questions

**Q1. Offsets of pinned columns while dragging.** Recommendation: write no offsets during a drag, and delete the "header cells only" scheme, which would misalign header and body cells mid-drag.
- Under the plan's own rules, the selection column is fixed at 46 px and not resizable, the identity comes first, and `pinPlan` (`planFit.ts:171`) pins only columns up to the identity. So the identity is always the last start-pinned slot, and no `--_pin-N` ever moves during a drag. The commands column uses `inset-inline-end: 0`.
- Apply `--_cover-start`, a change in the pinned set and an `end` change at release. Cap the identity drag at `available − PIN_RESERVE − selection width` so the pinned set cannot drop.
- Add a `planFit` test: pinned offsets do not depend on any resizable column's width.
- If the person can pin columns later, pinned drags fall back to P-A (one commit per frame, 0 rows; measured 1.4 ms per move).

**Q2. Layout ready before the first render, with an async read.** Recommendation:
- Use #4's single key per plugin.
- The host subscribes to that store when it activates the plugin's UI, before any page renders, and holds the subscription. That is one read per plugin per window, and `ListPage` reads it synchronously through `useSyncExternalStore`.
- While the store is still `loading`, hold `ListLayout`'s mount like the definition load. In practice this only happens for one round trip on a cold deep link.
- Bound the wait to about 150 ms. After that, or on `error`, draw the defaults, make the layout read-only until a read answers, and apply the late answer once. This is a documented T-17 exception for the degraded path, with a test.
- Writes follow #16.

**Q3. `fieldColumns` in the runtime contract, or only on the plugin side?** Recommendation: neither.
- The contract already has everything key columns need: `ListFilterField kind:'keyed'` gives `keys(row)`, `read(row,key)` (`null` = coverage unknown, `true` = presence) and `keyMode` (hidden / presence / values) (`pages-v1/definition.d.ts:41`).
- K8s labels and annotations already implement these (`resourceFilters.ts:129-190`), with coverage and the annotation policy, and no JSON decode.
- The host builds columns with ids `<fieldId>:<key>` from the keys seen in the rows when the chooser opens. Hidden keys are never offered.
- `fieldColumn` takes `read → string|number|true|null|undefined`, and the cells are fixed: text / present / `MissingValue` / dash.
- Drop `fieldColumns` and `fieldKeys` (`fieldKeys(rows)` costs a full pass over the rows). TC6 shrinks to: stop filtering `defaultHidden` and map `required`.
- This fits CV's rule, since the plugin declared the keyed field. Record it in CV.

## Net slice changes
- TC1: `defaultHidden`, the content-based memo, the full list to `useRowModel`, `TableOf` forwarding.
- B5: split into its own row.
- TC2: per-frame replanning, floors, unconditional cleanup, handles only when `onLayoutChange` is given.
- TC3: Sortable `ignore`, chooser groups.
- TC5: one flat key with warming, the `end` slot on `ListFilterBar`, the hidden-sort fallback in the host.
- TC6: reduced to the two items in Q3.