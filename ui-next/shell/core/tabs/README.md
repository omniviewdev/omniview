# `ui-next/shell/core/tabs/`: the tab and open model

The shell's tabs as plain functions over data (design chapter 16 sections C and D, rules TI1, S24 to S30, S50, S60): where a destination opens, what a tab is called, a tab's own history, close and reopen, pinned and preview, which pages stay mounted, and the saved session. Pure TypeScript: no React, no DOM, no other tree (a test reads every source file and fails on a framework import or a browser global). The shell's strip, page host and status bar read it (`ui-next/shell/tabs/`) and the plugin host answers its `Contributions` (`ui-next/plugins/host/context/contributions.ts`); `types.ts` is the contract and this file is the guide.

## What a tab is

A tab is a route plus restorable state, never DOM (S16). An ordinary page route is `{ plugin, contribution, params }`: a plugin, one of its pages, and canonical plain-JSON parameters. The plugin's description becomes the tab's **face**: title, icon, scope, status path, facets and singleton status. An ordinary page saves its face so it can draw before its plugin loads.

The host can also record `{ kind: 'extension-view', plugin, point, offer, connection? }`. This is the **owner's** sidebar location, not a contributor page. Its full tagged tuple is its key. It is never a singleton, has no arbitrary parameters, and bypasses ordinary page completion, availability and restore. The host's optional `describeView` reads static metadata; it never loads a Body. Only the foreground host resolves current binding authority to render that Body.

An explicit background open records the locator without mounting or selecting it, even in an empty strip. The first such tab is a keyboard stop, not an active page. Saving and restoring preserves that distinction.

A tab record is split into the parts that different consumers read: `location` (route, key, generation: the page host), `face` and `flags` (pinned, preview, unsaved, attention: the strip), `history` (at most 50 routes, and what the page of each kept when the tab left it: H7, below), `pageState` (opaque plain data the page on screen keeps, at most 16 KiB), and `reveal` (a request left by an open for the page to answer, never saved).

## The shape plugins will reach through a host hook

```ts
open(destination, { how?, source?, after?, confirmed? }): OpenResult   // smart | here | new | background | window
activate(id) · next() · previous() · goto(n) · last()
close(id?) · detach(id) · adopt(saved) · closeMany('others' | 'right' | 'left' | 'unpinned') · reopen({ id? }) · duplicate(id?)
navigate(id, destination, { history?: 'push' | 'replace', reuse? }) · replace(id, route)   // replace: an in-page change; reuse: show the tab that already shows the destination
back(id?) · forward(id?) · canBack(id?) · canForward(id?) · historyList(id?, 'back' | 'forward')
```

Every operation answers a plain result (`done`, `noop`, `confirm`, `refused`, and for `open` also `window`), never a string meant for a person and never a promise. **`confirm`** means the request would discard unsaved changes (S27): ask the user, then repeat it with `confirmed: true`. **`window`** means the destination wants a window of its own (S64): the model has none and changes nothing. A `noop` returns the same snapshot object and notifies nobody.

For delayed navigation capture `navigationOrigin(store.getSnapshot())` at the initiating gesture. Pass that same `origin` to `open`/`navigate` and any confirmed retry. A different active visit, tab, or location refuses the request before resolution or a history change. The host must also recheck the selected sidebar binding on every dispatch; a locator or confirmation does not stand in for that check. An ordinary page that is opened later than it was asked for says where that was with `follow` (`pressedAt`): once the person is elsewhere, or went and came back, the open stays behind what is on screen, whatever its `how`. Who moved the tab decides, not where to: `Tab.moves` counts every move but the page's own (`replace`, `byPage`).

`open` follows ch16 S26 and S64. Smart open (Enter): a singleton page that is open is shown whatever the disposition; else another filter of the page on screen (the same page and connection, about the same object: `samePage`, which the host answers) is a new step of its own tab, also where another tab shows just that; else a tab that shows the key is shown; else the tab on screen is navigated when it is of the same area, plugin and scope; else a new tab after the tab on screen (a preview tab when `source` is `search`). `new` never deduplicates, `background` leaves the focus and the result says `focused: false`, `here` navigates the tab on screen. `dispositionOf(event, { platform })` maps modifiers to a disposition.

`navigate` moves the tab it is told to, so by default two tabs may come to show one place, as `new` and `duplicate` let them. A singleton page is the exception (ch16 S26: going to it shows the tab that holds it and the tab stays where it is), and `reuse: true` asks the same of any place another tab already shows: the tab that shows the key is shown (the one on screen first, else the first in the strip), the tab that was asked to move keeps its route, its history and its unsaved changes, and nothing is asked about them. A tab that is not on screen shows no other one (`refused`, `stale`): the person is elsewhere, and an answer that comes late never changes the tab on screen (`fuzz.test.ts`). With no other tab on the place it moves as it was told, within its area. A change of scope uses it (the host's `switchTab`, `ui-next/plugins/host/connections/actions.ts`: the connection chosen on a tab while another tab already shows that connection's page), so that no two tabs show one place by that way (N4 of the review of HM3b).

