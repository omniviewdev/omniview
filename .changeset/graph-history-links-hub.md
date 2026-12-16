---
'@omniviewdev/runtime': minor
---

A neighbourhood can follow the links that keys make. `GraphHistoryNeighbourhoodRequest.links` (`strong` when left out, `off`, or `all` for the weak links as well) says which links the walk crosses besides the edges that resources declare; an edge of the origin `keys` carries `via` (the kind of the key, the rule, its strength, and `with` for the second key of a pair) and `conflict` when two holders of one identity disagree on another. A link whose far end the caller may not read is a node with a `stub`, which holds the plugin and the type and nothing else.

`GraphHistoryCoverage.indexing` names each plugin, connection and type whose keys are cold, being listed, failed or polled and current only as of `listedAt`. `left` names types omitted from a historical read. Connection-wide `keysLeft` and dropped totals are withheld when they cannot be checked per caller. `linksUnwatched` warns that live index links can change without a watch notification. Only a live walk reports unresolved references in `dangling`. `GraphHistoryNeighbourhood.linkCuts` counts readable live matches omitted by the shared limit of eight. Neither count includes recorded aggregates.

Every member is optional and absent when it is not asked for or has nothing to say, so a read that follows no link is as it was.
