# Composable views: inventory

Phase V0 of the composable views plan. It lists, with file and line, every place that holds a selection, every vocabulary for freshness and load state, every form system, and every caller of the source view methods. V1 to V11 use it to move each one onto the data plane's binding, one `DataState`, and one form, and to prove that none was missed.

**Pins.** Every `path:line` is valid at omniview `roadmap/v0` on `main` cc4ef4617 (plugin-sdk v0.43.0, from `go.mod`). Kubernetes plugin lines are at `feature/ui-next` a2431606, read only. Re-check a line before relying on it after any of these move. Paths are relative to the host repository unless they start with `k8s:`.

**What counts.** A selection holder keeps what a person picked, or the focus that picks something for an action. A vocabulary is a set of words a hook, page or panel uses to say that data is loading, current, late, partial or gone. A form system is code that holds a draft of values, validates it and submits it. A caller of the source view methods is any code that reaches `OpenSourceView`, `SyncSourceView`, `RefreshSourceView` or `CloseSourceView`, directly or through the runtime's hooks. Code in the old `ui/` is named where it calls the data hooks, and is not otherwise inventoried: it is not changed by this plan.

## 1. Selection holders

The plan counted at least 5. There are 15 in the host and runtime, plus two in the Kubernetes plugin. None reads another. Only the first is shared, and only as a scope for reads.

