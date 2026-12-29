# Status: one-place (the tab on screen alone says where the window is)

- Goal: bugs G1, G2, G6, G7, G8, G10, G11 and G14 of the grouping study: a rail and a sidebar that say another app or connection than the page.
- Worktree: `~/Repos/omniviewdev/worktrees/one-place`, branch `fix/one-place`, base cef33a5a.
- Rule (owner, 2026-12-27): the active tab alone says the app and the connection. The rail, the sidebar, the new tab and the pickers are read from it.

## What changed

- The tab model keeps the order of use (`TabsState.recent`), saved with the tabs (tab document version 3). A session of an earlier version comes back with only the tab on screen in it.
- `railTarget` (`shell/core/context`) says what an entry of the rail does: nothing for the app of the page on screen, else the app's tab that was used last, else the only tab it has, else its landing in a new tab.
- Deleted: the rail's choice (`RailChoice`, `chosen`, `followed`), the remembered routes (`routes`, `seedRoutes`, `carried`) and the session's `rail` (session version 3 drops it).
- With no tab, or on a page of the host, there is no sidebar and no current entry. A plugin that did not load is the current entry while its page is on screen.
- `+` opens the landing of the page's app, and Home from a page of the host or with no tab.
- `held` (first paint) needed no remembered route. It now reserves the rail alone; the sidebar is reserved only for a page that will have one.
- The palette's rows of a plugin that is not on screen, and the connections used last (`usesOf`), read `recent` too, in place of the remembered route and the strip's order.
- A connection has one label, made by the connections store (`connections/labels.ts`), in the picker, Home, the tabs, the breadcrumb, the panel and the questions: its name, with its detail or a short code of its key where its plugin has another of that name. One that is gone and that something open still names counts as another. The panel says the app beside it where another app has a connection of that label. A plugin's own landing gets the plain name (`ConnectionV1.name`), and the history settings read a list of their own.
- A tab says its connection by itself, also where its plugin has only one (`connection-gone.md`).

## Next

- The sidebar's open groups are kept by plugin, not by plugin and connection, and its scroll is not kept. The key would remount the tree on a change of connection, which moves the focus: a change of its own (PR 4 of the study).
- A modifier click on an entry (landing in the background) and an entry's list of open tabs are not built.
- A plugin with no landing and several connections still opens on the connection used last (HM1, `complete`), from the rail as from Home. The page names it.

## Log

- 2026-12-27: red tests, then the change. The strip probe has no failure in WebKit at 1440 x 900 (load average 60 to 70).
- 2026-12-28: on the joined branch `fix/tab-is-the-place`, attacked by reading and on the real app in a browser, the strip probe passes in both engines at both sizes, and so do the seam's units `session`, `scope` and `rename`. Not run: the Pods check and the native window.
