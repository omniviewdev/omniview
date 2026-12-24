---
'@omniviewdev/runtime': minor
---

A read of changes can follow the links that keys make. `GraphHistoryChangesRequest.links` (`strong` when left out, `off`, or `all` for the weak links as well) says which links the window follows besides the edges that resources declare: a link opens and closes in the window as an edge does. `GraphHistoryEdgeChange` declares `sense` and `origin`, which the host always set, and `via` for an edge of the origin `keys` (the kind of the key, the rule, its strength, and `with` for the second key of a pair, never a value). A resource that is live only has no history, so its links are left out of the window, and `GraphHistoryCoverage.left` names the types that were.

`GraphHistoryCatalog.keyKinds` lists the kinds of key that the catalogs of the connections the caller may read declare, sorted by name, each with its cardinality, its strength and whether its values are stored as a hash. It holds no value and no count, and is absent when there is none.
