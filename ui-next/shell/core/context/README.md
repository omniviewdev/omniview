# `ui-next/shell/core/context/`: the page context model

What the person is looking at, as plain functions over data: one reader of the tab on screen, one per-tab store of what a page says it is focused on and what is selected in it, and one deriver of a bounded, serialisable record of the page on screen (`PageContextV1`). Pure TypeScript: no React, no DOM, no timer, no plugin host (`purity.test.ts` reads every source file). The window's wiring (the memoised value of the page on screen, the connection resolver, `usePageContext`) is `ui-next/plugins/host/context/context.ts`; this folder is what it stands on.

## The record is a hint, not authority

A page writes part of it (its focus), and plugin code runs in the same JavaScript realm as the host. Nothing may treat the record as proof of what the person is looking at, or as a target: an action is always checked against the host's own state. The record holds no row, log or terminal text, only labels: a record's display name, a resource's name, the tab's title and its crumbs.

## The parts

| File                    | What it is                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `active.ts`             | `activePageOf(state, before?)`: the tab on screen, its visit, its location and the tab. The same object while those are the same objects, so a reader is told nothing by a change of another tab.                                                                                                                                                                                                                                                                                                                                                                                                             |
| `activeIn.ts`           | `activePageIn(tabs, state?)` is the same answer for a reader that has the window's tab store: worked out once for a state of the store, however many readers ask (the key is the store's `getSnapshot`, which the window's wrapper of the store shares). `activePlaceIn(tabs)` is the tab, visit and location alone, the same object until one of them changes, for the window's frame. Every reader of the page on screen in the host (the palette, the notices, the warm-up, the window's frame, the filter button, the chrome facts, the right region and the page context's own facts) asks one of these. |
| `railTarget.ts`         | `recentTabOf(state, app)`: the app's tab that was shown last. `railTarget(state, app)`: what an entry of the rail does (nothing for the app of the page on screen, else that tab, else the only tab the app has when it was never shown, else the app's landing). Where the window is needs no function of its own: it is the route of `activePageOf`, and the connection is `PageFacts.connection`.                                                                                                                                                                                                          |
| `store.ts`              | `createTabContextStore()`: `TabParts` (`focus`, `selection`) for each open tab, bound to the page instance (below). Never saved: a restored tab has none. An equal `set` notifies nobody. A tab that leaves the strip, or the place its page was drawn for, loses its parts; a tab that is not open, or a store that is not attached, holds none. Views V8 adds hover, time and variables here.                                                                                                                                                                                                               |
| `derive.ts`             | `derivePageContext(input, before)`: bounds the input, chooses what the page's kind may hold, measures the record, and answers `before` for an input that changes no member.                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `admit.ts`              | Where data enters: own data members read once, no getter, no inherited member, no iterator; lists looked at only up to their bound. Used by the store and the deriver.                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `types.ts`, `limits.ts` | The record and its bounds (`PAGE_CONTEXT_LIMITS`).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |

## Parts belong to a page instance

A tab keeps its id through a navigation, a reload, and a close and reopen, and a page that the tab has left can still be running. So a page writes with the instance it was drawn for, not with a tab id:

- `store.instance(tab, location)` answers the instance of the place the tab is at now: the same object while the tab stays at that place (same `key` and `generation`: a change of sub-tab is not a new instance, a navigation and a reload are), and `undefined` for a tab that is not open, a place the tab has left, or a store that is not attached.
- `store.set(instance, parts)` writes nothing for an instance the tab has left. The instance is checked against the tabs as they are, before the page's data is read and again after it (reading a hostile object can run its own code).
- `store.get(tab)` answers the parts of the page the tab is at; a navigation or a reload drops them, a close drops them, and a reopen that brings the id back holds nothing and gives the old page no way to write.

**`usePageContext` respects `PageHost`'s held and staged pages.** While a tab moves on, `PageHost` keeps the page it left on screen (`held`, drawn for its own `Location`) and draws the next one (`staged`, for the new `Location`). A page gets its instance from the `Location` object it was drawn for (`DrawnPage.location`, taken at render), the first time it writes, and keeps it for as long as it is drawn for that object; it never asks for "the tab's current instance". The window answers only while the tab is at that very object: a tab that went to another page and came back, or was closed and reopened, is at a place with the same `key` and `generation` and another object, so the page drawn for the first is refused. A held page's late write is refused and the staged page's is not. `store.instance` answers `undefined` for the place the held page was drawn for as soon as the tab has moved, which is how a held page learns it is no longer the page. The window is `ui-next/plugins/host/context/context.ts`.