**A tab never leaves its area** (`area.ts`). The area of a page is the connection it is read in, whichever plugin draws it (a page, a view in a sidebar, the graph, the settings of the connection), the pages of an app that are read in no connection, or the window's own pages. The host says it (`Contributions.area`); without its word a route is of the connection it names. An `open` or a `navigate` to a page of another area shows the tab that has the page, else makes one: behind the screen where the tab that was asked is not on it. A page cannot ask it of its own tab (`byPage`, `replace`: refused). A page that waits for a choice of its connection has no area: the first one chosen fills its tab, once. What an older build saved may lead through several connections: a tab that comes back keeps the entries of its own. So Back and Forward never change the connection.

## The seam: `Contributions`

The model asks the plugin host (never a plugin) through pure, synchronous members, each isolated (a throw is reported to `onError` and answered with the value that costs the user least): `describe(route)`, `availability(route)` (S65), `complete(route, { from })` (fills in what a route leaves out from the route the user is on, so a sidebar entry that names no connection takes the tab's), `area(route)` (what the tab stays in, above), `restore(route)` (rewrite or drop a saved or closed tab), `home()`, and `subscribe(listener)` (what the plugins say changed: the tabs are described again, nothing is notified when nothing is different).

## One snapshot, one slice each

`createTabsStore` returns `getSnapshot()` (an immutable, frozen, JSON-shaped `TabsState` with a `version`) and `subscribe(listener)`, the two functions `useSyncExternalStore` takes, and `subscribeTo(select, listener, equals?)` for a framework-free listener. `store.selectors` holds one selector per consumer; each returns an object that is the same while its slice is the same:

| Consumer              | Selector                                          | Changes when                                             |
| --------------------- | ------------------------------------------------- | -------------------------------------------------------- |
| Tab strip             | `strip`, `stripItem(id)`, `identity(id)`          | a face, a flag, the order, or a twin's qualifier changes |
| Page host             | `mounted`, `location(id)`, `reveal(id)`, `active` | the route, a reload, which pages are mounted, a request  |
| Status-bar breadcrumb | `breadcrumb`                                      | the active tab's path or qualifier changes               |

A title change in one tab changes what reads that tab and nothing that reads another; `store.test.ts` asserts the object identities. Identity (`Identity`: label, accessible name, tooltip, path) is computed in one place: a tab whose icon and title read like another's gets the shortest qualifier from its facets (the plugin's, then scope, the crumb above the page, the plugin's name). The All tabs list is the strip: the pinned zone always leads, so "pinned first" needs no sort. A strip that is subscribed pays for every change with one pass over the tabs (about 0.03 ms at 500 tabs): what depends on one face is worked out once per face object, and a tab's identity and strip item are made again only when its face, qualifier or flags changed.

## Keep-alive (an open question for the owner)

The old shell mounted a tab on first show and kept it mounted until it closed, with no cap (HSH-21). Here `state.mounted` is the list of tabs whose page is mounted, most recently shown first; a tab enters when it is shown (a restored or background tab has no page), the least recently shown beyond `keepAlive.cap` is evicted, closing a tab or raising the cap brings nothing back, and `selectors.mounted` lists them in strip order. **Default: `{ cap: 5, keepUnsaved: true }`**, one page on screen and four hidden (the number of source views the runtime lets linger, RTM-05); a tab with unsaved changes is never evicted and does not count; `cap: null` is the old policy. This is a placeholder, not a measurement: how many hidden pages, whether a hidden page keeps its effects, and whether pinned tabs are exempt are still open for the owner. A page host stores its page state with `setPageState` before a page unmounts.

**Place and page are two things (KL7).** `location.key` is the tab's PLACE: it holds the route's parameters, it is what `open` deduplicates by (a tab that shows the key is shown, but for another filter of the page on screen) and what two tabs share when they show one place. Which PAGE a tab draws from scratch is the page host's question (`ui-next/shell/tabs/PageHost.tsx`, its `pageKey`): by default the place, so a new route is a new page, and a host whose page keeps part of its route in its own state (the plugin host's custom pages and their own parameters) gives a key without that part, so a `navigate`, a `replace`, a Back or a Forward that changes only that part leaves the page mounted and gives it the new location. Keep-alive (`mounted`) is by tab id and a tab's `pageState` by tab and history entry (H7, below), so neither ever depended on the parameters, and two tabs of one page with different parameters are two pages, each kept (or evicted) on its own.

## The order of use

