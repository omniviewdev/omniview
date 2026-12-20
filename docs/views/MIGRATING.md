# Migrate views

Each entry names what was removed, why, and what replaces it.

## Part 1: one service opens the data of a window, and the five source view methods are gone

Removed:

- In `backend/pkg/plugin/resource`: the Wails methods `OpenSourceView`, `SyncSourceView`, `RefreshSourceView`, `CloseSourceView` and `PullSourceViewEvents` of `ServiceWrapper` and of `Service`, with their rows at the audit gateway. The controller keeps the code under other names (`openView`, `syncView`, `refreshView`, `closeView`, `pullViewEvents`), which only the source arm of the data plane calls.
- The type `HostSourceViewOpened` (it is `viewdata.Opened`) and the operation names `resource.OpenSourceView`, `resource.SyncSourceView`, `resource.RefreshSourceView`, `resource.CloseSourceView` and `resource.PullSourceViewEvents` (they are `viewdata.OperationOpen`, `OperationSync`, `OperationRefresh`, `OperationClose` and `OperationPull`). `HostSourceViewRequest` is no longer a wire type: the controller takes it from the source arm.
- In `@omniviewdev/runtime`: the functions `OpenSourceView`, `SyncSourceView`, `RefreshSourceView` and `CloseSourceView` of the client that `@omniviewdev/runtime/api` exports as `ResourceClient`, and the type `HostSourceViewOpened` (it is `ViewDataOpened`). The pull was never exported.

Added: `viewdata.Service`, the one Wails service through which a window opens data. Every method has a row at the audit gateway.

The early first page. A `resources` binding can request `first: "page"` instead of the default `first: "none"`. The Kubernetes plugin can use this in `useKindRows` in place of its second read of 256 rows.

- The page comes from the **same snapshot** as the final list. The host makes no extra provider read. The choice belongs to the reader, not the upstream key, and the view still takes one window slot.
- After `Sync`, a reader can receive one `page` event while the first snapshot is loading. The host uses the first staged rows in arrival order, without sorting. It stops at 256 records or one batch of bytes after applying the reader's projection. A page has the reader's own row keys and fields but no display names, facts or visuals.
- The host checks the reader's access to the collection and every returned object at publication, at hand-off and on every browser pull. Losing access clears the rows and ends the view.
- While the reader holds the page, its state is `loading` and `stale` with `coverage: "partial"` and an unknown count. `truncated: "limit"` means a limit cut the staged rows. The committed snapshot replaces the whole page, not just the rows with matching keys.
- An early page is not guaranteed. There are no rows to show until the source sends its first snapshot rows. A source that buffers the list until the end can give no head start. An empty snapshot, a snapshot already held when the reader joins, or one that commits before the page reaches the reader gives only the snapshot.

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

What an arm refuses: an `object` binding that names a part (`subject.part`), and the source that no arm reads yet (`graph`): `UNSUPPORTED`, naming the field. An `object` binding opens the collection that holds the one object: every query dimension that is also an identity dimension of the type takes the value of the reference, and the one query dimension that no identity dimension names (a name, in a catalog that selects by name) takes the reference's id; a type that declares no such dimension is read through the collection its identity gives.

What a plugin changes: nothing. `useResources` keeps its signature and its behaviour, and reads through the same transport. A plugin UI that called `ResourceClient.OpenSourceView` and its three siblings reads through `useResources`, or, for a view that outlives a component, through the runtime's `openSourceView`. The `close()` of the view that `openSourceView` returns now answers a promise, which resolves once the host has answered the close and never rejects (the host retires the views of a window with the window, and a page can do nothing about a close that fails): a caller that ignores it is unchanged, and one that measures the host after a close waits for it.

The hooks. The runtime's store of the views of a window moves with the methods: `openSourceView` and the registry of views that `useResources` kept (the linger of 300 s, at most 16 views and 10,000 records, 30 s for a view that only a read ahead acquired) are one store now, in `packages/omniviewdev-runtime/src/viewdata/` (`store.ts`, `registry.ts`, `limits.ts`, `failure.ts`), and `useResources` and the new `useBinding` read through it. Nothing is removed from the runtime's entries by this change.