## Who reads the connection of a page

`ui-next/plugins/host/context/connection.ts` (`pageConnection`) answers `named`, `readIn`, `verified` and `connected` once for the page on screen, in `PageFacts`. Every reader of the connection of the page on screen reads it there:

- the action host's foreground (`plugins/host/actions/host.ts`, `readForeground`): the tab, visit and place, and `connection.verified`, the key the leases are taken for. The leases, `document.hidden`, `attached` and the events link stay the action host's. A hidden document admits no action of the page; what the page published is still its evidence for the record, because macOS also hides the document of a window that is only covered.
- the search's ranking (`observedRankingContext` in `plugins/host/PluginHost.tsx`): the entry, `connection.readIn` while `connection.connected`, `connection.verified` for an extension view, and the one dimension of `PageFacts.scope`. The same object while the facts are.
- the window's scope controls and the values they follow (`PluginHost.tsx`): `connection.readIn`, none for an extension view.
- the window's own reads of the route of the page on screen (`PluginHost.tsx`): the connection the plugin was last used in (`recents.touch`), the name the lane says for the connection, and the key the lane's connection picker names, all `connection.named`. Read in the render that the change of the tab on screen already causes: no subscription and no commit is added.

### A connection that is gone

`resolveConnection(route, page, known)`, in the same file, is the one answer to which connection a route is read in: `reading`, `listed`, `gone`, `unchosen` or `none`. The page of a tab, whatever its kind, a view, the sidebar and the warm-up take it, and their hooks are told its key in `route.connection`. It never answers with a connection the route does not name.

A route that names none is given the plugin's only connection, once, when the window knows it: an open and a tab that comes back by `complete` and `restore`, and the tabs that were open before the list came, with their histories, by `nameTabs` (`connections/naming.ts`, `restate`). From then on the tab names it, and is `gone` when that connection goes, whatever else the plugin has. It is no move: no visit, no order of use, no page drawn again, nothing typed is lost. A page that is read in no connection names none, and with two connections or more nobody chose (`unchosen`).

- `gone` and `unchosen` are the host's to draw (`NothingChosen.tsx`), and no hook of the plugin is called: not the page's, the sidebar's or the warm-up's. So no plugin can fall back on another connection. A page that was on screen is hidden and not run (`HeldPage`, `instead`), and is back with what was typed in it when the connection is listed again. A text that the window keeps for it (`useDraft`) stays until its tab closes.
- `gone` needs an answer of the host that says the plugin's connections. `ConnectionsState.read` holds the plugins the last good read said; the host leaves out a plugin that has not listed its connections yet (`knownConnectionLists`). After a load that failed it says the connections it knows, each marked `listUnread`, and `read` leaves that plugin out. Both are `reading`, never `gone`: the plugin's page stays, and a tab that names none is not given the only connection that is known. A read that fails takes nothing back.
- A rename keeps the key, and so the page. Another key is another connection.

A page of the host is a page the host has registered (`hostPageOf`), as the window draws it: a route of a plugin whose id is `host` at a page the host has not registered is that plugin's page, with its connection.

These places work a connection out from the helpers (`connectionOf`, `sidebarScope`) because the route they read is not the page on screen:

- `plugins/host/PluginHost.tsx`:
  - `useResolvedConnection` for a page drawn for its own tab (`HostPage`, which a tab kept alive in the background and the page a tab left, held on screen while the next loads, draw too: each drawn page holds one subscription to the connections store) and for a view (`MountedLocation`).
  - `connectionOf` for the page a view's tab came from (`MountedLocation`) and for the route the sidebar is called for.
  - `sidebarScope` of the sidebar's route (`sidebarLocation`: the page on screen's route while its plugin is ready, else none): the verified tree, the check before a sidebar entry opens a view, and the check before a bar's item opens one (`useSidebarMenuNavigation`). `MountedLocation` checks the scope of its own tab's view, which stays drawn while its tab is kept alive; the binding of a view tab (`makeConnections`) is asked for any tab's route.
  - `resolveConnection` in the warm-up's reach (`reachable`, `resolve`) for the route a click would open; the list, detail, overview and custom contributions, and `HostPage`'s links, for the route they are drawn for.
