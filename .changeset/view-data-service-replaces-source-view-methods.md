---
"@omniviewdev/runtime": minor
---

One service, `viewdata.Service`, opens the data of a window, and the source view methods of the resource service are gone.

Breaking: `ResourceClient.OpenSourceView`, `SyncSourceView`, `RefreshSourceView` and `CloseSourceView` are removed from `@omniviewdev/runtime/api`, and the type `HostSourceViewOpened` is `ViewDataOpened`. `useResources` and `openSourceView` keep their signatures and read through the new service: a plugin UI that called the removed functions reads through `useResources`, or, for a view that outlives a component, through `openSourceView`. The view that `openSourceView` returns closes with a promise now (`close(): Promise<void>`): it resolves once the host has answered the close and never rejects, so a caller that ignores it is unchanged.

A view is opened for the provider and authority of the target the page holds, on every open (a reconnect's included): a host whose own resolution is of another refuses it with `RESET_REQUIRED`, and the page resolves its target again.
