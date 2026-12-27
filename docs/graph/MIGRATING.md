# Graph migration notes

What a graph phase renamed, moved or removed, and what a caller does now. Each change has one entry. Nothing is kept under its old name: no alias, no
deprecated wrapper, no second path.

## Extensions v2: offers read links (G8 PR 6)

- Import `@omniviewdev/runtime/ui/extensions/v2`. The host accepts `extensions.v2.json` (`schemaVersion: 2`) and refuses a v1 manifest with a sentence: rebuild with the matching vite plugin.
- `defineRead`, a protocol's `read` and an offer's `requestRead` are gone. A view or section offer at a `detail-tab` or `overview-section` point declares `linked: { kinds: [...], relationships?: [...], includeWeak?: true }` with types of its own plugin.
- A view's `related` prop is now `linked` (`LinkedV2`): rows carry a `handle` and no address. A section that declares `linked` is given it as its second argument.
- A condition of `when` can be `{ linked: kind }`. It holds while the index of that kind is not listed. In this release it holds only on a detail page; context menus and sidebar entries with it are not shown (G8 PR 7).
- The owner-answered read (`ReadRelatedV1`) is gone from the host. A plugin backend can drop its implementation; the SDK removes it in a later tag.

## `ctx.graph` replaces `ctx.history` (G8 PR 5b)

A plugin's pages read the graph through `ContextV1.graph` (`GraphHostV1`). `ContextV1.history` and everything only it had are gone, with no alias: a bundle built against it finds `ctx.history` absent, which is the platform's normal answer for a removed member, as on a host with no history, and offers no view of it until it is rebuilt.

Every page has `ctx.graph`; `ctx.history` existed only where the window records the page's connection. A plugin that draws its history views only where there is one asks `graph.info` (or binds it): `available` is false where the connection has none, and `recording` says whether it records. Each request names the connection (`target: { pluginID, route: { connection } }`), and the resource where a read is about one; `ctx.history` named neither. The types are the hub's (`Graph…`, from `@omniviewdev/runtime/ui/v2`) and not the `GraphHistory…` and `History…V1` names the handle had.

| Before | After |
| --- | --- |
| `history.versions(request)` | `graph.history(request)`: `{ target: { pluginID, route, reference }, limit?, cursor? }` |
| `history.neighbourhood(request)` | `graph.neighbourhood(request)`: `target` as above; `up`, `down`, `relationships`, `maxNodes`, `at`, `attributes` |
| `history.changes(request)` | `graph.changes(request)` |
| `history.coverage(request)` | `graph.coverage(request)` |
| `history.find(request)` | `graph.find(request)` |
| `history.info()` | `graph.info(request)`: the same five members (`GraphPageInfo`: `available`, `reason`, `historyStart`, `neighbourhoodDepth`, `recording`). A page's `info` binding is told no other either: the other members of its answer are zero or empty |
| `history.actionRuns(request)` | `graph.actionRuns(request)`: the request must name a resource. A run carries `title` where the window knows its action, or `removed` where the action is proven to be offered no longer |
| `history.show(request)` | `graph.show({ target, at? })`: the target names the resource; only the page's own plugin |
| `history.onChange(listener)` | `useBinding({ source: 'graph', read: 'history' \| 'changes' \| 'info', request })`: a change moves the binding's `data` and `generation` |
| `history.onLive(listener)` | the binding's `state`: `live`, or `stale` with the reason |
| `createHistoryDouble` | `createGraphDouble` (`@omniviewdev/runtime/ui/testing`) |
| (none) | `linked`, `path`, `diff`, `explain`, `dependents`, `catalog` |

**Which reads follow and which are snapshots.** A page's binding of `history`, `changes` or `info` is followed: they read recorded state only, so they hold no live interest, and `history` and `changes` are feeds (`GraphFeed`: the first page, then each delta, a run of an action included, told with no run in it). A page's binding of `neighbourhood`, `find` or `coverage`, and every read of `ctx.graph`, is a snapshot. A tab or card over a neighbourhood that must stay current reads it again once for each move of a followed `info` or `changes`, never on a timer. A feed of `changes` names one resource.

**What has no equivalent, and what else changed.**

- `history.onChange` told of anything in the page's connection. There is no connection-wide follow: a page follows one resource (`changes` or `history` of it) or the connection's `info`. What changes elsewhere in the connection moves neither.
- A feed whose request names its end (`to`) reads a fixed stretch: it is read once and is not followed.
- A request of `info` is `{ pluginID, route }`, not a target; `history.info()` took none.
- Whether a part is current is its binding's `state.freshness`: `live`, or `stale` while the host cannot tell it of changes (a snapshot, a watch refused, the events connection down until the view is built again).
- The runtime's window follower and its names are gone from `@omniviewdev/runtime/api`: `graphHistoryFollower`, `createGraphHistoryFollower`, `GraphHistoryFollower`, `GraphHistorySignal`. So are `GraphQueryService.Watch`, `WatchNext` and `Unwatch`: a window's views watch the hub.
- A page is told no fact of an edge, and `changes` and `actionRuns` name one resource.

**What differs.** `ctx.graph` is served where the window records nothing as well, from the connection as it is now where the hub does that; the answer says what it was read from. A page is told no links between connections and no runs, as before.

## A linked read follows links

Nothing is renamed or removed.

- **Changed: `graphquery.Linked` of the host and of a person's own window follows the strong links by default** (`GraphLinkedRequest.links`, `LinkedRequest.Links`). Rows gain the resources that keys join a root to, each with a `via` on its edge, and counts include them. Name `links: 'off'` for the declared relationships only, or `'all'` to add weak links. Plugin reads, browser pages, audit sessions and agents answer as they did.
- **Changed for who implements `graphquery.Live`:** `Live.Linked` returns `(LiveLinked, error)`, the answer with the keys of the roots when `LiveRequest.Keys` asks for them.

## A find match names the object it found, and the history takes more of a read (seam)

Nothing is renamed or removed.

- **Changed: the reference of a recorded find match carries an incarnation**, as that of a neighbourhood node does: in `Find`, in the agent's `find` tool, in a `hostgraph` find and in the palette's identifier rows. A read about that reference is held to that object, as it is for a reference from a neighbourhood: where it followed the name before, it now says that the object was replaced or is not found. A view-data binding with `read: 'path'`, `'explain'` or `'diff'` refuses a reference that names an incarnation (`UNSUPPORTED`): drop `incarnation` to read about the name. Not every recorded match is bound to an object: one for which the history gives no incarnation, or one that holds a character that is not drawn and that the host therefore leaves out, gives a reference by address alone, which can follow a replacement. Recorded matches carry an incarnation only once the release links a history provider that gives one.
- **Added to the history seam**, for who implements `graphhistory.Backend`: `LinkedQuery.Links` and `.Weak`, `StatementQuery.NoProcedures` and `Match.Incarnation`. An implementation that does not honour them still compiles. The `linked:`, `statement:` and `find:` sentences of `graphhistorytest` say what each must do.

## The Relationships section lists the links of other plugins (G5b PR 11a)

Nothing is renamed or removed. A resource detail page's Relationships section now asks the hub for the links that keys make, and draws what the hub says.

- **Added: the setting `graphHistory.weakLinks`** ("Probable links on resource pages", a toggle, off). Off, the section binds its neighbourhood with `links: 'strong'`: the sure links, which an identity both ends hold proves. On, it binds with `links: 'all'`, and marks each row that only probable links reach as `Probable`. The section stays `Live`: the hub tells a change that only they make, as it does of the sure ones. Turning it off withholds the answer that held them at once. The binding is made again when the setting changes. The Graph page has its own Links choice for each tab, which this does not set. `RecordedState.weakLinks` (`ui-next/shell/settings/model/recordedConnections.ts`) reads it; a host that declares no such setting reads as off.
- **Changed: `RelationshipsPort.binding(request, weak)`** takes the mode, and `RelationshipsSource` (what `historyHostsOf(...).relationships` hands the section) gains `weakLinks` (`subscribe`, `getSnapshot`) and `refreshLinks` (`ui-next/plugins/host/graphLinksClient.ts`, the host's own call of `GraphQueryService.RefreshLinks`: no plugin can reach it through a shared module). A source made elsewhere must supply both.
- **Changed: a kind of another plugin is named by its own plugin's catalog** (`port.kinds` once for each other plugin and connection the answer reaches), and by its token while that plugin gives none. Rows, links and the relationship graph's cards say it alike. It was named by the page's plugin's catalog, so two plugins that share a token shared a name.
- **Added: the words are the Graph page's.** `Why linked`, `Joined by`, `Reason`, `Sure` and `Probable` for how and how surely a link joins, `Not readable` for a resource that the window may not read (one row for each stub the hub returns: its kind and plugin's mark, no name, no count, nothing to open), `Links incomplete` while the hub's index of keys does not know every type it was asked of (or the answer caps the entries it lists), `Links as of` for a type that nothing keeps current, `Points elsewhere` for references that matched nothing (counted over the neighbourhood, never named), and `Refresh links`, which asks a connection to list again, once for each press and connection at a time. A refusal is `Refresh available at` the time it ends, and is not asked again before then; a failed call says `Refresh failed`. Both are gone when the next answer comes.

## Chips, findings, hover cards and cards of one size (F11)

Nothing is renamed or removed: a flow now draws what a caller could already give it, and its cards are taller.

- **Chips.** The Kit draws `CanvasNode.chips` on the card of a present original: as many of the first three as the card's line has room for (166 units: two chips of ordinary words and the count, or three of a few characters), each whole, cut at fourteen characters with its whole text in its tip, and "+N" for the rest. Put the chips that matter first: a chip is never skipped for a later one that is shorter. The whole text of every chip is in the card's name, the list row and the hover card. Keep a chip's `id` stable: a chip repaints in place, a card at most once a frame and four times a second.
- **Findings.** Set `CanvasNode.findings` to `{ count, severity }`: how many findings are open, and the highest step of the severity scale. The Kit's `isSeverity` guards a step that arrives as text. The card draws one `Badge` of that step on its top right corner and says it in its name and in the list. A graph read by the person's own window carries `findings` on each live node (`ReadNode.findings`).
- **Hover cards.** Pass `renderNodeHover(id)` and `renderEdgeHover(id)` inside a `HoverCardHost` to give a card to a present original and to a connection of its own. Each is called once, when a rest of half a second has lasted or when the keyboard's ring stays on the item; a stack, a folded group, a merged line and a node that is not present have none. A flow with `renderEdgeHover` lets `C` move the keyboard along the connections even without `onSelectEdge`; selecting one still needs `onSelectEdge`. Make the content from the same facts as the inspector, so that the card says nothing the inspector does not.
- **Cards in view.** `onVisibleNodes(ids)` names, in id order, the present originals whose cards are on screen in a live flow, at full detail, where a card draws its chips (below it the list is empty). In a window, give them to `useGraphSignalDemand(subjects, measures, enabled)` from `@omniviewdev/runtime/ui/v2`: it publishes at most 256 subjects, 120 ms after the view goes quiet and no more than once per 250 ms, and nothing while the tab is hidden or `enabled` is off.
- **`sceneOf`.** Give it the Kit's `isSeverity`, and `pictureAt` and `parseInstant` for the instant a status began. `SceneWords.chips` says the host's restarts, ready and age chips (`restarts(count)`, `ready(count, desired?)`, `age(seconds)`); `graphHintAttributes` takes `hostFacts` to ask for the recorded facts they read. A `SceneNode` carries `chips`, `findings` and `signalAlerts`. With `liveStatus` on, a live node carries its findings and the alerts that a pack's `attentionAbove` sets; with it off, or on a removal ghost, it carries neither.
- **Sizes.** A card, a stack and a summary are 184 by 64, so a custom engine reads `box` and never assumes a card's height. The count of the hidden connections of a card with leaves stands inside its upper left corner, and the failures pip says "99+" beyond 99.
- **The double line.** `CanvasEdge.equivalent` is drawn: the line is double. A host engine reads `GraphSceneEdge.equivalent` and draws two rails of the line's ink and dashes with the canvas between them.
- **The Graph page.** Nothing is asked of a plugin. The page draws a flow's chips, findings, cards and cards in view from `core/inspector.ts` and `view/GraphDetailLayer.tsx`, and a flow always asks the host's chip facts (`graphHintAttributes(…, hostFacts)`). A graph that carries facts is read again for each change the host tells, at most once in 1.5 s (`FACTS_GAP_MS`), where a graph without facts applies the change as a delta: a change tells no fact, so there is nothing to apply. See "What it costs" in `ui-next/graph/README.md`.
- **`GraphNode.findings`.** The runtime's `GraphNode` (`@omniviewdev/runtime/models`) now types what the host sends on a live neighbourhood of the person's own window: `findings?: GraphFindings | null`, with `GraphFindings` as `{ count, severity }`, the severity as text. A fixture or a double that builds nodes may leave it out. Absence says nothing about whether the resource has been checked, so no reader takes it for "no findings".
- **`useGraphSignalDemand` for a plugin's contribution.** It is among the helpers that a contribution is given as it is, with `sceneOf` (`GRAPH` in `ui-next/plugins/host/extensionRuntime.ts`): it schedules the subjects that the caller supplies and reads no metric, and the observation hooks stay bound to the contribution's own plugin.

## Offer Structure on a page's own graph (F8)

Nothing is renamed or removed, and one type is wider (the last item below). A page that draws its own graph, as the Kubernetes history topology and the Helm release do, can offer the Graph page's Rings or Structure choice with the parts below instead of keeping copies of them.

- **The toolbar.** `GraphViewToggle` takes `structure: GraphStructureControls`: the `layout` (`rings` or `flow`) with `onLayoutChange`, and optionally a `lens` and a `groupBy` (`GraphChoice`: a `value`, its `options` and `onValueChange`). The Kit names no lens and no grouping: the page names each option and keeps each value. The two selects show only in `flow`, and only when they have options. `compact` draws the views and the layouts as glyphs with the same names as tips: give it when the toolbar is narrower than the controls need (the Graph page does below 700 px, which leaves the lens and the grouping the room to stand beside them). Pass the canvas the same `view` and `onViewChange` with `viewToggle="external"`, so that there is one Graph | List switch. In a `flow` the canvas's own toolbar then offers the direction (when it is given `onDirectionChange`), Tidy, Re-arrange, the boundary list and Fit.
- **The canvas.** For `layout="flow"` give `GraphCanvas` the scene's `groups`, `lanes`, `boundaries`, `spine` and `direction`, `onCollapse` with each group's `collapsed`, and a `fit` key that changes with the centre, the lens and the grouping, never with a live batch. Rings take none of them. Keep the person's direction apart from the lens's: `direction ?? scene.direction`.
- **A neighbourhood.** `sceneOf(read, { layout: 'flow', lens, groupBy, ... })` draws it. The lens is a `graphLenses` preset, a pack's preset from `graphLensChoices(read, visuals)` or a plain `GraphLens` of the page's own; `groupBy` replaces the frames of the lens (`[]` turns them off, absent leaves them to it) and never its boundaries. `CanvasNode.step` is signed in a flow, negative upstream of the centre, and drives only the lanes of a lens that draws them (Traffic): the order of the drawing is that of the lines of the lens's spine, each in its own direction. Rings keep the absolute distance. The facts that a lens or a grouping names go on the next read: pass `graphAttributes(lens, status)`, or `graphHintAttributes(lens, status, read, visuals)` once an answer names the types, as `attributes`; for the person's own frames pass `{ groupBy, boundaries: lens.boundaries }` where it takes a lens, so that their frames replace the lens's and its boundaries stay. The grouping a type asks for (`groupBy` of a visual pack's type hint) is asked for only where neither a lens nor a `groupBy` decides the frames. Leaving Structure for Rings changes the facts asked for, and a page that reads them replaces its read.
- **A graph that is not a neighbourhood.** `projectGraph(nodes, edges, options)` draws the resources it is given: no centre, disconnected resources kept, and only the lines between the given ids. Use it for a page that holds its own nodes, such as a release, with a `graphLenses` preset or a lens of its own, and `groupBy` for its frames. A node is a `SceneNode` of a `ReadResource`; a line is `{ id, source, target, edge: { type, to, sense?, via? } }`, and its relationship type picks its role (`roleOf`, or a role the visual pack declares).
- **The lenses to offer.** `offeredGraphLenses(graphLensChoices(read, visuals), scene.centreRoles, lens)` is the list for a centre: Ownership and Placement always, Traffic only where a `flow` line reaches the centre, Dependencies where a `flow` or a `reference` line does, and the lens in use whatever a filter hides. `Scene.centreRoles` is made before the lens hides any line. Before the first read there are no roles and neither of the two is offered. A preset is known by its id, so a copy of one is offered and kept the same way. A graph with no centre (a result, a release) has none: offer the presets that suit it, as the Graph page's results offer all four. A lens that draws lanes by tier needs signed depths: `projectGraph` of nodes at depth 0 (a result has no centre to measure from) draws one lane that says nothing, so give it the lens with `lanes: false`, as the Graph page's results do.
- **Network frames, selections and cycles.** A `GraphGroupBy` of `scope` or `relation` can say `kind` (`scope`, `placement`, `network`, `ownership` or `custom`), and a `relation` can say `group: 'source'` to make a set of each source out of what it reaches. A lens can say `relations: 'spine'` to draw only the lines whose role ranks the drawing. The Traffic lens uses them: lanes by tier, `network` frames (a line that crosses their border is marked), and each source of a `selects` relationship, such as a network policy, as a boundary round what it selects. The Dependencies lens ranks `flow` and `reference` lines downward: a cycle places every node and its returning line is routed back, in its own direction.
- **`GraphLens.relations` is wider.** It was `readonly string[] | 'all'` and is now also `'spine'`: only the relationships whose role is in the lens's `spine` (the built-in roles and the roles a visual pack declares) are drawn. Code that reads a lens, and treated anything that was not a list as `'all'`, must handle the third value: a `switch` over `relations` now has a case to write, and a page that filters the lines of its own graph by `lens.relations` filters them by `lens.spine` for `'spine'`. A page that only passes lenses to `sceneOf`, `projectGraph` or `offeredGraphLenses` changes nothing. The lines a lens does not draw are not in the list view either.

## Add drawing hints to a visual pack (F12)

No migration is needed. To advise the graph, add `graph` to a declared `omniview.visuals/v1` pack. For example, a `pgo` pack can describe its own relation and only the Pods it marks:

```json
{
  "graph": {
    "relations": [{ "type": "pgo.replicates", "role": "flow", "first": "source" }],
    "types": [{
      "target": { "provider": "kubernetes", "type": "core::v1::Pod" },
      "when": [{ "field": "pgo.cluster", "op": "present" }],
      "tier": 2,
      "groupBy": { "fact": "pgo.role" },
      "chips": [{ "fact": "pgo.lagMs", "format": "duration", "attentionAbove": 1000 }]
    }]
  }
}
```

Use `omniview-dev plugin verify --path <plugin-directory>` to check declared visual packs and assets. If `omniview-dev version --require 'plugin verify'` fails, run `DEV="$(GOWORK=off task --silent dev:cli:build)"` in the trusted host checkout, then `"$DEV" plugin verify --path /absolute/path/to/plugin`.

A tier outside 0–15 or a fold threshold outside 2–50 produces a warning and is clamped. Unknown fields and attempts to change a core relationship are errors. Custom roles belong in the pack, not the relationship descriptor. Drawing code and arbitrary styling are not supported. The [plugin author guide to graph hints](../plugins/graph-hints.md) has every field, the bounds and who wins.

A personal choice wins over a lens, which wins over the pack. Use at most four chips per type and fourteen distinct chip facts per pack. A duration is in milliseconds; other formats use the Kit unit registry. Missing facts are not zero. Supply the window’s visual reader to `sceneOf` and use `graphHintAttributes` for the next neighbourhood read after the first answer identifies the types. `graphLensChoices` includes the centre provider’s presets.

`CanvasNode.chips` carries the facts a pack asks to show. The Kit draws them on cards (F11).

## Project a neighbourhood through a lens (F7)

Import `sceneOf`, `graphLenses`, `sameNeighbourhood` and `settledMillis` from `@omniviewdev/runtime/ui/v2` instead of copying them into a plugin. Give `sceneOf` your names and state labels, filters and a `lens` such as `graphLenses.ownership`. The scene supplies the structural roles, drawing direction, groups, lanes and boundaries. With no lens, the distance used by rings remains absolute. A flow can distinguish upstream and downstream nodes.

Pass `graphAttributes(lens, status)` as `attributes` on the neighbourhood request. Read only the returned facts. An omitted fact is not an empty or healthy value. Changing the lens can change the facts needed by the drawing.

`CanvasEdge.equivalent` marks the two ends of an equivalent pair, and a bundle keeps it only when every connection in it does. The Kit draws the line of an equivalent pair double (F11).

## Steady placement, Tidy and Re-arrange (F5)

A `flow` no longer lays itself out again for every change. It keeps the last layout and applies each change to it: a resource that stays keeps its place, a new one takes a free place beside its siblings or the frame grows to hold it, and one with no room waits. The status line counts what waits, its parent shows "+N waiting", and the list marks it "Waiting for space". Nothing else moves and no change fits the view again.

- **To make room**, the person presses Tidy (closes holes and places what waits, in the current order) or Re-arrange (a full layout again). Both are in the canvas's toolbar, neither moves the camera, and the canvas never runs either by itself.
- **A caller that relied on a fresh layout for each change** gives the canvas a new `fit` key when the picture is another one (a new centre, lens or grouping; a different direction, spine, lanes or frame arrangement also start one). A resize, a live change and opening or closing a frame never do.
- **Fit** changes only the camera. A canvas that is drawn in rings keeps the rule it had.

## Cards and the camera (F4)

A `flow` draws cards in place of circles, and its detail follows the zoom (full, compact, overview) instead of dropping names above 150 resources. Pass `form: 'dot'` on a node to keep a dot, or `'pill'` where a smaller shape makes sense. Rings keep their circles and the limit of 150 labelled resources (`LABELLED_NODE_LIMIT`).

- **A custom engine** reads `GraphSceneNode.box` and `form` and never assumes a circle for a flow. The baseline drawing now moves pan and zoom with one composited wrapper instead of a transform on an inner element, so that a pan commits nothing in React; the frames of a host engine still go through React.
- **The status line** counts what shaping did (docked, stacked, collapsed, merged and over budget) and each count opens the list on what it hid.

## Connection paths in a custom engine (F3)

Read `edge.path` instead of the old endpoint and bend fields. Use `graphPathData(edge.path)` for an SVG path, or draw the straight, rounded orthogonal or cubic segments in your renderer. Use the scene’s arrow and label placement. Do not estimate picking geometry from the endpoints. Flow routes can share a trunk and keep a count of the original connections. Open a bundle and choose its original before inspecting the relationship. See the Kit site’s host engine example.

## Structural connections and lanes (F2)

`flow` follows `hierarchy` and `flow` connections by default. Give each structural connection a `role`. An edge without one is a reference: its label cannot make it structural. To follow a different set, give `GraphCanvas` and `graphRows` the same `spine`.

Use `tier` to order peers. To pin tiers, pass `lanes`. Set `arrange` on a top-level group to choose between shared ranks (`aligned`) and independent frames (`packed`). A nested group follows its parent and ignores `arrange`. Without an explicit choice, the layout considers how many structural connections cross frames.

## Flow nodes and connections (F1)

Rename `CanvasNode.rank` to `CanvasNode.tier`. The number still starts at 0. Leave it out to let the flow place the node from its incoming connections.
Rings still use `step`.