- `plugins/host/palette/palette.ts`: the route a page opens from (the page on screen, or the one of its plugin's tab that was used last) and the name of a route's connection.
- `plugins/host/detail/detailScope.ts` (a detail route's own), `plugins/host/pages/sidebarMount.ts` and `plugins/host/context/contributions.ts` (the helpers `pageConnection` is built from, and `complete`, which fills a route's connection), `plugins/host/panel/panel.ts` (the routes of the panel's sessions).
- `plugins/host/connections/actions.ts`, `connections/reach.ts` and `connections/recents.ts`: they read the routes of the tabs, not the page on screen.

`plugins/host/connections/connectionName.test.ts` lists every file that reads the route's connection parameter.

## What a page kind may hold

| Page kind             | `subject`  | `focus` | `selection` |
| --------------------- | ---------- | ------- | ----------- |
| `list`, `filter-list` | type       | yes     | yes         |
| `detail`              | resource   | yes     | no          |
| `overview`            | connection | yes     | no          |
| `custom`              | none       | yes     | no          |
| `graph`               | resource   | yes     | no          |
| `extension-view`      | connection | no      | no          |
| `host`                | none       | no      | no          |

A member the kind does not hold is dropped; so is a subject of another arm. The panel (`tool`, and its subject when the shown session names a resource or a connection) is held for every kind. The deriver chooses by the page's kind, a fact the host knows. It never chooses by a plugin, a resource type or a resource key.

**Evidence is of the page.** The subject, the focus and the selection must be of the connection the page is read in, and a type of the page's plugin; what is of another is refused (a selection with one subject of another connection is refused whole), because a record that holds it describes something that is not on screen. A page read in no connection holds no evidence. Two cases are named and separate: the graph page's focus may be of another connection (the links of a graph reach across connections), and the panel's subject is the shown session's own and is held whatever page is on screen.

## The bounds

Applied where data enters, so what is held is already within them.

- Title 120 UTF-16 units, at most 8 crumbs (the first 8) of 80, a label 120. A cut never splits a surrogate pair.
- At most 20 selection subjects (the first 20 places of the list); the count stays whole. A selection needs a whole count of at least the subjects it holds, and a count of nothing and no subject is no selection.
- Scope: at most 16 values of a dimension are held, and the texts (the dimension and each value) are at most 253 units, the most the host allows. A value that is not held (past the 16th, or longer) is counted in the dimension's `omitted`, so a dimension whose values all went says so and never reads as a choice of nothing. Scope text is never cut. A page scoped in more than 2 dimensions, and a scope that is malformed (an empty, repeated or too long dimension, values that are not text), have no record: a part of the scope left out would read as a wider choice.
- An identifier (plugin, contribution, connection) is at most 512 units. A longer one gives no record rather than a cut one that names another thing.
- A subject has to have a `subjectKey` (Go would accept it), and its text alone has to fit the record: a subject of more UTF-16 units than 8,192 is refused before any text is made of it.
- The record is at most 8 KiB of UTF-8 JSON. Over it, members go in this order until it fits: the selection's subjects from the end (the count stays), the panel's subject, the focus, the subject. What the person is on matters more than what they selected. A record that does not fit without all four is `undefined`.

## Who writes and who reads

- Pages write the focus through `usePageContext().setFocus` (the page's own tab, never the active one), and the list writes its selection. Both go through `TabContextStore.set`.
- The host's list page writes the selection (`plugins/host/pages/pageSelection.ts`) from the table's own selection state: the whole count, and the first 20 checked rows, in the list's order, that an action from the same page could target (its displayed record, read in the page's connection, of a type the page lists). A checked row with no such record counts and is not named, and no row is named while the rows may not be acted on (the list is being read again). A row is named from the record of the current delivery of the page, never from one noted before the page was delivered again. The selection is written with what it was read in (`TabParts.selectionScope`: the connection and the scope choice), and the record names it only while the page on screen is read in the same. A list that draws no table, and a page that failed, clear it. A page that is hidden keeps it.
- The host reads: `derivePageContext` is pulled by `ui-next/plugins/host/context/context.ts`; nothing here pushes. Every recompute is caused by a change of a store, never by a clock.

## Cost

`context.bench.ts` derives the record of a list page with 20 selected subjects, on a change and on none. Run by hand with `pnpm exec vitest bench --config vitest.bench.config.ts ui-next/shell/core/context`. Numbers are only taken from the 2-CPU container; from anywhere else they are "Not recorded". A no-change call makes no record and copies no subject (a counting test).