| Added | What it is |
| --- | --- |
| `useBinding(binding, projection?)` in `@omniviewdev/runtime/ui/v2`, and in the contribution runtime, bound to the contributor's plugin | Answers `{ data, state, refresh }`. For a `resources` binding `data` is the records; for an `object` binding it is the one record or none; for no binding (`undefined`) it is nothing, and `state.phase` is `idle`. A plugin's own pages read the data of their own plugin, as `useResources` does. The binding opens once its connection is ready and again when the connection is replaced. An equal delivery renders nothing. |
| The types `Binding`, `ResourcesBinding`, `ObjectBinding`, `BindingProjection`, `BindingResult` and `BindingData` | The value that a panel names what it reads with. The runtime writes the version of the format (`omniview.binding/v1`); a field that the binding's source does not define is refused by the host, and `state` says which. `first` (`none`, the default, or `page`) is the reader's choice of an early first page for a `resources` binding, and never part of the key; see "The early first page" above. |
| `DataState` (`DataPhase`, `DataFreshness`, `DataCoverage`, `DataTruncation`) | The one state of a binding, in the words that the host tells (`viewdata.DataState`). `coverage` `unknown` is never healthy, and the error holds a code and the host's own sentence, never a plugin's text. The runtime also makes it where only it can: a snapshot that is awaited again is `loading` over the rows it holds, a lapse of access is `denied`, a view that failed to keep its events in order is `failed`, a view the host closed is `idle`, and a binding that is not open (no binding, or a connection that is not ready) is `idle`. |
| `listSourceStateOf(state, retry?)` and `detailStateOf(state, retry?)` | One mapping from `DataState` to the page contract's `ListSourceState` and to `DetailState`, so that no plugin writes its own. `idle` and `loading` are `loading`; `ready` is `ready`; `denied` is a `failed` list and a `denied` detail page; `failed` and `unavailable` are `failed`, with the host's sentence and the `retry` that is given; `not-found` and `replaced` are `not-found` for a detail page (`replaced` says that another object has taken the address) and failures of a list. A denial and `not-found` never get a `retry`. |

| Hook today | Replacement | When it moves |
| --- | --- | --- |
| `useResources({ pluginID, request, collection: true, live })` for a collection | `useBinding({ source: 'resources', plugin, connection, type, scope, representation, updates })` | The Kubernetes plugin's collection hooks move with its first data PR, and the AWS plugin's with its own. `useResources` leaves the plugin entry (`ui/v2`) and the contribution runtime when no plugin imports it there; the main entry keeps it for the old app. |
| `useKindObject`'s name-scoped read of one object (plugin code) | `useBinding({ source: 'object', plugin, subject })` | The plugin moves it. The host serves the object from a collection that holds it when the join lands. |

A view that `useBinding` opens holds no resolved target, so the host gives its records the label it makes itself and tells it back with the open (`targetId` of the answer). A view of a binding that follows its source issues extension roots under that label, as a view of a resolved target does: see "The record" below.

Why: a binding is a value that any arm answers, and one service opens it. Open, sync, refresh, close and pull were five methods of the resource service that only a source session answered, and the arms that follow (a graph read, a read action, a schema) would each have added five of their own.

## A panel that stays hidden has its view closed

`viewdata.Service.Visible(viewId, visible)` has its effect. A panel is shown until its reader says it is hidden. A panel that stays hidden for `viewdata.HiddenPause` (5 s) has its view closed by the host, in every arm, as the reader's own close does, and the reader is told nothing: no delta, no status, and no word of the close. The view's place in its window goes back, and its upstream goes with its last view. A source session that loses its last reader lingers for 30 s, so a list whose page left is held for about 35 s, and holds no watch of its plugin after that.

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
| `useBinding({ source: 'read', plugin, action, target, params })` and the type `ReadBinding` (with `ReadActionTarget`) in `@omniviewdev/runtime/ui/v2` | Answers `{ data, state, refresh }`. `data` is the action's output as a tagged resource value, absent until the first answer. Use a route and a reference for an instance action, a route and a type target for a type action, a route for a connection action, and an empty target for a plugin action. Each window may hold 16 distinct read bindings per plugin, including shared bindings. Duplicate views in one window count once against that share, and each takes one of the window's 256 views, which every source shares (`resources`, `object`, `schema` and `read`) and which a retired window never gets back. Another window cannot consume those slots. A read view closes as soon as its last reader leaves, without a linger. |
| `Follows` and `MinIntervalMs` of the SDK's `action.Descriptor` (SDK v0.47.0), read by the host | While its description stays the same, an action with no follows runs once and again only on `refresh` (at most once in 5 s per binding, even after failure). `Follows.Self` runs the action again when its target record changes. `Follows.Types` with `Where` runs it again on changes to a followed type: everywhere, in the scope of the target (`target`), or in the scope whose dimension has the target's id as its value (`named`). Each followed type must belong to the connection's catalog and, for `named`, declare the dimension. Otherwise the host refuses the binding (`UNSUPPORTED`, naming `action`). Changes trigger runs at most once in `MinIntervalMs` (250 ms to 10 minutes, one second when omitted), one in flight and one owed. Nothing polls. |
| `graphquery.WatchConnection.Scope` | An optional scope for a watched connection (`any` or `oneOf` for each dimension). Changes outside the scope do not wake the watch. If the connection observes a type only as a whole, it cannot apply `oneOf` to that type. The host refuses that narrowing rather than watching every scope. |

