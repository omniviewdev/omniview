---
'@omniviewdev/runtime': minor
---

`GraphWatchResetCause` gains `links`. Window and host connection watches, including the Graph page's follower, now hear about changes to live links on the connections they can read. Neighbourhood watches opt in with `Root.Links`. A matching key or list change can open or close links that history cannot describe. The nudge carries no data; a `links` reset tells the watcher to read again.

`GraphHistoryCoverage.linksUnwatched` is removed. Watch the connections whose links you display. Link resets coalesce over at least one second per watch entry; history resets do not wait for them.