| # | What is selected | Holder (file:line) | Lifetime and owner | Read by |
| --- | --- | --- | --- | --- |
| S1 | A connection's scope dimensions (namespace and the like): one, several or every value | `ui-next/plugins/host/scopes/selection.ts:85` `createScopeSelection`; made and saved by `ui-next/plugins/host/scopes/persist.ts:130`; the unsaved fallback `ui-next/plugins/host/window/windowScopes.ts:72` | The window. Saved, restored on load, never believed without checking (`persist.ts`) | `useScope` in `ui-next/plugins/host/PluginHost.tsx:1138` and `:1358`; warmup `:569`; ranking `:415` |
| S2 | Rows chosen in a list, with the actions offered for them | `ui-next/page/selection.ts:267` `useListSelection` (committed batch in `latest`, `:275`); selection authority `ui-next/page/ListPage.tsx:681`; the offered actions `ui-next/plugins/host/detail/listSelectionCommands.ts:18` (`held`); the table's controlled contract `packages/kit/src/components/DataTable/types.ts:88` `DataTableSelection` | The list page instance. Retired when its scope token changes (`ui-next/page/selection.ts:29`) | `ListPage`, bulk actions `ui-next/plugins/host/actions/bulk.ts`, delete `ui-next/plugins/host/detail/resourceDelete.tsx` |
| S3 | The row an action menu targets (focus, not selection) | `ui-next/plugins/host/actions/pages.ts:187` `focus` ref, filled by `onRowFocus` (`:176`; wired at `ui-next/plugins/host/PluginHost.tsx:1163`, `:1243`) | The page instance | Row menus, palette actions for the focused row |
| S4 | The detail strip's chosen tab or section | `ui-next/plugins/host/detail/DetailOutlets.tsx:154` `choice` | The detail page instance | `ui-next/plugins/host/detail/DetailOutlets.tsx:205`, `DetailFocus.tsx` |
| S5 | The tab on screen | `ui-next/shell/core/tabs/types.ts:276` `TabsState.active`; store `ui-next/shell/core/tabs/store.ts:138` `createTabsStore` | The window, saved with the layout (`ui-next/shell/core/tabs/persist.ts`) | Shell, `ui-next/plugins/host/PluginHost.tsx:2331` and `:818` (`followOf`), palette |
| S6 | A tool's active session and active pane in the bottom panel | `ui-next/shell/core/panel/state.ts:42` and `:160` (`state.active` per tool); `ui-next/shell/core/panel/panes.ts:71` (`group.active`) | The window, saved with the panel layout | `ui-next/shell/panel/ToolTabs.tsx`, `SessionTabs.tsx` |
| S7 | The rail's current entry | `ui-next/plugins/host/PluginHost.tsx:2330` `chosen` (follows S5, `:2331`); the shell's view of it `ui-next/shell/Rail.tsx:11` | The window | `Rail.tsx`, `ui-next/shell/Tree.tsx:344` |
| S8 | The sidebar tree's current row and its open groups | `ui-next/shell/Tree.tsx:23` `current` (read once at mount) with its kept memory `ui-next/shell/Tree.tsx:27`; shape `ui-next/shell/core/tree.ts:10` | The tree instance, remembered by key | The sidebar |
| S9 | The palette's active row | `ui-next/shell/core/palette/store.ts:143` `active` | The palette's open session | `ui-next/shell/palette/PaletteSurface.tsx`, `Row.tsx` |
| S10 | A graph's selected node or edge; the history version; the compare row; the schema entry | `ui-next/graph/core/model.ts:399` `selection`; history `:754` `selectedId`; compare `:776` `selectedRowId`; schema `ui-next/graph/core/schema.ts:374` `selected`; kept in the tab's memory (`ui-next/graph/core/model.ts:232` `uiOf`) | The graph tab, restored from tab memory | `ui-next/graph/view/Centre.tsx:153`, `ui-next/graph/view/HistoryCentre.tsx:53`, `ui-next/graph/view/Compare.tsx:86`, `ui-next/graph/view/Schema.tsx:69`, `Inspector.tsx` |
| S11 | The credential or connection row chosen on the Credentials page | `ui-next/shell/credentials-page/store.ts:237` `selectedKey` (set `:1003`, `:1169`, `:1173`) | The page's store | `CredentialsList.tsx`, `ConnectionsList.tsx`, the sheets |
| S12 | The log sources shown | `ui-next/shell/panel/logs/choice.ts:74` `createLogChoice`; `ui-next/shell/panel/logs/LogSources.tsx:92` (the made choice) and `:113` (frozen choice) | A log session | `LogSources.tsx`, `LogsBody.tsx` |
| S13 | The settings page shown | `ui-next/shell/settings/view/Body.tsx:107` `selected` (initial from `memory.get()`) | The settings window | `ui-next/shell/settings/view/Nav.tsx:126` |
| S14 | The record in the inspector (the quick view of one thing) | `ui-next/plugins/host/detail/inspectors.ts:16` `Inspectors` (held per tab, `QuickViewHeld` `:8`); fed only by a custom page through `CustomPageContextV1.inspector.show` (`packages/omniviewdev-runtime/pages-v1/index.d.ts:766`), admitted by `ui-next/plugins/host/detail/inspectRecord.ts:135`; drawn by `ui-next/shell/Inspector.tsx:74` | The tab | `Inspector.tsx`. Nothing but a custom page can put a selected row here |
| S15 | The plugin row picked on the Plugins page; the stale pick after a release failure | `ui-next/shell/plugins-page/PluginsPage.tsx:194` `staleSelection` | The page | `ui-next/shell/plugins-page/PluginsPage.tsx:289` |
| S16 | Kubernetes plugin: permission filters, groups and role ids chosen on the RBAC pages | `k8s:ui/src/rbac/Permissions.tsx:28-29`; `k8s:ui/src/rbac/WorkloadPermissions.tsx:105-108` | The plugin's page instance | The RBAC pages. Not visible to the host |
| S17 | Kit and runtime state that is not a holder | `packages/omniviewdev-runtime/src` holds no selection. The kit's `DataTable`, `GraphCanvas` (`packages/kit/src/components/GraphCanvas/GraphCanvas.tsx:154`) and `ChangeList` take selection as props and keep none | None | Listed so that a later search for "selection in the kit" is not repeated |

Three more things look like selection and are not. `ui-next/plugins/host/window/useViewNavigation.tsx:158` is a counter that tells one navigation from the next. Scope values lists (`ui-next/plugins/host/scopes/values.ts`) hold what can be chosen, not the choice. The list filters (`ui-next/page/listFilters.ts`, kept per list in page memory) are a query, not a selection: they are a form system (section 3, F9).