`state.recent` holds every open tab that was shown, once, most recently shown first, so the tab on screen leads. A tab opened behind enters when it is shown; one that closes leaves. It has no cap (`mounted` is a cache of pages, and forgets), and it is saved. What goes back to a plugin reads it: the rail (`railTarget`, `../context/`), the palette's rows of a plugin that is not on screen, and the connections used last.

## Saved session

`store.serialise()` writes `{ version, active, recent, tabs }`. Each tab retains its locator, pin and preview flags, and at most 10 history entries around the cursor. Only ordinary pages also save their key and face. No tab saves page state, reveal requests, dirty flags, or authority. The native window service transfers the same plain JSON; the receiving window describes a mounted location from its own inventory, never a sender's face.

`restoreTabs(raw, { contributions })` repairs rather than discards: a damaged tab is dropped alone, the pinned zone comes first, one preview and one tab per singleton page are kept, and only the active tab is mounted. It returns `ok` with `repaired` and `problems`, or `missing`, `unreadable`, `foreign-version`, or `empty`. Version 3 adds `recent`, the order of use; a session of version 2 (0.37) comes back with the tab on screen alone in it, because the strip's order says nothing of use. A newer version is refused, and so is an older one with no step in `MIGRATIONS`. `createSaver({ store, write })` debounces changes for 400 ms, skips identical documents, and `flush()` writes at once when the window closes.

A description a host marks `provisional` is a stand-in made while a plugin is loading: it names a tab that has no face, and never replaces a face a tab already has (a tab restored from a session keeps the face it was saved with until its plugin registers). The saving and restoring are wired by `../../session/` (its README).

## Page state and history (H7)

A history entry carries the page state of the page it LEFT, so Back and Forward give a page back as it was left. `Tab.pageState` is the state of the page on screen; `History.states` (absent while nothing was kept) holds, for each other entry, what its page kept when the tab left it, and is `null` at the entry on screen.

- **Step (Back, Forward):** the entry it leaves keeps the live state, and the entry it goes to gives its state back; one commit.
- **Navigation (a link, a crumb, the sidebar, the palette):** the entry it leaves keeps the live state; the entries ahead and their states are dropped; the page opens clean, **except** where the tab has been at this very route before: then it starts with what the NEWEST earlier entry of the same tab with the same route (plugin, page, parameters: another connection is another route) kept, **without `scroll`** (ch16 S141: where the page was scrolled; a new page opens at its top, a step restores it). This is what the mock does for a list while its fingerprint is unchanged (the mock's list module). A route opened in a new tab, a duplicate, and a replaced entry (`history: 'replace'`) start clean. An entry the 50-entry cap drops with the navigation gives nothing.
- **Bounds:** 50 entries, and a state is at most `LIMITS.pageStateBytes` = 16 KiB of JSON in UTF-8: a write over it is refused and the page keeps the state it had. A tab holds at most 51 states (816 KiB), a closed tab one (the 25 of the list: 400 KiB); a page keeps about a hundred bytes in practice.
- **Close, reopen, duplicate:** closing drops the states of the history and keeps the state of the entry on screen; reopening gives the route, the routes of the history and that state back, so Back from a reopened tab opens the page before it clean. A duplicate has the route, one history entry and no page state (ch16 S37).
- **Session:** none of it is saved (ch16 S32: page-local state is not persisted unless the plugin opts in; a saved offset would be wrong after the data changed): `serialise` writes the routes as before, an older snapshot loads as it did, and a snapshot that carries page-state members is read without them. **Keep-alive:** a page that stays mounted keeps its own live state; a page the cap let go, and a page a step or a navigation draws, read the tab's `pageState` as they open (`ui-next/page` `PageMemory`).

## Guarantees

Every operation is O(1) or O(tabs) and asks the plugins a fixed number of questions however many tabs are open (`perf.test.ts`: 500 tabs, about 1,770 operations in about 120 ms with a strip, a page host and a breadcrumb subscribed; the bound is 2 s and the fastest of up to three runs is compared with it, because a shared runner is several times slower than a laptop). `checkInvariants(state)` lists every rule a sound state keeps; the fuzz tests apply it after each of thousands of random operations and also check that what the session would save comes back whole. One tab per singleton page in the whole strip, including through Back, Forward, reopen, restore and duplicate.

## Not here

Windows and split panes (the model has no windows: `how: 'window'` is handed back and the host opens it, `ui-next/plugins/host/window/windows.ts`; `detach` takes a tab that moved to another window out of the strip without offering it under Recently closed, and `adopt` shows one that arrived), the New tab menu and All tabs menu as view models, the command registry and keymap, plugin health and the tab state it derives (ready, loading, failed), operations and what makes a tab busy, the pointer's drag (`ui-next/shell/stripDrag.ts`; the model has `reorder`), and the page host's scroll and focus. `testing.ts` is test support: a fixture world of plugins that import nothing real.
