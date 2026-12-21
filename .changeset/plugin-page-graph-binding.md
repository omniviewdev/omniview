---
'@omniviewdev/runtime': minor
---

`useBinding` now reads the graph for a plugin's page: `useBinding({ source: 'graph', read, request })` for `neighbourhood`, `find` (with counts), `coverage` and `info`, typed as `PluginGraphBinding`. It is served only under a plugin's page, which the runtime names in the binding, and is refused elsewhere: an extension view (contributor) gets a thrown error ('Extension views cannot read the graph.'), and any other non-plugin context gets `UNSUPPORTED`. The host holds it to the connections of that plugin and tells it no links, stubs or runs. The plugin name is an attribution, not a proof, until pages have an identity the host can prove. `ui/v2` now also exports the types `GraphRequests` and `GraphAnswers`, so a page can name the request and the answer of each read.
