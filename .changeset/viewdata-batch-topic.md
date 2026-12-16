---
'@omniviewdev/runtime': minor
---

The runtime hears the events of a window's views on the topic `viewdata/batch`, which was `resource/source-views`, and the two types of that topic are now `ViewDataBatch` and `ViewDataEvent` in the main entry (they were `HostSourceViewBatch` and `HostSourceViewEvent`). Their fields are the same. The generated Wails models of the batch, the event, the record and the source status moved from the `resource` bindings to the new `viewdata` bindings, with the same fields.

Nothing that `@omniviewdev/runtime/ui/v2` exports changes. `useResources`, `openSourceView` and the other callers of the topic read the new one.
