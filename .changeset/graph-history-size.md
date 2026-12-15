---
"@omniviewdev/runtime": minor
---

`GraphHistoryInfo` has `size` (`GraphHistorySize`): how much the graph history holds of the environments the connection that was asked about reads, and the most it may hold of them (`usedBytes`, `capBytes` and `overCap`). The host tells it only to the person's own window and says zero in every other answer, in an answer about no connection included. A plugin's `ctx.history` and the types of `@omniviewdev/runtime/ui/v2` are unchanged.

The size limit of the history is now one limit for each environment, which a connection reads (a cluster or an account), where it was one limit for the whole history, and the history keeps each environment within it. `GraphHistoryInfo.usage` is still the history's whole file.
