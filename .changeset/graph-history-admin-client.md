---
"@omniviewdev/runtime": minor
---

Add `GraphHistoryAdminClient` to `@omniviewdev/runtime/api`: what a person does to the graph history at a window of the host moves off `GraphHistoryClient`.

Breaking, for the host's own windows: `ListClearable`, `ClearHistory`, `RetryClearing`, `StopClearing`, `RecordLoss`, `ListOlderDetails`, `RemoveOlderDetails`, `KeepOlderDetails`, `Compact` and `CompactionCost` are no longer exported by `GraphHistoryClient`; call them on `GraphHistoryAdminClient` with the same arguments and results. `GraphHistoryClient` keeps the reads, `Subscribe` and `Unsubscribe`. The host binds the ten methods on a service of their own, `GraphHistoryAdminService`, which only a window of the host may call. A plugin's `ctx.history` and the types of `@omniviewdev/runtime/ui/v2` are unchanged.
