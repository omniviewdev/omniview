---
"@omniviewdev/runtime": minor
---

`GraphHistoryEdge` has `sense`, `origin` and `via`, and `GraphHistoryCoverage` has `unread`, so that a window can say what the host's neighbourhood answers already carry: which way a relationship was stored, where an edge came from, and which kinds of the connection could hold a relationship into the resource and were not read, each with why (`GraphHistoryUnread`, `GraphHistoryUnreadReason`).

`GraphHistoryOrigin` is now `'stored' | 'keys' | 'live'`. `live` is an edge that a walk of a connection with no recorded history read as the connection is now: it has no `from` and no `to`. The new members are optional in the types, which predate them, so an answer built without them stays valid; the host always sets them. `GraphHistoryOrigin`, `GraphHistorySense`, `GraphHistoryVia`, `GraphHistoryUnread` and `GraphHistoryUnreadReason` are exported from `@omniviewdev/runtime/ui/v2`.