Pass the original nodes and connections to `GraphCanvas` and `graphRows`. Both now accept `layout="flow"` and keep every original node in the list,
including members of stacks and closed groups. Use `shapeGraph` separately to inspect the drawing's `reductions` and membership.

- Set `CanvasEdge.role` to `hierarchy`, `flow`, `reference` or `placement`. An omitted role means `reference`, regardless of the label.
  A leaf referenced by just one node can now dock on it.
- Set `CanvasNode.form` to override the form chosen for a flow. Name tiers with `lanes` and overlapping sets of nodes with `boundaries`.
- A frame can specify `kind` and `arrange`. To control whether it is closed, pass `GraphGroup.collapsed` and update it in `onCollapse(groupId, collapsed)`.

## Graph canvas (F0)

The `layers` layout was removed. For a hierarchy, pass `layout="flow"` and `direction="down"` to `GraphCanvas`. Use `groups` and `groupId` for frames. For a neighbourhood around a centre, omit `layout` to keep rings.

## Redactor

### One redactor for logs and for agents (G1)

The rule of the plugin log redactor, to redact a text one line at a time, is `devdiag.RedactLines`. It was `redactLines` in `backend/pkg/plugin/pluginlog`, which
could not be called from anywhere else, and the package it sits in imports OpenTelemetry. The plugin log and the new agent output package now call the one function.

| Before                                                   | Now                                                                      |
| -------------------------------------------------------- | ------------------------------------------------------------------------ |
| `pluginlog.redactLines(p []byte) []byte` (unexported)    | `devdiag.RedactLines(text)`, for a `string` or a `[]byte`, of that kind  |
| `pluginlog.Stream.Write`, `pluginlog.RedactingWriter`    | call `devdiag.RedactLines`; their output is the same                     |
| none                                                     | `agentout.Redact(text string) string`, which calls `devdiag.RedactLines` |

A text of more than one line goes through `RedactLines`, never through `devdiag.Redact` as a whole: a pattern would reach across a newline and take the first word of
the next line for the value of a key at the end of this one. Text for an agent goes through `agentout.Redact` before it is sized with `agentout.Fit` and wrapped with
`agentout.Quote`, so that a cut never leaves part of a credential without the shape that identifies it. `RedactLines` returns its text itself, uncopied, when no line
changes.

## Caller rules

### `Origin` is `Kind` (G1)

`invocation.Origin` is `invocation.Kind`, and `Principal.Origin()` is `Principal.Kind()`. A kind is one of six: `host`, `window`, `plugin-ui`, `plugin`, `agent`
and `automation`. `Kind.Valid()` says whether a value is one of them. A zero `Principal` has no valid kind, and admission refuses it.

| Before                                          | Now                                          |
| ----------------------------------------------- | -------------------------------------------- |
| `invocation.Origin`                             | `invocation.Kind`                            |
| `Principal.Origin()`                            | `Principal.Kind()`                           |
| `invocation.Host` (`"host"`)                    | `invocation.KindHost` (`"host"`)             |
| `invocation.TrustedUI` (`"trusted-ui"`)         | `invocation.KindWindow` (`"window"`)         |
| `invocation.ExternalAgent` (`"external-agent"`) | `invocation.KindAgent` (`"agent"`)           |
| none                                            | `invocation.KindPluginUI` (`"plugin-ui"`)    |
| none                                            | `invocation.KindPlugin` (`"plugin"`)         |
| none                                            | `invocation.KindAutomation` (`"automation"`) |
| `newWindowScope` (unexported)                   | `invocation.ForWindow`                       |
| none                                            | `invocation.ForPluginUI(plugin, window)`     |
| none                                            | `invocation.ForPlugin(plugin)`               |
| none                                            | `invocation.ForAgent(session)`               |
| `requireTrustedUI` (`plugin/resource`)          | `requireWindow`                              |

`Principal` gains two facts, `Plugin()` and `Session()`, beside the window it already held (`WindowLifetime()`). Each constructor sets its kind and its own facts and
nothing else: `ForWindow` the window, `ForPluginUI` the plugin and the window it is mounted in, `ForPlugin` the plugin, `ForAgent` the session. A `Principal` stays
comparable.

`NewScope(kind)` stays as the one primitive. It panics for a kind that is not valid and for `KindAutomation`, which has no constructor until action phase P11 adds
`ForAutomation`. `ForPluginUI` and `ForPlugin` have no caller until the graph phases G8 and G7 add them.

`Boundary.Admit` admits every valid kind. A caller that is neither the host nor one of its windows needs the host's authorizer, and a boundary with none refuses it.
That was the rule for `ExternalAgent`; it now holds for every kind but `host` and `window`. `ForPluginUI` panics unless the window principal it is given is a
window's and has a lifetime.

The places that had a rule for the window or the agent alone are allowlists of the three kinds that have one. What an agent was refused, `plugin-ui`, `plugin` and
`automation` are refused (tracked and streamed actions, scoped actions); a step that only a window took (the action consent and the recheck before dispatch, the
recording of a person's action, the consent of a delete) is refused to them, not skipped as for the host; and the owner's authority that an agent must hold is
held by every kind but `host` and `window`.

Not renamed, because they are not caller kinds: activity's stored actor kinds `you` and `agent`, the graph edge `Origin`, log line and source origins, plugin record
origins and credential type origins.

### The consent window reads `kind` (G1)

`actions.Confirmation.Origin` is `actions.Confirmation.Kind`. The consent window receives it as `kind` (it was `origin`) with the values `window` (was `trusted-ui`) and
`agent` (was `external-agent`), and refuses a request with any other value. `consent-ui/` and `ui-next/consent/` read the new key and values.

### `Session.RequesterID` carries the kind (G1)

The host sends the caller's kind to plugins as `Session.RequesterID` on a resource call. The values are now the kind strings: `host` as before, `window` where it said
`trusted-ui`, `agent` where it said `external-agent`. The SDK reads the field as a diagnostic label and never as a grant; no plugin of the Kubernetes or AWS repositories
reads it.

### What an existing install sees

Nothing stored holds a kind, so nothing in an install needs to change or is reset.

- The consent request lives in memory for at most two minutes. The host serves it to the consent page embedded in the same binary, so no request is in flight across an
  update, and the person sees the same prompt.
- Plugin logs and call metadata show `window` where they showed `trusted-ui`, and `agent` where they showed `external-agent`.
- The authoring completion token (`AccessGeneration`) is a digest of the call's kind and owner. Its value is different for the same window, and it is held only for the
  life of the process.
- Activity records are not touched: they hold the actor kinds `you` and `agent`. The relay's audit events carry no kind.

## Resource identity (G1)

### The address key is the SDK's (G1)

`registry.CanonicalAddressKey` is `resourcev2.AddressKey` (`github.com/omniviewdev/plugin-sdk/pkg/resource/v2`, since v0.44.0). The function is the same one moved, byte for
byte: the key is the JSON array `["omniview.address.v1", provider, authority, type, [[dimension, value], ...], id]` with the scope sorted by dimension, no HTML escaping and
no trailing newline, and an invalid address has no key. The SDK keeps the golden file of its bytes (`pkg/resource/v2/testdata/address_key.json`) and the constant
`resourcev2.AddressKeyVersion` (`"omniview.address.v1"`), and the host no longer keeps either. A caller calls `resourcev2.AddressKey(address)`.

| Before                                          | Now                                                          |
| ----------------------------------------------- | ------------------------------------------------------------ |
| `registry.CanonicalAddressKey(address)`         | `resourcev2.AddressKey(address)`                             |
| `"omniview.address.v1"` written out in the host | `resourcev2.AddressKeyVersion`                               |
| none                                            | `resourcev2.Part` and `resourcev2.Subject` (SDK, v0.44.0)    |

Nothing stored changes, since the bytes are the same: a key that a store wrote before is the key it computes now, and no history, pin, selection, layout or action run needs a
migration or a reset. The host pins plugin SDK v0.47.0, and `devsdk.FloorVersion` is `v0.47.0` with it, so a development workspace admits plugins using reviewed SDK tags from v0.47.0 on.

## Removed services

### The maintenance methods are on `GraphHistoryAdminService` (G1)

`ListClearable`, `ClearHistory`, `RetryClearing`, `StopClearing`, `RecordLoss`, `ListOlderDetails`, `RemoveOlderDetails`, `KeepOlderDetails`, `Compact` and `CompactionCost` left
`GraphHistoryService` for a Wails service of their own, `GraphHistoryAdminService`, which only a window of the host may call. Their arguments, results, operation names, audit
decisions and audit reasons are unchanged. The maintenance loop (`ServiceStartup`) and `ServiceShutdown`, which drains the ingest, flushes the history and closes it, went with
them: the service that reads the history neither starts the loop nor closes the history.

- A caller in the runtime calls `GraphHistoryAdminClient.<method>` (`@omniviewdev/runtime/api`) where it called `GraphHistoryClient.<method>`. `GraphHistoryClient` keeps the
  reads, `Subscribe` and `Unsubscribe` until the graph query service replaces it.
- In the host, both services are built over one `GraphHistoryAdmission` (`NewGraphHistoryAdmission`): the pool of 16 slots, the deadlines, the admission of a call and the words
  of a refusal are shared. `NewGraphHistoryService(admission, options...)` makes the reads and `NewGraphHistoryAdminService(admission, activity, options...)` the other.
  `WithDiskSpace` is an option of the admin service (`GraphHistoryAdminOption`); `WithAuthenticatedActionHistory` stays an option of the reads.
- In `internal/auditgate/policy.json` the ten rows are `GraphHistoryAdminService.<method>`, with the decisions and reasons they had: `ClearHistory`, `RetryClearing`,
  `StopClearing`, `RemoveOlderDetails`, `KeepOlderDetails` and `Compact` are denied; `ListClearable`, `ListOlderDetails`, `RecordLoss` and `CompactionCost` are allowed.

### Dead code removed (G1)

- The audit gateway's event rule `/graph/CHANGED` is gone: nothing emits an event of that name. The live graph's change signal `resource/graph-history/changed` is not that
  rule and is unchanged.
- `RelationshipGraph.GetBoundDeclarations` is gone: only tests called it. They read the bound snapshot (`boundSnapshot`) where they need what it holds.

## The graph history seam, version 2 (G3)

This lists what changed in `backend/pkg/graphhistory` (the seam) and `backend/pkg/graphhistory/graphhistorytest` (the kit and its reference), for
anyone who implements the seam or reads it. It lists what was renamed, removed or made stricter. What was added is in the package documentation.

### What an implementation must add

A type that implements [`Backend`] gains these methods, and the kit tests each of them:

| Interface     | Method                                                    | Contract                                                              |
| ------------- | --------------------------------------------------------- | --------------------------------------------------------------------- |
| `Reader`      | `Path`                                                    | shortest chain of relationships between two resources                 |
| `Reader`      | `Diff`                                                    | the net of the changes between two instants                           |
| `Reader`      | `PopulationChanges`                                       | the changes of populations in a window, a page at a time              |
| `Reader`      | `KeyChanges`                                              | the keys that began and ended in a window, a page at a time           |
| `Reader`      | `PopulationActionRuns`                                    | the action runs that link the resources of populations, with a cursor |
| `Sink`        | `SetKeyLinkRules`                                         | replaces the rules that join keys into links, and keeps them          |
| `Maintenance` | `SetCap`                                                  | sets or removes the size cap of an environment, and keeps it          |

A type that embeds `Backend` or `Sink`, as the test doubles of the host do, needs a method only when it must answer one of these.

A history that runs the kit gains two optional hooks in `graphhistorytest.Harness`. `Reopen` closes the history it is given and opens the same one again: the two sentences
that ask whether the rules and the caps are kept with the history across `Close` (`rules: the rules that join keys are kept ...` and `cap: the cap of an environment is kept ...`)
fail without it, as the sentence that needs `Harness.Hold` does, since a sentence that was not run has not passed. The other sentences never call it. `Drain` blocks until the sink has
told the handler of every commit that it has made: with it, the sentences that wait for an event not to come wait for nothing that a clock measures. Without it they wait for silence, until
no event has come for `Quiet`, which is now measured from the last event that came and no longer from the call, so a sink that throttles its notices must set `Quiet` above the throttle.

### Renamed and removed

- **The sense of an edge is no longer kept in its label, and is no longer a bool.** `Edge.Sense`, `Link.Sense` and `KeyLinkRule.Sense` (`SenseForward`,
  `SenseInverse`, `SenseSymmetric`) replace the `Inverse` bool of an edge, a link and a rule: `Inverse: true` is `Sense: SenseInverse`, and a reader that tested
  `link.Inverse` tests `link.Sense == SenseInverse`. A sense is required, and an edge or a rule that has none is `ErrInvalid`. A symmetric relationship reads both
  ways, so a walk crosses it from either end: by `Up`, by `Down` and by `PathDown`. The sense is part of the identity of an edge, and every read returns it: a
  relationship declared again in another sense ends the first and begins the second. The licence that let a provider write the sense into `Edge.Label` is
  withdrawn. A provider that did must write `Sense` and leave `Label` for a label. `MaxEdgeLabelBytes` is kept, as a plain bound. The edge of a statement envelope
  says its `sense`; its `inverse` stays, true exactly when the sense is `inverse`, so that a reader that knows two senses reads a symmetric one as forward.
- **`graphhistorytest.KeyReads`, `KeyAttach`, `KeySentences`, `LinkedResource` and the fixture reads are gone.** The six sentences of keys that waited for a seam with
  keys are in `Sentences()` and read the seam, and the links that keys made are read from `Link.Via`, where `LinkedResource` told them. `IngressFixture.Record` and
  `IngressFixture.ChangeSecurityGroup` take no `KeyAttach` hook any more, `Record` sets `Upsert.Keys`, and gives the history the rules of `IngressFixture.Rules`.
  The fixture's own `Key` type, with its `Key.Stored()` (the kind that a key is stored under, `@uses/<kind>` for a reference), and `KeyField.Reference` are replaced by
  `graphhistory.Key`, in which a reference is a key with a `Relationship`, and `KeyField.Relationship`.

### Bounds that changed

| Bound                | Before | Now   | Effect                                                                                  |
| -------------------- | ------ | ----- | --------------------------------------------------------------------------------------- |
| `MaxHistoryVersions` | 500    | 1,000 | a page of a history holds up to a thousand versions; a request for more is `ErrInvalid` |
| `MaxCursorBytes`     | 1,152  | 2,176 | a cursor of a find names an environment, a type, a scope key and a name                 |

The history cap of 1,000 is the seam's, and the host's bound is the same number: a page of versions of the hub is bounded by `graphquery.MaxHistoryVersions`, which is `graphhistory.MaxHistoryVersions`
(see "The hub"), so that no bound of the host, of a generated binding or of the runtime's types says another.

New bounds: `MaxKeys` (32 for a resource), `MaxKeyValueBytes`, `MaxKeyLinkRules` (256), `MaxKeyKinds` (64 in one read), `MaxFindLabels` (16),
`MaxPathHops` (6), `MaxPathNodes` (1,000).

### Reads that are stricter or wider

- **`FindQuery`:** `Environment` and `Type` may be empty when the query names a key (`Key`), labels (`Labels`) or a name (`Name`); a find that names none of
  them still names one type of one environment. The cursor of a find carries the environment, the type, the scope key and the name where it left off, so a
  cursor from before is not valid. A `Scope` needs a `Type`.
- **`NeighbourhoodQuery.Links` and `ChangesQuery.Links`** are new, and false leaves a read as it was. `Link.Via` is nil for every relationship that a
  provider declared.
- **`ChangesResult.Keys`** is new, and empty for a history that carries no key.
- **`Depth` on a change** is new on `NodeChange`, `LinkChange` and `KeyChange`: the signed hop distance of the resource from the root of the read (negative up, positive
  down, zero for the root), the nearer of the distances of the walks at the two ends of the window, and zero in a feed, which has no root.
- **`StatementQuery.Links`** is new, and false leaves a statement as it was. True lets the relationships of its pattern be the links that keys made, held by the resource that
  refers, and the edge of the envelope says what joined its ends in `via`, with its `sense`.
- **A neighbourhood, a path, changes or a diff that crosses links depends on the start of the history of every environment in `Allow`**, and not on its root's alone: it says
  `BeforeHistoryStart` for an instant before the latest of those starts, whether or not a resource of that environment is returned.
- **`ActionRun.Recorded`** is new: the instant the sink committed the run, in the clock of the history. The sink stamps it and ignores one that comes with the run, and
  `PopulationActionRuns` windows and orders by it, where it went by `Finished`, which the host reads from its own clock before a worker records the run. A run recorded
  after a window ended is in the window that follows. `Settled` and the `At` of the event of a run vouch for it. A run kept from before has no stamp: see the journal below.
- **The cursor of a feed fixes its end.** A read of `PopulationChanges`, `KeyChanges`, `Changes` or `PopulationActionRuns` that leaves `To` empty ends its window at the `Settled`
  of its first page, and the cursor carries that instant to the pages that follow, so that a frame that commits late, stamped before the place the pages have reached, and a run
  that is recorded while the pages are read, are in the window that follows. An implementation that read the clock on every page must fix the end.
- **`KeyChanges` depends on every population of `Allow`**, not on those of the keys it returns, and a page of it may be short, or empty, with a `Next` and the cause
  `scan`, when the bound on its work ends it before the page is full.
- **The start that an answer tells is that of the populations of `Allow`.** `Coverage.HistoryStart` and `Coverage.BeforeHistoryStart` of a feed of keys, and of a find that names
  no environment, depend on the populations that the list holds and on none outside it: a population of an environment the list leaves out that began recording later moves neither.
- **`StatementResult.Cost`** is new. A statement that is explained returns the same cost as one that is run.
- **`Event.At`** is new on `EventCommitted`: the instant its commit is complete up to, canonical and never later than the clock. A call of `SetKeyLinkRules`
  that changed the rules, and an expiry that a cap made, are told as `EventCommitted` with `Overflow` naming the environments they may have changed.

### Keys

- **`Upsert.Keys` is the complete set of keys of a resource**, as `Upsert.Edges` is for its relationships: a key the set leaves out ends, a key it repeats
  goes on, and a resource that is recreated or removed ends its keys. Keys are not part of a version, so a change of keys alone opens none.
  `Upsert.Keys` empty gives a resource that carries none, which is what a provider that sends no key means.
- **A link that keys make is never written.** It is made when a read crosses it (`Links` true), by the rules in force, and lasts while both keys do. A rule that goes
  takes its links with it at every instant, and a rule that comes joins the keys of the past too.
- **The rules and the cap are kept with the history.** `SetKeyLinkRules` and `SetCap` survive `Close` and the opening of the history again, so that a read before the host
  sends its rules joins the keys with the ones in force when the history was closed, and a set that is the one in force changes nothing.

### Who owns size

The size policy moves from the host to the history, one environment at a time. The cap of an environment (`Maintenance.SetCap`, `Info.Environments`) is the history's: it
expires the oldest history of that environment by itself, never refuses a write and never deletes live state, and it touches no other environment. The host keeps no
policy of size: its trim of the whole store, by `Usage.UsedBytes` and one horizon for every environment, is gone (`sizeHorizon`, `graphHistoryTrimShare` and
`graphHistoryKeepAtLeast` with it), and the loop of `GraphHistoryAdminService` asks `Maintenance.Expire` for the horizon of the retention alone, so that no environment loses
history to the size of another.

What the host does is pass the person's limit on. `GraphIngest` gives the history `SetCap` with the setting `graphHistory.maxSizeMiB` for each environment a connection names,
when the connection first names it, before any session of the connection writes into it (a history that does not take the cap stops the plan, which is tried again), and again for
every environment it knows when the person's settings change (`GraphIngest.SettingsChanged`). The history keeps the cap, and keeps to it after a restart and a new run of the host.
Nothing in the host polls for it, and the host measures and estimates nothing.

- **The limit is per environment.** `graphHistory.maxSizeMiB` was the most the history of all connections together may use; it is now the most the history of one environment
  may hold (the setting is the same, its name is the same, a value a person set stays and means the new thing). An environment is one cluster or account, which a connection
  reads; two connections that read one share it, and one limit. The total is therefore at most the number of environments times the limit, which the settings page shows as the
  size of each connection against the limit and no longer as one gauge of the whole history. The setting is labelled "Limit per connection (MiB)".
- **What a window learns.** `graphquery.Info` has a new `size` (`graphquery.Size{usedBytes, capBytes, overCap}`, the runtime's `GraphHistorySize`): what the history says it holds
  of the environments the connection reads, added up, against the caps it keeps for them (`capBytes` is zero when one of them has none, and `overCap` says that what is left
  is live state that the cap never deletes). It is told only to the person's own window (`WithSize`, which `GraphQueryService.Info` passes for a window the host created and the
  transport authenticated, as for the whole of an action run) and is zero in every other answer, because the size of an environment counts what is recorded of populations the caller's
  reach leaves out. `Info.usage` is the history's whole file, as before. The Graph page's disk line is the connection's `size.usedBytes`: it said the size of the whole history.
- **Compacting is still the person's**, and is costed by `Usage.FileBytes`, which is the size of the file on disk.

### What a history that was recorded before does

Version 2 changes what is stored (the sense of an edge, the keys, the size of an environment), and there is no migration and no dual read. The graph
database of a history from before is set aside when the new store opens, and the history of each environment starts again from what is listed next.
The action run journal (`action-runs.db`) is set aside with it, and the history of runs starts again too: a run that finished before is not read afterwards. Only the two people who build
Omniview have a history today, so there is no in-place upgrade; an empty history after the update is the layout reset and no fault. Every run that a read returns carries `ActionRun.Recorded`, the
instant the sink committed it, which the sink stamps itself.

## The hub (PR 4 of the phase)

The read half of `GraphHistoryService` is `GraphQueryService` (`backend/pkg/plugin/resource/graph_query_service.go`) over the hub `backend/pkg/graphquery`. The hub is the
only package that reads the seam (`graphhistory.Reader`) for a window, an agent or a plugin, and every caller kind is admitted by one path before the reach is applied.
There is no alias and no second reader: every caller moved.

- Go: `GraphHistoryService` → `GraphQueryService`; `NewGraphHistoryService` → `NewGraphQueryService` + `NewGraphHub`; `GraphHistoryTarget` → `graphquery.Target`; the
  `GraphHistory*Request` and result types → `graphquery.*Request` and the typed results; `invocation.TrustedUI` / `invocation.ExternalAgent` → `KindWindow` / `KindAgent`;
  `NewGraphHistoryAdmission(validate, realm, boundary, settings, ingest, log)` takes no backend; `NewGraphHistoryAdminService(admission, hub, presence, store, activity)`,
  where `presence` is `graphquery.NewPresence(reader)`, the host's own question of whether the history holds a type of an environment (it was `Hub.Holds`, a read with no
  principal, and is handed to the admin service alone);
  the hub and the service take the policy of the reach (see "The cutover through the hub (G2)"). The operation names are `graphquery.<Method>`; the maintenance ones stay `graphhistory.<Method>`.
- Runtime: `GraphHistoryClient` → `GraphQueryClient` (`@omniviewdev/runtime/api`) with the same functions (`Info`, `History`, `actionRuns`, `Neighbourhood`, `Find`,
  `Changes`, `Coverage`, `Statement`, `Catalog`, `Subscribe`, `Unsubscribe`). `GraphHistoryPopulation.environment` is removed: a population is `{type, scope}` of the
  connection that was asked about, and no environment handle reaches a window.
