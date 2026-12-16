---
'@omniviewdev/runtime': minor
---

`useBinding`, collection reads through `useResources`, and graph panels tell the host whether their panel is shown (`ViewDataService.Visible`). When every reader is hidden or has left, the host closes the view after 5 s. A source session lingers for 30 s after its last reader leaves, so a list that its page left stops watching the plugin about 35 s later. A panel shown again within 5 s loses nothing. After that pause, a page that returns within the runtime's 300 s linger sees its rows at once, as stale (`phase: 'loading'`, `freshness: 'stale'`), until the new snapshot replaces them.

`PanelVisibility` and `usePanelVisible` are exported through `@omniviewdev/runtime/api`, not through `ui/v2`. The tab shell provides visibility for each tab. A plugin can use the API shim to mark its own subtree hidden. A panel is shown only if every enclosing provider says it is shown, so a plugin cannot override a hidden outer panel.
