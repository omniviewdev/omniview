---
'@omniviewdev/runtime': minor
---

A panel that stays hidden holds nothing at the host. `useBinding` tells the host whether its panel is shown (`ViewDataService.Visible`): a view that no reader holds counts as hidden, so a list that its page left is closed by the host about 35 s later (the host closes the view of a panel that stays hidden for 5 s, and a source session lingers for 30 s with no reader). The runtime keeps its own linger of 300 s and the rows it held: a page that returns within it sees them at once, as stale (`phase: 'loading'`, `freshness: 'stale'`), while the client opens a view again, and the host's current snapshot replaces them. A panel that is shown again within the 5 s loses nothing.

`PanelVisibility` and `usePanelVisible` are exported through `@omniviewdev/runtime/api`, for the host's own surfaces (the tab shell's page host provides it for each tab): a surface that keeps a panel mounted while it is out of sight says that it is hidden, and every `useBinding` drawn inside tells the host. They are not exported through `ui/v2`, so the signal never comes from a plugin's own code.
