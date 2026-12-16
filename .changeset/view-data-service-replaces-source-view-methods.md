---
"@omniviewdev/runtime": minor
---

One service, `ViewDataService`, opens the data of a window, and the source view methods of the resource service are gone.

Breaking: `ResourceClient.OpenSourceView`, `SyncSourceView`, `RefreshSourceView` and `CloseSourceView` are removed from `@omniviewdev/runtime/api`, and the type `HostSourceViewOpened` is `ViewDataOpened`. `useResources` and `openSourceView` keep their signatures and read through the new service: a plugin UI that called the removed functions reads through `useResources`, or, for a view that outlives a component, through `openSourceView`.