- The statement envelope is version 2: `env` is replaced by `connection` in a node's `ref`, an edge's `src_ref` and `dst_ref` and in `meta.unobserved`. There is no reader of
  version 1; a window rejects a version it does not know.
- The names of the members of the envelope are exact. `encoding/json`, which the host decodes the envelope with, matches a name without regard to case (and by Unicode folding: a
  long s is an s, the sign of the kelvin a k), and a window reads a name as written. An implementation of the seam writes every member that the host reads under the name this
  package gives it, and `StatementResult.Validate` refuses an envelope whose object names a member twice, or names one that the host reads in another case (`"Graph"`, `"VALID_TO"`,
  a second `"KIND"` in a `via`, an `"edges"` with a long s): `graphhistory.EnvelopeObject.MisspellsMember` is the one rule, and the hub's translation applies it to the objects it
  reads. A name that the host does not read (`id`, `attrs`) may be spelt as the implementation likes, and the keys of a label stay data.
- A statement needs permission to read every member of each population in reach. A partial grant is refused before planning, even when the population is empty.
- Text in a reserved environment handle form fails the call, whether or not the handle was issued. This includes columns, cells, labels, attributes and relationship text. The whole text must match `env-ref-` followed by decimal digits or the history provider's lowercase UUID-shaped handle with version nibble `f` and variant nibble `8`, `9`, `a` or `b`. UUIDv4 and UUIDv7 resource IDs and `elementId` values are ordinary data. When an older provider still uses UUIDv7 environment handles, UUIDv7 text remains reserved for that call. Ordinary text containing a handle as a substring is not reserved.
- A read of versions is bounded by `MaxHistoryVersions` of `backend/pkg/graphquery/limits.go`, which is 1000: the host's own bound was 500, so a read that asked for more than
  500 versions now gets up to 1000.
- A statement over a remote window stays denied; `GraphQueryService.ActionRuns` is allowed to a remote window as the list without the session labels and the parameter
  hashes, and only an authenticated host window is shown the full runs.
- What only the person's own window may do is decided by a marker and never by being a window: the realm marks the principal of a native window it saw the host create
  (`WithNativeWindowCreation`), and only that realm says it: `(*WindowRealm).HostWindow(principal)`, through `invocation.HostWindows`. There is no `Principal.HostWindow()` and
  no exported `ForHostWindow`: a realm made elsewhere with a creation hook marks windows of its own, which the realm a service stands on does not take. A browser page, a
  session of the audit gateway and every window of a realm without that hook (the server build) never carry it. Every method of `GraphHistoryAdminService` requires it of the
  realm of the admission, and `ActionRuns` shows a session label only to such a window that the transport authenticated for the call
  (`AuthenticatedWindows.CallerCurrent`). `AdmitCaller` no longer decides either. History maintenance is therefore not offered to a window of the server build.
- The activity list shows the label of an agent session (`Actor.sessionLabel`) only to a window of that realm: `activity.NewService(root, emit, activity.WithHostWindows(realm))`,
  and only in a reply to that window's own call (a snapshot, an attachment, a subscription, the record that a presentation control or a stop returns). No event carries it: an
  event reaches every window and every socket whichever subscription it was built for, so the label of a session that began after a window read its snapshot shows in that window
  once it reads the next one. `(*WindowRealm).HostWindow` says false once the window has closed, so that a principal that a service kept does not outlive its window.
  A page of a browser and a session of the audit gateway read the records without the label (the kind of the actor is still shown), and so cannot join the identifier of a run
  to the session that made it. For the same reason `GraphQueryService.ActionRuns` names a run for a caller that is not shown the whole of it by a keyed digest of its identifier
  (`ActionRun.runID`), the same for the same run in every read of the process: a row key, and no record's identifier.
- Every cursor a window is given is the hub's own: `graphquery` seals each cursor of the seam (AES-GCM, a key that is random for the process) for the caller, the read and the request
  it continues, and opens each it is sent. A cursor that does not open, because it was forged, or is another caller's, another read's or another request's, is refused as
  `INVALID_REQUEST`, in the same words, before the history is asked anything: a cursor that does not open costs no read of the seam, `Info` included, and no computation of the reach.
  A cursor is no longer the seam's text, and holds no environment handle; `graphquery.MaxCursorBytes` is the longest sealed cursor, 2,939
  bytes, where it was the seam's 2,176. A cursor of the seam is not a cursor of the hub: none survives a restart.
- A read of the hub names the principal it is made for, and it must be the caller that admitted the call (`FORBIDDEN` otherwise): the reach is computed from the call, so the
  two cannot differ. `Hub.Words` answers the end of a call with the bare error of the context.
- The shared admission of the graph services admits the target of a call before it takes a slot, and holds each principal to the calls its kind may run at once of the
  16 slots (a person's window 8, a plugin's UI or a plugin 4, an agent 2): the numbers of `backend/pkg/access` (`CallLimit`), which `access.Calls` counts. Each page of a browser is a
  principal of its own, so the principals that are not the person's own, which are every one but the host and a window the host created itself, run `access.GuestPool` (8) of
  the 16 together, and the person's windows always have the other half. `access.NewCalls(hosts)` takes the realm that says which windows the host created, and counts every
  window as a guest for a nil one.
- The agent's `related` tool still returns the content of the resources it names as it did, and is not changed by the hub: what it returns is for G7 / AC1.
- The limits that the live graph, the settings, the request validation of the observation and the agent's tool held for themselves are the table of `graphquery/limits.go`:
  `graph.MaxResultItems` → `graphquery.MaxRelated`; `maxSubgraphDepth`, `maxDependencyTreeDepth`, `maxGraphHistoryDepth` and the literal 5 → `graphquery.MaxNeighbourhoodDepth`;
  `maxSubgraphNodes` → `graphquery.MaxNeighbourhoodNodes`; the tool's `Limit: 1000` → `graphquery.DefaultRelated`. The numbers are the same.
- The Graph page has one switch of the removed resources, "Show removed resources", for what the canvas draws and what the finder finds (the finder asks the hub with
  `includeRemoved` as the switch says, on by default). The finder's own "Include removed resources" switch, `GraphSnapshot.finder.includeRemoved`, `setFinderRemoved` and
  the tab memory `finderRemoved` are gone. The card of a kind has no search of its own: the finder of the Explorer lists the resources of the kind that is chosen.
- `graphhistorytest/bench_test.go` is `backend/pkg/graphquery/bench_test.go`. Each leaf of `BenchmarkGraphRead` has the leaves `seam` and `hub`, and there is a leaf `Info/seam`.

## The cutover through the hub (G2)

Every read of the history takes what it may read from `access.Policy.Reach` (`backend/pkg/access`), and `graphquery` is the package that calls it. The reach that the host
computed for itself, its locator and the assumption that a read has one connection are gone, with no alias and no second path.

- Go: `GraphIngest.reach`, `graphHistoryLocator`, `reachEnvironment`, `graphHistoryReachOperation` and `notObservedError` are deleted. `graphquery.Reach`, `graphquery.Location`
  and `graphquery.ReachFunc` are deleted: `graphquery.Config.Policy` (`*access.Policy`) is the one source of the reach, and `graphquery.AdmitFunc` takes an `access.Location`.
  `NewGraphHub(reader, admission, policy)` and `NewGraphQueryService(admission, hub, policy)` take the policy that `main.go` builds from the ingest, the agent authority and the
  authenticated windows: `access.New(graphIngest, access.WithAgents(...), access.WithWindows(...))`. `WithAuthenticatedActionHistory` and `GraphQueryOption` are deleted: the
  service shows the full runs of `ActionRuns` to the window that `Policy.AuthenticatedWindow(ctx)` names for the call, and only when the realm of the admission says the window is
  the host's own (`HostWindow`), so a browser page and an audit session still read the trimmed runs.
- `access.Reach.Ref(plugin, route, ref)` returns the ref to read and the reason it cannot be read (`access.Reads`, `NotConnected`, `NotObserved`, `NeverRecorded`, `NotPermitted`,
  `Capped` and the new `Unlisted`). The hub answers each reason in the words the host's own reach gave: `UNAVAILABLE` "The connection is not connected." and "The history of
  this kind is not being read just now.", `NOT_FOUND` "No history is recorded for this connection.", `FORBIDDEN` "The caller may not read the history of this connection." and
  `RESOURCE_LIMIT` "The caller can reach more populations than one read covers.".
- `access.Observation.Unobserved` is a list of `access.Unobserved{Type, Reason}`. The reason is `access.Refused` when the provider answered `FORBIDDEN` or `UNAUTHORIZED` to the
  source's last request, and `access.Pending` otherwise. `access.Connection.Unobserved` carries the list to a caller of `Reach`.
- Only a window reads the graph through `GraphQueryService`, as before the cutover: `requireWindow` is the caller rule of every read, so a host, a plugin-ui, a plugin, an agent or an
  automation is refused `FORBIDDEN` after the boundary admitted the call and before a place or a slot is taken, a route is looked up, or the host or the history is asked anything.
  `Subscribe`, `Unsubscribe` and the admin service keep it too. The hub holds its own rule beneath it: every read of the hub first asks `access.Policy.Admits`, which refuses a kind that has
  no rule (`FORBIDDEN`, "Graph history is not read by this kind of caller."), and only then computes the reach. An agent reads nothing: `main.go` gives the policy no `access.WithAgents`, the
  policy refuses an agent while it has none, and `mcprelay.Authority.Reads` (a port that checked the plugin switch and the connection policy, and none of the session, the bound call or the
  tool gates) is deleted. G7 builds the principal-aware port with `agentout`; the relay's `related` tool keeps its own path to the graph until that port exists.
- A read of the hub is decided in this order: the call is the caller's, its kind reads a graph, the reach says whether it may read the connection (`FORBIDDEN` when it may not), the history is
  on and open and recording is on for the connection (`UNAVAILABLE`), and only then is a call that reads nothing answered from why. A caller that is refused is told nothing of the state of
  the history and costs it no read. `Info` follows the same order, with no exception for a request that names no connection: a kind that reads no graph and a caller that may not read the
  connection it names are refused, where both were answered with the usage, the sizes and the settings. What keeps the history (the loop that expires it) asks `graphquery.Presence.Open` and
  the settings, and not the hub.
- `access.WithRecording(settings.Enabled)` makes the person's switch of recording part of the reach: a connection that is not recorded is listed `notObserved` and the host is not asked about
  it, whether a call names it or expands to it. It was checked for the connection of the request alone, and the ingest stopped the sources of the others in its own time.
- A read names every connection of its call: the one of its target, and the ones `graphquery.WithTargets(...)` adds (no caller of the host passes any yet). A statement or a
  catalog that names no connection reads every connection the caller may read, up to the caps of `graphquery/limits.go`. `Find` and `Coverage` read each environment of the
  reach in turn, and a page of a find goes on from one environment to the next: its cursor begins with a tag of the environment it goes on in (a keyed digest of the call's binding and the handle, 12 characters:
  no handle reaches a window, and two cursors of different calls never say that they go on in one environment), and the seal binds the cursor to the call, to its `WithTargets` connections and to that tag, so a cursor cannot be moved to another environment or replayed
  under another set of connections; a page that goes on in an environment the reach no longer holds is `RESET_REQUIRED`.
  `Neighbourhood`, `History`, `Changes` and the statement read the populations of every environment of the reach as one list, and `Info.historyStart` is the latest start
  among the environments reached. No read reaches the seam with an empty list, or with one over `graphhistory.MaxAllow`.
- `Coverage.skipped` lists the connections a read left out and why (`notConnected`, `notObserved`, `neverRecorded`, `notPermitted`, `capped`). It is `[]` when none, never null.
  `StatementResult`, `ActionRunsResult` and `Info` carry the same `skipped`, so no read that can leave a connection out says nothing of it. The runtime's `GraphHistoryCoverage`,
  `GraphHistoryInfo`, `GraphActionRunsResult` and `GraphHistoryStatementResult` declare it, and the Graph page marks a read that has one as partly observed, with the mark it has for the kinds
  that were not observed.
- A coverage that discovers asks the history for one environment at a time: a population of another environment in its answer is refused as `INTERNAL`, whether or not the caller may read it.
- Tests: `TestGraphHistoryEveryKindOfCallerIsAnsweredEveryReadAsItWasBeforeTheCutover` is a table written out from the old code (60d700777: `GraphIngest.reach` and `notObservedError`, and the
  tests of `graph_history_reach_test.go` and `graph_history_service_test.go`), over every kind the `invocation` package exports (it reads the package, so a kind that is added without a row fails
  it), every read of the service (the nine, and the two that name no connection) and the situations a connection can be in. It was not run against the old code for the rows added to it; the
  window rows it shares with the first version of the table were green there. What it records as changed is one outcome: a statement or a catalog that names no connection was answered "The
  connection is not connected.", and reads every connection the caller may read now. `TestEveryCallIsAdmittedAsAWindowOnlyAndReachesNothingForAnyOtherKind` holds every other kind to a refusal
  that takes no slot and asks the host and the history nothing. `TestIngestReachNamesTheTypes...`, `TestIngestReachLeavesOutATypeTheBoundaryRefuses` and
  `TestIngestReachSaysWhyAConnectionHasNoHistory` tested a function that is gone; `backend/pkg/access/reach_test.go` and the table hold the same words.

## One graph: the extractor and the ingest (G5)

- `backend/pkg/graphextract` is the one place that reads a declaration from the body of a resource (`Read`, `TargetScope`), matches a selector (`Selector`), keeps the labels that selectors
  are answered from (`Index`) and makes the edges of a member (`Reader.Read`). The three extractors are gone: `graph.Indexer` binds what `graphextract.Read` returns to the live graph
  (`bindEdges`, `addNamed` and `addSelected` replace `extractEdges`, `extractFieldPath` and `extractLabelSelector`), the demand graph asks the SDK's `ExtractorMethod.Valid` where it
  compared three strings, and the ingest reads its declarations through a `graphextract.Rule`. `graph/selector.go` is `graphextract.Selector`; `ingestHolderIsObject` is the SDK's
  `RelationshipDescriptor.HeldBySource`; `edgeLabel` is `graphextract.Label`.
- The ingest records the edges of a selector (`labelSelector` and `labelSelectorObject`). The resource that selects holds them, as the resource that uses holds a `uses` edge, up to the 256 edges
  one resource holds. A change of the labels of a candidate records the selectors that it alters again: the index lists each selector under one of its pairs, so a change finds the
  selectors that name a label the candidate has or had, and the few that name none, and no other. The source of the selector's type records those resources again, whether or not they
  changed. A selector does not claim its origin until the index holds every candidate of the scope it selects in (the type was listed whole, or the scope was): a history that holds edges
  of the selector keeps them until then, and is not told that the selector selects nothing.
- The source of the selected type vouches for the index only while it observes the type. When its session loses continuity (the source resets) or says that it now lists only part of the
  type, the index answers no selector from it, and no selector claims anything, until the type is listed again: the history keeps the edges as it holds them, so that no edge is opened to a
  member that is gone, or closed for one the host cannot see. Nothing is recorded again for the gap, because a holder that was recorded again then would say nothing. The listing that covers
  the type again marks every holder that selects in it, once, and a holder is sent only if what it selects is not what the history holds. A change of a member marks no holder while its
  scope is not covered.
- The ingest records the derived links of a member of a type it records, to a type it records in the same environment, as edges held by the member that carries them, in the direction the
  link states (`owns` and `member_of` links are `EdgeIncoming`: the carrier is the owned resource, or the group). A link adds no type to the plan. The origin of the edges of a relation of links is
  `link:<relation>`, and the relations a type declares in `ResourceType.Links` are claimed with its other origins. A link that repeats an edge a declaration makes is recorded once, as the
  declaration's edge. A resource that holds more than 256 edges in all keeps the first 256 by origin, then by the scope and the name of the target, and the pass says so in one warning:
  "graph history cut the edges of resources that hold more than it records".
- The origin of a declaration that is a selector includes its method; the origin of every declaration that reads a field path is what it was, so no edge that is recorded closes at the upgrade.
- A relation of a plugin's own (`<plugin>.<name>`) is admitted only when its prefix is the plugin's ID, and every declaration of it names one direction (`graphextract.Admit`, for what a plugin
  declares, and `graphextract.AdmitLinks`, for the relations a type declares for its links). One that is not is left out of the ingest (and a declaration of it, of the live graph), and
  `Recording.UnrecordedRelationships` names it, as it names a relationship the host records no edge of. It also names a relation that only types the ingest does not record declare for their
  links, a relationship whose declarations all point at types the ingest does not record (the state of that type was all a window was told of it before), and a relationship that selects by
  labels while the type it selects is not recorded yet. A selector is no longer named for being a selector.
- Tests: `TestIngestPlanLeavesSelectorsOutAndSaysSo` and the selector row of `TestIngestSaysWhatItRecordsOfAConnection` pinned that a selector is not recorded, which is no longer true. The
  tests of the matcher and of the extractor of `graph/graph_indexer_test.go` stay with the live graph, which they test; the ones of `graph/selector_test.go` and of `edgeLabel` are
  `graphextract`'s (`selector_test.go`, `read_test.go`).

## The statement language names no environment (G4)

A statement no longer names an environment, and a refusal says its place. This lists what changed in `backend/pkg/graphhistory` (the seam), `graphhistorytest` (the kit and its reference), `backend/pkg/graphquery`
(the hub) and the Graph page's editor. The rule and its reasons are in `DECISIONS.md` ("The statement language names no environment"). The envelope is still version 2: its references say `connection`
for what the history says `env`. Version 3 (typed, with the references of the graph read by one parser) follows.

### What an implementation must change

- **`env` is no word of the language.** A statement that writes `env` as a property of a node, a key of a pattern or of a map it passes, an option or an argument of a procedure, or a column that a procedure yields is
  `ErrInvalid`, with a diagnostic whose place is exactly that word. The allow list selects the environments a statement reads: the kit's sentences pass no `env` in the text and none in `Params`, and `k.params()` is gone.
  A parameter that is named `env`, and the text `'env'`, stay what they were. A statement that was refused for naming an environment that the list leaves out is now one that cannot be written.
- **A node that a pattern names is one resource.** A statement whose node gives its type, its scope and its name, held by more than one environment of the allow list, is refused with a diagnostic whose place is the node
  (`AMBIGUOUS_ENDPOINT` in the reference): a call names one by narrowing its allow list. A plan reads nothing of the history and is never refused for it. A named start is one anchor in `StatementCost`.
- **The start of the history** decides for a statement as of an instant by the environments of its list alone, from the earliest start of them: an environment that the list leaves out, and that began earlier, gives the
  instants between the two no history to read. It was told by naming that environment before.
- **No answer shows a handle.** No column, cell, line of a plan or notice holds the handle of an environment. `meta.notices` is always empty: `StatementResult.Validate` refuses a notice, and `notices` is a member the host
  reads, so `graphhistory.EnvelopeMeta` names it (`"Notices"` is a misspelling). An implementation that printed `of environment <handle>` in a notice says it in none.
- **`Diagnostic` gains `Code`, `EndLine` and `EndColumn`.** The code is a token of at most `graphhistory.MaxDiagnosticCode` (32) characters of `A` to `Z` and `_`, opaque to the host (`ValidDiagnosticCode`); the end is the position
  just past the place of the fault, not before its beginning (`Diagnostic.PlaceIn`). Every refusal of a statement that an implementation can say why carries both, whatever the fault is. A diagnostic whose code is not a token, or
  whose place is not in the statement, is no diagnostic to the hub, and the call is the host's words for an invalid request.
- **The kit.** New sentences, each with a mutation of the reference that fails it: `statement: the language names no environment`, `statement: no column, cell, line of a plan or notice`, `statement: a node that a pattern
  names is one resource` and `statement: a refusal says what is wrong and where`. The sentence of the start of the history is `statement: an instant before the history starts has no history to read, and the start of an
  environment that the list leaves out decides nothing`; the mutation `mutStatementStartNeedsEnv` is `mutStatementBeforeStartIsAnswered`. A history that runs the kit and reads procedures must refuse the forms of
  `sentenceStatementNamesNoEnvironment` at the word `env`.

### Removed

- The hub's masking of the rows of a statement: `translation.rowsValue`, `environmentHandles`, `handleClass`, `maskedLengths`, `checkString` and `call.populationOfEnvironment` are deleted, with the tests that pinned them
  (`TestNoEnvironmentHandleReachesAWindowInTheRowOfAStatement`, `TestARowThatHoldsTheEnvironmentOfTheCallIsAnsweredWithItsConnection`, `TestARowThatHoldsAnEnvironmentOfAnotherConnectionOfTheCallSaysThatConnection`,
  `TestARowThatHoldsAnotherEnvironmentTheHubKnowsIsAnsweredWithTheEmptyText` and `TestARowThatHoldsTheEnvironmentOfTheCallIsAnsweredWithItsConnectionWhateverTheHistoryTellsOfIt`). A
  string in a reserved handle form fails the call as `INTERNAL`, "Graph history returned an answer that cannot be shown.", and the host is told that the history broke a rule. Nothing says the
  connection or the empty text in place of a handle any more.
- `graphquery.positionIn` is `graphhistory.Diagnostic.PlaceIn`.

### For a window