## 2. Freshness and load-state vocabularies

The plan counted about 10. There are 21 that say something about the age, completeness or progress of data. They fall in six groups. Words that mean the same thing differ across them: "loading" (lists, details, related reads, plugin data, palette sources, kit pickers), "stale" (list access, metadata, lease results), "fresh" or "current" (metrics, leases), "live" (graph time, log replay, graph node state), "ready" (nearly all), and "snapshot" (leases, source sessions).

### 2.1 Resource data: Go to page

| # | Vocabulary | Words | Defined (file:line) |
| --- | --- | --- | --- |
| F1 | Source session state, Go | `opening`, `snapshotting`, `following`, `finished`, `resetRequired`, `failed`, `closed`, plus `Continuity`, `Coverage`, `Count` | `backend/pkg/plugin/resource/source_coordinator.go:51` `HostSourceStatus`; ranking `:118` `sourceStateRank`; set `backend/pkg/plugin/resource/source_session.go:25`, `:803` |
| F2 | Source session read freshness, Go | `readCurrentStale` (a read epoch that outlived a replacement) | `backend/pkg/plugin/resource/source_session.go:57` |
| F3 | Source session state, runtime | The F1 words as a TypeScript union | `packages/omniviewdev-runtime/src/types/source.ts:1` `SourceSessionState` |
| F4 | A view's own attempt | `pending`, `opened`, `failed` | `packages/omniviewdev-runtime/src/hooks/resource/useResources.ts:35` `ViewAttempt` |
| F5 | What `useResources` returns | `isSyncing` (opening, snapshotting or resetRequired), `sourceError`, `acquired`, `resources.data` | `packages/omniviewdev-runtime/src/hooks/resource/useResources.ts:503`, `:505`; TanStack `isLoading` and `isFetching` for the non-collection page |
| F6 | A list page's source | state kinds `loading`, `ready`, `failed` and others, with `received` (`none`, `page`, `snapshot`), `enumeration` (`unknown`, `partial`, `exhausted`), `access` (`readable`, `stale`, `denied`, `unavailable`) and `complete` | `packages/omniviewdev-runtime/pages-v1/definition.d.ts:135` `ListSourceState`, `:171-183`; read by `ui-next/page/ListPage.tsx:241`, `:248` |
| F7 | A detail page's state | `loading`, `ready`, `not-found`, `denied`, `failed` | `packages/omniviewdev-runtime/pages-v1/detailDefinition.d.ts:72` `DetailState`; the host's wording `ui-next/page/detailView.ts:7` `DetailBody` |
| F8 | An extension's related reads | `unavailable`, `loading`, `failed`, `ready` with `coverage` (`complete`, `partial`) and `truncated` | `packages/omniviewdev-runtime/src/ui/extensions/v1.ts:223` `Related` |
| F9 | A finite query's result | `coverage` (`complete`, `partial`, `unknown`), `freshness` (`current`, `snapshot`, `stale`) | `packages/omniviewdev-runtime/src/resource/v2/query-lease.ts:15` `ResultMetadata`; Go `backend/pkg/plugin/resource/leasewire/frames.go:106`, `:186` |
| F10 | The last known connection metadata | `stale` with `observedAt` | `packages/omniviewdev-runtime/src/connection/metadata.ts:5`; Go `backend/pkg/plugin/resource/connection_metadata_last_known.go:79` |
| F11 | A connection's readiness | `checking`, `disconnected`, `connecting`, `connected`, `unauthorized`, `forbidden`, `not-found`, `error` | `packages/omniviewdev-runtime/src/connection/connectionReadiness.ts:30` |

### 2.2 Telemetry, graph, logs and other feeds

