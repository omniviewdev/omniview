---
'@omniviewdev/runtime': minor
---

`GraphWatchResetCause` gains `links`. A connection watch of a window or the host now hears about changes to the live links of the connections it names, among the ones it can read. A reset with the cause `links` carries no changes: read again. A watch is told of a change of keys on a connection only if it names that connection, so a link that opens or closes because keys changed at its far end is heard only by a watch that names the far connection: the follower of the window does for the Graph page and the Relationships section (see the follower changeset). Neighbourhood watches opt in with `Root.Links`. A matching key or list change can open or close links that history cannot describe.

`GraphHistoryCoverage.linksUnwatched` is removed. Watch the connections whose links you display. Link resets coalesce over at least one second per watch entry; history resets do not wait for them.