- `graphquery.Diagnostic` and `GraphHistoryDiagnostic` gain `code`, `endLine` and `endColumn` (the runtime's are optional, as a window that reads an older host meets none). The editor offers no `env` as a property of a node or a key of
  a pattern (`ui-next/graph/core/language/vocabulary.ts`), and no completion test or example writes one. A statement that a person wrote with `env` is refused at the word.
- The envelope's `meta.notices` is always empty.

## The graph history seam, keys version 3 (G5b)

Rules that join two holders and a pair of keys, conflict marks, a cap on what a reference joins, the links to what the allow list leaves out and the references that nothing holds. This lists what changed in
`backend/pkg/graphhistory` (the seam) and `graphhistorytest` (the kit and its reference) for anyone who implements the seam or reads it. The rule and its reasons are in `DECISIONS.md` ("Rules that join holders and
pairs, and what marks and bounds their links"; "`LinkVia` names one key, and the second key of a pair"). The seam gains no method: a history that implements `Backend` still does, and its build fails or its kit
fails until it implements the members below.

### What an implementation must change

- **`KeyLinkRule` has a join.** `Join` is required (`reference`, `holders` or `pair`, `graphhistory.JoinReference`, `JoinHolders`, `JoinPair`): a rule with none is `ErrInvalid`, and the host names `reference` for the rule
  that the seam had. `With` is the second kind of a pair and `Agree` the other exclusive kinds that a rule of holders compares two holders on. A rule is no longer comparable with `==`: `graphhistory.EqualKeyLinkRules`
  says whether two sets are the same set, which is the test of a set that changes nothing and is told to no one. `ValidateKeyLinkRules` refuses a rule of holders or of a pair that reads one way, a pair with no
  second kind or with the first one again, a rule that names a second kind or kinds to agree on that its join does not, two rules that join one thing (a kind and a relationship of references, the holders of a kind, a pair
  of kinds in either order), and a set that makes a kind both exclusive and shared. A store that keeps the rules keeps the three new members with them.
- **A link of holders or of a pair.** Two resources that hold one value of the kind of a rule of holders are one link: of the relationship the rule names, reading both ways, held by the resource whose reference sorts first,
  returned once whichever of the two a read starts from, lasting while both keys do, never between a resource and itself. A rule of a pair makes the link only where the two resources hold the same value of both kinds, and says
  the second key in `LinkVia.With`. Neither writes a key: `Find` and the feed of keys tell what the resources were given and no more.
- **`Link.Conflict`** is true on a link of holders whose resources each hold a value of a kind of `Agree` and share none. It is judged with the keys that the two held when the link began, in every read that tells the link,
  and neither resource is hidden.
- **The cap on a reference.** A reference joins at most `MaxLinksPerReference` (8) holders, the first in the order of their references among those that the read may see and that held the value at its instant. The read says how
  many it left out, `LinkCuts` (`LinkCut{Rule, Count}`, by rule) on `NeighbourhoodResult`, `PathResult`, `ChangesResult` and `DiffResult`, and names `CauseFanOut`; a statement says `fan_out` in `meta.truncated`. The reverse side is
  not capped. The links between two resources that a window already holds are not cut. A resource at the last level of a walk tells no cut.
- **`NeighbourhoodQuery.Beyond`** asks, with `Links`, for the links that keys made to resources that `Allow` leaves out: `NeighbourhoodResult.Beyond` holds one `BeyondLink` for each (the resource of the walk, relationship, sense,
  whether it holds the link, kind and rule, strength, and the environment and the type of the far end), each once, in order, at most `MaxBeyondLinks`, and `CauseEdges` when more were left out. The far end is no node and no link of
  the answer names it, and a read that does not ask is answered as if it did not exist. A relationship that a resource declared to such a resource is never told.
- **`Coverage.Dangling`** counts, by kind, the references of the resources of a neighbourhood that crosses links that a rule joins and that no resource the read may see holds the value of at the instant. It names no value. It is
  absent from the encoding when it is empty, as `LinkCuts`, `Beyond`, `Link.Conflict` and `LinkVia.With` are.
- **The envelope of a statement says `via.with`** for a relationship that a pair made: `{"kind", "value"}`. The host reads its members by their names (`graphhistory.EnvelopeKey`, and `"with"` among those of
  `graphhistory.EnvelopeVia`), and `StatementResult.Validate` refuses one that names no kind or value. A history that writes the envelope writes `with` under the same rules as the other members of `via`.
- **The kit.** Nine sentences, each with the mutations of the reference that fail it: `rules: two resources that hold one value of an exclusive kind ...`, `rules: a pair of kinds ...`, `rules: two holders of one value that
  disagree ...`, `rules: a reference joins at most eight holders ...`, `reach: a link to what lies outside the list is told only when asked ...`, `coverage: a reference to a value that nothing holds ...`, `keys: a resource carries at
  most the bound ...`, `keys: a link writes no key ...` and `keys: a value is compared byte for byte ...`; `rules: a set replaces the one before it` refuses the new sets that are not valid. `graphhistorytest.StoreEvaluator` runs
  the SDK's `linktest` cases through a history: `linktest.Run(t, linktest.JoinStore, graphhistorytest.StoreEvaluator(harness))` is the conformance of a history's join, and the reference passes it.

### Removed

- `graphhistorytest.LinkCases()`, `LinkCase`, `LinkJoin` (`JoinHub`, `JoinStore`, `JoinBoth`) and the phases of the table: the cases are the SDK's (`linktest.Cases()`), and `LinkCoverages()` is the map from each case to the sentences
  that say its store half and the tests of the hub that run its hub half. The name of the history provider is gone from the kit.

### For the host

- This migration pinned SDK v0.46.1, which has `pkg/link` (the key kinds, the declarations and `linktest`). At that pin, the runtime bindings gained the `actionPreview` and `linkKeys` members of `Feature`.
- The hub and the window read no new member yet: the hub's reads pass `Links: false` and no `Beyond`, as before.

## G5 PR 3a: the live fallback

### Changed

- **`Neighbourhood` is read live for a connection the history holds nothing of.** Recording off for the person or for the connection, a connection that observes none of its types, and a build with no history are answered by a
  walk of the connection as it is now, when the host gives the hub a `graphquery.Live` (`Config.Live`; `resource.NewGraphLive` is the host's). Every edge of such an answer has the origin `live`
  (`graphquery.OriginLive`), and the answer is complete up to no instant: `settled` is empty. A neighbourhood at an instant of such a connection is not answered live.
- **Every other read of such a connection is `UNAVAILABLE` and names the connection**: "No history is recorded for connection <id>." It replaces `NOT_FOUND` "No history is recorded for this connection." for a connection that observes
  nothing, and "Graph history is not available." for a call that names a connection while the history is off. A connection that is not connected is told so before the history is asked: "The connection is not connected."
- **`Coverage.unread`** lists the types that can hold the relationships a neighbourhood asked for into its resource and that the connection is not reading, each with `pending` or `refused` (`graphquery.Unread`), and the
  answer is then `partial`. The hub reads which types can hold them from `Config.Holders` (the ingest's plan); a live walk reports the types whose listing the plugin refused. The field is left out when it is empty.
- **`resource.NewGraphHub`** takes the live walk as its fourth argument (nil for none).
- **A connection the caller may not read is refused before the history says anything of it.** A call that names a connection the caller may not read is `FORBIDDEN` whatever else it reaches, and is not told whether recording is
  on for the connection.
- **A history that is down is not a connection that records nothing.** A history whose file cannot be used answers `UNAVAILABLE` "Graph history is not available.", as it did, and is never answered live. Only recording off (the person's
  switch, or the connection's) and a build with no history are read live, and a resource of a scope that the connection does not list is refused whether the history is on or not. A connection
  whose observation stalled (the host was told nothing of what it observes in the time it had for it) is skipped and said, and is not read live either: it answers `UNAVAILABLE` "The history of this
  kind is not being read just now." until the host tries it again.
- **A live walk's failures are told in the host's sentence for their class.** The class (`FORBIDDEN`, `UNAUTHORIZED`, `NOT_FOUND`, `RESOURCE_LIMIT`, `RESET_REQUIRED`, `UNAVAILABLE`, `UNSUPPORTED`) is kept and the text a plugin gave is not;
  any other class is `INTERNAL` and is logged as a class.
- **`graphquery.LiveRequest.Admit`**: the hub hands the walk the admission of the call, and a walk asks it of every resource it would count toward `MaxNodes` and its other bounds, so that the nodes of the answer and the truncation that
  cuts it say nothing of a resource the caller may not be shown.
- **The review of a deletion lists what a resource owns from the host's own graph.** The members whose owner references name the resource are read from the connection, in at most 16 items, and no plugin is asked to resolve
  relationships. Whatever stops the listing (a type the plugin refused, a bound, a refused or unsupported read of the declarations) is said with the mark of a list that could not be shown, and a short list is never shown as if it were
  whole. The resource is read again after the listing: one that was replaced while the graph was read fails the review with `RESET_REQUIRED`, as it does when the first read finds it so, and one whose record the plugin refuses to give is
  said to be missing from the review and no longer reads as a resource with nothing to show.

### For a window

- `graphquery.Origin` gains `live`, and `graphquery.Coverage` gains the optional `unread` (`graphquery.Unread`, `graphquery.UnreadReason`). Run `task bindings`.

## Watches replace the history signal (G6)

One registry in `backend/pkg/graphquery` decides that something a window follows moved, for a window, the host's checks and an agent alike. The window is told by one data-less event and reads
the delta with a call. No alias is left: every caller moved.

### Removed

- The event `resource/graph-history/changed`, its payload `GraphHistoryChangedPayload` and `EventGraphHistoryChanged`, and the runtime's `GRAPH_HISTORY_CHANGED` (generated `ResourceGraphHistoryChanged`).
  They are `resource/graph-watch/changed`, `graphquery.Nudge` (`EventGraphWatchChanged`) and `GRAPH_WATCH_CHANGED`. The nudge carries a token, the flags `data`, `recording` and `record`,
  and `ended` when the watch no longer exists (`room`, `retired`). It names no plugin and no connection, and never an instant, a count, a resource or a population. A native window is told through
  its own; the page of a browser is told by one bare event for every interval, and reads every watch it holds.
- `GraphQueryService.Subscribe`, `Unsubscribe` and `GraphHistorySubscribeRequest`. They are `Watch`, `Unwatch` and `GraphWatchRequest{changes?, state?, load, replaces, cursor}`, and `WatchNext(token,
  cursor)` reads what changed. A page that follows a connection takes `state: {pluginID, connection}`, with `changes: {connections: [{pluginID, connection}]}` when it reads the data; the Settings pages take
  `state: {pluginID: "", connection: ""}` alone, which follows every connection's recording and record and never carries data. A watch of state alone takes no slot.
- The aggregate `lost` list of the old payload, with its word `*` for more than a payload names. Each watch that the host lets go of for room is told by an `ended` nudge of its own, and an owner holds at
  most 64.
- The host's pump of signals and its interest registry (`graph_history_signals.go`, `graph_history_changes.go`). What a window may follow is the registry's: the reach of the caller at every read, one entry
  for every window that follows the same thing. The digest comparison that finds the `recording` and `record` flags is `graph_watch_state.go`, and tells the registry through `Upkeep.StateChanged`.

### For a window

- The follower kept its exported names until G8 PR 5b removed it (`graphHistoryFollower`, `createGraphHistoryFollower`, `GraphHistoryFollower`, `GraphHistorySignal`) and the three flags, so `ctx.history.onChange` and `onLive` do not
  move. `GraphHistoryFollowerStats.interests` is `watches`, and `GraphHistoryFollowerDeps` takes `watch`, `unwatch`, `next` and `listen` in place of `subscribe` and `unsubscribe`.
- A page that is shown again, or whose events connection came back, reads its watches with `WatchNext` from the cursor the follower holds and is told only if the delta says something changed or says a reset.
  It used to be told everything, once. A watch that the host does not know is taken again, and its pages are told everything when it is granted. The window no longer takes its watches again when the events
  connection comes back.
- What a window is told is no more than before. The regression table in `graph_watch_delivery_test.go` is what the old signal told each kind of interest for each cause, read from the code before it was removed.
  A window that follows every connection's state is told of every connection's recording and record, as an interest with no target was; the page of a browser is told less (one event with nothing in it).

### For the host's proof overlay

- `graphHistorySignals`, `GraphHistoryChangedPayload` and `EventGraphHistoryChanged` are gone. The registry is `graphquery.Hub.Watch`, and the host's feed of the state is `graphWatchState`.

## G5 PR 3b: the old live graph is deleted

### Removed

- **`GraphService`** and its seven Wails methods (`GetRelated`, `GetRelationshipChain`, `GetDependencyTree`, `GetSubgraph`, `OpenGraphObservation`, `SyncGraphObservation`, `CloseGraphObservation`), the mounted observations
  (`graph_observation.go`), the demand graph (`graph_demand.go`, and its resolve-only branch), the package `backend/pkg/plugin/resource/graph` (the in-memory relationship graph with its selector cache, chain, tree and subgraph) and
  the store it kept its members in (`backend/pkg/plugin/resource/registry`), with their tests. Their seven rows in `internal/auditgate/policy.json` are gone. What a caller read of them it reads from the hub:
  `GraphQueryClient.Neighbourhood` answers a connection with no recorded history from the live walk (`resource.GraphLive`).
- **Runtime:** `GraphClient` (`@omniviewdev/runtime/api`), `useRelatedResources`, `useDependencyTree`, `useResourceGraph`, `useGraphObservation`, `relationshipLabel`, `toRelatedResources`, `sameGraphNode` and the
  types of `resource/v2/graph.ts` (`GraphNode`, `GraphEdge`, `DependencyTree`, `Subgraph` and the `HostGraphObservation*` and `RelatedRequest`/`RelatedResult` models). The vite plugin's shims no longer list them.
- `graphextract.Selector.Pairs` and `Selector.Bytes`, which only the deleted cache used.
- **The unused relationship resolver**: its controller, service and resource client methods, Wails binding, audit policy entry,
  runtime types, target builder and tests. The SDK kept the corresponding provider method until v0.56.0, which removed
  it along with its request and result types and ancillary operation.

### Kept, and moved

- The limits of the live graph (HGO-29: 64 populations, 128 MiB of metadata and retained members for one walk, 256 MiB retained, 128 MiB of scratch and 32 MiB of results for all walks, 10,000 resources reached, 8 MiB of
  result) are in `graph_live_population.go` beside the population reader the live walk uses (`graphPopulation`), moved from `graph_demand.go` unchanged. The demand-ownership tests are `TestDemandOwnership*` and `TestGraphLive*`.
- **The agent's `related` tool** keeps its JSON. `mcprelay.ResourceGraphReader` has mcprelay's own types (`RelatedRequest`, `RelatedResult`, `RelatedEdge`, `RelatedNode`) and `mcprelay.NewLiveRelated` reads it from the live
  walk. It does not read the hub: the hub answers an agent nothing until the access policy has a rule for one (G7), and G7 deletes the tool, this reader and the authority's `graphRootAdmitted` rule together. What the walk is held
  to for an agent:
  - **Reach.** After the resource the call names, the call may cite and list only what the get tool of the type would read: the types its lane advertises, in the scopes of their capabilities (`relatedReach`). The authority checks it
    for every citation and every population the walk reads, and the walk is given it as `LiveRequest.Reads`, so that a type the agent may not read is never listed from the plugin for the call and never cited. The person's choice is
    per tool and connection, so the type and the scope are what is left to decide. A resource whose type the call may get but not list is answered UNSUPPORTED, since its edges are read from the members of its type. A type that the
    agent may list in some scopes only (a capability of `oneOf` namespaces) is listed in those: the walk is given the scopes as `LiveRequest.ReadScopes` and lists the members that can hold an edge to the resource in each, in at most
    its 64 populations (more is `RESOURCE_LIMIT`), so that its members of any other scope are not listed and are neither counted, cut nor told.
  - **Denied things change nothing visible.** The walk is given a bound `LiveRequest.Admit`, as the hub's walk is: a resource the call may not cite, or that cannot be shown to an agent as it is, is left out before it counts toward
    any bound, and never fails the call or moves `truncated`. The walk reads only the relationships it was asked for, and makes no edge to a type or scope the caller may not read before the 256-edge limit of a member counts it
    (`graphextract.Member.Keep`), so that neither an unrelated extractor nor hidden names flip truncation.
  - **`truncated`** says that a bound cut what the call asked for, or that a declaration only the plugin resolves may be missing; the depth of the call is its own scope and is not a cut. A relationship that only the plugin resolves,
    with no inverse that the host reads, answers UNSUPPORTED, as before. A population that the plugin refused to list fails the call, UNAVAILABLE, as the old graph failed it: the walk tries only what the agent may read, in the
    scopes it may read it, so that what it reports reveals nothing.
  - **Output.** Every string is made safe before it is clipped (`agentout.Redact`, then `agentout.Plain`). A resource whose identifier is not safe to show, or whose incarnation is longer than 1 KiB (the schema's `maxLength`), is
    left out and never altered. An answer is counted before it is encoded, and refused over 8 MiB (`RESOURCE_LIMIT`), as the old graph's result budget refused it.
  - **One edge bound: 1,000.** The tool answers at most 1,000 edges (`graphquery.DefaultRelated`, the old bound), within the 250 nodes (the resource and 249 neighbours) that the live walk reads: a resource with more neighbours than
    that is answered with the edges of the first 249 and `truncated: true`, and so is an answer of more than 1,000 edges. Two relationships to each of 125 peers are 250 edges, and are whole.
  - A symmetric edge is an edge of each of its ends, for every direction, whichever end held it.
  - **Work.** A session of an agent runs at most two reads at once (`access.CallLimit(KindAgent)`); every read takes a slot of the pool the graph services share (`resource.GraphReadPool`, so that the guests' half of it bounds all
    agents together) and runs under the 5 s read deadline of the graph services.

## G5 PR 4: the Relationships section

Every detail page has a Relationships section in its Overview, from the hub: `ui-next/plugins/host/relationships/`, named `host/relationships` (`data-detail-section`). A person sees one new section; no existing page, read or word changes.

- **What it reads.** One `GraphQueryClient.Neighbourhood` of the object the page displays (the page's `resourceReference`), one step up and one step down, now. It reads the connection the page is read in, whether or not the person records it: the hub answers a recorded connection from its history and one with no recorded history from a live walk, in one model, and every edge says which (`Edge.Origin`). It also reads the plugin's catalog (`ResourceClient.Catalog`) to say kinds by the names their plugin gives them: once for as long as the section is drawn, and again for a Refresh and when what the host records of the connection changed. A catalog that cannot be read leaves the type tokens, and the next read asks again.
- **When.** When the section is drawn, when the page's Refresh is asked, when the object's identity changes (another reference, or another incarnation of it, is another section), and when the window's follower says that the history of the connection changed (`data`) or that what the host records of it did (`recording`). No timer and no polling: the section holds no read while its page is hidden and reads once when it is shown again. One read is in flight at a time; signals that come while it runs are one more read after it. A window that is hidden reads nothing (`document.hidden`): whatever was due is one read when it is shown.
- **Where.** `DetailPage` has a host-only prop `relationships`, a node drawn in the Overview after the plugin's sections and before what contributors add (`afterMainSections`); `PluginHost` gives it for every detail page whose plugin reports `resourceReference`, so that a plugin with no extension generation has the section too (decision N). The section is read after the first paint (its code is a separate chunk) and sits in a `PlacementBoundary`. `HistorySource` gains `catalog` and `HistoryHosts` gains `relationships`, the window's reads, follower, authority and catalog: the section makes its port of them when its code has come, one port for each window.
- **What it draws.** A group for each relationship and each way it reads from the object (`Uses`, `Used by`), in the order of the vocabulary, with how many each holds and the first five rows (the rest behind "Show all N"); each row is a resource with its kind, where it is and how it is related, and an age for a relationship the history recorded. How it is related is said in the words of the resource that holds the relationship, from that resource to the other end (`owned by`, from what is owned to its owner), so a row says them only when the object of the page is the holder, as the name of its group says the relationship from the object: `Owns` is never over `owned by`, nor `Used by` over `mounts`. A relation of a plugin's own is said by its name from its origin and by its name and `(incoming)` from the end it points at: the history keeps the words of the end that holds a relationship, and none of the plugin's for the other end (`RelationshipDescriptor.InverseLabel` is not recorded). A node that stands for a resource the caller may not read (a stub) is no row: rows for stubs are G5b's. A row opens the page that shows its resource, as a link of the page does (a click or Enter, with the modifier keys a link has), when the plugin of the page has one: the plugin's own mapping of an address to its page (`palette.resourceTarget`), found as the palette finds the page of a resource it lists. A resource that is gone (removed, or its name holds another object now), one that no page of the plugin shows, and one of another plugin are plain text: no control, and no mark for it. A resource that is owned by another of its group is drawn under its owner, from the sense of the `owns` edge. The hub finds the object by its address, so an answer about another incarnation of it than the page's (it was deleted and made again) is not drawn; an object that was removed, or whose name another object holds, is marked so. The marks say: `Live` (every relationship was read from the connection now, said once in the heading; on rows only when the answer is live in part); the bound that cut the read, and, when it or an unread kind, a skipped connection or a partly observed answer leaves what is listed short, every count as "at least" and no total in the heading; the kinds that were not read, each with `Refused` (the plugin refused to list it; asking again does not help) or `Not read yet`, and the ones whose populations were not observed; connections the read skipped; a resource that only a relationship names or that does not exist; and the kit's not-live mark when the follower says the page is not told of changes. A section with nothing to say is not drawn: an answer that is complete and has no relationship says nothing, while an answer that could not read everything says what it did not read, so "nothing is related" is never told of a read that could not see.
- **A failure** is the host's own sentence in the kit's `ErrorBody`, with a Retry unless asking again cannot change the answer (`INVALID_REQUEST`, `FORBIDDEN`, `UNAUTHORIZED`, `UNSUPPORTED`): no Retry is offered for those, no signal reads them again, and the signals that waited for the read that was refused are dropped. A Retry whose call ended with no answer is not left busy.
- **Runtime types (additive).** `GraphHistoryEdge` gains the optional `sense`, `origin` and `via`; `GraphHistoryCoverage` gains the optional `unread` (`GraphHistoryUnread`); `GraphHistoryOrigin` gains `live`. The hub always sent them; the hand-written types did not name them. `graph-query-client.test.ts` reads the hub's golden answers against them.
- **Not here.** Links across plugins, "Why linked" and stubs (G5b); opening the resource of another plugin from a row, which waits for G9's `openResource`; the plugin's own Used by, Ingresses and Selected Pods cards stay (question O).

## G5b PRs 7 and 8: a path, an explanation, a diff and a statement follow links, and a find reads an identifier (additive)

- `PathRequest.links`, `ExplainRequest.links` and `DiffRequest.links` default to `strong`; `off` follows declared edges only and `all` includes weak links. `StatementRequest.links` defaults to `off`. Other modes are `INVALID_REQUEST`.
- Only the host and authenticated windows created by it can follow links. Browser and audit callers get the plain read. Path and explain can name two connections only when following links. Hidden and missing destinations look the same.
  The view arm keeps path, explain, diff and identifier find local. `Linked` takes no mode.
- Omit the statement target and opt in with `links: "strong"` or `"all"` to cross connections. A named statement stays on its connection. Only populations admitted whole enter the linked plan; `skipped` reports stalled connections.
- `Explanation.keys` gives `matched`, `noKey`, `noMatch`, `noRule` or `cold` for linked reads. Incomplete coverage does not prove two resources unrelated. `origin: "keys"` edges carry `via`; a non-sensitive key value may be up to 2048 bytes.
  `coverage.left` reports live-only types. A diff over partly admitted populations is partial and does not promise a complete watermark.
- `FindRequest.identifier` searches non-sensitive kinds only. It can include type, scope and prefix, but not name, labels, key, count or cursor. The single page orders recorded matches before live matches.
  Current live holders are eligible even with a type or `includeRemoved`. A past instant never returns a live holder.
- Runtime request and answer fields are optional. No bound method or event is added. Implementations of the host's `links.Reader` must supply bounded, cancellable `Holders` pages for one connection.
- **For a test.** The goldens `pathLinks.json`, `explainLinks.json`, `explainKeys.json` and `findIdentifier.json` are what a window gets; `graph-query-client.test.ts` reads them as the hand-written types, and `src/graph/model.test.ts` holds `Explanation` and `KeyReason` to the generated classes.

## G5b PR 7: the hub follows links (additive)

Nothing is removed. A neighbourhood follows the links that keys make when the host has a rule that joins keys (a plugin declares one), and no plugin declares one yet, so every answer on main is as it was.

- **Request and answer.** `NeighbourhoodRequest.links` (`LinkMode`: `strong` when left out, `off`, `all`); `Node.stub`, `Edge.conflict`, `Via.with`, `Neighbourhood.linkCuts`, and the coverage members `indexing`, `indexingTotal`, `keysLeft`, `dangling` and `left`, each absent when it has nothing to say. The
  runtime's hand-written types gain the same optional members (a changeset).
- **Host.** `graphquery.Config.Links` (`LinkSource`, given by `graph_query_linksource.go`), `graphquery.WithPerson()` and `graphquery.WithStubs()` (set by `GraphQueryService.Neighbourhood` for the person's own window and for no other caller),
  `LiveNeighbourhood.Keys`, and `access.Policy.ServedBy` (used by the hub for stubs and for nothing else). `links.Reader` is imported by the hub's `links*.go` files, which the import test lists.
- **Test support.** `graphhistorytest.LinkCoverages` names `TestTheHubMakesTheLinksOfTheCasesOfTheSDK` for the hub half of the cases it runs; its constants `pendingHub` and `pendingChecks` are gone, and the two pair cases that name values say what they wait for.

## Projected facts, counts and linked reads (G4)

A history provider must now implement `Reader.Count`, `Reader.Tally` and `Reader.Linked`. A build linked to a
provider without them will not compile. The default build requires no provider. There is no change to recorded
data or to the window API.

- Validate `Attributes` on `HistoryQuery`, `NeighbourhoodQuery`, `FindQuery` and `LinkedQuery`. Return only
  requested facts on `Node` and `Match` and narrow each `Version` when names are supplied. With no names,
  keep the full version and omit the new node and match members. `Match` now contains JSON bytes and cannot
  be compared with `==`.
- `HistoryQuery.CountOnly` returns `HistoryResult.Count` instead of a page, even for a zero count.
  `Count` reads the distinct populations of `Allow` in request order. Omit exact zero rows, but include
  never-recorded populations in coverage. Return a lower bound even for a population the scan could not start.
- `Tally` returns counts, not a neighbourhood page. `Linked` answers up to 50 roots in one call; the root's
  position identifies the answer. A root without an admitted state at the instant gives `ErrNotFound` in a
  tally and `Found: false` in a batch. Both count unresolved neighbours. Only found roots and counted
  neighbours affect coverage. Group by the recorded fact bytes, distinguishing `null` from absence.
- Enforce `Allow` before counting, walking or applying any limit. `MaxCountScan` is shared across the
  populations or roots in one read, before filtering. Report both result and work bounds with `AtLeast`
  and `CauseScan`; `CauseNodes` on `Linked` reports only the list limit. Keep coverage and `Settled` for
  all three reads. Run `graphhistorytest.Run` against the provider for the new conformance sentences.

## G7 PR 3: agents read the graph under their session's reach

The access policy now admits an agent. It reads the connections that the relay's settings allow its session, and every other rule of `access.Policy` holds for it as for any caller. No agent tool reads the hub yet, and a window reads nothing differently, so nothing a person or an agent does changes today. This replaces the G2 line above that says an agent reads nothing because `main.go` gives the policy no `access.WithAgents`.

- **The port takes the session.** `access.AgentPolicy.Reads(session, plugin, connection string) bool` replaces `Reads(plugin, connection string) bool`. Each call of an agent is a principal of its own, so the unit of an agent is its session. `access` passes `Principal.Session()`; an agent that has no session reads nothing (`ErrDenied`, as a kind with no rule), and `Policy.Admits` refuses it.
- **The relay is the port.** `*mcprelay.Authority` implements it. A session may read a connection when the relay is on, the session is one the authority knows of the current epoch and has not ended, the plugin's switch is on and the connection's access is allowed (`Config.PluginOn`, `Config.ConnectionAccess`, which honours `BlockConnectionsByDefault`). The answer is read from the settings as they stand at each call, so a change takes effect at the next read. The authority keeps its sessions by id for the lookup, and its lock is a leaf: the access policy calls it holding no lock of its own, and nothing that holds it calls the policy. `main.go` builds the policy with `access.WithAgents(mcpAuthority)`.
- **What the port does not decide.** Which connections of those a session may read are read, how much of each, and the host's own source are `access`'s. A port that says yes to the host's key gives an agent none of the host environment. A connection the session may not read is `notPermitted` when a call names it and absent when it does not, whether or not it exists. The hub still follows links, tells stubs and asks a connection to list again only for the host and for windows, so an agent gets the plain neighbourhood.
- **`invocation.Principal.Holder()`** is the session for an agent and the owner for every other kind (an agent with no session holds by its owner). `access.Calls` counts the running calls by holder and kind, so the calls of one session share the session's `CallLimit(KindAgent)` (2) places, and every other kind is counted as before. `access.SessionWaits` (2) is the most follows of one session that wait at once; the watches of a session stay bounded by the hub's `MaxWatchesGuest`.
- **Removed.** `mcprelay.relatedSessions` and `sessionReads`, with their 250 ms wait: the pool counts a session's reads. A third parallel `related` read of one session is refused immediately with `RESOURCE_LIMIT` ("Too many graph history requests are running.").
- **History status.** `Info` with no named connection reports `off` or `notInBuild` even before the first connection is readable. Other history details still require a readable population or an authenticated window of the host. A request naming a forbidden connection is refused before any switch is consulted.
- **Test support.** `accesstest.NewAgents(session, keys...)` and `Agents.Also(session, keys...)` say which session reads which connections; a session the fake was not made with reads nothing, as an unknown session does for the relay.

## G7 PR 4: the session holds cursors and watches; a stale incarnation is not found

A cursor and a watch of an agent belong to its session, so a call can use what the call before it was given. A reference that names an incarnation of a resource that the history recorded
another of is not found. No agent tool reads the hub yet. On the Graph page a person can still inspect the earlier object, and a comparison says that the name holds another object now. On an object's page the
Relationships section disappears when the object is replaced and returns when the page names the new object.

- **A cursor is the session's.** The hub seals a cursor for the holder of the caller (`invocation.Principal.Holder()`: the session for an agent, the owner for every other kind), the read and the request. A cursor that an agent was given in one call opens in the next
  call of its session. It opens for no other session, no window, no plugin and no host: each gets the one answer to a forged cursor (`INVALID_REQUEST`, "The cursor is not one this call gave."), and the history is asked nothing. A change to the relay's graph grants
  invalidates agent cursors, including positions used to resume a watch. Restoring a grant does not revive an old cursor. A watch that keeps part of its reach can still tell its holder to read again under the new reach.
- **A watch is the session's.** The registry owns a watch by the holder. Any call of the session reads it with `Next` and lets it go with `Unwatch`; no other caller does, and one that tries is told what it is told of a token that names no watch. The watches, the reservations,
  the state admissions and the waits of a session are counted together, whichever call asks (`MaxWatchesGuest` watches, `MaxStateAdmissionsOwner` admissions and `access.SessionWaits` waits for one session). `Upkeep.RetireOwner(session)` lets go of every watch of the session and refuses
  another. The relay must still hold the session when a watch is taken and when it answers, even for a watch of global state. A session that ends is not notified.
- **`mcprelay.SessionEnder`.** A host family may implement `SessionEnded(session string)`. The relay calls it once for each session when it ends: the transport closes, the listener closes it, the credential is retired, or the switch, the token or the port of the relay changes.
  `Authority.OnSessionEnd` is what the relay installs. The call comes from a goroutine of its own, after the session's context ended and with no lock of the relay held. The hub's registry already hears of the same end through `access.AgentChanges`, so a family needs it only for
  what it keeps itself (a follow, a table of cursors).
- **A stale incarnation is not found.** The hub holds a read about one resource to the incarnation its reference names. When the history recorded another one at the address (at the instant the read is about), the read is `NOT_FOUND` ("No history was found for this request."),
  the words of a resource that was never recorded, and nothing of what stands there is named or admitted. A reference that names no incarnation, and a resource of which the history records none, are read by their address as before.
  - **Which reads.** `History` (the newest version before `to`), `Neighbourhood` (its first node, at its instant), `Changes` (through `to` inclusive, no later than the first page's `settled`) and the root of a `Watch`. A page after the first continues the answer its window
    began. `ActionRuns` names an exact incarnation by design and is unchanged. A connection that the history holds nothing of is walked live, and the walk holds the root to its incarnation itself (`RESET_REQUIRED`).
  - **A watch of one object.** When history is unavailable the watch can still be taken. Once history records another incarnation at that address, the watch ends with `replaced` rather than reporting changes to the new object. Read again by address to follow the replacement.
  - **What it costs.** `History` and `Neighbourhood` read the incarnation from their answers. For a named incarnation, `Changes` checks the newest version of the root with a page of one. A watch checks it at registration when available and for each new changes window.
  - **Not an oracle.** The check runs after the reach: a resource out of the caller's reach is answered as before whatever incarnation is named, and the history is asked for no data.
  - **A difference from a root that was never recorded.** A neighbourhood and the changes of such a root have an empty answer, not an error, and a watch of one is taken. A stale root is `NOT_FOUND` in all four: a reader that holds a reference that went stale is told so, and is not told
    that the resource has no relationships.
- **For a window.** The inspector asks about the selected object at the selected instant. It asks what is newest by address, as do the two sides of a comparison and the check for a removal. For a reference naming an incarnation, `NOT_FOUND` hides Relationships instead of offering a retry of the old object.
- **A comparison says when a name holds another object.** A resource that stands at both times, with a different incarnation in each of the two neighbourhood reads, is marked `Replaced` in the comparison and not compared: the canvas draws the mark of a change, its list says
  `Replaced`, the pane says its name holds another object now, and none of its versions is read, since they are not two versions of one resource. A read that names no incarnation for it never makes it replaced.
- **Tests.** `TestTheCursorOfAnAgentIsItsSessionsAndNotTheCallsItWasGivenIn`, `TestTheCursorOfAWatchOfAnAgentContinuesInAnotherCallOfItsSessionAndInNoOther`, `TestAWatchOfAnAgentIsHeldByItsSessionAndReadByEveryCallOfIt`, `TestTheWaitOfAFollowEndsWithItsSession`,
  `TestRetiringASessionLetsGoOfEveryWatchOfItAndRefusesAnother`, `TestAReadThatNamesAnIncarnationThatIsNotTheRecordedOneIsRefusedAsAResourceNeverRecordedIs`,
  `TestTheIncarnationAReferenceNamesChangesNoAnswerAboutAResourceOutOfReach`, `TestTheAuthorityTellsThatASessionEndedOnceWhateverEndsIt` and `TestAWatchOfOneCallOfARelaySessionIsReadByTheNextCallAndEndsWithTheSession`.
  `TestPagingAskedForTheNextPageCostsOneReadWhateverThePosition` counts the one read of the check on the first page of the changes.

## G9 PR 3: the graph helpers are the runtime's

No name a caller used is removed from the runtime. The Graph page's scene, version-row and refresh code moved from `ui-next/graph/core/` into `packages/omniviewdev-runtime/src/graph/`, so that the page and a plugin draw the same graph with the same code and there is one copy
of it.

- **Added** to `@omniviewdev/runtime/ui/v2` (a MINOR addition, rule 4) and to `@omniviewdev/runtime/api`, by the same names: `sceneOf`, `ghostOf`, `withGhost`, `hueOf`, `visualOf`, `idOfEdge`, `sameNeighbourhood`, `membersOf`, `axisChangesOf`, `joinTail`,
  `joinVersions`, `settledMillis`, `versionRowsOf`, `versionDetailOf`, `versionsCompare`, `defaultVersionRow`, `instantOfVersionRow`, `gapSpansOf`, `notedGroups`, `recordedOfVersion` and `versionAt`, with the types they mention (`Scene*`, `Version*`,
  `Recorded*`, `Read*`, `ChangesTail`, `NamedResource`).
- **Moved**, with a name made specific where the old one was too general for one flat entry:

  | Before (`ui-next/graph/core/`)                                                                                    | Now (the runtime)                                                                                                                    |
  | ----------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
  | `scene.ts`: `sceneOf`, `ghostOf`, `withGhost`, `hueOf`, `visualOf`, `idOfEdge`; `Ghost`, `KindFacet`, `RelationshipFacet` | the same names; `SceneGhost`, `SceneKindFacet`, `SceneRelationshipFacet`                                                            |
  | `refresh.ts`: `sameNeighbourhood`, `membersOf`, `joinTail`, `joinVersions`; `entriesOf`; `Tail`                  | the same names; `axisChangesOf`; `ChangesTail`                                                                                      |
  | `history.ts`: `rowsOf`, `detailOf`, `defaultSelection`, `spansOf`, `instantOfEntry`, `versionsCompare`, `notedGroups` | `versionRowsOf`, `versionDetailOf`, `defaultVersionRow`, `gapSpansOf`, `instantOfVersionRow`; `versionsCompare` and `notedGroups` keep their names |
  | `history.ts`: `Cause`, `Entry`, `HistoryRows`, `Compare`                                                          | `VersionCause`, `VersionRowEntry`, `VersionRows`, `VersionCompare`                                                                   |
  | `inspector.ts`: `versionAt`, `recordedOfVersion`; `Recorded`, `Fact`, `When`                                       | `versionAt`, `recordedOfVersion`; `RecordedVersion`, `RecordedFact`, `RecordedWhen`                                                 |

- **Words are an argument.** The runtime says none. `sceneOf` takes `words` (`SceneWords`) in its options, `withGhost` takes them as its third argument, and `versionRowsOf`, `versionDetailOf` and `versionsCompare` take `VersionWords`. The host's are
  `SCENE_WORDS` and `VERSION_WORDS` in `ui-next/graph/words.ts`; a plugin gives its own.
- **Types.** The helpers read the hub's answers as plain data (`Read*`, `packages/omniviewdev-runtime/src/graph/read.ts`). The classes of the generated `graphquery` model satisfy them, which `read.test.ts` checks at compile time, and so do the hand-written
  types a window holds of the same answers. `Scene`, `SceneNode` and `SceneGhost` carry the type of resource the read held, so the host's page uses `Scene<GraphHistoryResource>` until its code reads the generated model.
- **What is new.** `settledMillis`, the instant an answer is complete up to in milliseconds, which only the Kubernetes plugin's copy of `refresh.ts` had. A node that is a stub has no reference and stands for no resource: a scene leaves it out, with the
  relationships that reach it, and `membersOf` leaves it out of the members (the page read `reference.address` of every node). `membersOf` writes its members with the key the hub gives each resource (`addressKey`, one key function: G9 PR 1): only its
  equality is used.
- **The kit's functions are an argument.** The helpers return the kit's data types and call its `parseInstant`, `justBefore` and `diffRecords`. The two entries name the types and import nothing of the kit at run time: the kit carries a stylesheet, and `@omniviewdev/runtime/api` is loaded by
  the stable build (`scripts/ui-flavour.test.mjs` fails a build whose `api` chunk holds it) and by a plugin's test run. A helper that calls one takes `kit` (`GraphKit`): `settledMillis`, `joinTail`, `joinVersions`, `versionAt`, `defaultVersionRow` and `versionRowsOf` take `parseInstant`;
  `versionRowsOf`, `versionDetailOf` and `versionsCompare` take `diffRecords`; `instantOfVersionRow` takes `justBefore`. A caller passes the kit's own, `{ parseInstant, justBefore, diffRecords }` from `@omniviewdev/kit`; the host's are `GRAPH_KIT` in `ui-next/graph/kit.ts`.
  `scripts/check-ui-v2.ts` names the kit in the source and the declarations of `ui/v2` for these types and not in its scripts.
- **For the Kubernetes plugin** (G8's pull request, not this one): `ui/src/history/topology.ts`, `ui/src/history/versions.ts` and `ui/src/history/refresh.ts` each have a runtime counterpart (`sceneOf` and the scene it returns; `versionRowsOf`,
  `versionDetailOf` and `versionsCompare`; `sameNeighbourhood` and `settledMillis`) and can go. The plugin's words are the `words` argument of each.

## G5b PR 8: windows and the watch input of the links (additive, one removal)

- **Removed: `Coverage.linksUnwatched`** (Go `Coverage.LinksUnwatched`, the runtime's `GraphHistoryCoverage.linksUnwatched`). Nothing replaces it: a watch that follows links is told when the host's live key index changes (see `DECISIONS.md`), and a stub is told of
  no change by anything. A window that read the member reads nothing in its place.
- **Added.** `ResetCause` `links` (`GraphWatchResetCause`) in the reset of a watch that follows links; `Upkeep.LinksChanged` (the registry's fifth input, called by the ingest for `links.Index.OnChange`); `ChangesRequest.Links`; `CatalogResult.KeyKinds`;
  `LinkSource.Kinds`. The hub's `links.Reader` consumers are unchanged. `graphhistorytest.LinkCoverages` no longer has `pendingPair`: the three pair cases name the hub test that runs them. The runtime's `GraphHistoryEdgeChange` declares `sense`, `origin` and `via`, all
  optional: the host has always sent the first two, and `via` is set on a change of the origin `keys`.
- **For a window.** A delta whose `reset.cause` is `links` holds no change: read again the neighbourhood the watch follows. Every new member is absent when not asked.
- **For a page of a window (the binding).** A watch is told of a change of keys on the connections it names and no others. The Graph page, the Relationships section and the Settings history views bind the graph arm's reads (`useGraphBinding`), and the arm names, with the connection a binding follows, the connections that the links of the answer it last read reach
  (`linkedConnections`, `backend/pkg/plugin/resource/view_graph_verbs.go`; at most `MaxWatchTargets`, 32, for one watch): no page names them. A page says that it is not live when the answer of its binding is not kept current (`freshness` is not `live`; `NotLiveMark`). The window's follower keeps `GraphHistoryFollowOptions.links` and
  `GraphHistoryFollower.onLive` (`complete`) for the handles of `ctx.history`, and `ctx.history.onChange` and `onLive` for a plugin are as they were. A link that opens to a connection that no link of the answer reaches is found by the next read. What the resets cost a page is in `budgets.md`.

## One address key in the window (G9 PR 1)

The UI keyed an address in three ways, and none of them wrote Go's bytes for every address. It has one key now: `addressKey(address)`, the bytes `resourcev2.AddressKey` writes (the SDK's `pkg/resource/v2/address_key.go`). Nothing is kept under the
old names: no alias, no second path. Every caller moved.

### Removed, and what a caller does now

| Before                                                                                                       | Now                                                                                                                      |
| ------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------ |
| `resourceKeyOf(address)` (`@omniviewdev/runtime/ui/v2`, and the copy a contribution is given)                | `addressKey(address)`, from `@omniviewdev/runtime/ui/v2`. A contribution is passed `addressKey` in its place            |
| `addressKeyOf(address)` (the Graph page, `ui-next/graph/route.ts`)                                           | `addressKey(address)`, or `subjectKey(request)` for the key of the resource a Graph request names                        |
| `addressOfKey(text)` (the Graph page, `ui-next/graph/route.ts`)                                              | `addressOfKey(text)`, from `@omniviewdev/runtime/api`                                                                    |
| `resourceDeleteAddressKey(address)` (runtime, `resource/v2/delete.ts`)                                       | `addressKey(address)`. A delete of an address that has no key is refused, as Go refuses it                               |
| the id that `sceneOf` gives a node, and the members `membersOf` writes (the runtime's graph helpers, G9 PR 3) | `resource.addressKey`, the key the hub gives each resource                                                               |
| the key of a record or of a hub resource, computed from its address                                          | `record.addressKey`, `resource.addressKey`: the host's key for the same address, the same bytes. Compute nothing         |

`addressKey` returns `undefined` for an address Go refuses: an empty provider, authority, type or id; an empty dimension, or a dimension named twice; text that has no UTF-8 form (a lone surrogate). It orders the scope by the bytes of
the dimensions' UTF-8, as Go orders strings, and writes U+2028 and U+2029 as `\u2028` and `\u2029`, as Go does. `addressOfKey` reads back only the exact bytes `addressKey` writes, so a key whose scope is out of order, or that has an empty authority, is
no longer read.

### What changes for a caller

- **`resourceKeyOf` text differs.** It had no version tag (`[provider, authority, type, [[dimension, value], …], id]`). A plugin that kept such a key (in its saved data, say) holds text that `addressKey` does not write. Read the key from `record.addressKey`, or write it again.
  `addressKey` is a MINOR addition to `ui/v2`, and the removal of `resourceKeyOf` is a break of that entry: a plugin that imports it fails to build.
- **Saved Graph routes and links.** `addressKeyOf` wrote the same bytes as `addressKey` for every address but those that hold U+2028 or U+2029 (it left them as they are) or that Go refuses (it wrote a key for them). A tab or a link made before this change
  that holds such a key is a `resource` parameter the page cannot read: the page ignores it and says so, as it does for a stale link. Nothing is migrated.
- **Saved Graph tabs.** A tab remembers what is selected on its graph by an id made of resource keys: a node's id was a `resourceKeyOf` key (no version tag) and is the hub's `addressKey` now, and a relationship's id holds the ids of its two ends. A tab saved
  before this change restores with nothing selected. Nothing is migrated.
- **Statement rows.** The history records no authority, so a link from a row of an answer to a resource named it with an empty one, which Go refuses. It carries the word `recorded` (`RECORDED_AUTHORITY`) in its place. The reads of the page ask the plugin for the
  authority that is current for a kind (`withCurrentAuthority`), so no read sends it.

### The golden file

`packages/omniviewdev-runtime/src/resource/v2/testdata/address_key.json` is a copy of the SDK's `pkg/resource/v2/testdata/address_key.json`: every valid address with its exact bytes, and every address Go refuses. The runtime's tests read the copy.
`TestAddressKeyGoldenCopyIsTheFileOfThePinnedSDK` (`backend/internal/goldens`) fails when the copy is not byte for byte the file of the SDK version in `go.mod`, so a pin that changes the file fails until the copy is copied over.

## G7 PR 2: host actions and tools are named by `ident`

A tool of a host family has one id form, `omniview/<area>.<verb>.v<major>` (`ident.HostActionID`, plugin SDK v0.47.0), and one name in MCP, `omniview_<area>_<verb>`. The major is left out of the name, since one major is listed at a time. A plugin's tool keeps its name `<plugin id>_<tool id>`. The host's delete took the host id form in action phase P9, PR 4: it is `omniview/resource.delete.v1` (see `docs/actions/MIGRATING.md`).

| Before                                                      | Now                                                                 |
| ----------------------------------------------------------- | ------------------------------------------------------------------- |
| development tool ids `dev_plugins`, `dev_load`, `dev_unload`, `dev_reload`, `dev_rebuild`, `dev_logs`, `dev_problems` | `omniview/dev.plugins.v1`, `omniview/dev.load.v1`, `omniview/dev.unload.v1`, `omniview/dev.reload.v1`, `omniview/dev.rebuild.v1`, `omniview/dev.logs.v1`, `omniview/dev.problems.v1` |
| their names in MCP                                          | the same: `omniview_dev_plugins`, `omniview_dev_load`, and so on    |
| `devtools.FamilyID = "omniview"`, `access.HostPlugin = "omniview"` | both are `ident.HostPlugin`                                  |
| `actions.MCPEligible` dropped every id with the old host prefix | `MCPEligible` looks at no id: `d != nil && !d.Streaming && d.AgentEligible()` |

- **The dev tools.** Their names in MCP, saved overrides and presets, and the family's switch (`omniview`) are unchanged. The consent request carries the host id as `Target.Action` and the window still shows the name in MCP. New activity rows for tool calls use the full MCP name, for example `omniview_dev_unload` for the host or `acme_omniview_dev_unload` for a plugin. Earlier rows keep their original titles.
- **Reserved plugin ids.** Installation and loading refuse `omniview` (`ident.HostPlugin`) and every id starting with `omniview_`. Joining either to a tool id would put the name in the host's namespace. `omniview-dev` is not reserved. Remove an older installation and choose a different id before reinstalling. A plugin cannot take a host tool's name however it writes it, even when no development plugin is linked. This also applies to generated tools such as `list_connections` and the resource groups. A conflicting declaration is `conflict`, never runs and never inherits the host's settings.
- **Tool ids.** The tools controller checks the whole plugin catalog at load (`admitTools` / `sdktools.ValidateCatalog`). One invalid tool id, such as `Find`, `find-it` or `host/delete`, fails admission for all the plugin's tools. None reaches the relay. Only a host-written id can produce an `invalid-name` row in settings. A host descriptor must fit the document limit with its original id. When two host ids write the same MCP name (two majors or an underscore in two places), both are `conflict` and neither runs.
- **Resource actions.** The registry rejects a provider that advertises any id accepted by `ident.ParseHostActionID`, including the host's delete, `omniview/resource.delete.v1`. These ids cannot select a provider action, individually or in bulk. Since P9 PR 4 the old host prefix has no meaning to the registry.
- **For the host.** `backend/pkg/access` imports `plugin-sdk/pkg/ident` (its import test lists it). The `actions.HostFamily` doc says how a family's tools are named.
## G7 PR 5: agents read the graph through nine tools; the relay's `related` is gone

Agents read the recorded graph with the tools of one host family, `backend/pkg/graphtools`, and the hub is the only reader behind them. The relay's `related` operation is deleted. It is not routed through the hub.

### Removed

| Piece | What a caller does now |
| --- | --- |
| the `related` operation of the grouped read tool | call `omniview_graph_neighbourhood`; its `up`, `down` and `relationships` replace `direction` and `relationship_type` |
| `mcprelay.Options.Graph`, `ResourceReaders.Graph`, `ResourceBinding.Graph`, `NewLiveRelated`, `ResourceRelatedResult` and the `related` row of the resource groups | nothing: the relay reads no graph |
| `graphquery.DefaultRelated` | nothing; `MaxRelated` stays, it bounds a live walk |

`LiveRequest.Reads` and `ReadScopes` have been removed with `related`. Keep setting `LiveRequest.Operation`: the live walk admits declarations and populations under that operation. `Admit` still checks resources before showing them.

### Added

The tools are `omniview_graph_neighbourhood`, `_path`, `_explain`, `_diff`, `_history`, `_find`, `_catalog`, `_coverage` and `_action_runs`. Each is an idempotent read through the hub for the agent's session. **Graph reads** is off by default, including when the saved relay settings predate the switch. No built-in preset enables it, including read-only. With the switch enabled, the session can read only permitted connections with a preset other than `none` and an enabled resource read group.

- **No output schema.** The schema check of the relay stops at a fixed amount of work, and a graph answer of a few hundred values is past it. A tool that declared a schema would fail every real answer. The text of an answer and its structured content are the same JSON, and the text is the structured content in the envelope of agent data.
- **Times are RFC 3339** in the arguments and in the answers.
- **Sizes.** An answer fits one reply of 32 KiB. It is cut by whole entries, and an `omitted` member says what was left out. A page that is cut gives no cursor, because the cursor would skip what was left out. Start again without the cursor and with a smaller `limit`. A path or an explanation that does not fit is given without its chain, never in part.
- **Trimmed.** The neighbourhood follows no link that a key makes, and no node is a stub. The agent sees only runs with proven readable original targets, without session labels. A resource whose identity looks like a credential is left out with its relationships. Filtered answers say that entries were withheld, without counting them. A chain that cannot be shown intact is marked truncated and is not reported as a match.
- **Untrusted text.** `agentout.Plain` removes control sequences and bidirectional formatting controls and escapes Omniview envelope tags. The host then redacts known credential patterns. These steps do not remove natural-language instructions: treat the entire answer as data.
- **Connections.** `find` and `coverage` name at least one connection. `catalog` may name none, and the hub expands it to the connections the session may read. The first connection named is the one the call is about, and a session that may not read it is refused as for one that does not exist. A later connection that it may not read is left out and named as such.
- **Admission.** Each host tool declares its own `MCPHostTool.NativeOperations` (one operation, until G7 PR 6). The authority admits only those operations against the session's connection settings. The hub checks the operation again at entry. The audit includes rejected tool attempts, session and tool identifiers and the plugin and connection of each admitted route, never arguments or answers.
- **Sessions.** The end of a session lets go of the watches the hub holds for it (`GraphReadPool.Retire`).
- **Consent.** Turning on Graph reads asks permission to read resources, relationships, changes and trimmed action runs of connections the agent may read. Changes that grant this access also name it in their confirmation.
- **Not offered yet.** The relay has no `linked` or `statement` tool (G7 PR 6 added `changes`). The hub’s changes window accepts opt-in runs, but an agent gets only runs with proven readable targets, trimmed as in `action_runs`. The relay’s `diff` listed no runs until G7 PR 7. Links and stubs come with the work on key joins for agents.

## G7 PR 6: agents follow changes with `omniview_graph_changes`, and read the runs of connections

The graph family gains its tenth tool, and `omniview_graph_action_runs` gains a second form. Nothing an agent could do is taken away. Three Go pieces change, and each caller moved with them.

### Changed

| Piece | What a caller does now |
| --- | --- |
| `actions.MCPHostTool.NativeOperation` | `NativeOperations`, a list. The first operation is the one the call is recorded under. The authority admits each of them against the session's connection settings, and certifies a whole population for each of them (`CoversGraphPopulation`), and for no other. A tool that follows a watch declares `graphquery.OperationWatch` beside its own |
| `graphquery.Hub.Next` | unchanged. `Hub.NextIn` also takes a `graphquery.ReadPool` for reads and a projection that removes changes the caller cannot see. A follow holds no pool slot while it waits |
| `connections` in `omniview_graph_changes` | Both windows and follows read every permitted connection in the list, regardless of order. The answer says if some were left out, without distinguishing blocked, unknown and disconnected connections. Only a list with no readable connection is refused with `FORBIDDEN` |

### Added

- **`omniview_graph_changes`** reads a window of changes, and follows what changes after it.
  - **Window.** `target` (a resource, with `up`, `down` and `relationships`) or `connections`, or neither for every connection the session may read, with `from`, `to`, `limit` and `cursor`. The runs of actions that touched what it reads are in the window, trimmed: no session label and no identifier of the record the host keeps. The last page of a window that ends now has `follow`, the cursor of a watch that begins at the `settled` time of that page (`Hub.FollowAfter`): nothing between the window and the follow is missed or told twice. A window that has an end of its own has no `follow`.
  - **Follow.** Pass the latest `follow` with the same `target` or `connections`. Call again immediately only when `more` is true; otherwise pass `wait_seconds` (0 to 30, default 20). `reset` means the session must read the window again, then follow from the cursor of its last page. A follow around a resource tells no runs, and a follow of connections does.
  - **Waiting.** Only visible changes end the wait early. A waiting call holds no place in the read pool. At most two follows of a session wait at once, and the third is refused in the words of a full pool. The end of a session wakes every wait of it, and each ends with no answer.
  - **Watches.** The family keeps the name of one watch for each session and request. A session holds at most sixteen (`MaxWatchesGuest`): the seventeenth follow lets go of the one that was read longest ago, which is taken again from its cursor when it is next followed. A watch that the hub no longer holds is taken again once from the cursor. A cursor is the session's and the request's. A change of the relay's settings invalidates it, and the agent reads a window again.
  - **Sizes.** A cut follow sets `more` and gives a new `follow` cursor. Its `settled` is the last instant shown. Use `follow` to continue without skipping entries, even if one instant spans several replies. A run that is larger than a reply on its own is told with the links that fit, and `truncation` says `rows`, so that the follow goes on past it. A cut window gives no cursor: restart it without `cursor` and with a smaller `limit`.
- **`omniview_graph_action_runs`, the runs of connections.** `connections`, all of one plugin, in place of `target`, lists the runs that touched resources of those connections, oldest first, each with the resources it touched (`links`). The answer has `settled`, which a window that follows reads on from, and `truncation` when a bound cut the read. The runs are trimmed as the runs of one resource are.
- **For the host.** Pass the last page's `Position` and `Settled` to `Hub.FollowAfter`. The cursor keeps the reach of the window, so a later change in reach produces a `reset`. `Hub.NextIn` and `graphquery.ReadPool` are described above.

### Not offered yet

`omniview_graph_statement`: it came with G7 PR 8, below. `omniview_graph_linked` came with G7 PR 7, below.

## G7 PR 7: agents read what resources are linked to, the facts recorded of them and counts of them

The graph family gains its eleventh tool, `omniview_graph_linked`, and the neighbourhood, history and find tools gain optional arguments. Nothing an agent could do is taken away. One answer gains a member: `omniview_graph_diff` lists the runs between its two instants.

### Changed

| Piece | What a caller does now |
| --- | --- |
| `graphquery.Hub.Linked` for an agent | An agent reads it, and only through the tool that declares `graphquery.OperationLinked`: the hub holds an agent's call to the operation it was admitted for, so no other tool can ask it. The hub counts no `Dependents` for an agent, as before. A plugin and an automation read neither. The reach, the cover of whole populations (`CoversGraphPopulation`, which the relay's authority gives only for the operations that a dispatched tool declares) and every other rule are those of every read of an agent |
| `omniview_graph_diff` | The answer has `runs`, oldest first: the runs recorded between the two instants that touched the resource or one around it. They are the trimmed runs of `omniview_graph_action_runs`, and a run is told only when the hub could show every resource it was meant for |
| The consent text of **Graph reads** | It names the facts recorded of resources and counts of them besides resources, relationships, changes and trimmed action runs |

### Added

- **`omniview_graph_linked`** lists, for each of one to 50 `targets` of one connection, the resources of the `kinds` named that it is related to, one hop away in either direction, with `relationships`, `attributes`, `per_root` (10 when omitted, at most 100) and `at`. The answer has one entry in `roots` for each target, in the order they were named: `found`, `linked` (each resource with its reference, its `depth` (1 for a resource the target reads to, -1 for one that reads to the target), its relationship and its sense), `count` (how many there are in all, exact or `at_least`) and `omitted` when the reply left some out. A target that is not found, never recorded, of a type the session may not read, or names another incarnation is `found: false` with an exact zero, all alike. Targets of two connections are refused before anything is read, whether or not either may be read. A reply that cannot hold every listed resource keeps the first resource of each target in turn.
- **Facts.** `attributes` on `omniview_graph_neighbourhood`, `omniview_graph_history`, `omniview_graph_find` and `omniview_graph_linked` names at most 16 recorded facts. A node, a version, a match or a linked resource then has `attributes`, the JSON object of the facts it holds among those named, and none that were not named. The hub returns every recorded fact of a version when a history names none, and the tool tells an agent of none it did not name. Every string in a fact, and every name, is made plain and redacted as any text of an answer is.
- **Counts.** `counts` and `count_by` on `omniview_graph_neighbourhood` count the resources one relationship away, whatever the depth of the walk and `max_nodes`, by relationship, direction and type, and by the value of a recorded fact. `count` on `omniview_graph_history` counts the versions of the window. `count` with `types` on `omniview_graph_find` counts the resources of up to 64 types in the connections named, one row for each connection and type, and names the reason (`pending`, `refused`, `neverRecorded`, `notCounted`) where it has no number. A count is `{n, at_least}`: exact, or a lower bound that a bound of the read stopped, and never "about". `notCounted` means the session cannot be shown to read every resource that would be counted, and a number is never made of what was seen.
- **Origin of a count.** A find that counts has `origin` as a find that lists has: `stored` for the numbers of the recorded history at the instant, and `live` for a current read of a connection that the history holds nothing of.
- **Tests.** The family's tests add the linked tool to the golden answers; the leak comparisons (an answer with and without a resource of a type the session may not read, with and without a resource of such a type that holds a relationship into one the session may read, and with and without a run meant for one); the refusal of an unreadable connection in the words of an absent one; the cut of a reply by whole entries; the marks of a session that cannot be shown to read every resource of a population (a count is then at least what was listed, or `notCounted`, and never an exact number); the facts of an edge, which no answer holds; and the operations each tool of the family is admitted for, which are its own and no other. The hub's tests compare an agent's `Linked` with and without what lies outside its reach, and hold an agent to the one operation its tool was admitted for.

### Not offered

This change is the part of the agent's graph reads that needs no link mode and no find by identifier. Four things the plan names for it are not in it:

- **A link mode on `omniview_graph_linked`, `via`, `weak`, stubs and the proof that rests on them.** The tool has no `links` argument. The hub's `Linked` has no link mode, and the hub follows the links that keys make for the host and its windows alone: an agent reads only the relationships that resources declare. `omniview_graph_linked` therefore does not answer what a resource of one plugin is joined to in another by a value both hold, and the proof of the plan, one call on the two-plugin Ingress fixture that answers the certificate of an Ingress with its `via`, is not here, nor is the hand-run script for it. The description of the tool says what it follows.
- **`identifier` on `omniview_graph_find`.** `graphquery.FindRequest` has no identifier yet (G5b PR 8's find by identifier is not on `main`).
- **Edge attributes on `omniview_graph_linked`.** The hub tells the facts recorded with an edge, such as the path a resource is mounted at (`Edge.Attributes`, G4 PR 12). No tool of the family tells them to an agent, and this one does not: an edge is its relationship, its sense and its origin, as in every other tool, and a test records an edge with facts and finds none of them in the answers.
- **`omniview_graph_statement`.** It came with G7 PR 8, below.

## G7 PR 8: agents run read-only statements with `omniview_graph_statement`

The graph family gains its twelfth and last tool, `omniview_graph_statement` (`omniview/graph.statement.v1`). An agent session now lists twelve tools. Nothing an agent could do is taken away, and no other caller is changed.

### Added

- **The tool.** It runs one bounded, read-only statement of the history's language over the connections the session may read. Its arguments are `text` (required, at most 16 KiB), `params` (a JSON object of at most 16 KiB), `at` (an RFC 3339 time, now when omitted), `explain` and `connections` (`{plugin, connection_id}` each, every connection the session may read when none is named, the first one refused when the session may not read it, a later one left out and named). The schema is closed: a member the tool does not name, such as `links`, `max_rows` or `budget`, is refused before anything is admitted or read. The request to the hub is built member by member and asks for no link that keys make.
- **The answer** has `columns` (`name`, `type`, and `withheld` for a column that is named like a credential), `rows` (a cell for each column; a cell is null or has one member named for its type: `string`, `int`, `float`, `bool`, `time`, `json`, `list`, `map`, `node`, `edge`, `path` or `withheld`), `nodes` (the resources that the rows name, each with `plugin`, `connection_id`, `type`, `name` and the `reference` that the resource tools take) and `edges` (`from`, `to`, `relationship`, `label`, `sense`, `origin`, with the positions of `nodes`), `cost` and `budget` (`rounds`, `operations`, `anchors`, `rows`), `as_of`, `complete`, `limit_reached`, `bounded_instants`, `omitted` when the reply was cut, and the `coverage`, `truncation` and `settled` of the other tools. A node cell is `{"node": n}` and an edge cell `{"edge": n}`: positions in `nodes` and `edges`, numbered in the order the rows name them, so a reply that is cut keeps the first rows with the first nodes and the first edges.
- **Host refusals.** Before admission or any hub read, the agent tool rejects `CALL`, `CREATE`, `MERGE`, `DELETE`, `DETACH`, `SET`, `REMOVE`, `DROP`, `LOAD` and `FOREACH` as bare words in any case. Write property and variable names that match these words in backticks. Rename matching parameters: they cannot be backticked. The tool rejects `PROFILE` and `EXPLAIN` prefixes, multiple statements and unterminated quotes. One trailing semicolon is fine. No comments are allowed: `//` and `/*` are refused outside strings and backtick-quoted names. Even in quotes, the tool rejects U+0085, U+2028, U+2029 and C0 controls other than tab, LF and CRLF. These refusals use one `INVALID_REQUEST` sentence. They do not affect the Graph page or its `CALL graph.catalog` queries.
- **Provider refusals.** A language error can return a `diagnostic` (`message`, `code`, `line`, `column`, `end_line`, `end_column`, counted from one) and no rows. The audit and span mark it failed and record no diagnostic text. The provider must still reject writes. The kit currently checks only `CREATE`, `MATCH … DELETE` and `MATCH … SET` for that rule.
- **The budget** of an agent is `GuestStatementBudget`: at most 2 rounds, 6 reads of the history, 50 starting resources and 500 rows. The tool requests 500 rows; use `LIMIT` for fewer. The hub refuses an over-budget plan **before running the statement**, with `RESOURCE_LIMIT`: "The statement costs more than this caller may run. Set explain to true to read its plan and its cost beside your budget." `explain: true` returns the plan, its `cost` and the `budget` without running it, even if over budget. `graphquery.OverBudget(err)` distinguishes this refusal from other limits. The hub checks the returned row count and reported ceilings against the plan; the provider must enforce the work limits during execution.
- **Limits on replies.** The tool cuts a reply to 32 KiB by whole rows and reports `omitted` counts for the rows, nodes and edges dropped. A reply cut or any withholding makes `complete` false. A cell with more than 64 nested lists, maps or JSON containers is withheld whole. Integer tokens outside −(2⁵³−1) to 2⁵³−1 are decimal strings even inside JSON.
- **What a call needs.** The hub already admitted an agent for `OperationStatement` and held its call to the operation it was admitted for (`owned`), and the relay's authority admits an operation only to the tool that declares it in `NativeOperations`: the statement tool is the one tool that declares `graphquery.Statement`, and `TestEachGraphToolIsAdmittedForItsOwnOperationsAndNoOther` pins it. `admitsOperation`, the hub's one statement of which kinds run the operations that not every kind runs, now names the statement: the host, a window and an agent run one, and a plugin, the UI of a plugin and an automation run none. The refusal of those three kinds is still the hub's words of `budgetOf`, which come first, so no answer of any kind changes. The relay certifies a whole population for that operation under the session's live grant, which the hub requires before it plans a statement. A statement that names no connection is expanded to the connections the session may read before its plan is asked for and before it runs.
- **Consent.** The text of **Graph reads** (the confirmation, and `AiToolsSettingsPage`) names the rows of read-only statements.
- **Telemetry.** The span `omniview/graph.statement.v1` records the outcome, the result bytes and whether the reply was cut, and no argument.

### What an agent is not told

- **Facts of an edge, and what a node holds.** A node of the answer is what the rows name: its resource and its reference. Its labels and its recorded facts are not told, and no fact recorded with a relationship is, as in every tool of the family. A statement returns the values it wants as cells.
- **Links that keys make** (`via`, `weak`, stubs): the tool has no link mode. Its request to the hub names `StatementRequest.Links` as `off`, and the hub gives an agent no link whatever mode a request names, since only the host and the person's own window follow links (`TestAnAgentsStatementFollowsNoLinkWhateverItsRequestSays`). An envelope that holds a `via` for a statement that followed none is the history's fault, as for every caller.
- **Credential-like values** are withheld after bounded percent decoding. The same key check protects `json` members, `map` entries and entire columns, including aliases. Withholding by column name is best-effort: an alias such as `n.attrs.tokenExpiry AS x` can rename a sensitive attribute. The original name is not available to the tool. A handle-shaped value fails the call whether or not that handle exists. A node that is not shown is left out with the relationships that reach it, and the cell or path that names it is `{"withheld": true}`.
- **The statement, its parameters and the cells.** The audit of the relay records the session, the tool, the operation, the connections admitted and the outcome, as for every graph tool, and none of the text, a hash of it or its length: no record of a window's statement holds one either. The span has no argument.

### Not changed

The hub's budgets, the statement language, the envelope (version 3) and every other operation of `admitsOperation`. `ReadEnvelope` is the only reader of the answer.

### Not offered

`max_rows` and any other argument that would move a limit of the budget; the facts of an edge; the labels and the recorded facts of the nodes of an answer; statements for plugins (permissions Z4).

### Carried to the next seam and provider pair

- Add kit cases for `MERGE`, `REMOVE`, `DROP`, `LOAD`, `FOREACH` and multiple statements, checking the refusal location and unchanged history.
- Add a query flag to turn procedures off before planning, with a kit case for a provider that supports `CALL`.

## G4 PR 7: the hub reads paths, explanations and diffs, and finds by labels, a key and a name (additive)

Nothing is removed. A window reads what it read, and what it reads that is new is optional.

- **Reads.** `Hub.Path`, `Hub.Explain` and `Hub.Diff`, with `OperationPath`, `OperationExplain` and `OperationDiff`, `GraphQueryService.Path`, `.Explain` and `.Diff` (audit rows: allow) and `GraphQueryClient.Path`, `.Explain` and `.Diff` in the runtime
  (hand-written types `GraphHistoryPath*`, `GraphHistoryExplain*` and `GraphHistoryDiffRequest`; a changeset). `graphquery.Reader` gains `Path` and `Diff`, which every `graphhistory.Reader` has. A path and an explanation read two resources of one
  connection and follow no link that keys make; `Links: false` is what the seam is asked until G5b.
- **Find.** `FindRequest.Name`, `.Labels` (at most `MaxFindLabels`) and `.Key` (`FindKey`). `FindRequest.Type` is optional when one of them is named: the find then reads every type and every environment the caller may read, in one read of the history.
  The runtime's `GraphHistoryFindRequest.type` is optional and the type gains `name`, `labels` and `key`.
- **Depth.** `NodeChange.depth` and `EdgeChange.depth`, in the answer of every read that holds them: changes, diffs and the delta of a watch (`testdata/watchDelta.json` holds `"depth": 0` in each entry, a feed having no root). The runtime's
  `GraphHistoryNodeChange`, `GraphHistoryEdgeChange` and `GraphWatchEdgeChange` gain an optional `depth`.
- **Limits.** `MaxFindLabels`, `MaxPathHops` and `DefaultExplainHops`, in `limits.go`.

## `openResource`, the resource link target and `ResourceRef` (G9 PR 2)

A resource of any plugin opens its page from anywhere: a Relationships row, a Graph inspector row, a statement result row, and code that has no link to put it behind. Additive, with two type changes the Kubernetes plugin sees when it re-vendors.

### Added

| Piece | What it is |
| --- | --- |
| kit `LinkTarget` | `PageLinkTarget \| ResourceLinkTarget`. `PageLinkTarget` is the old `{ page, params? }`; `ResourceLinkTarget` is `{ resource: LinkedResource }` |
| kit `LinkedResource` | `{ plugin, connection, reference: { address, incarnation? }, part? }`: the shape of the SDK's `Subject`. `address` is `provider`, `type`, `scope`, `id` and has **no authority**: the host issues a new one at each start, so a link that kept one would be refused by the next, and nothing a link opens reads with one. The runtime's `ResourceReference` satisfies it |
| kit `LinkHandler.resources` | `ResourceLinkHandler { hrefOf(resource): string \| undefined, onOpen(resource, activation) }`. Absent, or `hrefOf` answering `undefined`: a link to a resource is its text and no anchor |
| kit `ResourceRef` | The mark of the plugin's kind of thing (`ResourceGlyph`), the kind in words and the name, as a link when the host has a page for it. States: `stub` (the mark and the kind, no name, no link), `removed` (name struck), `unavailable` (no page: a mark with the caller's words, not a link). The host's answer decides `unavailable` when the caller gives a target |
| runtime `openResource(resource, activation?)` | In `@omniviewdev/runtime/api` and `ui/v2` (MINOR). Opens the page that shows the resource, in the tab the activation chooses, and answers `opened` or `unavailable`. It reads nothing. The window says how with `provideResourceOpener` (`api` only); a contributor's copy of `ui/v2` has no `openResource` |

The page is the one the plugin's own mapping of an address to its page names (`palette.resourceTarget`), from the contributions the window has admitted (`ui-next/plugins/host/resources.ts`, which the palette's `detailRoute` serves too): one resolver. A plugin that is not loaded, a kind with no page, and a mapping that names a page that shows no resource open nothing.

### Changed

- **`LinkTarget` is a union.** Code that reads `target.page` or `target.params` from a `LinkTarget` narrows first (`'page' in target`), or types the handler's parameter `PageLinkTarget`, which is what `LinkHandler.hrefOf`, `onOpen` and `onIntent` take. Every handler in the kit and the host moved. A link to a resource sends no pointer intent.
- **`palette.resourceTarget` returns a `PageLinkTarget`** (`pages-v1`). It returned the old `LinkTarget`, which was the same shape: the contract is unchanged, and a mapping that answers a resource target is a type error and is refused at run time.
- **Relationships rows** are `ResourceRef`s. A row of another plugin opens that plugin's page (it was plain text until now); a row whose kind no page shows says so by a mark. The row's kind is drawn by the reference and so left out of its second line; marks after the name are Tab stops of their own.
- **Graph inspector relations** were `ResourceChip`s that went nowhere. They are `ResourceRef`s: a live resource opens its page, a removed or replaced one is struck.
- **Statement rows.** An answer read now names resources that exist now: the node cell links to the page that shows the resource, named by provider, kind, scope and name, with no authority. The history records none, and the opener needs none. An answer as of an earlier instant still opens the Explore view at that instant: its route holds the resource as an address key, which needs an authority, so `RECORDED_AUTHORITY` stays for that route alone (the reads of the page ask the plugin for the current one, as before). The hub supplies nothing new.
- **The `ref` cell.** `RefCell.to` is a `LinkTarget`, so a typed cell may hold a resource target. `admitCell` still admits a page target only: a cell that a plugin sends is data across a boundary, and the plugins' own link mappers are L7's.

## One wiring in the window (G9 PR 4)

The Graph page and the window's history source each made their own reads of the graph history. The Graph page, the Settings list of connections and the window's history source each made their own store of the recorded connections. Two views of Settings each defined the call that compacts the history again. Three
stand-ins in the tests did the work of one. Each exists once now. Nothing is kept under the old names: no alias, no second path. Every caller moved.

### Added

- **`createGraphReads()` and the type `GraphReads`**, in `@omniviewdev/runtime/api` (the host's entry: not `ui/v2`, so a plugin's contract does not change). It gives the reads of the graph history a window makes (`info`, `neighbourhood`, `changes`, `coverage`, `history`, `actionRuns`, `find`, `statement`, `catalog`),
  each the call of `GraphQueryClient` that carries its name, each answering the client's own promise that can be cancelled, and every read that names a resource made with the authority that is current (`withCurrentAuthority`). It takes no principal: the window is the caller, and the host attributes the call to the window.
- **`recordedConnections()`**, in `ui-next/shell/settings/runtime.ts`: the window's one store of the recorded connections, made on first use over the host's settings. Given a client it is the one store of that client, which is how a test or a fixture gives its own.

### Removed, and what a caller does now

| Before                                                                                                                                              | Now                                                                                                                    |
| --------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| the reads written out in `ui-next/graph/index.ts` and in `historySource` of `PluginHostScreen.tsx`                                                    | `createGraphReads()`                                                                                                   |
| `ui-next/graph/authority.ts`, a re-export of `withCurrentAuthority` and its types                                                                     | import them from `@omniviewdev/runtime/api`. `createGraphReads()` applies the decorator to the reads of the window     |
| `createRecordedStore(runtimeClient())` in `ui-next/graph/index.ts`, `PluginHostScreen.tsx` and `GraphHistoryConnections.tsx`                          | `recordedConnections()`. `createRecordedStore(client)` stays the model's own, for the store of a given client          |
| `hostCompact`, written again in `GraphHistoryCompaction.tsx` and `GraphHistoryOlderDetails.tsx`                                                       | `hostCompact` of `ui-next/shell/settings/view/compactionCost.ts`                                                       |
| `createFollowerDouble`, `fakeHistory` (`ui-next/graph/testing.ts`), `createSourceDouble` and `createPortDouble` as stand-ins of their own, and `ui-next/testing/followerHost.ts` | `createGraphDouble` of `ui-next/testing/graphDouble.ts`: the reads, the bindings of the graph arm that the pages bind (`bindings`), and the follower of the host's signal that the handles of `ctx.history` follow through (`changes`) |

### What changes for a test

`createGraphDouble()` gives `reads` (what `createGraphReads()` gives), `calls` (each read that was asked, in order, with the means to answer it: `resolve`, `reject` and `cancelled()`), `said` and `changes` (what `createFollowerDouble` was). The Relationships section's tests use the same shape: their `asked`
entries are calls, with `resolve`, `reject` and `cancelled()` where they had `answer`, `fail` and `cancelled`. `createGraphDouble({ neighbourhood })` answers each neighbourhood read by itself.

### The markers

The comment `graph-history: remove at publication` marked code for a build with no history provider, to be deleted when every build had one. The provider stays private and is linked in from outside the tree, so a build without it is permanent. The code stays and the markers are gone; the comments that said it was
temporary say why it is there instead. The Go changes (`graphhistory`, `graphquery`, `main.go`, `history_selfcheck.go`) are comments only, and the generated `Reason` enum loses one line of its doc.

### The `advanced` view value

`view=advanced`, what the Query view was called, is no longer read as `query`. A saved Graph tab or a copied link that carries it opens Explore, and the page lists `view` among the parameters it ignored, as it does for any value it does not know. Nothing is migrated: the page writes `query` for the Query view, and has since the rename.

## The canvas types are `CanvasNode` and `CanvasEdge` (G9 PR 5)

The kit named the nodes and the connections of its canvas `GraphNode` and `GraphEdge`. The hub's model gives the same names to a resource of a neighbourhood and a relationship between two of them, so a file that reads the hub's answers and draws them could not take both. The canvas's types are
`CanvasNode` and `CanvasEdge`. Nothing is kept under the old names: no alias, no re-export. Every caller moved: the kit's parts, examples and tests, the runtime's scene helpers and the Graph page.

### Renamed

| Before | Now |
| --- | --- |
| kit `GraphNode` | kit `CanvasNode` |
| kit `GraphEdge` | kit `CanvasEdge` |
| runtime `LogLevel` (`@omniviewdev/runtime/ui/v2`: how serious a line is, as the backend says, `fatal` included) | `LogLineLevel`. The kit has a `LogLevel` of its own, the levels its log view tells apart (the same six, since the view stopped folding `fatal` into `error`): one name for two types in the two packages |

The other types of the canvas keep their names: `GraphCanvasProps`, `GraphCanvasReady`, `GraphKind`, `GraphNodeState`, `GraphEdgeState`, `GraphMark`, `GraphLegend` and the rest. The runtime's `Scene` (`nodes`, `edges`), `SceneGhost` (`canvas`) and the scene that `sceneOf` returns have the
same shapes under the new names. A plugin that types them by `Scene` changes nothing. A plugin that names the kit's types renames them.

### Added

- **`CanvasEdge.strength?: 'strong' | 'weak'`.** Absent is `strong`, and so is a value the part does not know. A weak connection is drawn dashed. It has no colour of its own: its ink is the one its state and mark give any connection. The list and what a screen reader hears say "weak" after the rest of the
  sentence ("Owns Service checkout, weak"). A connection that is removed, last seen, not shown yet, or marked removed or changed keeps the line style of that state or mark, and the words still say "weak". `GraphSceneEdge.weak` carries the flag to an engine that draws the scene, so that it dashes the line too.
  Nothing sets it yet: the Graph page's links come in a later pull request.

### The two packages have no type name in common

`ui-next/graph/once.test.ts` reads the kit's API report and the runtime's reports (`ui/v2`, `pages/v1`, `testing`). It fails when a type, interface, class or enum has the same name in both. It found one: `LogLevel`, renamed as above.

It does not count a component. The kit's `Count` is a component and the runtime's `Count` is the type of the host's count of a source (`{ kind, value? }`), so the one name is two kinds of thing and stays. The old UI reads the runtime's `Count` from the root entry (`ui/features/connectionState`) and is not
touched until it goes: rename the runtime's then.

### For the Kubernetes plugin

The plugin names the kit's canvas types in 5 places, all in `ui/src/history/topology.ts` (at `feature/ui-next` `9d8d7765`):

- line 1: the import of `GraphEdge` and `GraphNode`;
- lines 22 and 23: the members `nodes` and `edges` of its `Scene` type;
- line 57: `const edges: GraphEdge[]`;
- line 79: `nodes.map((node): GraphNode => …)`.

Nothing else of the plugin breaks. It names neither the runtime's `LogLevel` nor a `GraphSceneEdge`, and it builds no engine. The plugin's follow-up renames the 5 and re-vendors the host from the commit that merged this change. No other pull request of the plugin re-vendors the host before it.
## The hub's model types are `Graph…` in the window (G9 PR 5b)

The types that a window declares of the hub's answers and requests (`@omniviewdev/runtime/models`) were named `GraphHistory…`, as the types of the `ctx.history` contract are, and the Graph page, the Relationships section and the history views read them by those names. A type of the hub's model has now
its own name with `Graph` before it, as the hub's generated model names it (`Node` is `GraphNode`), so that each thing the host reads has one name. The types stay written by hand, as plain data: a window imports no generated class, and `packages/omniviewdev-runtime/src/graph/model.test.ts`
fails to compile when what the hub's classes hold is not what the types say. Nothing is kept under the old names for the host: no alias, no re-export. Every caller moved: the runtime's reads, the Graph page, the Relationships section, the history views and the host's test double.

### Renamed

| Before | Now |
| --- | --- |
| `GraphHistoryTarget` | `GraphTarget` |
| `GraphHistoryActionRunsRequest` | `GraphActionRunsRequest` |
| `GraphHistoryPopulationRunsRequest` | `GraphPopulationRunsRequest` |
| `GraphHistoryNeighbourhoodRequest` | `GraphNeighbourhoodRequest` |
| `GraphHistoryLinkMode` | `GraphLinkMode` |
| `GraphHistoryStub` | `GraphStub` |
| `GraphHistoryLinkCut` | `GraphLinkCut` |
| `GraphHistoryIndexState` | `GraphIndexState` |
| `GraphHistoryIndexing` | `GraphIndexing` |
| `GraphHistoryKeysLeft` | `GraphKeysLeft` |
| `GraphHistoryDangling` | `GraphDangling` |
| `GraphHistoryLeftOut` | `GraphLeftOut` |
| `GraphHistoryFindRequest` | `GraphFindRequest` |
| `GraphHistoryFindKey` | `GraphFindKey` |
| `GraphHistoryPathDirection` | `GraphPathDirection` |
| `GraphHistoryPathRequest` | `GraphPathRequest` |
| `GraphHistoryPath` | `GraphPath` |
| `GraphHistoryExplainRequest` | `GraphExplainRequest` |
| `GraphHistoryExplainReason` | `GraphExplainReason` |
| `GraphHistoryExplanation` | `GraphExplanation` |
| `GraphHistoryDiffRequest` | `GraphDiffRequest` |
| `GraphHistoryChangesRequest` | `GraphChangesRequest` |
| `GraphHistoryPopulationChangesRequest` | `GraphPopulationChangesRequest` |
| `GraphHistoryChangesReadRequest` | `GraphChangesReadRequest` |
| `GraphHistoryUnit` | `GraphUnit` |
| `GraphHistoryCoverageRequest` | `GraphCoverageRequest` |
| `GraphHistoryStatementRequest` | `GraphStatementRequest` |
| `GraphHistoryCatalogRequest` | `GraphCatalogRequest` |
| `GraphHistoryResource` | `GraphResource` |
| `GraphHistoryPopulation` | `GraphPopulation` |
| `GraphHistoryCause` | `GraphCause` |
| `GraphHistoryTruncation` | `GraphTruncation` |
| `GraphHistorySkipReason` | `GraphSkipReason` |
| `GraphHistorySkipped` | `GraphSkipped` |
| `GraphHistoryCoverage` | `GraphCoverage` |
| `GraphHistoryUnreadReason` | `GraphUnreadReason` |
| `GraphHistoryUnread` | `GraphUnread` |
| `GraphHistoryNode` | `GraphNode` |
| `GraphHistoryEdge` | `GraphEdge` |
| `GraphHistoryNeighbourhood` | `GraphNeighbourhood` |
| `GraphHistoryMatch` | `GraphMatch` |
| `GraphHistoryMatches` | `GraphMatches` |
| `GraphHistoryChangeKind` | `GraphChangeKind` |
| `GraphHistoryNodeChange` | `GraphNodeChange` |
| `GraphHistoryEdgeChange` | `GraphEdgeChange` |
| `GraphHistoryChangeRun` | `GraphChangeRun` |
| `GraphHistoryChanges` | `GraphChanges` |
| `GraphHistorySense` | `GraphSense` |
| `GraphHistoryOrigin` | `GraphOrigin` |
| `GraphHistoryViaKey` | `GraphViaKey` |
| `GraphHistoryVia` | `GraphVia` |
| `GraphHistoryEndReason` | `GraphEndReason` |
| `GraphHistoryVersion` | `GraphVersion` |
| `GraphHistoryVersions` | `GraphHistoryResult` |
| `GraphHistoryGap` | `GraphGap` |
| `GraphHistoryPopulationCoverage` | `GraphPopulationCoverage` |
| `GraphHistoryCoverageResult` | `GraphCoverageResult` |
| `GraphHistoryDiagnostic` | `GraphDiagnostic` |
| `GraphHistoryStatementResult` | `GraphStatementResult` |
| `GraphHistoryCatalogEntry` | `GraphCatalogEntry` |
| `GraphHistoryKeyKind` | `GraphKeyKind` |
| `GraphHistoryCatalog` | `GraphCatalogResult` |

### Kept

- `GraphHistory…` stays the history's own: `GraphHistoryInfo`, `GraphHistoryInfoRequest`, `GraphHistoryReason`, `GraphHistoryUsage`, `GraphHistorySize`, `GraphHistorySetting`, `GraphHistoryPromptness`, `GraphHistoryRecording`, `GraphHistoryRecordedType`, `GraphHistoryTypeState`, `GraphHistoryDetails`, the older-details, clearing and compaction types, and `GraphHistoryRequest` (the hub's `HistoryRequest`).
- `GraphWatch…` (the watch), `GraphActionRun` and `GraphActionRunsResult` keep their names.
- `GraphHistoryNodeState` keeps its name because the kit's canvas has a `GraphNodeState` of its own, and a file that draws what it reads takes both. `GraphHistoryInstant` keeps its name because the types that the contract shares with the model name it too.

### What a plugin sees

Nothing changes in `@omniviewdev/runtime/ui/v2`: it exports the same names with the same shapes. The names that a plugin's pages have for the hub's answers (`GraphHistoryNeighbourhood`, `GraphHistoryNode`, `GraphHistoryChanges` and the rest of the contract's) are defined in `src/ui/history.ts` beside `HistoryHostV1`, a second time,
and `model.test.ts` fails to compile when one differs from its `Graph…` counterpart. `ctx.graph` (G8) takes the model's names, and the contract's go with `ctx.history`. The one change in a plugin's declarations is that `GraphActionRunsResult.truncation` and `.skipped` are typed by the model's `GraphTruncation` and `GraphSkipped`,
which have the shapes of `GraphHistoryTruncation` and `GraphHistorySkipped`.

### For a branch that reads the hub's answers

A branch that names a type of the first column of the table does not compile until it names the second. A search for the old name finds every place.

## Facts, counts, `Linked` and `Dependents` in the hub (G4 PR 9, additive)

The hub answers the facts a caller names, counts what a bound on its nodes would cut, lists the links of many resources in one read, and counts what depends on one. Nothing is removed, and every new request member is optional and absent from a request that does not use it.

- **Added: facts.** `Neighbourhood`, `Find` and `History` take `attributes` (at most 16 recorded facts, each `[a-z][a-zA-Z0-9.]{0,63}`); `Node.attributes`, `Match.attributes` and the versions of a history then hold those facts alone, as they were recorded in the state that was read, and a name nothing holds is absent, never a null. A history that returns a name that was not asked for fails the read (`INTERNAL`). The cursor of a `Find` or a `History` is bound to the facts it asked for.
- **Added: counts.** `Count` is `{n, atLeast}`: exact or a lower bound. A count stopped by the history's work limit names `scan` in `truncation`. `NeighbourhoodRequest.counts` and `countBy` add `Neighbourhood.counts`: the first hop by relationship, direction and far type, and by the value of a fact, independent of `maxNodes` and depth. `HistoryRequest.count` returns `HistoryResult.count` without versions. `FindRequest.count` (`{types}`, from 1 to 64) returns `Matches.counts`: one row for each connection and type, with `pending`, `refused` or `neverRecorded` instead of a count where applicable. The first connection to cover a scope owns its resources, even if another covers every scope.
- **Check for `reason: "notCounted"`.** When the caller cannot read every member of a population the history would count, a find row has no `count`, and neighbourhood counts or `Dependents` have no `total` and no groups. Do not display zero for an omitted number.
- **Added: `Linked`.** `GraphQueryService.Linked` and `Hub.Linked` list one hop for up to 50 roots of one connection (`types` required, `relationships`, `attributes`, `perRoot` default 10, at most 100). Edge positions are 0 for the root and i+1 for `nodes[i]`. A refused, absent or replaced root keeps its slot (`found: false`, exact zero). A root not yet observed or outside the population cap has `found: false`, `count.atLeast: true` and partial coverage naming the unobserved population. The single-resource form names `target` instead of `roots` and fails with `NOT_FOUND` for an absent or replaced object. A named incarnation is checked at the read instant before the shared scan.
- **A narrowed `Linked` list is a lower bound.** The hub admits neighbours from the first 100 the history lists, counts only those admitted and then applies `perRoot`. `count.atLeast` is always true for a found root under member-level restrictions. `nodes` marks only a cut of the visible list. The answer omits `settled`.
- **A plugin UI can use `Linked` only on its page anchor.** Only types its own connections read are requested. If none remain, the answer checks the root alone. Asking for the anchor's type when both sides read it always returns `RESOURCE_LIMIT`, regardless of the population's contents. Anchored reads omit `settled`; stubs carry no facts. An anchored neighbourhood cannot request counts.
- **Added: `Dependents`.** `GraphQueryService.Dependents` and `Hub.Dependents` count the resources that depend on one, in all and by type, never listing them: one walk up through `uses`, `runs_on`, `backed_by`, `authenticates_with` and `manages`, and one down through `owns`, to a depth of 3 unless the request says up to 5. If either walk stops early, the total and every type are lower bounds.
- **Added to the runtime.** `GraphQueryClient.Linked` and `GraphQueryClient.Dependents`; the types `GraphCount`, `GraphCounts`, `GraphRelationshipCount`, `GraphAttributeCount`, `GraphFindCount`, `GraphCountRow`, `GraphCountReason`, `GraphLinkedRequest`, `GraphLinked`, `GraphLinkedRoot`, `GraphDependentsRequest`, `GraphDependents`, `GraphTypeCount` and `GraphFacts`, and optional members on `GraphHistoryRequest`, `GraphNeighbourhoodRequest`, `GraphFindRequest`, `GraphNode`, `GraphNeighbourhood`, `GraphMatch`, `GraphMatches` and `GraphHistoryResult`. `src/graph/model.test.ts` checks each against its generated class. The contract of `ctx.history` says the members a second time, as it does every answer (`GraphHistoryCounts`, `GraphHistoryCountRow`, `GraphHistoryFacts` and the others of the same names, and `attributes`, `counts`, `count` on `GraphHistoryNode`, `GraphHistoryNeighbourhood`, `GraphHistoryMatch`, `GraphHistoryMatches`, `GraphHistoryVersions` and `GraphHistoryFindRequest`), so that the host hands the answers of its reads to the handle as they are: a handle asks for none of them, and its answers never hold them.
- **Audit.** The host and windows, including browser and remote windows under the ordinary access rules, can read `Linked` and `Dependents`. Plugins and automations cannot, and an agent reads `Linked` only through the relay's linked tool (G7 PR 7). The plugin UI exception is the page anchor above.
- **Test support.** `liar` has hooks for `Count`, `Tally` and `Linked`; the golden files `linked.json`, `dependents.json`, `findCounts.json`, `neighbourhoodCounts.json` and `historyCount.json` are new, and the node and the replica set of the fixture hold recorded facts.
## The Graph page and the Settings views follow through the graph binding (G9 PR 6)

- **Changed: the Graph page, the Settings history views and the mark of a page that is not live follow through `useGraphBinding`**, and no longer through the window's follower. The model says what it follows (`GraphSnapshot.follows`: the `info` of its connection, and a `changes` feed), the page binds both and hands what they answer back (`hearInfo`, `hearFeed`), and the Settings views bind one `info` and read again when it answers another. Gone: `GraphPageDeps.follower`, the follower wrapper of `ui-next/graph/index.ts`, `NotLive` and `useLive` (`NotLiveMark` stays), the `changes` props of the Settings views, and `createFollowerHost`. `graphHistoryFollower` has one caller in the window, `ui-next/plugins/host/historyHost.ts`, for the handles of `ctx.history`.
- **Changed: a told change is applied to the graph the Graph page holds, and the graph is not read again for it.** The graph that shows now is read once, and the page follows the feed from the instant that read is complete up to (`settled`), around its centre and for the steps it reads. Each change after that instant is applied to the graph held (`ui-next/graph/core/delta.ts`), so a node that stays does not move. The graph is read again, once, when a change cannot be applied: a reset or a gap of the feed, a page that was cut, a removed centre, or a graph that would hold more resources than a neighbourhood does (250). While no graph can be followed from, the page follows the changes of the connection and reads the graph again for each.
- **Changed: a tab that is shown again** follows again from the instant its graph was read as of and applies what came meanwhile, which the first page of the feed tells. It no longer reads the graph again.
- **Removed: `ui-next/graph/core/linked.ts`.** The page no longer names the connections that its links reach; the arm does.
- **Changed in the arm (`backend/pkg/plugin/resource/view_graph_*.go`).** A reset of a feed whose first page says what the reader held is told as a reset (a view built again), and a first page that is read again with no reset behind it and says the same still tells nothing. The runtime's graph view gives its reader a new first page when a generation opens, so a page knows that its feed began again. A change of what the host's record says of a connection (the questions about older details, how far their removal has gone, a clearing: `record`) wakes the `info` and the `coverage` of that connection, and no other read. The answer of an `info` that names no connection (`request: {}`, what the Settings pages follow) carries `heard`, how many times the hub told the window that recording or the record of a connection it may read changed, so that it moves with either. `GraphQueryInfo.Heard` is new, and zero in every other answer.
- **For a test.** `createGraphDouble()` also gives `bindings`: `use` (a test of a page gives it for `useGraphBinding` of `@omniviewdev/runtime/api`), `say`, `feed`, `more`, `reset`, `live`, `signal`, and `drive(model)` for a test of the model.

## Current reads on an unrecorded connection (G4 PR 14)

- **Changed for implementers of `graphquery.Live`.** Implement `Find`, `Linked`, `Path` and `Dependents` alongside `Neighbourhood`. Honour the admission on `LiveRequest` before a member can affect a result or a bound. `LiveRequest` also carries `Attributes`, `Counts` and `CountBy`; return the requested `LiveNeighbourhood.Counts`. Read the current values of the facts that the recording policy allows. Live edges have origin `live` and no recorded interval.
- **No new request for callers.** Omit `at` to read the current connection. `Find` can read prefixes, names, labels and population counts live. Keep a page cursor opaque and restart the find if recording changes between pages. A request for a past instant, removed resources or a recorded key still needs history.
- **Agent Find results.** Read `origin` on each `omniview_graph_find` page, even an empty one. `stored` means the matches came from recorded history; `live` means they are current observations of an unrecorded connection. A match can have `state: "live"` in either case. A missing `settled` says nothing about the source.

## Changes carry runs, and `ActionRuns` reads populations (G4 PR 8)

A read of changes can opt in to the runs of actions that touched the resources it covers. `ActionRuns` has a second form. A request that is only a resource is answered as before, with one member more.

- **Changed: the request of `ActionRuns`.** `graphquery.ActionRunsRequest` replaces `HistoryRequest` as the request of `Hub.ActionRuns` and `GraphQueryService.ActionRuns`. A request that names a resource has the members it had (`target`, `from`, `to`, `limit`, `cursor`, `trimRuns`) and is answered as it was. One that names a connection and no resource, and optionally `units`, asks for the runs that touched resources of the populations of the connection, oldest first, over a window (see the request). The request of `History` is `HistoryRequest` and is the request of versions only. In the runtime, `GraphQueryClient.actionRuns` takes `GraphHistoryActionRunsRequest`, a union that `GraphHistoryRequest` is assignable to, so the authority port and `HistoryHostV1.actionRuns` (the plugin contract) are as they were. `GraphActionRun.role` gains the value `''` and `GraphActionRun.links` and `GraphActionRunsResult.settled` are new and optional.
- **Changed: the cursor of `Changes`.** The cursor of a page of changes holds the cursors of two feeds of the history (the changes and the runs) and the end the first page fixed, sealed as before. A cursor of the earlier form is not one a hub gives, and is refused as every cursor it did not give is: that includes the cursor of a window that followed links, which carried the end in front of the history's cursor (`end:cursor`); the position holds the end for every window now. A cursor is bound to the form of the request, to what it is of, to the links it follows, its window, page size and `runs` and `trimRuns` flags. `Hub.Changes` and `GraphQueryService.Changes` take `ChangesRequest.connections` (the connections of a watch, see `WatchConnection`) in place of a resource, and `WithDetail` for how much of a run is shown. A page is a stretch of the order of the window: its entries, and its runs, come before those of the page after it.
- **Added.** `Changes.runs` (`ChangeRun`: a run as a watch tells it, and `at`, the instant it was recorded) when `runs` is requested; `ActionRun.links`, `ActionRunsResult.settled`. Every page of a window says the instant that the window that follows begins at in `settled`. `Hub.Diff` can include the runs recorded between its two instants (`Changes.runs` of a diff: the first `MaxActionRuns` of them that touched the resource or a neighbour it has at either instant, oldest first, and `runTruncation` says when more were left out), and `GraphQueryService.Diff` passes `WithDetail` as `Changes` does. A view's request for changes names `links: strong` as it names no mode (`normalizeChanges`).
- **Kept from the changes that landed before this one.** A read of changes around one resource is read through `changePage`, as a watch's delta is: admission before any paging, the links that keys make for a window or the host (`ChangesRequest.links`, the reach widened to the connections that bear keys, each end admitted again, `Coverage.Left`), the check of the depth of every entry against the walk, a page filled to its limit with a look ahead for a visible successor, and no link for an agent, an automation or a plugin. A read of populations follows no links and says so: a request that names `links`, a resource, a depth or a relationship together with connections is refused. A window of the host that names no connection reads the connections its own window may read, as a watch does.
- **Test support.** `liar` has hooks for the two feeds; the golden files `changesPopulations.json` and `actionRunsPopulations.json` are new, `changes.json`, `changesLinks.json` and `diff.json` gain `runs`, and the helper that compares the pages of a window that follows links compares the position a cursor holds, without the signature of its reach, which no two worlds share. The pagination test that counted one read for each page now says that each page costs the same however far along the window is.

## Edge attributes (G4 PR 12)

A graph edge can hold facts of its derived link. The field is optional and absent from an edge with no facts.

- **Storage upgrade.** Layout 13 sets aside the previous recorded history **and action-run journal** once. Both start empty. New environment handles cannot safely identify the resources in the previous journal. A provider without `Info.EdgeAttributes` keeps the old behaviour: the host sends and shows no edge facts.
- **Provider contract.** `graphhistory.Edge.Attributes` and `Link.Attributes` are raw JSON, so those structs are no longer comparable. Opt in only when all `edge attributes:` sentences in `graphhistorytest` pass. Preserve distinct intervals by attribute bytes and use a private tie when paging. Count the bytes against the environment cap. Removing a holder's details clears the facts, not the edges. Report cleared intervals in `RedactResult.Edges` so observers refresh even when `Removed` (versions) is zero. Continue while `More` is true. See [the decisions](DECISIONS.md#edge-attributes-decided-g4) for ordering and redaction.
- **Plugin authors.** Declare only stable link facts as `changes`. A change of a recorded value ends the old edge and starts a new one. `latest` and `none` facts, facts of a sensitive holder or target, and credential-like content are omitted. The host keeps up to eight facts in 512 bytes. A value may be a string, number, boolean, string list or string map. Lists and maps hold at most 16 entries. Text is limited to 256 UTF-8 bytes without control or bidirectional control characters.
- **Readers.** `GraphEdge.attributes` appears on stored edges in neighbourhoods, linked lists, paths and explanation chains. Live edges, key joins, changes, diffs, feeds and statement graphs carry none. The plugin page's `ctx.history` handle never returns edge facts or follows cross-connection key links. Agent tools never return edge facts.

## G7 PR 9: the relay's tool list follows changes; its 30-second timer is gone

The MCP relay no longer reads the host again every 30 seconds. Its tool list changes when something it is a function of changes, and a relay that nobody changes anything for does nothing at all. What an agent lists, the names and ids of the tools, and the policy that decides them do not change.

- **Removed.** The goroutine with a 30-second ticker that `Relay.ServiceStartup` started. No ticker or timer of the relay reads the host. What remains of time in `internal/mcprelay` is the MCP keepalive (`keepAliveInterval`, which is the protocol's), the deadline of one operation, and the timers that a change of a subscribed resource arms. `BenchmarkRelayIdleCPU` no longer repeats the tick, and reports the discoveries that run in its window (`discoveries/65s`).
- **Each input of discovery tells the relay when it changes.** The plugins' tools and the host families' tools (`Subscribe`, as before), the connections each plugin lists and their readiness (`OnInventoryChange`, as before), and the connections a plugin may borrow (new: `mcprelay.Options.BorrowedChanged`, wired to `plugin.Manager.OnPluginPhaseChange`, which tells when the phase of any plugin changes). A burst of signals costs one more discovery. The table is in `internal/mcprelay/discovery.go`.
- **Added.** The resource controller tells the subscribers of its inventory when a health check finds that a connection is lost, and when it finds the loss ended. It told nobody before: the 30-second tick found it. A start and a stop told them already.
- **A missed signal does not leave the list wrong for good.** Every discovery reads every input again, so any later signal repairs an input that told nobody. And no discovery is trusted for ever: each says how long of the relay's clock it may be trusted without a signal (`trustComplete`, 5 minutes; `trustPartial`, 30 seconds, for one that could not read the connections), and the next `tools/list` or `tools/call` of any session after that asks for another. That is a test of the time of a request, not a timer. A relay that nobody asks does nothing, a request waits for nothing, and a session is told if the new discovery changed the list.
- **Changed: a read that fails.** A discovery that cannot read the connections of the host (a call failed or timed out) keeps what the last discovery read of them instead of reading none. The tools of every connection used to leave the list and come back with the next tick, and every session was told twice.
- **Changed: when a session is told.** The server tells every session that the list changed whenever a tool is added. The relay now adds a tool only when what `tools/list` says of it is new. A plugin that starts again with the same tools (a new generation, the same names, texts and schemas) is published as it is now, and is served by the new binding, and tells no one. The notification carries no data, as before.
- **Not changed.** The `mcp/tools_changed` event to the host's own windows still comes with every signal of the inventory and whenever the catalog changes: the settings page reads its rows again when it comes, and they show the readiness of each connection, which the MCP list does not. The tool catalog plan removes the event. The relay's notifications of resource updates and their timers are as they were.
## Statements are explained first, and run within the budget of their caller (G4 PR 10)

A statement is asked for its plan before it runs, and a caller runs only the plans that its budget allows. The language and the envelope are unchanged (version 2): the answer gains two members, and some callers that ran statements before are refused.

- **Changed: `Hub.Statement` makes two reads of the history for a run.** The history is asked for the plan of the text (`StatementQuery.Explain`), which reads nothing, and then for the run. A request with `explain: true` makes the first call alone. A negative cost, a plan for more rows than requested, or a run exceeding the plan in any dimension (including actual rows) is `INTERNAL`.
- **Changed: `StatementResult` carries `cost` and `budget`** (`rounds`, `operations`, `anchors`, `rows`, and `unbounded` on the budget), on every answer. A run reports the admitted plan's cost, and a refusal with a diagnostic carries `budget` and a cost of zero. The runtime's `GraphStatementResult` gains both as optional members (`GraphStatementCost`, `GraphStatementBudget`), and `testdata/statement.json` holds them. Until an answer says the budget of its caller, the Graph page asks for the lists it reads for itself (how the kinds are joined, which carry which label keys) the 500 rows a guest may be asked for, and reads a list that this cut once more, for the host's 1,000, when the answer says that the caller is `unbounded`.
- **Changed: who may run what.** The host and the person's own window (a window of the host that the transport authenticated for the call) have `budget.unbounded: true`: only the history's ceilings apply. Otherwise zero is a limit. An agent and every other window (a page of a browser, a remote audit session) run under the guest budget (`GuestStatementBudget`: `GuestStatementRounds`, `GuestStatementOperations`, `GuestStatementAnchors` and `GuestStatementRows`, in `limits.go`), and a statement whose plan costs more in any number is refused `RESOURCE_LIMIT` before anything is read for it. A request that names no rows asks for 1,000, which is over the rows of the guest budget: a guest names the rows it wants. A plugin, the UI of a plugin and an automation are refused `FORBIDDEN` ("Statements are not read by this kind of caller."), before the reach is computed: they ran statements before, as any kind that has a reach rule did.
- **Removed: the audit gate's denial of `GraphQueryService.Statement`.** The row is `allow`, with the reason "bounded by a plan cost that is checked before it runs, by the caller's budget", and the root's pin (`TestTheGraphReadsKeepTheirDecisionsForARemoteWindow`) says so. A remote window runs the statements that fit the guest budget and no others.
- **For a test.** A test that runs a statement of every pod, or one that names no rows, as a window that no transport authenticated, or as an agent, is refused. Make the caller the person's own window (`authenticatedWindow`, with the policy's `WithHostWindows`) or run a statement that fits: one that names the resource it starts from has one anchor, and a request names the rows it wants. A zero `StatementCost` fits every budget and permits no result rows.

## The envelope of a statement is typed, and is version 3 (G4 PR 11)

The hub no longer passes the envelope of the history through. It reads the one the seam validates (the history's own version 1, which does not change) into the types of the model, and writes its own, version 3: a node is the hub's `Resource`, a relationship is the hub's `Edge`, and an instant is the hub's. The history and the provider need nothing for it.

- **Changed: `StatementResult.Envelope` is version 3** (`graphquery.StatementEnvelopeVersion`, `StatementResult.EnvelopeVersion`). It is `{version, columns, rows, graph: {nodes, edges}, meta}`. The cells of a row are as they were (`node` and `edge` name a position of `graph`, a `time` is the instant the history wrote).
- **Changed: a node** is `{resource, from, to, fromGap, toGap, labels, withheldLabels, attributes, unresolved}`. `resource` is what every read of the hub names a resource by (`pluginID`, `route.connection`, `reference`, `addressKey`) and replaces `id` and `ref`. A resource that only a relationship names, and that the answer lists nowhere, is a node with `unresolved: true` at the end of the list. The hub admits every resource of the answer once, as it does for every other read, and an answer that names one that the caller may not reach is `INTERNAL`.
- **Changed: a relationship** is `{source, target, type, label, sense, origin, from, to, fromGap, toGap}` with `via` only when `origin` is `keys`. It reads from `source` to `target`: the hub swaps the ends of one that the history stored in the other sense, and `sense` says which sense the type reads (`inverse` is what `inverse` was, folded with the direction). `src`, `dst`, `src_ref`, `dst_ref` and `inverse` are gone. A relationship that says what joined its ends (`via`) is refused, as statements ask no links (`Links: false`); its type is in the model and in the Go reader, for the day they do (the runtime's reader leaves `origin` and `via` out, with the labels and attributes of a node and the cuts of the meta: no window draws them).
- **Changed: instants and names of the meta.** Every instant (`from`, `to`, `fromGap`, `toGap`, `asOf`) is microseconds since the epoch, as text, and `""` when there is none; `valid_from`, `valid_to`, `valid_from_gap`, `valid_to_gap` and an RFC 3339 `as_of` are gone. The members of `meta` are `asOf`, `live`, `complete`, `truncated`, `cuts`, `limitReached`, `partial`, `unobserved`, `unobservedTotal`, `maxRows` and `boundedInstants`; `limit_reached`, `unobserved_total`, `bounded_instants` and `budgets.max_rows` are the spellings they replace, and a population is `{connection, type, scope}` (it was `kind`). The cause `fan_out` is `fanOut`. `complete` is false when the history says so or when anything was cut, partial or unobserved.
- **Removed: what the page never drew.** `meta.notices`, the words of a cut (`cuts[].note`), `meta.ops`, `keys` and the identifiers of nodes and relationships are not written. A word that the history wrote about a cut may name an environment, so no word of a cut goes on: the operation and its causes do, as tokens.
- **Added: the readers.** `graphquery.ReadEnvelope` reads an envelope and refuses one that is not of this version, whose rows are of another width or hold a position that is not there, or whose parts do not agree (`graphquery.Envelope`, `EnvelopeNode`, `EnvelopeEdge`, `EnvelopeMeta`, `EnvelopeCut`, `Cell`). `@omniviewdev/runtime/api` exports `readEnvelope`, `instantOfWire`, `boundsIn` and `ENVELOPE_VERSION` (3), with the types of what they read. The Graph page reads with them, and its own parser (`ui-next/graph/core/envelope.ts`) is removed.
- **History and diff rows.** Several positions can name the same resource at different `from` instants. Keep the positions distinct: they can carry different labels, attributes and bounds. A path names its exact positions, not just the IDs of its resources.
- **Numeric facts.** A JSON cell or a node's attributes may contain a finite number such as `9007199254740992` when it survives the window's number conversion unchanged. A decimal that would round to a different value is rejected. A tagged `int` outside the safe integer range must still be decimal text.
- **Paths and completeness.** Each hop must join the adjacent nodes of its path, in either direction. Both readers report `complete: false` for a cut, truncation, partial coverage or a positive `unobservedTotal`, even if the list of unobserved populations is empty. Reaching the statement's own limit alone does not make it incomplete.
- **Removed: the byte rewriter.** The hub no longer rewrites the bytes of the envelope in place, nor copies a node reference it does not read. The pass reads the envelope once and writes the answer as it goes; what it allocates for is the nodes it admits and the rows it copies.
- **For a test.** The goldens `statement.json` (version 3), `statementNodes.json` and `statementCut.json` are what a window gets. `FuzzTheReaderOfAnEnvelope` and `FuzzTheEnvelopeIsWrittenAsTheOracleReadsIt` hold the reader and the writer to an independent reading of the envelope by the names of its members. The page's `answerRows`, `wireNode`, `wireEdge` and `wireMeta` (`ui-next/graph/testing.ts`) write the new form.

## Live status on nodes and lines, off by default (F9)

- **Added: `CanvasNode.status` and `CanvasEdge.status`.** A flow draws the caller's word on a present card (`{ role?, label }`) and a glyph for its role; a line says its role (`{ role }`) and an `error` or `attention` one draws a glyph on the line too. A stack or a folded group draws its worst role and `N/M` of its members that have a problem (`attention` or `error`; a member that runs, waits, is stopped or only informs is not counted), an ancestor says how many failures lie below it, and the list and the keyboard say the same words. A fact with no role is the word alone; a fact that was not read, is stale, removed, unavailable or only referred to is drawn with no mark. `GraphCanvas` computes nothing and a host asks for nothing while no node or line carries a status. Rings ignore it.
- **Added to the Kit.** `worstStatusRole`, `GraphSceneNode.status`, `rollup` and `failures`, `GraphSceneEdge.status` and `GraphPalette.status` (the ink and tint of each of the seven roles). An engine that draws its own scene reads them from the scene.
- **Added to the runtime.** `SceneOptions.liveStatus`, `recordedStatus` and `isStatusRole`, `GraphKit.isStatusRole` and `SceneOptions.marks.unknown`. A status is drawn only for a resource that is current, observed and live, and never from a retained or historical answer. `status` and `statusRole` are reserved: a lens or a visual pack cannot ask for them.
- **Added to the host.** The setting `graph.liveStatus` (category `graph`, off by default) and `GraphModel.setLiveStatus`. Off, the Graph page asks for no status fact; on, a page that draws a flow and shows now (and the live end of a comparison) reads `status` and `statusRole` with the neighbourhood, and is read again for each change the host tells, at most once in `FACTS_GAP_MS`.
- **Not added.** The switch for colour along strong links (links plan L7). The failure path is built and tested (`graphStatus` with `ink`), and the canvas never asks for it.

## Live ticks: a watch follows the source of a population the history does not record (G6 PR 4, additive)

- **Added.** `ResetCause` `live` (`GraphWatchResetCause`): a population that the history does not record, and that the watch names, changed in its source. The delta holds no change and its `reset.connections` lists the connections the watch reads, the ones the history does not read
  included. Read again what the watch follows, as for `links`. `graphquery.Config.Ticks` (`graphquery.Ticks`, `graphquery.LivePopulation`), the host's means to follow a source; a hub with none follows only what the history records, as before.
- **Who can follow live data.** Only the host and the person's authenticated native windows. Browser pages, audit-gateway sessions, plugins, agents and automations have no live interests. Plugin UIs cannot watch the graph.
- **For a caller.** Name every type and scope the view depends on. A connection without types follows only recorded history. A neighbourhood follows its root's type and scope, not every type it crosses.
  `WatchFollow` requires available history and, for each selection, a recording or an active stream of updates. Handle `ErrFollowNotCovered` at registration and from `NextFollow`, including a wait interrupted by lost coverage. A window or hub interest limit returns `*graphquery.FollowCapacityError` instead. Its `Wait(ctx)` reports when to try again without polling.
  An ordinary watch still opens without live coverage. Snapshot-only sources are not polled.
- **Admission and limits.** Configure `WholePopulation` as well as `Ticks`. Every read must prove it can read every member under its own admitted operation. A reach refresh keeps streams still readable and unrecorded; a `live` reset prompts a new proof when a lost population becomes eligible again.
  A window can hold 64 interests and a hub 256, from before session lookup through release. A waiting page or read binding retries when enough places are returned. A full connection needs another admitted request or a changed reach. Other refusals and terminal loss are not retried on an unchanged population decision.
  Concurrent follows wait for the same initial listing, each under its own call context. The pump's five-second read timeout does not limit that listing.
- **For an implementer of `graphquery.Ticks`.** Share the resolved list session and one reader identity per audience. Do not allocate a window view or request linked visual sources. Return success only after the update stream synchronizes.
  Honor cancellation while opening. The interest outlives the open call, not its watch. Call `changed` on updates and `ended` once after cleanup on terminal failure, denial, invalidation, connection stop or plugin restart.
  Callbacks run without locks. A superseded open is cancelled; an early end cannot establish coverage. The hub holds ticks during a reach change and drops marks the fresh reach no longer admits.

## A plugin's backend reads the graph through `hostgraph` (G8 PR 4, additive)

Nothing is renamed or removed. The host now binds the SDK's `hostgraph` service to each plugin process, so a plugin's Go code can read and follow the graph of its own connections.

- **SDK.** The host pins plugin-sdk v0.55.1 (from v0.54.0). The bump alone changes no existing behaviour: it adds `pkg/v1/hostgraph` (the surface `sdk/graph-queries@1`), `lifecycle.Client.ServeHostGraph` (which takes gRPC server options) and `hostgraphtest`. The host passes the conformance suite with no exception.
- **For a plugin author.** On a host with this change, `plugin.HostGraph()` reads the neighbourhood, history, changes, finds, paths, diffs, explanations, coverage, catalog and action runs of the plugin's own connections, and `Watch` follows the recorded populations. A call on an older host returns `hostgraph.ErrUnavailable`. A plugin built on an older SDK answers `Unimplemented` to the bind and reads no graph. What a plugin is told, and what it is not, is the plugin row of `DECISIONS.md` ("A plugin's backend reads the graph through `hostgraph`").
- **For the host.** `plugin.ConfigureHostGraph(manager, resource.NewHostGraphServer(admission, hub, audit))` (`main.go`) binds the service beside the activity reporter. `access.AuthorizePlugin` and `access.PluginOperations` are the boundary's rule for the plugin principal, and `Authority.Authorize` hands every `KindPlugin` call to it (it refused them all before). A new `Lifecycle` that serves a plugin process answers `ServeHostGraph(ctx, hostgraph.Service) (func(), error)`; the native lifecycle declines with `Unimplemented`.
- **No Wails method, no binding, no audit-gate row.** The service is gRPC to a plugin process and is not a method of any service that a window or a remote browser can call.

## Motion, off by default (F10)

- **Changed: `animate` plays a flow's changes.** A canvas that is asked to animate draws each batch of changes of a live flow as one sequence of at most 600 ms: what leaves fades out and shrinks to 96%, what stays is moved only by Tidy, Re-arrange and the closing or opening of a frame or a stack (never by a watch update), what arrives fades in and its line draws in, and a changed status cross-fades, with one pulse of the border for a card that turns to `error` or `attention`. A batch of 61 to 150 changes cross-fades only, and above 150 is drawn at once. `animate` still defaults to off, still glides the camera to a fit, and still plays nothing for rings, a past time or a host engine. The Graph page passes it from `graph.liveStatus` (`GraphSnapshot.animate`: the setting is on and the page draws a flow of now).
- **Changed: a flow's progress glyph no longer turns by itself.** A glyph in progress on a flow's card, pill, dot or docked leaf (`activity` or the role of a `status`) was drawn turning for ever, up to three at a time. A flow now draws it still unless the canvas animates, and then it turns only while its card is in view and for 30 seconds after the last change of what it says (at most 60 at a time, and none during a sequence). Rings keep their arcs.
- **Changed: both reduced-motion gates, in one place.** The canvas, the sequence and the glyph read the window's setting (`data-ov-motion` on the root) and the system's preference with the truth table of every part's own CSS: `reduced` in the window stops motion, `normal` in the window plays it, and without either the system decides. The kit's duration tokens follow the same two gates (they were zeroed by the system's preference alone, whatever the window said).
- **Added: duration tokens.** `--ov-duration-exit` (120 ms), `--ov-duration-move` (240 ms, the reference time of a move before its distance) and `--ov-duration-pulse` (600 ms) beside `--ov-duration-short`. They are kit constants, not theme roles; a theme cannot set motion.
- **Added: the Live changes example plays each event of the motion table,** with the buttons Migrate (the same instance on another host: a copy of its card travels between the two frames) and Animate.

## A cut neighbourhood shares its room between the kinds

- **Changed, for a history provider: `Neighbourhood` cuts as `graphhistory.ShareFarEnds` and `ShareNodes` say, and so do the members of `Changes` and of `Diff`.** They kept the first nodes in order, so that a kind with one resource vanished behind one with hundreds. The bound on links spares the first one to each resource (`CutExtra`). `fanOut` is now said for more resources than are followed from one, and no longer for more edges. Two new sentences of the contract, "neighbourhood: a cut shares its room between the kinds" and "changes: a window holds what the shared cut of the neighbourhood holds", fail for a provider until it follows. `Diff` has no sentence of its own. A reach that has no cut answers as before.
