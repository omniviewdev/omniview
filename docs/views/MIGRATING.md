# Migrate views

Each entry names what was removed, why, and what replaces it.

## The ink of lists: `mono` is `code`, and a row's glyph has no color of its own

Drawn no longer, because a page of code faces and colored glyphs is hard to read and looks like no app of the system: `mono` on every part that shows a value, `tone` of a sidebar entry, and `accent` and `tone` of the kit's `Tree`.

| No longer drawn | Now |
| --- | --- |
| `mono` of a `text` cell, a `KeyValue` row, a fact of a `PageHeader`, a row of a quick view, `ValueChange`, `SensitiveValue` | `code`, only for what is code or is compared letter by letter: a command, an expression, a hash, an ARN. A name, a number, an address, a port and a version have neither |
| `mono` of `Chip`, `Link`, `ResourceChip`, `ResourceRef`, `BarList` and an option of a `ValuePicker` | nothing: they are in the interface face |
| `font: 'mono'` of a run a column measures | nothing: a list has one face |
| `tone` of a sidebar entry, `accent` and `tone` of `Tree` | nothing: `status` says a state |

- A list (`DataTable`, `ListRows`, `BarList`) draws no code face, whatever a cell or a stylesheet of a plugin asks for with `--ov-font-code`, and a link in it is in the text color, underlined under the pointer.
- The `tone` of a kind shows on a picture of 24 px or more: a page's title, a card, a picker. A smaller one is in the icon color. Keep giving it.
- An installed plugin needs no change to run. The old members stay in the types, marked deprecated, and draw nothing; a fact the history recorded always says `mono: false`. A plugin that sends `code` needs a host that has it, so raise its least host version in the same release.

## A sidebar can have more trees

Nothing was removed. `SidebarV1.panes` is new and optional: more trees under the main one (`SidebarPaneV1`), as many as the plugin has, each in a pane that a person sizes, closes and opens, and that the window remembers.

| Without it | With it |
| --- | --- |
| a second way of working is one more group in the one tree | it has a pane of its own, which stays as it is while the tree above it changes |
| a group on a page of a connection and a group in the navigator of a landing are two groups, each with its own open state | one pane, with one size and one set of open groups |
| the sidebar's hook reads for every group, whoever looks at them | the hook of a pane runs only while its tree can be seen |
| nothing says that something in a closed group needs a person | a closed pane has a status, from `useHeader` |
| a command of a group is an entry that opens a page | a header has actions: the first two are buttons |

- `useTree(context)` answers a `TreeV1`: `{ state: 'loading' }`, `{ state: 'ready', nodes, actions? }`, or `{ state: 'unavailable', reason }` with `no-access`, `not-lent` (the plugin was not given what the tree is of), `not-running` or `failed`. The host has the words for each, and for a tree with nothing in it. Do not answer an empty tree for a read that failed.
- The host mounts `useTree` while the pane is open, or while its flyout is in the collapsed sidebar, and only then. What a closed pane says comes from `useHeader`, which is always mounted, so it reads what the plugin holds already.
- `nodes` is optional beside `useTree`. It is drawn until the hook has answered.
- `context.pane` is the pane's id, so that one function serves several panes. `context.open` has the open groups of that pane's own tree.
- Each answer is read once and copied. A node with an `id`, `label`, `icon`, `page`, `params` or `connection` that is not what the contract says is left out, and the log says which. This holds for the main tree's `useNodes` too.
- The id of a node is unique in its own tree. `panes[].id` is any text up to 128 characters, with no control character, unique among the plugin's panes. The window keeps the size under it, so do not change it.
- The host draws at most 16 panes of a plugin, and 1,000 nodes and 8 levels of one tree. More than that refuses nothing: the rest is left out, the person is told how many entries are not shown, and the log says it once.
- The palette lists the entries of `panes[].nodes`. An entry that only a hook answers is in no palette, as before.
- An entry that a hook answers, in any tree of the sidebar, may open the page of one object: a detail page, or a custom page with a `definition`. Its `params` have the name and every facet of `definition.identity`. One that lacks a parameter is left out, as every such entry was before, and the log now says which parameter is missing.
- Such an entry, and a header action, may name the connection of its page: `{ connection, page, params }`. The object is then of that connection, whatever the page on screen is read in. Where the tree is read in no connection (a landing, or a route that names none of several) an entry of an object **must** name it, and is left out when it does not. The press opens the page and does not start the connection.
- A host from before this change ignores `panes`, so what is in one cannot be reached there. Raise the least host version of the plugin in the release that moves entries to a pane.

## A sidebar's panes can be known at run time, and a person arranges them

Added, optional: `SidebarV1.usePanes(context)`, which answers more panes after those of `panes`, for as many as there are now.

- `undefined` is "not known yet": the panes that were there in this connection stay. A list is what there is: a pane it leaves out goes.
- The size, the place, the open groups and the choice to hide a pane are kept under its `id`, also while it is away. Take the id from what the pane is of, and not from its place in the list.
- Give every pane one and the same `useTree`, and read `context.pane` in it. The host keeps the hooks a pane was first answered with, so a pane that had no `useTree` then does not get one while it stays. Data for the header or the tree comes from the hooks, not from a function that is made anew in `usePanes`.
- `usePanes` is mounted for as long as the sidebar is on the rail, so it reads only what it needs to know which panes there are.
- A malformed pane is left out and said in the log. It costs no other pane anything.

A person shows, hides and moves the trees of a sidebar: with **Choose views…** in the menu of a header or in the palette, by dragging a header, or with Alt and Up or Down on its title. The main tree can move and cannot be hidden. The choice is kept in the layout document of the host (`sidebars`, by plugin), so every window has it. The hooks of a hidden pane do not run. Where a plugin has more than 16 panes, the first 16 that are not hidden are drawn, and the list says so.

What a plugin changes: nothing. Do not write in a page where a tree stands, because the person may have moved it.

## A custom page can name the object it shows

Nothing was removed. `CustomPageV1.definition` is new and optional: the `kind`, `tile`, `identity` and `list` of a detail page's definition, for a custom page of scope `connection` that is the page of one object.

| Without it | With it |
| --- | --- |
| every tab of the page is called by its `title`, with its `icon` | `{name} · {Kind}`, with the shortest qualifier and the type's glyph |
| the path ends in the `title` | the path links to the list and ends in the object's name |
| no entry of the sidebar is current | the list's entry is |
| a connection chosen on the tab keeps the page and drops its parameters | the list opens in that connection |

A page of scope `plugin` can have a `definition` too, on a host that has this rule; an older one refuses the plugin. Its tab and path name no connection, and its `list.page` is a custom page of scope `plugin` that has no `definition`. For a page of scope `connection`, `list.page` names a list page, or a custom page of scope `connection` that has no `definition`. Such a page cannot be `home` or a sidebar entry, because it needs an object. Keep `title` and `icon`: a host from before this change ignores `definition` and uses them. The page does not claim its resource type, and the host draws no typed sections, contributed tabs or Relationships in it: use a detail page for those.

## A detail page names the type it shows (BREAKING)

Changes to what a contribution may say, in `@omniviewdev/runtime/ui/pages/v1` and in the admission of a bundle:

- `DetailPageV1.resourceType` is new and required: the `typeVisualKey(provider, type)` of the one native resource type whose object the page shows, at most 1,024 bytes of UTF-8. The provider is the one the plugin's catalog answers with. Admission refuses a bundle with a detail page that has none, or whose value is not a type's key, and names the page. The `resourceType` of a `list` or `filter-list` page stays optional.
- The key is ASCII. The provider is letters, digits, `.`, `_` and `-`; the type is one or more such parts, which may also hold `:`, joined by `/`. No part is empty or dots only.
- A page id is ASCII letters and digits in parts joined by one of `.`, `_`, `-` or `/`, at most 128 characters. Admission refuses every other id.
- A page id that begins `omniview.`, in any case, is the host's. Admission refuses a bundle that has one in its `pages`. The host's schema pages will use these ids.
- `pages`, `home` and `landing`, and each page, its definition and the definition's `identity` and `list`, are plain data: plain objects with no accessor and no inherited member. The host reads them once into its own copy, so a change a bundle makes to them after it loads is not read. `admit` of `@omniviewdev/runtime/ui/testing` answers with that copy, not with the bundle's own object. The copy has no prototype, and a member of the contribution that is inherited is refused.
- The refusal the person sees ends with the first problem that names a page.

| Before | After |
| --- | --- |
| `{ kind: 'detail', definition, usePage }` | `{ kind: 'detail', resourceType: typeVisualKey(provider, type), definition, usePage }` |
| a page id `omniview.…`, or one with other characters | an id of the grammar above |
| a page or definition made from a class, `Object.create` or a getter | a plain object with data members |

Admission checks the shape of the key. It cannot check that the type is in the plugin's catalog: the catalog is read from the plugin's backend after the bundle is admitted. A detail page that shows more than one type has no `resourceType` to give: make one page for each type.

What a plugin changes: add `resourceType` to every detail page and build against the new types. A bundle built before this change is refused as a whole, with the contract failure ("This plugin does not describe its pages in a way this version understands"). The Kubernetes and AWS plugins must take their change with the host release that has this one.

Why: the host needs to know which types a plugin already draws a page for (decision V5-7), so that it can serve its schema pages for the others.


## Apply uses a plugin's dry run and field patch

Nothing was removed. For a plugin that declares neither, `omniview/resource.apply.v1` sends the same whole-object update as before, and its preview now says "This plugin cannot preview a write." before "The server has not checked this change.". For a plugin that declares a patch, the host sends the fields that differ with what was read at each; an edit that a patch cannot carry is still sent as the whole object, and the question says so. The input of the action does not change. For one that declares a dry run, the preview and the question also list where the server would store something other than the edit, and a refused dry run ends a run before the question.

For every plugin: the question lists every change, where it listed the first 16 and counted the rest; an apply with more than 256 changes, or one at a path that cannot be shown, is now refused; and an edit of a `readOnlyPaths` place is refused. See [the apply entry](../actions/README.md).

## A page can apply an edit to the record it shows

A plugin's page could not run an action of the host. It can now run one: `runAction` with `omniview/resource.apply.v1` on one resource, with the input `{"object": …, "expectedRevision": …}`. Use it for an editor page that saves a whole edited object. Nothing else changes for a page.

- The request names the resource the page on screen shows, in the connection the page is read in, with the incarnation it read. The window refuses any other record before it sends anything, and the page reads `denied`. A page in the background, a held page, and a page that moved on to another record since it previewed are refused this way. A page that moves while the question is open has it withdrawn, and reads `denied` only when the host withdrew it before the person's yes; after the yes it reads what came of the apply.
- Pass plain data. The window reads the request once and refuses accessors, inherited members, and any member but `route`, `action`, `reference` and `input`. It sends a request it builds itself.
- The host asks the person every time, with the change list, as it does for the window's own apply. The question says that a page of the plugin asks. The other rules of a page's run apply: a decline is remembered for a short time, and a window has a few page questions open at once.
- The stable build refuses the apply, because its consent window cannot show a change list. A browser document cannot apply.
- `callAction` refuses the apply, as it refuses every action that changes something. Every other host action, the delete among them, stays refused to a page.

## Part 1: one service opens the data of a window, and the five source view methods are gone

Removed:

- In `backend/pkg/plugin/resource`: the Wails methods `OpenSourceView`, `SyncSourceView`, `RefreshSourceView`, `CloseSourceView` and `PullSourceViewEvents` of `ServiceWrapper` and of `Service`, with their rows at the audit gateway. The controller keeps the code under other names (`openView`, `syncView`, `refreshView`, `closeView`, `pullViewEvents`), which only the source arm of the data plane calls.
- The type `HostSourceViewOpened` (it is `viewdata.Opened`) and the operation names `resource.OpenSourceView`, `resource.SyncSourceView`, `resource.RefreshSourceView`, `resource.CloseSourceView` and `resource.PullSourceViewEvents` (they are `viewdata.OperationOpen`, `OperationSync`, `OperationRefresh`, `OperationClose` and `OperationPull`). `HostSourceViewRequest` is no longer a wire type: the controller takes it from the source arm.
- In `@omniviewdev/runtime`: the functions `OpenSourceView`, `SyncSourceView`, `RefreshSourceView` and `CloseSourceView` of the client that `@omniviewdev/runtime/api` exports as `ResourceClient`, and the type `HostSourceViewOpened` (it is `ViewDataOpened`). The pull was never exported.

