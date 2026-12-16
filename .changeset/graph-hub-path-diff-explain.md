---
'@omniviewdev/runtime': minor
---

The graph query client has three more reads, and `Find` has three more filters. `GraphQueryClient.Path` returns the shortest chain of relationships between two resources of one connection (`GraphHistoryPathRequest`: `from`, `to`, `direction` `down` or `any`, `at`, `hops` up to 6, `relationships`), as nodes and the edges between them (`GraphHistoryPath`). `GraphQueryClient.Explain` says whether two resources are related, by which chain, and why not (`GraphHistoryExplanation`: `reason` is `outOfReach`, one answer for a resource the caller may not read and one that was never recorded, `notRecorded` or `unrelated`). `GraphQueryClient.Diff` returns what differs between two instants among a resource and its neighbours, as the entries of `GraphHistoryChanges`.

`GraphHistoryFindRequest` gains `labels` (at most 16), `key` and `name`; its `type` is optional when one of them is named, and the read then covers every type and every environment the caller may read, in one read, in order of type, scope and name. Each entry of a read of changes, a diff and a watch's delta (`GraphHistoryNodeChange`, `GraphHistoryEdgeChange`, `GraphWatchEdgeChange`) gains `depth`, its distance from the resource the read is about, negative for what `up` reaches and positive for what `down` reaches. The host always sets it, and it is zero in a feed.

Every new member is optional and absent from a request that does not use it.
