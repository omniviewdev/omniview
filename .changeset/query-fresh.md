---
"@omniviewdev/runtime": minor
---

`ResourceQuery.Delivery` has the optional member `fresh`. A query that sets it to `true` starts an enumeration of its own: it is not answered from a session that already holds its rows, and it does not join a read that began before it. Set it when a query must see what an action just changed. Without it, the host may answer `QueryOnce` from a synced session of the caller's audience that covers the query's scope, and asks the plugin nothing.