Added: `viewdata.Service`, the one Wails service through which a window opens data. Every method has a row at the audit gateway.

Rows while a list loads. A reader of a `resources` binding is told the rows of the first snapshot while the plugin still reads it. There is nothing to ask for: the option `first` of the binding, the event `page` and `viewdata.StateOfPage` are gone, and a binding that names `first` is refused.

- The rows come as chunks of the one snapshot, in arrival order. The first chunk carries the status. The runtime shows it at once, stages the rest, and shows the whole list when the snapshot ends, so the table is drawn twice and not at every chunk.
- Until then the state is `loading` and `stale` with `coverage: "partial"`, the count is unknown and there is no `publication`. The rows are whole records. Show them, and neither count them nor act on them.
- A reset, a failure, a lapse of access or a closed view takes the rows back. The rows of a snapshot that ended stay through a reset, as before.
- A list that the host already holds gives only the whole snapshot.

A list needs a stream. The host no longer reads pages from a plugin whose resource provider states no source sessions: such a list is refused as `UNSUPPORTED`, and the message names the type. A plugin that uses the SDK's resource controller needs no change, because the controller streams every type that it lists. A provider written by hand implements `SourceProvider`.

| Removed | Replacement |
| --- | --- |
| `OpenSourceView(pluginID, { targetId, target, updates })` | `viewdata.Service.Open({ binding, projection, targetId, expectedProvider, expectedAuthority })`. `binding` is the text of a `resources` binding (`{"binding":"omniview.binding/v1","source":"resources","plugin":…,"connection":…,"type":…,"scope":…,"representation":…,"updates":…}`) or of an `object` binding. It names no provider and no authority: the host resolves the target itself, as `ResolveTarget` does for a page, and refuses what the catalog of the route does not hold. A reader that holds a target it resolved gives its `targetId` and both its `expectedProvider` and `expectedAuthority` (the runtime does on every open, a reconnect's included): the host answers `RESET_REQUIRED` when its own resolution is of another, so the reader resolves again and never reads one authority's rows under the label of a target of another. A `targetId` without both is refused as `INVALID_REQUEST`; a reader that holds no target gives none of the three. The reply carries the `target` the host resolved, and the runtime compares it with the one it holds. `targetId` is the label that the records carry, for a reader that holds a resolved target (`useResources` does); it goes when the label moves from each record to the view. |
| `SyncSourceView(pluginID, viewId)` | `viewdata.Service.Sync(viewId)` |
| `RefreshSourceView(pluginID, viewId)` | `viewdata.Service.Refresh(viewId)`. A read of the upstream that began within the last 5 s, and has not failed, serves the reader; a failed upstream is read again whenever a reader asks. |
| `CloseSourceView(pluginID, viewId)` | `viewdata.Service.Close(viewId)` |
| `PullSourceViewEvents(viewIds, since)` | `viewdata.Service.Pull(viewIds, since)`. Only an authenticated window may pull. |
| (new) | `viewdata.Service.Visible(viewId, visible)`. The host closes the view of a panel that stays hidden for 5 s (see "A panel that stays hidden has its view closed" below). |

The id of a view names it to the window that opened it and to no other: `Sync`, `Refresh` and `Visible` of another window's view find none, and `Close` of it is no error and no effect. The plugin is no longer named by these calls: the view says whose session it reads.

What the data plane tells a window changed in one place: an event that carries a status (`snapshotEnd`, `status`) carries `state` (`DataState`) too, for a view that reads a binding. The table of the source sessions (`viewdata.StateOfSession`) makes it, for the key of the binding and the audience of the reader, and the session says when it last read its snapshot to its end (`asOf`). The runtime does not read it yet.

What an arm refuses: an `object` binding that names a part (`subject.part`), and the source that no arm reads yet: `UNSUPPORTED`, naming the field.

How an `object` binding reads its object depends on the plugin's catalog:

- **The type declares the dimension that selects its ID** (`Dimension.SelectsID`, plugin SDK v0.58.0 or later). The binding is a point read. The host opens a source for that one record: every identity dimension takes the reference's value, the ID dimension takes `oneOf [id]`, and the open names the record (`SourceOpenRequest.Point`). A plugin on the SDK's `Controller` reads a snapshot with one `Get` and never lists the collection. A follow sends that record only: a plugin without a watch of one record may watch the collection, and the plugin SDK drops every other record before it reaches the host. The reader is admitted for that record alone (the reference grant), not for the collection, so a reader allowed to read only one record can bind it and no other. The host trusts the read only when the plugin confirms the point in its first frame. A plugin that does not confirm it fails the binding with `UNSUPPORTED` before any record, and a record that is not the point fails it with `PROVIDER_ERROR`. The open of a type that declares no read by ID (`get`) is refused with `UNSUPPORTED`. A complete read that finds no record is `not-found`. A point read is never served from a list the window holds, and never serves another reader.
- **The type declares no such dimension.** The binding reads the collection that holds the object, as before: every query dimension that is also an identity dimension takes the reference's value, and every other query dimension stays `any`, because an opaque id never implies a selection. The reader must be admitted for that whole collection and for the reference. The host keeps only the one object, and may serve it from a list of the same collection that the window holds.

When the catalog changes how an open binding's type is read (the type starts or stops declaring `SelectsID`), the host retires the binding at once: it fails with `RESET_REQUIRED` and holds no record, and the host never reads it the other way for the readers it admitted. Open the binding again to read it as the catalog now says. The retired binding stays failed even if the catalog changes back; a binding opened again reads a source of its own. Every source, a point read or a collection, also asks again before it asks its plugin to open (see "What each owner may read" below). A point read keeps none of the plugin's words about what it did not read: any limitation is the host's own sentence.

What a plugin changes: nothing. `useResources` keeps its signature and its behaviour, and reads through the same transport. A plugin UI that called `ResourceClient.OpenSourceView` and its three siblings reads through `useResources`, or, for a view that outlives a component, through the runtime's `openSourceView`. The `close()` of the view that `openSourceView` returns now answers a promise, which resolves once the host has answered the close and never rejects (the host retires the views of a window with the window, and a page can do nothing about a close that fails): a caller that ignores it is unchanged, and one that measures the host after a close waits for it.

The hooks. The runtime's store of the views of a window moves with the methods: `openSourceView` and the registry of views that `useResources` kept (the linger of 300 s, at most 16 views and 10,000 records, 30 s for a view that only a read ahead acquired) are one store now, in `packages/omniviewdev-runtime/src/viewdata/` (`store.ts`, `registry.ts`, `limits.ts`, `failure.ts`), and `useResources` and the new `useBinding` read through it. Nothing is removed from the runtime's entries by this change.

| Added | What it is |
| --- | --- |
| `useBinding(binding, projection?)` in `@omniviewdev/runtime/ui/v2`, and in the contribution runtime, bound to the contributor's plugin | Answers `{ data, state, refresh }`. For a `resources` binding `data` is the records; for an `object` binding it is the one record or none; for no binding (`undefined`) it is nothing, and `state.phase` is `idle`. A plugin's own pages read the data of their own plugin, as `useResources` does. The binding opens once its connection is ready and again when the connection is replaced. An equal delivery renders nothing. |
| `generation` in the answer of `useBinding` (`BindingResult.generation`) | Which delivery `data` came from, `0` before the host has answered. It goes up by one when the host delivers an answer and either that answer replaces `data` with another object, or the binding was not steadily `ready` on that data when it came: any status-only event since the last answer (loading, replaced, reset, failed, unavailable, denied, not found, a view opened again) counts, and then an answer that equals `data` is fresh too. An equal answer delivered while the binding is steadily `ready` on that data changes nothing and renders nothing. An event that tells only a status, and an answer that the host withholds, never move it. The runtime keeps `data` through a status of `loading`, `replaced`, `failed`, `unavailable` or `stale` and through a reset; what clears it depends on the source: a lapse of access (`denied`) clears the rows of a `resources` binding, the record of an `object` binding and the answer of a `read` binding; a `read` answer that is not found is cleared too, and an `object` record that the host removed is gone; a `graph` binding that is denied or not found loses its answer; a `schema` binding that is denied, or that `failed` or is `unavailable` with nothing confirmed, loses its answer. A later `ready` does not bring cleared data back: only an answer does. It means the same for a `resources`, `object`, `schema`, `read` and plugin-page `graph` binding; readers that share a binding's view see the same number, and it carries on, and never goes down, when the connection is replaced. After a withdrawal or any non-ready state, `data` is fresh exactly when `generation` is greater than the value you saw then: wait for `generation` to increase. After a withdrawal or a failure the next answer is always delivered: the host tells the next answer of a `graph`, `read` or `schema` upstream after a failed read or run or a withdrawal even when it equals the last. In steady state an equal answer is told to nobody, a refresh that the host takes included, so a refresh delivers only if the answer changed (or the binding was disturbed since the last delivery); a `resources` or `object` view is told a snapshot whenever it syncs or opens again, and afterwards only the members that changed. The runtime judges each answer by its own event, so a recovery payload that comes before the `ready` that follows it counts. A refresh is taken at most once in 5 s for an upstream, and only a `graph` or `schema` upstream that failed is read again whenever a reader asks; a `read` upstream floors failed runs too (`refresh()` within 5 s of the last run is served by it, whatever its outcome), so a refresh that is served by a recent read, or that finds the same answer in steady state, produces no new delivery: do not wait for one. When several answers are told before the readers are, each that changes the data counts, and the readers see the total. |
| `publication` in the answer of `useBinding` (`BindingResult.publication`) | Which snapshot the rows of a `resources` binding, or the record of an `object` binding, are of while the host vouches for them: one name for a snapshot and the changes that follow it, the same for every reader of the view, and another for the next snapshot, also one that repeats the same rows. Absent until the first snapshot ends, and from a reset, a resynchronisation, a failure or a lapse of access until the next snapshot. A binding of another source has none. Compare it, and read nothing in it. |
| The types `Binding`, `ResourcesBinding`, `ObjectBinding`, `BindingProjection`, `BindingResult` and `BindingData` | The value that a panel names what it reads with. The runtime writes the version of the format (`omniview.binding/v1`); a field that the binding's source does not define is refused by the host, and `state` says which. |
| `DataState` (`DataPhase`, `DataFreshness`, `DataCoverage`, `DataTruncation`) | The one state of a binding, in the words that the host tells (`viewdata.DataState`). `coverage` `unknown` is never healthy, and the error holds a code and the host's own sentence, never a plugin's text. The runtime also makes it where only it can: a snapshot that is awaited again is `loading` over the rows it holds, a lapse of access is `denied`, a view that failed to keep its events in order is `failed`, a view the host closed is `idle`, and a binding that is not open (no binding, or a connection that is not ready) is `idle`. |
| `listSourceStateOf(state, retry?)` and `detailStateOf(state, retry?)` | One mapping from `DataState` to the page contract's `ListSourceState` and to `DetailState`, so that no plugin writes its own. `idle` and `loading` are `loading`; `ready` is `ready`; `denied` is a `failed` list and a `denied` detail page; `failed` and `unavailable` are `failed`, with the host's sentence and the `retry` that is given; `not-found` and `replaced` are `not-found` for a detail page (`replaced` says that another object has taken the address) and failures of a list. A denial and `not-found` never get a `retry`. |

| Hook today | Replacement | When it moves |
| --- | --- | --- |
| `useResources({ pluginID, request, collection: true, live })` for a collection | `useBinding({ source: 'resources', plugin, connection, type, scope, representation, updates })` | The Kubernetes plugin's collection hooks move with its first data PR, and the AWS plugin's with its own. `useResources` has left the plugin entry (`ui/v2`) and the contribution runtime (see "`useResources` is gone from the plugin entry"); the main entry keeps it for the old app. |
| `useKindObject`'s name-scoped read of one object (plugin code) | `useBinding({ source: 'object', plugin, subject })` | The plugin moves it, after its catalog declares the dimension that selects the ID (`SelectsID`) for the type. Without the declaration, the host reads the collection that holds the object. |

A view that `useBinding` opens holds no resolved target, so the host gives its records the label it makes itself and tells it back with the open (`targetId` of the answer). A view of a binding that follows its source issues extension roots under that label, as a view of a resolved target does: see "The record" below.

Why: a binding is a value that any arm answers, and one service opens it. Open, sync, refresh, close and pull were five methods of the resource service that only a source session answered, and the arms that follow (a graph read, a read action, a schema) would each have added five of their own.

## A panel that stays hidden has its view closed

`viewdata.Service.Visible(viewId, visible)` has its effect. A panel is shown until its reader says it is hidden. A panel that stays hidden for `viewdata.HiddenPause` (5 s) has its view closed by the host, in every arm, as the reader's own close does, and the reader is told nothing: no delta, no status, and no word of the close. The view's place in its window goes back, and its upstream goes with its last view. A source session that loses its last reader stays for as long as the host has the memory for it (see "Idle sessions are kept by memory" below).

| Before | Now |
| --- | --- |
| `Visible` records the flag and does nothing with it | A panel hidden for 5 s has its view closed. A panel shown again within 5 s loses nothing. A reader that is shown after the pause asks for a view again: every call on the view that was closed (`Visible(true)`, `Sync`, `Refresh`) answers `NOT_FOUND`, as for any view that is gone, and the runtime opens another. `Close` of it is no error. |
| The graph arm read nothing for an upstream whose panels were all hidden, at once, and told `freshness: 'paused'` | The graph arm reads for a hidden panel until its view is closed, as every arm does. `viewdata.GraphObservation.Paused` is gone. No arm tells `freshness: 'paused'` of an open reader: the word is the plan's and stays in the surface, because a word that is removed is a new major. |
| A view that its page released lingered in the runtime for 300 s and kept following its source | The runtime's linger and caps are the same. A released view counts as hidden. A page that returns within 300 s sees the last rows at once. After 5 s hidden, or if the host answers `NOT_FOUND` sooner, the runtime opens a replacement and shows the rows as stale (`phase: 'loading'`, `freshness: 'stale'`) until its snapshot ends. A collection read through `useResources` is neither live nor synced while it waits. |
| `SourceViewClient` had no `visible` | `SourceViewClient.visible(shown)` (internal to the runtime). `PanelVisibility` and `usePanelVisible` are exported through `@omniviewdev/runtime/api`, not through `ui/v2`. The tab shell provides visibility for each tab. A plugin can use the API shim to mark its own subtree hidden. Visibility is the AND of all enclosing providers, so a plugin cannot override a hidden outer panel. |

## Read bindings: the output of a read action, kept current by what the action follows

A `read` binding answers a panel with the output of one read action. It is new: nothing is removed, and no hook reads an action's output today.

| Added | What it is |
| --- | --- |
| `useBinding({ source: 'read', plugin, action, target, params })` and the type `ReadBinding` (with `ReadActionTarget`) in `@omniviewdev/runtime/ui/v2` | Answers `{ data, state, generation, refresh }`. `data` is the action's output as a tagged resource value, absent until the first answer. Use a route and a reference for an instance action, a route and a type target for a type action, a route for a connection action, and an empty target for a plugin action. Each window may hold 16 distinct read bindings per plugin, including shared bindings. A plugin can have 64 read upstreams across all windows; joining one does not cost another upstream. Duplicate views in one window count once against that window's share, and each takes one of the window's 256 views, which every source shares (`resources`, `object`, `schema` and `read`) and which a retired window never gets back. Another window cannot consume those slots. A read view closes as soon as its last reader leaves, without a linger. |
| `Follows` and `MinIntervalMs` of the SDK's `action.Descriptor` (SDK v0.47.0), read by the host | While its description stays the same, an action with no follows runs once and again only on `refresh` (at most once in 5 s per binding, even after failure). `Follows.Self` runs the action again when its target record changes. `Follows.Types` with `Where` runs it again on changes to a followed type: everywhere, in the scope of the target (`target`), or in the scope whose dimension has the target's id as its value (`named`). Each followed type must belong to the connection's catalog and, for `named`, declare the dimension. Otherwise the host refuses the binding (`UNSUPPORTED`, naming `action`). Changes trigger runs at most once in `MinIntervalMs` (250 ms to 10 minutes, one second when omitted), one in flight and one owed. Nothing polls. |
| `graphquery.WatchConnection.Scope` | An optional scope for a watched connection (`any` or `oneOf` for each dimension). Changes outside the scope do not wake the watch. If the connection observes a type only as a whole, it cannot apply `oneOf` to that type. The host refuses that narrowing rather than watching every scope. |

The host checks each reader's target, action description and parameters before sharing an answer. If a new reader finds a changed action description, the host checks existing readers again and runs the action under the new description without waiting for a refresh. When an action starts or stops following types, the host closes its views with a `closed` reset. Each view reopens under the new sharing rule at the next refresh, reconnect or when shown again. A reader whose request no longer qualifies loses access.

A binding follows the types of its action as the window that opened it. The graph hub follows the live source of a type that the history does not record for the host and for a person's own native window only, and asks the window that follows. A native window of the host is followed and its answer is `live`. The page of a browser and a session of the audit gateway are not: their answer is `stale`, with the reason that changes to the type are not being recorded, and `refresh` reads it again. A type that the history records is followed for every window. Since the answer depends on the window, an action that follows types is read once for each window that holds the binding (the views of one window share one read), and every other binding stays shared by all the windows of the person. The first answer of a binding that follows a live source waits for the first listing of that source. A window that closes lets go of its watch and of its interest in the source.

The window can hold 64 watches and 64 live interests. Each unrecorded type in a watch takes one interest, even when the list is already open. At the interest limit the binding reports a `stale` answer with “This window is following too many live sources.” It retries automatically when enough interests are released.

Extension views cannot open `read` bindings. Like `callAction`, running an action from a contribution must follow a person's press. Plugin audiences cannot open these bindings either. The host accepts only finite reads without confirmation. Writes, destructive actions, streaming actions and actions with a `Confirmation` are `UNSUPPORTED`, naming `action`. A reveal stays a person's `runAction`.

The state is `loading` until the first run ends, then `ready` on success. An answer is `live` only while its follow holds. If nothing follows it, or the watch cannot cover every followed type, it is `stale`. The host gives a reason when the follow fails. A failed or unavailable run keeps the previous answer and can recover on a later run. `NOT_FOUND` clears the answer and reports `not-found`. Losing access clears the answer and reports `denied`. An answer longer than 1 MiB fails the run (`RESOURCE_LIMIT`).

The host audits the start and end of each shared read binding with its audience, opening window, plugin, connection and action id. The audit contains neither parameters nor answers. Automatic runs do not appear in Activity.

## Source views: the delivery of events to windows moves into the data plane (`backend/pkg/viewdata`)

Removed:

- The topic `resource/source-views` (`EventSourceViews`) and its rule at the audit gateway. A listener on it never hears anything now, and the gateway refuses the name like any other that no rule allows.
- In `backend/pkg/plugin/resource`: `source_delivery.go` and `source_budget.go` (now shared across arms in `backend/pkg/viewdata` as `delivery.go` and `budget.go`), `sourceDelivery`, `ViewWindows`, `HostSourceViewBatch`, `HostSourceViewEvent`, `HostSourceStatus`, `HostSourceViewReset`, `HostRecordRemoval` and `HostRecord`. The types are the same types in the package that every arm of the data plane shares (`viewdata.Batch`, `viewdata.Event`, `viewdata.HostSourceStatus`, `viewdata.HostSourceViewReset`, `viewdata.HostRecordRemoval`, `viewdata.HostRecord`, `viewdata.Windows`), because the delivery that tells a window their values is in that package and a package below the resource service cannot name a type of the service. `HostRecord` is made with `viewdata.NewHostRecord`, and `HostSourceStatus.copyCoverage` is `CopyCoverage`.
- `maxSourceWindowViews` (`viewdata.MaxWindowViews`: 256), and `isBrowserPage` (`invocation.IsBrowserPage`, one definition for the delivery and for the graph watch's nudge).
- In `@omniviewdev/runtime`: the types `HostSourceViewBatch` and `HostSourceViewEvent`, which are `ViewDataBatch` and `ViewDataEvent`. Their fields are the same.
- The benchmark `BenchmarkSourceViewDelivery`, which is `BenchmarkViewDataDelivery` with the same leaves.

Added:

- The topic `viewdata/batch` (`viewdata.EventViewData`) with the data `viewdata.Batch`: `events`, the events of the views that the window holds, in the order the views made them, and, in a page's pull reply, `cursors`. Everything else the topic did is as it was: one batch for each window at most every 100 ms, ordered by an emit lock, a reset, a resync, a denial, a failure and the end of a snapshot never left out, a byte budget for each window with its widening and its `degraded` mark, a bare event for a page of a browser and the page's own pull with a private cursor for each view.
- `viewdata.Event` carries one optional payload for each arm that is not a source session (`graph`, `read`, `schema`) and the one state of the binding (`state`, `viewdata.DataState`). No arm fills them yet, and the runtime does not read them.
- `viewdata.View`, the interface that a view implements to give its events to the delivery of its window (the view's id and owner, its pull cursors, whether it is closed, detached or replaced, and the upstream the host is asked about the recipient of its rows). The coordinator's views implement it. Delivery pins the upstream when it queues rows and asks it again at each hand-off, including replay. Rows without an upstream are refused. Only controls without rows, counts or coverage can outlive their revision.
- `viewdata.Item.Immediate`: an arm that has a rhythm of its own marks its events so that the delivery tells them at once, with what waits ahead of them, in order and within the window's budget, and adds no second delay.
- One status type for a source session. `viewdata.StateOfSession`, the table that maps what a session says onto a reader's `viewdata.DataState`, reads a `viewdata.HostSourceStatus` itself. The `SessionStatus` that the table took before the status moved into `viewdata` is gone, so no caller converts one to the other. A view's status is the session's status with the `degraded` mark of the view's window, and that is the status to map for a reader. The words a session says of its state are written once, in `viewdata.SessionState`; the resource package's `sourceState*` constants are those words.

Why: every arm of the data plane needs the same queue and the same byte budget for a window. A second queue would break the order of what a window is told and the budget of its bytes.

What a plugin changes: nothing. What a caller of the runtime changes: the topic and the two type names above. The old app's `useResources` and the runtime's `openSourceView` read the new topic and need no change. `PullSourceViewEvents` is replaced by `viewdata.Service.Pull` (part 1, above).

## Source views: a budget of bytes for each window, `degraded`, counters, and a refresh after an action run

Removed: nothing.

Added:

- A budget of bytes for the events of a window's views (`backend/pkg/plugin/resource/source_budget.go`): 4 MiB a second, with a burst of 16 MiB. The delivery queue of a window charges it with the bytes it already measures for the pending limit of 8 MiB, so there is no second count. An event that does not fit waits for the budget and is told in the order it was made: nothing is dropped, and the limits of the queue (8 MiB pending, 32 MiB for the views of a window) and their reset on overflow are as they were.
- The interval of a window's deliveries, 100 ms, is widened to 250 ms and then to 1 s while the budget holds a batch of `changes` back for longer than the interval. It returns to 100 ms once the queue of the window is empty and half of its burst has come back. A snapshot is paced by the budget but never widens the interval: a list of 5,000 Pods is 10.7 MiB, which the burst covers, and it is told as it was.
- `HostSourceStatus.degraded` (optional, in `@omniviewdev/runtime` and the Wails models). It is true on the status of the views the window itself holds while its interval is widened, and the host tells the window when it changes (an advisory `status` event of the view, and the `status` of its `snapshotEnd`). The status of a session, which every window hears of (`HostSourceStateEvent`, `HostSourceStates`), never carries it: one window does not learn that another is over its budget.
- Counters, sampled when the metrics are collected and registered with the host's telemetry (`telemetry.RegisterSourceViewState`, `omniview.source.*`): `upstreams` (by audience class and state, reading or lingering), `readers` (total and most on one upstream), `share_ratio` (readers for each reading upstream), `windows` (open and degraded), `window.bytes` (held and used, total and most), and `deliveries` (`coalesced`, `dropped`, `resync`). They name no window, view, session or caller.
- A refresh after an action run. When the history of runs says that a run of an action ended (`actions.RunObserver.Finish`, the one signal the host has for that; nothing else was added), the resource service refreshes the sessions of the run's plugin and connection that hold the run's target and send no updates, once for each session however many windows share it, and at most once in 5 s for each session: a run that ends inside that time is refreshed when the 5 s are over, by one timer that exists only while a refresh is owed. A session that does have updates is not refreshed. The refresh is admitted as any read of the rows is (the ticket of `lockAdmitted`), and a run that was refused or skipped (`actions.Dispatched` is false) refreshes nothing. Only the runs of one resource (an instance) are followed; a run for a type, a connection or a plugin is not.
- `actions.JoinRunHistories(histories...)`, in `backend/pkg/actions`: the recorder takes one history of runs, and the host now has two, the graph's and the resource service's (`resource.Controller.RefreshAfterRuns()`). The joined observer passes `Affected`, `Finish`, `ReserveFinish` and `BindResultReference` to each observer that has them. `main.go` joins them.

Why: a window that was told more than the host could keep up with grew its queue until it was reset, and nobody could see it happen; an action that changed a resource left a list that sends no updates showing the old rows until a person refreshed it.

What a plugin or the runtime changes: nothing. The runtime gains the optional `degraded` on `HostSourceStatus` and nothing in it reads that yet. A caller of `actions.NewRecorder` that passes one history changes nothing.

## Source views: sessions that linger, caps, and one batched topic for each window

Removed:

- The topic of a view. `HostSourceViewOpened.Topic` (`topic` of `HostSourceViewOpened` in `@omniviewdev/runtime`) is gone, and so are the topics `resource/source-view/<id>`: nothing emits them, and a listener on one never hears anything.
- `MIN_DELIVERY_INTERVAL_MS` in `@omniviewdev/runtime`, and the wait of 100 ms that the runtime kept between two deliveries of a view. The runtime delivers on the next frame after an event.
- The rule at the audit gateway that allowed every event whose name begins with `resource/source-view/`. The one topic below has a rule of its own.

Added:

- One topic for each window, `resource/source-views` (`EventSourceViews`), with the data `HostSourceViewBatch`: `events`, the events of the views that the window holds, in the order the views made them. The host tells a window the events of its own views only, resolved when it tells them (never when the view opened), at most once in 100 ms and at most 4 MiB at a time. A reset, a resync, a denial and a failure are in the batch like any other event, none is left out, and the events of one view stay in order. The window listens once, from its first view to its last (`listenToView` in the runtime), and tells the views apart by `viewId`.
- A window that is retired is told nothing, and what it had not been told is let go. A page of the browser (server mode) that has no events socket registered is told nothing, and when it can be reached again its views are built again: it is sent a reset and every row its views hold. Wails 3 has no way to address a page of a browser: what is emitted for a page reaches every page and every audit session. So a page is sent the topic with no data (a batch with no `events`), for all pages at once and at most once in 100 ms, which says that events are held; the page reads its own with the new call `PullSourceViewEvents` (`ServiceWrapper`; the runtime makes it itself and does not export it), naming its views and each view's private cursor from `OpenSourceView`. It is answered with the events of those views and of no other, a batch at a time, until it is answered with none; events stay held until the next call presents the advanced cursor, so a lost answer is given again. No row, view id or status is ever the data of an event that a page or an audit session hears.
- Linger: a session that follows its source (its updates are on, not `none`) and holds a snapshot stays open after its last reader leaves, with its one watch and its rows. A reader that returns joins it, once the host has asked about that reader, and is given the rows it holds. How long it stays is said in "Idle sessions are kept by memory" below. A session that reads once (`updates` `none`, which `QueryOnce` uses), one that never held a snapshot, and one whose access was lost close with their last reader. A session that fails while nobody reads it closes. A change of the connection's access, a stop of the connection, a new generation or binding of the plugin close it at once, as they close a session that has readers.
- Caps: at most 256 views for a window (`RESOURCE_LIMIT`). `GetSourceStates` counts a lingering session.

Why: the runtime kept a view for 30 s after the page released it, and the host closed the session at once, so a page that came back paid for a new watch and a new snapshot. The host told each window one event for each frame on one topic for each view, so a list of many views made as many listeners and as many deliveries, and the 100 ms between them was kept by the page, after the events had crossed the bridge.

What a plugin changes: nothing. What a caller of the runtime changes: nothing it exports; code that listened on the topic of a view (`Events.On(topic, …)` with the topic that `openSourceView` was given) now listens to `resource/source-views` and takes the events whose `viewId` is its own, or opens the view with `openSourceView`, which does it.

## One source session for each audience, not for each window

Removed:

- The window from the key of a source session (`sourceKey`, `boundSourceKey`, `recoveringSourceKey` in `backend/pkg/plugin/resource`), and `sourceSession.owner`. There is no flag that restores a session for each window.
- The opener's principal from the calls of a session. A session carried the principal of the window that opened it, which ends with that window.
- Host Go: `derived.Engine.NewHolder(owner)` and `derived.Holder.SetViews(n)`, and the owner that `sourceCoordinator.prepare` returned.

Why: a list that two windows read held two plugin watches, and a session that the first window opened could not outlive that window. A session is now shared by every caller of one audience, so the host holds one watch for one list however many windows read it, and closing the window that opened a session leaves the rows, visuals, search and refresh of the others.

Replacement:

- `access.AudienceOf(principal)`, in `backend/pkg/access`, says who shares. The host and every window are one audience (the person). The UI and the backend of one plugin are one. An agent is one for each session, and an automation one for each grant. Two callers of different audiences never share a session; a caller that names no audience, and an automation, are refused: no source view is opened for them.
- A session keeps the set of owners that read it (`sourceSession.ownerSet()`, `hasOwner`) with the interests each holds. Retiring a window takes it out of the sets, with its views, and closes a session only when no owner is left. Graph ingest, the connection policy and a window's list read one session.
- What each owner may read is asked of the owner's own principal, never of the session's. A reader that its own principal no longer admits is retired alone, with its views and the linked sources it keeps open: when a session binds again, and at every frame that gives rows (a change batch, a replacement snapshot, a reset), and before a refresh sends the snapshot the session holds again. Rows reach an owner in one way (`lockAdmitted` in `source_readers.go`): the host is asked about each owner of a view or of a linked source, once for each frame, and the answers stand for the critical section only if the session is still what it was when the host was asked (the same owners, target, stream and binding; if not, the host is asked again before any refusal is applied). A view copies rows out of the session, or is given a batch of changes, only for an owner that those answers admit, so the view's own retries and catch-ups, a failure's status, a direct sync and the warm attachment of a window's search all take the lock the same way, and `TestEveryPathThatHandsRowsToAReaderIsListed` lists every function that hands rows to a reader. The window boundary has no policy revision to keep an answer against. Each frame that gives rows checks the collection for each owner and, for a detail, the object as well. The search store of a window is fed only while the host admits that window. A linked source that follows is asked at its frames as a view is, and one that is read again on a timer has one timer for each source, counting the owners that keep it open; it closes when no admitted owner is left. The types that a session's rows link to are kept open for each owner that reads the session, as that owner (`visualDemand`: the key holds the owner), so a reader that is refused a type is not held it open because another owner of the session may read it. The derived store is still one for the host, and keys entities by address: what one window's demand loaded into it styles the rows of every window that holds those entities, as it did when each window had its own session. Scoping the derived store to what each window may read is left to the permissions work.
- Before a session asks its plugin to open a source (the first open, a refresh, a binding recovery, the reopen after a backoff), the host asks again about every interest that holds it, each as itself: a view or a linked source as at a frame, and any other (a read action's follow of a record, a query, a graph read) by the principal and the operation that let it in. A refusal is of one interest: it is dropped, its reads end with `FORBIDDEN`, and the source is opened for the others. A session that nobody is left to read, a lingering one included, closes, without an error to anyone. The principal the open is made as is asked last: the session's own, or, for an agent's session, which has none, a call that holds it and is admitted (the one it was last opened as while that one is). The refused readers are torn down before that principal is asked. The open of an agent's session lasts only as long as the call it is made as: it is abandoned, or its stream closed, when the call ends or is revoked while it is made, and another call is chosen. The answers hold only for the attempt, the binding and the set of interests (each as it holds the source) they were asked for: when any of those changes, every interest that could be refused is asked again. The exception is a principal that the host admits whatever it asks (its windows and itself): it is validated once per open, and that answer is reused through later joins and role changes. A source that loses readers through more than four rounds, or whose readers change so often that they are asked about more than 64 times in one open, fails with `RESET_REQUIRED` for its readers to open again. A reader that comes is no loss, so the panels of a page that start at once do not fail it. A follow of a record is also asked before every read, its first included, and one that is refused lets go of its source at once.
- A limit of this: a session does not subscribe to a change of policy. On a healthy, silent stream a view that was revoked keeps the rows already on the page until the next frame.
- A session runs under a principal of its own, issued with the session, of the audience's class and with no window. What a plugin sees as the requester of a session's calls is that class: `window` for the person (it was `host` for a session the host opened), `plugin` for a plugin, `agent` for an agent session. The one exception is the agent: the relay admits the call of an agent for the operation and the target it was bound to and knows no other principal, so the session that an agent's call opens acts with that call, as sessions did before.
- `derived.Engine.NewHolder()` and `derived.Holder.SetOwners(owners)`: the owners that have a view open on the session. A change is routed to each of them.

What a plugin or the runtime changes: nothing. A row still has a key for each window (`HostRecord.Key` holds the window), a view is the window's own and no other window can sync, refresh or close it, and every event of a view still reaches the window that owns it (on one topic for the window, see the entry above). The AWS and Vault plugins are pinned behind this host and need nothing.

## A detail reads the list that holds its object, and `QueryOnce` reads a live session

Changed:

- An `object` binding can read a synced, following list open **in the same window**. Other windows may share a list, but not a detail session. A list open only in another window never serves the detail. The route, authority, audience, plugin generation, binding epoch, representation and continuity must match. The list's scope must include the object, without a provider-side filter that could hide it.
- The host checks the reader's access to both collection and object at open, publication and delivery. A detail reading from a list gets only its chosen body fields, or the whole body if it requested no fields. Every reader is cut the same way: see "The record" below.
- When a replacement list omits the object, an incomplete snapshot means `unavailable`. A complete snapshot or an explicit deletion means `not-found`. When the window closes its last list view, the detail keeps reading list changes until its own stream begins. From then on, only the new snapshot and its subsequent changes supply rows. The switch itself produces no reset, status or replay. A changed object arrives as an ordinary change. If the list fails or expires first, the detail reconnects as after any loss of continuity. During the list's 30 s linger the plugin can have two watches.
- `QueryOnce` can reuse a list covering the requested scope only if the calling window has its own view on that list. A list open only in another window supplies neither rows nor provenance. Its snapshot must be complete and point-in-time. Only rows in the requested scope count toward the scan limit, before predicate evaluation. A following session must also be gap-free. A lingering session, one that owes an action refresh, or one that is not synced cannot cover a query. Set `delivery.fresh` to `true` for a new enumeration, for example when reading immediately after an action. This also skips in-flight reads.
- A query pins one revision. A later change or refresh does not withdraw those rows, but a retired binding or revoked grant still prevents delivery. For a wider source the host returns only the coverage, consistency and continuity guarantees: `limitations` is empty and `epoch`, `attempt`, `revision` and `observedAt` are empty strings. These fields could identify other rows or signal their changes. The returned rows keep their own `sourceRevision`. A same-scope read retains its source provenance.

Why: a detail opened its own watch of the whole collection beside the list that already held the object, and a query of a list that changes without pause was refused again and again.

No plugin change is required. A page needs no special handling for a detail moving to its own watch.

## Part 2: the flags of a page are one `DataState`

A page that read a collection through `useResources` derived its own flags from the words of the source's status: `isSyncing`, `isSynced`, `isLive`, `sourceError`, and the status and error of the query. `useBinding` answers one `state` (`DataState`) instead, and the host writes it once, from each owner's own words (`viewdata.StateOfSession`, with one test for every row). The page contract keeps `ListSourceState` and `DetailState`, and the runtime exports one mapping from `DataState` to each (`listSourceStateOf`, `detailStateOf`), so that no plugin writes its own.

| Flag of `useResources` | `state` of `useBinding` |
| --- | --- |
| `source.state` is `opening`, `snapshotting` or `resetRequired` (`isSyncing`) | `phase: 'loading'`, `freshness: 'stale'`, `coverage: 'unknown'` |
| `source.state` is `following` (`isLive`, `isSynced`) | `phase: 'ready'`, `freshness: 'live'`, and the coverage of the snapshot (`complete`, `partial` or `unknown`). A window over its byte budget is `stale`. |
| `source.state` is `finished` (`isSynced`) | `phase: 'ready'`, `freshness: 'stale'`, and the coverage of the snapshot |
| `source.state` is `failed`, or `sourceError` | `phase: 'failed'`, `'unavailable'` or `'denied'`, by the code of the error; `freshness: 'stale'`, `coverage: 'unknown'`, and `error` with a code and the host's own sentence, never a plugin's text |
| `source.state` is `closed` | `phase: 'idle'` |
| `resources.isPending` or `isLoading` before the first answer | `phase: 'loading'` (rows of a snapshot that is still read are `loading` and `stale` with `coverage: 'partial'`) |
| `resources.isError` and `resources.error` | `phase` and `error` of `state`, as for `sourceError`. A denial never has a retry. |
| `view.coverage` and `sourcePage.coverage`, which a page compared with `'complete'` | `coverage`. Only `complete` says that the rows are all of the list: `partial` and `unknown` never read as healthy. |
| `sourcePage.count` | not in `state`: the count is the data's (`data.length`). A partial enumeration says so in `coverage: 'partial'`. A source session says no truncation (`truncated`). |
| A page that tells a missing object from a failure by the error's code | `phase: 'not-found'` (the object is gone), `'replaced'` (another object has its address) or `'denied'`, which `detailStateOf` maps to `DetailState` |

What a plugin changes: a page that moves from `useResources` to `useBinding` reads `state` where it read these flags, and passes it to `listSourceStateOf` or `detailStateOf` for the page contract. A page that has not moved is unchanged. The main-entry `useResources` keeps its signature and its flags for the old app, and reads through the binding store.

## One cell vocabulary for lists, sections and documents

Added:

- `@omniviewdev/kit`: `CellView` and the cell types, which are the vocabulary `omniview.cell/v1`: `Cell` and one type for each of its 16 kinds (`text`, `status`, `age`, `elapsed`, `time`, `ref`, `none`, `number`, `quantity`, `ratio`, `tags`, `bool`, `finding`, `mark`, `sparkline`, `stackbar`). The kit also exports `isChipTone`.
- `@omniviewdev/runtime/ui/testing`: `admitCell`, `CELL_VOCABULARY`, `CELL_LIMITS` and the type `CellRefusal`. `admitCell` returns the cell, or the code of its first fault (`kind`, `field`, `cap`, `unit` or `role`), and never echoes what the plugin sent.
- The golden corpus, `packages/omniviewdev-runtime/src/ui/contract/cell-corpus/`: one JSON file for each valid cell and for each refused value. The Go projection of cells is written against these files.

Why: a list, a section and a document each drew the values of a plugin's own types (a cell with its text already formatted, four age formatters, three state cells). A cell is now data of one closed set, with amounts in the units of the signal vocabulary and no colour, function or node in it. The kit draws every kind, so the same cell is the same pixels everywhere, and the host can check what a plugin hands over.

Replacement: nothing is removed by this change, so a plugin changes nothing yet. A plugin that draws a cell in its own React code can use `CellView`; one that hands cells to the host as data can check them with `admitCell` in its tests. The first-party plugins' lists move to the vocabulary next, and the section contract of a detail page takes cells in a later change, with its own entry here.

## The rows of a detail section are cells, and a detail page has one layer

What breaks at run time: on a host with this change, a plugin that still sends the old shapes draws a DASH for every pair of a key-value section, every title and trailing value of a list section and every cell of a table section, and its list glyphs and row buttons are not drawn. The page, the headers, the tags, stats, bar, chart and donut sections and the custom tabs are unaffected, and no page fails. That is the Kubernetes plugin on `feature/ui-next` and the AWS plugin on `main` (the AWS pin covers types only: the host draws the sections at run time). Released builds (Kubernetes v0.21.2, AWS v0.1.4) do not use this contract and are unaffected. Vault draws no section. No plugin may take a host release with this change until its own sections are cells.

Removed from the detail contract (`@omniviewdev/runtime/ui/pages/v1`), by section kind:

- `kv`: `rows` were the kit's `KeyValueRow`. A row is `DetailKvRow`: `{ id?, label, cell, wide? }`. Removed: `value: ReactNode` (it is `cell`), `mono` (the `mono` of a `text` cell).
- `list`: `rows` were the kit's `ListRow`. A row is `DetailListRow`: `{ id, lead?, title, detail?, meta?, to?, tip?, removed? }`; `title` and `meta` are cells, `detail` is plain text, `to` is a `LinkTarget`. Removed: `title`, `detail` and `meta` as nodes, `icon` (a glyph before the title is `lead`: a `status` or `finding` cell, and no other kind), `aside`, `onActivate`, `selected` and `disabledReason` (a row that is a button, and a row with controls after it, are the plugin's own code and are not rows of this section). A row with `to` is one link: its title and trailing value are drawn without a link of their own, so a title that names another thing is a `ref` cell in a row with no `to`, and the link moves to `to` in a row with one.
- `table`: `columns` were the kit's `DataTableColumn`. A column is `DetailTableColumn<TRow>`: `{ id, header, width?, align?, keepEnd?, cell: (row) => Cell }`. Removed: `fit` (the first column names the row and keeps its words whole, a column with a `width` is fixed at it, the others share what is left), `text` (the host measures the cells), `sortKey`, `sortKind`, `hideHeader`, `required`, `defaultHidden`, `resizable`, `trail` and `lead`, and a cell that returns a node. `keepEnd` is kept: `(row) => number`, the trailing characters of a long `text` cell that stay whole. The tile that a column's `lead` made room for (a container's glyph before its name) and the tone of a whole row (AWS `emphasis`) are not carried: say the state in a `status` or `finding` cell of the row.

```ts
// before
{ id: 'status', kind: 'kv', title: 'Details', rows: [{ label: 'Selector', value: 'app=orders', mono: true }, { label: 'Owner', value: <Link to={to}>orders</Link> }] }
// after
{ id: 'status', kind: 'kv', title: 'Details', rows: [{ label: 'Selector', cell: { kind: 'text', text: 'app=orders', mono: true } }, { label: 'Owner', cell: { kind: 'ref', text: 'orders', to } }] }

// before
{ id: 'attention', kind: 'list', title: 'Needs attention', rows: [{ id: 'a', icon: <SeverityGlyph />, title: <Link to={to}>orders</Link>, detail: <Words />, meta: '2h' }] }
// after
{ id: 'attention', kind: 'list', title: 'Needs attention', rows: [{ id: 'a', lead: { kind: 'status', label: 'Error', role: 'error' }, title: { kind: 'text', text: 'orders' }, to, detail: 'two writes wait', meta: { kind: 'age', at } }] }

// before
{ id: 'parts', kind: 'table', title: 'Parts', columns: [{ id: 'image', header: 'Image', fit: 'flex', text: (r) => r.image, keepEnd: () => 20, cell: (r) => <Run text={r.image} /> }], rows, getRowKey }
// after (build the columns once, not in the render)
{ id: 'parts', kind: 'table', title: 'Parts', columns: [{ id: 'image', header: 'Image', keepEnd: () => 20, cell: (r) => ({ kind: 'text', text: r.image, mono: true }) }], rows, getRowKey }
```

Added: `DetailView.layer`, a node mounted once for the page, whichever tab is shown, inside the page's focus tracking and in a boundary of its own: a sheet or a dialog that a section opens goes there instead of being carried inside the first row of a card. The host reads it as an own data member, so a view whose `layer` is a getter has none. A list page has the same member, `ListPageViewV1.layer`, for the dialogs its row menus open.

The text of a `text` or `ref` cell may be up to 512 units (it was 128, a word's length: `CELL_LIMITS.text`; labels, status words and tags stay at 128 and tips at 512). A section value is a value that is read, not a word: an image reference (`registry/org/app@sha256:<64 hex>` is 110 to 160 units), a path, an object's name or an annotation is drawn, cut by its box with its whole in the tip, and is not refused for its length.

A length is never refused by a detail page: it is CLIPPED by the host, so a plugin does not truncate. A text over the limit of its member is cut to the limit and ends with `…` in its last place (the text is then exactly as long as the limit; a `keepEnd` column keeps its tail behind the mark). The limits: 512 units for the `text` of a `text` or `ref` cell, a `tip` and a list row's `detail`; 128 for a pair's `label`, a status, bool or ratio word, a `reason`, a tag's `text` and `value` and a bar part's label. A cell with more than 64 tags is drawn with its first 63 and a tag that reads `N more`. An empty optional text is left out (an empty tag `value` is no value: the tag shows its text alone; `admitCell` itself refuses an empty string, and a `text` cell with no text is refused as it was: say a missing value with the `none` cell). What is still refused, with its code in the log, is a wrong shape (a node or a number where a text is, a member the kind has not, a kind or a role or a unit that is not the vocabulary's) and a cell that costs more than the host's copy allows (8,192 values, or a list of more than 1,024). The cell contract, `admitCell` and the corpus are unchanged: a surface that does not clip still refuses a text over 512.

How the host reads these sections: every member of a row, a column and a cell is read as data (an own, enumerable data property: no getter is run), and a cell is copied and checked with `admitCell` once, when the host first meets the object, and drawn from the copy (a cell changed afterwards is not drawn again: give another object). A label, a detail and a tip are plain text (clipped as above). A refused value is drawn as the dash (a pair with no value, a list detail left out) and the console says its code (`kind`, `field`, `cap`, `unit` or `role`) once for each kind of section and code: never the section's id, never what the plugin sent. A row's `to` is checked as a cell's `to` is, and both accept a page target and a resource target. A view is drawn to limits (at most 64 sections, 128 pairs, 200 list rows, 500 table rows, 24 columns and 10,000 cells in all); a section over them shows its first rows and a fixed "N more not shown" line.

A link is the one thing a detail page drops without refusing the cell: a `ref` cell, or a chip of a `tags` cell, whose `to` the host cannot admit (a part over its limit, such as a resource id over 256 units) is drawn as its words with no link, and the console says `the link of a cell of a <kind> section was dropped` with the code; a cell of the wrong shape is still the dash.

Why: a section held the values of the plugin's own types, drawn by the plugin's own React code, so the host could neither check nor style them, and the same fact looked different in a list and in a section. A section is now data, in the one vocabulary the lists use.

Replacement: write each value as a cell (`{ kind: 'text', text }`, `{ kind: 'status', label, role }`, `{ kind: 'age', at }`, `{ kind: 'ref', text, to }`, `{ kind: 'none' }`). A node that no cell can say moves to a custom tab. The contract is not given a `contributionV2` export: the owner allows a break until the contract is snapshotted, and the Kubernetes plugin moves in the paired change; the AWS plugin moves in its own.

## Resource component descriptors removed from the host

Removed:

- Wails service `backend/pkg/plugin/ui` (`ServiceWrapper`) and its three bound methods: `GetPluginComponents`, `GetResourceComponents` and `GetResourceAreaComponent`.
- Host types `ResourceComponentStore` and `ResourceComponent`, and the `ui` plugin manager that filled them from a plugin's `components.resource` metadata.
- `@omniviewdev/runtime` exports `UIClient` (`@omniviewdev/runtime/api`), `useResourceAreaComponent`, the `ui` models namespace, and the flat models `GetPluginComponentsInput`, `GetResourceComponentsInput`, `GetResourceAreaComponentInput`, `ResourceComponent` and `ResourceComponentArea`.

Why: nothing reached them. `ui-next`, the old `ui/` and the first-party plugins never called the service, the hook or the models.

Replacement: none. A plugin that imported any of these removes the import.

`@omniviewdev/providers` drops the same surface: the `ui` export (`GetPluginComponents`, `GetResourceComponents`, `GetResourceAreaComponent`) and the `ui` model classes. There is no replacement.

## The schema arm: `resolveResourceSchema` is gone from `@omniviewdev/runtime/ui/v2`

Removed:

- In `@omniviewdev/runtime/ui/v2`: the function `resolveResourceSchema` and the type `ResolveResourceSchemaOptions`. A plugin page's own copy of it (`ui-next/plugins/loader/importBundle.ts` made one for each page load, bound to the page's plugin) and the entry in the list of names that a contribution is given none of (`ui-next/plugins/host/extensions/extensionRuntime.ts`, the Vite plugin's `withheldNames`) go with it: `useBinding` is bound to the plugin of the page, and to the contributor's.
- The runtime's own cache of schema reads (30 s, at most 8) and its lease of a resolved target: the host keeps one answer for every reader of a binding, and reads it again when the plugin's catalog changes revision.

Added:

- The source `schema` of a binding: `{ "binding": "omniview.binding/v1", "source": "schema", "plugin", "connection", "type", "path" }`. The host reads the type's default representation, as a list does, so a binding names no representation, target, provider or authority, and a request that holds a target label (`targetId`, `expectedProvider`, `expectedAuthority`) is refused for it. `path` is empty for the whole type and an RFC 6901 pointer into the body of a record of the type for one field. A projection that names anything is refused.
- In `@omniviewdev/runtime/ui/v2`: the binding type `SchemaBinding`, and the answer type `SchemaAnswer` with the types that it names (`FieldInfo`, `TypeOverlay`, `PathSegment`, `PathSegmentKind`, `BranchCondition`, `SchemaConstraint`, `SchemaFieldType` and `HostEvaluation`). `useBinding` answers a `SchemaAnswer` as its `data` for a `schema` binding, and nothing until the host has told it one.
- In Go, `viewdata.SchemaArm`, with the owner of the controller's resource catalog behind it, `viewdata.StateOfSchema` (the table of the catalog's words, one test for every row), the event kind `schema` and the payload `viewdata.SchemaPayload`.
- A schema answer, including its target and other metadata, can use **4 MiB minus 1 KiB** of JSON. The rest of the delivery batch is reserved for control and state. A larger answer carries only the failed state, `RESOURCE_LIMIT`: “The description of this data is over a limit of the host's.” A disconnect, plugin replacement or change of authority clears the answer and reports `unavailable`. When the route is available again, the host reads a fresh answer even if the catalog revision did not change. Only a stale state with an `asOf` date retains an earlier answer.

| Removed | Replacement |
| --- | --- |
| `resolveResourceSchema({ pluginID, target, representation, signal })` | `useBinding({ source: 'schema', plugin, connection, type })`. `data` is the `SchemaAnswer`: `status` (`available`, `absent`, `unavailable`, `unsupported`, `invalid` or `limit`), `root` and `document`, the editor's draft-07 document rooted at `root` with a `$ref`. The runtime roots it as `resolveResourceSchema` did. An answer whose document does not hold its root is `invalid`, with the code `INVALID_REQUEST`. `state` says how far to trust it: `ready` and `live` for an answer, `unavailable`, `failed` or `denied` for none. A new reader retries a failed read once; a failed view does not linger. |
| `knownObservation` and `unchanged` (a read that the host answers with metadata only) | None. The host does not tell a window an answer that equals the one it holds, by the bytes of its JSON, and `observation` says which read an answer is. |
| `RESET_REQUIRED` for a target that is no longer current | None. The binding names no target: the host resolves the type's default representation when it reads, and reads again when the plugin's catalog changes revision. |
| `useSchemaFields({ request, path })` for the fields below a position (the main entry's own hook) | Not changed. A binding with a `path` tells the field that the pointer names and the fields one tier below it; the main entry's hook keeps its own request, for the old app. |

What a list does: nothing. A list never opens a schema binding, and opening one makes no call for a schema: a panel opens a `schema` binding when it needs a schema, as the editor does when it opens (MNR-E3).

What a plugin changes: a plugin that imported `resolveResourceSchema` from `@omniviewdev/runtime/ui/v2` reads its schema through `useBinding` with a `schema` binding. The Kubernetes plugin moves in the PR that moves its data hooks (V3 PR 11), and no other plugin PR re-vendors the host between this change and that one: until then a re-vendored host breaks the editor's schema help of that plugin, which is why neither is done alone. `useEditorSchema` and `useSchemaFields` in the main entry are the old app's, and stay.

Why: one path for schemas. A plugin page asked for a resolved target, then for its schema, and the runtime kept its own cache and its own fence against a target that changed under it. The host holds the answer once for every reader, tells a window only what changed, and reads again on the event that says the catalog changed.

## `useResources` is gone from the plugin entry (BREAKING)

Removed:

- In `@omniviewdev/runtime/ui/v2`: the function `useResources` and the types `UseResourcesOptions` and `AcquiredResourcePage`.
- In the copy of the entry that a contribution's view is given (`ui-next/plugins/host/extensions/extensionRuntime.ts`): `useResources`, which was bound to the contributor. `useBinding` is bound to the contributor as `useResources` was.
- The surface items `export:useResources`, `export:UseResourcesOptions`, `export:AcquiredResourcePage` and their members, from `host/ui-runtime@2`. The owner chose a straight removal, with no new major: the surface gate records it in `approvedRemovals` (`packages/omniviewdev-runtime/scripts/surface.ts`, V3 PR 14b, PR 1505), and the snapshot moves to revision 13.

Release: the first host release after v0.36.0. A plugin built for an earlier one that still reads `useResources` from `@omniviewdev/runtime/ui/v2` is given `undefined` for it by the loader and fails with "is not a function" when its page first renders: the host does not read a bundle's text for removed names. A contribution that names it does not build (the published types no longer have it).

The main entry kept its own `useResources` for the old app until host v0.38.0, which removed it with that app (`docs/contract/MIGRATING.md`).

| Removed | Replacement |
| --- | --- |
| `useResources({ pluginID, request, collection: true, live })` | `useBinding({ source: 'resources', plugin, connection, type, scope, representation, updates })`. `data` is the records; `state` is the `DataState`. |
| `useResources({ pluginID, request, collection: false })` for one page of a collection | None that is a cursor page. A projection selects the fields of each record, not a page of records. The rows that a `resources` binding shows while its snapshot is read are not cursor pagination. A reader that needs one page by cursor has no direct replacement on the plugin entry. |
| `useResources` for the one object of a detail page | `useBinding({ source: 'object', plugin, subject })`. |
| `resources.refetch`, `refreshAcquiredPage` | `refresh()` of the result of `useBinding`. |
| `UseResourcesOptions`, `AcquiredResourcePage` | `Binding`, `ResourcesBinding`, `ObjectBinding`, `BindingResult`. Part 2 maps the flags. |

The Kubernetes plugin's last read through it moved with `Kind detail object reads through an object binding` (omniview-plugin-kubernetes #468), and the AWS plugin's with V3 PR 15 (omniview-plugin-aws #31). Neither imports it. The Vault plugin never did, and the Containers plugin imports it from the main entry.

## The action parameters dialog draws with `SchemaForm`

Removed, in `ui-next/plugins/host/actions`:

- `objectDraft`, `parameterDraft` and the draft types only they used (`ObjectDraft`, `ParameterDraft`, `TypedDraft`), and the `ObjectFields`, `ArrayFields`, `ChoiceEditor` and `TypedEditor` editors of `ActionParameters.tsx`. `ActionParameters` draws the kit's `SchemaForm`. The dialog is the one place that moved: every action that takes input opens it through `ActionDialogs`, from whichever menu, palette entry or bulk run started it.
- `readParameters(draft)` is `readParameters(schema, draft, revision)`: it reads the draft of the form against the action's schema. The issue codes `choice`, `invalid-key`, `duplicate-key` and `undeclared` are gone (the form checks the names of free-form members, and a value the schema gives no type is any JSON value); `type` and `inexact` are new.

Added: `schemaModel.ts` (`schemaFields` and `schemaAdditional`, the pure map from an action's input schema to the kit's field model).

What a person sees:

- Every input the old dialog took is still entered here. A free-form member of an open object (Helm `values`, a debug container's `env`, and the top of an open schema) is a row of a name and a value, with Add and Remove; a name is checked (not empty, not a declared property, not used twice). A value or a list element the schema gives no type (the `groups`, `filters`, `namespaces` and `sources` of the RBAC actions) is JSON text, checked as it is typed: `""` is an empty string.
- A text without choices is several lines: a pasted multi-line command is sent as it was typed. Ctrl+Enter (Cmd+Enter) sends from it; Enter is a line break.
- An empty text is a value, apart from no value: an optional field that has a value has an Unset command, which leaves it out of the input. An optional list that was added to and emptied again is left out, as if nobody touched it.
- A number is a text field, read exactly as before (signed and unsigned 64-bit, decimal bounds). An integer is an integer literal only, sent as an exact integer (`2e0` and `2.0` are refused, never sent as a double). A decimal or an exponent that a double would round (`9007199254740993.0`, `1e-400`), and a whole double past the safe-integer range (`1000000000000000100.0`, `1e300`), is refused with "This number cannot be sent exactly.". A JSON value holding such a number is refused the same way. A boolean and a string with `enum` are a choice; choices that would read alike (`""` and `"(empty)"`) are written as JSON strings.
- An object or list that the schema requires is sent when nobody touched it (`{}` or `[]`), and the fields it owes are asked of its members, as before.
- `Preview`, `Continue` and Enter in a one-line field all go through the form's own gate. They read the one draft the form reports and send or preview exactly that input.

What a plugin changes: nothing in the contract.

Why: one form system for schemas (decision V5-17). D4 has no secret, default or condition keyword, so none is mapped; a secret parameter would need a keyword the SDK does not have. `ui-next/plugins/host/actions/pluginActionSchemas.test.tsx` maps every action input of the Kubernetes plugin's catalog (a snapshot in `testdata/`, with the plugin commit it was taken at, in neutral words since the host holds no plugin vocabulary) and fails if any property is dropped or cannot be drawn.

## The record: a display name, facts, a body cut to what the reader names, and no route or label in each record

Changed:

- A record that a view tells a window (`viewdata.ViewRecord`, in `Event.records` and `Event.upserts`) no longer carries `route` and `targetId`. A view tells them once: the answer to its open has `targetId` beside `target` (`viewdata.Opened.TargetID`), and the event that ends each snapshot has `route` and `targetId`. The runtime gives each record the two before a page reads it, so `HostRecord` keeps `route` and `targetId` for every page, and no page changes. A record that a get or a page of an enumeration returns is still a `HostRecord` with both: the caller of those named no view. That is about 80 bytes off every row of a list.
- A reader that names `fields` in its projection is told those fields of each body (RFC 6901 pointers, a list index among them) and no others, whatever it reads: a `resources` binding, an `object` binding served from a list or from a stream of its own. A cut record has `coverage.kind: 'partial'`. `coverage.projectedFrom` gives the coverage kind before the cut. The source's reason and limited paths are preserved. A cut of a complete record has the reason `Reader projection.`. A conditional action can use the fields that arrived, subject to the original coverage limits; a field left out by the cut is not evidence of absence. The host cuts a copy of the body, so other readers and the session still see their own records. A reader that names no field, including `useResources`, is told the whole body.
- `extensionRootOf` gives a root for a record of a view of a `resources` or `object` binding that follows its source, under the label that the host opened the view with. If the authority changes, the host resets the view with a new target label and route. The runtime retires the old roots and issues new ones for the replacement snapshot.

Added:

- `displayName` on a record: what the plugin called the object (`SourceObservation.DisplayName`), and empty (absent from the JSON) when it gave none. A reader that names no field is told it. A reader that names fields is told it when its projection names `displayName`. A record of a type that its plugin declares sensitive (`History.Sensitive`) has none, whatever the reader names: the host's search names such a record by its id, and a page does the same.
- `facts` on a record: the derived facts that the reader's projection names and the object's type declares, as plain JSON values (a string, a list of strings, a map of strings, a boolean or a number). A reader whose projection names none is told none, and a name that the type does not declare finds nothing: a session keeps the facts of a record only when they match the declaration of its type (the host drops a set that does not, and keeps the record), and the reader is told those it names. A type that its plugin declares sensitive for the history (`History.Sensitive`) is read the same way: the history keeps none of its facts, and what a reader is told of it is what the type declares and the projection names.
- In `@omniviewdev/runtime/ui/v2`: `HostRecord.displayName` and `HostRecord.facts`, both optional, and the type `HostFactValue`. In Go, `viewdata.ViewRecord`, `viewdata.Opened.TargetID`, the members `route` and `targetId` of `viewdata.Event`, and `viewdata.Projection.TakesDisplayName`.

What a plugin changes: nothing. A plugin that reads a record through `useBinding`, `useResources` or `extensionRootOf` meets `route` and `targetId` where it always did, and may read `displayName` and `facts`. A page that gives a projection with `fields` is now told only those fields, and reads the rest from a whole-body reader (an `object` binding with no projection). The plugin's headings and tab titles read `displayName` in the Kubernetes data PR (V3 PR 11), and the facts of a Secret in the PR that moves its certificate card (V3 PR 13).

Why: the 25% budget for a list of five columns (`docs/views/budgets.md`) was out of reach while each record repeated what its view says once, and a reader that draws five columns was told whole bodies. A page also had no name for an object but the id of its address, and no fact that the plugin derived.

The ui-next shell mounts no React `PluginContext` around plugin code, so the plugin of a graph binding is bound when the bundle loads: the loader (`ownerRuntime`, `ui-next/plugins/loader/importBundle.ts`) gives each bundle a `useBinding` that names the plugin the bundle was loaded for, as it does for `callAction` and `telemetry`, wherever its code runs (a page, the sidebar, an outlet, a hover card, a menu, a panel session, a warm-up). The bindings of every other source name that plugin too ("A binding names the plugin whose bundle reads it"). A contributor's view has its own copy of the runtime, whose `useBinding` throws `Extension views cannot read the graph.` The plugin name is an attribution and no proof: any code in the window's realm can still call the bound service by hand and name any plugin, or omit the plugin and get the window's reach.

A plugin's page reads the graph with `useBinding({ source: 'graph', read, request })` for `neighbourhood`, `find`, `coverage`, `info`, `history` and `changes` (`PluginGraphBinding`). The runtime writes the page's plugin into the binding (`plugin`), and `useBinding` refuses a graph binding outside a plugin's page (`UNSUPPORTED`). The host holds a binding that names a plugin to that plugin's own connections (another plugin's name is `INVALID_REQUEST`, whether or not it exists), forces links off, tells the trimmed detail (no stubs, no runs), and keeps its upstream apart from the window's own and from other plugins'. The plugin name is an attribution and no proof: a page has the window's reach until the permissions phase gives pages an identity. `history`, `changes` (both feeds, `GraphFeed`) and `info` are followed and their state is `live`: they read recorded state only, so they hold no live interest. `neighbourhood`, `find` and `coverage` are snapshots and are never followed: their state is `stale`, they hold no watch, nothing wakes them, and they are read again only when you call `refresh` (docs/graph/MIGRATING.md, "`ctx.graph` replaces `ctx.history`").

## A binding names the plugin whose bundle reads it

Changed, in the new UI (`ui-next`):

- What a plugin's bundle imports to read or open something of a plugin acts for the bundle's plugin, wherever the code runs and whatever it is passed: `useBinding` (every source, as `graph` already did), `useResourceTypes`, `useConnections`, `listConnections`, `useConnectionReadiness`, `useConnectionMetadata`, `useResolvedResourceTarget`, `useMetricCatalog`, `useMetricObservation`, `useTableMetricObservation`, `useSignalCatalog`, `useSignalQuery`, `useTableSignalDemand`, `useSignalEvents`, `openSignalLogs`, `openLogSession` and `pluginData`. A contributor's view already did. Plugins are trusted code; this keeps a mistaken ID from reading another plugin, and is no isolation between plugins.
- `useBinding` takes a binding and a projection as data alone: their own enumerable data members. A getter is not run, and a `toJSON` or a member of a prototype is not read. A binding that lacks what its open reads is answered as unsupported.
- The host's own pages still name the plugin they read.
- A bundle of a plugin's dev server says once, in the console, that a call named another plugin.

What a plugin changes: nothing, if its bindings are plain objects and it names its own plugin.

## The host lists a type that no page of its plugin claims

Added, in the new UI (`ui-next`):

- Two page ids of the host's in every plugin's route space: `omniview.schema` (`{ type }`), the host's list of a type, and `omniview.schema-object` (`{ type, id, scope.<dimension> }`), the page of one object. The value of a dimension is written after a `=`, so that an empty one stays in the route (`scope.bay: '='`). An address whose scope names a dimension twice, or a dimension with no name, has no page. "The host shows an object of a type that no page of its plugin claims" below says what the second draws.
- `BindingProjection.noBody` (`@omniviewdev/runtime/ui/v2`, and `viewdata.Projection.NoBody` in Go): a reader that says `{ noBody: true }` takes of a body only the `fields` it names, and each record has an empty body when it names none. A reader that names nothing still takes whole records.
- A list is claimed by a `list` or `filter-list` page of the plugin that names the type in `resourceType`, and by a `detail` page that names it and whose `definition.list` names a page. An object is claimed by a `detail` page that names the type. One page is enough; their order does not matter. A page claims only types of its own plugin's catalog.
- The host serves `omniview.schema` for a type of the catalog with no claim on its list and no `Presentation.List: "none"`. Its columns are the name, the identity dimensions, the status where the type says how to read one, the age where `createdField` is set, then `Presentation.Columns` (a column that draws the creation time is the age). Its view takes of each body only what the columns draw. A record that its source read only partly has nothing in the hinted columns. A column of priority 1 starts hidden in a window under 1440 px wide.
- A leaf of a plugin's sidebar may open `{ page: 'omniview.schema', params: { type } }`.

Changed:

- A link to a resource, `openResource` and a resource row of the palette now open `omniview.schema-object` where the plugin's `palette.resourceTarget` answers `undefined` (or the plugin has none) and no detail page claims the type. Before, they opened nothing. A mapping that throws, or answers something that is not a page of an object, opens nothing, as before.

What a plugin changes: nothing, if every type it draws is named by the `resourceType` of its pages. A list page of one type that names none is not a claim, and the host serves its own list beside it.

## The host shows an object of a type that no page of its plugin claims

Added, in the new UI (`ui-next`):

- `omniview.schema-object` draws a read-only page: identity (name, scope, age), the status word with its role, the conditions, one object tree for each other top-level field of the body (in the order the record holds them), a Raw tab (YAML) and the host's Relationships section. It serves no route of a type that a `detail` page claims, and no route whose scope is not exactly the identity dimensions of the type.
- The page reads the object with an `object` binding. It reads the schema of the type only for the Raw tab and for an edit, so the trees show values without field help.
- A type with no `selectsId` query dimension would be read as its whole collection. The page reads no record of it, shows the identity of the route and says why. It does the same for a type with `history.sensitive`. Of a record that its source read only partly it draws no value and no relationships.
- `ObjectBinding.require: 'pointNotSensitive'` (`viewdata.ObjectBinding.Require` in Go): the host reads only if its own catalog says, at every open, that the type selects by ID and is not sensitive. It refuses otherwise (`UNSUPPORTED`) and ends an open view when a later catalog says otherwise. A binding without it reads as before. The page sends it.
- `Dimension.selectsId` and `ResourceType.history.sensitive` (`@omniviewdev/runtime/ui/v2`): members the host already sends, now declared.

What a plugin changes: nothing. A type gets the values on this page when it declares `Dimension.SelectsID` and its plugin serves point reads.

## A person edits an object on the host's schema page

Added, in the new UI (`ui-next`):

- `omniview.schema-object` offers Edit, as a form or as YAML, where the type declares a `mutationUpdate` capability and the record is whole, in the type's default representation, and has a revision and an incarnation. Where it cannot, the page says why. A sensitive type, a type that is not read by ID and a partial record offer no edit.
- Review asks `omniview/resource.apply.v1` for its change list through `Service.Preview`. Continue runs the apply lane, and the person approves in the consent window. The page writes by no other path.
- A change of a `Presentation.ReadOnlyPaths` path, or of a field that the schema marks `readOnly`, is refused before the host is asked, and the page names the path. The host refuses a `ReadOnlyPaths` change itself; the schema's mark is checked by the page only.
- The draft is held in memory only, for one tab's page. It stays while the plugin or the connection recovers. Only the places the person changed are put onto the latest record. A place that changed underneath is a conflict that the person answers.
- The apply's parameters may name the representation the object was read in (`representation: {id, revision}`). The host refuses the object read in another one (`CONFLICT`).
- The host's editor document of a schema (the `schema` binding's `document`) now says `readOnly` and `writeOnly` where the schema does.

What a plugin changes: nothing. A type can be edited when it declares the update and its plugin serves point reads.

## The Kubernetes plugin's page of a custom resource is gone

Removed, in the Kubernetes plugin, which takes this change with the host release:

- Its page of a custom resource, page id `custom-resource`. The host's schema pages show custom resources.

Changed:

- The sidebar's Custom resources group lists the catalog types grouped as custom resources and opens the host's list of each.
- A link to a custom resource opens the host's page of the object.
- A tab saved on the old page opens the plugin's Overview, which still records the connection in Recent. A schema page opened directly does not record it.

See [the guide to schema pages](schema-pages.md) for what a type declares.

## A binding says which snapshot its rows are of

Added, in `@omniviewdev/runtime/ui/v2`: `BindingResult.publication` (see the table of `useBinding` above).

What a plugin changes: one that works out which snapshot its rows are of, from the array of records or from the states around it, reads `publication` in its place and deletes that code.

## A list keeps its selection column while its rows are not current

Changed, in the new UI (`ui-next`): while the rows of a list load, are the first page of a snapshot, are read again or are stale, the table keeps the selection column that the page offered on its last current rows, and its checkboxes do nothing. Before, the column went whenever the page withdrew its actions, and a page that withdrew them on a first page was remembered as one that offers none.

What a plugin changes: nothing for a list that was seen before. For the first time a list opens there is nothing to remember, so a page that will offer an action on current rows offers it from its first rows, and refuses it for each row (`delete` answers `false`) until they are current.

## Column hints are kept, and write-only values are not drawn

Changed:

- The host keeps what it found of a type's presentation for as long as the catalog's revision, the type's representation and the authority are the same. It no longer asks for the schema to be fresh. A new reading that says otherwise, or fails, takes it back.
- Opening a list reads the schema of the type beside it, once for every reader, where the type's presentation names a value and its history is not sensitive. No row waits for it. A list visited before the host has read the schema takes its columns when the host says, once.
- `Presentation.StatusConditions` is served with `ConditionsField`. The list has a Status column and the object's page a status, from the word of the first listed condition that the record has, else from `StatusField`.
- The host lists where the schema marks values `writeOnly`, and its pages of one object do not draw them: the overview, Raw and the edit form. A record that holds one is not edited as YAML. Saving it needs a plugin that takes field patches (`mutationUpdate` with `patch`). Until the host has read the schema, or where it cannot, the page of an object draws no value of it. This is what the screens draw, not an access boundary.
- A write through the host (`apply`) of an object whose plugin reads schemas is refused, before the person is asked, when the schema cannot be read and the host has no earlier reading of the type as it is now. A typed value may replace a write-only value that is stored empty.
- An update sent through the `Mutate` call, by a window, the host or a plugin with a borrowed connection, is held to the same rule as `apply`: of a type whose schema marks a write-only place the host reads the stored object first and sends the update only at that revision. The whole object is refused when a write-only value is stored: to change such an object, send a field patch (`patch`), which may change unmarked fields freely and a stored write-only value only by setting a new one at its own place. It is also refused when the schema cannot be read and the host has no earlier reading of the type as it is now, when the stored object cannot be read, when the catalog or the schema changes while the write is checked, and at another revision it conflicts. An agent may not read inside its update, so an agent's update of a type that marks a write-only place is always refused.
- The answer of the bound `Catalog` call is `{ catalog, writeOnly }`. In `@omniviewdev/runtime`, a type has `writeOnly` and a `mutationUpdate` capability `patch`.
- The host's apply refuses, at preview and at run, a write that would remove, replace or move a stored write-only value: of an object that holds one it sends a patch only, and no change in it may cover such a value but a new one at the marked leaf. This holds whoever builds the object.

What a plugin changes: nothing. To have a status read from conditions, a plugin built on an SDK that has `StatusConditions` declares them.

## The host's schema pages open their connection, and say more of an object

Changed, in the new UI (`ui-next`), for `omniview.schema` and `omniview.schema-object`:

- A page on screen whose connection is not started when it opens starts it, as a plugin's page does; a tab that is not shown starts nothing. A refusal is said on the page, and Retry starts the connection again. A connection stopped while the page is up is not started again until the person returns to the tab: as with a plugin's page, showing a tab again starts its stopped connection, one the person disconnected on purpose too.
- The page of one object has the status in its header, a line of its type, scope and age, and its path leads back to the list of the type. Write-only values are in neither.
- A list takes the columns that the catalog gains while it is up.
- A type that the window's catalog does not hold is read from the catalog again, once, before the page says it is not available. The host does not tell a window that a connection's types changed.

What a plugin changes: a page of its own that was kept only to open a connection, or to say these of an object, can go.

## Counts are a source of their own

Added:

- The source `counts` of a binding: `{ "binding": "omniview.binding/v1", "source": "counts", "plugin", "connection", "types", "scope" }`, with 1 to 256 types. In `@omniviewdev/runtime/ui/v2`: the binding type `CountsBinding` and the answer types `CountsAnswer` and `TypeCount`. `data` has one row for each type: `count`, with `approximate` when it is an estimate, or a `reason` (`loading`, `noAccess` or `unavailable`).
- The host counts the rows it already holds, for a page or for the graph, and tells the answer again when they change. It opens no stream for a count, and a type that nobody holds is asked of the plugin once. It works the same in a build with no graph store, and counting a type does not make the graph record it.
- In Go, `viewdata.AnswerArm`, the one arm of every source whose answer is one value: `viewdata.SchemaArm` and `viewdata.CountsArm` are the two of it. `NewSchemaArm` takes what it took.

| Before | After |
| --- | --- |
| a `graph` binding of the read `find` in its count mode, one for each namespace, asked again by the page | one `counts` binding, with the namespaces in `scope`, which the host follows |
| a page that publishes how many rows its list has, for the sidebar to read | nothing: the host counts the rows of the very list the page reads |

What a plugin changes: one that counts types for its sidebar or before a prefetch moves to a `counts` binding, and deletes its own memory of counts. The count mode of `find` stays for the agent tools and a plugin's backend.

Why: the graph has no answer for a type it does not record, and its answer to a page is not followed. The host holds the rows, so a count is the size of a list it already has.

## Idle sessions are kept by memory, and a failure says what it asks for

Changed, in the host:

- A session that follows its source stays open after its last reader, for as long as the idle sessions of the whole host hold no more than 256 MiB together. A list has no timer: the one that was left longest ago closes first when the host needs the room, and a session with a reader never closes for another. A session of one object (an `object` binding, or a scope that names one object by its ID) also closes when it has had no reader for 2 minutes: it holds one row, so the memory never bounds it, and the watches that it keeps at the source would add up with each object that a person passes. One that no reader can ask for again (of an object that a closed window showed, of an agent, or of an older contract) closes with its last reader. `sourceSessionLinger` (30 s) and `maxSourceSessions` (64 for a connection) are gone, and so is the refusal of a list because a connection had 64 sessions (the reason `connection_sessions` of the span `viewdata.open`).
- What is read in the background (graph ingest and its watches, checks, plugins and agents) has an allowance of its own, as large as that of the pages, for what is open and for the bytes read at once. Neither can use up the other's.

Added:

- `class` on `AppError` and on the `error` of a `DataState`: `denied`, `offline`, `retrying`, `busy`, `invalid` or `internal`. The code says what happened, and the class says what to do. In Go, one table (`apperror.ClassOf`) gives every code its class, and a test fails for a code that is raised and is not in it. `RESOURCE_LIMIT` has two: `invalid` for a request that is too large, and `busy` for a host at a limit of what it does at once.
- The runtime asks a busy host again by itself, for about 16 s, on a first open too, and a reader keeps the rows it has meanwhile.

| Before | After |
| --- | --- |
| a list of codes that a page compares to decide whether Retry helps | `state.error.class` |
| `RESOURCE_LIMIT` with `recovery` `correctRequest` for a host that is busy | the same code with `class` `busy` and `recovery` `none` |
| "Narrow the scope and try again" for every limit | that a smaller scope helps, for a request that is too large, and nothing to change for a host that is busy |

What a plugin changes: a test that builds a `DataState` with an `error` gives it a `class`. A page that reads `error.code` to decide what to offer reads `error.class`.

Why: a page could be refused because of work that nobody on it asked for, and the words it was given told the person to change a request that was right.

## A source that lost its server says so early, and comes back by itself

Changed, in the host:

- A changed coverage is told with a `status` event, also when no row changed with it. A source that reports `unknown` for as long as its server is quiet is heard at once, and no longer has to change a row to be heard.
- A source that ends with a failure is opened again by the host while somebody reads it: after 5, 10, 20, 40 and then every 60 seconds, each up to a quarter longer, and from the start after it held for a minute. A page is told nothing of an attempt that fails too. It was opened again only when its stream broke, three times, and then waited for a person. A refusal (`denied`), a request that the source cannot serve (`invalid`) and a source that is read once are not opened again by that rule, and neither is anything of a connection that is stopped.
- While a server does not answer the check of its connection, the host opens no source of the connection again. The first check that is answered opens again what failed and a page shows, once, also what is read once or was refused (`denied`). The sources of a connection are opened at least 200 ms apart, and those of a plugin at least 25 ms.
- The check of a connection runs every 10 seconds while a window reads a source of it that is followed (30 otherwise, and while its rows change), and at once when a source loses its server. While it fails it runs after 5, 10, 20, 40 and then every 60 seconds, as before, and also when a source finds its server again.
- A check that is answered `UNAUTHORIZED` twice in a row is not made again by itself: the login needs a person, and asking could open a browser each time. The next check is made when a person presses Retry, comes back to the window or connects again. A plugin reports a login helper that failed as `UNAUTHORIZED`, not as `ERROR`, to have this.
- `freshness` is `stale`, and `degraded` is true, on the state of a view that follows its source when two checks in a row were not answered, or one waited 5 seconds for nothing. The rows stay. The connection is `FAILED` when nothing answered for 15 seconds; it was at the second failed check.
- A window hears `CONNECTED` only after it heard of a loss, found a failure with a check of its own, or had a call fail while the checks failed. It also did after one failed check of the host, and read all of its pages again.

What a plugin changes: nothing. A page that asks a failed source again by a timer of its own no longer has to.

Why: after an outage a page stayed on its error until somebody pressed Retry, and it could say that it was live for as long as a silent network took to be noticed.

## A custom page can have the control of a scope dimension

Added, optional: `CustomPageV1.dimensions`, the name of the dimension of `ContributionV1.scopes` that a page of scope `connection` follows, in a list of at most one. The host draws its control in the scope lane beside the connection, as a list page has it by a face with a `dimension`, and the page reads the choice in `context.scope`, as before.

Admission refuses a name that `scopes` does not declare, more than one name (the lane has two faces, and the connection is the first), and `dimensions` on a page of scope `plugin`.

What a plugin changes: nothing. A page that reads `context.scope` names the dimension, so that a person can see and change what narrows it. A host that predates the member draws the connection alone.


## A record's body is the JSON it is, and `exactBody` gives the exact value (BREAKING)

Changed: the host tells a window the body of a record as plain JSON. It was a tagged tree that named the kind of every value (`{ kind: 'map', value: { … } }`), more than twice as long, and every reader unwrapped it again. That holds for every record a window is told: of a list, of one object, of a get, of a page of an enumeration and of a native query. What a plugin sends the host, and what an agent reads, is as before.

JSON does not say everything. `record.bodyKinds` names what it leaves out, and a body that has none of these has no `bodyKinds`:

- A whole number that a JavaScript number cannot hold is a string of its digits in the body, so nothing reads a rounded number. Its kind is `int64` or `uint64`.
- A `uint64`, a double that is a whole number, and a timestamp have their kind named; the body has the number or the text.

Added, in `@omniviewdev/runtime/ui/v2`: `exactBody(record)`, the exact `Value` of the body, for what compares, edits or sends it; `exactAt(record, path)`, the exact `Value` of one member; and the types `PlainValue`, `PlainBody` and `BodyKinds`. In `@omniviewdev/runtime/ui/testing`: `tellBody(value)`, the body of a record as the host tells it, for a test.

| Before | After |
| --- | --- |
| `valueToJSON(host.record.body)` to show an object | `host.record.body` |
| `host.record.body` where a `Value` is compared, edited or sent (an editor, the input of an action, `resourceData` of a log session) | `exactBody(host.record)` |
| `body.kind === 'map' ? body.value.spec : undefined` | `body.spec`, on a body that is an object |
| `body: jsonToValue(object)` in a test's record | `...tellBody(jsonToValue(object))` |

What a plugin changes: every reader of `record.body`. TypeScript does not find them all: a tagged tree is JSON too, so a test that still builds one compiles, and its reader finds no `metadata`. A plugin that is built before this change finds none in the app either. The Kubernetes plugin takes its change with the host release that has this one.

Why: 300 Pods were 3.6 MiB on their way to a page, and are 1.7 MiB.

## A list names the fields it reads, inside the items of a list too

Changed:

- A `*` in a pointer of `BindingProjection.fields` stands for each element of a list: `/spec/containers/*/name` is the names of the containers and nothing else of them. In a map it is the name of a member, as before.
- The maps and the lists on the way to a named field stay in the body when the field is missing. `/status/readyReplicas` of an object whose status has no such count is `{ "status": {} }`; it was `{}`. A list read with `*` keeps an element for each map or list that the object's has, so the containers of a Pod can be counted. A list read by an index ends with the last element that was named.

Added: `coverage.fields` (`@omniviewdev/runtime/ui/v2`), on a record that the view cut: the fields that its reader named. One that the body lacks is one that the object lacks, unless the source did not read it, which `coverage.projectedFrom` and `coverage.paths` say as for a whole record. The conditions of an action are judged by it, so an action that needs `spec.paused` to be absent is offered on a row of a list that names `/spec/paused`.

What a plugin changes: nothing, as long as it uses no `*`. A plugin that does sets `min_ide_version` to 0.38.0, the first release that knows it: Omniview 0.37.0 takes the `*` for the name of a member, finds none, and leaves the whole list out of the body without an error, so a Pod would look as if it had no containers. The contract check cannot see this, because the `*` is text inside a pointer. A list that names its fields names those of the conditions of its type's actions too, because a condition on a field that is not named cannot be judged, and its action is not offered.

Why: 300 Pods are 1.7 MiB whole, and 0.5 MiB as the fields that their list shows, filters and searches.

## A page can open an address outside the app, and hear that its port forward ended

Added, optional, so a page tests for both: the kit's `ExternalLink` (and `CustomPageContextV1.openExternal(address)` for a button that does more) opens a web address in the system's browser for a person's press, and `PortForwardSessionV1.ended` settles with the reason once the forward no longer runs. A `Markdown` document without `onOpenLink` draws its web links as `ExternalLink`s.

## A state that holds an answer over says how much of it there was

Added, optional: `DataState.heldCoverage`, beside `asOf`. A list or an object that is read again, cannot be reached, failed or is hidden says `coverage: "unknown"`, and keeps the rows it has as of `asOf`. `heldCoverage` says whether those rows were all of what the binding names when they were last confirmed: `complete` or `partial`. It is left out where that was not known, of rows that were never confirmed (the first rows of a list that is still read), and by a denial. A followed answer says it in `coverage` as before. An answer that a bound cut short (`truncated`) is held as `partial`. A followed list whose source no longer knows its coverage says `ready` and `unknown` with no `heldCoverage`: a page that is hidden then has nothing to carry over.

A page that drew "there may be more" over every held answer can now keep what it drew while the answer was confirmed. It still says nothing of what a new read would find. A host that predates the member leaves it out.


## A time is said one way, and a list has two levels of text

Added, in `@omniviewdev/kit`: `timeText(at, style?, { zone, now }?)`, a date or a clock as the person's Mac writes it: its zone, its order and its 12 or 24 hours. `near` says a time by how far it is from now: the clock today, the weekday within a week, else the day. `zone` is for a time that a person asked to see elsewhere, with the zone's name beside it.

Deprecated: `formatTime`, which writes `2026-11-16 14:03:07` in every region. It stays as it is, for a plugin that cuts its text by place.

Changed, with nothing to do in a plugin:

- The tip of an age, `CellView`'s `time`, `EventList` and `PanelBody` say their times with `timeText`. The tip was in UTC.
- In a `DataTable` the name (the column with `fit: 'id'`, else the first) has the color of the page's text, and what stands beside it the second level (`--ov-fg-muted`). A `Status` and a tag keep their own.
- A menu draws its glyphs when every item of it has one, and none otherwise.
- An action that takes parameters has "…" after its label, and is red on the button of its form alone.
- `ScopePicker` does not draw a state whose role is `info`: that a value is there, or is chosen, is what its row says.

| Before | After |
| --- | --- |
| `new Date(at).toLocaleString()`, `new Intl.DateTimeFormat(…)`, `toISOString().slice(…)` in a text | `timeText(at)` |
| `formatTime(at, 'time').slice(0, 5)` | `timeText(at, 'clock')` |
| `label: "Rollout Restart"` | `label: "Rollout restart"` |
