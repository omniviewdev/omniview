---
'@omniviewdev/runtime': minor
---

`PluginManager.ListPluginUpdates()` answers in one call which installed plugins have a newer compatible release, which ones the host updated when it started, and which it could not update. The `plugin/updates_changed` event says that the answer changed.