| # | Vocabulary | Words | Defined (file:line) |
| --- | --- | --- | --- |
| F12 | A metric observation | `freshness`: `fresh`, `delayed`, `unknown` | `packages/omniviewdev-runtime/src/hooks/metric/useMetricObservation.ts:61`, `:431` |
| F13 | Graph history reads | node state `live`, `historical`, `removed`; promptness `live`, `economy`; clear state `idle`, `clearing`, `cleared`, `stopped` | `packages/omniviewdev-runtime/src/resource/v2/graph-history.ts:471`, `:51`, `:183` |
| F14 | The graph page's own reads | `coverage` (`idle`, `loading`, `ready`, `failed`, `too-many-gaps`), `changes`, `more` (`end`, `available`, `reading`, `failed`), `refresh`; schema `Read` (`idle`, `loading`, `ready`, `failed`); the banner `live` | `ui-next/graph/core/types.ts:136`, `:140`, `:225-232`; `ui-next/graph/core/schema.ts:355`; `ui-next/graph/core/present.ts:71` |
| F15 | The graph canvas | time `live`, `past`, `gap`; node state `present`, `removed`, `last-seen`, `unknown`, `unavailable`, `group` | `packages/kit/src/components/GraphCanvas/types.ts:22`, `:13`, `:16` |
| F16 | A log stream | stream `starting`, `streaming`, `paused`, `ended`, `failed`; source `available`, `waiting`, `pending`, `connecting`, `streaming`, `reconnecting`, `ended`, `failed`, `removed`; replay `replaying`, `live`, `unknown` | `packages/omniviewdev-runtime/src/logSessionTypes.ts:53`, `:169`, `:60`; the kit's copy `packages/kit/src/log/types.ts:69`, `:84`, `:90` |
| F17 | A palette source | `idle`, `pending`, `ready`, `partial`, `limited`, `error`, `timeout`; search provider `ready`, `disconnected`, `connecting`, `authentication-required`, `forbidden`, `unavailable`, `partial` | `ui-next/shell/core/palette/types.ts:293`; `packages/omniviewdev-runtime/src/search.ts:46` |
| F18 | Plugin-kept data | `loading`, `ready`, `error` | `packages/omniviewdev-runtime/src/ui/pluginData.ts:32` `PluginDataPhase` |

### 2.3 Kit parts

| # | Vocabulary | Words | Defined (file:line) |
| --- | --- | --- | --- |
| F19 | A time frame | `ready`, `loading`, `unknown`, `disabled`, `unavailable` | `packages/kit/src/components/TimeAxis/TimeFrame.tsx:55` |
| F20 | A paged picker | `loading`, `ready`, `failed`; rows `loading`, `failed`, `failed-more`, `empty`, `capped` | `packages/kit/src/components/PagedPicker/reader.ts:21`; `packages/kit/src/components/PagedPicker/rows.tsx:116` |
| F21 | The pending-state timer of a data region | `idle`, `waiting`, `shown`, `holding` | `packages/kit/src/shared/pending.ts:34` |

Not counted: states of an action or an operation (`ActionOutcome`, `PageOperationState`, activity states), lifecycle states of a plugin or connection card (`ConnectionBusy`, the credentials page's `LeaseState` and `CredentialStatus` at `ui-next/shell/credentials-page/core/types.ts:247`, `:263`, the dev plugins page's `Phase` at `ui-next/shell/dev-plugins-page/core/types.ts:58`), and form submit states (`ui-next/shell/core/fields/types.ts:329`). They name what a person did, not the age of data.

The checks plan's problems vocabulary (`stale`, `flapping`, `unknown`) and the signals plan's frame states are not in this base: no problems registry or signal frame exists on `main` at this commit.

## 3. Form systems