The host checks each reader's target, action description and parameters before sharing an answer. If a new reader finds a changed action description, the host checks existing readers again and runs the action under the new description without waiting for a refresh. A reader whose request no longer qualifies loses access.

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
- Linger: a session that follows its source (its updates are on, not `none`) and holds a snapshot stays open for 30 s after its last reader leaves, with its one watch and its rows. A reader that returns in that time joins it, once the host has asked about that reader, and is given the rows it holds; one that does not return finds it closed. A session that reads once (`updates` `none`, which `QueryOnce` uses), one that never held a snapshot, and one whose access was lost close with their last reader. A session that fails while it lingers is closed by the next reader that opens it. A change of the connection's access, a stop of the connection, a new generation or binding of the plugin close it at once, as they close a session that has readers.
- Caps: at most 64 sessions for a plugin connection (a lingering session counts; when the limit is reached the one that has lingered longest goes first, and when none lingers the open is refused with `RESOURCE_LIMIT`) and at most 256 views for a window (`RESOURCE_LIMIT`). `GetSourceStates` counts a lingering session.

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

## One cell vocabulary for lists, sections and documents

Added:

- `@omniviewdev/kit`: `CellView` and the cell types, which are the vocabulary `omniview.cell/v1`: `Cell` and one type for each of its 16 kinds (`text`, `status`, `age`, `elapsed`, `time`, `ref`, `none`, `number`, `quantity`, `ratio`, `tags`, `bool`, `finding`, `mark`, `sparkline`, `stackbar`). The kit also exports `isChipTone`.
- `@omniviewdev/runtime/ui/testing`: `admitCell`, `CELL_VOCABULARY`, `CELL_LIMITS` and the type `CellRefusal`. `admitCell` returns the cell, or the code of its first fault (`kind`, `field`, `cap`, `unit` or `role`), and never echoes what the plugin sent.
- The golden corpus, `packages/omniviewdev-runtime/src/ui/contract/cell-corpus/`: one JSON file for each valid cell and for each refused value. The Go projection of cells is written against these files.

Why: a list, a section and a document each drew the values of a plugin's own types (a cell with its text already formatted, four age formatters, three state cells). A cell is now data of one closed set, with amounts in the units of the signal vocabulary and no colour, function or node in it. The kit draws every kind, so the same cell is the same pixels everywhere, and the host can check what a plugin hands over.

Replacement: nothing is removed by this change, so a plugin changes nothing yet. A plugin that draws a cell in its own React code can use `CellView`; one that hands cells to the host as data can check them with `admitCell` in its tests. The first-party plugins' lists move to the vocabulary next, and the section contract of a detail page takes cells in a later change, with its own entry here.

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

- In `@omniviewdev/runtime/ui/v2`: the function `resolveResourceSchema` and the type `ResolveResourceSchemaOptions`. A plugin page's own copy of it (`ui-next/plugins/loader/importBundle.ts` made one for each page load, bound to the page's plugin) and the entry in the list of names that a contribution is given none of (`ui-next/plugins/host/extensionRuntime.ts`, the Vite plugin's `withheldNames`) go with it: `useBinding` is bound to the plugin of the page, and to the contributor's.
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
