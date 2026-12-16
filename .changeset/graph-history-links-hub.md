---
'@omniviewdev/runtime': minor
---

A neighbourhood can follow the links that keys make. `GraphHistoryNeighbourhoodRequest.links` (`strong` when left out, `off`, or `all` for the weak links as well) says which links the walk crosses besides the edges that resources declare; an edge of the origin `keys` carries `via` (the kind of the key, the rule, its strength, and `with` for the second key of a pair) and `conflict` when two holders of one identity disagree on another. A link whose far end the caller may not read is a node with a `stub`, which holds the plugin and the type and nothing else.

`GraphHistoryCoverage` says how far to trust the links of an answer: `indexing` lists the types of the connections the caller may read whose keys the host's live index does not know as of now (cold, being listed, failed, or polled and current only as of `listedAt`), `keysLeft` what the host left out of the keys, `dangling` the references that match no holder the caller may read, and `left` the types a read of another instant left out. `GraphHistoryNeighbourhood.linkCuts` counts the holders left out by the bound of eight holders to a reference.

Every member is optional and absent when it is not asked for or has nothing to say, so a read that follows no link is as it was.