| # | System | Holds | Entry points (file:line) | Used by |
| --- | --- | --- | --- | --- |
| M1 | The settings form store: schema compiled to constraints, drafts, async validation, submit | A value set per settings page | `ui-next/shell/core/fields/store.ts:202` `createFormStore`; schema `fields/schema.ts`; session `ui-next/shell/settings/model/session.ts:448`; rows `ui-next/shell/settings/view/SettingRow.tsx`, `ListControl.tsx`, `AppearanceGroups.tsx` | The Settings window |
| M2 | Action parameters | The kit `SchemaForm` over a field model mapped from the action's input schema (`schemaFields`); `readParameters` turns its draft into the input. Moved in V5 PR 7; `objectDraft` and its editors are gone | `ui-next/plugins/host/actions/ActionParameters.tsx`, `schemaModel.ts`, `parameters.ts`; dialog `ui-next/plugins/host/actions/ActionDialogs.tsx` | Every action that takes input |
| M3 | Credentials sheets | Local state per sheet; submit through the page's store | `ui-next/shell/credentials-page/EntrySheet.tsx:48`, `:83`; `ui-next/shell/credentials-page/BindSheet.tsx:39`; `ui-next/shell/credentials-page/IssuedSheet.tsx:39`; store `credentials-page/store.ts` | The Credentials page |
| M4 | Theme editors | Local palette and role edits | `ui-next/shell/settings/themes/ThemePaletteEditor.tsx:83`, `ThemeRoles.tsx`, `ThemeColorField.tsx`, `CustomizeThemes.tsx` | Settings, Appearance |
| M5 | Resource Visuals page | A draft of each entry, kept while another is shown, with a preview round trip for its matches | `ui-next/plugins/host/resource-visuals-page/drafts.ts` | The Resource Visuals page, opened from Settings, Appearance |
| M6 | Plugin registry settings | Local draft of a registry and its token | `ui-next/shell/settings/view/PluginRegistrySettings.tsx:15`, `:46`, `:90` | Settings, Plugins |
| M7 | Connection settings pages, written by plugins | Whatever the plugin's page holds; the host stores the result | Runtime `packages/omniviewdev-runtime/src/extensions/connection-settings.tsx`; host `ui-next/plugins/host/connections/connectionSettings.ts` | Plugin connection settings |
| M8 | The resource editor (YAML and schema authoring) | A document draft, completions, diagnostics | `packages/omniviewdev-runtime/src/extensions/resource-editor.ts:89`; `packages/omniviewdev-runtime/src/resource/v2/authoringSession.ts`; `packages/omniviewdev-runtime/src/types/resource-editor.ts:6`; Kubernetes `k8s:ui/src/kinds/detail/editor/useDetailEditor.ts` | Detail pages that edit |
| M9 | List filters and search | A query over rows: text, clauses, applied filter | `ui-next/page/listFilters.ts:268`; `ui-next/page/FilterListToolbar.tsx:291`, `:523`, `:654`; `ui-next/page/ListPage.tsx:217` | Every list |
| M10 | Extension and registry pages | Local forms | `ui-next/plugins/host/extensions-page/ExtensionsPage.tsx`; `ui-next/shell/plugins-page/ThemeRegistryPreview.tsx` | Those pages |
| M11 | Kit form parts | Presentational parts that hold no draft | `packages/kit/src/components/Field`, `FormControl`, `FormActions`, `TextInput`, `NumberInput`, `SecretInput`, `SearchField` | All of the above except M1, which has its own rows |

`react-hook-form`, `@rjsf` and `formik` are not dependencies of the host, the runtime or the kit (`package.json`, `packages/*/package.json`). The schema form the plan needs (section 8) has no code to extend: M1 compiles a settings schema into field constraints and is the closest, and M2 built a draft from an action's input schema. V5 added the schema form (kit `SchemaForm`) and moved M2 to it; M1 has its own.

## 4. Callers of the source view methods

**Moved (V3).** The methods in this section are gone, and a search of the host finds no caller of them. This section is the list the move started from, and its tables name the callers as they were. Where each one stands now:

- The Wails methods (4.1) and the controller's public methods are replaced by `viewdata.Service` (`Open`, `Close`, `Visible`, `Sync`, `Refresh`, `Pull`; V3 PR 4a). The runtime's client for it is `packages/omniviewdev-runtime/src/viewdata/client.ts`, and the binding store (`src/viewdata/store.ts`) is its only caller.
- A plugin page reads through `useBinding`, in `@omniviewdev/runtime/ui/v2` and in the contribution runtime (V3 PR 4b). The Kubernetes plugin's data hooks, follow hooks and sidebar moved with its three PRs (V3 PRs 11 to 13), and the collection read of `kinds/detail/useKindObject.ts` with them (Kubernetes `ea8ccd4d`, #468). The AWS plugin's hooks moved with `3ff860bc87` (#31). No first-party plugin imports `useResources` from `ui/v2` any more.
- `useResources` has left `ui/v2` and the contribution runtime, and the extension fence no longer passes it (V3 PR 14b; the owner chose a straight removal, recorded in `packages/omniviewdev-runtime/scripts/surface.ts`). The main entry keeps it, on the binding store, for the old app: `ui/components/tables/Resources/EnumerableResourceTable.tsx` and `ui/features/builtinplugins/grafana/SampleResource.tsx`. The brief of V3 counted one caller in the old app; there are two.
- The workspace probe (`e2e/fixtures/workspace-probe/ui/src/ResourceBenchmark.tsx`) and the render and app benchmarks (4.4) are not changed by V3.

The four methods are `OpenSourceView`, `SyncSourceView`, `RefreshSourceView` and `CloseSourceView`. A page reaches them only through `openSourceView` in the runtime. `GetSourceStates` and `RetryConnectionSources` are not source view methods and are not listed.

### 4.1 The chain, from the bridge down

| Layer | File:line |
| --- | --- |
| Wails service interface | `backend/pkg/plugin/resource/service.go:60-63` |
| Wails service wrapper, which gives each call its window scope | `backend/pkg/plugin/resource/service_wrapper.go:160`, `:163`, `:166`, `:169` |
| Controller | `backend/pkg/plugin/resource/source_coordinator.go:713` `OpenSourceView`, `:800` `SyncSourceView`, `:817` `RefreshSourceView`, `:831` `CloseSourceView`; the view lookup that checks the owner `:777` `sourceView` (owner compare `:793`) |
| Audit policy, one row each | `internal/auditgate/policy.json:288` (Close), `:316` (Open), `:319` (Refresh), `:331` (Sync) |
| Generated binding | `packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper.ts:42`, `:192`, `:210`, `:290` |
| Runtime client | `packages/omniviewdev-runtime/src/resource/v2/client.ts:294-301` |

### 4.2 Callers in the browser

| Caller | File:line | Methods |
| --- | --- | --- |
| `openSourceView`, the only caller of the client | `packages/omniviewdev-runtime/src/resource/v2/sourceView.ts:81` Open, `:240` Sync after a gap, `:400` Close (`closeNative`), `:431` Open and `:437` Sync (recovery), `:501` Refresh, `:526` Sync (first) | all four |
| `useResources`, the only caller of `openSourceView` | `packages/omniviewdev-runtime/src/hooks/resource/useResources.ts:65` (registry of views, `:323` the hook) | through the view |
| The curated runtime entry that re-exported it | `packages/omniviewdev-runtime/src/ui/v2.ts` and the host fence `ui-next/plugins/host/extensions/extensionRuntime.ts`, until V3 PR 14b | through the hook |
| Host code that calls `useResources` | only the old app, through the main entry (`ui/components/tables/Resources/EnumerableResourceTable.tsx`, `ui/features/builtinplugins/grafana/SampleResource.tsx`); the extension fence no longer passes it, and the host's own lists read through plugin pages | through the hook |
| Kubernetes plugin | `k8s:ui/src/kinds/useKindRows.ts:188-189`, `k8s:ui/src/kinds/detail/useKindObject.ts:103` (the detail page's second watch, `useKindObjectSource`), `k8s:ui/src/podspec/useReferencedObjects.ts:179`, `k8s:ui/src/sidebar/useSidebarCounts.ts:110`; fake `k8s:ui/src/sidebar/testing.ts:350` | through the hook |
| Old `ui/` (left alone by this plan) | `ui/components/tables/Resources/EnumerableResourceTable.tsx:62`; `ui/features/builtinplugins/grafana/SampleResource.tsx:11` | through the hook |
| Workspace probe | `e2e/fixtures/workspace-probe/ui/src/ResourceBenchmark.tsx:342` Close, `:392` Open | Open, Close |

### 4.3 Callers in Go other than the bridge

The strings `resource.OpenSourceView` appear as operation names that other owners admit against, not as calls: `backend/pkg/plugin/resource/connection_updates.go:72`, `backend/pkg/plugin/resource/graph_ingest_source.go:347`, `backend/pkg/plugin/resource/observed_search_publish.go:11`, `backend/pkg/plugin/resource/visual_demand.go:35`. `backend/pkg/plugin/resource/scope_values_watch.go:515` names a source view in a comment about the same ownership rule. Nothing in Go calls the four controller methods except the wrapper and tests.

### 4.4 Fixtures, probes and tests

| Group | Files |
| --- | --- |
| Render and app benchmarks | `bench/render/fixtures/kubernetes.ts:354-366`; `bench/app/resource-benchmark-lifecycle.test.tsx` (10 uses); `bench/app/resource-schema-fixture.test.ts` |
| Pods probes | `scripts/ui-next-pods/estate-inventory.connect.mjs:34`; `scripts/ui-next-pods/navigation.mjs:265`; `scripts/ui-next-pods/pods-page.probe.mjs:674`; `scripts/ui-next-pods/navigation.test.mjs:188-203` |
| Runtime tests | `packages/omniviewdev-runtime/src/resource/v2/sourceView.test.ts`; `.../extensionRoot.test.ts`; `.../hooks/resource/useResources.retry.test.ts` |
| Go tests | 33 files under `backend/pkg/plugin/resource` and `backend/pkg/invocation/window_realm_test.go`; the largest are `source_review_test.go` (30), `source_coordinator_test.go` (29), `source_coverage_replacement_test.go` (21), `graph_demand_test.go` (16) |

## 5. Where the code differs from the plan's text

- **B-87 was already fixed on `main`.** The catalog listed it open until V0 checked it and closed the row (`docs/ui-next/backend-catalog.md`, row B-87). A source view is owned by its window scope's owner, and in server mode each events-socket connection is a new window, so the old handle answers `NOT_FOUND` by design; what was missing was the page reopening the view, which #1072 added in `packages/omniviewdev-runtime/src/resource/v2/sourceView.ts`. The evidence is in section 17.5 of `docs/ui-next/optimisations.md`.
- **QueryOnce does join a live session of the same update mode and audience.** `backend/pkg/plugin/resource/finite_query.go:311` acquires with update mode `none`; a view opened with `none` by the same audience (the person's host and windows, the callers of one plugin, one agent session, one grant) is the same session: the key holds the mode and the audience, and no owner. It does not join a session of another mode, such as the `ifSupported` session a list holds, and it never joins a session of another audience. The plan's "QueryOnce never joins a live session" is true for the case that matters (a live list), not for every case.
- **The window's identity is one per socket in server mode.** `backend/pkg/invocation/page.go:21` `CallerOf` names a document by its client id, and the activity service uses it. Source views use the window scope's owner (`backend/pkg/plugin/resource/source_coordinator.go:793`). V2 must choose which of the two a view's interests key on.

## 6. QueryOnce tests whose expectations change when QueryOnce joins live sessions

The plan (section 5.3, item 4) makes `QueryOnce` answer from a synced live session that covers its target, under the same reach, across update modes, reading one revision pinned under the session lock. All 12 `QueryOnce` tests are in `backend/pkg/plugin/resource/finite_query_integration_test.go`. Today a query that finds no live session of its own key asks the plugin and closes its one-shot session at once.

**Expectations that change.**

| Test (line) | Expectation today | Why it changes |
| --- | --- | --- |
| `TestQueryOnceRefusesSnapshotRefreshedDuringDelivery` (:397) | A `RefreshSourceView` of the same session during delivery makes `QueryOnce` answer `RESET_REQUIRED` with an empty result (:461-462) | A read pinned to one revision under the session lock is not invalidated by a later refresh. The query then delivers its pinned revision. The test's purpose (a refresh during delivery never delivers a mix of two snapshots) stays; the asserted outcome moves from refusal to the pinned result. [INFERENCE: the plan names the pinned read as the cure for repeated reset answers] |
| `TestQueryOnceReusesAdmittedSnapshotAfterUnrelatedCatalogChange` (:365) | An open view with update mode `none` is joined; the plugin is called 3 times (`pages == 3`, :394); both calls carry the same `Source.Attempt` (:393) | The plan names this test as the one whose page counts change. By today's code the count stays 3: the open `none` view is the only source of plugin calls, and joining it is what happens now. The assertion more likely to move is `Source.Attempt` equality, because an attempt names a read epoch and V2 replaces the epoch with a pinned revision. Confirm in V2 which of the two moves |

**Resolved in V3, PR 5.** The first test now asserts the pinned result: `TestQueryOnceDeliversItsPinnedSnapshotWhenTheSessionIsRefreshedDuringDelivery` expects the three-row result and no error, and the refresh is made. The second test is unchanged: the open `none` view is a synced session that covers the query, the plugin is called 3 times, and both calls carry the same `Source.Attempt` (the attempt is the generation of the snapshot the session holds, and the session still holds the one snapshot). The case that a revoked grant is refused while another window's live session stays open is `TestAFiniteQueryWhoseGrantIsRevokedIsRefusedAndTheLiveListOfAnotherWindowStaysOpen`.

**Expectations that stay.** The remaining ten tests count plugin calls on a cold start (no live session), or exercise grants, budgets and cancellation, and so do not meet a live session:

- `TestQueryOnceGlobalWindowAcrossNativePages` (:192, `pages == 3` at :196), `TestQueryOnceRefusesIncompleteOrInvalidSource` (:221, :259), `TestQueryOnceBoundsAndReducedSchema` (:579, counts at :596, :610, :627, :646, :680): a cold start still asks the plugin once for each page.
- `TestQueryOnceDeliveryDoesNotWaitForSourceClose` (:329): a one-shot session (update mode none) never lingers, so delivery still does not wait for the source to close. The plan says this explicitly.
- `TestQueryOnceRejectsUnissuedAndRevokedReadGrants` (:264), `TestQueryOnceRevokedReadDoesNotRevealLateInvalidRow` (:290), `TestQueryOnceReadRevokedDuringSchemaDoesNotAcquire` (:312): a joined session is admitted against the caller's own grants; revoking a grant removes the caller's interest, not the session. Add a case where the grant is revoked while a live session of another window stays open; the existing assertions hold.
- `TestQueryOnceConcurrencyBudgetIncludesDecodeFailures` (:474), `TestQueryOnceCancellationDoesNotDeliverFirstPage` (:532), `TestQueryOnceEmptyExactSnapshotCarriesAttempt` (:684): no live session is involved.

**Tests outside `QueryOnce` that V2's session linger and shared key also touch** (not `QueryOnce` expectations, listed so V2 finds them): tests that wait for the plugin stream to close right after the last view closes or the owner retires, which is no longer immediate once a session lingers. `backend/pkg/plugin/resource/source_coordinator_test.go` (7 waits on `stream.closed`, among them `TestSourceCoordinatorSharesAndReleases` at :237), `source_owner_retirement_test.go` (3), `source_review_test.go` (3), `source_access_retirement_test.go` (2), `graph_demand_test.go` (11), `graph_integration_test.go` (4), `demand_ownership_red_test.go` (2). `TestSourceViewReopensOnlyUnderTheCurrentBrowserSocket` (`backend/pkg/plugin/resource/source_coordinator_test.go:122`) and the page-absence test beside it assert that a view of another window's scope answers `NOT_FOUND` and that two windows never share a session. V2 keeps the first, and keeps the page-absence test for a page that is the only reader of its session (`TestSourceViewOfAPageAbsentPastTheSweepIsRetiredAndReopensOnReturn`: the session closes with it). Two windows of one audience now share a session, so `TestAPageAbsentPastTheSweepLeavesTheOwnersOfItsSessionAndReopensOnReturn` says what the absent page does when a window reads the session on: the page leaves the session's owners with its views, and the session stays.
